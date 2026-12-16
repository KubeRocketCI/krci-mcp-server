package main

import (
	"runtime/debug"
	"testing"
)

func TestServerVersion(t *testing.T) {
	t.Parallel()

	module := func(version string) *debug.BuildInfo {
		return &debug.BuildInfo{Main: debug.Module{Path: "github.com/KubeRocketCI/krci-mcp-server", Version: version}}
	}

	tests := []struct {
		name    string
		stamped string
		info    *debug.BuildInfo
		want    string
	}{
		{name: "version set at build time", stamped: "v0.4.0", info: module("v0.3.0"), want: "v0.4.0"},
		{name: "go install of a tag", stamped: "dev", info: module("v0.3.0"), want: "v0.3.0"},
		{
			name: "go build in a Git checkout", stamped: "dev",
			info: module("v0.3.1-0.20261216153455-9c7479e4e571+dirty"), want: "v0.3.1-0.20261216153455-9c7479e4e571+dirty",
		},
		{name: "go build with no version control information", stamped: "dev", info: module("(devel)"), want: "dev"},
		{name: "no module version", stamped: "dev", info: module(""), want: "dev"},
		{name: "no build information", stamped: "dev", info: nil, want: "dev"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := serverVersion(tt.stamped, tt.info); got != tt.want {
				t.Errorf("serverVersion() = %q, want %q", got, tt.want)
			}
		})
	}
}
