package mcpserver_test

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const (
	deployPath    = "/rest/v1/deployments/storefront/environments/dev/deploys"
	deployRun     = "deploy-storefront-dev-567d"
	autoDeployRun = "deploy-storefront-dev-nhgwx"
)

func deployArguments(versions ...map[string]any) map[string]any {
	items := make([]any, len(versions))
	for i, version := range versions {
		items[i] = version
	}

	return map[string]any{"deployment": "storefront", "environment": "dev", "versions": items}
}

func appVersion(project, version string) map[string]any {
	return map[string]any{"project": project, "version": version}
}

func TestADeployBodyHoldsOneItemForEachProjectWithItsVersionAndItsCustomValues(t *testing.T) {
	t.Parallel()

	withNamespace := deployArguments(appVersion("my-app", "1.4.0"))
	withNamespace["namespace"] = "team-a"
	withNamespace["dryRun"] = true

	notDryRun := deployArguments(appVersion("my-app", "1.4.0"))
	notDryRun["dryRun"] = false

	tests := []struct {
		name      string
		arguments map[string]any
		wantPath  string
		wantBody  string
	}{
		{
			"two Projects, one with custom values and one with none",
			deployArguments(
				map[string]any{"project": "my-app", "version": "main-20261220-091202", "customValues": true},
				appVersion("my-app-b", "main-20261220-170905"),
			),
			deployPath,
			`{"versions":[{"customValues":true,"project":"my-app","version":"main-20261220-091202"},` +
				`{"project":"my-app-b","version":"main-20261220-170905"}]}`,
		},
		{
			"custom values false",
			deployArguments(map[string]any{"project": "my-app", "version": "1.4.0", "customValues": false}),
			deployPath,
			`{"versions":[{"customValues":false,"project":"my-app","version":"1.4.0"}]}`,
		},
		{
			"a dry run in a namespace",
			withNamespace,
			deployPath,
			`{"dryRun":true,"namespace":"team-a","versions":[{"project":"my-app","version":"1.4.0"}]}`,
		},
		{
			"dryRun false",
			notDryRun,
			deployPath,
			`{"dryRun":false,"versions":[{"project":"my-app","version":"1.4.0"}]}`,
		},
		{
			"an Environment name with URL characters",
			map[string]any{
				"deployment": "storefront", "environment": "qa/50%?#1",
				"versions": []any{appVersion("my-app", "1.4.0")},
			},
			"/rest/v1/deployments/storefront/environments/qa%2F50%25%3F%231/deploys",
			`{"versions":[{"project":"my-app","version":"1.4.0"}]}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			api, stub := newStubAPI(t, respondJSON(http.StatusCreated, `{}`))
			result := callTool(t, connect(t, api.URL, staticSource(t)), "krci_start_deploy", tt.arguments)

			if result.IsError {
				t.Fatalf("isError result: %s", text(t, result))
			}

			requests := stub.all()
			if len(requests) != 1 {
				t.Fatalf("%d requests, want 1", len(requests))
			}

			got := requests[0]
			got.body = strings.TrimSpace(got.body)

			want := request{method: http.MethodPost, path: tt.wantPath, body: tt.wantBody, bearer: tokenValue}
			if got != want {
				t.Errorf("request = %+v, want %+v", got, want)
			}
		})
	}
}

type requestedVersion struct {
	Project      string `json:"project"`
	Version      string `json:"version"`
	CustomValues *bool  `json:"customValues"`
}

func versionList(versions []requestedVersion) []string {
	list := make([]string, len(versions))

	for i, version := range versions {
		custom := "null"
		if version.CustomValues != nil {
			custom = fmt.Sprint(*version.CustomValues)
		}

		list[i] = fmt.Sprintf("%s %s %s", version.Project, version.Version, custom)
	}

	return list
}

func TestADeployThatTheAPICreatesGivesTheRunWithItsRequestedVersionsAndTheReadFollowsIt(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "deploy-created")
	session := connect(t, server.URL, staticSource(t))

	created := decodeResult[struct {
		Kind        string `json:"kind"`
		PipelineRun struct {
			Name        string             `json:"name"`
			Namespace   string             `json:"namespace"`
			Type        string             `json:"type"`
			Deployment  string             `json:"deployment"`
			Environment string             `json:"environment"`
			Status      string             `json:"status"`
			AutoDeploy  bool               `json:"autoDeploy"`
			Versions    []requestedVersion `json:"versions"`
			PortalURL   string             `json:"portalUrl"`
		} `json:"pipelineRun"`
	}](t, callTool(t, session, "krci_start_deploy", deployArguments(
		appVersion("my-app", "main-20261220-091202"), appVersion("my-app-b", "main-20261220-170905"),
	)))

	run := created.PipelineRun
	if created.Kind != "created" || run.Name != deployRun || run.Namespace != "team-a" || run.Type != "deploy" ||
		run.Deployment != "storefront" || run.Environment != "dev" || run.Status != "Pending" || run.AutoDeploy {
		t.Errorf("answer = %+v, want a created Pending Deploy run %s of storefront dev, no AutoDeploy", created, deployRun)
	}

	want := []string{"my-app main-20261220-091202 false", "my-app-b main-20261220-170905 false"}
	if got := versionList(run.Versions); !slices.Equal(got, want) {
		t.Errorf("versions = %q, want %q", got, want)
	}

	if want := "https://portal.example.com/c/main/cicd/pipelineruns/team-a/" + deployRun; run.PortalURL != want {
		t.Errorf("portalUrl = %q, want %q", run.PortalURL, want)
	}

	read := decodeResult[struct {
		Name       string             `json:"name"`
		Status     string             `json:"status"`
		AutoDeploy *bool              `json:"autoDeploy"`
		Versions   []requestedVersion `json:"versions"`
	}](t, callTool(t, session, "krci_get_pipeline_run", map[string]any{"name": run.Name, "view": "full"}))

	if read.Name != deployRun || read.Status != "Succeeded" || read.AutoDeploy == nil || *read.AutoDeploy {
		t.Errorf("read = %+v, want the Succeeded run %s with autoDeploy false", read, deployRun)
	}

	if got := versionList(read.Versions); !slices.Equal(got, want) {
		t.Errorf("versions of the read = %q, want %q", got, want)
	}
}

func TestADeployWithADryRunGivesTheManifestAndNoRun(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "deploy-dry-run")

	arguments := deployArguments(appVersion("my-app", "main-20261220-091202"), appVersion("my-app-b", "main-20261220-170905"))
	arguments["dryRun"] = true

	dry := decodeResult[struct {
		Kind        string         `json:"kind"`
		PipelineRun *struct{}      `json:"pipelineRun"`
		Manifest    map[string]any `json:"manifest"`
	}](t, callTool(t, connect(t, server.URL, staticSource(t)), "krci_start_deploy", arguments))

	if dry.Kind != "dryRun" || dry.PipelineRun != nil {
		t.Errorf("answer = %+v, want kind dryRun and no pipelineRun", dry)
	}

	metadata, _ := dry.Manifest["metadata"].(map[string]any)
	labels, _ := metadata["labels"].(map[string]any)

	if got := labels["app.edp.epam.com/cdpipeline"]; got != "storefront" {
		t.Errorf("manifest label cdpipeline = %v, want storefront", got)
	}

	spec, _ := dry.Manifest["spec"].(map[string]any)
	params, _ := spec["params"].([]any)

	var payload string

	for _, entry := range params {
		param, _ := entry.(map[string]any)
		if param["name"] == "APPLICATIONS_PAYLOAD" {
			payload, _ = param["value"].(string)
		}
	}

	for _, want := range []string{`"my-app":{"imageTag":"main-20261220-091202"`, `"my-app-b":{"imageTag":"main-20261220-170905"`} {
		if !strings.Contains(payload, want) {
			t.Errorf("manifest APPLICATIONS_PAYLOAD = %q, want it to hold %s", payload, want)
		}
	}
}

func TestTheReadOfAnAutoDeployRunGivesItsAutoDeployFlagAndItsRequestedVersionsWithNoCustomValues(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "deploy-autodeploy-run")

	read := decodeResult[struct {
		Name       string             `json:"name"`
		Type       string             `json:"type"`
		Status     string             `json:"status"`
		AutoDeploy bool               `json:"autoDeploy"`
		Versions   []requestedVersion `json:"versions"`
	}](t, callTool(t, connect(t, server.URL, staticSource(t)), "krci_get_pipeline_run",
		map[string]any{"name": autoDeployRun, "view": "full"}))

	if read.Name != autoDeployRun || read.Type != "deploy" || read.Status != "Succeeded" || !read.AutoDeploy {
		t.Errorf("read = %+v, want the Succeeded Deploy run %s with autoDeploy true", read, autoDeployRun)
	}

	want := []string{"my-app main-20261220-091202 null", "my-app-b main-20261220-091448 null"}
	if got := versionList(read.Versions); !slices.Equal(got, want) {
		t.Errorf("versions = %q, want %q", got, want)
	}
}

func TestEachRefusalOfADeployIsTheErrorObjectOfTheAPIUnchanged(t *testing.T) {
	t.Parallel()

	tests := []struct {
		scenario    string
		versions    []map[string]any
		wantCode    string
		wantReason  string
		wantMessage string
	}{
		{
			"deploy-in-progress",
			[]map[string]any{appVersion("my-app", "main-20261220-091202"), appVersion("my-app-b", "main-20261220-170905")},
			"CONFLICT", "deploy_in_progress",
			"A Deploy run or a Clean run of this Environment is in progress: " +
				"the PipelineRun deploy-storefront-dev-567d in the namespace team-a. Call again after this PipelineRun ends.",
		},
		{
			"deploy-version-not-found",
			[]map[string]any{appVersion("my-app", "0.0.0-nope"), appVersion("my-app-b", "main-20261220-170905")},
			"BAD_REQUEST", "version_not_found",
			"The Project my-app has no Version 0.0.0-nope in this Environment: the Version source is the Branch main. " +
				"The projects read of the Environment gives the Version source and the Latest version.",
		},
		{
			"deploy-project-missing",
			[]map[string]any{appVersion("my-app", "main-20261220-091202")},
			"BAD_REQUEST", "project_version_missing",
			"The request has no Version for the Project my-app-b of the Deployment storefront. " +
				"Give one item in `versions` for each Project of the Deployment.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.scenario, func(t *testing.T) {
			t.Parallel()

			server, _ := serveScenario(t, tt.scenario)

			code, reason, message := serverError(t, callTool(t, connect(t, server.URL, staticSource(t)),
				"krci_start_deploy", deployArguments(tt.versions...)))
			if code != tt.wantCode || reason != tt.wantReason || message != tt.wantMessage {
				t.Errorf("error = %q %q %q, want %s %s %q", code, reason, message, tt.wantCode, tt.wantReason, tt.wantMessage)
			}
		})
	}
}

func TestADeployInputThatBreaksTheInputSchemaIsAnIsErrorResultWithNoRequest(t *testing.T) {
	t.Parallel()

	one := []any{appVersion("my-app", "1.4.0")}

	tests := []struct {
		name      string
		arguments map[string]any
		field     string
	}{
		{"no Deployment", map[string]any{"environment": "dev", "versions": one}, "deployment"},
		{"no Environment", map[string]any{"deployment": "storefront", "versions": one}, "environment"},
		{"no versions", map[string]any{"deployment": "storefront", "environment": "dev"}, "versions"},
		{"null versions", map[string]any{"deployment": "storefront", "environment": "dev", "versions": nil}, "versions"},
		{"a Version with no project", deployArguments(map[string]any{"version": "1.4.0"}), "project"},
		{"a Version with no version", deployArguments(map[string]any{"project": "my-app"}), "version"},
		{"a keyword as a field of a Version",
			deployArguments(map[string]any{"project": "my-app", "version": "1.4.0", "stable": true}), "stable"},
		{"null custom values",
			deployArguments(map[string]any{"project": "my-app", "version": "1.4.0", "customValues": nil}), "customValues"},
		{"custom values as text",
			deployArguments(map[string]any{"project": "my-app", "version": "1.4.0", "customValues": "true"}), "customValues"},
		{"a dry run as text",
			map[string]any{"deployment": "storefront", "environment": "dev", "versions": one, "dryRun": "true"}, "dryRun"},
		{"a null dry run",
			map[string]any{"deployment": "storefront", "environment": "dev", "versions": one, "dryRun": nil}, "dryRun"},
		{"an empty Deployment", map[string]any{"deployment": "", "environment": "dev", "versions": one}, "deployment"},
		{"Deployment of one dot", map[string]any{"deployment": ".", "environment": "dev", "versions": one}, "deployment"},
		{"uppercase Deployment", map[string]any{"deployment": "Shop", "environment": "dev", "versions": one}, "deployment"},
		{"Deployment with a slash",
			map[string]any{"deployment": "shop/environments", "environment": "dev", "versions": one}, "deployment"},
		{"an empty Environment", map[string]any{"deployment": "storefront", "environment": "", "versions": one}, "environment"},
		{"Environment of one dot",
			map[string]any{"deployment": "storefront", "environment": ".", "versions": one}, "environment"},
		{"Environment of two dots",
			map[string]any{"deployment": "storefront", "environment": "..", "versions": one}, "environment"},
		{"Environment of 254 characters",
			map[string]any{"deployment": "storefront", "environment": strings.Repeat("e", 254), "versions": one}, "environment"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			api, stub := newStubAPI(t, respondJSON(http.StatusCreated, `{}`))
			result := callTool(t, connect(t, api.URL, staticSource(t)), "krci_start_deploy", tt.arguments)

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

func TestTheDeployDescriptionHoldsTheRulesOfTheWriteAndTheVerifyRuleOfTheEnvironmentProjects(t *testing.T) {
	t.Parallel()

	api, _ := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
	tools := listTools(t, connect(t, api.URL, staticSource(t)))
	description := tools["krci_start_deploy"].Description

	sentences := map[string]string{
		"every Project once":                 "every Project of the Deployment[^.]*once",
		"the Versions of the deployed state": "`latestVersion` or `stableVersion` of `krci_list_environment_projects`",
		"the Version the user names":         "or the Version the user names",
		"no keywords":                        "no `latest` or `stable` keyword",
		"an omitted customValues":            "omitted `customValues`[^.]*current value",
		"the Deploy run after a timeout":     "timeout or a 5xx[^.]*Deploy run can exist",
		"the list before a second deploy":    "`krci_list_pipeline_runs` with the Deployment, the Environment and the type Deploy",
		"deploy_in_progress names the run":   "`deploy_in_progress`[^.]*name of that run",
		"the dry run":                        "`dryRun`",
		"the run read":                       "`krci_get_pipeline_run`",
	}

	for name, pattern := range sentences {
		if !regexp.MustCompile(pattern).MatchString(description) {
			t.Errorf("%s: no match for %s in %q", name, pattern, description)
		}
	}

	listed := regexp.MustCompile(`To verify a deploy.*requested Version\.`).
		FindString(tools["krci_list_environment_projects"].Description)
	if listed == "" {
		t.Fatalf("the description of krci_list_environment_projects has no verify rule: %q",
			tools["krci_list_environment_projects"].Description)
	}

	if !strings.Contains(description, listed) {
		t.Errorf("the description holds no verify rule equal to %q: %q", listed, description)
	}

	for _, name := range regexp.MustCompile("`(krci_[a-z_]+)`").FindAllStringSubmatch(description, -1) {
		if _, ok := tools[name[1]]; !ok {
			t.Errorf("the description names %s, which is not a tool of the server", name[1])
		}
	}
}

func TestTheRunReadDescriptionNamesAutoDeployAndVersions(t *testing.T) {
	t.Parallel()

	api, _ := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
	description := listTools(t, connect(t, api.URL, staticSource(t)))["krci_get_pipeline_run"].Description

	sentences := map[string]string{
		"both fields are in the view full":  "`full` adds[^.]*`autoDeploy`[^.]*`versions`",
		"autoDeploy is true for AutoDeploy": "`autoDeploy` is true[^.]*AutoDeploy",
		"versions are the requested ones":   "`versions`[^.]*Versions that a Deploy run requests",
	}

	for name, pattern := range sentences {
		if !regexp.MustCompile(pattern).MatchString(description) {
			t.Errorf("%s: no match for %s in %q", name, pattern, description)
		}
	}
}
