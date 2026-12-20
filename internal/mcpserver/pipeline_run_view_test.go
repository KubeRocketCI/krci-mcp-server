package mcpserver_test

import (
	"encoding/json"
	"slices"
	"testing"
)

type pipelineRunAnswer map[string]json.RawMessage

func (a pipelineRunAnswer) string(t *testing.T, field string) string {
	t.Helper()

	var value *string
	if err := json.Unmarshal(a[field], &value); err != nil || value == nil {
		t.Fatalf("%s = %s, want a string", field, a[field])
	}

	return *value
}

func (a pipelineRunAnswer) has(field string) bool {
	_, ok := a[field]

	return ok
}

func TestTheReadOfAPipelineRunGivesTheBasicViewByDefaultAndTheFullViewOnRequest(t *testing.T) {
	t.Parallel()

	const (
		name   = "build-my-app-b-main-n9q6j"
		gitTag = "main-20261220-170648"
	)

	server, _ := serveScenario(t, "pipeline-run-views")
	session := connect(t, server.URL, staticSource(t))

	basic := decodeResult[pipelineRunAnswer](t, callTool(t, session, "krci_get_pipeline_run", map[string]any{"name": name}))
	if got := basic.string(t, "status"); got != "Succeeded" {
		t.Errorf("basic status = %q, want Succeeded", got)
	}

	if got := basic.string(t, "gitTag"); got != gitTag {
		t.Errorf("basic gitTag = %q, want %q", got, gitTag)
	}

	for _, field := range []string{"tasks", "results"} {
		if basic.has(field) {
			t.Errorf("the default read has %s: the view basic has no such field", field)
		}
	}

	full := decodeResult[pipelineRunAnswer](t,
		callTool(t, session, "krci_get_pipeline_run", map[string]any{"name": name, "view": "full"}))

	for _, field := range []string{"tasks", "results"} {
		if !full.has(field) {
			t.Errorf("the view full has no %s", field)
		}
	}

	if got := full.string(t, "gitTag"); got != gitTag {
		t.Errorf("full gitTag = %q, want %q", got, gitTag)
	}

	for field, value := range basic {
		if !slices.Equal(full[field], value) {
			t.Errorf("%s differs: basic %s, full %s", field, value, full[field])
		}
	}
}

func TestTheBasicViewOfAFailedPipelineRunHasTheFailureCauseAndOfARunningOneHasNone(t *testing.T) {
	t.Parallel()

	const name = "build-my-app-b-main-fsqhj"

	server, _ := serveScenario(t, "pipeline-run-views")
	session := connect(t, server.URL, staticSource(t))

	running := decodeResult[pipelineRunAnswer](t, callTool(t, session, "krci_get_pipeline_run", map[string]any{"name": name, "waitSeconds": 0}))
	if got := running.string(t, "status"); got != "Running" {
		t.Errorf("first status = %q, want Running", got)
	}

	if got := string(running["failureCause"]); got != "null" {
		t.Errorf("failureCause of the running PipelineRun = %s, want null", got)
	}

	failed := decodeResult[pipelineRunAnswer](t, callTool(t, session, "krci_get_pipeline_run", map[string]any{"name": name}))
	if got := failed.string(t, "status"); got != "Failed" {
		t.Errorf("second status = %q, want Failed", got)
	}

	var cause struct {
		Task string `json:"task"`
	}
	if err := json.Unmarshal(failed["failureCause"], &cause); err != nil || cause.Task != "container-build" {
		t.Errorf("failureCause = %s, want the failed Task container-build", failed["failureCause"])
	}

	if failed.has("tasks") {
		t.Error("the default read has tasks: the view basic has no such field")
	}
}
