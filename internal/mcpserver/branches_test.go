package mcpserver_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// A null text field reads as "".
type branch struct {
	Name             string `json:"name"`
	Project          string `json:"project"`
	Default          bool   `json:"default"`
	SecurityPipeline string `json:"securityPipeline"`
	Status           string `json:"status"`
	Message          string `json:"message"`
	Available        bool   `json:"available"`
	Stale            bool   `json:"stale"`
	PortalURL        string `json:"portalUrl"`
}

type branchPage struct {
	Items      []branch `json:"items"`
	NextCursor *string  `json:"nextCursor"`
}

func (p branchPage) names() []string {
	names := make([]string, 0, len(p.Items))
	for _, item := range p.Items {
		names = append(names, item.Name)
	}

	return names
}

func TestTheBranchListGivesPagesSortedByGitBranchNameThatTheCursorContinues(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "branches")
	session := connect(t, server.URL, staticSource(t))

	full := decodeResult[branchPage](t, callTool(t, session, "krci_list_branches", map[string]any{"project": "my-app"}))
	if got, want := full.names(), []string{"main", "release/1.0"}; !slices.Equal(got, want) || full.NextCursor != nil {
		t.Errorf("full page = %v, nextCursor %v; want %v, nextCursor null", got, cursorText(full.NextCursor), want)
	}

	first := decodeResult[branchPage](t, callTool(t, session, "krci_list_branches",
		map[string]any{"project": "my-app", "limit": 1}))
	if got, want := first.names(), []string{"main"}; !slices.Equal(got, want) || first.NextCursor == nil {
		t.Fatalf("first page = %v, nextCursor %v; want %v and a nextCursor", got, cursorText(first.NextCursor), want)
	}

	next := decodeResult[branchPage](t, callTool(t, session, "krci_list_branches",
		map[string]any{"project": "my-app", "limit": 1, "cursor": *first.NextCursor}))
	if got, want := next.names(), []string{"release/1.0"}; !slices.Equal(got, want) || next.NextCursor != nil {
		t.Errorf("next page = %v, nextCursor %v; want %v, nextCursor null", got, cursorText(next.NextCursor), want)
	}

	code, reason, message := serverError(t, callTool(t, session, "krci_list_branches",
		map[string]any{"project": "my-lib", "limit": 1, "cursor": *first.NextCursor}))

	wantMessage := "The input is not valid. `cursor` is not the nextCursor of a list with the same filters."
	if code != "BAD_REQUEST" || reason != "invalid_input" || message != wantMessage {
		t.Errorf("cursor of another Project: error = %q %q %q, want BAD_REQUEST invalid_input %q", code, reason, message, wantMessage)
	}
}

func TestAnEmptyBranchPageIsASuccessWithNoNextCursor(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "branches-last-deleted")
	session := connect(t, server.URL, staticSource(t))

	first := decodeResult[branchPage](t, callTool(t, session, "krci_list_branches",
		map[string]any{"project": "my-app", "limit": 2}))
	if first.NextCursor == nil {
		t.Fatalf("first page = %v with no nextCursor", first.names())
	}

	// The Branch after the cursor was deleted between the two calls.
	next := callTool(t, session, "krci_list_branches", map[string]any{"project": "my-app", "limit": 2, "cursor": *first.NextCursor})
	if got, want := text(t, next), `{"items":[],"nextCursor":null}`; next.IsError || got != want {
		t.Errorf("result = %s, isError %v; want %s, no isError", got, next.IsError, want)
	}
}

func TestABranchReadByAGitBranchNameWithASlashGivesTheBranch(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "branches")
	got := decodeResult[branch](t, callTool(t, connect(t, server.URL, staticSource(t)), "krci_get_branch",
		map[string]any{"project": "my-app", "branch": "release/1.0"}))

	wantURL := "https://portal.example.com/c/main/projects/team-a/my-app?tab=branches"
	if got.Name != "release/1.0" || got.Project != "my-app" || got.Default || got.Status != "created" ||
		!got.Available || got.Stale || got.PortalURL != wantURL {
		t.Errorf("Branch = %+v, want release/1.0 of my-app, not default, created, available, not stale, portalUrl %s",
			got, wantURL)
	}
}

