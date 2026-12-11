//go:build unix

package krciapi_test

import (
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/KubeRocketCI/krci-mcp-server/internal/krciapi"
	"github.com/KubeRocketCI/krci-mcp-server/internal/token"
)

func TestATokenFileThatIsAPipeWithNoWriterGivesTokenUnavailableAndNoRequest(t *testing.T) {
	t.Parallel()

	api, rec := newAPI(t, respondJSON(http.StatusOK, `{"items":[]}`))
	tokenFile := filepath.Join(t.TempDir(), "token")

	if err := syscall.Mkfifo(tokenFile, 0o600); err != nil {
		t.Fatalf("make the pipe: %v", err)
	}

	client := newClient(t, api.URL, token.File(tokenFile))

	err := callWithin(t, client, listPipelineRuns)

	apiErr, ok := errors.AsType[*krciapi.Error](err)
	if !ok {
		t.Fatalf("error = %v, want *krciapi.Error", err)
	}

	reason, message := serverError(t, apiErr.Object)
	if reason != "token_unavailable" || !strings.Contains(message, "not a regular file") {
		t.Errorf("error = %q %q, want token_unavailable for a file that is not regular", reason, message)
	}

	if got := len(rec.all()); got != 0 {
		t.Errorf("the API got %d requests, want 0", got)
	}
}
