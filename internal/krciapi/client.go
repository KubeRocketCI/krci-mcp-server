// Package krciapi calls the KubeRocketCI API with the token of the Caller.
package krciapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync/atomic"
	"time"

	"github.com/KubeRocketCI/krci-mcp-server/internal/krciapi/restapi"
	"github.com/KubeRocketCI/krci-mcp-server/internal/token"
)

const (
	timeout               = 45 * time.Second
	contractCheckInterval = 5 * time.Minute
	maxResponseBytes      = 8 << 20
	maxRedirects          = 10
)

type Request func(ctx context.Context, api restapi.ClientInterface) (*http.Response, error)

type Client struct {
	origin    *url.URL
	address   string
	server    string
	routes    string
	tokens    token.Source
	timeLimit time.Duration
	now       func() time.Time

	contractMatchUntil atomic.Pointer[time.Time]
}

// New takes the base address of the KubeRocketCI API with no /rest path.
// It returns ErrInvalidAddress for an address that is not https and not http of a loopback host.
func New(address string, tokens token.Source) (*Client, error) {
	origin, err := parseAddress(address)
	if err != nil {
		return nil, err
	}

	return &Client{
		origin:    origin,
		address:   origin.String(),
		server:    origin.String() + "/rest/",
		routes:    origin.Path + "/rest/v1/",
		tokens:    tokens,
		timeLimit: timeout,
		now:       time.Now,
	}, nil
}

// Call makes one attempt of request with the token of the Caller. Error modes:
//   - *Error: the call failed. Object is the text for the Caller.
//   - the error of ctx: ctx ended before the call.
//   - any other error: request built no HTTP request. A defect of the tool, not of the call.
//
// The sonar and sca routes send error bodies with no error envelope: api_response_invalid.
func (c *Client) Call(ctx context.Context, request Request) (json.RawMessage, error) {
	// The time limit includes the token read and the contract version read.
	deadline := time.Now().Add(c.timeLimit)

	callCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	bearer, err := c.tokens.Token(callCtx)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}

		return nil, tokenUnavailable(err)
	}

	api := c.api(callCtx, bearer)

	if err := c.checkContract(ctx, callCtx, deadline, api); err != nil {
		return nil, err
	}

	return c.send(ctx, callCtx, deadline, api, request)
}

func (c *Client) checkContract(ctx, callCtx context.Context, deadline time.Time, api *restapi.Client) error {
	if until := c.contractMatchUntil.Load(); until != nil && c.now().Before(*until) {
		return nil
	}

	config, err := c.send(ctx, callCtx, deadline, api, readConfig)
	if err != nil {
		return err
	}

	var fields struct {
		ContractVersion json.RawMessage `json:"contractVersion"`
	}

	// config is a JSON object: send returns no other success.
	_ = json.Unmarshal(config, &fields)

	if mismatch := contractMismatch(c.address, fields.ContractVersion); mismatch != nil {
		return mismatch
	}

	until := c.now().Add(contractCheckInterval)
	c.contractMatchUntil.Store(&until)

	return nil
}

func readConfig(ctx context.Context, api restapi.ClientInterface) (*http.Response, error) {
	return api.ConfigGet(ctx)
}

func (c *Client) send(
	ctx, callCtx context.Context, deadline time.Time, api *restapi.Client, request Request,
) (json.RawMessage, error) {
	resp, err := request(callCtx, api)
	if err != nil {
		if _, ok := errors.AsType[*url.Error](err); !ok {
			return nil, fmt.Errorf("build the API request: %w", err)
		}

		return nil, c.contextErrorOr(ctx, deadline, apiUnreachable(c.address))
	}
	defer func() { _ = resp.Body.Close() }()

	invalid := apiResponseInvalid(c.address, resp.StatusCode)

	// checkRedirect stopped at this redirect: its body is no API response.
	if resp.StatusCode >= http.StatusMultipleChoices && resp.StatusCode < http.StatusBadRequest {
		return nil, invalid
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, c.contextErrorOr(ctx, deadline, invalid)
	}

	if len(body) > maxResponseBytes {
		return nil, invalid
	}

	result, apiError, ok := decode(resp.StatusCode, body)
	if !ok {
		return nil, invalid
	}

	if apiError != nil {
		return nil, &Error{Object: apiError}
	}

	return result, nil
}

// All clients share http.DefaultTransport and its connections.
func (c *Client) api(call context.Context, bearer string) *restapi.Client {
	return &restapi.Client{
		Server: c.server,
		Client: &http.Client{
			Transport:     &callTransport{call: call, origin: c.origin, bearer: bearer, next: http.DefaultTransport},
			CheckRedirect: c.checkRedirect,
		},
	}
}

func decode(status int, body []byte) (result, apiError json.RawMessage, ok bool) {
	if status >= http.StatusOK && status < http.StatusMultipleChoices {
		result, ok = compact(body)

		// Each 2xx body of the contract is a JSON object.
		return result, nil, ok && result[0] == '{'
	}

	var envelope struct {
		Error json.RawMessage `json:"error"`
	}

	// The contract makes code and message mandatory in the error object.
	var mandatory struct {
		Code    *string `json:"code"`
		Message *string `json:"message"`
	}

	if json.Unmarshal(body, &envelope) != nil ||
		json.Unmarshal(envelope.Error, &mandatory) != nil ||
		mandatory.Code == nil || mandatory.Message == nil {
		return nil, nil, false
	}

	apiError, ok = compact(envelope.Error)

	return nil, apiError, ok
}

func compact(value []byte) (json.RawMessage, bool) {
	var out bytes.Buffer
	if err := json.Compact(&out, value); err != nil {
		return nil, false
	}

	return out.Bytes(), true
}

func (c *Client) contextErrorOr(caller context.Context, deadline time.Time, otherwise *Error) error {
	if err := caller.Err(); err != nil {
		return err
	}

	if !time.Now().Before(deadline) {
		return apiTimeout(c.timeLimit)
	}

	return otherwise
}

// A redirect goes only to a contract route of the API address, with the method of the call:
// a 307 or 308 sends the request body again, a 301, 302 or 303 turns POST or PATCH into GET and is not followed.
func (c *Client) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects || req.Method != via[0].Method || !c.inRoutes(req.URL) {
		return http.ErrUseLastResponse
	}

	return nil
}

func (c *Client) inRoutes(u *url.URL) bool {
	return sameOrigin(u, c.origin) && strings.HasPrefix(path.Clean(u.Path)+"/", c.routes)
}