func TestAStaleBranchIsNotAvailableAndItsBuildIsTheRefusalBranchStale(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "branches-stale")
	session := connect(t, server.URL, staticSource(t))

	read := decodeResult[branch](t, callTool(t, session, "krci_get_branch",
		map[string]any{"project": "my-app", "branch": "patch/retries"}))
	if !read.Stale || read.Available || read.Status != "created" ||
		read.Message != "Branch was not found in the git repository" {
		t.Errorf("Branch = %+v, want stale, not available, created, with the message of the Stale condition", read)
	}

	list := decodeResult[branchPage](t, callTool(t, session, "krci_list_branches", map[string]any{"project": "my-app"}))
	if got, want := list.names(), []string{"main", "patch/retries", "release/1.0"}; !slices.Equal(got, want) {
		t.Errorf("list = %v, want %v", got, want)
	}

	stale := map[string]bool{}
	for _, item := range list.Items {
		stale[item.Name] = item.Stale
	}

	if want := map[string]bool{"main": false, "patch/retries": true, "release/1.0": false}; !equalJSON(t, stale, want) {
		t.Errorf("stale of the list items = %v, want %v", stale, want)
	}

	code, reason, message := serverError(t, callTool(t, session, "krci_start_build",
		map[string]any{"project": "my-app", "branch": "patch/retries"}))

	wantMessage := "The codebase operator did not find the Git branch patch/retries in the Git repository " +
		"of the Project my-app at its last check. After a push of the Git branch, a build can start at the next check. " +
		"A restart of the codebase operator starts a check."
	if code != "CONFLICT" || reason != "branch_stale" || message != wantMessage {
		t.Errorf("build of the stale Branch: error = %q %q %q, want CONFLICT branch_stale %q", code, reason, message, wantMessage)
	}
}

func TestAGitBranchNameOfTwoBranchesIsTheErrorBranchAmbiguous(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "branches-ambiguous")
	session := connect(t, server.URL, staticSource(t))

	code, reason, message := serverError(t, callTool(t, session, "krci_get_branch",
		map[string]any{"project": "my-app", "branch": "feature/greeting"}))

	wantMessage := "More than one Branch resource of the Project my-app has the Git branch feature/greeting. " +
		"A platform administrator removes the duplicate."
	if code != "CONFLICT" || reason != "branch_ambiguous" || message != wantMessage {
		t.Errorf("error = %q %q %q, want CONFLICT branch_ambiguous %q", code, reason, message, wantMessage)
	}

	list := decodeResult[branchPage](t, callTool(t, session, "krci_list_branches", map[string]any{"project": "my-app"}))
	if got, want := list.names(), []string{"feature/greeting", "feature/greeting", "main", "release/1.0"}; !slices.Equal(got, want) {
		t.Errorf("list = %v, want %v", got, want)
	}
}

func TestABranchListLimitOutOfRangeIsTheErrorOfTheAPI(t *testing.T) {
	t.Parallel()

	tests := []struct {
		limit       int
		wantMessage string
	}{
		{0, "The input is not valid. `limit` must be 1 or more."},
		{101, "The input is not valid. `limit` must be 100 or less."},
	}

	for _, tt := range tests {
		t.Run(tt.wantMessage, func(t *testing.T) {
			t.Parallel()

			server, _ := serveScenario(t, "branches")
			code, reason, message := serverError(t, callTool(t, connect(t, server.URL, staticSource(t)),
				"krci_list_branches", map[string]any{"project": "my-app", "limit": tt.limit}))

			if code != "BAD_REQUEST" || reason != "invalid_input" || message != tt.wantMessage {
				t.Errorf("error = %q %q %q, want BAD_REQUEST invalid_input %q", code, reason, message, tt.wantMessage)
			}
		})
	}
}

func TestABranchCallWithNoPermissionIsTheErrorPermissionDenied(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		tool      string
		arguments map[string]any
	}{
		{"list", "krci_list_branches", map[string]any{"project": "my-app"}},
		{"read", "krci_get_branch", map[string]any{"project": "my-app", "branch": "main"}},
		{"read of a Git branch name with a slash", "krci_get_branch", map[string]any{"project": "my-app", "branch": "release/1.0"}},
	}

	// The API reads the Project before its Branches.
	wantMessage := "The Caller has no permission to get Projects in the namespace team-a. " +
		"A platform administrator gives this permission. A call with the same token fails."

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server, _ := serveScenario(t, "branches-forbidden")
			code, reason, message := serverError(t, callTool(t, connect(t, server.URL, staticSource(t)), tt.tool, tt.arguments))

			if code != "FORBIDDEN" || reason != "permission_denied" || message != wantMessage {
				t.Errorf("error = %q %q %q, want FORBIDDEN permission_denied %q", code, reason, message, wantMessage)
			}
		})
	}
}

