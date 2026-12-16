package mcpserver_test

import (
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
)

var sonarReadTools = []string{"krci_get_sonar_project", "krci_get_sonar_quality_gate", "krci_list_sonar_issues"}

func sonarPath(tool, key string) string {
	path := "/rest/v1/sonar/projects/" + key

	switch tool {
	case "krci_get_sonar_quality_gate":
		path += "/quality-gate"
	case "krci_list_sonar_issues":
		path += "/issues"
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

func TestASonarIssuesReadIsOneRequestWithTheFilterAndPageFieldsOfTheAPI(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		arguments map[string]any
		query     string
	}{
		{"types", map[string]any{"types": "BUG,VULNERABILITY"}, "types=BUG%2CVULNERABILITY"},
		{"severities", map[string]any{"severities": "BLOCKER,CRITICAL"}, "severities=BLOCKER%2CCRITICAL"},
		{"statuses", map[string]any{"statuses": "OPEN,REOPENED"}, "statuses=OPEN%2CREOPENED"},
		{"resolved true", map[string]any{"resolved": "true"}, "resolved=true"},
		{"resolved false", map[string]any{"resolved": "false"}, "resolved=false"},
		{"page", map[string]any{"p": 2}, "p=2"},
		{"page size", map[string]any{"ps": 500}, "ps=500"},
		{"sort", map[string]any{"s": "FILE_LINE"}, "s=FILE_LINE"},
		{"ascending", map[string]any{"asc": "true"}, "asc=true"},
		{"descending", map[string]any{"asc": "false"}, "asc=false"},
		{
			"every field",
			map[string]any{
				"pullRequest": "9", "types": "BUG", "severities": "MAJOR", "statuses": "OPEN", "resolved": "false",
				"p": 2, "ps": 2, "s": "SEVERITY", "asc": "false",
			},
			"asc=false&p=2&ps=2&pullRequest=9&resolved=false&s=SEVERITY&severities=MAJOR&statuses=OPEN&types=BUG",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			arguments := map[string]any{"projectKey": "my-app"}
			maps.Copy(arguments, tt.arguments)

			api, stub := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
			result := callTool(t, connect(t, api.URL, staticSource(t)), "krci_list_sonar_issues", arguments)

			if result.IsError {
				t.Fatalf("isError result: %s", text(t, result))
			}

			requests := stub.all()
			if len(requests) != 1 {
				t.Fatalf("%d requests, want 1", len(requests))
			}

			want := request{
				method: http.MethodGet, path: "/rest/v1/sonar/projects/my-app/issues", query: tt.query, bearer: tokenValue,
			}
			if requests[0] != want {
				t.Errorf("request = %+v, want %+v", requests[0], want)
			}
		})
	}
}

