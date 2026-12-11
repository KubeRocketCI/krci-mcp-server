package krciapi

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// callTransport serves one call:
//   - Each request, redirects included, ends when call ends: at the deadline of the call,
//     or at the cancel of the Caller, whatever context the Request gives.
//   - The bearer goes only to the origin of the API address: a request to another scheme,
//     host or port goes out with no Authorization header.
type callTransport struct {
	call   context.Context
	origin *url.URL
	bearer string
	next   http.RoundTripper
}

func (t *callTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// On a call that has ended, AfterFunc runs in its own goroutine: the request could go out first.
	if err := t.ended(); err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}

		return nil, err
	}

	// Call cancels t.call when it returns: the AfterFunc always runs and releases ctx.
	ctx, cancel := context.WithCancelCause(req.Context())
	context.AfterFunc(t.call, func() { cancel(context.Cause(t.call)) })

	req = req.Clone(ctx)
	req.Header.Del("Authorization")

	if sameOrigin(req.URL, t.origin) {
		req.Header.Set("Authorization", "Bearer "+t.bearer)
	}

	return t.next.RoundTrip(req)
}

// ended compares the deadline with the clock: the timer of t.call can fire after the deadline.
func (t *callTransport) ended() error {
	if t.call.Err() != nil {
		return context.Cause(t.call)
	}

	if deadline, ok := t.call.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}

	return nil
}

func sameOrigin(a, b *url.URL) bool {
	return a.Scheme == b.Scheme &&
		strings.EqualFold(a.Hostname(), b.Hostname()) &&
		effectivePort(a) == effectivePort(b)
}

func effectivePort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}

	if u.Scheme == "https" {
		return "443"
	}

	return "80"
}
