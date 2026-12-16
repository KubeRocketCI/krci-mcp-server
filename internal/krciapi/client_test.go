package krciapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KubeRocketCI/krci-mcp-server/internal/krciapi"
	"github.com/KubeRocketCI/krci-mcp-server/internal/krciapi/restapi"
	"github.com/KubeRocketCI/krci-mcp-server/internal/token"
)

const tokenValue = "api-client-test-token-7d2e4b"

const configPath = "/rest/v1/config"

type recorder struct {
	mu       sync.Mutex
	requests []*http.Request
}

func (r *recorder) record(req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.requests = append(r.requests, req)
}

func (r *recorder) every() []*http.Request {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]*http.Request(nil), r.requests...)
}

func (r *recorder) all() []*http.Request {
	var requests []*http.Request

	for _, req := range r.every() {
		if !isConfigRead(req) {
			requests = append(requests, req)
		}
	}

	return requests
}

func (r *recorder) configReads() int {
	return len(r.every()) - len(r.all())
}

func isConfigRead(req *http.Request) bool {
	return req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, configPath)
}

func newPortal(t *testing.T, config, respond http.HandlerFunc) (*httptest.Server, *recorder) {
	t.Helper()

	rec := &recorder{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		rec.record(req)

		if isConfigRead(req) {
			config(w, req)
			return
		}

		respond(w, req)
	}))
	t.Cleanup(server.Close)

	return server, rec
}

func newAPI(t *testing.T, respond http.HandlerFunc) (*httptest.Server, *recorder) {
	t.Helper()

	return newPortal(t, respondConfig(krciapi.ContractVersion()), respond)
}

func respondConfig(contractVersion string) http.HandlerFunc {
	body, err := json.Marshal(map[string]string{
		"clusterName": "main", "defaultNamespace": "team-a", "sonarWebUrl": "", "dependencyTrackWebUrl": "",
		"contractVersion": contractVersion,
	})
	if err != nil {
		panic(err)
	}

	return respondJSON(http.StatusOK, string(body))
}

