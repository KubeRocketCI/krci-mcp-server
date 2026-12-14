package mcpserver_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

type deploymentPage struct {
	Items []struct {
		Name         string   `json:"name"`
		Namespace    string   `json:"namespace"`
		Projects     []string `json:"projects"`
		Environments []string `json:"environments"`
		PortalURL    string   `json:"portalUrl"`
	} `json:"items"`
	NextCursor *string `json:"nextCursor"`
}

func (p deploymentPage) names() []string {
	names := make([]string, 0, len(p.Items))
	for _, item := range p.Items {
		names = append(names, item.Name)
	}

	return names
}

type environment struct {
	Name       string  `json:"name"`
	Deployment string  `json:"deployment"`
	Order      int     `json:"order"`
	Cluster    *string `json:"cluster"`
	Namespace  *string `json:"namespace"`
	PortalURL  *string `json:"portalUrl"`
}

type environmentPage struct {
	Items      []environment `json:"items"`
	NextCursor *string       `json:"nextCursor"`
}

// places gives each Environment as order:name.
func (p environmentPage) places() []string {
	places := make([]string, 0, len(p.Items))
	for _, item := range p.Items {
		places = append(places, fmt.Sprintf("%d:%s", item.Order, item.Name))
	}

	return places
}

func TestTheDeploymentListGivesPagesSortedByNameThatTheCursorContinues(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "deployments")
	session := connect(t, server.URL, staticSource(t))

	full := decodeResult[deploymentPage](t, callTool(t, session, "krci_list_deployments", map[string]any{}))
	if got, want := full.names(), []string{"billing", "shop", "web", "wiki"}; !slices.Equal(got, want) || full.NextCursor != nil {
		t.Errorf("full page = %v, nextCursor %v; want %v, nextCursor null", got, cursorText(full.NextCursor), want)
	}

	first := decodeResult[deploymentPage](t, callTool(t, session, "krci_list_deployments", map[string]any{"limit": 2}))
	if got, want := first.names(), []string{"billing", "shop"}; !slices.Equal(got, want) || first.NextCursor == nil {
		t.Fatalf("first page = %v, nextCursor %v; want %v and a nextCursor", got, cursorText(first.NextCursor), want)
	}

	next := decodeResult[deploymentPage](t, callTool(t, session, "krci_list_deployments",
		map[string]any{"limit": 2, "cursor": *first.NextCursor}))
	if got, want := next.names(), []string{"web", "wiki"}; !slices.Equal(got, want) || next.NextCursor != nil {
		t.Errorf("next page = %v, nextCursor %v; want %v, nextCursor null", got, cursorText(next.NextCursor), want)
	}
}

func TestAnEnvironmentHasTheClusterAndTheTargetNamespaceOfTheDeploy(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "deployments")
	session := connect(t, server.URL, staticSource(t))

	deployments := decodeResult[deploymentPage](t, callTool(t, session, "krci_list_deployments", map[string]any{}))
	if len(deployments.Items) == 0 || deployments.Items[0].Name != "billing" {
		t.Fatalf("Deployments = %v, want billing first", deployments.names())
	}

	billing := deployments.Items[0]
	if billing.Namespace != "team-a" || !slices.Equal(billing.Projects, []string{"my-app"}) ||
		!slices.Equal(billing.Environments, []string{"qa", "uat"}) {
		t.Errorf("billing = %+v, want the namespace team-a, the Project my-app, the Environments qa and uat", billing)
	}

	page := decodeResult[environmentPage](t, callTool(t, session, "krci_list_environments",
		map[string]any{"deployment": billing.Name}))
	if len(page.Items) != 2 || page.NextCursor != nil {
		t.Fatalf("Environments of billing = %v, nextCursor %v; want 2, nextCursor null",
			page.places(), cursorText(page.NextCursor))
	}

	for i, name := range billing.Environments {
		got := page.Items[i]
		wantNamespace := "team-a-billing-" + name
		wantURL := "https://portal.example.com/c/main/cdpipelines/team-a/billing/stages/" + name

		if got.Name != name || got.Deployment != "billing" || got.Cluster == nil || *got.Cluster != "in-cluster" ||
			got.Namespace == nil || *got.Namespace != wantNamespace || got.PortalURL == nil || *got.PortalURL != wantURL {
			t.Errorf("Environment %d = %+v, want %s of billing in the cluster in-cluster, the namespace %s, portalUrl %s",
				i, got, name, wantNamespace, wantURL)
		}
	}
}

