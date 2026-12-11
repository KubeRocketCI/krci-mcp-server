// Command krci-api-stub serves the fixed files of the KubeRocketCI API to the evaluation set.
// No release holds it.
package main

import (
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/KubeRocketCI/krci-mcp-server/internal/apistub"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "krci-api-stub:", err)
		os.Exit(1)
	}
}

func loopback(address string) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}

	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("the address %s is not a loopback IP address: the stub checks no token", address)
	}

	return nil
}

func run() error {
	address := flag.String("addr", "127.0.0.1:8787",
		"The listen address, a loopback IP address: the stub checks no token. "+
			"POST /stub/scenario/<name> selects a scenario.")
	flag.Parse()

	if err := loopback(*address); err != nil {
		return err
	}

	stub, err := apistub.New(apistub.Fixtures())
	if err != nil {
		return err
	}

	listener, err := net.Listen("tcp", *address)
	if err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "krci-api-stub: KRCI_API_URL=http://%s\n", listener.Addr())

	server := &http.Server{Handler: stub, ReadHeaderTimeout: 10 * time.Second}
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}

	return nil
}
