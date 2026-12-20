package apistub_test

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/KubeRocketCI/krci-mcp-server/internal/apistub"
	"github.com/KubeRocketCI/krci-mcp-server/internal/krciapi"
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

	return send(t, method, url, "")
}

func post(t *testing.T, url, requestBody string) (status int, body string) {
	t.Helper()

	return send(t, http.MethodPost, url, requestBody)
}

func send(t *testing.T, method, url, requestBody string) (status int, body string) {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader(requestBody))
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

var sharedSequence = map[string]string{
	"run/routes.json": `[
	  {"method": "GET", "path": "/rest/v1/pipelineruns/r", "queries": ["view=basic"], "status": 200,
	   "files": ["basic-1.json", "basic-2.json"], "sequence": "r"},
	  {"method": "GET", "path": "/rest/v1/pipelineruns/r", "queries": ["view=full"], "status": 200,
	   "files": ["full-1.json", "full-2.json"], "sequence": "r"},
	  {"method": "GET", "path": "/rest/v1/pipelineruns/other", "queries": ["view=basic"], "status": 200,
	   "files": ["other-1.json", "other-2.json"]}
	]`,
	"run/basic-1.json": `{"view": "basic", "status": "Running"}`,
	"run/basic-2.json": `{"view": "basic", "status": "Failed"}`,
	"run/full-1.json":  `{"view": "full", "status": "Running"}`,
	"run/full-2.json":  `{"view": "full", "status": "Failed"}`,
	"run/other-1.json": `{"status": "Running"}`,
	"run/other-2.json": `{"status": "Failed"}`,
}

func TestRoutesWithOneSequenceShareTheCountOfRequests(t *testing.T) {
	t.Parallel()

	server := serve(t, sharedSequence, "run")
	basic := server.URL + "/rest/v1/pipelineruns/r?view=basic"
	full := server.URL + "/rest/v1/pipelineruns/r?view=full"

	steps := []struct{ url, want string }{
		{basic, `{"view": "basic", "status": "Running"}`},
		{full, `{"view": "full", "status": "Failed"}`},
		{basic, `{"view": "basic", "status": "Failed"}`},
	}
	for i, step := range steps {
		if status, body := call(t, http.MethodGet, step.url); status != http.StatusOK || body != step.want {
			t.Errorf("request %d = %d %s, want 200 %s", i+1, status, body, step.want)
		}
	}
}

func TestARouteWithNoSequenceCountsItsOwnRequests(t *testing.T) {
	t.Parallel()

	server := serve(t, sharedSequence, "run")

	call(t, http.MethodGet, server.URL+"/rest/v1/pipelineruns/r?view=basic")
	call(t, http.MethodGet, server.URL+"/rest/v1/pipelineruns/r?view=full")

	want := `{"status": "Running"}`
	if status, body := call(t, http.MethodGet, server.URL+"/rest/v1/pipelineruns/other?view=basic"); status != http.StatusOK || body != want {
		t.Errorf("first request of the route with no sequence = %d %s, want 200 %s", status, body, want)
	}
}

