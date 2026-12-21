package apistub_test

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/KubeRocketCI/krci-mcp-server/internal/apistub"
)

var conflictRun = regexp.MustCompile(`the PipelineRun (\S+) in the namespace (\S+)\.`)

func TestTheDeployInProgressScenarioAnswersTheReadOfTheRunThatTheConflictNames(t *testing.T) {
	t.Parallel()

	fixtures := apistub.Fixtures()

	conflict, err := fs.ReadFile(fixtures, "deploy-latest-in-progress/deploy-409.json")
	if err != nil {
		t.Fatal(err)
	}

	named := conflictRun.FindSubmatch(conflict)
	if named == nil {
		t.Fatalf("the conflict answer names no PipelineRun: %s", conflict)
	}

	run, namespace := string(named[1]), string(named[2])

	server := httptest.NewServer(fixedFiles(t))
	t.Cleanup(server.Close)

	if status, body := post(t, server.URL+"/stub/scenario/deploy-latest-in-progress", ""); status != http.StatusOK {
		t.Fatalf("scenario call = %d %s", status, body)
	}

	captured := map[string]string{
		"basic": "deploy-and-verify/run-1-running-basic.json",
		"full":  "deploy-and-verify/run-1-running.json",
	}

	for view, file := range captured {
		want, err := fs.ReadFile(fixtures, file)
		if err != nil {
			t.Fatal(err)
		}

		for _, query := range []string{"view=" + view, "namespace=" + namespace + "&view=" + view} {
			status, body := call(t, http.MethodGet, server.URL+"/rest/v1/pipelineruns/"+run+"?"+query)
			if status != http.StatusOK || body != string(want) {
				t.Errorf("GET %s?%s = %d %s, want 200 with the bytes of %s", run, query, status, body, file)
			}
		}
	}
}
