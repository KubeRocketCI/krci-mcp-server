package mcpserver_test

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/KubeRocketCI/krci-mcp-server/internal/apistub"
)

const buildRunName = "build-my-app-main-dcgvr"

type fakeClock struct {
	mu    sync.Mutex
	now   time.Time
	slept []time.Duration
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 12, 11, 15, 56, 8, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.now
}

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.now = c.now.Add(d)
	c.slept = append(c.slept, d)

	return nil
}

func (c *fakeClock) sleeps() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()

	return slices.Clone(c.slept)
}

func fixedAnswer(t *testing.T, scenario, file string) string {
	t.Helper()

	body, err := fs.ReadFile(apistub.Fixtures(), path.Join(scenario, file))
	if err != nil {
		t.Fatal(err)
	}

	return resultText(t, body, false)
}

func TestAWaitForABuildRunReturnsAtItsFirstEndStatus(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "build-passes")
	clock := newFakeClock()
	session := connectWith(t, server.URL, staticSource(t), clock, nil)

	result := callTool(t, session, "krci_get_pipeline_run", map[string]any{"name": buildRunName})

	if got, want := text(t, result), fixedAnswer(t, "build-passes", "run-3-succeeded-basic.json"); got != want {
		t.Errorf("text = %s\nwant the third read %s", got, want)
	}

	if got, want := clock.sleeps(), []time.Duration{10 * time.Second, 10 * time.Second}; !slices.Equal(got, want) {
		t.Errorf("sleeps = %v, want %v: a read every 10 seconds, none after the end status", got, want)
	}
}

func TestAWaitOfZeroSecondsReadsThePipelineRunOnce(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "build-passes")
	clock := newFakeClock()
	session := connectWith(t, server.URL, staticSource(t), clock, nil)

	result := callTool(t, session, "krci_get_pipeline_run", map[string]any{"name": buildRunName, "waitSeconds": 0})

	if got, want := text(t, result), fixedAnswer(t, "build-passes", "run-1-running-basic.json"); got != want {
		t.Errorf("text = %s\nwant the first read %s", got, want)
	}

	if got := clock.sleeps(); len(got) != 0 {
		t.Errorf("sleeps = %v, want none", got)
	}
}

func TestAWaitThatEndsBeforeTheEndStatusGivesTheLastAnswerUnchanged(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "build-passes")
	clock := newFakeClock()
	session := connectWith(t, server.URL, staticSource(t), clock, nil)

	result := callTool(t, session, "krci_get_pipeline_run", map[string]any{"name": buildRunName, "waitSeconds": 10})

	if result.IsError {
		t.Errorf("isError result at the deadline: %s", text(t, result))
	}

	if got, want := text(t, result), fixedAnswer(t, "build-passes", "run-2-running-basic.json"); got != want {
		t.Errorf("text = %s\nwant the second read %s", got, want)
	}

	resumed := callTool(t, session, "krci_get_pipeline_run", map[string]any{"name": buildRunName, "waitSeconds": 10})
	if got, want := text(t, resumed), fixedAnswer(t, "build-passes", "run-3-succeeded-basic.json"); got != want {
		t.Errorf("text of the call with the same reference = %s\nwant the end status %s", got, want)
	}
}

func TestTheDefaultWaitReadsARunningPipelineRunFor110Seconds(t *testing.T) {
	t.Parallel()

	running := fixedAnswer(t, "build-passes", "run-1-running-basic.json")
	api, stub := newStubAPI(t, respondJSON(http.StatusOK, running))
	clock := newFakeClock()
	session := connectWith(t, api.URL, staticSource(t), clock, nil)

	result := callTool(t, session, "krci_get_pipeline_run", map[string]any{"name": buildRunName})

	if got := text(t, result); got != running {
		t.Errorf("text = %s\nwant %s", got, running)
	}

	if got := len(stub.all()); got != 12 {
		t.Errorf("%d reads, want 12: at 0, 10, ..., 110 seconds", got)
	}

	var waited time.Duration
	for _, d := range clock.sleeps() {
		waited += d
	}

	if waited != 110*time.Second {
		t.Errorf("waited %v, want 110s", waited)
	}
}