func TestASonarIssuesReadWithAFilterValueOfAWrongTypeIsAnIsErrorResultThatNamesTheFieldWithNoRequest(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		field     string
		arguments map[string]any
	}{
		{"resolved not true or false", "resolved", map[string]any{"resolved": "yes"}},
		{"resolved as a boolean", "resolved", map[string]any{"resolved": true}},
		{"asc not true or false", "asc", map[string]any{"asc": "up"}},
		{"asc as a boolean", "asc", map[string]any{"asc": true}},
		{"page as text", "p", map[string]any{"p": "2"}},
		{"page size as text", "ps", map[string]any{"ps": "2"}},
		{"page size with a fraction", "ps", map[string]any{"ps": 2.5}},
		{"types as a list", "types", map[string]any{"types": []string{"BUG"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			arguments := map[string]any{"projectKey": "my-app"}
			maps.Copy(arguments, tt.arguments)

			api, stub := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
			result := callTool(t, connect(t, api.URL, staticSource(t)), "krci_list_sonar_issues", arguments)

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

type sonarIssues struct {
	Total  int `json:"total"`
	P      int `json:"p"`
	Ps     int `json:"ps"`
	Paging struct {
		PageIndex int `json:"pageIndex"`
		PageSize  int `json:"pageSize"`
		Total     int `json:"total"`
	} `json:"paging"`
	Issues []struct {
		Rule      string `json:"rule"`
		Component string `json:"component"`
		Line      int    `json:"line"`
		Severity  string `json:"severity"`
		Type      string `json:"type"`
		Message   string `json:"message"`
	} `json:"issues"`
	Components []struct {
		Key      string `json:"key"`
		LongName string `json:"longName"`
	} `json:"components"`
}

func (s sonarIssues) rules() []string {
	rules := make([]string, len(s.Issues))
	for i, issue := range s.Issues {
		rules[i] = issue.Rule
	}

	return rules
}

func TestSonarIssuesOfAReviewRunAreTheRuleTheFileAndTheLineOfEachIssue(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "sonar")
	session := connect(t, server.URL, staticSource(t))

	got := decodeResult[sonarIssues](t, callTool(t, session, "krci_list_sonar_issues",
		map[string]any{"projectKey": "my-app", "pullRequest": "9"}))

	if got.Total != 3 || !slices.Equal(got.rules(), []string{"go:S1135", "go:S1656", "go:S3923"}) {
		t.Fatalf("issues = %+v, want the three issues of the pull request 9", got.rules())
	}

	if issue := got.Issues[1]; issue.Component != "my-app:pkg/hello/report.go" || issue.Line != 21 ||
		issue.Type != "BUG" || issue.Severity != "MAJOR" {
		t.Errorf("issue = %+v, want a MAJOR BUG of report.go at the line 21", issue)
	}

	if len(got.Components) != 2 || got.Components[0].LongName != "pkg/hello/report.go" {
		t.Errorf("components = %+v, want report.go and the project", got.Components)
	}
}

func TestSonarIssuesWithAFilterAreTheIssuesOfThatFilter(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		arguments map[string]any
		want      []string
	}{
		{"types BUG", map[string]any{"types": "BUG"}, []string{"go:S1656", "go:S3923"}},
		{"severities INFO", map[string]any{"severities": "INFO"}, []string{"go:S1135"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server, _ := serveScenario(t, "sonar")
			arguments := map[string]any{"projectKey": "my-app", "pullRequest": "9"}
			maps.Copy(arguments, tt.arguments)

			got := decodeResult[sonarIssues](t, callTool(t, connect(t, server.URL, staticSource(t)),
				"krci_list_sonar_issues", arguments))

			if !slices.Equal(got.rules(), tt.want) || got.Total != len(tt.want) {
				t.Errorf("issues = %v of %d, want %v", got.rules(), got.Total, tt.want)
			}
		})
	}
}

func TestSonarIssuesReadPageByPageGiveTheTotalAndTheIssuesOfThePage(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "sonar")
	session := connect(t, server.URL, staticSource(t))

	first := decodeResult[sonarIssues](t, callTool(t, session, "krci_list_sonar_issues",
		map[string]any{"projectKey": "my-app", "pullRequest": "9", "ps": 2}))
	second := decodeResult[sonarIssues](t, callTool(t, session, "krci_list_sonar_issues",
		map[string]any{"projectKey": "my-app", "pullRequest": "9", "ps": 2, "p": 2}))

	if first.Total != 3 || first.P != 1 || first.Ps != 2 || len(first.Issues) != 2 {
		t.Errorf("page 1 = %+v, want 2 of 3 issues", first)
	}

	if second.Total != 3 || second.P != 2 || second.Ps != 2 || !slices.Equal(second.rules(), []string{"go:S3923"}) {
		t.Errorf("page 2 = %+v, want the third issue", second)
	}
}

func TestSonarIssuesOfABuildRunWithNoIssueAreAnEmptyList(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "sonar")

	got := decodeResult[sonarIssues](t, callTool(t, connect(t, server.URL, staticSource(t)), "krci_list_sonar_issues",
		map[string]any{"projectKey": "my-app", "branch": "main"}))

	if got.Total != 0 || len(got.Issues) != 0 {
		t.Errorf("issues = %+v, want none", got)
	}
}

func TestSonarIssuesWithAPageSizeAboveTheLimitAreTheErrorOfTheAPI(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "sonar")

	result := callTool(t, connect(t, server.URL, staticSource(t)), "krci_list_sonar_issues",
		map[string]any{"projectKey": "my-app", "pullRequest": "9", "ps": 501})

	if code, reason, _ := serverError(t, result); code != "BAD_REQUEST" || reason != "invalid_input" {
		t.Errorf("error = %q %q, want BAD_REQUEST invalid_input", code, reason)
	}

	want := `{"code":"BAD_REQUEST","reason":"invalid_input","message":"The input is not valid. ` +
		"`ps` must be 500 or less.\"}"
	if got := text(t, result); got != want {
		t.Errorf("text = %s, want the error object of the API unchanged: %s", got, want)
	}
}
