// Command krci-mcp-server is the MCP server of KubeRocketCI. It serves one MCP host over stdio.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/KubeRocketCI/krci-mcp-server/internal/config"
	"github.com/KubeRocketCI/krci-mcp-server/internal/krciapi"
	"github.com/KubeRocketCI/krci-mcp-server/internal/mcpserver"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `Usage: krci-mcp-server [--version]

Serves one MCP host over stdio.

  --version   print the server version and the KubeRocketCI API contract version, then exit

Environment: KRCI_API_URL, and one of KRCI_TOKEN and KRCI_TOKEN_FILE.
`

// stdout carries the MCP protocol: diagnostics, the version and the usage go to stderr.
func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "krci-mcp-server:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	flags := flag.NewFlagSet("krci-mcp-server", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	showVersion := flags.Bool("version", false, "")

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err = fmt.Fprint(os.Stderr, usage)
			return err
		}

		return err
	}

	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}

	info, _ := debug.ReadBuildInfo()
	release := serverVersion(version, info)

	if *showVersion {
		_, err := fmt.Fprintf(os.Stderr, "krci-mcp-server %s\nKubeRocketCI API contract %s\n",
			release, krciapi.ContractVersion())
		return err
	}

	client, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}

	server := mcpserver.New(release, client)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// A closed stdin and a signal are normal ends of the process.
	err = server.Run(ctx, &mcp.StdioTransport{})
	if err == nil || ctx.Err() != nil || errors.Is(err, mcp.ErrConnectionClosed) {
		return nil
	}

	return err
}

// The module version is the tag of go install, or the pseudo-version that go build stamps in a Git checkout.
func serverVersion(stamped string, info *debug.BuildInfo) string {
	if stamped != "dev" || info == nil {
		return stamped
	}

	if module := info.Main.Version; module != "" && module != "(devel)" {
		return module
	}

	return stamped
}