func TestAWaitThatIsNoMultipleOfThePollIntervalReadsAtItsEnd(t *testing.T) {
	t.Parallel()

	running := fixedAnswer(t, "build-passes", "run-1-running-basic.json")
	api, stub := newStubAPI(t, respondJSON(http.StatusOK, running))
	clock := newFakeClock()
	session := connectWith(t, api.URL, staticSource(t), clock, nil)

	callTool(t, session, "krci_get_pipeline_run", map[string]any{"name": buildRunName, "waitSeconds": 25})

	if got, want := clock.sleeps(), []time.Duration{10 * time.Second, 10 * time.Second, 5 * time.Second}; !slices.Equal(got, want) {
		t.Errorf("sleeps = %v, want %v", got, want)
	}

	if got := len(stub.all()); got != 4 {
		t.Errorf("%d reads, want 4", got)
	}
}

func TestAnUnauthenticatedOrForbiddenReadEndsTheWaitAtOnce(t *testing.T) {
	t.Parallel()

	for status, object := range map[int]string{
		http.StatusUnauthorized: `{"code":"UNAUTHORIZED","message":"The token is expired.","reason":"unauthenticated"}`,
		http.StatusForbidden:    `{"code":"FORBIDDEN","message":"No right to get pipelineruns.","reason":"permission_denied"}`,
	} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			t.Parallel()

			api, stub := newStubAPI(t, respondJSON(status, `{"error":`+object+`}`))
			clock := newFakeClock()
			session := connectWith(t, api.URL, staticSource(t), clock, nil)

			result := callTool(t, session, "krci_get_pipeline_run", map[string]any{"name": buildRunName})

			if !result.IsError || text(t, result) != object {
				t.Errorf("result = isError %v, %s; want the error object %s", result.IsError, text(t, result), object)
			}

			if got := len(stub.all()); got != 1 {
				t.Errorf("%d reads, want 1", got)
			}

			if got := clock.sleeps(); len(got) != 0 {
				t.Errorf("sleeps = %v, want none", got)
			}
		})
	}
}

func respondInTurn(handlers ...http.HandlerFunc) http.HandlerFunc {
	var mu sync.Mutex

	next := 0

	return func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		handler := handlers[min(next, len(handlers)-1)]
		next++
		mu.Unlock()

		handler(w, req)
	}
}

func apiError(status int, code string) http.HandlerFunc {
	return respondJSON(status, `{"error":{"code":"`+code+`","message":"The KubeRocketCI API is busy."}}`)
}

