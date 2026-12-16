package main_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const tokenValue = "process-test-token-3f9c1a"

const closedPortAddress = "http://127.0.0.1:1"

var binary string

func TestMain(m *testing.M) {
	os.Exit(runTests(m))
}

func runTests(m *testing.M) int {
	dir, err := os.MkdirTemp("", "krci-mcp-server-test")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(dir)

	binary = filepath.Join(dir, "krci-mcp-server")

	build := exec.Command("go", "build", "-o", binary, ".")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build the server: %v\n%s", err, out)
		return 1
	}

	return m.Run()
}

func serverCommand(t *testing.T, env ...string) *exec.Cmd {
	t.Helper()

	return commandOf(t, binary, nil, env...)
}

func commandOf(t *testing.T, path string, args []string, env ...string) *exec.Cmd {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), path, args...)
	// No variable of the shell reaches the process: a nil Env inherits it.
	cmd.Env = append([]string{}, env...)
	cmd.WaitDelay = 5 * time.Second

	return cmd
}

func contractVersionOfTheCopy(t *testing.T) string {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join("..", "..", "internal", "krciapi", "openapi", "spec.json"))
	if err != nil {
		t.Fatal(err)
	}

	var spec struct {
		Info struct {
			Version string `json:"version"`
		} `json:"info"`
	}
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}

	if spec.Info.Version == "" {
		t.Fatal("the contract copy has no info.version")
	}

	return spec.Info.Version
}

func TestVersionPrintsTheServerVersionAndTheContractVersionWithNoEnvironment(t *testing.T) {
	t.Parallel()

	const serverVersion = "v9.8.7-test"

	stamped := filepath.Join(t.TempDir(), "krci-mcp-server")

	build := exec.CommandContext(t.Context(), "go", "build", "-ldflags", "-X main.version="+serverVersion, "-o", stamped, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build the server: %v\n%s", err, out)
	}

	var stdout, stderr bytes.Buffer

	cmd := commandOf(t, stamped, []string{"--version"})
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		t.Fatalf("exit = %v, want exit code 0\nstderr: %s", err, stderr.String())
	}

	want := "krci-mcp-server " + serverVersion + "\nKubeRocketCI API contract " + contractVersionOfTheCopy(t) + "\n"
	if got := stderr.String(); got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}

	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want no output: stdout carries only the MCP protocol", stdout.String())
	}
}

func TestVersionStartsNoTransport(t *testing.T) {
	t.Parallel()

	for _, flag := range []string{"--version", "-version"} {
		t.Run(flag, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer

			cmd := commandOf(t, binary, []string{flag}, "KRCI_API_URL="+closedPortAddress, "KRCI_TOKEN="+tokenValue)
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr

			// An open stdin keeps a started stdio transport running until the test context ends.
			stdin, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer stdin.Close()

			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}

			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()

			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("exit = %v, want exit code 0\nstderr: %s", err, stderr.String())
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the process runs on with an open stdin: a transport started")
			}

			if !strings.HasPrefix(stderr.String(), "krci-mcp-server ") {
				t.Errorf("stderr = %q, want the version lines", stderr.String())
			}

			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want no output", stdout.String())
			}
		})
	}
}

func TestHelpPrintsTheUsageWithNoEnvironment(t *testing.T) {
	t.Parallel()

	for _, flag := range []string{"--help", "-h"} {
		t.Run(flag, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer

			cmd := commandOf(t, binary, []string{flag})
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr

			if err := cmd.Run(); err != nil {
				t.Fatalf("exit = %v, want exit code 0\nstderr: %s", err, stderr.String())
			}

			for _, want := range []string{"--version", "KRCI_API_URL", "KRCI_TOKEN_FILE"} {
				if !strings.Contains(stderr.String(), want) {
					t.Errorf("stderr = %q, want it to contain %q", stderr.String(), want)
				}
			}

			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want no output", stdout.String())
			}
		})
	}
}

func TestAnUnknownArgumentStopsTheStart(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		args       []string
		wantStderr string
	}{
		{name: "unknown flag", args: []string{"--stdio"}, wantStderr: "-stdio"},
		{name: "argument", args: []string{"serve"}, wantStderr: "serve"},
		{name: "argument after version", args: []string{"--version", "serve"}, wantStderr: "serve"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer

			cmd := commandOf(t, binary, tt.args, "KRCI_API_URL="+closedPortAddress, "KRCI_TOKEN="+tokenValue)
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr

			err := cmd.Run()

			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() <= 0 {
				t.Fatalf("exit = %v, want an exit code that is not zero", err)
			}

			got := stderr.String()
			if strings.Count(got, "\n") != 1 || !strings.Contains(got, tt.wantStderr) {
				t.Errorf("stderr = %q, want one line that contains %q", got, tt.wantStderr)
			}

			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want no output", stdout.String())
			}
		})
	}
}

