package evals_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	// A change of the stub or of its fixtures invalidates the cached test result.
	_ "github.com/KubeRocketCI/krci-mcp-server/internal/apistub"
)

var stubBinary string

func TestMain(m *testing.M) {
	os.Exit(buildStubAndRun(m))
}

func buildStubAndRun(m *testing.M) int {
	dir, err := os.MkdirTemp("", "krci-api-stub-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(dir)

	stubBinary = filepath.Join(dir, "krci-api-stub")

	build := exec.Command("go", "build", "-o", stubBinary, "../cmd/krci-api-stub")
	build.Stderr = os.Stderr

	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "go build of the stub:", err)
		return 1
	}

	return m.Run()
}

// evalRun is one run of run.sh in a copy of evals/, with the fake mcpchecker of testdata/run.
type evalRun struct {
	evals  string
	marks  string
	agent  string
	port   int
	models []string
	// ports: the listener on port+i*shards+j of shard j of model i until start. nil: released, or taken by the test.
	ports  []net.Listener
	cmd    *exec.Cmd
	stdout bytes.Buffer
	stderr bytes.Buffer
}

func newEvalRun(t *testing.T, models ...string) *evalRun {
	t.Helper()

	return newShardedEvalRun(t, 1, models...)
}

func newShardedEvalRun(t *testing.T, shards int, models ...string) *evalRun {
	t.Helper()

	root := t.TempDir()
	ports := freePorts(t, len(models)*shards)
	run := &evalRun{
		evals:  filepath.Join(root, "evals"),
		marks:  filepath.Join(root, "marks"),
		agent:  filepath.Join(root, "agent"),
		port:   ports[0].Addr().(*net.TCPAddr).Port,
		models: models,
		ports:  ports,
	}

	t.Cleanup(run.release)

	for _, dir := range []string{filepath.Join(run.evals, "cases"), run.marks, filepath.Join(root, "internal", "apistub")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	for _, file := range []string{"run.sh", "results.jq", "budgets.jq", "shards.jq", "eval.yaml"} {
		copyFile(t, file, filepath.Join(run.evals, file))
	}

	copyFile(t, filepath.Join("testdata", "run", "budgets.json"), filepath.Join(run.evals, "budgets.json"))

	cases, err := filepath.Glob(filepath.Join("cases", "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	for _, file := range cases {
		copyFile(t, file, filepath.Join(run.evals, file))
	}

	fixtures, err := filepath.Abs(filepath.Join("..", "internal", "apistub", "fixtures"))
	if err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(fixtures, filepath.Join(root, "internal", "apistub", "fixtures")); err != nil {
		t.Fatal(err)
	}

	fake, err := filepath.Abs(filepath.Join("testdata", "run", "mcpchecker"))
	if err != nil {
		t.Fatal(err)
	}

	result, err := filepath.Abs(filepath.Join("testdata", "run", "mcpchecker-out.json"))
	if err != nil {
		t.Fatal(err)
	}

	// Files that only run.sh reads: a stat puts them into the key of the cached test result.
	for _, file := range []string{fake, result, filepath.Join("..", "cmd", "krci-api-stub", "main.go")} {
		if _, err := os.Stat(file); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)

	run.cmd = exec.CommandContext(ctx, "bash", filepath.Join(run.evals, "run.sh"))
	// SIGTERM, not SIGKILL: the trap of run.sh stops each model run and each stub.
	run.cmd.Cancel = func() error { return run.cmd.Process.Signal(syscall.SIGTERM) }
	run.cmd.Dir = root
	run.cmd.Env = append(os.Environ(),
		"MCPCHECKER="+fake,
		"ACP_BIN_DIR="+root,
		"SERVER_BIN_DIR="+root,
		"STUB="+stubBinary,
		"EVAL_MODELS="+strings.Join(models, " "),
		"EVAL_STUB_ADDR=127.0.0.1:"+strconv.Itoa(run.port),
		"EVAL_AGENT_DIR="+filepath.Base(run.agent),
		"EVAL_RUNNER=fake 0",
		"EVAL_ARGS=",
		"EVAL_SHARDS="+strconv.Itoa(shards),
		"FAKE_MARKS="+run.marks,
		"FAKE_MODEL_COUNT="+strconv.Itoa(len(models)*shards),
		"FAKE_RESULT="+result,
		"FAKE_HANG=",
		"FAKE_CASES=",
	)
	run.cmd.Stdout = &run.stdout
	run.cmd.Stderr = &run.stderr
	// A process of the run that holds stdout or stderr after run.sh ends: exec.ErrWaitDelay.
	run.cmd.WaitDelay = 5 * time.Second

	return run
}

func (r *evalRun) writeBudgets(t *testing.T, budgets map[string]map[string]int) {
	t.Helper()

	raw, err := json.Marshal(budgets)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(r.evals, "budgets.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func (r *evalRun) setenv(name, value string) {
	r.cmd.Env = append(r.cmd.Env, name+"="+value)
}

func (r *evalRun) release() {
	for i, listener := range r.ports {
		if listener != nil {
			listener.Close()
			r.ports[i] = nil
		}
	}
}

func (r *evalRun) start(t *testing.T) {
	t.Helper()

	r.release()

	if err := r.cmd.Start(); err != nil {
		t.Fatal(err)
	}
}

func (r *evalRun) exec(t *testing.T) int {
	t.Helper()

	r.start(t)
	err := r.cmd.Wait()

	var exit *exec.ExitError
	switch {
	case errors.Is(err, exec.ErrWaitDelay):
		t.Fatalf("a process of the run runs after the end of run.sh\n%s", r.output())
		return 0
	case err == nil:
		return 0
	case errors.As(err, &exit):
		return exit.ExitCode()
	default:
		t.Fatalf("run.sh: %v\nstderr: %s", err, r.stderr.String())
		return 0
	}
}

func (r *evalRun) output() string {
	return "stdout:\n" + r.stdout.String() + "\nstderr:\n" + r.stderr.String()
}

// freePorts gives count listeners on loopback ports in a row.
// Ports 20000 to 29999: below the ephemeral ranges of macOS (49152) and Linux (32768); the source port of a
// connection, such as a curl of run.sh, can take an ephemeral port between the release and the stub.
func freePorts(t *testing.T, count int) []net.Listener {
	t.Helper()

	for range 50 {
		port := 20000 + rand.IntN(10000-count)
		listeners := make([]net.Listener, 0, count)

		for i := range count {
			next, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port+i))
			if err != nil {
				break
			}

			listeners = append(listeners, next)
		}

		if len(listeners) == count {
			return listeners
		}

		for _, listener := range listeners {
			listener.Close()
		}
	}

	t.Fatalf("no %d free loopback ports in a row", count)

	return nil
}

func samePath(t *testing.T, a, b string) bool {
	t.Helper()

	resolvedA, err := filepath.EvalSymlinks(a)
	if err != nil {
		t.Fatal(err)
	}

	resolvedB, err := filepath.EvalSymlinks(b)
	if err != nil {
		t.Fatal(err)
	}

	return resolvedA == resolvedB
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()

	data, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(to, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTheRunStartsEachModelAtOnceWithItsOwnStubPortAndDirectories(t *testing.T) {
	run := newEvalRun(t, "model-b", "model-a")

	if code := run.exec(t); code != 0 {
		t.Fatalf("exit code %d, want 0\n%s", code, run.output())
	}

	for i, model := range run.models {
		raw, err := os.ReadFile(filepath.Join(run.marks, model+".vars"))
		if err != nil {
			t.Fatal(err)
		}

		got := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
		if len(got) != 3 {
			t.Fatalf("%s: %q", model, raw)
		}

		if url := fmt.Sprintf("http://127.0.0.1:%d", run.port+i); got[0] != url {
			t.Errorf("%s: KRCI_API_URL %s, want %s", model, got[0], url)
		}

		if !filepath.IsAbs(got[1]) || !samePath(t, got[1], filepath.Join(run.agent, model)) {
			t.Errorf("%s: TMPDIR %s, want %s", model, got[1], filepath.Join(run.agent, model))
		}

		if dir := filepath.Join(run.evals, "out", model); !samePath(t, got[2], dir) {
			t.Errorf("%s: working directory %s, want %s", model, got[2], dir)
		}

		for _, file := range []string{"mcpchecker-krci-mcp-server-out.json", "mcpchecker.log", "unmatched.json", "records.json"} {
			if _, err := os.Stat(filepath.Join(run.evals, "out", model, file)); err != nil {
				t.Errorf("%s: %v", model, err)
			}
		}

		gap := fmt.Sprintf("STUB GAP %s build-fails: GET /rest/v1/gap-of-%s\n", model, model)
		if !strings.Contains(run.stdout.String(), gap) {
			t.Errorf("no line %q\n%s", gap, run.output())
		}

		line := model + " | fake mcpchecker: args: check " + filepath.Join(run.evals, "eval.yaml") + "\n"
		if !strings.Contains(run.stdout.String(), line) {
			t.Errorf("no line %q\n%s", line, run.output())
		}
	}

	raw, err := os.ReadFile(filepath.Join(run.evals, "results.json"))
	if err != nil {
		t.Fatalf("%v\n%s", err, run.output())
	}

	var results struct {
		Runner string                       `json:"runner"`
		Agent  string                       `json:"agent"`
		Models map[string][]json.RawMessage `json:"models"`
	}
	if err := json.Unmarshal(raw, &results); err != nil {
		t.Fatal(err)
	}

	if results.Runner != "fake 0" || results.Agent != "Claude Code" || len(results.Models) != 2 {
		t.Errorf("results.json:\n%s", raw)
	}

	if b, a := bytes.Index(raw, []byte(`"model-b":`)), bytes.Index(raw, []byte(`"model-a":`)); b < 0 || a < b {
		t.Errorf("results.json: models not in the order of EVAL_MODELS:\n%s", raw)
	}

	for _, model := range run.models {
		records := results.Models[model]
		if len(records) != 2 {
			t.Fatalf("%s: %d records, want 2\n%s", model, len(records), raw)
		}

		var first struct {
			Case     string   `json:"case"`
			StubGaps []string `json:"stubGaps"`
		}
		if err := json.Unmarshal(records[0], &first); err != nil {
			t.Fatal(err)
		}

		want := []string{"GET /rest/v1/gap-of-" + model}
		if first.Case != "03-build-passes" || len(first.StubGaps) != 0 {
			t.Errorf("%s: first record %s", model, records[0])
		}

		var second struct {
			Case     string   `json:"case"`
			StubGaps []string `json:"stubGaps"`
		}
		if err := json.Unmarshal(records[1], &second); err != nil {
			t.Fatal(err)
		}

		if second.Case != "04-build-fails" || strings.Join(second.StubGaps, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s: second record %s, want the stub gaps %q", model, records[1], want)
		}
	}
}

func TestTheRunFailsAfterEachModelWhenAModelWritesNoValidResultFile(t *testing.T) {
	run := newEvalRun(t, "fail-a", "bad-b", "model-c")

	if code := run.exec(t); code == 0 {
		t.Fatalf("exit code 0, want another\n%s", run.output())
	}

	for _, want := range []string{
		"mcpchecker wrote no result file for fail-a.",
		"The result file of mcpchecker for bad-b gives no records: ",
	} {
		if !strings.Contains(run.stderr.String(), want) {
			t.Errorf("no message %q\n%s", want, run.output())
		}
	}

	if _, err := os.Stat(filepath.Join(run.evals, "out", "model-c", "records.json")); err != nil {
		t.Errorf("model-c: %v\n%s", err, run.output())
	}

	for _, model := range run.models[1:] {
		gap := fmt.Sprintf("STUB GAP %s build-fails: GET /rest/v1/gap-of-%s\n", model, model)
		if !strings.Contains(run.stdout.String(), gap) {
			t.Errorf("no line %q\n%s", gap, run.output())
		}
	}

	if _, err := os.Stat(filepath.Join(run.evals, "results.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("results.json: %v, want no file", err)
	}
}

func TestTheRunWithEvalArgsPassesThemAndWritesNoResultFile(t *testing.T) {
	run := newEvalRun(t, "model-a", "model-b")
	run.setenv("EVAL_ARGS", "--run 04 --verbose")

	if code := run.exec(t); code != 0 {
		t.Fatalf("exit code %d, want 0\n%s", code, run.output())
	}

	for _, model := range run.models {
		line := model + " | fake mcpchecker: args: check " + filepath.Join(run.evals, "eval.yaml") + " --run 04 --verbose\n"
		if !strings.Contains(run.stdout.String(), line) {
			t.Errorf("no line %q\n%s", line, run.output())
		}
	}

	if _, err := os.Stat(filepath.Join(run.evals, "results.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("results.json: %v, want no file", err)
	}
}

// The fake mcpchecker gives 5200 tokens for 03-build-passes and 9410 for 04-build-fails on each model.
func TestTheRunFailsAfterTheResultFileWhenACaseIsOverItsBudgetOnEachModel(t *testing.T) {
	run := newEvalRun(t, "model-a", "model-b")
	run.writeBudgets(t, map[string]map[string]int{
		"03-build-passes": {"model-a": 6000, "model-b": 6000},
		"04-build-fails":  {"model-a": 9000, "model-b": 9409},
	})

	if code := run.exec(t); code == 0 {
		t.Fatalf("exit code 0, want another\n%s", run.output())
	}

	if want := "OVER BUDGET 04-build-fails: model-a 9410 > 9000; model-b 9410 > 9409\n"; !strings.Contains(run.stderr.String(), want) {
		t.Errorf("no message %q\n%s", want, run.output())
	}

	if strings.Contains(run.stderr.String(), "03-build-passes") {
		t.Errorf("a message about a case within its budget\n%s", run.output())
	}

	if _, err := os.Stat(filepath.Join(run.evals, "results.json")); err != nil {
		t.Errorf("results.json: %v\n%s", err, run.output())
	}
}

func TestTheRunPassesWhenACaseIsOverItsBudgetOnOneModelOnly(t *testing.T) {
	run := newEvalRun(t, "model-a", "model-b")
	run.writeBudgets(t, map[string]map[string]int{
		"03-build-passes": {"model-a": 6000, "model-b": 6000},
		"04-build-fails":  {"model-a": 9000, "model-b": 9410},
	})

	if code := run.exec(t); code != 0 {
		t.Fatalf("exit code %d, want 0\n%s", code, run.output())
	}
}

func TestTheRunFailsWhenACaseHasNoBudgetOnAModel(t *testing.T) {
	run := newEvalRun(t, "model-a", "model-b")
	run.writeBudgets(t, map[string]map[string]int{
		"03-build-passes": {"model-a": 6000, "model-b": 6000},
		"04-build-fails":  {"model-a": 10000},
	})

	if code := run.exec(t); code == 0 {
		t.Fatalf("exit code 0, want another\n%s", run.output())
	}

	if want := "NO BUDGET 04-build-fails model-b\n"; !strings.Contains(run.stderr.String(), want) {
		t.Errorf("no message %q\n%s", want, run.output())
	}
}

func TestTheRunFailsWhenThereIsNoBudgetFile(t *testing.T) {
	run := newEvalRun(t, "model-a", "model-b")

	if err := os.Remove(filepath.Join(run.evals, "budgets.json")); err != nil {
		t.Fatal(err)
	}

	if code := run.exec(t); code == 0 {
		t.Fatalf("exit code 0, want another\n%s", run.output())
	}

	if want := "evals/budgets.json does not exist."; !strings.Contains(run.stderr.String(), want) {
		t.Errorf("no message %q\n%s", want, run.output())
	}

	if _, err := os.Stat(filepath.Join(run.evals, "results.json")); err != nil {
		t.Errorf("results.json: %v\n%s", err, run.output())
	}
}

func TestTheRunStopsBeforeEachModelWhenTheBudgetFileIsNotCaseThenModelToANumber(t *testing.T) {
	for name, content := range map[string]string{
		"not JSON":             `{"03-build-passes": `,
		"an array":             `[]`,
		"a case with a number": `{"03-build-passes": 6000}`,
		"a budget as text":     `{"03-build-passes": {"model-a": "6000"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			run := newEvalRun(t, "model-a", "model-b")

			if err := os.WriteFile(filepath.Join(run.evals, "budgets.json"), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}

			if code := run.exec(t); code == 0 {
				t.Fatalf("exit code 0, want another\n%s", run.output())
			}

			if want := "evals/budgets.json must be an object: case, then model, to a number of tokens."; !strings.Contains(run.stderr.String(), want) {
				t.Errorf("no message %q\n%s", want, run.output())
			}

			if started, _ := filepath.Glob(filepath.Join(run.marks, "*.started")); len(started) != 0 {
				t.Errorf("models started: %v", started)
			}
		})
	}
}

func TestTheRunWithEvalArgsChecksTheBudgets(t *testing.T) {
	run := newEvalRun(t, "model-a", "model-b")
	run.setenv("EVAL_ARGS", "--run 04")
	run.writeBudgets(t, map[string]map[string]int{
		"03-build-passes": {"model-a": 6000, "model-b": 6000},
		"04-build-fails":  {"model-a": 9000, "model-b": 9000},
	})

	if code := run.exec(t); code == 0 {
		t.Fatalf("exit code 0, want another\n%s", run.output())
	}

	if want := "OVER BUDGET 04-build-fails: model-a 9410 > 9000; model-b 9410 > 9000\n"; !strings.Contains(run.stderr.String(), want) {
		t.Errorf("no message %q\n%s", want, run.output())
	}
}

func TestTheRunStopsBeforeEachModelWhenTheAddressOfAStubIsInUse(t *testing.T) {
	run := newEvalRun(t, "model-a", "model-b")

	// The port of model-b stays in use by a listener that answers no request.
	taken := run.ports[1]
	run.ports[1] = nil
	defer taken.Close()

	if code := run.exec(t); code == 0 {
		t.Fatalf("exit code 0, want another\n%s", run.output())
	}

	if want := fmt.Sprintf("The stub API of model-b did not start on 127.0.0.1:%d.", run.port+1); !strings.Contains(run.stderr.String(), want) {
		t.Errorf("no message %q\n%s", want, run.output())
	}

	if started, _ := filepath.Glob(filepath.Join(run.marks, "*.started")); len(started) != 0 {
		t.Errorf("models started: %v", started)
	}
}

func TestAnInterruptStopsTheRunOfEachModelAndEachStub(t *testing.T) {
	run := newEvalRun(t, "model-a", "model-b")
	run.setenv("FAKE_HANG", "1")
	run.start(t)

	pids := make([]int, 0, len(run.models))

	for _, model := range run.models {
		pid := waitForPid(t, filepath.Join(run.marks, model+".pid"))
		pids = append(pids, pid)
	}

	if err := run.cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)

	for i, pid := range pids {
		for syscall.Kill(pid, 0) == nil {
			if time.Now().After(deadline) {
				t.Fatalf("the fake mcpchecker of %s runs after the interrupt\n%s", run.models[i], run.output())
			}

			time.Sleep(50 * time.Millisecond)
		}
	}

	for i := range run.models {
		address := "127.0.0.1:" + strconv.Itoa(run.port+i)
		for {
			conn, err := net.DialTimeout("tcp", address, time.Second)
			if err != nil {
				break
			}

			conn.Close()

			if time.Now().After(deadline) {
				t.Fatalf("a stub listens on %s after the interrupt", address)
			}

			time.Sleep(50 * time.Millisecond)
		}
	}

	err := run.cmd.Wait()

	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 130 {
		t.Errorf("run.sh: %v, want exit code 130\n%s", err, run.output())
	}
}

func waitForPid(t *testing.T, file string) int {
	t.Helper()

	deadline := time.Now().Add(20 * time.Second)

	for {
		raw, err := os.ReadFile(file)
		if err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
				return pid
			}
		}

		if time.Now().After(deadline) {
			t.Fatalf("no process ID in %s", file)
		}

		time.Sleep(50 * time.Millisecond)
	}
}