func TestTheEnvironmentListGivesPagesByOrderThenByNameThatTheCursorContinues(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "deployments")
	session := connect(t, server.URL, staticSource(t))

	full := decodeResult[environmentPage](t, callTool(t, session, "krci_list_environments", map[string]any{"deployment": "shop"}))
	if got, want := full.places(), []string{"0:qa", "1:uat", "2:qa", "5:perf"}; !slices.Equal(got, want) || full.NextCursor != nil {
		t.Errorf("full page = %v, nextCursor %v; want %v, nextCursor null", got, cursorText(full.NextCursor), want)
	}

	first := decodeResult[environmentPage](t, callTool(t, session, "krci_list_environments",
		map[string]any{"deployment": "shop", "limit": 2}))
	if got, want := first.places(), []string{"0:qa", "1:uat"}; !slices.Equal(got, want) || first.NextCursor == nil {
		t.Fatalf("first page = %v, nextCursor %v; want %v and a nextCursor", got, cursorText(first.NextCursor), want)
	}

	next := decodeResult[environmentPage](t, callTool(t, session, "krci_list_environments",
		map[string]any{"deployment": "shop", "limit": 2, "cursor": *first.NextCursor}))
	if got, want := next.places(), []string{"2:qa", "5:perf"}; !slices.Equal(got, want) || next.NextCursor != nil {
		t.Errorf("next page = %v, nextCursor %v; want %v, nextCursor null", got, cursorText(next.NextCursor), want)
	}

	code, reason, message := serverError(t, callTool(t, session, "krci_list_environments",
		map[string]any{"deployment": "billing", "limit": 2, "cursor": *first.NextCursor}))

	wantMessage := "The input is not valid. `cursor` is not the nextCursor of a list with the same filters."
	if code != "BAD_REQUEST" || reason != "invalid_input" || message != wantMessage {
		t.Errorf("cursor of another Deployment: error = %q %q %q, want BAD_REQUEST invalid_input %q",
			code, reason, message, wantMessage)
	}
}

func TestAnEmptyListIsASuccessResult(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		tool      string
		arguments map[string]any
	}{
		{"Deployment with no Environment", "krci_list_environments", map[string]any{"deployment": "wiki"}},
		{"namespace that does not exist", "krci_list_deployments", map[string]any{"namespace": "no-such-ns"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server, _ := serveScenario(t, "deployments")
			result := callTool(t, connect(t, server.URL, staticSource(t)), tt.tool, tt.arguments)

			if result.IsError {
				t.Fatalf("isError result: %s", text(t, result))
			}

			if got, want := text(t, result), `{"items":[],"nextCursor":null}`; got != want {
				t.Errorf("text = %s, want %s", got, want)
			}
		})
	}
}

func TestAWrongDeploymentIsDeploymentNotFoundThatNamesIt(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		arguments   map[string]any
		wantMessage string
	}{
		{"wrong name", map[string]any{"deployment": "payments"}, "The namespace team-a has no Deployment payments."},
		{"wrong namespace", map[string]any{"deployment": "billing", "namespace": "no-such-ns"},
			"The namespace no-such-ns has no Deployment billing."},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server, _ := serveScenario(t, "deployments")
			code, reason, message := serverError(t, callTool(t, connect(t, server.URL, staticSource(t)),
				"krci_list_environments", tt.arguments))

			if code != "NOT_FOUND" || reason != "deployment_not_found" || message != tt.wantMessage {
				t.Errorf("error = %q %q %q, want NOT_FOUND deployment_not_found %q", code, reason, message, tt.wantMessage)
			}
		})
	}
}

