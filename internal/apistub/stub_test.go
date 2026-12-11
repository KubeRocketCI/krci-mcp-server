package apistub_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/KubeRocketCI/krci-mcp-server/internal/apistub"
)

func files(entries map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, content := range entries {
		fsys[name] = &fstest.MapFile{Data: []byte(content)}
	}

	return fsys
}

var twoScenarios = map[string]string{
	"review/routes.json": `[
	  {"method": "GET", "path": "/rest/v1/pipelineruns/review-1",
	   "queries": ["", "namespace=team-a"], "status": 200, "files": ["running.json", "failed.json"]},
	  {"method": "GET", "path": "/rest/v1/pipelineruns/review-1/logs",
	   "queries": ["task=build&lines=200"], "status": 200, "files": ["logs.json"]},
	  {"method": "POST", "path": "/rest/v1/pipelineruns/build", "status": 409, "files": ["conflict.json"]}
	]`,
	"review/running.json":  `{"status": "Running"}`,
	"review/failed.json":   `{"status": "Failed"}`,
	"review/logs.json":     `{"state": "available"}`,
	"review/conflict.json": `{"error": {"code": "CONFLICT"}}`,
	"build/routes.json": `[
	  {"method": "GET", "path": "/rest/v1/pipelineruns/build-1", "status": 200, "files": ["succeeded.json"]}
	]`,
	"build/succeeded.json": `{"status": "Succeeded"}`,
}

func serve(t *testing.T, entries map[string]string, scenario string) *httptest.Server {
	t.Helper()

	stub, err := apistub.New(files(entries))
	if err != nil {
		t.Fatal(err)
	}

	if scenario != "" {
		if err := stub.Select(scenario); err != nil {
			t.Fatal(err)
		}
	}

	server := httptest.NewServer(stub)
	t.Cleanup(server.Close)

	return server
}

func call(t *testing.T, method, url string) (status int, body string) {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), method, url, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}

	if got := resp.Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("%s %s: Content-Type = %q, want application/json", method, url, got)
	}

	return resp.StatusCode, string(raw)
}

func TestARepeatedRequestGetsTheNextFileAndThenTheLastFile(t *testing.T) {
	t.Parallel()

	server := serve(t, twoScenarios, "review")
	url := server.URL + "/rest/v1/pipelineruns/review-1"

	want := []string{`{"status": "Running"}`, `{"status": "Failed"}`, `{"status": "Failed"}`}
	for i, wantBody := range want {
		status, body := call(t, http.MethodGet, url)
		if status != http.StatusOK || body != wantBody {
			t.Errorf("request %d = %d %s, want 200 %s", i+1, status, body, wantBody)
		}
	}
}