func respondJSON(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func staticSource(t *testing.T, value string) token.Source {
	t.Helper()

	source, err := token.Static(value)
	if err != nil {
		t.Fatalf("token source: %v", err)
	}

	return source
}

func newClient(t *testing.T, address string, source token.Source) *krciapi.Client {
	t.Helper()

	client, err := krciapi.New(address, source)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	return client
}

func TestNewTakesOnlyAnAddressThatKeepsTheTokenSafe(t *testing.T) {
	t.Parallel()

	source := staticSource(t, tokenValue)

	tests := []struct {
		address string
		valid   bool
	}{
		{address: "https://krci.example.com", valid: true},
		{address: " https://krci.example.com/portal/ ", valid: true},
		{address: "http://localhost:8080", valid: true},
		{address: "http://LOCALHOST", valid: true},
		{address: "http://127.0.0.1:8080", valid: true},
		{address: "http://[::1]:8080", valid: true},
		{address: ""},
		{address: "http://krci.example.com"},
		{address: "http://localhost.example.com"},
		{address: "krci.example.com"},
		{address: "ftp://krci.example.com"},
		{address: "https://"},
		{address: "https://krci.example.com:port"},
	}

	for _, tt := range tests {
		t.Run(tt.address, func(t *testing.T) {
			t.Parallel()

			_, err := krciapi.New(tt.address, source)
			if tt.valid && err != nil {
				t.Errorf("New(%q) = %v, want no error", tt.address, err)
			}

			if !tt.valid && !errors.Is(err, krciapi.ErrInvalidAddress) {
				t.Errorf("New(%q) = %v, want ErrInvalidAddress", tt.address, err)
			}
		})
	}
}

func TestAnErrorMessageHoldsNoUserInformationQueryOrFragmentOfTheAddress(t *testing.T) {
	t.Parallel()

	client := newClient(t, "http://admin:secret-pass@127.0.0.1:1/portal?key=secret-query#secret-fragment",
		staticSource(t, tokenValue))

	_, err := client.Call(t.Context(), listPipelineRuns)

	apiErr, ok := errors.AsType[*krciapi.Error](err)
	if !ok {
		t.Fatalf("err = %v, want *krciapi.Error", err)
	}

	for _, secret := range []string{"admin", "secret-pass", "secret-query", "secret-fragment"} {
		if strings.Contains(apiErr.Error(), secret) {
			t.Errorf("error = %s, want no %q", apiErr.Error(), secret)
		}
	}

	if !strings.Contains(apiErr.Error(), "http://127.0.0.1:1/portal") {
		t.Errorf("error = %s, want the address http://127.0.0.1:1/portal", apiErr.Error())
	}
}

func TestARequestThatIgnoresItsContextStillCarriesTheToken(t *testing.T) {
	t.Parallel()

	api, rec := newAPI(t, respondJSON(http.StatusOK, `{"items":[]}`))
	client := newClient(t, api.URL, staticSource(t, tokenValue))

	outer := t.Context()

	_, err := client.Call(outer, func(_ context.Context, api restapi.ClientInterface) (*http.Response, error) {
		return api.PipelineRunList(outer, &restapi.PipelineRunListParams{})
	})
	if err != nil {
		t.Fatalf("call: %v", err)
	}

	requests := rec.all()
	if len(requests) != 1 {
		t.Fatalf("the API got %d requests, want 1", len(requests))
	}

	if got := requests[0].Header.Get("Authorization"); got != "Bearer "+tokenValue {
		t.Errorf("Authorization = %q, want the bearer of the Caller", got)
	}
}

func callWithin(t *testing.T, client *krciapi.Client, request krciapi.Request) error {
	t.Helper()

	const limit = 5 * time.Second

	done := make(chan error, 1)

	go func() {
		_, err := client.Call(t.Context(), request)
		done <- err
	}()

	select {
	case err := <-done:
		return err
	case <-time.After(limit):
		t.Fatalf("the call did not end in %s", limit)
		return nil
	}
}

func TestARequestThatIgnoresItsContextEndsAtTheTimeLimit(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	api, _ := newAPI(t, func(http.ResponseWriter, *http.Request) { <-release })
	t.Cleanup(func() { close(release) })

	client := newClient(t, api.URL, staticSource(t, tokenValue))
	client.SetTimeLimit(100 * time.Millisecond)

	outer := t.Context()

	err := callWithin(t, client, func(_ context.Context, api restapi.ClientInterface) (*http.Response, error) {
		return api.PipelineRunList(outer, &restapi.PipelineRunListParams{})
	})

	apiErr, ok := errors.AsType[*krciapi.Error](err)
	if !ok {
		t.Fatalf("error = %v, want *krciapi.Error", err)
	}

	if reason, _ := serverError(t, apiErr.Object); reason != "api_timeout" {
		t.Errorf("reason = %q, want api_timeout", reason)
	}
}

func TestTheTimeLimitStartsWithTheCallAlsoWhenTheRequestStartsLate(t *testing.T) {
	t.Parallel()

	const (
		limit        = 400 * time.Millisecond
		requestDelay = 300 * time.Millisecond
		answerDelay  = 300 * time.Millisecond
	)

	api, _ := newAPI(t, func(w http.ResponseWriter, req *http.Request) {
		select {
		case <-time.After(answerDelay):
			respondJSON(http.StatusOK, `{"items":[]}`)(w, req)
		case <-req.Context().Done():
		}
	})

	client := newClient(t, api.URL, staticSource(t, tokenValue))
	client.SetTimeLimit(limit)

	outer := t.Context()

	err := callWithin(t, client, func(_ context.Context, api restapi.ClientInterface) (*http.Response, error) {
		time.Sleep(requestDelay)
		return api.PipelineRunList(outer, &restapi.PipelineRunListParams{})
	})

	apiErr, ok := errors.AsType[*krciapi.Error](err)
	if !ok {
		t.Fatalf("error = %v, want *krciapi.Error: the answer came after the time limit", err)
	}

	if reason, _ := serverError(t, apiErr.Object); reason != "api_timeout" {
		t.Errorf("reason = %q, want api_timeout", reason)
	}
}

func TestARequestAfterTheEndOfTheCallIsNotSent(t *testing.T) {
	t.Parallel()

	const limit = 100 * time.Millisecond

	api, rec := newAPI(t, respondJSON(http.StatusOK, `{"items":[]}`))
	client := newClient(t, api.URL, staticSource(t, tokenValue))
	client.SetTimeLimit(limit)

	outer := t.Context()

	for range 20 {
		err := callWithin(t, client, func(_ context.Context, api restapi.ClientInterface) (*http.Response, error) {
			time.Sleep(limit + 20*time.Millisecond)
			return api.PipelineRunBuild(outer, "demo", "main", restapi.PipelineRunBuildJSONRequestBody{Namespace: new("krci")})
		})

		apiErr, ok := errors.AsType[*krciapi.Error](err)
		if !ok {
			t.Fatalf("error = %v, want *krciapi.Error", err)
		}

		if reason, _ := serverError(t, apiErr.Object); reason != "api_timeout" {
			t.Errorf("reason = %q, want api_timeout", reason)
		}
	}

	if got := len(rec.all()); got != 0 {
		t.Errorf("the API got %d requests after the end of the call, want 0", got)
	}
}

type stalledSource struct{}

func (stalledSource) Token(ctx context.Context) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}

