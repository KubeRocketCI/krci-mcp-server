package evals_test

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"testing"
)

// split runs shards.jq with the flags of run.sh.
func split(t *testing.T, scenarios map[string]string, durations map[string]float64, run string, shards int) [][]string {
	t.Helper()

	scenariosJSON, err := json.Marshal(scenarios)
	if err != nil {
		t.Fatal(err)
	}

	durationsJSON, err := json.Marshal(durations)
	if err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("jq", "-nc",
		"--argjson", "scenarios", string(scenariosJSON),
		"--argjson", "durations", string(durationsJSON),
		"--arg", "run", run,
		"--argjson", "shards", strconv.Itoa(shards),
		"-f", "shards.jq")

	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("jq: %v\n%s", err, stderr.String())
	}

	var got [][]string
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("jq output is no array of arrays of names: %v\n%s", err, out)
	}

	return got
}

// alone: each case has its own scenario.
func alone(names ...string) map[string]string {
	scenarios := make(map[string]string, len(names))
	for _, name := range names {
		scenarios[name] = "scenario-of-" + name
	}

	return scenarios
}

func TestTheSplitPutsTheLongestCaseInAShardOfItsOwnAndBalancesTheOthersByDuration(t *testing.T) {
	t.Parallel()

	scenarios := alone("a", "b", "c", "d", "e", "f")
	durations := map[string]float64{"a": 100, "b": 60, "c": 50, "d": 40, "e": 30, "f": 20}

	// Shard 0: a. The rest, longest first, each into the lighter shard: b to 1; c to 2; d to 2 (90); e to 1 (90);
	// f to 1 on equal weights (110 against 90).
	want := [][]string{{"a"}, {"b", "e", "f"}, {"c", "d"}}

	if got := split(t, scenarios, durations, "", 3); !reflect.DeepEqual(got, want) {
		t.Errorf("shards %v, want %v", got, want)
	}
}

func TestTheSplitHoldsTheCasesOfOneScenarioInOneShard(t *testing.T) {
	t.Parallel()

	scenarios := map[string]string{"a": "s1", "b": "s2", "c": "s2", "d": "s3", "e": "s3", "f": "s4"}
	durations := map[string]float64{"a": 100, "b": 30, "c": 30, "d": 25, "e": 25, "f": 10}

	// Units: a 100, s2 (b, c) 60, s3 (d, e) 50, f 10. Shard 0: a; s2 to 1; s3 to 2; f to 2 (50 against 60).
	want := [][]string{{"a"}, {"b", "c"}, {"d", "e", "f"}}

	if got := split(t, scenarios, durations, "", 3); !reflect.DeepEqual(got, want) {
		t.Errorf("shards %v, want %v", got, want)
	}
}

func TestEachShardCountAndRunFilterSplitTheSelectedCasesIntoDisjointShardsThatHoldEachOnce(t *testing.T) {
	t.Parallel()

	scenarios := alone("01", "02", "03", "04", "05", "06", "07", "08", "09", "10", "11")
	scenarios["12"] = "scenario-of-11"
	durations := map[string]float64{"01": 12, "02": 20, "03": 9, "04": 31, "05": 45, "06": 7, "07": 15, "08": 150, "09": 22, "10": 18, "11": 60}

	for _, run := range []string{"", "0", "^1", "[2468]$"} {
		var selected []string

		for name := range scenarios {
			if regexp.MustCompile(run).MatchString(name) {
				selected = append(selected, name)
			}
		}

		slices.Sort(selected)

		for shards := 1; shards <= 6; shards++ {
			var all []string

			for _, shard := range split(t, scenarios, durations, run, shards) {
				if len(shard) == 0 {
					t.Errorf("run %q, %d shards: an empty shard", run, shards)
				}

				all = append(all, shard...)
			}

			slices.Sort(all)

			if !reflect.DeepEqual(all, selected) {
				t.Errorf("run %q, %d shards: cases %v, want %v", run, shards, all, selected)
			}
		}
	}
}