func TestATransientReadErrorIsReadAgainUntilTheEndStatus(t *testing.T) {
	t.Parallel()

	succeeded := fixedAnswer(t, "build-passes", "run-3-succeeded-basic.json")
	api, stub := newStubAPI(t, respondInTurn(
		apiError(http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE"),
		respondJSON(http.StatusBadGateway, `<html>502 Bad Gateway</html>`),
		apiError(http.StatusTooManyRequests, "TOO_MANY_REQUESTS"),
		apiError(http.StatusGatewayTimeout, "GATEWAY_TIMEOUT"),
		respondJSON(http.StatusOK, succeeded),
	))
	session := connectWith(t, api.URL, staticSource(t), newFakeClock(), nil)

	result := callTool(t, session, "krci_get_pipeline_run", map[string]any{"name": buildRunName})

	if result.IsError || text(t, result) != succeeded {
		t.Errorf("result = isError %v, %s; want the end status %s", result.IsError, text(t, result), succeeded)
	}

	if got := len(stub.all()); got != 5 {
		t.Errorf("%d reads, want 5", got)
	}
}

func TestATransientReadErrorAtTheDeadlineGivesTheLastAnswerOfTheRoute(t *testing.T) {
	t.Parallel()

	running := fixedAnswer(t, "build-passes", "run-1-running-basic.json")
	api, _ := newStubAPI(t, respondInTurn(
		respondJSON(http.StatusOK, running),
		apiError(http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE"),
	))
	session := connectWith(t, api.URL, staticSource(t), newFakeClock(), nil)

	result := callTool(t, session, "krci_get_pipeline_run", map[string]any{"name": buildRunName, "waitSeconds": 20})

	if result.IsError || text(t, result) != running {
		t.Errorf("result = isError %v, %s; want the last answer of the route %s", result.IsError, text(t, result), running)
	}
}

func TestATransientReadErrorWithNoAnswerOfTheRouteIsTheErrorAtTheDeadline(t *testing.T) {
	t.Parallel()

	api, stub := newStubAPI(t, apiError(http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE"))
	session := connectWith(t, api.URL, staticSource(t), newFakeClock(), nil)

	result := callTool(t, session, "krci_get_pipeline_run", map[string]any{"name": buildRunName, "waitSeconds": 20})

	want := `{"code":"SERVICE_UNAVAILABLE","message":"The KubeRocketCI API is busy."}`
	if !result.IsError || text(t, result) != want {
		t.Errorf("result = isError %v, %s; want the error object %s", result.IsError, text(t, result), want)
	}

	if got := len(stub.all()); got != 3 {
		t.Errorf("%d reads, want 3", got)
	}
}

func TestAWaitOf3600SecondsIsTheLongestWait(t *testing.T) {
	t.Parallel()

	running := fixedAnswer(t, "build-passes", "run-1-running-basic.json")
	api, stub := newStubAPI(t, respondJSON(http.StatusOK, running))
	session := connectWith(t, api.URL, staticSource(t), newFakeClock(), nil)

	result := callTool(t, session, "krci_get_pipeline_run", map[string]any{"name": buildRunName, "waitSeconds": 3600})

	if result.IsError || text(t, result) != running {
		t.Errorf("result = isError %v, %s; want %s", result.IsError, text(t, result), running)
	}

	if got := len(stub.all()); got != 361 {
		t.Errorf("%d reads, want 361", got)
	}
}

type progressLog struct {
	mu    sync.Mutex
	items []mcp.ProgressNotificationParams
}

func (l *progressLog) add(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.items = append(l.items, *req.Params)
}

func (l *progressLog) all() []mcp.ProgressNotificationParams {
	l.mu.Lock()
	defer l.mu.Unlock()

	return slices.Clone(l.items)
}

func TestAWaitWithAProgressTokenSendsAProgressNotificationEvery30Seconds(t *testing.T) {
	t.Parallel()

	running := fixedAnswer(t, "build-passes", "run-1-running-basic.json")
	api, _ := newStubAPI(t, respondJSON(http.StatusOK, running))
	progress := &progressLog{}
	session := connectWith(t, api.URL, staticSource(t), newFakeClock(),
		&mcp.ClientOptions{ProgressNotificationHandler: progress.add})

	params := &mcp.CallToolParams{Name: "krci_get_pipeline_run", Arguments: map[string]any{"name": buildRunName}}
	params.SetProgressToken("wait-1")

	if _, err := session.CallTool(t.Context(), params); err != nil {
		t.Fatal(err)
	}

	items := progress.all()
	got := make([]float64, 0, len(items))

	for _, item := range items {
		got = append(got, item.Progress)

		if item.ProgressToken != "wait-1" || item.Total != 110 {
			t.Errorf("notification %+v, want the token wait-1 and the total 110", item)
		}

		if item.Message != "The PipelineRun is Running." {
			t.Errorf("message = %q, want the status of the last read", item.Message)
		}
	}

	if want := []float64{30, 60, 90}; !slices.Equal(got, want) {
		t.Errorf("progress = %v, want %v", got, want)
	}
}

func TestAWaitWithNoProgressTokenSendsNoProgressNotification(t *testing.T) {
	t.Parallel()

	running := fixedAnswer(t, "build-passes", "run-1-running-basic.json")
	api, _ := newStubAPI(t, respondJSON(http.StatusOK, running))
	progress := &progressLog{}
	session := connectWith(t, api.URL, staticSource(t), newFakeClock(),
		&mcp.ClientOptions{ProgressNotificationHandler: progress.add})

	callTool(t, session, "krci_get_pipeline_run", map[string]any{"name": buildRunName})

	if got := progress.all(); len(got) != 0 {
		t.Errorf("notifications = %+v, want none", got)
	}
}

func TestThePipelineRunReadDescribesTheWaitAndTheResumeByTheSameReference(t *testing.T) {
	t.Parallel()

	api, _ := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
	tools := listTools(t, connect(t, api.URL, staticSource(t)))
	read := tools["krci_get_pipeline_run"]

	for name, pattern := range map[string]string{
		"the wait ends at an end status":   "waits up to `waitSeconds`[^.]*end status",
		"an in-progress status at the end": "in-progress `status`[^.]*not ended[^.]*call again with the same PipelineRun reference",
		"the result is the last read":      "result is the last read",
	} {
		if !regexp.MustCompile(pattern).MatchString(read.Description) {
			t.Errorf("%s: no match for %s in %q", name, pattern, read.Description)
		}
	}

	var input struct {
		Properties map[string]struct {
			Description string `json:"description"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(indented(t, read.InputSchema), &input); err != nil {
		t.Fatal(err)
	}

	wait := input.Properties["waitSeconds"].Description
	for name, pattern := range map[string]string{
		"the range":                  "0 to 3600",
		"the default":                "Default 110",
		"one read at 0":              "0: one read",
		"unset unless the user asks": "Leave it unset unless the user asks for a longer wait or names a host that allows tool calls over 2 minutes",
		"no assumed host limit":      "Do not assume a host limit",
	} {
		if !regexp.MustCompile(pattern).MatchString(wait) {
			t.Errorf("waitSeconds %s: no match for %s in %q", name, pattern, wait)
		}
	}

	for name, tool := range tools {
		for _, old := range []string{"after about 30 seconds", "no way to wait"} {
			if strings.Contains(tool.Description, old) {
				t.Errorf("%s still holds %q", name, old)
			}
		}
	}
}

func TestABuildRunLongerThanTheDefaultWaitEndsInProgressAndTheNextCallReachesTheEndStatus(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "build-wait-resume")
	session := connectWith(t, server.URL, staticSource(t), newFakeClock(), nil)

	first := callTool(t, session, "krci_get_pipeline_run", map[string]any{"name": buildRunName})
	if got, want := text(t, first), fixedAnswer(t, "build-wait-resume", "run-2-running-basic.json"); got != want {
		t.Errorf("first call = %s\nwant the read at the end of the default wait %s", got, want)
	}

	second := callTool(t, session, "krci_get_pipeline_run", map[string]any{"name": buildRunName})
	if got, want := text(t, second), fixedAnswer(t, "build-wait-resume", "run-3-succeeded-basic.json"); got != want {
		t.Errorf("second call = %s\nwant the end status %s", got, want)
	}
}

func TestABuildRunThatEndsWithinTheDefaultWaitNeedsOneRead(t *testing.T) {
	t.Parallel()

	server, _ := serveScenario(t, "build-wait")
	clock := newFakeClock()
	session := connectWith(t, server.URL, staticSource(t), clock, nil)

	if build := callTool(t, session, "krci_start_build", map[string]any{"project": "my-app", "branch": "main"}); build.IsError {
		t.Fatalf("start = %s", text(t, build))
	}

	result := callTool(t, session, "krci_get_pipeline_run", map[string]any{"name": buildRunName})
	if got, want := text(t, result), fixedAnswer(t, "build-wait", "run-3-succeeded-basic.json"); got != want {
		t.Errorf("text = %s\nwant the end status %s", got, want)
	}

	if got := len(clock.sleeps()); got != 4 {
		t.Errorf("%d sleeps, want 4: five reads in one call", got)
	}
}