func TestARequestMatchesByMethodPathAndQuery(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		method     string
		target     string
		wantStatus int
		wantBody   string
	}{
		{"a second query of the route", http.MethodGet, "/rest/v1/pipelineruns/review-1?namespace=team-a",
			http.StatusOK, `{"status": "Running"}`},
		{"query fields in a different order", http.MethodGet, "/rest/v1/pipelineruns/review-1/logs?lines=200&task=build",
			http.StatusOK, `{"state": "available"}`},
		{"the status of the route", http.MethodPost, "/rest/v1/pipelineruns/build",
			http.StatusConflict, `{"error": {"code": "CONFLICT"}}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server := serve(t, twoScenarios, "review")

			status, body := call(t, tt.method, server.URL+tt.target)
			if status != tt.wantStatus || body != tt.wantBody {
				t.Errorf("%s %s = %d %s, want %d %s", tt.method, tt.target, status, body, tt.wantStatus, tt.wantBody)
			}
		})
	}
}

func TestARequestWithNoFileGivesAnErrorThatNamesTheRequest(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		scenario string
		method   string
		target   string
		wantText string
	}{
		{"a different query", "review", http.MethodGet, "/rest/v1/pipelineruns/review-1/logs?task=build",
			"GET /rest/v1/pipelineruns/review-1/logs?task=build"},
		{"a different method", "review", http.MethodPost, "/rest/v1/pipelineruns/review-1",
			"POST /rest/v1/pipelineruns/review-1"},
		{"a route of a different scenario", "review", http.MethodGet, "/rest/v1/pipelineruns/build-1",
			"GET /rest/v1/pipelineruns/build-1"},
		{"no scenario", "", http.MethodGet, "/rest/v1/pipelineruns/build-1",
			"GET /rest/v1/pipelineruns/build-1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server := serve(t, twoScenarios, tt.scenario)

			status, body := call(t, tt.method, server.URL+tt.target)
			if status != http.StatusNotImplemented {
				t.Errorf("status = %d, want 501", status)
			}

			if !strings.Contains(body, `"code":"NOT_IMPLEMENTED"`) || !strings.Contains(body, tt.wantText) {
				t.Errorf("body = %s, want the code NOT_IMPLEMENTED and the request %q", body, tt.wantText)
			}
		})
	}
}

func TestTheScenarioCallSelectsAScenarioAndStartsItsFilesAgain(t *testing.T) {
	t.Parallel()

	server := serve(t, twoScenarios, "review")
	run := server.URL + "/rest/v1/pipelineruns/review-1"

	call(t, http.MethodGet, run)

	if status, _ := call(t, http.MethodPost, server.URL+"/stub/scenario/build"); status != http.StatusOK {
		t.Fatalf("select build = %d, want 200", status)
	}

	if status, body := call(t, http.MethodGet, server.URL+"/rest/v1/pipelineruns/build-1"); status != http.StatusOK {
		t.Errorf("build route = %d %s, want 200", status, body)
	}

	if status, _ := call(t, http.MethodPost, server.URL+"/stub/scenario/review"); status != http.StatusOK {
		t.Fatalf("select review = %d, want 200", status)
	}

	if _, body := call(t, http.MethodGet, run); body != `{"status": "Running"}` {
		t.Errorf("first request after the select = %s, want the first file", body)
	}

	status, body := call(t, http.MethodPost, server.URL+"/stub/scenario/nope")
	if status != http.StatusNotFound || !strings.Contains(body, "nope") {
		t.Errorf("select of an unknown scenario = %d %s, want 404 with the name", status, body)
	}
}

func TestTheUnmatchedCallGivesTheRequestsWithNoFileOneTime(t *testing.T) {
	t.Parallel()

	server := serve(t, twoScenarios, "review")

	call(t, http.MethodGet, server.URL+"/rest/v1/pipelineruns/review-1")
	call(t, http.MethodGet, server.URL+"/rest/v1/pipelineruns/review-1/logs?task=build&lines=1000")

	want := `[{"scenario":"review","request":"GET /rest/v1/pipelineruns/review-1/logs?lines=1000\u0026task=build"}]`
	if status, body := call(t, http.MethodPost, server.URL+"/stub/unmatched"); status != http.StatusOK || body != want {
		t.Errorf("unmatched = %d %s, want 200 %s", status, body, want)
	}

	if _, body := call(t, http.MethodPost, server.URL+"/stub/unmatched"); body != `[]` {
		t.Errorf("second unmatched = %s, want []", body)
	}
}

func TestTheReadyCallGivesTheProcessOfTheStub(t *testing.T) {
	t.Parallel()

	server := serve(t, twoScenarios, "")

	status, body := call(t, http.MethodGet, server.URL+"/stub/ready")
	if want := fmt.Sprintf(`{"pid":%d}`, os.Getpid()); status != http.StatusOK || body != want {
		t.Errorf("ready = %d %s, want 200 %s", status, body, want)
	}
}

func TestAScenarioThatCannotBeServedFailsTheLoad(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		entries  map[string]string
		wantText string
	}{
		{"a file that is not there", map[string]string{
			"a/routes.json": `[{"method": "GET", "path": "/x", "status": 200, "files": ["gone.json"]}]`,
		}, "gone.json"},
		{"a route with no file", map[string]string{
			"a/routes.json": `[{"method": "GET", "path": "/x", "status": 200, "files": []}]`,
		}, "GET /x"},
		{"a file that is not JSON", map[string]string{
			"a/routes.json": `[{"method": "GET", "path": "/x", "status": 200, "files": ["bad.json"]}]`,
			"a/bad.json":    `{"status": `,
		}, "bad.json"},
		{"two routes for one request", map[string]string{
			"a/routes.json": `[
			  {"method": "GET", "path": "/x", "queries": ["b=2&a=1"], "status": 200, "files": ["f.json"]},
			  {"method": "GET", "path": "/x", "queries": ["a=1&b=2"], "status": 200, "files": ["f.json"]}
			]`,
			"a/f.json": `{}`,
		}, "GET /x?a=1&b=2"},
		{"a file of no route", map[string]string{
			"a/routes.json": `[{"method": "GET", "path": "/x", "status": 200, "files": ["f.json"]}]`,
			"a/f.json":      `{}`,
			"a/extra.json":  `{}`,
		}, "extra.json"},
		{"a field that is not a route field", map[string]string{
			"a/routes.json": `[{"method": "GET", "path": "/x", "query": "a=1", "status": 200, "files": ["f.json"]}]`,
			"a/f.json":      `{}`,
		}, "query"},
		{"a route with no status", map[string]string{
			"a/routes.json": `[{"method": "GET", "path": "/x", "files": ["f.json"]}]`,
			"a/f.json":      `{}`,
		}, "status 0"},
		{"a status that is not an HTTP status", map[string]string{
			"a/routes.json": `[{"method": "GET", "path": "/x", "status": 99, "files": ["f.json"]}]`,
			"a/f.json":      `{}`,
		}, "status 99"},
		{"a method that is not in upper case", map[string]string{
			"a/routes.json": `[{"method": "get", "path": "/x", "status": 200, "files": ["f.json"]}]`,
			"a/f.json":      `{}`,
		}, "method get"},
		{"a path with no leading slash", map[string]string{
			"a/routes.json": `[{"method": "GET", "path": "x", "status": 200, "files": ["f.json"]}]`,
			"a/f.json":      `{}`,
		}, "path x"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := apistub.New(files(tt.entries))
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Errorf("error = %v, want one that names %q", err, tt.wantText)
			}
		})
	}
}
