package mcpserver_test

import (
	"net/http"
	"slices"
	"strconv"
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
		got.Metrics == nil || got.Metrics.Critical != 1 || got.Metrics.High != 0 || got.Metrics.Vulnerabilities != 3 {
		t.Errorf("overview = %+v, want OK, the project my-app main, 1 critical, 0 high, 3 vulnerabilities", got)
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

type scaFindings struct {
	Status string `json:"status"`
	Items  []struct {
		Component struct {
			Name string `json:"name"`
		} `json:"component"`
		Vulnerability struct {
			VulnID   string `json:"vulnId"`
			Severity string `json:"severity"`
		} `json:"vulnerability"`
		Analysis struct {
			State string `json:"state"`
		} `json:"analysis"`
		Matrix string `json:"matrix"`
	} `json:"items"`
	Truncated bool `json:"truncated"`
}

func TestSCAFindingsOfABranchAreTheFullAnswerOfTheRouteMostSevereFirst(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "sca")
	got := decodeResult[scaFindings](t, callTool(t, connect(t, server.URL, staticSource(t)), "krci_list_sca_findings",
		map[string]any{"project": "my-app", "branch": "main"}))

	severities := make([]string, 0, len(got.Items))
	components := make([]string, 0, len(got.Items))

	for _, item := range got.Items {
		severities = append(severities, item.Vulnerability.Severity)
		components = append(components, item.Component.Name)

		if item.Analysis.State == "" || item.Matrix == "" {
			t.Errorf("item %+v lacks analysis.state or matrix: the result must hold the fields that the CLI drops", item)
		}
	}

	if got.Status != "OK" || got.Truncated ||
		!slices.Equal(severities, []string{"CRITICAL", "UNASSIGNED", "UNASSIGNED"}) ||
		!slices.Equal(components, []string{"github.com/satori/go.uuid", "github.com/satori/go.uuid", "golang.org/x/crypto"}) {
		t.Errorf("findings = %v %v, status %q, truncated %v", severities, components, got.Status, got.Truncated)
	}
}

func TestSCAFindingsWithASeverityFilterAreTheFindingsOfThoseSeverities(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "sca")
	got := decodeResult[scaFindings](t, callTool(t, connect(t, server.URL, staticSource(t)), "krci_list_sca_findings",
		map[string]any{"project": "my-app", "branch": "main", "severity": "CRITICAL,HIGH"}))

	ids := make([]string, 0, len(got.Items))
	for _, item := range got.Items {
		ids = append(ids, item.Vulnerability.VulnID)
	}

	if !slices.Equal(ids, []string{"GHSA-33m6-q9v5-62r7"}) {
		t.Errorf("vulnerability ids = %v, want the one CRITICAL finding", ids)
	}
}

type scaComponents struct {
	Status string `json:"status"`
	Items  []struct {
		Name           string `json:"name"`
		RepositoryMeta *struct {
			LatestVersion string `json:"latestVersion"`
		} `json:"repositoryMeta"`
	} `json:"items"`
	TotalCount int  `json:"totalCount"`
	Truncated  bool `json:"truncated"`
}

func TestSCAComponentsOfABranchAreReadPageByPageWithTheTotalCount(t *testing.T) {
	t.Parallel()

	tests := []struct {
		pageNumber int
		want       map[string]string
		order      []string
	}{
		{1, map[string]string{
			"github.com/bytedance/sonic":        "v1.16.0",
			"github.com/bytedance/sonic/loader": "v0.5.3",
		}, []string{"github.com/bytedance/sonic", "github.com/bytedance/sonic/loader"}},
		{2, map[string]string{
			"github.com/cloudwego/base64x": "v0.1.7",
			"github.com/cloudwego/iasm":    "v0.2.0",
		}, []string{"github.com/cloudwego/base64x", "github.com/cloudwego/iasm"}},
	}

	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.pageNumber), func(t *testing.T) {
			t.Parallel()

			server, _ := serveScenario(t, "sca")
			got := decodeResult[scaComponents](t, callTool(t, connect(t, server.URL, staticSource(t)),
				"krci_list_sca_components",
				map[string]any{"project": "my-app", "branch": "main", "pageNumber": tt.pageNumber, "pageSize": 2}))

			var names []string

			for _, item := range got.Items {
				names = append(names, item.Name)

				if item.RepositoryMeta == nil || item.RepositoryMeta.LatestVersion != tt.want[item.Name] {
					t.Errorf("component %s has repositoryMeta %+v, want latestVersion %s", item.Name, item.RepositoryMeta, tt.want[item.Name])
				}
			}

			if got.Status != "OK" || got.TotalCount != 28 || got.Truncated || !slices.Equal(names, tt.order) {
				t.Errorf("page = %v of %d, status %q, truncated %v; want %v of 28", names, got.TotalCount, got.Status, got.Truncated, tt.order)
			}
		})
	}
}

func TestSCAFindingsAndComponentsWhenDependencyTrackIsNotConfiguredAreTheErrorOfTheAPI(t *testing.T) {
	t.Parallel()

	for _, tool := range []string{"krci_list_sca_findings", "krci_list_sca_components"} {
		t.Run(tool, func(t *testing.T) {
			t.Parallel()

			server, _ := serveScenario(t, "sca-unavailable")
			code, reason, message := serverError(t, callTool(t, connect(t, server.URL, staticSource(t)), tool,
				map[string]any{"project": "my-app", "branch": "main"}))

			if code != "SERVICE_UNAVAILABLE" || reason != "" || message != "Dependency-Track integration is not configured" {
				t.Errorf("error = %q %q %q, want SERVICE_UNAVAILABLE, no reason, the integration message", code, reason, message)
			}
		})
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

	for _, tool := range []string{"krci_get_sca", "krci_list_sca_findings", "krci_list_sca_components"} {
		for _, tt := range tests {
			t.Run(tool+" "+tt.name, func(t *testing.T) {
				t.Parallel()

				api, stub := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
				result := callTool(t, connect(t, api.URL, staticSource(t)), tool, tt.arguments)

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
}