func TestTheScenarioCallStartsASharedSequenceAgain(t *testing.T) {
	t.Parallel()

	server := serve(t, sharedSequence, "run")
	basic := server.URL + "/rest/v1/pipelineruns/r?view=basic"

	call(t, http.MethodGet, basic)
	call(t, http.MethodGet, basic)

	if status, _ := post(t, server.URL+"/stub/scenario/run", ""); status != http.StatusOK {
		t.Fatalf("scenario call = %d", status)
	}

	want := `{"view": "basic", "status": "Running"}`
	if status, body := call(t, http.MethodGet, basic); status != http.StatusOK || body != want {
		t.Errorf("first request after the scenario call = %d %s, want 200 %s", status, body, want)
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

func TestARoutePathMatchesTheRequestPathAsSent(t *testing.T) {
	t.Parallel()

	entries := map[string]string{
		"branches/routes.json": `[
		  {"method": "GET", "path": "/rest/v1/projects/my-app/branches/release%2F1.0", "status": 200, "files": ["release.json"]}
		]`,
		"branches/release.json": `{"name": "release/1.0"}`,
	}

	server := serve(t, entries, "branches")

	if status, body := call(t, http.MethodGet, server.URL+"/rest/v1/projects/my-app/branches/release%2F1.0"); status != http.StatusOK ||
		body != `{"name": "release/1.0"}` {
		t.Errorf("the path with %%2F = %d %s, want 200 and the file", status, body)
	}

	if status, _ := call(t, http.MethodGet, server.URL+"/rest/v1/projects/my-app/branches/release/1.0"); status != http.StatusNotImplemented {
		t.Errorf("the path with a slash = %d, want 501: it is another path", status)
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

var bodyScenario = map[string]string{
	"params/routes.json": `[
	  {"method": "POST", "path": "/rest/v1/pipelineruns/build",
	   "body": {"params": {"image": "golang:1.27"}}, "status": 200, "files": ["created.json"]}
	]`,
	"params/created.json": `{"kind": "created"}`,
}

func TestARouteWithABodyAnswersTheRequestsThatHoldItsFields(t *testing.T) {
	t.Parallel()

	bodies := map[string]string{
		"the fields of the route":          `{"params": {"image": "golang:1.27"}}`,
		"the fields of the route and more": `{"project": "my-app", "branch": "main", "params": {"image": "golang:1.27"}}`,
	}

	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			server := serve(t, bodyScenario, "params")

			status, answer := post(t, server.URL+"/rest/v1/pipelineruns/build", body)
			if status != http.StatusOK || answer != `{"kind": "created"}` {
				t.Errorf("answer = %d %s, want 200 with the file of the route", status, answer)
			}
		})
	}
}

func TestARequestWithADifferentBodyHasNoFileAndTheAnswerHoldsNoFieldOfTheRoute(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		body           string
		wantRecordBody string
	}{
		{"a different value", `{"project": "my-app", "params": {"image": "golang:1.26"}}`,
			`{"project":"my-app","params":{"image":"golang:1.26"}}`},
		{"one more param", `{"params": {"image": "golang:1.27", "COMMIT_MESSAGE": "m"}}`,
			`{"params":{"image":"golang:1.27","COMMIT_MESSAGE":"m"}}`},
		{"a text value where the route has an object", `{"params": "image"}`, `{"params":"image"}`},
		{"no field of the route", `{"project": "my-app"}`, `{"project":"my-app"}`},
		{"a body that is not JSON", `image`, `"image"`},
		{"no body", ``, `""`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server := serve(t, bodyScenario, "params")

			status, answer := post(t, server.URL+"/rest/v1/pipelineruns/build", tt.body)
			if status != http.StatusNotImplemented {
				t.Errorf("status = %d, want 501", status)
			}

			var object struct {
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(answer), &object); err != nil {
				t.Fatal(err)
			}

			wantMessage := "the stub has no fixed file for the request POST /rest/v1/pipelineruns/build in the scenario params"
			if object.Error.Message != wantMessage {
				t.Errorf("message = %s, want %s", object.Error.Message, wantMessage)
			}

			_, unmatched := call(t, http.MethodPost, server.URL+"/stub/unmatched")

			var records []apistub.Unmatched
			if err := json.Unmarshal([]byte(unmatched), &records); err != nil {
				t.Fatal(err)
			}

			want := apistub.Unmatched{
				Scenario: "params",
				Request: "POST /rest/v1/pipelineruns/build with the body " + tt.wantRecordBody +
					`; the route needs {"params":{"image":"golang:1.27"}}`,
			}
			if len(records) != 1 || records[0] != want {
				t.Errorf("unmatched = %+v, want %+v", records, want)
			}
		})
	}
}

func TestARequestWithADifferentBodyTakesNoFileOfTheRoute(t *testing.T) {
	t.Parallel()

	server := serve(t, map[string]string{
		"params/routes.json": `[
		  {"method": "POST", "path": "/rest/v1/pipelineruns/build",
		   "body": {"params": {"image": "golang:1.27"}}, "status": 200, "files": ["first.json", "second.json"]}
		]`,
		"params/first.json":  `{"file": 1}`,
		"params/second.json": `{"file": 2}`,
	}, "params")
	url := server.URL + "/rest/v1/pipelineruns/build"

	if status, _ := post(t, url, `{"params": {"image": "golang:1.26"}}`); status != http.StatusNotImplemented {
		t.Fatalf("a different body = %d, want 501", status)
	}

	for _, want := range []string{`{"file": 1}`, `{"file": 2}`} {
		if status, answer := post(t, url, `{"params": {"image": "golang:1.27"}}`); status != http.StatusOK || answer != want {
			t.Errorf("the body of the route = %d %s, want 200 %s", status, answer, want)
		}
	}
}

