package mcpserver_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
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