func TestATokenSourceThatDoesNotAnswerEndsAtTheTimeLimitWithNoRequest(t *testing.T) {
	t.Parallel()

	api, rec := newAPI(t, respondJSON(http.StatusOK, `{"items":[]}`))

	client, err := krciapi.New(api.URL, stalledSource{})
	if err != nil {
		t.Fatal(err)
	}

	client.SetTimeLimit(100 * time.Millisecond)

	err = callWithin(t, client, listPipelineRuns)

	apiErr, ok := errors.AsType[*krciapi.Error](err)
	if !ok {
		t.Fatalf("error = %v, want *krciapi.Error", err)
	}

	if reason, _ := serverError(t, apiErr.Object); reason != "token_unavailable" {
		t.Errorf("reason = %q, want token_unavailable", reason)
	}

	if got := len(rec.all()); got != 0 {
		t.Errorf("the API got %d requests, want 0", got)
	}
}

func TestATokenSourceThatTheCallerCancelsReturnsTheContextError(t *testing.T) {
	t.Parallel()

	client, err := krciapi.New("https://krci.example.com", stalledSource{})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := client.Call(ctx, listPipelineRuns); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}

func TestA3xxResponseWithAnAPIErrorBodyGivesAPIResponseInvalid(t *testing.T) {
	t.Parallel()

	const envelope = `{"error":{"code":"NOT_FOUND","reason":"project_not_found","message":"page-of-an-ingress"}}`

	tests := map[string]struct {
		status   int
		location string
	}{
		"redirect outside the routes of the API": {http.StatusFound, "/landing"},
		"multiple choices with no location":      {http.StatusMultipleChoices, ""},
		"not modified":                           {http.StatusNotModified, ""},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			api, _ := newAPI(t, func(w http.ResponseWriter, _ *http.Request) {
				if tt.location != "" {
					w.Header().Set("Location", tt.location)
				}

				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(envelope))
			})
			client := newClient(t, api.URL, staticSource(t, tokenValue))

			reason, message := serverError(t, callError(t, client, listPipelineRuns))

			want := fmt.Sprintf("The address %s returned HTTP %d and no KubeRocketCI API response.", api.URL, tt.status)
			if reason != "api_response_invalid" || message != want {
				t.Errorf("error = %q %q\nwant api_response_invalid %q", reason, message, want)
			}
		})
	}
}

func listPipelineRuns(ctx context.Context, api restapi.ClientInterface) (*http.Response, error) {
	return api.PipelineRunList(ctx, &restapi.PipelineRunListParams{})
}

func TestEachCallGoesToRestV1WithTheTokenOfTheCaller(t *testing.T) {
	t.Parallel()

	calls := map[string]krciapi.Request{
		"GET /rest/v1/pipelineruns": listPipelineRuns,
		"GET /rest/v1/pipelineruns/demo-build-1": func(ctx context.Context, api restapi.ClientInterface) (*http.Response, error) {
			return api.PipelineRunGet(ctx, "demo-build-1", &restapi.PipelineRunGetParams{})
		},
		"GET /rest/v1/pipelineruns/demo-build-1/logs": func(ctx context.Context, api restapi.ClientInterface) (*http.Response, error) {
			return api.PipelineRunLogs(ctx, "demo-build-1", &restapi.PipelineRunLogsParams{Task: "build"})
		},
		"POST /rest/v1/projects/demo/branches/main/builds": buildPipelineRun,
		"POST /rest/v1/pipelineruns": func(ctx context.Context, api restapi.ClientInterface) (*http.Response, error) {
			return api.PipelineRunStart(ctx, restapi.PipelineRunStartJSONRequestBody{Pipeline: "demo-tests"})
		},
		"PATCH /rest/v1/pipelineruns/demo-build-1": func(ctx context.Context, api restapi.ClientInterface) (*http.Response, error) {
			return api.PipelineRunUpdate(ctx, "demo-build-1", restapi.PipelineRunUpdateJSONRequestBody{State: restapi.Stopped})
		},
	}

	for _, address := range []string{"", "/", "/portal", "/portal/"} {
		for want, call := range calls {
			t.Run(address+" "+want, func(t *testing.T) {
				t.Parallel()

				api, rec := newAPI(t, respondJSON(http.StatusOK, `{"items":[]}`))
				client := newClient(t, api.URL+address, staticSource(t, tokenValue))

				if _, err := client.Call(t.Context(), call); err != nil {
					t.Fatalf("call: %v", err)
				}

				requests := rec.all()
				if len(requests) != 1 {
					t.Fatalf("the API got %d requests, want 1", len(requests))
				}

				prefix := strings.TrimRight(address, "/")
				method, path, _ := strings.Cut(want, " ")

				if got := requests[0]; got.Method != method || got.URL.Path != prefix+path {
					t.Errorf("request = %s %s, want %s %s", got.Method, got.URL.Path, method, prefix+path)
				}

				if got := requests[0].Header.Get("Authorization"); got != "Bearer "+tokenValue {
					t.Errorf("Authorization = %q, want the bearer of the Caller", got)
				}
			})
		}
	}
}

