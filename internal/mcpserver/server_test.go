package mcpserver_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/KubeRocketCI/krci-mcp-server/internal/krciapi"
	"github.com/KubeRocketCI/krci-mcp-server/internal/mcpserver"
	"github.com/KubeRocketCI/krci-mcp-server/internal/token"
)

const tokenValue = "mcp-server-test-token-5b8e2c"

type request struct {
	method string
	path   string
	query  string
	body   string
	bearer string
}

type stubAPI struct {
	mu       sync.Mutex
	requests []request
}

func (s *stubAPI) all() []request {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]request(nil), s.requests...)
}

func respondConfig(t *testing.T, version string) http.HandlerFunc {
	t.Helper()

	body, err := json.Marshal(map[string]string{
		"clusterName": "main", "defaultNamespace": "team-a", "sonarWebUrl": "", "dependencyTrackWebUrl": "",
		"contractVersion": version,
	})
	if err != nil {
		t.Fatal(err)
	}

	return respondJSON(http.StatusOK, string(body))
}

func newStubAPI(t *testing.T, respond http.HandlerFunc) (*httptest.Server, *stubAPI) {
	t.Helper()

	return newPortalStub(t, respondConfig(t, krciapi.ContractVersion()), respond)
}

func newPortalStub(t *testing.T, config, respond http.HandlerFunc) (*httptest.Server, *stubAPI) {
	t.Helper()

	stub := &stubAPI{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodGet && req.URL.Path == "/rest/v1/config" {
			config(w, req)
			return
		}

		body, _ := io.ReadAll(req.Body)

		stub.mu.Lock()
		stub.requests = append(stub.requests, request{
			method: req.Method,
			path:   req.URL.EscapedPath(),
			query:  req.URL.Query().Encode(),
			body:   string(body),
			bearer: strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer "),
		})
		stub.mu.Unlock()

		respond(w, req)
	}))
	t.Cleanup(server.Close)

	return server, stub
}

func respondJSON(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func staticSource(t *testing.T) token.Source {
	t.Helper()

	source, err := token.Static(tokenValue)
	if err != nil {
		t.Fatal(err)
	}

	return source
}

// connect gives a session of a server whose waits run on a fake clock.
func connect(t *testing.T, address string, source token.Source) *mcp.ClientSession {
	t.Helper()

	return connectWith(t, address, source, newFakeClock(), nil)
}

func connectWith(
	t *testing.T, address string, source token.Source, clock *fakeClock, options *mcp.ClientOptions,
) *mcp.ClientSession {
	t.Helper()

	client, err := krciapi.New(address, source)
	if err != nil {
		t.Fatal(err)
	}

	serverTransport, clientTransport := mcp.NewInMemoryTransports()

	timing := mcpserver.Timing{Clock: clock, Poll: 10 * time.Second, Progress: 30 * time.Second}

	serverSession, err := mcpserver.NewWithTiming("test", client, timing).Connect(t.Context(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })

	session, err := mcp.NewClient(&mcp.Implementation{Name: "test-host", Version: "1"}, options).
		Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })

	return session
}

func listTools(t *testing.T, session *mcp.ClientSession) map[string]*mcp.Tool {
	t.Helper()

	result, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}

	tools := map[string]*mcp.Tool{}
	for _, tool := range result.Tools {
		tools[tool.Name] = tool
	}

	return tools
}

func annotations(t *testing.T, tool *mcp.Tool) map[string]any {
	t.Helper()

	raw, err := json.Marshal(tool.Annotations)
	if err != nil {
		t.Fatal(err)
	}

	var object map[string]any
	if err := json.Unmarshal(raw, &object); err != nil {
		t.Fatal(err)
	}

	return object
}

func TestToolsListGivesEachToolWithItsAnnotations(t *testing.T) {
	t.Parallel()

	api, _ := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
	tools := listTools(t, connect(t, api.URL, staticSource(t)))

	// idempotentHint false: the Go SDK always sends the field (go-sdk v1.9.1, mcp/protocol.go:2079);
	// false is the default of the specification.
	read := map[string]any{"readOnlyHint": true, "openWorldHint": false, "idempotentHint": false}
	start := map[string]any{
		"readOnlyHint": false, "destructiveHint": false, "idempotentHint": false, "openWorldHint": true,
	}
	want := map[string]map[string]any{
		"krci_list_pipeline_runs":        read,
		"krci_get_pipeline_run":          read,
		"krci_get_pipeline_run_logs":     read,
		"krci_list_projects":             read,
		"krci_get_project":               read,
		"krci_list_deployments":          read,
		"krci_list_environments":         read,
		"krci_list_environment_projects": read,
		"krci_list_branches":             read,
		"krci_find_branches":             read,
		"krci_get_branch":                read,
		"krci_get_sca":                   read,
		"krci_list_sca_findings":         read,
		"krci_list_sca_components":       read,
		"krci_start_build":               start,
		"krci_create_branch":             start,
		"krci_start_pipeline_run":        start,
		"krci_rerun_pipeline_run": {
			"readOnlyHint": false, "destructiveHint": true, "idempotentHint": false, "openWorldHint": true,
		},
		"krci_start_deploy": {
			"readOnlyHint": false, "destructiveHint": true, "idempotentHint": false, "openWorldHint": true,
		},
		"krci_stop_pipeline_run": {
			"readOnlyHint": false, "destructiveHint": true, "idempotentHint": true, "openWorldHint": true,
		},
		"krci_get_sonar_project":      read,
		"krci_get_sonar_quality_gate": read,
		"krci_list_sonar_issues":      read,
	}

	if len(tools) != len(want) {
		t.Errorf("tools/list gives %d tools, want %d", len(tools), len(want))
	}

	for name, wantHints := range want {
		tool, ok := tools[name]
		if !ok {
			t.Errorf("tools/list has no tool %s", name)
			continue
		}

		if tool.Title == "" {
			t.Errorf("%s has no title", name)
		}

		got := annotations(t, tool)
		if got["title"] != tool.Title {
			t.Errorf("%s: annotation title = %v, want the title %q", name, got["title"], tool.Title)
		}

		delete(got, "title")

		if !equalJSON(t, got, wantHints) {
			t.Errorf("%s: annotations = %v, want %v", name, got, wantHints)
		}

		if tool.OutputSchema != nil {
			t.Errorf("%s has an outputSchema", name)
		}
	}
}

func callTool(t *testing.T, session *mcp.ClientSession, name string, arguments map[string]any) *mcp.CallToolResult {
	t.Helper()

	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: arguments})
	if err != nil {
		t.Fatalf("%s: JSON-RPC error %v, want a tool result", name, err)
	}

	return result
}

func text(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()

	if len(result.Content) != 1 {
		t.Fatalf("result has %d content blocks, want 1", len(result.Content))
	}

	block, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content block is %T, want text", result.Content[0])
	}

	return block.Text
}

func decodeResult[T any](t *testing.T, result *mcp.CallToolResult) T {
	t.Helper()

	if result.IsError {
		t.Fatalf("isError result: %s", text(t, result))
	}

	var value T
	if err := json.Unmarshal([]byte(text(t, result)), &value); err != nil {
		t.Fatalf("text %q: %v", text(t, result), err)
	}

	return value
}

func cursorText(cursor *string) string {
	if cursor == nil {
		return "null"
	}

	return *cursor
}

