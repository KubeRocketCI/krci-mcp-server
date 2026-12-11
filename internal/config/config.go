// Package config builds the KubeRocketCI API client from the environment.
package config

import (
	"errors"
	"strings"

	"github.com/KubeRocketCI/krci-mcp-server/internal/krciapi"
	"github.com/KubeRocketCI/krci-mcp-server/internal/token"
)

const apiURLEnvVar = "KRCI_API_URL"

var (
	errNoAPIURL      = errors.New(apiURLEnvVar + " is not set: set it to the base address of the KubeRocketCI API")
	errInvalidAPIURL = errors.New(apiURLEnvVar + " must be an https address, or an http address of a loopback host")
	errNoTokenSource = errors.New("no token source is set: set " + token.EnvVar + " or " + token.FileEnvVar)
	errTwoSources    = errors.New(
		"two token sources are set: set only one of " + token.EnvVar + " and " + token.FileEnvVar)
	errMalformedToken = errors.New(
		token.EnvVar + " has a line break or another control character: set it to one token")
)

// Load returns the client for the address in KRCI_API_URL and exactly one token source:
// KRCI_TOKEN or KRCI_TOKEN_FILE.
func Load(getenv func(string) string) (*krciapi.Client, error) {
	address := getenv(apiURLEnvVar)
	if strings.TrimSpace(address) == "" {
		return nil, errNoAPIURL
	}

	source, err := tokenSource(getenv)
	if err != nil {
		return nil, err
	}

	client, err := krciapi.New(address, source)
	if errors.Is(err, krciapi.ErrInvalidAddress) {
		return nil, errInvalidAPIURL
	}

	return client, err
}

func tokenSource(getenv func(string) string) (token.Source, error) {
	value := strings.TrimSpace(getenv(token.EnvVar))
	path := strings.TrimSpace(getenv(token.FileEnvVar))

	switch {
	case value == "" && path == "":
		return nil, errNoTokenSource
	case value != "" && path != "":
		return nil, errTwoSources
	case value != "":
		source, err := token.Static(value)
		if errors.Is(err, token.ErrMalformed) {
			return nil, errMalformedToken
		}

		return source, err
	default:
		return token.File(path), nil
	}
}
