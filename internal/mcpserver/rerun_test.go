package mcpserver_test

import (
	"testing"
)

const (
	failedBuildRun = "build-my-app-main-q2gdh"
	createdRerun   = "r-build-my-app-main-q2gdh-4e6c"
	changedImage   = "docker.io/golang:1.27-trixie"
)

func TestARerunGivesTheNewRunWithItsSourceRunAndItsPortalLinkAndTheReadFollowsIt(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "rerun-created")
	session := connect(t, server.URL, staticSource(t))

	created := decodeResult[struct {
		Kind        string `json:"kind"`
		PipelineRun struct {
			Name      string  `json:"name"`
			Namespace string  `json:"namespace"`
			Project   string  `json:"project"`
			Branch    string  `json:"branch"`
			Type      string  `json:"type"`
			Status    string  `json:"status"`
			RerunOf   *string `json:"rerunOf"`
			PortalURL string  `json:"portalUrl"`
		} `json:"pipelineRun"`
	}](t, callTool(t, session, "krci_rerun_pipeline_run", map[string]any{
		"name": failedBuildRun, "params": map[string]any{"image": changedImage},
	}))

	run := created.PipelineRun
	if created.Kind != "created" || run.Name != createdRerun || run.Namespace != "team-a" ||
		run.Project != "my-app" || run.Branch != "main" || run.Type != "build" || run.Status != "Pending" {
		t.Errorf("answer = %+v, want a created Pending Build run %s of my-app main in team-a", created, createdRerun)
	}

	if run.RerunOf == nil || *run.RerunOf != failedBuildRun {
		t.Errorf("rerunOf = %v, want %s", run.RerunOf, failedBuildRun)
	}

	if want := "https://portal.example.com/c/main/cicd/pipelineruns/team-a/" + createdRerun; run.PortalURL != want {
		t.Errorf("portalUrl = %q, want %q", run.PortalURL, want)
	}

	read := decodeResult[rerunOfField](t, callTool(t, session, "krci_get_pipeline_run", map[string]any{"name": run.Name}))
	if got := read.value(t); got == nil || *got != failedBuildRun {
		t.Errorf("rerunOf of the read of %s = %s, want %q", run.Name, read.RerunOf, failedBuildRun)
	}
}

func TestARerunWithADryRunGivesTheManifestOfTheRerunAndNoRun(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "rerun-dry-run")

	dry := decodeResult[struct {
		Kind        string         `json:"kind"`
		PipelineRun *struct{}      `json:"pipelineRun"`
		Manifest    map[string]any `json:"manifest"`
	}](t, callTool(t, connect(t, server.URL, staticSource(t)), "krci_rerun_pipeline_run", map[string]any{
		"name": failedBuildRun, "dryRun": true, "params": map[string]any{"image": changedImage},
	}))

	if dry.Kind != "dryRun" || dry.PipelineRun != nil {
		t.Errorf("answer = %+v, want kind dryRun and no pipelineRun", dry)
	}

	metadata, _ := dry.Manifest["metadata"].(map[string]any)
	labels, _ := metadata["labels"].(map[string]any)

	if got := labels["dashboard.tekton.dev/rerunOf"]; got != failedBuildRun {
		t.Errorf("manifest label rerunOf = %v, want %s", got, failedBuildRun)
	}

	spec, _ := dry.Manifest["spec"].(map[string]any)
	params, _ := spec["params"].([]any)

	found := false

	for _, entry := range params {
		param, _ := entry.(map[string]any)
		if param["name"] == "image" {
			found = true

			if param["value"] != changedImage {
				t.Errorf("manifest param image = %v, want %s", param["value"], changedImage)
			}
		}
	}

	if !found {
		t.Errorf("manifest params = %v, want a param image", params)
	}
}

func TestEachRefusalOfARerunIsTheErrorObjectOfTheAPIUnchanged(t *testing.T) {
	t.Parallel()

	tests := []struct {
		scenario    string
		arguments   map[string]any
		wantCode    string
		wantReason  string
		wantMessage string
	}{
		{
			"rerun-build-in-progress",
			map[string]any{"name": failedBuildRun},
			"CONFLICT", "build_in_progress",
			"A build of this Branch is in progress: the PipelineRun r-build-my-app-main-q2gdh-f761 in the namespace team-a. " +
				"Start a new build after this PipelineRun ends.",
		},
		{
			"rerun-superseded",
			map[string]any{"name": failedBuildRun},
			"CONFLICT", "rerun_superseded",
			"A newer Build run of this Branch exists: the PipelineRun r-build-my-app-main-q2gdh-f761 in the namespace team-a. " +
				"A Rerun of the PipelineRun build-my-app-main-q2gdh can build an old commit again. " +
				"Start a new build of the Branch, or Rerun the newer PipelineRun.",
		},
		{
			"rerun-managed-param",
			map[string]any{"name": failedBuildRun, "params": map[string]any{"git-source-url": "git@gitlab.example.com:other/repo.git"}},
			"BAD_REQUEST", "managed_param_override",
			"The Portal manages the parameter git-source-url for this run type. Remove it from the request.",
		},
		{
			"rerun-param-not-declared",
			map[string]any{"name": failedBuildRun, "params": map[string]any{"no-such-param": "x"}},
			"BAD_REQUEST", "param_not_declared",
			"The Pipeline gitlab-go-gin-app-build-default does not declare the parameter no-such-param as a text parameter. " +
				"Remove it from the request or choose a declared text parameter.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.scenario, func(t *testing.T) {
			t.Parallel()

			server, _ := serveScenario(t, tt.scenario)

			code, reason, message := serverError(t, callTool(t, connect(t, server.URL, staticSource(t)),
				"krci_rerun_pipeline_run", tt.arguments))
			if code != tt.wantCode || reason != tt.wantReason || message != tt.wantMessage {
				t.Errorf("error = %q %q %q, want %s %s %q", code, reason, message, tt.wantCode, tt.wantReason, tt.wantMessage)
			}
		})
	}
}
