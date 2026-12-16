package mcpserver_test

import (
	"net/http"
	"strings"
	"testing"
)

type scaSummary struct {
	Status  string `json:"status"`
	Project *struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"project"`
	Metrics *struct {
		Critical        int `json:"critical"`
		High            int `json:"high"`
		Vulnerabilities int `json:"vulnerabilities"`
	} `json:"metrics"`
}

func TestAnSCAOverviewOfABranchWithADependencyTrackProjectGivesItsProjectAndCounts(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "sca")
	got := decodeResult[scaSummary](t, callTool(t, connect(t, server.URL, staticSource(t)), "krci_get_sca",
		map[string]any{"project": "my-app", "branch": "main"}))

	if got.Status != "OK" || got.Project == nil || got.Project.Name != "my-app" || got.Project.Version != "main" ||
		got.Metrics == nil || got.Metrics.Critical != 1 || got.Metrics.High != 1 || got.Metrics.Vulnerabilities != 4 {
		t.Errorf("overview = %+v, want OK, the project my-app main, 1 critical, 1 high, 4 vulnerabilities", got)
	}
}

func TestAnSCAOverviewOfABranchWithNoDependencyTrackProjectIsTheResultNoneNotAnError(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "sca")
	result := callTool(t, connect(t, server.URL, staticSource(t)), "krci_get_sca",
		map[string]any{"project": "my-app", "branch": "release/1.0"})

	if got, want := text(t, result), `{"status":"NONE"}`; result.IsError || got != want {
		t.Errorf("result = %s, isError %v; want %s, no isError", got, result.IsError, want)
	}
}

func TestAnSCAOverviewWhenDependencyTrackIsNotConfiguredIsTheErrorOfTheAPI(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "sca-unavailable")
	code, reason, message := serverError(t, callTool(t, connect(t, server.URL, staticSource(t)), "krci_get_sca",
		map[string]any{"project": "my-app", "branch": "main"}))

	if code != "SERVICE_UNAVAILABLE" || reason != "" || message != "Dependency-Track integration is not configured" {
		t.Errorf("error = %q %q %q, want SERVICE_UNAVAILABLE, no reason, the integration message", code, reason, message)
	}
}

func TestAnSCACallWithANameThatBreaksItsRuleIsAnIsErrorResultWithNoRequest(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		field     string
		arguments map[string]any
	}{
		{"empty Branch", "branch", map[string]any{"project": "my-app", "branch": ""}},
		{"Branch of one dot", "branch", map[string]any{"project": "my-app", "branch": "."}},
		{"Branch of two dots", "branch", map[string]any{"project": "my-app", "branch": ".."}},
		{"Branch of 254 characters", "branch", map[string]any{"project": "my-app", "branch": strings.Repeat("b", 254)}},
		{"empty Project", "project", map[string]any{"project": "", "branch": "main"}},
		{"Project of one dot", "project", map[string]any{"project": ".", "branch": "main"}},
		{"Project of two dots", "project", map[string]any{"project": "..", "branch": "main"}},
		{"Project with a slash", "project", map[string]any{"project": "my-app/branches", "branch": "main"}},
		{"Project in uppercase", "project", map[string]any{"project": "My-App", "branch": "main"}},
		{"Project of 254 characters", "project", map[string]any{"project": strings.Repeat("a", 254), "branch": "main"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			api, stub := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
			result := callTool(t, connect(t, api.URL, staticSource(t)), "krci_get_sca", tt.arguments)

			if !result.IsError {
				t.Errorf("result has no isError: %s", text(t, result))
			}

			if got := text(t, result); !strings.Contains(got, "/properties/"+tt.field) {
				t.Errorf("result %q does not name the field %s", got, tt.field)
			}

			if got := len(stub.all()); got != 0 {
				t.Errorf("the API got %d requests, want none", got)
			}
		})
	}
}