func TestABranchCallWithANameThatBreaksItsRuleIsAnIsErrorResultWithNoRequest(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		tool      string
		field     string
		arguments map[string]any
	}{
		{"empty Branch", "krci_get_branch", "branch", map[string]any{"project": "my-app", "branch": ""}},
		{"Branch of one dot", "krci_get_branch", "branch", map[string]any{"project": "my-app", "branch": "."}},
		{"Branch of two dots", "krci_get_branch", "branch", map[string]any{"project": "my-app", "branch": ".."}},
		{"Branch of 254 characters", "krci_get_branch", "branch",
			map[string]any{"project": "my-app", "branch": strings.Repeat("b", 254)}},
		{"Project of two dots", "krci_get_branch", "project", map[string]any{"project": "..", "branch": "main"}},
		{"Project with a slash", "krci_get_branch", "project", map[string]any{"project": "my-app/branches", "branch": "main"}},
		{"empty Project", "krci_list_branches", "project", map[string]any{"project": ""}},
		{"Project of one dot", "krci_list_branches", "project", map[string]any{"project": "."}},
		{"Project in uppercase", "krci_list_branches", "project", map[string]any{"project": "My-App"}},
		{"Project of 254 characters", "krci_list_branches", "project", map[string]any{"project": strings.Repeat("a", 254)}},
		{"create with an empty name", "krci_create_branch", "name", map[string]any{"project": "my-app", "name": ""}},
		{"create with a name of 254 characters", "krci_create_branch", "name",
			map[string]any{"project": "my-app", "name": strings.Repeat("b", 254)}},
		{"create with an empty fromCommit", "krci_create_branch", "fromCommit",
			map[string]any{"project": "my-app", "name": "feature/x", "fromCommit": ""}},
		{"create with a fromCommit of 254 characters", "krci_create_branch", "fromCommit",
			map[string]any{"project": "my-app", "name": "feature/x", "fromCommit": strings.Repeat("c", 254)}},
		{"create with a Build pipeline in uppercase", "krci_create_branch", "buildPipeline",
			map[string]any{"project": "my-app", "name": "feature/x", "buildPipeline": "Build-Default"}},
		{"create with a Build pipeline with a slash", "krci_create_branch", "buildPipeline",
			map[string]any{"project": "my-app", "name": "feature/x", "buildPipeline": "build/default"}},
		{"create with an empty Build pipeline", "krci_create_branch", "buildPipeline",
			map[string]any{"project": "my-app", "name": "feature/x", "buildPipeline": ""}},
		{"create with a Review pipeline of 254 characters", "krci_create_branch", "reviewPipeline",
			map[string]any{"project": "my-app", "name": "feature/x", "reviewPipeline": strings.Repeat("r", 254)}},
		{"create with a Review pipeline that ends with a dash", "krci_create_branch", "reviewPipeline",
			map[string]any{"project": "my-app", "name": "feature/x", "reviewPipeline": "review-"}},
		{"create with a namespace with a dot", "krci_create_branch", "namespace",
			map[string]any{"project": "my-app", "name": "feature/x", "namespace": "team.a"}},
		{"create with a namespace in uppercase", "krci_create_branch", "namespace",
			map[string]any{"project": "my-app", "name": "feature/x", "namespace": "Team-A"}},
		{"create with an empty Project", "krci_create_branch", "project", map[string]any{"project": "", "name": "feature/x"}},
		{"create with a Project of two dots", "krci_create_branch", "project", map[string]any{"project": "..", "name": "feature/x"}},
		{"create with a Project with a slash", "krci_create_branch", "project",
			map[string]any{"project": "my-app/branches", "name": "feature/x"}},
		{"create with a Project in uppercase", "krci_create_branch", "project", map[string]any{"project": "My-App", "name": "feature/x"}},
		{"build of an empty Branch", "krci_start_build", "branch", map[string]any{"project": "my-app", "branch": ""}},
		{"build of a Branch of one dot", "krci_start_build", "branch", map[string]any{"project": "my-app", "branch": "."}},
		{"build of a Branch of two dots", "krci_start_build", "branch", map[string]any{"project": "my-app", "branch": ".."}},
		{"build of a Branch of 254 characters", "krci_start_build", "branch",
			map[string]any{"project": "my-app", "branch": strings.Repeat("b", 254)}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			api, stub := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
			result := callTool(t, connect(t, api.URL, staticSource(t)), tt.tool, tt.arguments)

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

func TestABranchCreateGivesTheBranchObjectOfTheRoute(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "branch-create")
	got := decodeResult[branch](t, callTool(t, connect(t, server.URL, staticSource(t)), "krci_create_branch",
		map[string]any{"project": "my-app", "name": "release/1.0"}))

	wantURL := "https://portal.example.com/c/main/projects/team-a/my-app?tab=branches"
	if got.Name != "release/1.0" || got.Project != "my-app" || got.Default || got.Status != "created" ||
		got.Stale || got.PortalURL != wantURL {
		t.Errorf("Branch = %+v, want release/1.0 of my-app, not default, created, not stale, portalUrl %s", got, wantURL)
	}
}

func TestTheBranchOfACreateIsAvailableByItsGitBranchName(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "branch-create")
	session := connect(t, server.URL, staticSource(t))

	created := decodeResult[branch](t, callTool(t, session, "krci_create_branch",
		map[string]any{"project": "my-app", "name": "release/1.0"}))
	got := decodeResult[branch](t, callTool(t, session, "krci_get_branch",
		map[string]any{"project": "my-app", "branch": created.Name}))

	if got.Name != "release/1.0" || got.Project != "my-app" || got.Status != "created" || !got.Available {
		t.Errorf("Branch = %+v, want release/1.0 of my-app, created, available", got)
	}
}

