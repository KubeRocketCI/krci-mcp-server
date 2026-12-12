package mcpserver_test

import (
	"bytes"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/KubeRocketCI/krci-mcp-server/internal/apistub"
)

const pipelineRunsPath = "/rest/v1/pipelineruns"

// numberFields are the tool input fields that the API takes as numbers in the query.
var numberFields = map[string]bool{"limit": true, "lines": true}

func fixedFiles(t *testing.T) *apistub.Stub {
	t.Helper()

	stub, err := apistub.New(apistub.Fixtures())
	if err != nil {
		t.Fatal(err)
	}

	return stub
}

func serveScenario(t *testing.T, name string) (*httptest.Server, *apistub.Stub) {
	t.Helper()

	stub := fixedFiles(t)
	if err := stub.Select(name); err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(stub)
	t.Cleanup(server.Close)

	return server, stub
}

func toolCall(t *testing.T, route apistub.Route, rawQuery string) (tool string, arguments map[string]any) {
	t.Helper()

	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		t.Fatal(err)
	}

	arguments = map[string]any{}

	for field, values := range query {
		if !numberFields[field] {
			arguments[field] = values[0]
			continue
		}

		number, err := strconv.Atoi(values[0])
		if err != nil {
			t.Fatal(err)
		}

		arguments[field] = number
	}

	rest := strings.TrimPrefix(route.Path, pipelineRunsPath)

	switch {
	case route.Method == http.MethodPost && rest == "/build":
		// The body fields of the route have the names of the tool input fields.
		arguments = maps.Clone(validCalls["krci_start_build"])
		maps.Copy(arguments, route.Body)

		return "krci_start_build", arguments
	case route.Method != http.MethodGet:
		t.Fatalf("no tool for the route %s %s", route.Method, route.Path)
	case rest == "":
		return "krci_list_pipeline_runs", arguments
	}

	if name, ok := strings.CutSuffix(rest, "/logs"); ok {
		arguments["name"] = strings.TrimPrefix(name, "/")

		return "krci_get_pipeline_run_logs", arguments
	}

	arguments["name"] = strings.TrimPrefix(rest, "/")

	return "krci_get_pipeline_run", arguments
}

func TestEachFixedFileGoesToTheCallerThroughItsTool(t *testing.T) {
	t.Parallel()

	scenarios := fixedFiles(t).Scenarios()
	if len(scenarios) == 0 {
		t.Fatal("no scenario in the fixed files")
	}

	for _, scenario := range scenarios {
		t.Run(scenario.Name, func(t *testing.T) {
			t.Parallel()

			server, stub := serveScenario(t, scenario.Name)
			session := connect(t, server.URL, staticSource(t))

			for _, route := range scenario.Routes {
				wantError := route.Status >= http.StatusBadRequest

				wants := make([]string, len(route.Bodies()))
				for i, body := range route.Bodies() {
					wants[i] = resultText(t, body, wantError)
				}

				for _, query := range route.Queries {
					// Each query of the route starts at the first file.
					if err := stub.Select(scenario.Name); err != nil {
						t.Fatal(err)
					}

					tool, arguments := toolCall(t, route, query)

					for i, want := range wants {
						result := callTool(t, session, tool, arguments)

						if got := text(t, result); got != want {
							t.Errorf("%s: %s %v: text = %.300s\nwant %.300s", route.Files[i], tool, arguments, got, want)
						}

						if result.IsError != wantError {
							t.Errorf("%s: %s %v: isError = %v, want %v", route.Files[i], tool, arguments, result.IsError, wantError)
						}
					}
				}
			}
		})
	}
}

func resultText(t *testing.T, body []byte, isError bool) string {
	t.Helper()

	if isError {
		var envelope struct {
			Error json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal(body, &envelope); err != nil {
			t.Fatal(err)
		}

		body = envelope.Error
	}

	var compact bytes.Buffer
	if err := json.Compact(&compact, body); err != nil {
		t.Fatal(err)
	}

	return compact.String()
}

func TestABuildWithAParamThatTheAPISetsIsTheRefusalThatNamesTheParam(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "build-managed-param")
	session := connect(t, server.URL, staticSource(t))

	code, reason, message := serverError(t, callTool(t, session, "krci_start_build", map[string]any{
		"project": "my-app", "branch": "main",
		"params": map[string]any{"git-source-url": "git@gitlab.example.com:other/repo.git"},
	}))

	wantMessage := "The parameter git-source-url comes from the Project and the Branch. Remove it from the request."
	if code != "BAD_REQUEST" || reason != "managed_param_override" || message != wantMessage {
		t.Errorf("error = %q %q %q, want BAD_REQUEST managed_param_override %q", code, reason, message, wantMessage)
	}
}

func TestAWrongProjectOrBranchNameIsAnErrorThatNamesIt(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		scenario    string
		tool        string
		arguments   map[string]any
		wantReason  string
		wantMessage string
	}{
		{"build of a wrong Project", "wrong-project", "krci_start_build",
			map[string]any{"project": "my-ap", "branch": "main"},
			"codebase_not_found", "The namespace team-a has no Project my-ap."},
		{"build of a wrong Branch", "wrong-branch", "krci_start_build",
			map[string]any{"project": "my-app", "branch": "mian"},
			"codebase_branch_not_found", "The Project my-app has no Branch mian."},
		{"list of a wrong Project", "wrong-names", "krci_list_pipeline_runs",
			map[string]any{"project": "my-ap", "changeNumber": "4", "type": "review"},
			"codebase_not_found", "The namespace team-a has no Project my-ap."},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server, _ := serveScenario(t, tt.scenario)
			session := connect(t, server.URL, staticSource(t))

			code, reason, message := serverError(t, callTool(t, session, tt.tool, tt.arguments))
			if code != "NOT_FOUND" || reason != tt.wantReason || message != tt.wantMessage {
				t.Errorf("error = %q %q %q, want NOT_FOUND %q %q", code, reason, message, tt.wantReason, tt.wantMessage)
			}
		})
	}
}
