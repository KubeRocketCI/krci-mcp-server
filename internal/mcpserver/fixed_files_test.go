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

const (
	pipelineRunsPath = "/rest/v1/pipelineruns"
	projectsPath     = "/rest/v1/projects"
	branchesPath     = "/rest/v1/branches"
	deploymentsPath  = "/rest/v1/deployments"
)

const sonarProjectsPath = "/rest/v1/sonar/projects"

// numberFields are the tool input fields that the API takes as numbers in the query.
var numberFields = map[string]bool{
	"limit": true, "lines": true, "pageNumber": true, "pageSize": true, "p": true, "ps": true,
}

var booleanFields = map[string]bool{"onlyOutdated": true, "onlyDirect": true, "suppressed": true}

var scaTools = map[string]string{
	"/sca":            "krci_get_sca",
	"/sca/findings":   "krci_list_sca_findings",
	"/sca/components": "krci_list_sca_components",
}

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

func queryArguments(t *testing.T, rawQuery string) map[string]any {
	t.Helper()

	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		t.Fatal(err)
	}

	arguments := map[string]any{}

	for field, values := range query {
		switch {
		case numberFields[field]:
			number, err := strconv.Atoi(values[0])
			if err != nil {
				t.Fatal(err)
			}

			arguments[field] = number
		case booleanFields[field]:
			flag, err := strconv.ParseBool(values[0])
			if err != nil {
				t.Fatal(err)
			}

			arguments[field] = flag
		default:
			arguments[field] = values[0]
		}
	}

	return arguments
}

