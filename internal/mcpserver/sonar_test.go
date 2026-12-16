package mcpserver_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

var sonarReadTools = []string{"krci_get_sonar_project", "krci_get_sonar_quality_gate"}

func sonarPath(tool, key string) string {
	path := "/rest/v1/sonar/projects/" + key
	if tool == "krci_get_sonar_quality_gate" {
		path += "/quality-gate"
	}

	return path
}

func TestASonarReadIsOneRequestWithTheFieldsOfTheAPI(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		arguments map[string]any
		key       string
		query     string
	}{
		{"project key only", map[string]any{"projectKey": "my-app"}, "my-app", ""},
		{"branch", map[string]any{"projectKey": "my-app", "branch": "main"}, "my-app", "branch=main"},
		{"branch with a slash", map[string]any{"projectKey": "my-app", "branch": "release/1.0"}, "my-app",
			"branch=release%2F1.0"},
		{"pull request", map[string]any{"projectKey": "my-app", "pullRequest": "9"}, "my-app", "pullRequest=9"},
		{"project key with a colon", map[string]any{"projectKey": "my-app:pkg"}, "my-app:pkg", ""},
		{"project key with a slash", map[string]any{"projectKey": "team-a/my-app"}, "team-a%2Fmy-app", ""},
		{"project key with URL characters", map[string]any{"projectKey": "a b?#%"}, "a%20b%3F%23%25", ""},
		{"project key of dots and a slash", map[string]any{"projectKey": "a/.."}, "a%2F..", ""},
		{"project key of 300 characters", map[string]any{"projectKey": strings.Repeat("k", 300)}, strings.Repeat("k", 300), ""},
	}

	for _, tool := range sonarReadTools {
		for _, tt := range tests {
			t.Run(tool+" "+tt.name, func(t *testing.T) {
				t.Parallel()

				api, stub := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
				result := callTool(t, connect(t, api.URL, staticSource(t)), tool, tt.arguments)

				if result.IsError {
					t.Fatalf("isError result: %s", text(t, result))
				}

				requests := stub.all()
				if len(requests) != 1 {
					t.Fatalf("%d requests, want 1", len(requests))
				}

				want := request{method: http.MethodGet, path: sonarPath(tool, tt.key), query: tt.query, bearer: tokenValue}
				if requests[0] != want {
					t.Errorf("request = %+v, want %+v", requests[0], want)
				}
			})
		}
	}
}

func TestASonarReadWithAnInputThatBreaksItsRuleIsAnIsErrorResultThatNamesTheFieldWithNoRequest(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		field     string
		arguments map[string]any
	}{
		{"empty project key", "projectKey", map[string]any{"projectKey": ""}},
		{"project key of one dot", "projectKey", map[string]any{"projectKey": "."}},
		{"project key of two dots", "projectKey", map[string]any{"projectKey": ".."}},
		{"no project key", "projectKey", map[string]any{"branch": "main"}},
		{"null project key", "projectKey", map[string]any{"projectKey": nil}},
		{"project key as a number", "projectKey", map[string]any{"projectKey": 1}},
		{"empty branch", "branch", map[string]any{"projectKey": "my-app", "branch": ""}},
		{"null branch", "branch", map[string]any{"projectKey": "my-app", "branch": nil}},
		{"empty pull request", "pullRequest", map[string]any{"projectKey": "my-app", "pullRequest": ""}},
		{"pull request as a number", "pullRequest", map[string]any{"projectKey": "my-app", "pullRequest": 9}},
		{"field not in the tool", "namespace", map[string]any{"projectKey": "my-app", "namespace": "team-a"}},
	}

	for _, tool := range sonarReadTools {
		for _, tt := range tests {
			t.Run(tool+" "+tt.name, func(t *testing.T) {
				t.Parallel()

				api, stub := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
				result := callTool(t, connect(t, api.URL, staticSource(t)), tool, tt.arguments)

				if !result.IsError {
					t.Errorf("result has no isError: %s", text(t, result))
				}

				if got := text(t, result); !strings.Contains(got, tt.field) {
					t.Errorf("result %q does not name the field %s", got, tt.field)
				}

				if got := len(stub.all()); got != 0 {
					t.Errorf("the API got %d requests, want none", got)
				}
			})
		}
	}
}

type sonarProject struct {
	Key               string            `json:"key"`
	LastAnalysisDate  string            `json:"lastAnalysisDate"`
	Measures          map[string]string `json:"measures"`
	QualityGateStatus string            `json:"qualityGateStatus"`
}

type sonarQualityGate struct {
	ProjectStatus struct {
		Status     string `json:"status"`
		Conditions []struct {
			Status         string `json:"status"`
			MetricKey      string `json:"metricKey"`
			Comparator     string `json:"comparator"`
			ErrorThreshold string `json:"errorThreshold"`
			ActualValue    string `json:"actualValue"`
		} `json:"conditions"`
	} `json:"projectStatus"`
}

