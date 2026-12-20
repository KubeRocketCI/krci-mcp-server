package mcpserver_test

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
)

type deployedProject struct {
	Project         string `json:"project"`
	Deployed        bool   `json:"deployed"`
	DeployedVersion string `json:"deployedVersion"`
	Health          string `json:"health"`
	Sync            string `json:"sync"`
	CustomValues    bool   `json:"customValues"`
	VersionSource   struct {
		Branch      string `json:"branch"`
		Environment string `json:"environment"`
	} `json:"versionSource"`
	LatestVersion string `json:"latestVersion"`
	StableVersion string `json:"stableVersion"`
}

func TestTheDeployedStateOfAnEnvironmentHasOneRowForEachProjectWithItsVersions(t *testing.T) {
	t.Parallel()

	deployedRow := func(project, version string) deployedProject {
		row := deployedProject{
			Project: project, Deployed: true, DeployedVersion: version, Health: "Healthy", Sync: "Synced",
			LatestVersion: version, StableVersion: version,
		}
		row.VersionSource.Branch = "main"

		return row
	}

	want := []deployedProject{
		deployedRow("my-app", "main-20261220-091202"),
		deployedRow("my-app-b", "main-20261220-091448"),
	}

	for _, arguments := range []map[string]any{
		{"deployment": "storefront", "environment": "dev"},
		{"deployment": "storefront", "environment": "dev", "namespace": "team-a"},
	} {
		server, _ := serveScenario(t, "environment-projects")
		state := decodeResult[struct {
			Items []deployedProject `json:"items"`
		}](t, callTool(t, connect(t, server.URL, staticSource(t)), "krci_list_environment_projects", arguments))

		if !slices.Equal(state.Items, want) {
			t.Errorf("%v: rows = %+v, want %+v", arguments, state.Items, want)
		}
	}
}

func TestAnEnvironmentProjectsErrorKeepsItsTagAndNamesTheMissingObject(t *testing.T) {
	t.Parallel()

	const forbidden = "The Caller has no permission to get Deployments in the namespace %s. " +
		"A platform administrator gives this permission. A call with the same token fails."

	tests := []struct {
		name        string
		scenario    string
		arguments   map[string]any
		wantCode    string
		wantReason  string
		wantMessage string
	}{
		{"wrong Deployment", "environment-projects", map[string]any{"deployment": "payments", "environment": "dev"},
			"NOT_FOUND", "deployment_not_found", "The namespace team-a has no Deployment payments."},
		{"wrong Environment", "environment-projects", map[string]any{"deployment": "storefront", "environment": "qa"},
			"NOT_FOUND", "environment_not_found", "The Deployment storefront has no Environment qa."},
		{"wrong namespace", "environment-projects",
			map[string]any{"deployment": "storefront", "environment": "dev", "namespace": "no-such-ns"},
			"NOT_FOUND", "deployment_not_found", "The namespace no-such-ns has no Deployment storefront."},
		{"no right", "environment-projects-forbidden", map[string]any{"deployment": "storefront", "environment": "dev"},
			"FORBIDDEN", "permission_denied", fmt.Sprintf(forbidden, "team-a")},
		{"no right in a namespace that does not exist", "environment-projects-forbidden",
			map[string]any{"deployment": "storefront", "environment": "dev", "namespace": "no-such-ns"},
			"FORBIDDEN", "permission_denied", fmt.Sprintf(forbidden, "no-such-ns")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server, _ := serveScenario(t, tt.scenario)
			code, reason, message := serverError(t, callTool(t, connect(t, server.URL, staticSource(t)),
				"krci_list_environment_projects", tt.arguments))

			if code != tt.wantCode || reason != tt.wantReason || message != tt.wantMessage {
				t.Errorf("error = %q %q %q, want %s %s %q", code, reason, message, tt.wantCode, tt.wantReason, tt.wantMessage)
			}
		})
	}
}

func TestTheEnvironmentProjectsDescriptionHoldsTheVerifyRule(t *testing.T) {
	t.Parallel()

	api, _ := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
	description := listTools(t, connect(t, api.URL, staticSource(t)))["krci_list_environment_projects"].Description

	sentences := map[string]string{
		"a wait for the Deploy run first":  "verify a deploy, wait for an end status of the Deploy run with `krci_get_pipeline_run` and `waitSeconds`",
		"one read after Succeeded":         "`Succeeded`[^.]*once",
		"a read again on Progressing":      "`Progressing` or `OutOfSync`[^.]*again later",
		"the definition of a good deploy":  "good when[^.]*`Succeeded`[^.]*`Healthy`[^.]*`Synced`[^.]*`deployedVersion`[^.]*requested Version",
		"deployed false is never deployed": "`deployed` false[^.]*never deployed",
		"the Versions to deploy":           "`latestVersion` and `stableVersion`[^.]*Versions to deploy",
		"the null Deployed version":        "never deployed[^.]*`deployedVersion` is null",
		"the null Version source":          "`versionSource` is null[^.]*cannot",
		"the image digest":                 "`imageDigest`",
	}

	for name, pattern := range sentences {
		if !regexp.MustCompile(pattern).MatchString(description) {
			t.Errorf("%s: no match for %s in %q", name, pattern, description)
		}
	}
}

func TestAnEnvironmentProjectsNameThatBreaksItsRuleIsAnIsErrorResultWithNoRequest(t *testing.T) {
	t.Parallel()

	tests := []struct {
		field     string
		name      string
		arguments map[string]any
	}{
		{"deployment", "empty Deployment", map[string]any{"deployment": "", "environment": "qa"}},
		{"deployment", "Deployment of one dot", map[string]any{"deployment": ".", "environment": "qa"}},
		{"deployment", "Deployment of two dots", map[string]any{"deployment": "..", "environment": "qa"}},
		{"deployment", "uppercase Deployment", map[string]any{"deployment": "Shop", "environment": "qa"}},
		{"deployment", "Deployment with a slash", map[string]any{"deployment": "shop/environments", "environment": "qa"}},
		{"deployment", "Deployment of 254 characters",
			map[string]any{"deployment": strings.Repeat("a", 254), "environment": "qa"}},
		{"environment", "empty Environment", map[string]any{"deployment": "billing", "environment": ""}},
		{"environment", "Environment of one dot", map[string]any{"deployment": "billing", "environment": "."}},
		{"environment", "Environment of two dots", map[string]any{"deployment": "billing", "environment": ".."}},
		{"environment", "Environment of 254 characters",
			map[string]any{"deployment": "billing", "environment": strings.Repeat("e", 254)}},
		{"environment", "no Environment", map[string]any{"deployment": "billing"}},
		{"deployment", "no Deployment", map[string]any{"environment": "qa"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			api, stub := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
			result := callTool(t, connect(t, api.URL, staticSource(t)), "krci_list_environment_projects", tt.arguments)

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
