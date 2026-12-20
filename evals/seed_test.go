package evals_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

type seedRun struct {
	evals  string
	stderr bytes.Buffer
}

func newSeedRun(t *testing.T, budgets string) *seedRun {
	t.Helper()

	run := &seedRun{evals: t.TempDir()}

	for _, file := range []string{"seed-budgets.sh", "seed-budgets.jq"} {
		copyFile(t, file, filepath.Join(run.evals, file))
	}

	copyFile(t, filepath.Join("testdata", "seed", "results.json"), filepath.Join(run.evals, "results.json"))

	if budgets != "" {
		if err := os.WriteFile(filepath.Join(run.evals, "budgets.json"), []byte(budgets), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	return run
}

func (r *seedRun) exec(args ...string) error {
	cmd := exec.Command("bash", append([]string{filepath.Join(r.evals, "seed-budgets.sh")}, args...)...)
	cmd.Stderr = &r.stderr

	return cmd.Run()
}

func (r *seedRun) budgets(t *testing.T) any {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join(r.evals, "budgets.json"))
	if err != nil {
		t.Fatal(err)
	}

	var budgets any
	if err := json.Unmarshal(raw, &budgets); err != nil {
		t.Fatalf("budgets.json is no JSON: %v\n%s", err, raw)
	}

	return budgets
}

func parse(t *testing.T, raw string) any {
	t.Helper()

	var value any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		t.Fatal(err)
	}

	return value
}

func TestTheSeedScriptSetsEachBudgetToTokensPlusTwentyPercentPlusOneTurnAtTheMeanCostRoundedUp(t *testing.T) {
	t.Parallel()

	run := newSeedRun(t, "")

	if err := run.exec("01-first", "02-second"); err != nil {
		t.Fatalf("seed-budgets.sh: %v\n%s", err, run.stderr.String())
	}

	// 10000 tokens in 2 turns: 12000 + 5000. 20000 in 4: 24000 + 5000.
	// 5001 in 3: 6001.2 + 1667, rounded up to 7669. 3 in 1: 3.6 + 3, rounded up to 7.
	want := parse(t, `{
		"01-first": {"model-a": 17000, "model-b": 29000},
		"02-second": {"model-a": 7669, "model-b": 7}
	}`)

	if got := run.budgets(t); !reflect.DeepEqual(got, want) {
		t.Errorf("budgets.json: %v, want %v", got, want)
	}
}

func TestTheSeedScriptKeepsTheBudgetsOfTheOtherCasesAndModels(t *testing.T) {
	t.Parallel()

	run := newSeedRun(t, `{
		"01-first": {"model-a": 1, "model-b": 1, "model-c": 9},
		"04-other": {"model-a": 50}
	}`)

	if err := run.exec("01-first"); err != nil {
		t.Fatalf("seed-budgets.sh: %v\n%s", err, run.stderr.String())
	}

	want := parse(t, `{
		"01-first": {"model-a": 17000, "model-b": 29000, "model-c": 9},
		"04-other": {"model-a": 50}
	}`)

	if got := run.budgets(t); !reflect.DeepEqual(got, want) {
		t.Errorf("budgets.json: %v, want %v", got, want)
	}
}

func TestTheSeedScriptWithNoArgumentSetsEachCaseAndRefusesACaseThatIsNotCorrect(t *testing.T) {
	t.Parallel()

	run := newSeedRun(t, `{"01-first": {"model-a": 1}}`)

	err := run.exec()

	if _, ok := errors.AsType[*exec.ExitError](err); !ok {
		t.Fatalf("seed-budgets.sh: %v, want an exit code that is not zero", err)
	}

	if want := "03-failed"; !bytes.Contains(run.stderr.Bytes(), []byte(want)) {
		t.Errorf("no %q in the message\n%s", want, run.stderr.String())
	}

	if got, want := run.budgets(t), parse(t, `{"01-first": {"model-a": 1}}`); !reflect.DeepEqual(got, want) {
		t.Errorf("budgets.json: %v, want it unchanged: %v", got, want)
	}

	if files, _ := filepath.Glob(filepath.Join(run.evals, "budgets.json.*")); len(files) != 0 {
		t.Errorf("files left: %v", files)
	}
}

func TestTheSeedScriptRefusesACaseWithNullOrZeroTurnsOnAModel(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ name, model string }{
		{"04-null-turns", "model-a"},
		{"05-zero-turns", "model-b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			run := newSeedRun(t, "")

			err := run.exec(tc.name)

			if _, ok := errors.AsType[*exec.ExitError](err); !ok {
				t.Fatalf("seed-budgets.sh: %v, want an exit code that is not zero", err)
			}

			for _, want := range []string{tc.name, tc.model, "turns"} {
				if !bytes.Contains(run.stderr.Bytes(), []byte(want)) {
					t.Errorf("no %q in the message\n%s", want, run.stderr.String())
				}
			}

			if _, err := os.Stat(filepath.Join(run.evals, "budgets.json")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("budgets.json: %v, want no file", err)
			}
		})
	}
}

func TestTheSeedScriptRefusesACaseThatResultsJsonDoesNotHold(t *testing.T) {
	t.Parallel()

	run := newSeedRun(t, "")

	err := run.exec("01-first", "99-none")

	if _, ok := errors.AsType[*exec.ExitError](err); !ok {
		t.Fatalf("seed-budgets.sh: %v, want an exit code that is not zero", err)
	}

	if want := "99-none"; !bytes.Contains(run.stderr.Bytes(), []byte(want)) {
		t.Errorf("no %q in the message\n%s", want, run.stderr.String())
	}

	if _, err := os.Stat(filepath.Join(run.evals, "budgets.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("budgets.json: %v, want no file", err)
	}
}