func TestStartStopsOnAConfigurationThatCanNeverWork(t *testing.T) {
	t.Parallel()

	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte(tokenValue), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name       string
		env        []string
		wantStderr string
	}{
		{
			name:       "no address",
			env:        []string{"KRCI_TOKEN=" + tokenValue},
			wantStderr: "KRCI_API_URL",
		},
		{
			name:       "empty address",
			env:        []string{"KRCI_API_URL=", "KRCI_TOKEN=" + tokenValue},
			wantStderr: "KRCI_API_URL",
		},
		{
			name:       "no token source",
			env:        []string{"KRCI_API_URL=https://krci.example.com"},
			wantStderr: "KRCI_TOKEN_FILE",
		},
		{
			name: "two token sources",
			env: []string{
				"KRCI_API_URL=https://krci.example.com",
				"KRCI_TOKEN=" + tokenValue,
				"KRCI_TOKEN_FILE=" + tokenFile,
			},
			wantStderr: "KRCI_TOKEN_FILE",
		},
		{
			name:       "token with a control character",
			env:        []string{"KRCI_API_URL=https://krci.example.com", "KRCI_TOKEN=first-half\nsecond-half"},
			wantStderr: "KRCI_TOKEN",
		},
		{
			name:       "http address that is not loopback",
			env:        []string{"KRCI_API_URL=http://krci.example.com", "KRCI_TOKEN=" + tokenValue},
			wantStderr: "https",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer

			cmd := serverCommand(t, tt.env...)
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr

			err := cmd.Run()

			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() <= 0 {
				t.Fatalf("exit = %v, want an exit code that is not zero", err)
			}

			got := stderr.String()
			if strings.Count(got, "\n") != 1 || !strings.HasSuffix(got, "\n") {
				t.Errorf("stderr = %q, want one line", got)
			}

			if !strings.Contains(got, tt.wantStderr) {
				t.Errorf("stderr = %q, want it to contain %q", got, tt.wantStderr)
			}

			if strings.Contains(got, tokenValue) {
				t.Errorf("stderr contains the token: %q", got)
			}

			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want no output", stdout.String())
			}
		})
	}
}

func TestStartsWithAFaultThatACallCanReport(t *testing.T) {
	t.Parallel()

	missingTokenFile := filepath.Join(t.TempDir(), "not-written-yet")

	tests := []struct {
		name string
		env  []string
	}{
		{
			name: "API that does not answer",
			env:  []string{"KRCI_API_URL=" + closedPortAddress, "KRCI_TOKEN=" + tokenValue},
		},
		{
			name: "token that the API cannot accept",
			env:  []string{"KRCI_API_URL=" + closedPortAddress, "KRCI_TOKEN=expired.or.not-a-token"},
		},
		{
			name: "token file that does not exist yet",
			env:  []string{"KRCI_API_URL=" + closedPortAddress, "KRCI_TOKEN_FILE=" + missingTokenFile},
		},
		{
			name: "https address of a host that does not exist",
			env:  []string{"KRCI_API_URL=https://krci.invalid", "KRCI_TOKEN=" + tokenValue},
		},
		{
			name: "http address of localhost",
			env:  []string{"KRCI_API_URL=http://localhost:1/", "KRCI_TOKEN=" + tokenValue},
		},
		{
			name: "http address of the IPv6 loopback",
			env:  []string{"KRCI_API_URL=http://[::1]:1", "KRCI_TOKEN=" + tokenValue},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var stderr bytes.Buffer

			cmd := serverCommand(t, tt.env...)
			cmd.Stderr = &stderr

			client := mcp.NewClient(&mcp.Implementation{Name: "test-host", Version: "1"}, nil)

			session, err := client.Connect(t.Context(), &mcp.CommandTransport{Command: cmd}, nil)
			if err != nil {
				t.Fatalf("connect: %v\nstderr: %s", err, stderr.String())
			}

			tools, err := session.ListTools(t.Context(), nil)
			if err != nil {
				t.Fatalf("tools/list: %v", err)
			}

			if len(tools.Tools) == 0 {
				t.Error("tools/list gives no tool")
			}

			if err := session.Close(); err != nil {
				t.Errorf("close: %v", err)
			}

			if strings.Contains(stderr.String(), tokenValue) {
				t.Errorf("stderr contains the token: %q", stderr.String())
			}
		})
	}
}