func toolCall(t *testing.T, route apistub.Route, rawQuery string) (tool string, arguments map[string]any) {
	t.Helper()

	arguments = queryArguments(t, rawQuery)

	if route.Method == http.MethodGet && route.Path == deploymentsPath {
		return "krci_list_deployments", arguments
	}

	if rest, ok := strings.CutPrefix(route.Path, deploymentsPath+"/"); ok {
		return environmentToolCall(t, route, rest, arguments)
	}

	if route.Method == http.MethodGet && route.Path == projectsPath {
		return "krci_list_projects", arguments
	}

	if route.Method == http.MethodGet && route.Path == branchesPath {
		return "krci_find_branches", arguments
	}

	// Before the Project read: a Branch route starts with the path of its Project.
	if tool, branchArguments, ok := branchToolCall(t, route, arguments); ok {
		return tool, branchArguments
	}

	if tool, sonarArguments, ok := sonarToolCall(t, route, arguments); ok {
		return tool, sonarArguments
	}

	if project, ok := strings.CutPrefix(route.Path, projectsPath+"/"); ok {
		if route.Method != http.MethodGet || project == "" || strings.Contains(project, "/") {
			t.Fatalf("no tool for the route %s %s", route.Method, route.Path)
		}

		arguments["project"] = project

		return "krci_get_project", arguments
	}

	rest := strings.TrimPrefix(route.Path, pipelineRunsPath)

	switch {
	case route.Method == http.MethodPost && rest == "":
		return "krci_start_pipeline_run", bodyArguments(route, "krci_start_pipeline_run")
	case route.Method == http.MethodPost && strings.HasSuffix(rest, "/reruns"):
		name := strings.TrimSuffix(strings.TrimPrefix(rest, "/"), "/reruns")
		if name == "" || strings.Contains(name, "/") {
			t.Fatalf("no tool for the route %s %s", route.Method, route.Path)
		}

		arguments := bodyArguments(route, "krci_rerun_pipeline_run")
		arguments["name"] = name

		return "krci_rerun_pipeline_run", arguments
	case route.Method == http.MethodPatch && strings.Count(rest, "/") == 1:
		return "krci_stop_pipeline_run", stopArguments(t, route, strings.TrimPrefix(rest, "/"))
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
	// One read for each file of a sequence.
	arguments["waitSeconds"] = 0

	return "krci_get_pipeline_run", arguments
}

// environmentToolCall gives the tool of a route under /deployments/{deployment}/environments and its arguments.
// rest is the route path after /deployments/.
func environmentToolCall(
	t *testing.T, route apistub.Route, rest string, queryArguments map[string]any,
) (tool string, arguments map[string]any) {
	t.Helper()

	parts := strings.Split(rest, "/")
	if parts[0] == "" || len(parts) < 2 || parts[1] != "environments" {
		t.Fatalf("no tool for the route %s %s", route.Method, route.Path)
	}

	if route.Method == http.MethodPost && len(parts) == 4 && parts[2] != "" && parts[3] == "deploys" {
		arguments = bodyArguments(route, "krci_start_deploy")
		arguments["deployment"], arguments["environment"] = parts[0], parts[2]

		return "krci_start_deploy", arguments
	}

	if route.Method != http.MethodGet {
		t.Fatalf("no tool for the route %s %s", route.Method, route.Path)
	}

	queryArguments["deployment"] = parts[0]

	switch {
	case len(parts) == 2:
		return "krci_list_environments", queryArguments
	case len(parts) == 4 && parts[2] != "" && parts[3] == "projects":
		queryArguments["environment"] = parts[2]

		return "krci_list_environment_projects", queryArguments
	}

	t.Fatalf("no tool for the route %s %s", route.Method, route.Path)

	return "", nil
}

// branchToolCall gives the tool of a Branch route and its arguments: the query arguments for a read,
// the body arguments for a build, each with the path parameters. The route path holds a slash of
// the Git branch name as %2F.
func branchToolCall(
	t *testing.T, route apistub.Route, queryArguments map[string]any,
) (tool string, arguments map[string]any, ok bool) {
	t.Helper()

	rest, ok := strings.CutPrefix(route.Path, projectsPath+"/")
	if !ok {
		return "", nil, false
	}

	project, branch, ok := strings.Cut(rest, "/branches")
	if !ok {
		return "", nil, false
	}

	if project == "" || strings.Contains(project, "/") {
		t.Fatalf("no tool for the route %s %s", route.Method, route.Path)
	}

	if branch == "" && route.Method == http.MethodGet {
		queryArguments["project"] = project

		return "krci_list_branches", queryArguments, true
	}

	if branch == "" && route.Method == http.MethodPost {
		arguments = bodyArguments(route, "krci_create_branch")
		arguments["project"] = project

		return "krci_create_branch", arguments, true
	}

	escaped, ok := strings.CutPrefix(branch, "/")
	if !ok {
		t.Fatalf("no tool for the route %s %s", route.Method, route.Path)
	}

	escaped, build := strings.CutSuffix(escaped, "/builds")

	var scaTool string

	for suffix, name := range scaTools {
		if before, found := strings.CutSuffix(escaped, suffix); found {
			escaped, scaTool = before, name

			break
		}
	}

	switch {
	case escaped == "" || strings.Contains(escaped, "/"),
		build && scaTool != "",
		build && route.Method != http.MethodPost,
		!build && route.Method != http.MethodGet:
		t.Fatalf("no tool for the route %s %s", route.Method, route.Path)
	}

	name, err := url.PathUnescape(escaped)
	if err != nil {
		t.Fatalf("the route %s %s: %v", route.Method, route.Path, err)
	}

	tool, arguments = "krci_get_branch", queryArguments

	switch {
	case build:
		tool, arguments = "krci_start_build", bodyArguments(route, "krci_start_build")
	case scaTool != "":
		tool = scaTool
	}

	arguments["project"], arguments["branch"] = project, name

	return tool, arguments, true
}

// The route path holds a slash of the project key as %2F.
func sonarToolCall(
	t *testing.T, route apistub.Route, queryArguments map[string]any,
) (tool string, arguments map[string]any, ok bool) {
	t.Helper()

	rest, ok := strings.CutPrefix(route.Path, sonarProjectsPath+"/")
	if !ok {
		return "", nil, false
	}

	escapedKey, suffix, _ := strings.Cut(rest, "/")

	tools := map[string]string{
		"":             "krci_get_sonar_project",
		"quality-gate": "krci_get_sonar_quality_gate",
		"issues":       "krci_list_sonar_issues",
	}

	tool, known := tools[suffix]
	if route.Method != http.MethodGet || escapedKey == "" || !known {
		t.Fatalf("no tool for the route %s %s", route.Method, route.Path)
	}

	key, err := url.PathUnescape(escapedKey)
	if err != nil {
		t.Fatalf("the route %s %s: %v", route.Method, route.Path, err)
	}

	queryArguments["projectKey"] = key

	return tool, queryArguments, true
}

// bodyArguments gives a valid call of tool with the body fields of the route: the names of the tool input fields.
// A null body field of the route is a field that the call does not have.
func bodyArguments(route apistub.Route, tool string) map[string]any {
	arguments := maps.Clone(validCalls[tool])

	for field, value := range route.Body {
		if value == nil {
			delete(arguments, field)
			continue
		}

		arguments[field] = value
	}

	return arguments
}

// stopArguments gives the name of the path and the body fields of the route, except state: the tool sets state.
func stopArguments(t *testing.T, route apistub.Route, name string) map[string]any {
	t.Helper()

	if state, ok := route.Body["state"]; ok && state != "stopped" {
		t.Fatalf("the route %s %s has the state %v in its body; the tool sends stopped", route.Method, route.Path, state)
	}

	arguments := bodyArguments(route, "krci_stop_pipeline_run")
	delete(arguments, "state")
	arguments["name"] = name

	return arguments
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

func TestAStartedPipelineRunHasItsReferenceItsPortalLinkAndNoProject(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		scenario  string
		arguments map[string]any
	}{
		{"with params", "start-with-params",
			map[string]any{"pipeline": "gitlab-run-autotests", "params": map[string]any{"makefile-target": "smoke"}}},
		{"with no params", "start-no-params", map[string]any{"pipeline": "gitlab-run-autotests"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server, _ := serveScenario(t, tt.scenario)
			result := callTool(t, connect(t, server.URL, staticSource(t)), "krci_start_pipeline_run", tt.arguments)

			if result.IsError {
				t.Fatalf("isError result: %s", text(t, result))
			}

			var started struct {
				Kind        string `json:"kind"`
				PipelineRun struct {
					Name      string  `json:"name"`
					Namespace string  `json:"namespace"`
					Pipeline  string  `json:"pipeline"`
					Project   *string `json:"project"`
					Branch    *string `json:"branch"`
					PortalURL string  `json:"portalUrl"`
				} `json:"pipelineRun"`
			}
			if err := json.Unmarshal([]byte(text(t, result)), &started); err != nil {
				t.Fatal(err)
			}

			if started.Kind != "created" {
				t.Errorf("kind = %q, want created", started.Kind)
			}

			run := started.PipelineRun
			if run.Name == "" || run.Namespace != "team-a" || run.Pipeline != "gitlab-run-autotests" {
				t.Errorf("pipelineRun = %+v, want a name, the namespace team-a and the Pipeline", run)
			}

			if run.Project != nil || run.Branch != nil {
				t.Errorf("pipelineRun = %+v, want no Project and no Branch", run)
			}

			if want := "https://portal.example.com/c/main/cicd/pipelineruns/team-a/" + run.Name; run.PortalURL != want {
				t.Errorf("portalUrl = %q, want %q", run.PortalURL, want)
			}
		})
	}
}

func TestEachStopOutcomeIsAResultNotAnError(t *testing.T) {
	t.Parallel()

	const run = "gitlab-run-autotests-run-tscs8"

	tests := []struct {
		scenario   string
		name       string
		wantResult string
		wantReason string
	}{
		{"stop-stopping", run, "stopping", ""},
		{"stop-already-done", run, "skipped", "already_done"},
		{"stop-already-stopping", run, "skipped", "already_stopping"},
		{"stop-not-found", "gitlab-run-autotests-run-zzzzz", "skipped", "not_found"},
		{"stop-forbidden", run, "failed", "forbidden"},
	}

	for _, tt := range tests {
		t.Run(tt.scenario, func(t *testing.T) {
			t.Parallel()

			server, _ := serveScenario(t, tt.scenario)
			result := callTool(t, connect(t, server.URL, staticSource(t)), "krci_stop_pipeline_run",
				map[string]any{"name": tt.name})

			if result.IsError {
				t.Fatalf("isError result: %s", text(t, result))
			}

			var got struct {
				Namespace string `json:"namespace"`
				Name      string `json:"name"`
				Result    string `json:"result"`
				Reason    string `json:"reason"`
			}
			if err := json.Unmarshal([]byte(text(t, result)), &got); err != nil {
				t.Fatal(err)
			}

			if got.Namespace != "team-a" || got.Name != tt.name || got.Result != tt.wantResult || got.Reason != tt.wantReason {
				t.Errorf("outcome = %+v, want team-a %s %q %q", got, tt.name, tt.wantResult, tt.wantReason)
			}
		})
	}
}

func TestAWrongProjectBranchOrPipelineNameIsAnErrorThatNamesIt(t *testing.T) {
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
			"project_not_found", "The namespace team-a has no Project my-ap."},
		{"build of a wrong Branch", "wrong-branch", "krci_start_build",
			map[string]any{"project": "my-app", "branch": "mian"},
			"branch_not_found", "The Project my-app has no Branch mian."},
		{"list of a wrong Project", "wrong-names", "krci_list_pipeline_runs",
			map[string]any{"project": "my-ap", "changeNumber": "4", "type": "review"},
			"project_not_found", "The namespace team-a has no Project my-ap."},
		{"start of a wrong Pipeline", "wrong-pipeline", "krci_start_pipeline_run",
			map[string]any{"pipeline": "gitlab-run-autotest"},
			"pipeline_not_found", "The namespace team-a has no Pipeline gitlab-run-autotest."},
		{"read of a wrong Project", "projects", "krci_get_project",
			map[string]any{"project": "my-ap"},
			"project_not_found", "The namespace team-a has no Project my-ap."},
		{"Branch list of a wrong Project", "branches", "krci_list_branches",
			map[string]any{"project": "my-ap"},
			"project_not_found", "The namespace team-a has no Project my-ap."},
		{"read of a Branch of a wrong Project", "branches", "krci_get_branch",
			map[string]any{"project": "my-ap", "branch": "main"},
			"project_not_found", "The namespace team-a has no Project my-ap."},
		{"read of a wrong Branch", "branches", "krci_get_branch",
			map[string]any{"project": "my-app", "branch": "mian"},
			"branch_not_found", "The Project my-app has no Branch mian."},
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
