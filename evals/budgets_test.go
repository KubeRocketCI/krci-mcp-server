package evals_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestTheBudgetCheckNamesACaseOnlyWhenItIsOverItsBudgetOnEachModelAndACaseWithNoBudget(t *testing.T) {
	t.Parallel()

	dir := filepath.Join("testdata", "budgets")

	budgets, err := os.ReadFile(filepath.Join(dir, "budgets.json"))
	if err != nil {
		t.Fatal(err)
	}

	// The flags of run.sh.
	cmd := exec.Command("jq", "-r",
		"--argjson", "budgets", string(budgets),
		"-f", "budgets.jq", filepath.Join(dir, "results.json"))

	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("jq: %v\n%s", err, stderr.String())
	}

	want, err := os.ReadFile(filepath.Join(dir, "problems.txt"))
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(out, want) {
		t.Errorf("problems:\n%s\nwant:\n%s", out, want)
	}
}
