package mcpserver_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

type projectPage struct {
	Items []struct {
		Name string `json:"name"`
	} `json:"items"`
	NextCursor *string `json:"nextCursor"`
}

func (p projectPage) names() []string {
	names := make([]string, 0, len(p.Items))
	for _, item := range p.Items {
		names = append(names, item.Name)
	}

	return names
}

func TestTheProjectListGivesPagesSortedByNameThatTheCursorContinues(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "projects")
	session := connect(t, server.URL, staticSource(t))

	full := decodeResult[projectPage](t, callTool(t, session, "krci_list_projects", map[string]any{}))
	if got, want := full.names(), []string{"gitops", "my-app", "my-lib"}; !slices.Equal(got, want) || full.NextCursor != nil {
		t.Errorf("full page = %v, nextCursor %v; want %v, nextCursor null", got, cursorText(full.NextCursor), want)
	}

	first := decodeResult[projectPage](t, callTool(t, session, "krci_list_projects", map[string]any{"limit": 2}))
	if got, want := first.names(), []string{"gitops", "my-app"}; !slices.Equal(got, want) || first.NextCursor == nil {
		t.Fatalf("first page = %v, nextCursor %v; want %v and a nextCursor", got, cursorText(first.NextCursor), want)
	}

	next := decodeResult[projectPage](t, callTool(t, session, "krci_list_projects",
		map[string]any{"limit": 2, "cursor": *first.NextCursor}))
	if got, want := next.names(), []string{"my-lib"}; !slices.Equal(got, want) || next.NextCursor != nil {
		t.Errorf("next page = %v, nextCursor %v; want %v, nextCursor null", got, cursorText(next.NextCursor), want)
	}

	code, reason, message := serverError(t, callTool(t, session, "krci_list_projects",
		map[string]any{"limit": 2, "type": "library", "cursor": *first.NextCursor}))

	wantMessage := "The input is not valid. `cursor` is not the nextCursor of a list with the same filters."
	if code != "BAD_REQUEST" || reason != "invalid_input" || message != wantMessage {
		t.Errorf("cursor with other filters: error = %q %q %q, want BAD_REQUEST invalid_input %q", code, reason, message, wantMessage)
	}
}

func TestTheProjectListGivesOnlyTheProjectsOfTheNamespaceThatMatchTheFilters(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		arguments map[string]any
		want      []string
	}{
		{"type", map[string]any{"type": "library"}, []string{"my-lib"}},
		{"search in lowercase", map[string]any{"search": "app"}, []string{"my-app"}},
		{"search in uppercase", map[string]any{"search": "APP"}, []string{"my-app"}},
		{"search with no match", map[string]any{"search": "payment"}, []string{}},
		{"namespace that does not exist", map[string]any{"namespace": "no-such-ns"}, []string{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server, _ := serveScenario(t, "projects")
			page := decodeResult[projectPage](t, callTool(t, connect(t, server.URL, staticSource(t)),
				"krci_list_projects", tt.arguments))

			if got := page.names(); !slices.Equal(got, tt.want) || page.NextCursor != nil {
				t.Errorf("page = %v, nextCursor %v; want %v, nextCursor null", got, cursorText(page.NextCursor), tt.want)
			}
		})
	}
}

func TestAProjectReadGivesTheCIToolTheDefaultBranchAndThePortalLink(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "projects")
	project := decodeResult[struct {
		Name          string `json:"name"`
		Namespace     string `json:"namespace"`
		DefaultBranch string `json:"defaultBranch"`
		CITool        string `json:"ciTool"`
		Available     bool   `json:"available"`
		PortalURL     string `json:"portalUrl"`
	}](t, callTool(t, connect(t, server.URL, staticSource(t)), "krci_get_project", map[string]any{"project": "my-app"}))

	want := "https://portal.example.com/c/main/projects/team-a/my-app"
	if project.Name != "my-app" || project.Namespace != "team-a" || project.DefaultBranch != "main" ||
		project.CITool != "tekton" || !project.Available || project.PortalURL != want {
		t.Errorf("project = %+v, want my-app in team-a, Branch main, ciTool tekton, available, portalUrl %s", project, want)
	}
}

func TestAProjectNameThatBreaksTheNameRuleIsAnIsErrorResultWithNoRequest(t *testing.T) {
	t.Parallel()

	names := map[string]string{
		"empty":                   "",
		"one dot":                 ".",
		"two dots":                "..",
		"uppercase":               "My-App",
		"underscore":              "my_app",
		"leading dash":            "-app",
		"slash":                   "my-app/branches",
		"empty label":             "my..app",
		"254 characters":          strings.Repeat("a", 254),
		"label that ends in dash": "my-.app",
	}

	for name, project := range names {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			api, stub := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
			result := callTool(t, connect(t, api.URL, staticSource(t)), "krci_get_project", map[string]any{"project": project})

			if !result.IsError {
				t.Errorf("result has no isError: %s", text(t, result))
			}

			if got := text(t, result); !strings.Contains(got, "/properties/project") {
				t.Errorf("result %q does not name the field project", got)
			}

			if got := len(stub.all()); got != 0 {
				t.Errorf("the API got %d requests, want none", got)
			}
		})
	}
}

func TestAProjectListLimitOutOfRangeIsTheErrorOfTheAPI(t *testing.T) {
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

			server, _ := serveScenario(t, "projects")
			code, reason, message := serverError(t, callTool(t, connect(t, server.URL, staticSource(t)),
				"krci_list_projects", map[string]any{"limit": tt.limit}))

			if code != "BAD_REQUEST" || reason != "invalid_input" || message != tt.wantMessage {
				t.Errorf("error = %q %q %q, want BAD_REQUEST invalid_input %q", code, reason, message, tt.wantMessage)
			}
		})
	}
}

func TestAProjectCallWithNoPermissionNamesTheVerbTheResourceAndTheNamespace(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		tool        string
		arguments   map[string]any
		wantMessage string
	}{
		{"list", "krci_list_projects", map[string]any{},
			"The Caller has no permission to list Projects in the namespace team-a. " +
				"A platform administrator gives this permission. A call with the same token fails."},
		{"list of a namespace that does not exist", "krci_list_projects", map[string]any{"namespace": "no-such-ns"},
			"The Caller has no permission to list Projects in the namespace no-such-ns. " +
				"A platform administrator gives this permission. A call with the same token fails."},
		{"read", "krci_get_project", map[string]any{"project": "my-app"},
			"The Caller has no permission to get Projects in the namespace team-a. " +
				"A platform administrator gives this permission. A call with the same token fails."},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server, _ := serveScenario(t, "projects-forbidden")
			code, reason, message := serverError(t, callTool(t, connect(t, server.URL, staticSource(t)), tt.tool, tt.arguments))

			if code != "FORBIDDEN" || reason != "permission_denied" || message != tt.wantMessage {
				t.Errorf("error = %q %q %q, want FORBIDDEN permission_denied %q", code, reason, message, tt.wantMessage)
			}
		})
	}
}
