package mcpserver_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	storedSchemas = "testdata/tools"
	updateEnvVar  = "UPDATE_TOOL_SCHEMAS"
	updateHint    = "If the change is deliberate, run 'make tool-schemas' to update the stored copy, " +
		"then run the evaluation set before you commit it."
)

func TestEachToolSchemaEqualsItsStoredCopy(t *testing.T) {
	api, _ := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
	tools := listTools(t, connect(t, api.URL, staticSource(t)))

	if os.Getenv(updateEnvVar) == "1" {
		writeStoredSchemas(t, tools)
	}

	stored, err := filepath.Glob(filepath.Join(storedSchemas, "*.json"))
	if err != nil {
		t.Fatal(err)
	}

	for _, path := range stored {
		if _, ok := tools[strings.TrimSuffix(filepath.Base(path), ".json")]; !ok {
			t.Errorf("%s is the stored copy of a tool that tools/list does not give. %s", path, updateHint)
		}
	}

	for name, tool := range tools {
		got := indented(t, tool)

		want, err := os.ReadFile(filepath.Join(storedSchemas, name+".json"))
		if err != nil {
			t.Errorf("tool %s has no stored copy: %v. %s", name, err, updateHint)
			continue
		}

		if !bytes.Equal(got, want) {
			t.Errorf("tool %s differs from its stored copy.\ngot:\n%s\nstored:\n%s\n%s", name, got, want, updateHint)
		}
	}
}

func TestThePipelineRunReadAndListDescriptionsNameRerunOfAndTheSourceRun(t *testing.T) {
	t.Parallel()

	api, _ := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
	tools := listTools(t, connect(t, api.URL, staticSource(t)))

	rerunOfSentence := regexp.MustCompile("`rerunOf`[^.]*Source run[^.]*\\bnull\\b")

	for _, name := range []string{"krci_get_pipeline_run", "krci_list_pipeline_runs"} {
		if description := tools[name].Description; !rerunOfSentence.MatchString(description) {
			t.Errorf("%s: no sentence names `rerunOf`, the Source run and null: %s", name, description)
		}
	}

	archivedCaveat := regexp.MustCompile("archived item `rerunOf` can be null[^.]*`krci_get_pipeline_run`")
	if description := tools["krci_list_pipeline_runs"].Description; !archivedCaveat.MatchString(description) {
		t.Errorf("krci_list_pipeline_runs: no sentence says that an archived item can have a null `rerunOf` for a Rerun "+
			"and sends to krci_get_pipeline_run: %s", description)
	}
}

func TestTheLogsToolNamesTheFailedTaskOfEachViewAndTheTasksOfTheViewFullAsTheSourceOfATaskName(t *testing.T) {
	t.Parallel()

	api, _ := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
	tools := listTools(t, connect(t, api.URL, staticSource(t)))

	raw, err := json.Marshal(tools["krci_get_pipeline_run_logs"].InputSchema)
	if err != nil {
		t.Fatal(err)
	}

	var input struct {
		Properties map[string]struct {
			Description string `json:"description"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}

	description := input.Properties["task"].Description
	for _, source := range []string{`failureCause\.task of either view`, `a Task of view full`} {
		if !regexp.MustCompile(source).MatchString(description) {
			t.Errorf("the description of task does not name the source %q of a Task name: %q", source, description)
		}
	}
}

var (
	glossaryCompounds = regexp.MustCompile("`[^`]*`|SAST issues?|SCA components?|SCA findings?|Dependency-Track")
	avoidedWords      = regexp.MustCompile(`\b(?:[Ii]ssues?|[Vv]ulnerabilit(?:y|ies)|[Dd]ependenc(?:y|ies)|[Cc]omponents?)\b`)
)

func TestSASTAndSCAToolTextUsesGlossaryTerms(t *testing.T) {
	api, _ := newStubAPI(t, respondJSON(http.StatusOK, `{}`))

	for name, tool := range listTools(t, connect(t, api.URL, staticSource(t))) {
		if !strings.Contains(name, "_sonar_") && !strings.Contains(name, "_sca") {
			continue
		}

		var decoded any
		if err := json.Unmarshal(indented(t, tool), &decoded); err != nil {
			t.Fatal(err)
		}

		for _, text := range schemaTexts(decoded) {
			if word := avoidedWords.FindString(glossaryCompounds.ReplaceAllString(text, "")); word != "" {
				t.Errorf("tool %s: %q uses the avoided word %q, see GLOSSARY.md section Quality", name, text, word)
			}
		}
	}
}

func schemaTexts(node any) []string {
	var texts []string

	switch value := node.(type) {
	case map[string]any:
		for key, child := range value {
			if text, ok := child.(string); ok && (key == "title" || key == "description") {
				texts = append(texts, text)
				continue
			}

			texts = append(texts, schemaTexts(child)...)
		}
	case []any:
		for _, child := range value {
			texts = append(texts, schemaTexts(child)...)
		}
	}

	return texts
}

func writeStoredSchemas(t *testing.T, tools map[string]*mcp.Tool) {
	t.Helper()

	if err := os.RemoveAll(storedSchemas); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(storedSchemas, 0o755); err != nil {
		t.Fatal(err)
	}

	for name, tool := range tools {
		if err := os.WriteFile(filepath.Join(storedSchemas, name+".json"), indented(t, tool), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func indented(t *testing.T, tool any) []byte {
	t.Helper()

	raw, err := json.MarshalIndent(tool, "", "  ")
	if err != nil {
		t.Fatal(err)
	}

	return append(raw, '\n')
}