var branchBodyScenario = map[string]string{
	"builds/routes.json": `[
	  {"method": "POST", "path": "/rest/v1/pipelineruns/build",
	   "body": {"project": "my-app", "branch": "main"}, "status": 200, "files": ["main.json"]},
	  {"method": "POST", "path": "/rest/v1/pipelineruns/build",
	   "body": {"project": "my-app", "branch": "release/1.0"}, "status": 200, "files": ["release.json"]},
	  {"method": "POST", "path": "/rest/v1/pipelineruns/build",
	   "body": {"project": "my-app", "branch": null}, "status": 200, "files": ["default.json"]}
	]`,
	"builds/main.json":    `{"branch": "main"}`,
	"builds/release.json": `{"branch": "release/1.0"}`,
	"builds/default.json": `{"branch": "default"}`,
}

func TestTheBodyOfTheRequestSelectsOneOfTheRoutesOfOneRequest(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		body string
		want string
	}{
		{"the body of the first route", `{"project": "my-app", "branch": "main"}`, `{"branch": "main"}`},
		{"the body of the second route", `{"branch": "release/1.0", "project": "my-app"}`, `{"branch": "release/1.0"}`},
		{"no field that a route has as null", `{"project": "my-app"}`, `{"branch": "default"}`},
		{"null in a field that a route has as null", `{"project": "my-app", "branch": null}`, `{"branch": "default"}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server := serve(t, branchBodyScenario, "builds")

			status, answer := post(t, server.URL+"/rest/v1/pipelineruns/build", tt.body)
			if status != http.StatusOK || answer != tt.want {
				t.Errorf("answer = %d %s, want 200 %s", status, answer, tt.want)
			}
		})
	}
}

func TestARequestThatHoldsTheBodyOfNoRouteIsRecordedWithTheBodyOfEachRoute(t *testing.T) {
	t.Parallel()

	server := serve(t, branchBodyScenario, "builds")

	if status, _ := post(t, server.URL+"/rest/v1/pipelineruns/build", `{"project": "my-app", "branch": "dev"}`); status != http.StatusNotImplemented {
		t.Errorf("status = %d, want 501", status)
	}

	_, unmatched := call(t, http.MethodPost, server.URL+"/stub/unmatched")

	var records []apistub.Unmatched
	if err := json.Unmarshal([]byte(unmatched), &records); err != nil {
		t.Fatal(err)
	}

	want := apistub.Unmatched{
		Scenario: "builds",
		Request: `POST /rest/v1/pipelineruns/build with the body {"project":"my-app","branch":"dev"}; the route needs ` +
			`{"branch":"main","project":"my-app"} or {"branch":"release/1.0","project":"my-app"} or {"branch":null,"project":"my-app"}`,
	}
	if len(records) != 1 || records[0] != want {
		t.Errorf("unmatched = %+v, want %+v", records, want)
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

func withConfig(entries map[string]string, config string) map[string]string {
	all := map[string]string{"config.json": config}
	maps.Copy(all, entries)

	return all
}

func TestTheConfigAnswerHoldsTheContractVersionOfTheContractCopy(t *testing.T) {
	t.Parallel()

	want := `{"clusterName":"main","contractVersion":"` + krciapi.ContractVersion() + `"}`

	for name, config := range map[string]string{
		"no contract version":      `{"clusterName": "main"}`,
		"another contract version": `{"clusterName": "main", "contractVersion": "1.0.0"}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			server := serve(t, withConfig(twoScenarios, config), "review")

			if status, body := call(t, http.MethodGet, server.URL+"/rest/v1/config"); status != http.StatusOK || body != want {
				t.Errorf("config = %d %s, want 200 %s", status, body, want)
			}
		})
	}
}

func TestTheConfigFileAnswersTheConfigCallInEachScenarioAndWithNoSelection(t *testing.T) {
	t.Parallel()

	want := `{"clusterName":"main","contractVersion":"` + krciapi.ContractVersion() + `"}`

	for _, scenario := range []string{"", "review", "build"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()

			server := serve(t, withConfig(twoScenarios, `{"clusterName": "main"}`), scenario)

			for range 2 {
				if status, body := call(t, http.MethodGet, server.URL+"/rest/v1/config"); status != http.StatusOK || body != want {
					t.Errorf("config = %d %s, want 200 %s", status, body, want)
				}
			}

			if _, body := call(t, http.MethodPost, server.URL+"/stub/unmatched"); body != `[]` {
				t.Errorf("unmatched = %s, want []", body)
			}
		})
	}
}

