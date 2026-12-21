package mcpserver_test

import (
	"net/http"
	"regexp"
	"slices"
	"testing"
)

type featureRun struct {
	Name         string  `json:"name"`
	Namespace    string  `json:"namespace"`
	Project      string  `json:"project"`
	Branch       string  `json:"branch"`
	Type         string  `json:"type"`
	Status       string  `json:"status"`
	CommitSha    *string `json:"commitSha"`
	GitTag       *string `json:"gitTag"`
	RerunOf      *string `json:"rerunOf"`
	PortalURL    string  `json:"portalUrl"`
	FailureCause *struct {
		Task    string  `json:"task"`
		Step    string  `json:"step"`
		Excerpt *string `json:"excerpt"`
	} `json:"failureCause"`
}

type featureBranch struct {
	branch

	LastBuildRun *featureRun `json:"lastBuildRun"`
}

type featurePage struct {
	Items      []featureBranch `json:"items"`
	NextCursor *string         `json:"nextCursor"`
	Archive    string          `json:"archive"`
}

func (p featurePage) projects() []string {
	projects := make([]string, 0, len(p.Items))
	for _, item := range p.Items {
		projects = append(projects, item.Project)
	}

	return projects
}

func (p featurePage) branch(t *testing.T, project string) featureBranch {
	t.Helper()

	for _, item := range p.Items {
		if item.Project == project {
			return item
		}
	}

	t.Fatalf("no item of the Project %s in %v", project, p.projects())

	return featureBranch{}
}

func TestAFeatureReadGivesTheBranchOfEachProjectWithItsLastBuildRunOrNull(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "branches-find")
	page := decodeResult[featurePage](t, callTool(t, connect(t, server.URL, staticSource(t)), "krci_find_branches",
		map[string]any{"name": "feature/t17972"}))

	if got, want := page.projects(), []string{"my-app", "my-lib"}; !slices.Equal(got, want) {
		t.Fatalf("Projects = %v, want %v", got, want)
	}

	if page.NextCursor != nil || page.Archive != "ready" {
		t.Errorf("nextCursor %v, archive %q; want null and ready", cursorText(page.NextCursor), page.Archive)
	}

	for _, item := range page.Items {
		if item.Name != "feature/t17972" || item.Default || !item.Available {
			t.Errorf("Branch = %+v, want feature/t17972 of %s, not default, available", item.branch, item.Project)
		}
	}

	run := page.branch(t, "my-app").LastBuildRun
	if run == nil {
		t.Fatal("my-app has no lastBuildRun, want the Build run")
	}

	const wantRun = "build-my-app-feature-t17972-2e6e2-lctp7"

	wantURL := "https://portal.example.com/c/main/cicd/pipelineruns/team-a/" + wantRun
	if run.Name != wantRun || run.Type != "build" || run.Branch != "feature/t17972" || run.Status != "Cancelled" ||
		run.PortalURL != wantURL || run.FailureCause != nil {
		t.Errorf("lastBuildRun of my-app = %+v, want %s, build, feature/t17972, Cancelled, %s, no failureCause",
			run, wantRun, wantURL)
	}

	if got := page.branch(t, "my-lib").LastBuildRun; got != nil {
		t.Errorf("lastBuildRun of my-lib = %+v, want null: no Build run", got)
	}
}

func TestTheLastBuildRunOfAFailedBuildHasItsFailureCauseGitTagAndSourceRun(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "branches-find")
	page := decodeResult[featurePage](t, callTool(t, connect(t, server.URL, staticSource(t)), "krci_find_branches",
		map[string]any{"name": "main"}))

	if got, want := page.projects(), []string{"gitops", "my-app", "my-lib"}; !slices.Equal(got, want) {
		t.Fatalf("Projects = %v, want %v", got, want)
	}

	if got := page.branch(t, "gitops"); got.LastBuildRun != nil || !got.Default {
		t.Errorf("gitops = %+v, want the default Branch with no Build run", got)
	}

	run := page.branch(t, "my-lib").LastBuildRun
	if run == nil || run.Status != "Failed" || run.FailureCause == nil {
		t.Fatalf("lastBuildRun of my-lib = %+v, want a Failed run with a failureCause", run)
	}

	if cause := run.FailureCause; cause.Task != "sonar" || cause.Step != "sonar-scanner" || cause.Excerpt == nil {
		t.Errorf("failureCause = %+v, want the Task sonar, the Step sonar-scanner and an excerpt", cause)
	}

	const wantSource = "r-build-my-lib-main-hgr52-1b02-e37b-9e8c-07eb"

	if run.RerunOf == nil || *run.RerunOf != wantSource || run.GitTag == nil || *run.GitTag != "main-20261220-092135" {
		t.Errorf("rerunOf %v, gitTag %v; want %s and main-20261220-092135", run.RerunOf, run.GitTag, wantSource)
	}
}

