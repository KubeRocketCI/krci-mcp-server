package mcpserver_test

import (
	"encoding/json"
	"testing"
)

const (
	rerunName     = "r-build-my-app-main-lr45c-1e5a"
	sourceRunName = "build-my-app-main-lr45c"
)

type rerunOfField struct {
	Name    string          `json:"name"`
	RerunOf json.RawMessage `json:"rerunOf"`
}

func (r rerunOfField) value(t *testing.T) *string {
	t.Helper()

	if string(r.RerunOf) == "" {
		t.Fatalf("%s: the result has no rerunOf field", r.Name)
	}

	var value *string
	if err := json.Unmarshal(r.RerunOf, &value); err != nil {
		t.Fatalf("%s: rerunOf %s: %v", r.Name, r.RerunOf, err)
	}

	return value
}

func TestTheReadOfAPipelineRunGivesRerunOfOfARerunAndNullOfItsSourceRun(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "rerun-of")
	session := connect(t, server.URL, staticSource(t))

	rerun := decodeResult[rerunOfField](t, callTool(t, session, "krci_get_pipeline_run", map[string]any{"name": rerunName}))
	if got := rerun.value(t); got == nil || *got != sourceRunName {
		t.Errorf("rerunOf of %s = %s, want %q", rerunName, rerun.RerunOf, sourceRunName)
	}

	source := decodeResult[rerunOfField](t, callTool(t, session, "krci_get_pipeline_run", map[string]any{"name": sourceRunName}))
	if got := source.value(t); got != nil {
		t.Errorf("rerunOf of %s = %q, want null", sourceRunName, *got)
	}
}

func TestTheListOfPipelineRunsGivesRerunOfOfEachLiveItem(t *testing.T) {
	t.Parallel()

	const (
		newRerun    = "r-build-my-app-b-main-hgr52-1b02-e37b-9e8c-07eb-176e"
		itsSource   = "r-build-my-app-b-main-hgr52-1b02-e37b-9e8c-07eb"
		sourceOfIts = "r-build-my-app-b-main-hgr52-1b02-e37b-9e8c"
	)

	server, _ := serveScenario(t, "rerun-of")
	session := connect(t, server.URL, staticSource(t))

	page := decodeResult[struct {
		Items []rerunOfField `json:"items"`
	}](t, callTool(t, session, "krci_list_pipeline_runs",
		map[string]any{"project": "my-app-b", "branch": "main", "type": "build", "limit": 2}))

	want := []struct{ name, rerunOf string }{{newRerun, itsSource}, {itsSource, sourceOfIts}}
	if len(page.Items) != len(want) {
		t.Fatalf("the list has %d items, want %d", len(page.Items), len(want))
	}

	for i, item := range page.Items {
		if item.Name != want[i].name {
			t.Errorf("item %d = %s, want %s", i, item.Name, want[i].name)
		}

		if got := item.value(t); got == nil || *got != want[i].rerunOf {
			t.Errorf("rerunOf of %s = %s, want %q", item.Name, item.RerunOf, want[i].rerunOf)
		}
	}
}