func TestAHostOnRevision20260728Connects(t *testing.T) {
	t.Parallel()

	const revision = "2026-07-28"

	cmd := serverCommand(t, "KRCI_API_URL="+closedPortAddress, "KRCI_TOKEN="+tokenValue)
	client := mcp.NewClient(&mcp.Implementation{Name: "test-host", Version: "1"}, nil)

	// The SDK client falls back to initialize when server/discover fails (go-sdk v1.9.1,
	// mcp/client.go:320-380): only the revision of the result shows which flow ran.
	session, err := client.Connect(
		t.Context(),
		&mcp.CommandTransport{Command: cmd},
		&mcp.ClientSessionOptions{ProtocolVersion: revision},
	)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer session.Close()

	result := session.InitializeResult()
	if result.ProtocolVersion != revision {
		t.Errorf("protocol revision = %q, want %q", result.ProtocolVersion, revision)
	}

	if result.ServerInfo == nil || result.ServerInfo.Name != "krci-mcp-server" {
		t.Errorf("server info = %+v, want the name krci-mcp-server", result.ServerInfo)
	}
}

// Raw JSON-RPC messages: the SDK client selects the flow itself and cannot be held to initialize.
func TestAHostWithTheOlderInitializeHandshakeConnects(t *testing.T) {
	t.Parallel()

	for _, revision := range []string{"2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25"} {
		t.Run(revision, func(t *testing.T) {
			t.Parallel()

			var stderr bytes.Buffer

			cmd := serverCommand(t, "KRCI_API_URL="+closedPortAddress, "KRCI_TOKEN="+tokenValue)
			cmd.Stderr = &stderr

			stdin, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}

			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}

			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}

			responses := bufio.NewReader(stdout)

			send(t, stdin, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"`+revision+
				`","capabilities":{},"clientInfo":{"name":"test-host","version":"1"}}}`)

			var initialize struct {
				ID     int `json:"id"`
				Result struct {
					ProtocolVersion string `json:"protocolVersion"`
					ServerInfo      struct {
						Name string `json:"name"`
					} `json:"serverInfo"`
				} `json:"result"`
			}

			receive(t, responses, &initialize)

			if initialize.ID != 1 || initialize.Result.ProtocolVersion != revision {
				t.Errorf("initialize response = %+v, want id 1 and revision %q", initialize, revision)
			}

			if initialize.Result.ServerInfo.Name != "krci-mcp-server" {
				t.Errorf("server name = %q, want krci-mcp-server", initialize.Result.ServerInfo.Name)
			}

			send(t, stdin, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
			send(t, stdin, `{"jsonrpc":"2.0","id":2,"method":"ping"}`)

			var ping struct {
				ID     int              `json:"id"`
				Result *json.RawMessage `json:"result"`
			}

			receive(t, responses, &ping)

			if ping.ID != 2 || ping.Result == nil {
				t.Errorf("ping response = %+v, want id 2 with a result", ping)
			}

			if err := stdin.Close(); err != nil {
				t.Fatal(err)
			}

			if _, err := io.Copy(io.Discard, responses); err != nil {
				t.Fatal(err)
			}

			if err := cmd.Wait(); err != nil {
				t.Errorf("exit after the host closed stdin = %v, want exit code 0\nstderr: %s", err, stderr.String())
			}

			if strings.Contains(stderr.String(), tokenValue) {
				t.Errorf("stderr contains the token: %q", stderr.String())
			}
		})
	}
}

func send(t *testing.T, stdin io.Writer, message string) {
	t.Helper()

	if _, err := io.WriteString(stdin, message+"\n"); err != nil {
		t.Fatalf("send %s: %v", message, err)
	}
}

func receive(t *testing.T, responses *bufio.Reader, into any) {
	t.Helper()

	line, err := responses.ReadBytes('\n')
	if err != nil {
		t.Fatalf("read a response: %v", err)
	}

	if err := json.Unmarshal(line, into); err != nil {
		t.Fatalf("response %s: %v", line, err)
	}
}

func TestTheServerBinaryHoldsNoStubAPI(t *testing.T) {
	t.Parallel()

	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}

	packages := strings.Fields(string(out))
	if len(packages) == 0 {
		t.Fatal("go list gives no package")
	}

	for _, name := range packages {
		if strings.Contains(name, "apistub") || strings.Contains(name, "krci-api-stub") {
			t.Errorf("the server binary holds the package %s", name)
		}
	}
}
