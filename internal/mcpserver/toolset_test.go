package mcpserver

import (
	"slices"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/KubeRocketCI/krci-mcp-server/internal/krciapi"
	"github.com/KubeRocketCI/krci-mcp-server/internal/token"
)

func TestEachToolsetHasItsTools(t *testing.T) {
	t.Parallel()

	want := map[string][]string{
		"deployments": {"krci_list_deployments", "krci_list_environment_projects", "krci_list_environments", "krci_start_deploy"},
		"pipeline_runs": {
			"krci_get_pipeline_run", "krci_get_pipeline_run_logs", "krci_list_pipeline_runs",
			"krci_rerun_pipeline_run", "krci_start_pipeline_run", "krci_stop_pipeline_run",
		},
		"projects": {
			"krci_create_branch", "krci_find_branches", "krci_get_branch", "krci_get_project", "krci_list_branches",
			"krci_list_projects", "krci_start_build",
		},
		"sca":   {"krci_get_sca", "krci_list_sca_components", "krci_list_sca_findings"},
		"sonar": {"krci_get_sonar_project", "krci_get_sonar_quality_gate", "krci_list_sonar_issues"},
	}

	source, err := token.Static("toolset-test-token")
	if err != nil {
		t.Fatal(err)
	}

	client, err := krciapi.New("https://krci.example.com", source)
	if err != nil {
		t.Fatal(err)
	}

	got := map[string][]string{}

	for _, set := range toolsets {
		server := mcp.NewServer(&mcp.Implementation{Name: "toolset-test"}, nil)
		for _, tool := range set.tools {
			tool.add(server, toolEnv{client: client, timing: defaultTiming})
		}

		got[set.name] = toolNames(t, server)
	}

	if !equalSets(got, want) {
		t.Errorf("toolsets = %v, want %v", got, want)
	}
}

func toolNames(t *testing.T, server *mcp.Server) []string {
	t.Helper()

	serverTransport, clientTransport := mcp.NewInMemoryTransports()

	serverSession, err := server.Connect(t.Context(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()

	session, err := mcp.NewClient(&mcp.Implementation{Name: "test-host"}, nil).Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	result, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}

	names := make([]string, 0, len(result.Tools))
	for _, tool := range result.Tools {
		names = append(names, tool.Name)
	}

	slices.Sort(names)

	return names
}

func equalSets(a, b map[string][]string) bool {
	if len(a) != len(b) {
		return false
	}

	for name, tools := range a {
		if !slices.Equal(tools, b[name]) {
			return false
		}
	}

	return true
}