func TestASuccessIsTheAPIResponseAsCompactJSON(t *testing.T) {
	t.Parallel()

	api, _ := newAPI(t, respondJSON(http.StatusOK, `{
		"items": [
			{"name": "demo-review-7", "changeNumber": "42", "commitSha": null, "newField": {"a": [1, 2]}}
		],
		"nextCursor": null,
		"archive": "ready"
	}`))
	client := newClient(t, api.URL, staticSource(t, tokenValue))

	got, err := client.Call(t.Context(), listPipelineRuns)
	if err != nil {
		t.Fatalf("call: %v", err)
	}

	const want = `{"items":[{"name":"demo-review-7","changeNumber":"42","commitSha":null,"newField":{"a":[1,2]}}],` +
		`"nextCursor":null,"archive":"ready"}`

	if string(got) != want {
		t.Errorf("result = %s\nwant     %s", got, want)
	}
}

func callError(t *testing.T, client *krciapi.Client, request krciapi.Request) json.RawMessage {
	t.Helper()

	result, err := client.Call(t.Context(), request)
	if err == nil {
		t.Fatalf("call = %s, want an error", result)
	}

	var apiErr *krciapi.Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("error = %T %v, want *krciapi.Error", err, err)
	}

	if strings.Contains(err.Error(), tokenValue) || strings.Contains(string(apiErr.Object), tokenValue) {
		t.Errorf("the error contains the token: %v", err)
	}

	return apiErr.Object
}

func serverError(t *testing.T, object json.RawMessage) (reason, message string) {
	t.Helper()

	var fields map[string]string
	if err := json.Unmarshal(object, &fields); err != nil {
		t.Fatalf("error object %s: %v", object, err)
	}

	if len(fields) != 2 || fields["reason"] == "" || fields["message"] == "" {
		t.Errorf("error object = %s, want the two fields reason and message", object)
	}

	return fields["reason"], fields["message"]
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()

	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func bearers(rec *recorder) []string {
	requests := rec.all()
	got := make([]string, 0, len(requests))

	for _, req := range requests {
		got = append(got, req.Header.Get("Authorization"))
	}

	return got
}

func TestTheTokenFileIsReadBeforeEachCall(t *testing.T) {
	t.Parallel()

	api, rec := newAPI(t, respondJSON(http.StatusOK, `{"items":[]}`))
	tokenFile := filepath.Join(t.TempDir(), "token")
	client := newClient(t, api.URL, token.File(tokenFile))

	for _, content := range []string{"first-token\n", "  \n second-token \r\n\n"} {
		writeFile(t, tokenFile, content)

		if _, err := client.Call(t.Context(), listPipelineRuns); err != nil {
			t.Fatalf("call with the token file %q: %v", content, err)
		}
	}

	want := []string{"Bearer first-token", "Bearer second-token"}
	if got := bearers(rec); !slices.Equal(got, want) {
		t.Errorf("bearers = %q, want %q", got, want)
	}
}

func TestATokenFileWithNoTokenGivesTokenUnavailableAndNoRequest(t *testing.T) {
	t.Parallel()

	const fileContent = "first-line-of-two\nsecond-line-of-two"

	tests := map[string]func(t *testing.T, path string){
		"empty file":           func(t *testing.T, path string) { writeFile(t, path, "") },
		"whitespace only":      func(t *testing.T, path string) { writeFile(t, path, " \n\t\r\n") },
		"no file":              func(*testing.T, string) {},
		"directory":            func(t *testing.T, path string) { _ = os.Mkdir(path, 0o700) },
		"more than one token":  func(t *testing.T, path string) { writeFile(t, path, fileContent) },
		"control character":    func(t *testing.T, path string) { writeFile(t, path, "first-line-of-two\x00second") },
		"header in the middle": func(t *testing.T, path string) { writeFile(t, path, "first-line-of-two\r\nX-Other: 1") },
	}

	for name, prepare := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			api, rec := newAPI(t, respondJSON(http.StatusOK, `{"items":[]}`))
			tokenFile := filepath.Join(t.TempDir(), "token")
			client := newClient(t, api.URL, token.File(tokenFile))

			prepare(t, tokenFile)

			reason, message := serverError(t, callError(t, client, listPipelineRuns))

			if reason != "token_unavailable" {
				t.Errorf("reason = %q, want token_unavailable", reason)
			}

			if !strings.Contains(message, "file") {
				t.Errorf("message = %q, want it to name the file", message)
			}

			if strings.Contains(message, "first-line-of-two") {
				t.Errorf("message = %q, want no content of the token file", message)
			}

			if got := len(rec.all()); got != 0 {
				t.Errorf("the API got %d requests, want 0", got)
			}
		})
	}
}

