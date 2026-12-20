package krciapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/KubeRocketCI/krci-mcp-server/internal/token"
)

// No tag equals a reason tag of the API contract.
const (
	reasonTokenUnavailable   = "token_unavailable"
	reasonAPIUnreachable     = "api_unreachable"
	reasonAPITimeout         = "api_timeout"
	reasonAPIResponseInvalid = "api_response_invalid"
	reasonAPIVersionMismatch = "api_version_mismatch"
)

// Object is compact JSON: the error object of the API, unchanged, or an error of the server
// with reason and message and no error code. An error of the server holds no token,
// no request header and no response body.
type Error struct {
	Object json.RawMessage

	transient bool
}

func (e *Error) Error() string {
	return string(e.Object)
}

// Transient is true for an answer with the HTTP status 429, 502, 503 or 504, and for api_timeout.
func (e *Error) Transient() bool {
	return e.transient
}

func transientStatus(status int) bool {
	switch status {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func ownError(reason, message string) *Error {
	object, err := json.Marshal(struct {
		Reason  string `json:"reason"`
		Message string `json:"message"`
	}{Reason: reason, Message: message})
	if err != nil {
		panic(err) // unreachable: json.Marshal returns no error for a struct of two strings
	}

	return &Error{Object: object}
}

func tokenUnavailable(err error) *Error {
	message := "The token source gave no token."

	if unavailable, ok := errors.AsType[*token.UnavailableError](err); ok {
		message = unavailable.Message
	}

	return ownError(reasonTokenUnavailable, message)
}

func apiUnreachable(address string) *Error {
	return ownError(reasonAPIUnreachable, fmt.Sprintf(
		"The KubeRocketCI API at %s does not answer. Make sure that the address is correct and the network is available.",
		address,
	))
}

func apiTimeout(limit time.Duration) *Error {
	err := ownError(reasonAPITimeout, fmt.Sprintf(
		"The KubeRocketCI API gave no answer in %g seconds.",
		limit.Seconds(),
	))
	err.transient = true

	return err
}

// value is the JSON value of contractVersion; empty when the field is absent.
// A match: the major version of the contract copy and its minor version or a newer one.
// The patch version is not compared.
// The message holds the version of the API only when it is major.minor.patch.
func contractMismatch(address string, value json.RawMessage) *Error {
	var parsed any
	_ = json.Unmarshal(value, &parsed)

	portal, isText := parsed.(string)

	major, minor, ok := parseVersion(portal)
	if ok && major == contractMajor && minor >= contractMinor {
		return nil
	}

	need := fmt.Sprintf("This MCP server uses contract version %s and needs a KubeRocketCI API of contract version %d, "+
		"minor version %d or newer.", contractVersion, contractMajor, contractMinor)

	var message string

	switch {
	case parsed == nil || (isText && portal == ""):
		message = fmt.Sprintf("The KubeRocketCI API at %s gives no contract version. %s Update the KubeRocketCI Portal.",
			address, need)
	case !ok:
		message = fmt.Sprintf("The KubeRocketCI API at %s gives a contract version that is not in the form "+
			"major.minor.patch. %s Update the KubeRocketCI Portal or the MCP server to a matching contract version.",
			address, need)
	case major < contractMajor:
		message = fmt.Sprintf("The KubeRocketCI API at %s serves contract version %s. %s "+
			"Update the KubeRocketCI Portal, or use a release of the MCP server for contract version %d.",
			address, portal, need, major)
	case major == contractMajor:
		message = fmt.Sprintf("The KubeRocketCI API at %s serves contract version %s. %s Update the KubeRocketCI Portal.",
			address, portal, need)
	default:
		message = fmt.Sprintf("The KubeRocketCI API at %s serves contract version %s. %s Update the MCP server.",
			address, portal, need)
	}

	return ownError(reasonAPIVersionMismatch, message)
}

func apiResponseInvalid(address string, status int) *Error {
	err := ownError(reasonAPIResponseInvalid, fmt.Sprintf(
		"The address %s returned HTTP %d and no KubeRocketCI API response.",
		address, status,
	))
	err.transient = transientStatus(status)

	return err
}