func TestAScenarioRouteOfTheConfigCallComesBeforeTheConfigFile(t *testing.T) {
	t.Parallel()

	server := serve(t, withConfig(map[string]string{
		"old-api/routes.json":   `[{"method": "GET", "path": "/rest/v1/config", "status": 200, "files": ["config-1.json"]}]`,
		"old-api/config-1.json": `{"clusterName": "main"}`,
	}, `{"clusterName": "main"}`), "old-api")

	if status, body := call(t, http.MethodGet, server.URL+"/rest/v1/config"); status != http.StatusOK ||
		body != `{"clusterName": "main"}` {
		t.Errorf("config = %d %s, want 200 with the file of the scenario, unchanged", status, body)
	}
}

func TestTheConfigRouteIsTheConfigAnswer(t *testing.T) {
	t.Parallel()

	stub, err := apistub.New(files(withConfig(twoScenarios, `{"clusterName": "main"}`)))
	if err != nil {
		t.Fatal(err)
	}

	route, ok := stub.Config()
	if !ok {
		t.Fatal("Config() = false, want the route of config.json")
	}

	want := `{"clusterName":"main","contractVersion":"` + krciapi.ContractVersion() + `"}`

	bodies := route.Bodies()
	if route.Method != http.MethodGet || route.Path != "/rest/v1/config" || route.Status != http.StatusOK ||
		len(bodies) != 1 || string(bodies[0]) != want {
		t.Errorf("route = %+v %q, want GET /rest/v1/config 200 %s", route, bodies, want)
	}

	stub, err = apistub.New(files(twoScenarios))
	if err != nil {
		t.Fatal(err)
	}

	if _, ok := stub.Config(); ok {
		t.Error("Config() with no config.json = true, want false")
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
		}, "the request GET /x?a=1&b=2 has two routes"},
		{"two routes for one request, one with no body", map[string]string{
			"a/routes.json": `[
			  {"method": "POST", "path": "/x", "body": {"a": 1}, "status": 200, "files": ["f.json"]},
			  {"method": "POST", "path": "/x", "status": 200, "files": ["f.json"]}
			]`,
			"a/f.json": `{}`,
		}, "two routes for the request POST /x: a request can hold the body of each"},
		{"two routes whose bodies one request holds", map[string]string{
			"a/routes.json": `[
			  {"method": "POST", "path": "/x", "body": {"a": 1}, "status": 200, "files": ["f.json"]},
			  {"method": "POST", "path": "/x", "body": {"a": 1, "b": 2}, "status": 200, "files": ["f.json"]}
			]`,
			"a/f.json": `{}`,
		}, "two routes for the request POST /x: a request can hold the body of each"},
		{"two routes with the same body", map[string]string{
			"a/routes.json": `[
			  {"method": "POST", "path": "/x", "body": {"b": null}, "status": 200, "files": ["f.json"]},
			  {"method": "POST", "path": "/x", "body": {"b": null}, "status": 200, "files": ["f.json"]}
			]`,
			"a/f.json": `{}`,
		}, "two routes for the request POST /x: a request can hold the body of each"},
		{"routes of one sequence with a different number of files", map[string]string{
			"a/routes.json": `[
			  {"method": "GET", "path": "/x", "queries": ["a=1"], "status": 200, "files": ["f.json", "g.json"], "sequence": "s"},
			  {"method": "GET", "path": "/x", "queries": ["a=2"], "status": 200, "files": ["f.json"], "sequence": "s"}
			]`,
			"a/f.json": `{}`,
			"a/g.json": `{}`,
		}, "the sequence s"},
		{"routes of one sequence with two paths", map[string]string{
			"a/routes.json": `[
			  {"method": "GET", "path": "/x", "status": 200, "files": ["f.json"], "sequence": "s"},
			  {"method": "GET", "path": "/y", "status": 200, "files": ["f.json"], "sequence": "s"}
			]`,
			"a/f.json": `{}`,
		}, "the sequence s"},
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
		{"a body that is not a JSON object", map[string]string{
			"a/routes.json": `[{"method": "POST", "path": "/x", "body": ["a"], "status": 200, "files": ["f.json"]}]`,
			"a/f.json":      `{}`,
		}, "body"},
		{"a body on a method that sends none", map[string]string{
			"a/routes.json": `[{"method": "GET", "path": "/x", "body": {"a": 1}, "status": 200, "files": ["f.json"]}]`,
			"a/f.json":      `{}`,
		}, "GET /x: body"},
		{"a path with no leading slash", map[string]string{
			"a/routes.json": `[{"method": "GET", "path": "x", "status": 200, "files": ["f.json"]}]`,
			"a/f.json":      `{}`,
		}, "path x"},
		{"a config file that is not JSON", map[string]string{
			"config.json": `{"clusterName": `,
		}, "config.json"},
		{"a config file that is not a JSON object", map[string]string{
			"config.json": `["main"]`,
		}, "config.json"},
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