func TestADeploymentOrEnvironmentListLimitOutOfRangeIsTheErrorOfTheAPI(t *testing.T) {
	t.Parallel()

	tests := []struct {
		tool        string
		arguments   map[string]any
		wantMessage string
	}{
		{"krci_list_deployments", map[string]any{"limit": 0}, "The input is not valid. `limit` must be 1 or more."},
		{"krci_list_deployments", map[string]any{"limit": 101}, "The input is not valid. `limit` must be 100 or less."},
		{"krci_list_environments", map[string]any{"deployment": "billing", "limit": 0},
			"The input is not valid. `limit` must be 1 or more."},
		{"krci_list_environments", map[string]any{"deployment": "billing", "limit": 101},
			"The input is not valid. `limit` must be 100 or less."},
	}

	for _, tt := range tests {
		t.Run(tt.tool+" "+tt.wantMessage, func(t *testing.T) {
			t.Parallel()

			server, _ := serveScenario(t, "deployments")
			code, reason, message := serverError(t, callTool(t, connect(t, server.URL, staticSource(t)), tt.tool, tt.arguments))

			if code != "BAD_REQUEST" || reason != "invalid_input" || message != tt.wantMessage {
				t.Errorf("error = %q %q %q, want BAD_REQUEST invalid_input %q", code, reason, message, tt.wantMessage)
			}
		})
	}
}

func TestADeploymentCallWithNoPermissionNamesTheVerbTheResourceAndTheNamespace(t *testing.T) {
	t.Parallel()

	denied := func(what, namespace string) string {
		return "The Caller has no permission to " + what + " in the namespace " + namespace + ". " +
			"A platform administrator gives this permission. A call with the same token fails."
	}

	billing := map[string]any{"deployment": "billing"}

	tests := []struct {
		name        string
		scenario    string
		tool        string
		arguments   map[string]any
		wantMessage string
	}{
		{"no right: Deployment list", "deployments-forbidden", "krci_list_deployments", map[string]any{},
			denied("list Deployments", "team-a")},
		{"no right: Deployment list of a namespace that does not exist", "deployments-forbidden",
			"krci_list_deployments", map[string]any{"namespace": "no-such-ns"}, denied("list Deployments", "no-such-ns")},
		{"no right: Environment list", "deployments-forbidden", "krci_list_environments", billing,
			denied("get Deployments", "team-a")},
		{"no right: Environment list of a namespace that does not exist", "deployments-forbidden",
			"krci_list_environments", map[string]any{"deployment": "billing", "namespace": "no-such-ns"},
			denied("get Deployments", "no-such-ns")},
		{"no right on Environments: Deployment list", "deployments-forbidden-environments",
			"krci_list_deployments", map[string]any{}, denied("list Environments", "team-a")},
		{"no right on Environments: Environment list", "deployments-forbidden-environments",
			"krci_list_environments", billing, denied("list Environments", "team-a")},
		{"no right on TriggerTemplates: Environment list", "deployments-forbidden-trigger-templates",
			"krci_list_environments", billing, denied("get TriggerTemplates", "team-a")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server, _ := serveScenario(t, tt.scenario)
			code, reason, message := serverError(t, callTool(t, connect(t, server.URL, staticSource(t)), tt.tool, tt.arguments))

			if code != "FORBIDDEN" || reason != "permission_denied" || message != tt.wantMessage {
				t.Errorf("error = %q %q %q, want FORBIDDEN permission_denied %q", code, reason, message, tt.wantMessage)
			}
		})
	}
}

func TestADeploymentNameThatBreaksTheNameRuleIsAnIsErrorResultWithNoRequest(t *testing.T) {
	t.Parallel()

	names := map[string]string{
		"empty":               "",
		"one dot":             ".",
		"two dots":            "..",
		"uppercase":           "Shop",
		"slash":               "shop/environments",
		"254 characters":      strings.Repeat("a", 254),
		"underscore":          "shop_v2",
		"leading dash":        "-shop",
		"empty label":         "shop..v2",
		"trailing dot":        "shop.",
		"label with dash end": "shop-.v2",
	}

	for name, deployment := range names {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			api, stub := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
			result := callTool(t, connect(t, api.URL, staticSource(t)), "krci_list_environments",
				map[string]any{"deployment": deployment})

			if !result.IsError {
				t.Errorf("result has no isError: %s", text(t, result))
			}

			if got := text(t, result); !strings.Contains(got, "/properties/deployment") {
				t.Errorf("result %q does not name the field deployment", got)
			}

			if got := len(stub.all()); got != 0 {
				t.Errorf("the API got %d requests, want none", got)
			}
		})
	}
}
