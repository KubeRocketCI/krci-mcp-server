package krciapi

import (
	"errors"
	"net/netip"
	"net/url"
	"strings"
)

// ErrInvalidAddress: the token goes only to an https address or an http address of a loopback host.
var ErrInvalidAddress = errors.New("the address must be an https address, or an http address of a loopback host")

// parseAddress returns the address with no slash at the end.
// The address goes into error messages: no user information, query or fragment.
func parseAddress(raw string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Hostname() == "" {
		return nil, ErrInvalidAddress
	}

	if parsed.Scheme != "https" && (parsed.Scheme != "http" || !isLoopback(parsed.Hostname())) {
		return nil, ErrInvalidAddress
	}

	return &url.URL{
		Scheme: parsed.Scheme,
		Host:   parsed.Host,
		Path:   strings.TrimRight(parsed.Path, "/"),
	}, nil
}

func isLoopback(hostname string) bool {
	if strings.EqualFold(hostname, "localhost") {
		return true
	}

	addr, err := netip.ParseAddr(hostname)

	return err == nil && addr.IsLoopback()
}
