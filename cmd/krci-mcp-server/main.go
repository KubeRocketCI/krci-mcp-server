// Command krci-mcp-server is the MCP server of KubeRocketCI. It serves one MCP host over stdio.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/KubeRocketCI/krci-mcp-server/internal/config"
	"github.com/KubeRocketCI/krci-mcp-server/internal/mcpserver"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

// stdout carries the MCP protocol: diagnostics go to stderr.
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "krci-mcp-server:", err)
		os.Exit(1)
	}
}

func run() error {
	client, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}

	server := mcpserver.New(version, client)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// A closed stdin and a signal are normal ends of the process.
	err = server.Run(ctx, &mcp.StdioTransport{})
	if err == nil || ctx.Err() != nil || errors.Is(err, mcp.ErrConnectionClosed) {
		return nil
	}

	return err
}