func (g sonarQualityGate) failed() []string {
	var metrics []string

	for _, condition := range g.ProjectStatus.Conditions {
		if condition.Status == "ERROR" {
			metrics = append(metrics, condition.MetricKey+" "+condition.Comparator+" "+condition.ErrorThreshold+
				" actual "+condition.ActualValue)
		}
	}

	return metrics
}

func TestASonarProjectReadByBranchAndByPullRequestGivesTheMeasuresOfTheirOwnAnalysis(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "sonar")
	session := connect(t, server.URL, staticSource(t))

	build := decodeResult[sonarProject](t, callTool(t, session, "krci_get_sonar_project",
		map[string]any{"projectKey": "my-app", "branch": "main"}))
	review := decodeResult[sonarProject](t, callTool(t, session, "krci_get_sonar_project",
		map[string]any{"projectKey": "my-app", "pullRequest": "9"}))

	if build.Key != "my-app" || build.LastAnalysisDate != "2026-12-16T14:04:39+0000" ||
		build.Measures["coverage"] != "75.0" || build.Measures["bugs"] != "0" || build.QualityGateStatus != "OK" {
		t.Errorf("Build run of main = %+v, want the analysis of the branch main", build)
	}

	if review.Key != "my-app" || review.LastAnalysisDate != "2026-12-16T14:00:58+0000" ||
		review.Measures["coverage"] != "25.7" || review.Measures["bugs"] != "2" || review.QualityGateStatus != "ERROR" {
		t.Errorf("Review run of the change 9 = %+v, want the analysis of the pull request 9", review)
	}
}

func TestASonarQualityGateReadByBranchAndByPullRequestGivesTheStatusWithItsConditions(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "sonar")
	session := connect(t, server.URL, staticSource(t))

	tests := []struct {
		name       string
		arguments  map[string]any
		status     string
		conditions int
		failed     []string
	}{
		{"Build run of main", map[string]any{"projectKey": "my-app", "branch": "main"}, "OK", 5, nil},
		{
			"Review run of the change 9", map[string]any{"projectKey": "my-app", "pullRequest": "9"}, "ERROR", 5,
			[]string{"new_reliability_rating GT 1 actual 3", "new_coverage LT 80 actual 0.0"},
		},
	}

	for _, tt := range tests {
		got := decodeResult[sonarQualityGate](t, callTool(t, session, "krci_get_sonar_quality_gate", tt.arguments))

		if got.ProjectStatus.Status != tt.status || len(got.ProjectStatus.Conditions) != tt.conditions ||
			!slices.Equal(got.failed(), tt.failed) {
			t.Errorf("%s: projectStatus = %+v, want the status %s with %d conditions, failed %v",
				tt.name, got.ProjectStatus, tt.status, tt.conditions, tt.failed)
		}
	}
}

func TestASonarReadWithBranchAndPullRequestIsAnIsErrorResultThatNamesBothFieldsWithNoRequest(t *testing.T) {
	t.Parallel()

	for _, tool := range sonarReadTools {
		t.Run(tool, func(t *testing.T) {
			t.Parallel()

			api, stub := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
			result := callTool(t, connect(t, api.URL, staticSource(t)), tool,
				map[string]any{"projectKey": "my-app", "branch": "main", "pullRequest": "9"})

			if !result.IsError {
				t.Fatalf("result has no isError: %s", text(t, result))
			}

			got := text(t, result)
			for _, want := range []string{"branch", "pullRequest", "together"} {
				if !strings.Contains(got, want) {
					t.Errorf("result %q does not hold %q", got, want)
				}
			}

			if got := len(stub.all()); got != 0 {
				t.Errorf("the API got %d requests, want none", got)
			}
		})
	}
}

func TestASonarReadOfAnAnalysisThatDoesNotExistIsTheErrorNotFound(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		tool      string
		arguments map[string]any
	}{
		{"project of a wrong pull request", "krci_get_sonar_project", map[string]any{"projectKey": "my-app", "pullRequest": "99"}},
		{"project of a wrong branch", "krci_get_sonar_project", map[string]any{"projectKey": "my-app", "branch": "mian"}},
		{"project of a wrong key", "krci_get_sonar_project", map[string]any{"projectKey": "my-ap", "branch": "main"}},
		{"gate of a wrong pull request", "krci_get_sonar_quality_gate",
			map[string]any{"projectKey": "my-app", "pullRequest": "99"}},
		{"gate of a wrong key", "krci_get_sonar_quality_gate", map[string]any{"projectKey": "my-ap", "branch": "main"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server, _ := serveScenario(t, "sonar")
			result := callTool(t, connect(t, server.URL, staticSource(t)), tt.tool, tt.arguments)

			if code, _, _ := serverError(t, result); code != "NOT_FOUND" {
				t.Errorf("error code = %q, want NOT_FOUND", code)
			}

			if got, want := text(t, result), `{"code":"NOT_FOUND","message":"Not Found"}`; got != want {
				t.Errorf("text = %s, want the error object of the API unchanged: %s", got, want)
			}
		})
	}
}
