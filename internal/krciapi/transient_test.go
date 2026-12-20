package krciapi_test

import (
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/KubeRocketCI/krci-mcp-server/internal/krciapi"
)

func callErrorOf(t *testing.T, client *krciapi.Client) *krciapi.Error {
	t.Helper()

	_, err := client.Call(t.Context(), listPipelineRuns)

	callErr, ok := errors.AsType[*krciapi.Error](err)
	if !ok {
		t.Fatalf("error = %T %v, want *krciapi.Error", err, err)
	}

	return callErr
}

func TestAnAnswerWithAStatusOfABusyOrUnreachablePortalIsATransientError(t *testing.T) {
	t.Parallel()

	const apiBody = `{"error":{"code":"SOME_CODE","message":"Some message."}}`

	tests := []struct {
		status    int
		body      string
		transient bool
	}{
		{http.StatusTooManyRequests, apiBody, true},
		{http.StatusBadGateway, apiBody, true},
		{http.StatusServiceUnavailable, apiBody, true},
		{http.StatusGatewayTimeout, apiBody, true},
		{http.StatusBadGateway, `<html>502 Bad Gateway</html>`, true},
		{http.StatusServiceUnavailable, `<html>503 Service Unavailable</html>`, true},
		{http.StatusBadRequest, apiBody, false},
		{http.StatusUnauthorized, apiBody, false},
		{http.StatusForbidden, apiBody, false},
		{http.StatusNotFound, apiBody, false},
		{http.StatusInternalServerError, apiBody, false},
		{http.StatusOK, `[]`, false},
	}

	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.status)+" "+tt.body, func(t *testing.T) {
			t.Parallel()

			api, _ := newAPI(t, respondJSON(tt.status, tt.body))
			client := newClient(t, api.URL, staticSource(t, tokenValue))

			if got := callErrorOf(t, client).Transient(); got != tt.transient {
				t.Errorf("Transient() = %v, want %v", got, tt.transient)
			}
		})
	}
}

func TestAnAPITimeoutIsATransientError(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	api, _ := newAPI(t, func(http.ResponseWriter, *http.Request) { <-release })
	t.Cleanup(func() { close(release) })

	client := newClient(t, api.URL, staticSource(t, tokenValue))
	client.SetTimeLimit(100 * time.Millisecond)

	if callErr := callErrorOf(t, client); !callErr.Transient() {
		t.Errorf("Transient() = false for %s, want true", callErr.Object)
	}
}

func TestAClosedPortIsNoTransientError(t *testing.T) {
	t.Parallel()

	api, _ := newAPI(t, respondJSON(http.StatusOK, `{}`))
	address := api.URL
	api.Close()

	if callErr := callErrorOf(t, newClient(t, address, staticSource(t, tokenValue))); callErr.Transient() {
		t.Errorf("Transient() = true for %s, want false", callErr.Object)
	}
}