func TestABranchCreateWithAGitBranchNameOfABranchOfTheProjectIsTheErrorBranchExists(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "branch-create-exists")
	code, reason, message := serverError(t, callTool(t, connect(t, server.URL, staticSource(t)), "krci_create_branch",
		map[string]any{"project": "my-app", "name": "main"}))

	wantMessage := "The Project my-app has a Branch with the Git branch main. " +
		"A create needs a Git branch name that no Branch of the Project has."
	if code != "CONFLICT" || reason != "branch_exists" || message != wantMessage {
		t.Errorf("error = %q %q %q, want CONFLICT branch_exists %q", code, reason, message, wantMessage)
	}
}

func TestABranchCreateWithNoPermissionIsTheErrorPermissionDenied(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "branch-create-forbidden")
	code, reason, message := serverError(t, callTool(t, connect(t, server.URL, staticSource(t)), "krci_create_branch",
		map[string]any{"project": "my-app", "name": "feature/x"}))

	wantMessage := "The Caller has no permission to get Projects in the namespace team-a. " +
		"A platform administrator gives this permission. A call with the same token fails."
	if code != "FORBIDDEN" || reason != "permission_denied" || message != wantMessage {
		t.Errorf("error = %q %q %q, want FORBIDDEN permission_denied %q", code, reason, message, wantMessage)
	}
}

func TestAProjectFoundByAPartOfItsNameGivesTheBranchToBuild(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "build-from-project-search")
	session := connect(t, server.URL, staticSource(t))

	projects := decodeResult[projectPage](t, callTool(t, session, "krci_list_projects", map[string]any{"search": "app"}))
	if got := projects.names(); !slices.Equal(got, []string{"my-app"}) {
		t.Fatalf("Projects of the search app = %v, want my-app only", got)
	}

	// The list with no search is of a later state of the cluster: a second Project holds app.
	all := decodeResult[projectPage](t, callTool(t, session, "krci_list_projects", map[string]any{}))
	if got := all.names(); !slices.Equal(got, []string{"gitops", "hello-app", "my-app", "my-lib"}) {
		t.Fatalf("Projects with no search = %v, want gitops, hello-app, my-app, my-lib", got)
	}

	branches := decodeResult[branchPage](t, callTool(t, session, "krci_list_branches", map[string]any{"project": "my-app"}))

	var withSecurity []string
	for _, item := range branches.Items {
		if item.SecurityPipeline != "" {
			withSecurity = append(withSecurity, item.Name)
		}
	}

	if len(branches.Items) != 2 || !slices.Equal(withSecurity, []string{"main"}) {
		t.Fatalf("Branches of my-app with a Security pipeline = %v of %d, want main of 2", withSecurity, len(branches.Items))
	}

	build := decodeResult[struct {
		PipelineRun struct {
			Name      string `json:"name"`
			Branch    string `json:"branch"`
			PortalURL string `json:"portalUrl"`
		} `json:"pipelineRun"`
	}](t, callTool(t, session, "krci_start_build", map[string]any{"project": "my-app", "branch": "main"}))

	const wantRun = "build-my-app-main-dcgvr"
	if run := build.PipelineRun; run.Name != wantRun || run.Branch != "main" ||
		run.PortalURL != "https://portal.example.com/c/main/cicd/pipelineruns/team-a/"+wantRun {
		t.Errorf("pipelineRun = %+v, want %s of main with its Portal link", run, wantRun)
	}

	release := decodeResult[struct {
		PipelineRun struct {
			Branch string `json:"branch"`
		} `json:"pipelineRun"`
	}](t, callTool(t, session, "krci_start_build", map[string]any{"project": "my-app", "branch": "release/1.0"}))
	if release.PipelineRun.Branch != "release/1.0" {
		t.Errorf("build of release/1.0: branch = %q, want release/1.0", release.PipelineRun.Branch)
	}

	// The scenario has no build of a Branch that my-app does not have: the stub answers 501.
	code, _, _ := serverError(t, callTool(t, session, "krci_start_build", map[string]any{"project": "my-app", "branch": "feature/x"}))
	if code != "NOT_IMPLEMENTED" {
		t.Errorf("build of feature/x: error code = %q, want NOT_IMPLEMENTED", code)
	}
}