func TestEachToolIsOneRequestWithTheFieldsOfTheAPI(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		tool      string
		arguments map[string]any
		want      request
	}{
		{
			name: "each field",
			tool: "krci_list_pipeline_runs",
			arguments: map[string]any{
				"namespace": "team-a", "project": "my-app", "changeNumber": "42", "author": "dev-one",
				"branch": "main", "sourceBranch": "feature/login", "type": "review", "status": "Failed",
				"deployment": "shop", "environment": "qa", "limit": 5, "cursor": "c-2",
			},
			want: request{
				method: http.MethodGet,
				path:   "/rest/v1/pipelineruns",
				query: "author=dev-one&branch=main&changeNumber=42&cursor=c-2&deployment=shop&environment=qa&limit=5" +
					"&namespace=team-a&project=my-app&sourceBranch=feature%2Flogin&status=Failed&type=review",
			},
		},
		{
			name:      "mandatory fields only",
			tool:      "krci_list_pipeline_runs",
			arguments: map[string]any{},
			want:      request{method: http.MethodGet, path: "/rest/v1/pipelineruns"},
		},
		{
			name:      "deployment and environment of one character",
			tool:      "krci_list_pipeline_runs",
			arguments: map[string]any{"deployment": "a", "environment": "0"},
			want:      request{method: http.MethodGet, path: "/rest/v1/pipelineruns", query: "deployment=a&environment=0"},
		},
		{
			name:      "deployment and environment of two characters",
			tool:      "krci_list_pipeline_runs",
			arguments: map[string]any{"deployment": "1a", "environment": "q1"},
			want:      request{method: http.MethodGet, path: "/rest/v1/pipelineruns", query: "deployment=1a&environment=q1"},
		},
		{
			name: "deployment and environment of 63 characters",
			tool: "krci_list_pipeline_runs",
			arguments: map[string]any{
				"deployment": "shop-" + strings.Repeat("a", 58), "environment": "qa-" + strings.Repeat("1", 60),
			},
			want: request{
				method: http.MethodGet,
				path:   "/rest/v1/pipelineruns",
				query:  "deployment=shop-" + strings.Repeat("a", 58) + "&environment=qa-" + strings.Repeat("1", 60),
			},
		},
		{
			name:      "each field",
			tool:      "krci_get_pipeline_run",
			arguments: map[string]any{"name": "review-my-app-x7k2p", "namespace": "team-a", "view": "full"},
			want: request{
				method: http.MethodGet,
				path:   "/rest/v1/pipelineruns/review-my-app-x7k2p",
				query:  "namespace=team-a&view=full",
			},
		},
		{
			name:      "mandatory fields only: the view basic",
			tool:      "krci_get_pipeline_run",
			arguments: map[string]any{"name": "review-my-app-x7k2p"},
			want:      request{method: http.MethodGet, path: "/rest/v1/pipelineruns/review-my-app-x7k2p", query: "view=basic"},
		},
		{
			name:      "the view basic",
			tool:      "krci_get_pipeline_run",
			arguments: map[string]any{"name": "review-my-app-x7k2p", "view": "basic"},
			want:      request{method: http.MethodGet, path: "/rest/v1/pipelineruns/review-my-app-x7k2p", query: "view=basic"},
		},
		{
			name:      "the view full",
			tool:      "krci_get_pipeline_run",
			arguments: map[string]any{"name": "review-my-app-x7k2p", "view": "full"},
			want:      request{method: http.MethodGet, path: "/rest/v1/pipelineruns/review-my-app-x7k2p", query: "view=full"},
		},
		{
			name:      "PipelineRun name with dots of 253 characters",
			tool:      "krci_get_pipeline_run",
			arguments: map[string]any{"name": "build.v2-" + strings.Repeat("a", 244)},
			want: request{
				method: http.MethodGet,
				path:   "/rest/v1/pipelineruns/build.v2-" + strings.Repeat("a", 244),
				query:  "view=basic",
			},
		},
		{
			name: "each field",
			tool: "krci_get_pipeline_run_logs",
			arguments: map[string]any{
				"name": "review-my-app-x7k2p", "namespace": "team-a", "task": "build", "step": "compile",
				"lines": 300, "contains": "error",
			},
			want: request{
				method: http.MethodGet,
				path:   "/rest/v1/pipelineruns/review-my-app-x7k2p/logs",
				query:  "contains=error&lines=300&namespace=team-a&step=compile&task=build",
			},
		},
		{
			name:      "mandatory fields only",
			tool:      "krci_get_pipeline_run_logs",
			arguments: map[string]any{"name": "review-my-app-x7k2p", "task": "build"},
			want:      request{method: http.MethodGet, path: "/rest/v1/pipelineruns/review-my-app-x7k2p/logs", query: "task=build"},
		},
		{
			name:      "PipelineRun name with dots of 253 characters",
			tool:      "krci_get_pipeline_run_logs",
			arguments: map[string]any{"name": "build.v2-" + strings.Repeat("a", 244), "task": "build"},
			want: request{
				method: http.MethodGet,
				path:   "/rest/v1/pipelineruns/build.v2-" + strings.Repeat("a", 244) + "/logs",
				query:  "task=build",
			},
		},
		{
			name: "each field",
			tool: "krci_start_build",
			arguments: map[string]any{
				"namespace": "team-a", "project": "my-app", "branch": "feature/login",
				"params": map[string]any{"image": "golang:1.27-trixie", "COMMIT_MESSAGE": "Release 1.4.0: add login"},
			},
			want: request{
				method: http.MethodPost,
				path:   "/rest/v1/projects/my-app/branches/feature%2Flogin/builds",
				body: `{"namespace":"team-a",` +
					`"params":{"COMMIT_MESSAGE":"Release 1.4.0: add login","image":"golang:1.27-trixie"}}`,
			},
		},
		{
			name:      "no params",
			tool:      "krci_start_build",
			arguments: map[string]any{"namespace": "team-a", "project": "my-app", "branch": "feature/login"},
			want: request{
				method: http.MethodPost,
				path:   "/rest/v1/projects/my-app/branches/feature%2Flogin/builds",
				body:   `{"namespace":"team-a"}`,
			},
		},
		{
			name:      "mandatory fields only",
			tool:      "krci_start_build",
			arguments: map[string]any{"project": "my-app", "branch": "main"},
			want:      request{method: http.MethodPost, path: "/rest/v1/projects/my-app/branches/main/builds", body: `{}`},
		},
		{
			name:      "Project name with dots of 253 characters",
			tool:      "krci_start_build",
			arguments: map[string]any{"project": "my.app-" + strings.Repeat("a", 246), "branch": "main"},
			want: request{
				method: http.MethodPost,
				path:   "/rest/v1/projects/my.app-" + strings.Repeat("a", 246) + "/branches/main/builds",
				body:   `{}`,
			},
		},
		{
			name:      "Git branch name with URL characters",
			tool:      "krci_start_build",
			arguments: map[string]any{"project": "my-app", "branch": "fix/50%-off?#1"},
			want: request{
				method: http.MethodPost, path: "/rest/v1/projects/my-app/branches/fix%2F50%25-off%3F%231/builds", body: `{}`,
			},
		},
		{
			name:      "Git branch name of dots and a slash",
			tool:      "krci_start_build",
			arguments: map[string]any{"project": "my-app", "branch": "a/.."},
			want:      request{method: http.MethodPost, path: "/rest/v1/projects/my-app/branches/a%2F../builds", body: `{}`},
		},
		{
			name:      "Git branch name of 253 characters",
			tool:      "krci_start_build",
			arguments: map[string]any{"project": "my-app", "branch": strings.Repeat("b", 253)},
			want: request{
				method: http.MethodPost,
				path:   "/rest/v1/projects/my-app/branches/" + strings.Repeat("b", 253) + "/builds",
				body:   `{}`,
			},
		},
		{
			name: "each field",
			tool: "krci_create_branch",
			arguments: map[string]any{
				"namespace": "team-a", "project": "my-app", "name": "feature/login", "fromCommit": "0123456789abcdef0123456789abcdef01234567",
				"buildPipeline": "gitlab-go-gin-app-build-default", "reviewPipeline": "gitlab-go-gin-app-review",
			},
			want: request{
				method: http.MethodPost,
				path:   "/rest/v1/projects/my-app/branches",
				body: `{"buildPipeline":"gitlab-go-gin-app-build-default","fromCommit":"0123456789abcdef0123456789abcdef01234567",` +
					`"name":"feature/login","namespace":"team-a","reviewPipeline":"gitlab-go-gin-app-review"}`,
			},
		},
		{
			name:      "mandatory fields only",
			tool:      "krci_create_branch",
			arguments: map[string]any{"project": "my-app", "name": "feature/login"},
			want: request{
				method: http.MethodPost, path: "/rest/v1/projects/my-app/branches", body: `{"name":"feature/login"}`,
			},
		},
		{
			name:      "Git branch name with two slashes",
			tool:      "krci_create_branch",
			arguments: map[string]any{"project": "my-app", "name": "release/0.4.3/hotfix"},
			want: request{
				method: http.MethodPost, path: "/rest/v1/projects/my-app/branches", body: `{"name":"release/0.4.3/hotfix"}`,
			},
		},
		{
			name:      "Git branch name with URL characters",
			tool:      "krci_create_branch",
			arguments: map[string]any{"project": "my-app", "name": "fix/50%-off?#1"},
			want: request{
				method: http.MethodPost, path: "/rest/v1/projects/my-app/branches", body: `{"name":"fix/50%-off?#1"}`,
			},
		},
		{
			name:      "Git branch name of 253 characters",
			tool:      "krci_create_branch",
			arguments: map[string]any{"project": "my-app", "name": strings.Repeat("b", 253)},
			want: request{
				method: http.MethodPost, path: "/rest/v1/projects/my-app/branches", body: `{"name":"` + strings.Repeat("b", 253) + `"}`,
			},
		},
		{
			name:      "Project name with dots of 253 characters",
			tool:      "krci_create_branch",
			arguments: map[string]any{"project": "my.app-" + strings.Repeat("a", 246), "name": "main"},
			want: request{
				method: http.MethodPost,
				path:   "/rest/v1/projects/my.app-" + strings.Repeat("a", 246) + "/branches",
				body:   `{"name":"main"}`,
			},
		},
		{
			name: "each field",
			tool: "krci_start_pipeline_run",
			arguments: map[string]any{
				"namespace": "team-a", "pipeline": "gitlab-run-autotests",
				"params": map[string]any{"makefile-target": "smoke", "base-image": "maven:3.9.9-eclipse-temurin-21"},
			},
			want: request{
				method: http.MethodPost,
				path:   "/rest/v1/pipelineruns",
				body: `{"namespace":"team-a",` +
					`"params":{"base-image":"maven:3.9.9-eclipse-temurin-21","makefile-target":"smoke"},"pipeline":"gitlab-run-autotests"}`,
			},
		},
		{
			name:      "no params",
			tool:      "krci_start_pipeline_run",
			arguments: map[string]any{"namespace": "team-a", "pipeline": "gitlab-run-autotests"},
			want: request{
				method: http.MethodPost,
				path:   "/rest/v1/pipelineruns",
				body:   `{"namespace":"team-a","pipeline":"gitlab-run-autotests"}`,
			},
		},
		{
			name:      "mandatory fields only",
			tool:      "krci_start_pipeline_run",
			arguments: map[string]any{"pipeline": "gitlab-run-autotests"},
			want: request{
				method: http.MethodPost, path: "/rest/v1/pipelineruns", body: `{"pipeline":"gitlab-run-autotests"}`,
			},
		},
		{
			name:      "Pipeline name of 253 characters",
			tool:      "krci_start_pipeline_run",
			arguments: map[string]any{"pipeline": "gitlab-" + strings.Repeat("a", 246)},
			want: request{
				method: http.MethodPost, path: "/rest/v1/pipelineruns", body: `{"pipeline":"gitlab-` + strings.Repeat("a", 246) + `"}`,
			},
		},
		{
			name:      "each field",
			tool:      "krci_stop_pipeline_run",
			arguments: map[string]any{"name": "gitlab-run-autotests-run-tscs8", "namespace": "team-a"},
			want: request{
				method: http.MethodPatch,
				path:   "/rest/v1/pipelineruns/gitlab-run-autotests-run-tscs8",
				body:   `{"namespace":"team-a","state":"stopped"}`,
			},
		},
		{
			name:      "mandatory fields only",
			tool:      "krci_stop_pipeline_run",
			arguments: map[string]any{"name": "gitlab-run-autotests-run-tscs8"},
			want: request{
				method: http.MethodPatch,
				path:   "/rest/v1/pipelineruns/gitlab-run-autotests-run-tscs8",
				body:   `{"state":"stopped"}`,
			},
		},
		{
			name:      "PipelineRun name with dots of 253 characters",
			tool:      "krci_stop_pipeline_run",
			arguments: map[string]any{"name": "build.v2-" + strings.Repeat("a", 244)},
			want: request{
				method: http.MethodPatch,
				path:   "/rest/v1/pipelineruns/build.v2-" + strings.Repeat("a", 244),
				body:   `{"state":"stopped"}`,
			},
		},
		{
			name:      "no params",
			tool:      "krci_rerun_pipeline_run",
			arguments: map[string]any{"name": "build-my-app-main-lr45c"},
			want: request{
				method: http.MethodPost, path: "/rest/v1/pipelineruns/build-my-app-main-lr45c/reruns", body: `{}`,
			},
		},
		{
			name: "two params",
			tool: "krci_rerun_pipeline_run",
			arguments: map[string]any{
				"name": "build-my-app-main-lr45c", "params": map[string]any{"makefile-target": "smoke", "base-image": "maven:3.9.9"},
			},
			want: request{
				method: http.MethodPost,
				path:   "/rest/v1/pipelineruns/build-my-app-main-lr45c/reruns",
				body:   `{"params":{"base-image":"maven:3.9.9","makefile-target":"smoke"}}`,
			},
		},
		{
			name: "namespace and dry run",
			tool: "krci_rerun_pipeline_run",
			arguments: map[string]any{
				"name": "build-my-app-main-lr45c", "namespace": "team-a", "dryRun": true,
			},
			want: request{
				method: http.MethodPost,
				path:   "/rest/v1/pipelineruns/build-my-app-main-lr45c/reruns",
				body:   `{"dryRun":true,"namespace":"team-a"}`,
			},
		},
		{
			name: "each field",
			tool: "krci_rerun_pipeline_run",
			arguments: map[string]any{
				"name": "build-my-app-main-lr45c", "namespace": "team-a", "dryRun": false, "params": map[string]any{"image": "golang:1.27"},
			},
			want: request{
				method: http.MethodPost,
				path:   "/rest/v1/pipelineruns/build-my-app-main-lr45c/reruns",
				body:   `{"dryRun":false,"namespace":"team-a","params":{"image":"golang:1.27"}}`,
			},
		},
		{
			name:      "PipelineRun name with dots of 253 characters",
			tool:      "krci_rerun_pipeline_run",
			arguments: map[string]any{"name": "build.v2-" + strings.Repeat("a", 244)},
			want: request{
				method: http.MethodPost,
				path:   "/rest/v1/pipelineruns/build.v2-" + strings.Repeat("a", 244) + "/reruns",
				body:   `{}`,
			},
		},
		{
			name: "each field",
			tool: "krci_list_projects",
			arguments: map[string]any{
				"namespace": "team-a", "type": "library", "search": "App", "limit": 2, "cursor": "c-2",
			},
			want: request{
				method: http.MethodGet,
				path:   "/rest/v1/projects",
				query:  "cursor=c-2&limit=2&namespace=team-a&search=App&type=library",
			},
		},
		{
			name:      "mandatory fields only",
			tool:      "krci_list_projects",
			arguments: map[string]any{},
			want:      request{method: http.MethodGet, path: "/rest/v1/projects"},
		},
		{
			name:      "each field",
			tool:      "krci_get_project",
			arguments: map[string]any{"project": "my-app", "namespace": "team-a"},
			want:      request{method: http.MethodGet, path: "/rest/v1/projects/my-app", query: "namespace=team-a"},
		},
		{
			name:      "mandatory fields only",
			tool:      "krci_get_project",
			arguments: map[string]any{"project": "my-app"},
			want:      request{method: http.MethodGet, path: "/rest/v1/projects/my-app"},
		},
		{
			name:      "Project name with dots of 253 characters",
			tool:      "krci_get_project",
			arguments: map[string]any{"project": "my.app-" + strings.Repeat("a", 246)},
			want:      request{method: http.MethodGet, path: "/rest/v1/projects/my.app-" + strings.Repeat("a", 246)},
		},
		{
			name:      "each field",
			tool:      "krci_list_deployments",
			arguments: map[string]any{"namespace": "team-a", "limit": 2, "cursor": "c-2"},
			want: request{
				method: http.MethodGet,
				path:   "/rest/v1/deployments",
				query:  "cursor=c-2&limit=2&namespace=team-a",
			},
		},
		{
			name:      "mandatory fields only",
			tool:      "krci_list_deployments",
			arguments: map[string]any{},
			want:      request{method: http.MethodGet, path: "/rest/v1/deployments"},
		},
		{
			name:      "each field",
			tool:      "krci_list_environments",
			arguments: map[string]any{"deployment": "billing", "namespace": "team-a", "limit": 2, "cursor": "c-2"},
			want: request{
				method: http.MethodGet,
				path:   "/rest/v1/deployments/billing/environments",
				query:  "cursor=c-2&limit=2&namespace=team-a",
			},
		},
		{
			name:      "mandatory fields only",
			tool:      "krci_list_environments",
			arguments: map[string]any{"deployment": "billing"},
			want:      request{method: http.MethodGet, path: "/rest/v1/deployments/billing/environments"},
		},
		{
			name:      "Deployment name with dots of 253 characters",
			tool:      "krci_list_environments",
			arguments: map[string]any{"deployment": "shop.v2-" + strings.Repeat("a", 245)},
			want: request{
				method: http.MethodGet,
				path:   "/rest/v1/deployments/shop.v2-" + strings.Repeat("a", 245) + "/environments",
			},
		},
		{
			name:      "each field",
			tool:      "krci_list_environment_projects",
			arguments: map[string]any{"deployment": "billing", "environment": "qa", "namespace": "team-a"},
			want: request{
				method: http.MethodGet,
				path:   "/rest/v1/deployments/billing/environments/qa/projects",
				query:  "namespace=team-a",
			},
		},
		{
			name:      "mandatory fields only",
			tool:      "krci_list_environment_projects",
			arguments: map[string]any{"deployment": "billing", "environment": "qa"},
			want:      request{method: http.MethodGet, path: "/rest/v1/deployments/billing/environments/qa/projects"},
		},
		{
			name:      "Deployment name with dots of 253 characters",
			tool:      "krci_list_environment_projects",
			arguments: map[string]any{"deployment": "shop.v2-" + strings.Repeat("a", 245), "environment": "qa"},
			want: request{
				method: http.MethodGet,
				path:   "/rest/v1/deployments/shop.v2-" + strings.Repeat("a", 245) + "/environments/qa/projects",
			},
		},
		{
			name:      "Environment name of 253 characters",
			tool:      "krci_list_environment_projects",
			arguments: map[string]any{"deployment": "billing", "environment": strings.Repeat("e", 253)},
			want: request{
				method: http.MethodGet,
				path:   "/rest/v1/deployments/billing/environments/" + strings.Repeat("e", 253) + "/projects",
			},
		},
		{
			name:      "Environment name with URL characters",
			tool:      "krci_list_environment_projects",
			arguments: map[string]any{"deployment": "billing", "environment": "qa/50%?#1"},
			want:      request{method: http.MethodGet, path: "/rest/v1/deployments/billing/environments/qa%2F50%25%3F%231/projects"},
		},
		{
			name:      "each field",
			tool:      "krci_list_branches",
			arguments: map[string]any{"project": "my-app", "namespace": "team-a", "limit": 2, "cursor": "c-2"},
			want: request{
				method: http.MethodGet,
				path:   "/rest/v1/projects/my-app/branches",
				query:  "cursor=c-2&limit=2&namespace=team-a",
			},
		},
		{
			name:      "mandatory fields only",
			tool:      "krci_list_branches",
			arguments: map[string]any{"project": "my-app"},
			want:      request{method: http.MethodGet, path: "/rest/v1/projects/my-app/branches"},
		},
		{
			name:      "each field",
			tool:      "krci_find_branches",
			arguments: map[string]any{"name": "feature/t17972", "namespace": "team-a", "limit": 2, "cursor": "c-2"},
			want: request{
				method: http.MethodGet,
				path:   "/rest/v1/branches",
				query:  "cursor=c-2&limit=2&name=feature%2Ft17972&namespace=team-a",
			},
		},
		{
			name:      "mandatory fields only",
			tool:      "krci_find_branches",
			arguments: map[string]any{"name": "main"},
			want:      request{method: http.MethodGet, path: "/rest/v1/branches", query: "name=main"},
		},
		{
			name:      "Git branch name with URL characters",
			tool:      "krci_find_branches",
			arguments: map[string]any{"name": "fix/50%-off?#1"},
			want:      request{method: http.MethodGet, path: "/rest/v1/branches", query: "name=fix%2F50%25-off%3F%231"},
		},
		{
			name:      "each field",
			tool:      "krci_get_branch",
			arguments: map[string]any{"project": "my-app", "branch": "main", "namespace": "team-a"},
			want:      request{method: http.MethodGet, path: "/rest/v1/projects/my-app/branches/main", query: "namespace=team-a"},
		},
		{
			name:      "mandatory fields only",
			tool:      "krci_get_branch",
			arguments: map[string]any{"project": "my-app", "branch": "main"},
			want:      request{method: http.MethodGet, path: "/rest/v1/projects/my-app/branches/main"},
		},
		{
			name:      "Git branch name with slashes",
			tool:      "krci_get_branch",
			arguments: map[string]any{"project": "my-app", "branch": "release/1.0/hotfix"},
			want:      request{method: http.MethodGet, path: "/rest/v1/projects/my-app/branches/release%2F1.0%2Fhotfix"},
		},
		{
			name:      "Git branch name with URL characters",
			tool:      "krci_get_branch",
			arguments: map[string]any{"project": "my-app", "branch": "fix/50%-off?#1"},
			want:      request{method: http.MethodGet, path: "/rest/v1/projects/my-app/branches/fix%2F50%25-off%3F%231"},
		},
		{
			name:      "Git branch name of dots and a slash",
			tool:      "krci_get_branch",
			arguments: map[string]any{"project": "my-app", "branch": "a/.."},
			want:      request{method: http.MethodGet, path: "/rest/v1/projects/my-app/branches/a%2F.."},
		},
		{
			name:      "Git branch name of 253 characters",
			tool:      "krci_get_branch",
			arguments: map[string]any{"project": "my-app", "branch": strings.Repeat("b", 253)},
			want:      request{method: http.MethodGet, path: "/rest/v1/projects/my-app/branches/" + strings.Repeat("b", 253)},
		},
		{
			name:      "each field",
			tool:      "krci_get_sca",
			arguments: map[string]any{"project": "my-app", "branch": "main"},
			want:      request{method: http.MethodGet, path: "/rest/v1/projects/my-app/branches/main/sca"},
		},
		{
			name:      "Git branch name with slashes",
			tool:      "krci_get_sca",
			arguments: map[string]any{"project": "my-app", "branch": "release/1.0/hotfix"},
			want:      request{method: http.MethodGet, path: "/rest/v1/projects/my-app/branches/release%2F1.0%2Fhotfix/sca"},
		},
		{
			name:      "Git branch name with URL characters",
			tool:      "krci_get_sca",
			arguments: map[string]any{"project": "my-app", "branch": "fix/50%-off?#1"},
			want:      request{method: http.MethodGet, path: "/rest/v1/projects/my-app/branches/fix%2F50%25-off%3F%231/sca"},
		},
		{
			name:      "Project name with dots",
			tool:      "krci_get_sca",
			arguments: map[string]any{"project": "shop.v2-app", "branch": "main"},
			want:      request{method: http.MethodGet, path: "/rest/v1/projects/shop.v2-app/branches/main/sca"},
		},
		{
			name: "each field",
			tool: "krci_list_sca_findings",
			arguments: map[string]any{
				"project": "my-app", "branch": "main", "suppressed": true, "source": "NVD", "severity": "CRITICAL,HIGH",
			},
			want: request{
				method: http.MethodGet,
				path:   "/rest/v1/projects/my-app/branches/main/sca/findings",
				query:  "severity=CRITICAL%2CHIGH&source=NVD&suppressed=true",
			},
		},
		{
			name:      "mandatory fields only",
			tool:      "krci_list_sca_findings",
			arguments: map[string]any{"project": "my-app", "branch": "main"},
			want:      request{method: http.MethodGet, path: "/rest/v1/projects/my-app/branches/main/sca/findings"},
		},
		{
			name:      "suppressed false",
			tool:      "krci_list_sca_findings",
			arguments: map[string]any{"project": "my-app", "branch": "main", "suppressed": false},
			want: request{
				method: http.MethodGet, path: "/rest/v1/projects/my-app/branches/main/sca/findings", query: "suppressed=false",
			},
		},
		{
			name:      "Git branch name with slashes",
			tool:      "krci_list_sca_findings",
			arguments: map[string]any{"project": "my-app", "branch": "release/1.0/hotfix"},
			want:      request{method: http.MethodGet, path: "/rest/v1/projects/my-app/branches/release%2F1.0%2Fhotfix/sca/findings"},
		},
		{
			name: "each field",
			tool: "krci_list_sca_components",
			arguments: map[string]any{
				"project": "my-app", "branch": "main", "pageNumber": 2, "pageSize": 50,
				"onlyOutdated": true, "onlyDirect": true, "severity": "CRITICAL,HIGH",
			},
			want: request{
				method: http.MethodGet,
				path:   "/rest/v1/projects/my-app/branches/main/sca/components",
				query:  "onlyDirect=true&onlyOutdated=true&pageNumber=2&pageSize=50&severity=CRITICAL%2CHIGH",
			},
		},
		{
			name:      "mandatory fields only",
			tool:      "krci_list_sca_components",
			arguments: map[string]any{"project": "my-app", "branch": "main"},
			want:      request{method: http.MethodGet, path: "/rest/v1/projects/my-app/branches/main/sca/components"},
		},
		{
			name:      "onlyOutdated and onlyDirect false",
			tool:      "krci_list_sca_components",
			arguments: map[string]any{"project": "my-app", "branch": "main", "onlyOutdated": false, "onlyDirect": false},
			want: request{
				method: http.MethodGet,
				path:   "/rest/v1/projects/my-app/branches/main/sca/components",
				query:  "onlyDirect=false&onlyOutdated=false",
			},
		},
		{
			name:      "Git branch name with slashes",
			tool:      "krci_list_sca_components",
			arguments: map[string]any{"project": "my-app", "branch": "release/1.0/hotfix"},
			want: request{
				method: http.MethodGet, path: "/rest/v1/projects/my-app/branches/release%2F1.0%2Fhotfix/sca/components",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.tool+" "+tt.name, func(t *testing.T) {
			t.Parallel()

			api, stub := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
			result := callTool(t, connect(t, api.URL, staticSource(t)), tt.tool, tt.arguments)

			if result.IsError {
				t.Fatalf("isError result: %s", text(t, result))
			}

			requests := stub.all()
			if len(requests) != 1 {
				t.Fatalf("%d requests, want 1", len(requests))
			}

			got := requests[0]
			got.body = strings.TrimSpace(got.body)

			want := tt.want
			want.bearer = tokenValue

			if got != want {
				t.Errorf("request = %+v, want %+v", got, want)
			}
		})
	}
}

