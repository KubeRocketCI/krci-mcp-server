package config_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KubeRocketCI/krci-mcp-server/internal/config"
)

const (
	address    = "https://krci.example.com"
	tokenValue = "config-test-token-5b8e21"
)

func getenv(env map[string]string) func(string) string {
	return func(name string) string { return env[name] }
}

func TestLoadRejectsAnEnvironmentThatCanNeverWork(t *testing.T) {
	t.Parallel()

	tokenFile := filepath.Join(t.TempDir(), "token")

	tests := map[string]struct {
		env  map[string]string
		want error
	}{
		"no address": {
			env:  map[string]string{"KRCI_TOKEN": tokenValue},
			want: config.ErrNoAPIURL,
		},
		"blank address": {
			env:  map[string]string{"KRCI_API_URL": " \t ", "KRCI_TOKEN": tokenValue},
			want: config.ErrNoAPIURL,
		},
		"no token source": {
			env:  map[string]string{"KRCI_API_URL": address},
			want: config.ErrNoTokenSource,
		},
		"blank token sources": {
			env:  map[string]string{"KRCI_API_URL": address, "KRCI_TOKEN": " ", "KRCI_TOKEN_FILE": "\n"},
			want: config.ErrNoTokenSource,
		},
		"two token sources": {
			env:  map[string]string{"KRCI_API_URL": address, "KRCI_TOKEN": tokenValue, "KRCI_TOKEN_FILE": tokenFile},
			want: config.ErrTwoSources,
		},
		"http address that is not loopback": {
			env:  map[string]string{"KRCI_API_URL": "http://krci.example.com", "KRCI_TOKEN": tokenValue},
			want: config.ErrInvalidAPIURL,
		},
		"address with no scheme": {
			env:  map[string]string{"KRCI_API_URL": "krci.example.com", "KRCI_TOKEN": tokenValue},
			want: config.ErrInvalidAPIURL,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			client, err := config.Load(getenv(tt.env))
			if client != nil {
				t.Errorf("client = %v, want nil", client)
			}

			if !errors.Is(err, tt.want) {
				t.Errorf("error = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestTheErrorsNameTheVariablesToSet(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		err  error
		want []string
	}{
		"no address":      {config.ErrNoAPIURL, []string{"KRCI_API_URL"}},
		"invalid address": {config.ErrInvalidAPIURL, []string{"KRCI_API_URL", "https"}},
		"no token source": {config.ErrNoTokenSource, []string{"KRCI_TOKEN", "KRCI_TOKEN_FILE"}},
		"two sources":     {config.ErrTwoSources, []string{"KRCI_TOKEN", "KRCI_TOKEN_FILE"}},
		"malformed token": {config.ErrMalformedToken, []string{"KRCI_TOKEN"}},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, want := range tt.want {
				if !strings.Contains(tt.err.Error(), want) {
					t.Errorf("error = %q, want it to contain %q", tt.err, want)
				}
			}
		})
	}
}

func TestLoadRejectsAMalformedTokenAtStart(t *testing.T) {
	t.Parallel()

	client, err := config.Load(getenv(map[string]string{
		"KRCI_API_URL": address,
		"KRCI_TOKEN":   "first-half\nsecond-half",
	}))
	if client != nil {
		t.Errorf("client = %v, want nil", client)
	}

	if !errors.Is(err, config.ErrMalformedToken) {
		t.Fatalf("error = %v, want %v", err, config.ErrMalformedToken)
	}

	if strings.Contains(err.Error(), "first-half") {
		t.Errorf("error = %q, want no content of the variable", err)
	}
}

func TestLoadTakesOneValidTokenSource(t *testing.T) {
	t.Parallel()

	tests := map[string]map[string]string{
		"token": {"KRCI_API_URL": address, "KRCI_TOKEN": " " + tokenValue + "\n"},
		"token file that does not exist": {
			"KRCI_API_URL":    address,
			"KRCI_TOKEN_FILE": filepath.Join(t.TempDir(), "missing"),
		},
		"loopback http address": {"KRCI_API_URL": "http://127.0.0.1:8080", "KRCI_TOKEN": tokenValue},
	}

	for name, env := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			client, err := config.Load(getenv(env))
			if err != nil || client == nil {
				t.Errorf("Load = %v, %v, want a client and no error", client, err)
			}
		})
	}
}