func TestTheServerKeepsNoTokenOfAnEarlierRead(t *testing.T) {
	t.Parallel()

	api, rec := newAPI(t, respondJSON(http.StatusOK, `{"items":[]}`))
	tokenFile := filepath.Join(t.TempDir(), "token")
	client := newClient(t, api.URL, token.File(tokenFile))

	writeFile(t, tokenFile, "first-token")

	if _, err := client.Call(t.Context(), listPipelineRuns); err != nil {
		t.Fatalf("call with a token file: %v", err)
	}

	writeFile(t, tokenFile, "")

	if reason, _ := serverError(t, callError(t, client, listPipelineRuns)); reason != "token_unavailable" {
		t.Errorf("reason after the file became empty = %q, want token_unavailable", reason)
	}

	writeFile(t, tokenFile, "third-token")

	if _, err := client.Call(t.Context(), listPipelineRuns); err != nil {
		t.Fatalf("call after the file got a token again: %v", err)
	}

	want := []string{"Bearer first-token", "Bearer third-token"}
	if got := bearers(rec); !slices.Equal(got, want) {
		t.Errorf("bearers = %q, want %q", got, want)
	}
}

func TestAnAPIErrorIsTheErrorObjectUnchanged(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		status int
		body   string
		want   string
	}{
		"401 with the renewal instruction": {
			status: http.StatusUnauthorized,
			body: `{"error": {"code": "UNAUTHORIZED", "reason": "unauthenticated",
				"message": "The token is expired. Give the client a new token and call again."}}`,
			want: `{"code":"UNAUTHORIZED","reason":"unauthenticated",` +
				`"message":"The token is expired. Give the client a new token and call again."}`,
		},
		"403": {
			status: http.StatusForbidden,
			body:   `{"error":{"code":"FORBIDDEN","reason":"permission_denied","message":"The Caller has no permission to list PipelineRuns in the namespace krci."}}`,
			want:   `{"code":"FORBIDDEN","reason":"permission_denied","message":"The Caller has no permission to list PipelineRuns in the namespace krci."}`,
		},
		"400": {
			status: http.StatusBadRequest,
			body:   `{"error":{"code":"BAD_REQUEST","reason":"invalid_input","message":"limit must be from 1 to 50."}}`,
			want:   `{"code":"BAD_REQUEST","reason":"invalid_input","message":"limit must be from 1 to 50."}`,
		},
		"409": {
			status: http.StatusConflict,
			body:   `{"error":{"code":"CONFLICT","reason":"build_in_progress","message":"The Build run demo-build-9 in the namespace krci is in progress."}}`,
			want:   `{"code":"CONFLICT","reason":"build_in_progress","message":"The Build run demo-build-9 in the namespace krci is in progress."}`,
		},
		"platform fault with no reason": {
			status: http.StatusGatewayTimeout,
			body:   `{"error":{"code":"GATEWAY_TIMEOUT","message":"Gateway Timeout"}}`,
			want:   `{"code":"GATEWAY_TIMEOUT","message":"Gateway Timeout"}`,
		},
		"field that the contract copy does not have": {
			status: http.StatusNotFound,
			body:   `{"error":{"message":"No PipelineRun demo-build-1 in the namespace krci.","details":{"name":"demo-build-1"},"reason":"pipelinerun_not_found","code":"NOT_FOUND"},"requestId":"1"}`,
			want:   `{"message":"No PipelineRun demo-build-1 in the namespace krci.","details":{"name":"demo-build-1"},"reason":"pipelinerun_not_found","code":"NOT_FOUND"}`,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			api, _ := newAPI(t, respondJSON(tt.status, tt.body))
			client := newClient(t, api.URL, staticSource(t, tokenValue))

			if got := callError(t, client, listPipelineRuns); string(got) != tt.want {
				t.Errorf("error object = %s\nwant           %s", got, tt.want)
			}
		})
	}
}

func TestAnAPIAnswerWith503CausesOneRequest(t *testing.T) {
	t.Parallel()

	api, rec := newAPI(t, respondJSON(http.StatusServiceUnavailable,
		`{"error":{"code":"SERVICE_UNAVAILABLE","reason":"archive_unreachable","message":"The run history does not answer."}}`))
	client := newClient(t, api.URL, staticSource(t, tokenValue))

	const want = `{"code":"SERVICE_UNAVAILABLE","reason":"archive_unreachable","message":"The run history does not answer."}`
	if got := callError(t, client, listPipelineRuns); string(got) != want {
		t.Errorf("error object = %s, want %s", got, want)
	}

	if got := len(rec.all()); got != 1 {
		t.Errorf("the API got %d requests, want 1", got)
	}
}

func TestAClosedPortGivesAPIUnreachable(t *testing.T) {
	t.Parallel()

	api, _ := newAPI(t, respondJSON(http.StatusOK, `{}`))
	address := api.URL
	api.Close()

	client := newClient(t, address, staticSource(t, tokenValue))

	reason, message := serverError(t, callError(t, client, listPipelineRuns))

	want := "The KubeRocketCI API at " + address + " does not answer. " +
		"Make sure that the address is correct and the network is available."
	if reason != "api_unreachable" || message != want {
		t.Errorf("error = %q %q\nwant api_unreachable %q", reason, message, want)
	}
}

