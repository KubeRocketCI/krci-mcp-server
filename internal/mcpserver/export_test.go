package mcpserver

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/KubeRocketCI/krci-mcp-server/internal/krciapi"
)

type (
	Clock  = clock
	Timing = timing
)

func NewWithTiming(version string, client *krciapi.Client, t Timing) *mcp.Server {
	return newServer(version, client, t)
}