func TestAFeatureReadGivesPagesSortedByProjectThatTheCursorContinues(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "branches-find")
	session := connect(t, server.URL, staticSource(t))

	var (
		cursor   *string
		projects []string
	)

	for page := 1; page <= 3; page++ {
		arguments := map[string]any{"name": "main", "limit": 1}
		if cursor != nil {
			arguments["cursor"] = *cursor
		}

		got := decodeResult[featurePage](t, callTool(t, session, "krci_find_branches", arguments))
		if len(got.Items) != 1 {
			t.Fatalf("page %d has %d items, want 1", page, len(got.Items))
		}

		projects = append(projects, got.projects()...)
		cursor = got.NextCursor

		if last := page == 3; last != (cursor == nil) {
			t.Fatalf("page %d: nextCursor %v, want null only on page 3", page, cursorText(cursor))
		}
	}

	if want := []string{"gitops", "my-app", "my-lib"}; !slices.Equal(projects, want) {
		t.Errorf("Projects of the pages = %v, want %v", projects, want)
	}

	code, reason, message := serverError(t, callTool(t, session, "krci_find_branches",
		map[string]any{"name": "main", "limit": 1, "cursor": "forged-cursor"}))

	wantMessage := "The input is not valid. `cursor` is not the nextCursor of a list with the same filters."
	if code != "BAD_REQUEST" || reason != "invalid_input" || message != wantMessage {
		t.Errorf("forged cursor: error = %q %q %q, want BAD_REQUEST invalid_input %q", code, reason, message, wantMessage)
	}
}

func TestAFeatureReadInANamespaceThatDoesNotExistIsEmptyOrPermissionDenied(t *testing.T) {
	t.Parallel()

	arguments := map[string]any{"name": "main", "namespace": "no-such-ns"}

	t.Run("a Caller with a cluster-wide right", func(t *testing.T) {
		t.Parallel()

		server, _ := serveScenario(t, "branches-find")
		result := callTool(t, connect(t, server.URL, staticSource(t)), "krci_find_branches", arguments)

		const want = `{"items":[],"nextCursor":null,"archive":"ready"}`
		if got := text(t, result); result.IsError || got != want {
			t.Errorf("result = %s, isError %v; want %s, no isError", got, result.IsError, want)
		}
	})

	t.Run("a Caller with no right", func(t *testing.T) {
		t.Parallel()

		server, _ := serveScenario(t, "branches-find-forbidden")
		code, reason, message := serverError(t, callTool(t, connect(t, server.URL, staticSource(t)), "krci_find_branches", arguments))

		wantMessage := "The Caller has no permission to list Projects in the namespace no-such-ns. " +
			"A platform administrator gives this permission. A call with the same token fails."
		if code != "FORBIDDEN" || reason != "permission_denied" || message != wantMessage {
			t.Errorf("error = %q %q %q, want FORBIDDEN permission_denied %q", code, reason, message, wantMessage)
		}
	})
}

func TestAFeatureReadWithAnInProgressBuildRunHasNoGitTagAndNoFailureCause(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "feature-from-zero")
	page := decodeResult[featurePage](t, callTool(t, connect(t, server.URL, staticSource(t)), "krci_find_branches",
		map[string]any{"name": "feature/t17972"}))

	run := page.branch(t, "my-app").LastBuildRun
	if run == nil || run.Status != "Running" || run.GitTag != nil || run.FailureCause != nil {
		t.Errorf("lastBuildRun of my-app = %+v, want a Running run with no gitTag and no failureCause", run)
	}

	if got := page.branch(t, "my-lib").LastBuildRun; got != nil {
		t.Errorf("lastBuildRun of my-lib = %+v, want null: no Build run", got)
	}
}

func TestTheFindBranchesDescriptionSaysThatANullLastBuildRunCanHideARunThatWasNotRead(t *testing.T) {
	t.Parallel()

	api, _ := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
	description := listTools(t, connect(t, api.URL, staticSource(t)))["krci_find_branches"].Description

	causes := map[string]*regexp.Regexp{
		"no Build run":              regexp.MustCompile("`lastBuildRun`[^.]*null when the Branch has no Build run"),
		"a run that was not read":   regexp.MustCompile("`lastBuildRun`[^.]*also null[^.]*run could not be read"),
		"an archive that is not up": regexp.MustCompile("`archive` not `ready`[^.]*miss an archived run"),
	}

	for cause, sentence := range causes {
		if !sentence.MatchString(description) {
			t.Errorf("no sentence names the cause of a null lastBuildRun: %s; description: %s", cause, description)
		}
	}
}
