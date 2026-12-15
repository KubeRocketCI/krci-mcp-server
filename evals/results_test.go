package evals_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

// testdata/results: an mcpchecker output of three cases in no order, the answer of POST /stub/unmatched,
// the scenario of each case and the records that run.sh writes from them.
func TestTheResultScriptGivesOneRecordForEachCaseWithTheStubGapsOfItsScenario(t *testing.T) {
	t.Parallel()

	dir := filepath.Join("testdata", "results")

	// The flags of run.sh.
	cmd := exec.Command("jq",
		"--slurpfile", "unmatched", filepath.Join(dir, "unmatched.json"),
		"--slurpfile", "scenarios", filepath.Join(dir, "scenarios.json"),
		"-f", "results.jq", filepath.Join(dir, "mcpchecker-out.json"))

	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("jq: %v\n%s", err, stderr.String())
	}

	raw, err := os.ReadFile(filepath.Join(dir, "records.json"))
	if err != nil {
		t.Fatal(err)
	}

	var got, want any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("jq output is no JSON: %v\n%s", err, out)
	}

	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("records:\n%s\nwant:\n%s", out, raw)
	}
}
