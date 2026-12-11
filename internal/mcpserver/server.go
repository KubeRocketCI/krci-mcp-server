// Package mcpserver builds the MCP server of KubeRocketCI.
package mcpserver

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/KubeRocketCI/krci-mcp-server/internal/krciapi"
)

const name = "krci-mcp-server"

func New(version string, client *krciapi.Client) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    name,
		Title:   "KubeRocketCI",
		Version: version,
	}, nil)

	for _, set := range toolsets {
		for _, t := range set.tools {
			t.add(server, client)
		}
	}

	return server
}
