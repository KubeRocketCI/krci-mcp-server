// Package mcpserver builds the MCP server of KubeRocketCI.
package mcpserver

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/KubeRocketCI/krci-mcp-server/internal/krciapi"
)

const name = "krci-mcp-server"

func New(version string, _ *krciapi.Client) *mcp.Server {
	return mcp.NewServer(&mcp.Implementation{
		Name:    name,
		Title:   "KubeRocketCI",
		Version: version,
	}, nil)
}