func TestTheTimeLimitOfACallIs45Seconds(t *testing.T) {
	t.Parallel()

	client := newClient(t, "https://krci.example.com", staticSource(t, tokenValue))

	if got := client.TimeLimit(); got != 45*time.Second {
		t.Errorf("time limit = %v, want 45s", got)
	}
}

func TestATokenThatAHeaderCanHoldGoesToTheAPIUnchanged(t *testing.T) {
	t.Parallel()

	const odd = "not.a-jwt with\tspace=/+~"

	api, rec := newAPI(t, respondJSON(http.StatusUnauthorized,
		`{"error":{"code":"UNAUTHORIZED","reason":"unauthenticated","message":"The token is not valid."}}`))
	client := newClient(t, api.URL, staticSource(t, odd))

	if _, err := client.Call(t.Context(), listPipelineRuns); err == nil {
		t.Fatal("call = nil error, want the 401 of the API")
	}

	if got := bearers(rec); !slices.Equal(got, []string{"Bearer " + odd}) {
		t.Errorf("bearers = %q, want %q", got, "Bearer "+odd)
	}
}

func TestNoFullResponseInTheTimeLimitGivesAPITimeoutAfterOneRequest(t *testing.T) {
	t.Parallel()

	tests := map[string]func(w http.ResponseWriter){
		"no answer": func(http.ResponseWriter) {},
		"headers and a part of the body": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"items":[`))
			w.(http.Flusher).Flush()
		},
	}

	for name, begin := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			release := make(chan struct{})
			api, rec := newAPI(t, func(w http.ResponseWriter, _ *http.Request) {
				begin(w)
				<-release
			})
			t.Cleanup(func() { close(release) })

			client := newClient(t, api.URL, staticSource(t, tokenValue))
			client.SetTimeLimit(100 * time.Millisecond)

			reason, message := serverError(t, callError(t, client, buildPipelineRun))

			const want = "The KubeRocketCI API gave no answer in 0.1 seconds."
			if reason != "api_timeout" || message != want {
				t.Errorf("error = %q %q\nwant api_timeout %q", reason, message, want)
			}

			if got := len(rec.all()); got != 1 {
				t.Errorf("the API got %d requests, want 1", got)
			}
		})
	}
}

func TestABodyThatIsNoAPIResponseGivesAPIResponseInvalid(t *testing.T) {
	t.Parallel()

	const page = "<!doctype html><html><body>page-of-an-ingress</body></html>"

	tests := map[string]struct {
		status      int
		contentType string
		body        string
	}{
		"HTML page of a web UI":            {http.StatusOK, "text/html", page},
		"HTML page of an ingress":          {http.StatusBadGateway, "text/html", page},
		"HTML page with a JSON type":       {http.StatusOK, "application/json", page},
		"plain text":                       {http.StatusNotFound, "text/plain", "404 page-of-an-ingress not found"},
		"no body":                          {http.StatusOK, "application/json", ""},
		"JSON null":                        {http.StatusOK, "application/json", "null"},
		"JSON list":                        {http.StatusOK, "application/json", `["page-of-an-ingress"]`},
		"JSON text":                        {http.StatusOK, "application/json", `"page-of-an-ingress"`},
		"cut JSON":                         {http.StatusOK, "application/json", `{"items":[{"name":"page-of-an-ingress"`},
		"two JSON values":                  {http.StatusOK, "application/json", `{"items":[]}{"page-of-an-ingress":1}`},
		"error of another service":         {http.StatusNotFound, "application/json", `{"message":"page-of-an-ingress"}`},
		"error that is text":               {http.StatusBadRequest, "application/json", `{"error":"page-of-an-ingress"}`},
		"error with no message":            {http.StatusInternalServerError, "application/json", `{"error":{"code":"page-of-an-ingress"}}`},
		"error with no error code":         {http.StatusInternalServerError, "application/json", `{"error":{"message":"page-of-an-ingress"}}`},
		"redirect with no location":        {http.StatusFound, "text/html", page},
		"success of the API as an error":   {http.StatusInternalServerError, "application/json", `{"items":["page-of-an-ingress"]}`},
		"no content where a body is due":   {http.StatusNoContent, "", ""},
		"error object with a wrong type":   {http.StatusForbidden, "application/json", `{"error":{"code":403,"message":"page-of-an-ingress"}}`},
		"error body that echoes the token": {http.StatusUnauthorized, "text/html", "<html>page-of-an-ingress Bearer " + tokenValue + "</html>"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			api, rec := newAPI(t, func(w http.ResponseWriter, _ *http.Request) {
				if tt.contentType != "" {
					w.Header().Set("Content-Type", tt.contentType)
				}

				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})
			client := newClient(t, api.URL, staticSource(t, tokenValue))

			reason, message := serverError(t, callError(t, client, listPipelineRuns))

			want := fmt.Sprintf("The address %s returned HTTP %d and no KubeRocketCI API response.", api.URL, tt.status)
			if reason != "api_response_invalid" || message != want {
				t.Errorf("error = %q %q\nwant api_response_invalid %q", reason, message, want)
			}

			if got := len(rec.all()); got != 1 {
				t.Errorf("the API got %d requests, want 1", got)
			}
		})
	}
}

func TestABodyOverTheSizeLimitGivesAPIResponseInvalid(t *testing.T) {
	t.Parallel()

	body := `{"text":"` + strings.Repeat("a", 8<<20) + `"}`
	api, _ := newAPI(t, respondJSON(http.StatusOK, body))
	client := newClient(t, api.URL, staticSource(t, tokenValue))

	if reason, _ := serverError(t, callError(t, client, listPipelineRuns)); reason != "api_response_invalid" {
		t.Errorf("reason = %q, want api_response_invalid", reason)
	}
}

func buildPipelineRun(ctx context.Context, api restapi.ClientInterface) (*http.Response, error) {
	return api.PipelineRunBuild(ctx, "demo", "main", restapi.PipelineRunBuildJSONRequestBody{Namespace: new("krci")})
}

func TestARedirectToAnotherOriginIsNotFollowed(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		status   int
		call     krciapi.Request
		hostName string
	}{
		"different host name, GET": {
			status:   http.StatusFound,
			call:     listPipelineRuns,
			hostName: "localhost",
		},
		"different host name, POST that a 307 sends again": {
			status:   http.StatusTemporaryRedirect,
			call:     buildPipelineRun,
			hostName: "localhost",
		},
		"different host name, POST that a 308 sends again": {
			status:   http.StatusPermanentRedirect,
			call:     buildPipelineRun,
			hostName: "localhost",
		},
		"same host name, different port": {
			status:   http.StatusTemporaryRedirect,
			call:     buildPipelineRun,
			hostName: "127.0.0.1",
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			other, otherRec := newAPI(t, respondJSON(http.StatusOK, `{"items":[]}`))
			target := strings.Replace(other.URL, "127.0.0.1", tt.hostName, 1) + "/rest/v1/projects/demo/branches/main/builds"

			api, apiRec := newAPI(t, func(w http.ResponseWriter, req *http.Request) {
				http.Redirect(w, req, target, tt.status)
			})
			client := newClient(t, api.URL, staticSource(t, tokenValue))

			reason, message := serverError(t, callError(t, client, tt.call))

			want := fmt.Sprintf("The address %s returned HTTP %d and no KubeRocketCI API response.", api.URL, tt.status)
			if reason != "api_response_invalid" || message != want {
				t.Errorf("error = %q %q\nwant api_response_invalid %q", reason, message, want)
			}

			if got := bearers(apiRec); !slices.Equal(got, []string{"Bearer " + tokenValue}) {
				t.Errorf("bearers at the API = %q, want the token once", got)
			}

			if got := len(otherRec.all()); got != 0 {
				t.Errorf("the redirect target got %d requests, want 0", got)
			}
		})
	}
}

func TestARedirectOutsideTheRoutesOfTheAPIIsNotFollowed(t *testing.T) {
	t.Parallel()

	for _, target := range []string{"/landing", "/rest/v2/pipelineruns", "/rest/v1/../landing", "/rest/v1%2F..%2F..%2Flanding"} {
		t.Run(target, func(t *testing.T) {
			t.Parallel()

			api, rec := newAPI(t, func(w http.ResponseWriter, req *http.Request) {
				if !strings.HasSuffix(req.URL.Path, "/builds") {
					respondJSON(http.StatusOK, `{"items":[]}`)(w, req)
					return
				}

				http.Redirect(w, req, target, http.StatusTemporaryRedirect)
			})
			client := newClient(t, api.URL, staticSource(t, tokenValue))

			if reason, _ := serverError(t, callError(t, client, buildPipelineRun)); reason != "api_response_invalid" {
				t.Errorf("reason = %q, want api_response_invalid", reason)
			}

			if got := len(rec.all()); got != 1 {
				t.Errorf("the API got %d requests, want 1", got)
			}
		})
	}
}

func TestARedirectInsideTheRoutesOfTheAPIKeepsTheToken(t *testing.T) {
	t.Parallel()

	api, rec := newAPI(t, func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/rest/v1/moved" {
			respondJSON(http.StatusOK, `{"items":[]}`)(w, req)
			return
		}

		http.Redirect(w, req, "/rest/v1/moved", http.StatusFound)
	})
	client := newClient(t, api.URL, staticSource(t, tokenValue))

	if _, err := client.Call(t.Context(), listPipelineRuns); err != nil {
		t.Fatalf("call: %v", err)
	}

	want := []string{"Bearer " + tokenValue, "Bearer " + tokenValue}
	if got := bearers(rec); !slices.Equal(got, want) {
		t.Errorf("bearers = %q, want the token on the two requests", got)
	}
}

func TestARedirectLoopEndsWithAPIResponseInvalid(t *testing.T) {
	t.Parallel()

	api, rec := newAPI(t, func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, req.URL.Path, http.StatusFound)
	})
	client := newClient(t, api.URL, staticSource(t, tokenValue))

	if reason, _ := serverError(t, callError(t, client, listPipelineRuns)); reason != "api_response_invalid" {
		t.Errorf("reason = %q, want api_response_invalid", reason)
	}

	if got := len(rec.all()); got > 11 {
		t.Errorf("the API got %d requests, want 11 at most", got)
	}
}

func TestARedirectThatChangesTheMethodOfAMutatingCallIsNotFollowed(t *testing.T) {
	t.Parallel()

	calls := map[string]struct {
		call   krciapi.Request
		target string
	}{
		"POST": {
			call: func(ctx context.Context, api restapi.ClientInterface) (*http.Response, error) {
				return api.PipelineRunStart(ctx, restapi.PipelineRunStartJSONRequestBody{Pipeline: "demo-tests"})
			},
			target: "/rest/v1/pipelineruns",
		},
		"PATCH": {
			call: func(ctx context.Context, api restapi.ClientInterface) (*http.Response, error) {
				return api.PipelineRunUpdate(ctx, "demo-build-1", restapi.PipelineRunUpdateJSONRequestBody{State: restapi.Stopped})
			},
			target: "/rest/v1/pipelineruns/demo-build-1",
		},
	}

	for method, tt := range calls {
		for _, status := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther} {
			t.Run(fmt.Sprintf("%s answered with %d", method, status), func(t *testing.T) {
				t.Parallel()

				api, rec := newAPI(t, func(w http.ResponseWriter, req *http.Request) {
					if req.Method == http.MethodGet {
						respondJSON(http.StatusOK, `{"kind":"PipelineRun","name":"demo-build-1"}`)(w, req)
						return
					}

					http.Redirect(w, req, tt.target, status)
				})
				client := newClient(t, api.URL, staticSource(t, tokenValue))

				if reason, _ := serverError(t, callError(t, client, tt.call)); reason != "api_response_invalid" {
					t.Errorf("reason = %q, want api_response_invalid", reason)
				}

				if got := len(rec.all()); got != 1 {
					t.Errorf("the API got %d requests, want 1", got)
				}
			})
		}
	}
}

func TestACallThatTheCallerCancelsReturnsTheContextError(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	started := make(chan struct{})
	api, _ := newAPI(t, func(http.ResponseWriter, *http.Request) {
		close(started)
		<-release
	})
	t.Cleanup(func() { close(release) })

	client := newClient(t, api.URL, staticSource(t, tokenValue))

	ctx, cancel := context.WithCancel(t.Context())

	go func() {
		<-started
		cancel()
	}()

	_, err := client.Call(ctx, listPipelineRuns)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}

	if err != nil && strings.Contains(err.Error(), tokenValue) {
		t.Errorf("the error contains the token: %v", err)
	}
}

func reasonTags(t *testing.T) map[string]bool {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join("openapi", "spec.json"))
	if err != nil {
		t.Fatal(err)
	}

	var spec any
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}

	tags := map[string]bool{}
	add := func(values any) {
		list, _ := values.([]any)
		for _, value := range list {
			if tag, ok := value.(string); ok {
				tags[tag] = true
			}
		}
	}

	var walk func(node any)
	walk = func(node any) {
		switch node := node.(type) {
		case map[string]any:
			add(node["x-krci-reasons"])

			if properties, ok := node["properties"].(map[string]any); ok {
				if reason, ok := properties["reason"].(map[string]any); ok {
					add(reason["enum"])
				}
			}

			for _, child := range node {
				walk(child)
			}
		case []any:
			for _, child := range node {
				walk(child)
			}
		}
	}
	walk(spec)

	return tags
}

func TestNoTagOfTheServerIsATagOfTheContractCopy(t *testing.T) {
	t.Parallel()

	contract := reasonTags(t)
	for _, known := range []string{"unauthenticated", "permission_denied", "build_in_progress", "project_not_found"} {
		if !contract[known] {
			t.Fatalf("the contract copy has no tag %q: the tag search is wrong", known)
		}
	}

	for _, tag := range []string{
		"token_unavailable", "api_unreachable", "api_timeout", "api_response_invalid", "api_version_mismatch",
	} {
		if contract[tag] {
			t.Errorf("the server tag %q is a tag of the contract copy", tag)
		}
	}
}