// The text keeps the field order, the number form and an unknown field of the API response.
// Answers that no fixed file holds.
const failedPipelineRun = `{
  "name": "review-my-app-x7k2p",
  "namespace": "team-a",
  "project": "my-app",
  "branch": "main",
  "changeNumber": "42",
  "commitSha": null,
  "status": "Failed",
  "unknownField": {"a": [1, 2.50, "x"]},
  "failureCause": {"task": "build", "step": "compile", "excerpt": null}
}`

func TestASuccessIsOneTextBlockWithTheResponseAsCompactJSON(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		tool      string
		arguments map[string]any
		response  string
	}{
		{"failed PipelineRun", "krci_get_pipeline_run", map[string]any{"name": "review-my-app-x7k2p"}, failedPipelineRun},
		{"empty list", "krci_list_pipeline_runs", map[string]any{"project": "my-app"},
			`{"items": [], "nextCursor": null, "archive": "unreachable"}`},
		{"log not archived yet", "krci_get_pipeline_run_logs", map[string]any{"name": "r", "task": "build"},
			`{"state": "notReady", "reason": "notArchivedYet", "retryAfterSeconds": 2}`},
		{"log empty", "krci_get_pipeline_run_logs", map[string]any{"name": "r", "task": "build"},
			`{"state": "empty", "totalLines": 0}`},
		{"never-deployed and promoted Projects", "krci_list_environment_projects",
			map[string]any{"deployment": "billing", "environment": "uat"}, `{"items": [
  {"project": "my-app", "deployed": false, "deployedVersion": null, "health": null, "sync": null, "customValues": false,
   "imageDigest": null, "versionSource": null, "latestVersion": null, "stableVersion": null, "operation": null,
   "conditions": [], "ingressUrls": [], "argocdUrl": null, "deployedAt": null},
  {"project": "my-lib", "deployed": true, "deployedVersion": "1.4.0", "health": "Progressing", "sync": "OutOfSync",
   "customValues": true, "imageDigest": null, "versionSource": {"environment": "qa"}, "latestVersion": "1.5.0",
   "stableVersion": "1.4.0", "operation": null, "conditions": [], "ingressUrls": [], "argocdUrl": null, "deployedAt": null}
]}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			api, _ := newStubAPI(t, respondJSON(http.StatusOK, tt.response))
			result := callTool(t, connect(t, api.URL, staticSource(t)), tt.tool, tt.arguments)

			if result.IsError {
				t.Errorf("isError result for a success")
			}

			if result.StructuredContent != nil {
				t.Errorf("structuredContent = %v, want none", result.StructuredContent)
			}

			var compact bytes.Buffer
			if err := json.Compact(&compact, []byte(tt.response)); err != nil {
				t.Fatal(err)
			}

			if got := text(t, result); got != compact.String() {
				t.Errorf("text = %s\nwant %s", got, compact.String())
			}
		})
	}
}

var validCalls = map[string]map[string]any{
	"krci_list_pipeline_runs":        {"project": "my-app"},
	"krci_get_pipeline_run":          {"name": "review-my-app-x7k2p", "waitSeconds": 0},
	"krci_get_pipeline_run_logs":     {"name": "review-my-app-x7k2p", "task": "build"},
	"krci_start_build":               {"project": "my-app", "branch": "main"},
	"krci_create_branch":             {"project": "my-app", "name": "release/1.0"},
	"krci_start_pipeline_run":        {"pipeline": "gitlab-run-autotests"},
	"krci_rerun_pipeline_run":        {"name": "build-my-app-main-lr45c"},
	"krci_stop_pipeline_run":         {"name": "gitlab-run-autotests-run-tscs8"},
	"krci_list_projects":             {},
	"krci_get_project":               {"project": "my-app"},
	"krci_list_deployments":          {},
	"krci_list_environments":         {"deployment": "billing"},
	"krci_list_environment_projects": {"deployment": "billing", "environment": "qa"},
	"krci_start_deploy": {
		"deployment": "billing", "environment": "qa",
		"versions": []any{map[string]any{"project": "my-app", "version": "1.4.0"}},
	},
	"krci_list_branches":       {"project": "my-app"},
	"krci_find_branches":       {"name": "feature/t17972"},
	"krci_get_branch":          {"project": "my-app", "branch": "release/1.0"},
	"krci_get_sca":             {"project": "my-app", "branch": "main"},
	"krci_list_sca_findings":   {"project": "my-app", "branch": "main"},
	"krci_list_sca_components": {"project": "my-app", "branch": "main"},

	"krci_get_sonar_project":      {"projectKey": "my-app", "branch": "main"},
	"krci_get_sonar_quality_gate": {"projectKey": "my-app", "pullRequest": "9"},
	"krci_list_sonar_issues":      {"projectKey": "my-app", "pullRequest": "9"},
}

func TestAnAPIErrorIsAnIsErrorResultWithTheErrorObjectUnchanged(t *testing.T) {
	t.Parallel()

	errorObjects := map[int]string{
		http.StatusUnauthorized: `{"code": "UNAUTHORIZED", "reason": "unauthenticated", "message": "The token is expired. ` +
			`Give the client a new token and call again. The Portal gives a user token with Copy Token. ` +
			`A call with the same token fails."}`,
		http.StatusForbidden: `{"code": "FORBIDDEN", "reason": "permission_denied", "message": "The Caller has no permission ` +
			`to list PipelineRuns in the namespace team-a. A platform administrator gives this permission. ` +
			`A call with the same token fails."}`,
		http.StatusServiceUnavailable: `{"code": "SERVICE_UNAVAILABLE", "reason": "archive_unreachable", "message": "x"}`,
		http.StatusConflict: `{"code": "CONFLICT", "reason": "build_in_progress", "message": "The PipelineRun ` +
			`build-my-app-main-q8w4e in the namespace team-a builds the Branch."}`,
		http.StatusGatewayTimeout: `{"code": "GATEWAY_TIMEOUT", "message": "Gateway Timeout"}`,
	}

	for tool, arguments := range validCalls {
		for status, object := range errorObjects {
			t.Run(fmt.Sprintf("%s %d", tool, status), func(t *testing.T) {
				t.Parallel()

				api, stub := newStubAPI(t, respondJSON(status, `{"error": `+object+`}`))
				result := callTool(t, connect(t, api.URL, staticSource(t)), tool, arguments)

				if !result.IsError {
					t.Errorf("result has no isError")
				}

				var want bytes.Buffer
				if err := json.Compact(&want, []byte(object)); err != nil {
					t.Fatal(err)
				}

				if got := text(t, result); got != want.String() {
					t.Errorf("text = %s\nwant %s", got, want.String())
				}

				if got := len(stub.all()); got != 1 {
					t.Errorf("the API got %d requests, want 1", got)
				}
			})
		}
	}
}

func serverError(t *testing.T, result *mcp.CallToolResult) (code, reason, message string) {
	t.Helper()

	if !result.IsError {
		t.Fatalf("result has no isError: %s", text(t, result))
	}

	var object struct {
		Code    string `json:"code"`
		Reason  string `json:"reason"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal([]byte(text(t, result)), &object); err != nil {
		t.Fatalf("text %q is no error object: %v", text(t, result), err)
	}

	return object.Code, object.Reason, object.Message
}

func TestATokenFileWithNoTokenGivesTokenUnavailableAndNoRequest(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	empty := filepath.Join(dir, "empty")
	if err := os.WriteFile(empty, []byte(" \n"), 0o600); err != nil {
		t.Fatal(err)
	}

	files := map[string]string{"empty file": empty, "missing file": filepath.Join(dir, "missing")}

	for tool, arguments := range validCalls {
		for name, path := range files {
			t.Run(tool+" "+name, func(t *testing.T) {
				t.Parallel()

				api, stub := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
				result := callTool(t, connect(t, api.URL, token.File(path)), tool, arguments)

				code, reason, message := serverError(t, result)
				if code != "" || reason != "token_unavailable" || !strings.Contains(message, "KRCI_TOKEN_FILE") {
					t.Errorf("error = %q %q %q, want token_unavailable with no code, naming KRCI_TOKEN_FILE",
						code, reason, message)
				}

				if got := len(stub.all()); got != 0 {
					t.Errorf("the API got %d requests, want none", got)
				}
			})
		}
	}
}

func TestAnErrorOfTheServerIsAnIsErrorResultWithNoErrorCode(t *testing.T) {
	t.Parallel()

	html := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, "<html>"+tokenValue+"</html>")
	}

	t.Run("api_response_invalid", func(t *testing.T) {
		t.Parallel()

		api, stub := newStubAPI(t, html)
		code, reason, message := serverError(t, callTool(t, connect(t, api.URL, staticSource(t)),
			"krci_start_build", validCalls["krci_start_build"]))

		if code != "" || reason != "api_response_invalid" || !strings.Contains(message, "HTTP 502") {
			t.Errorf("error = %q %q %q, want api_response_invalid with no code and the status", code, reason, message)
		}

		if got := len(stub.all()); got != 1 {
			t.Errorf("the API got %d requests, want 1", got)
		}
	})

	t.Run("api_unreachable", func(t *testing.T) {
		t.Parallel()

		api, _ := newStubAPI(t, html)
		address := api.URL
		api.Close()

		code, reason, _ := serverError(t, callTool(t, connect(t, address, staticSource(t)),
			"krci_get_pipeline_run", validCalls["krci_get_pipeline_run"]))

		if code != "" || reason != "api_unreachable" {
			t.Errorf("error = %q %q, want api_unreachable with no code", code, reason)
		}
	})
}

func ownVersion(t *testing.T) (major, minor, patch int) {
	t.Helper()

	own := krciapi.ContractVersion()
	parts := strings.Split(own, ".")

	if len(parts) != 3 {
		t.Fatalf("contract version %q: want major.minor.patch", own)
	}

	numbers := make([]int, len(parts))

	for i, part := range parts {
		number, err := strconv.Atoi(part)
		if err != nil {
			t.Fatalf("contract version %q: %v", own, err)
		}

		numbers[i] = number
	}

	if numbers[0] < 1 {
		t.Fatalf("contract version %q: want a major version of 1 or more", own)
	}

	return numbers[0], numbers[1], numbers[2]
}

func TestAToolCallToAnAPIOfAnotherMajorOrAnOlderMinorVersionIsTheVersionErrorWithNoRequest(t *testing.T) {
	t.Parallel()

	own := krciapi.ContractVersion()
	major, minor, patch := ownVersion(t)

	type portal struct {
		config  http.HandlerFunc
		version string
		action  string
	}

	portals := map[string]portal{
		"older major version": {
			config:  respondConfig(t, fmt.Sprintf("%d.4.0", major-1)),
			version: fmt.Sprintf("%d.4.0", major-1),
			action:  "Update the KubeRocketCI Portal",
		},
		"contract version 2.6.0": {
			config:  respondConfig(t, "2.6.0"),
			version: "2.6.0",
			action:  "Update the KubeRocketCI Portal",
		},
		"no contract version": {
			config: respondJSON(http.StatusOK,
				`{"clusterName":"main","defaultNamespace":"team-a","sonarWebUrl":"","dependencyTrackWebUrl":""}`),
			action: "Update the KubeRocketCI Portal",
		},
	}

	if minor > 0 {
		older := fmt.Sprintf("%d.%d.%d", major, minor-1, patch+1)
		portals["older minor version"] = portal{
			config:  respondConfig(t, older),
			version: older,
			action:  "Update the KubeRocketCI Portal.",
		}
	}

	for name, p := range portals {
		for tool, arguments := range validCalls {
			t.Run(name+" "+tool, func(t *testing.T) {
				t.Parallel()

				api, stub := newPortalStub(t, p.config, respondJSON(http.StatusOK, `{}`))
				code, reason, message := serverError(t, callTool(t, connect(t, api.URL, staticSource(t)), tool, arguments))

				if code != "" || reason != "api_version_mismatch" || !strings.Contains(message, own) ||
					!strings.Contains(message, p.version) || !strings.Contains(message, p.action) {
					t.Errorf("error = %q %q %q, want api_version_mismatch with no code, naming the contract version %s, "+
						"the version %q of the API and the action %q", code, reason, message, own, p.version, p.action)
				}

				if got := len(stub.all()); got != 0 {
					t.Errorf("the API got %d requests, want none", got)
				}
			})
		}
	}
}

func TestAToolCallToAnAPIOfTheSameMajorAndTheSameOrANewerMinorVersionGetsTheRequest(t *testing.T) {
	t.Parallel()

	major, minor, patch := ownVersion(t)

	versions := map[string]string{
		"same minor, patch 0":     fmt.Sprintf("%d.%d.0", major, minor),
		"same minor, newer patch": fmt.Sprintf("%d.%d.%d", major, minor, patch+1),
		"newer minor":             fmt.Sprintf("%d.%d.3", major, minor+1),
	}

	for name, version := range versions {
		for tool, arguments := range validCalls {
			t.Run(name+" "+tool, func(t *testing.T) {
				t.Parallel()

				api, stub := newPortalStub(t, respondConfig(t, version), respondJSON(http.StatusOK, `{}`))
				result := callTool(t, connect(t, api.URL, staticSource(t)), tool, arguments)

				if result.IsError {
					t.Fatalf("isError result for an API of contract version %s: %s", version, text(t, result))
				}

				if got := len(stub.all()); got != 1 {
					t.Errorf("the API got %d requests, want 1", got)
				}
			})
		}
	}
}

func TestNoToolResultHoldsTheToken(t *testing.T) {
	t.Parallel()

	responses := map[string]http.HandlerFunc{
		"success":   respondJSON(http.StatusOK, `{"items": []}`),
		"API error": respondJSON(http.StatusUnauthorized, `{"error": {"code": "UNAUTHORIZED", "message": "Unauthorized"}}`),
		"no API response": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, tokenValue)
		},
	}

	for name, respond := range responses {
		for tool, arguments := range validCalls {
			t.Run(name+" "+tool, func(t *testing.T) {
				t.Parallel()

				api, _ := newStubAPI(t, respond)
				result := callTool(t, connect(t, api.URL, staticSource(t)), tool, arguments)

				if strings.Contains(text(t, result), tokenValue) {
					t.Errorf("the result holds the token: %s", text(t, result))
				}
			})
		}
	}
}

func TestInputThatFailsTheInputSchemaIsAnIsErrorResultWithNoRequest(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		tool      string
		arguments map[string]any
	}{
		{"no name", "krci_get_pipeline_run", map[string]any{}},
		{"null namespace", "krci_get_pipeline_run", map[string]any{"name": "review-my-app-x7k2p", "namespace": nil}},
		{"a view that is no view", "krci_get_pipeline_run", map[string]any{"name": "review-my-app-x7k2p", "view": "summary"}},
		{"a view in upper case", "krci_get_pipeline_run", map[string]any{"name": "review-my-app-x7k2p", "view": "FULL"}},
		{"null view", "krci_get_pipeline_run", map[string]any{"name": "review-my-app-x7k2p", "view": nil}},
		{"a wait over 3600 seconds", "krci_get_pipeline_run", map[string]any{"name": "review-my-app-x7k2p", "waitSeconds": 3601}},
		{"a negative wait", "krci_get_pipeline_run", map[string]any{"name": "review-my-app-x7k2p", "waitSeconds": -1}},
		{"a wait that is no integer", "krci_get_pipeline_run", map[string]any{"name": "review-my-app-x7k2p", "waitSeconds": 1.5}},
		{"a wait as text", "krci_get_pipeline_run", map[string]any{"name": "review-my-app-x7k2p", "waitSeconds": "30"}},
		{"null wait", "krci_get_pipeline_run", map[string]any{"name": "review-my-app-x7k2p", "waitSeconds": nil}},
		{"no task", "krci_get_pipeline_run_logs", map[string]any{"name": "review-my-app-x7k2p"}},
		{"no project", "krci_start_build", map[string]any{"branch": "main"}},
		{"no branch", "krci_start_build", map[string]any{"project": "my-app"}},
		{"null branch", "krci_start_build", map[string]any{"project": "my-app", "branch": nil}},
		{"field not in the tool", "krci_start_build", map[string]any{"project": "my-app", "branch": "main", "dryRun": true}},
		{"Branch create with no name", "krci_create_branch", map[string]any{"project": "my-app"}},
		{"Branch create with no project", "krci_create_branch", map[string]any{"name": "feature/login"}},
		{"Branch create with a null name", "krci_create_branch", map[string]any{"project": "my-app", "name": nil}},
		{"Branch create with a name as a number", "krci_create_branch", map[string]any{"project": "my-app", "name": 1}},
		{"Branch create with a null fromCommit", "krci_create_branch",
			map[string]any{"project": "my-app", "name": "feature/login", "fromCommit": nil}},
		{"Branch create with a release", "krci_create_branch",
			map[string]any{"project": "my-app", "name": "feature/login", "release": true}},
		{"Branch create with a Security pipeline", "krci_create_branch",
			map[string]any{"project": "my-app", "name": "feature/login", "securityPipeline": "gitlab-security"}},
		{"Branch create with a version", "krci_create_branch",
			map[string]any{"project": "my-app", "name": "feature/login", "version": "0.1.0-SNAPSHOT"}},
		{"no pipeline", "krci_start_pipeline_run", map[string]any{"params": map[string]any{"makefile-target": "smoke"}}},
		{"dryRun", "krci_start_pipeline_run", map[string]any{"pipeline": "gitlab-run-autotests", "dryRun": true}},
		{"labels", "krci_start_pipeline_run",
			map[string]any{"pipeline": "gitlab-run-autotests", "labels": map[string]any{"team": "a"}}},
		{"param value as a number", "krci_start_pipeline_run",
			map[string]any{"pipeline": "gitlab-run-autotests", "params": map[string]any{"retries": 2}}},
		{"Rerun with no name", "krci_rerun_pipeline_run", map[string]any{"namespace": "team-a"}},
		{"Rerun with a null name", "krci_rerun_pipeline_run", map[string]any{"name": nil}},
		{"Rerun with a null dryRun", "krci_rerun_pipeline_run",
			map[string]any{"name": "build-my-app-main-lr45c", "dryRun": nil}},
		{"Rerun with a dryRun as text", "krci_rerun_pipeline_run",
			map[string]any{"name": "build-my-app-main-lr45c", "dryRun": "true"}},
		{"Rerun with labels", "krci_rerun_pipeline_run",
			map[string]any{"name": "build-my-app-main-lr45c", "labels": map[string]any{"team": "a"}}},
		{"Rerun with a param value as a number", "krci_rerun_pipeline_run",
			map[string]any{"name": "build-my-app-main-lr45c", "params": map[string]any{"retries": 2}}},
		{"no name", "krci_stop_pipeline_run", map[string]any{"namespace": "team-a"}},
		{"a list of runs", "krci_stop_pipeline_run",
			map[string]any{"runs": []any{map[string]any{"name": "gitlab-run-autotests-run-tscs8"}}}},
		{"dryRun", "krci_stop_pipeline_run", map[string]any{"name": "gitlab-run-autotests-run-tscs8", "dryRun": true}},
		{"state", "krci_stop_pipeline_run", map[string]any{"name": "gitlab-run-autotests-run-tscs8", "state": "stopped"}},
		{"status not in the list", "krci_list_pipeline_runs", map[string]any{"status": "Broken"}},
		{"limit as text", "krci_list_pipeline_runs", map[string]any{"limit": "5"}},
		{"Project type not in the list", "krci_list_projects", map[string]any{"type": "service"}},
		{"Project list limit as text", "krci_list_projects", map[string]any{"limit": "2"}},
		{"Project list with a project", "krci_list_projects", map[string]any{"project": "my-app"}},
		{"no project", "krci_get_project", map[string]any{"namespace": "team-a"}},
		{"null project", "krci_get_project", map[string]any{"project": nil}},
		{"Deployment list limit as text", "krci_list_deployments", map[string]any{"limit": "2"}},
		{"Deployment list with a deployment", "krci_list_deployments", map[string]any{"deployment": "billing"}},
		{"no deployment", "krci_list_environments", map[string]any{"namespace": "team-a"}},
		{"null deployment", "krci_list_environments", map[string]any{"deployment": nil}},
		{"Environment list with an environment", "krci_list_environments",
			map[string]any{"deployment": "billing", "environment": "qa"}},
		{"Branch list with no project", "krci_list_branches", map[string]any{"namespace": "team-a"}},
		{"Branch list limit as text", "krci_list_branches", map[string]any{"project": "my-app", "limit": "2"}},
		{"Branch list with a search", "krci_list_branches", map[string]any{"project": "my-app", "search": "main"}},
		{"Branch find with no name", "krci_find_branches", map[string]any{"namespace": "team-a"}},
		{"Branch find with a null name", "krci_find_branches", map[string]any{"name": nil}},
		{"Branch find with a name as a number", "krci_find_branches", map[string]any{"name": 1}},
		{"Branch find limit as text", "krci_find_branches", map[string]any{"name": "main", "limit": "2"}},
		{"Branch find with a project", "krci_find_branches", map[string]any{"name": "main", "project": "my-app"}},
		{"Branch find with a view", "krci_find_branches", map[string]any{"name": "main", "view": "full"}},
		{"Branch read with no branch", "krci_get_branch", map[string]any{"project": "my-app"}},
		{"Branch read with no project", "krci_get_branch", map[string]any{"branch": "main"}},
		{"null branch", "krci_get_branch", map[string]any{"project": "my-app", "branch": nil}},
		{"branch as a number", "krci_get_branch", map[string]any{"project": "my-app", "branch": 1}},
		{"SCA read with no branch", "krci_get_sca", map[string]any{"project": "my-app"}},
		{"SCA read with no project", "krci_get_sca", map[string]any{"branch": "main"}},
		{"SCA read with a null branch", "krci_get_sca", map[string]any{"project": "my-app", "branch": nil}},
		{"SCA read with a branch as a number", "krci_get_sca", map[string]any{"project": "my-app", "branch": 1}},
		{"SCA read with a namespace", "krci_get_sca", map[string]any{"project": "my-app", "branch": "main", "namespace": "team-a"}},
		{"SCA findings with no branch", "krci_list_sca_findings", map[string]any{"project": "my-app"}},
		{"SCA findings with no project", "krci_list_sca_findings", map[string]any{"branch": "main"}},
		{"SCA findings with a null branch", "krci_list_sca_findings", map[string]any{"project": "my-app", "branch": nil}},
		{"SCA findings with a namespace", "krci_list_sca_findings",
			map[string]any{"project": "my-app", "branch": "main", "namespace": "team-a"}},
		{"SCA findings suppressed as text", "krci_list_sca_findings",
			map[string]any{"project": "my-app", "branch": "main", "suppressed": "true"}},
		{"SCA findings severity as a list", "krci_list_sca_findings",
			map[string]any{"project": "my-app", "branch": "main", "severity": []any{"CRITICAL"}}},
		{"SCA findings with a field of the components", "krci_list_sca_findings",
			map[string]any{"project": "my-app", "branch": "main", "onlyDirect": true}},
		{"SCA components with no branch", "krci_list_sca_components", map[string]any{"project": "my-app"}},
		{"SCA components with no project", "krci_list_sca_components", map[string]any{"branch": "main"}},
		{"SCA components with a namespace", "krci_list_sca_components",
			map[string]any{"project": "my-app", "branch": "main", "namespace": "team-a"}},
		{"SCA components page number as text", "krci_list_sca_components",
			map[string]any{"project": "my-app", "branch": "main", "pageNumber": "2"}},
		{"SCA components page size as text", "krci_list_sca_components",
			map[string]any{"project": "my-app", "branch": "main", "pageSize": "2"}},
		{"SCA components onlyOutdated as text", "krci_list_sca_components",
			map[string]any{"project": "my-app", "branch": "main", "onlyOutdated": "true"}},
		{"SCA components onlyDirect as text", "krci_list_sca_components",
			map[string]any{"project": "my-app", "branch": "main", "onlyDirect": "false"}},
		{"SCA components with a field of the findings", "krci_list_sca_components",
			map[string]any{"project": "my-app", "branch": "main", "suppressed": true}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			api, stub := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
			result := callTool(t, connect(t, api.URL, staticSource(t)), tt.tool, tt.arguments)

			if !result.IsError {
				t.Errorf("result has no isError: %s", text(t, result))
			}

			if got := len(stub.all()); got != 0 {
				t.Errorf("the API got %d requests, want none", got)
			}
		})
	}
}

func TestANameThatBreaksTheNameRuleIsAnIsErrorResultThatNamesTheField(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		field     string
		arguments map[string]any
	}{
		{"deployment with a dot", "deployment", map[string]any{"deployment": "demo.v2"}},
		{"deployment with uppercase", "deployment", map[string]any{"deployment": "Shop"}},
		{"deployment of 64 characters", "deployment", map[string]any{"deployment": strings.Repeat("a", 64)}},
		{"empty deployment", "deployment", map[string]any{"deployment": ""}},
		{"environment with a dot", "environment", map[string]any{"deployment": "shop", "environment": "qa.1"}},
		{"environment with an underscore", "environment", map[string]any{"deployment": "shop", "environment": "qa_1"}},
		{"environment that ends with a dash", "environment", map[string]any{"deployment": "shop", "environment": "qa-"}},
		{"environment of 64 characters", "environment",
			map[string]any{"deployment": "shop", "environment": strings.Repeat("a", 64)}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			api, stub := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
			result := callTool(t, connect(t, api.URL, staticSource(t)), "krci_list_pipeline_runs", tt.arguments)

			if !result.IsError {
				t.Errorf("result has no isError: %s", text(t, result))
			}

			if got := text(t, result); !strings.Contains(got, "/properties/"+tt.field) {
				t.Errorf("result %q does not name the field %s", got, tt.field)
			}

			if got := len(stub.all()); got != 0 {
				t.Errorf("the API got %d requests, want none", got)
			}
		})
	}
}

func TestAPipelineRunProjectOrPipelineNameThatBreaksItsRuleIsAnIsErrorResultWithNoRequest(t *testing.T) {
	t.Parallel()

	names := map[string]string{
		"empty":                     "",
		"one dot":                   ".",
		"two dots":                  "..",
		"254 characters":            strings.Repeat("a", 254),
		"uppercase":                 "My-App",
		"slash":                     "a/b",
		"empty label":               "a..b",
		"leading dot":               ".a",
		"trailing dot":              "a.",
		"leading dash":              "-a",
		"label that ends in a dash": "a-.b",
		"question mark":             "a?b",
		"encoded dots":              "%2e%2e",
	}

	fields := []struct {
		tool, field string
		arguments   map[string]any
		extra       map[string]string
	}{
		{"krci_get_pipeline_run", "name", map[string]any{}, nil},
		{"krci_get_pipeline_run_logs", "name", map[string]any{"task": "build"}, nil},
		{"krci_stop_pipeline_run", "name", map[string]any{}, nil},
		{"krci_rerun_pipeline_run", "name", map[string]any{}, nil},
		{"krci_start_build", "project", map[string]any{"branch": "main"}, nil},
		{"krci_start_pipeline_run", "pipeline", map[string]any{}, map[string]string{"dot": "gitlab.run-autotests"}},
	}

	for _, f := range fields {
		for name, value := range mergedNames(names, f.extra) {
			t.Run(f.tool+" "+f.field+" "+name, func(t *testing.T) {
				t.Parallel()

				arguments := maps.Clone(f.arguments)
				arguments[f.field] = value

				api, stub := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
				result := callTool(t, connect(t, api.URL, staticSource(t)), f.tool, arguments)

				if !result.IsError {
					t.Errorf("result has no isError: %s", text(t, result))
				}

				if got := text(t, result); !strings.Contains(got, "/properties/"+f.field) {
					t.Errorf("result %q does not name the field %s", got, f.field)
				}

				if got := len(stub.all()); got != 0 {
					t.Errorf("the API got %d requests, want none", got)
				}
			})
		}
	}
}

func mergedNames(names, extra map[string]string) map[string]string {
	merged := maps.Clone(names)
	maps.Copy(merged, extra)

	return merged
}

func TestAStartBuildCallThatEndsBeforeTheAnswerCausesOneRequest(t *testing.T) {
	t.Parallel()

	served := make(chan struct{})
	api, stub := newStubAPI(t, func(_ http.ResponseWriter, req *http.Request) {
		<-req.Context().Done()
		close(served)
	})

	session := connect(t, api.URL, staticSource(t))

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()

	if _, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "krci_start_build", Arguments: validCalls["krci_start_build"],
	}); err == nil {
		t.Fatal("call returned before the API answered")
	}

	<-served

	// Waits for any request that the ended call still sends.
	listTools(t, session)

	if got := len(stub.all()); got != 1 {
		t.Errorf("the API got %d requests, want 1", got)
	}
}

func equalJSON(t *testing.T, a, b any) bool {
	t.Helper()

	rawA, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}

	rawB, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}

	return string(rawA) == string(rawB)
}
