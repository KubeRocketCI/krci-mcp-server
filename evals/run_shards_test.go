package evals_test

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func caseNames(t *testing.T) []string {
	t.Helper()

	files, err := filepath.Glob(filepath.Join("cases", "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	names := make([]string, 0, len(files))
	for _, file := range files {
		names = append(names, strings.TrimSuffix(filepath.Base(file), ".yaml"))
	}

	return names
}

// setup: the fake mcpchecker writes one result for each case that its --run selects.
// Budget of a case on each model: 100000 tokens, or the given one. Duration: 20 seconds, or the given one.
func (r *evalRun) setup(t *testing.T, budgets map[string]int, durations map[string]float64) {
	t.Helper()

	r.setenv("FAKE_CASES", "1")

	allBudgets := map[string]map[string]int{}
	allDurations := map[string]float64{}

	for _, name := range caseNames(t) {
		allDurations[name] = 20
		allBudgets[name] = map[string]int{}

		for _, model := range r.models {
			allBudgets[name][model] = 100000
			if budget, ok := budgets[name]; ok {
				allBudgets[name][model] = budget
			}
		}
	}

	maps.Copy(allDurations, durations)

	raw, err := json.Marshal(allDurations)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(r.evals, "durations.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}

	r.writeBudgets(t, allBudgets)
}

func (r *evalRun) shareScenario(t *testing.T, name, scenario string) {
	t.Helper()

	file := filepath.Join(r.evals, "cases", name+".yaml")

	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}

	changed := regexp.MustCompile(`/stub/scenario/[A-Za-z0-9._-]+`).ReplaceAll(raw, []byte("/stub/scenario/"+scenario))
	if err := os.WriteFile(file, changed, 0o644); err != nil {
		t.Fatal(err)
	}
}

// shardCases: the cases of each shard process of the fake mcpchecker, by the prefix of its output lines.
func (r *evalRun) shardCases() map[string][]string {
	lines := regexp.MustCompile(`(?m)^(.+?) \| fake mcpchecker: args: .* --run \^\((.*)\)\$$`).FindAllStringSubmatch(r.stdout.String(), -1)
	cases := map[string][]string{}

	for _, line := range lines {
		cases[line[1]] = strings.Split(line[2], "|")
	}

	return cases
}

type outcome struct {
	code       int
	results    []byte
	overBudget []string
}

// shardedOutcome: each case on two models. Cases 03 and 04 share a scenario and are the longest: they stay in one shard,
// and the stub gaps of the scenario go to both, as with 1 shard.
func shardedOutcome(t *testing.T, shards int, budgets map[string]int) outcome {
	t.Helper()

	run := newShardedEvalRun(t, shards, "model-b", "model-a")
	run.setup(t, budgets, map[string]float64{"03-build-passes": 100, "04-build-fails": 90})
	run.shareScenario(t, "04-build-fails", "build-passes")

	code := run.exec(t)

	results, err := os.ReadFile(filepath.Join(run.evals, "results.json"))
	if err != nil {
		t.Fatalf("%v\n%s", err, run.output())
	}

	var parsed struct {
		Models map[string][]struct {
			Case     string   `json:"case"`
			StubGaps []string `json:"stubGaps"`
		} `json:"models"`
	}

	if err := json.Unmarshal(results, &parsed); err != nil {
		t.Fatal(err)
	}

	wantGaps := []string{"GET /rest/v1/gap-of-03-build-passes", "GET /rest/v1/gap-of-04-build-fails"}

	for _, model := range run.models {
		records := parsed.Models[model]
		if len(records) != len(caseNames(t)) {
			t.Fatalf("%d shards, %s: %d records, want %d\n%s", shards, model, len(records), len(caseNames(t)), run.output())
		}

		for _, record := range records {
			if (record.Case == "03-build-passes" || record.Case == "04-build-fails") && !slices.Equal(record.StubGaps, wantGaps) {
				t.Errorf("%d shards, %s %s: stub gaps %q, want %q", shards, model, record.Case, record.StubGaps, wantGaps)
			}
		}
	}

	var overBudget []string

	for line := range strings.SplitSeq(run.stderr.String(), "\n") {
		if strings.HasPrefix(line, "OVER BUDGET ") {
			overBudget = append(overBudget, line)
		}
	}

	return outcome{code: code, results: results, overBudget: overBudget}
}

func TestAShardedRunGivesTheResultFileAndTheBudgetResultOfAnUnshardedRun(t *testing.T) {
	for name, budgets := range map[string]map[string]int{
		"each case within its budget": nil,
		"a case over its budget":      {"21-deploy-and-verify": 21000},
	} {
		t.Run(name, func(t *testing.T) {
			want := shardedOutcome(t, 1, budgets)

			if (want.code != 0) != (budgets != nil) {
				t.Errorf("1 shard: exit code %d, with the budgets %v\n%s", want.code, budgets, want.results)
			}

			for _, shards := range []int{3, 6} {
				got := shardedOutcome(t, shards, budgets)

				if got.code != want.code {
					t.Errorf("%d shards: exit code %d, want %d", shards, got.code, want.code)
				}

				if string(got.results) != string(want.results) {
					t.Errorf("%d shards: results.json:\n%s\nwant, as with 1 shard:\n%s", shards, got.results, want.results)
				}

				if !slices.Equal(got.overBudget, want.overBudget) {
					t.Errorf("%d shards: over budget %q, want %q", shards, got.overBudget, want.overBudget)
				}
			}
		})
	}
}

func TestTheRunFilterOfEvalArgsSelectsTheCasesOfTheShards(t *testing.T) {
	selected := []string{"03-build-passes", "04-build-fails", "05-log-cause-outside-excerpt"}

	for name, args := range map[string]string{
		"--run value": "--run 0[3-5]- --verbose",
		"--run=value": "--run=0[3-5]- --verbose",
		"-r value":    "-r 0[3-5]- --verbose",
		"-r=value":    "-r=0[3-5]- --verbose",
		"-rvalue":     "-r0[3-5]- --verbose",
	} {
		t.Run(name, func(t *testing.T) {
			run := newShardedEvalRun(t, 3, "model-a", "model-b")
			run.setup(t, nil, nil)
			run.setenv("EVAL_ARGS", args)

			if code := run.exec(t); code != 0 {
				t.Fatalf("exit code %d, want 0\n%s", code, run.output())
			}

			cases := run.shardCases()

			for _, model := range run.models {
				all := make([]string, 0, len(selected))

				for _, shard := range []string{"0", "1", "2"} {
					all = append(all, cases[model+" shard "+shard]...)
				}

				slices.Sort(all)

				if !slices.Equal(all, selected) {
					t.Errorf("%s: the shards hold %v, want %v\n%s", model, all, selected, run.output())
				}
			}

			if want := " --verbose --run ^("; !strings.Contains(run.stdout.String(), want) || strings.Contains(run.stdout.String(), "0[3-5]-") {
				t.Errorf("want the flags %q and no filter of EVAL_ARGS\n%s", want, run.output())
			}
		})
	}
}
