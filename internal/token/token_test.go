package token

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const stalledValue = "token-after-a-stalled-read"

func stalledRead(reads *atomic.Int32, release <-chan struct{}) func(string) (string, error) {
	return func(string) (string, error) {
		reads.Add(1)
		<-release

		return stalledValue, nil
	}
}

func tokenWithin(t *testing.T, source *fileSource, limit time.Duration) (string, error) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), limit)
	defer cancel()

	return source.Token(ctx)
}

func TestStaticTakesATokenThatAHeaderCanHold(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		value string
		want  string
	}{
		"plain token":                  {value: "plain-token", want: "plain-token"},
		"whitespace at both ends":      {value: " \t\r\n plain-token \r\n", want: "plain-token"},
		"space and tab inside":         {value: "not.a-jwt with\tspace=/+~", want: "not.a-jwt with\tspace=/+~"},
		"non-ASCII text above the DEL": {value: "token-é", want: "token-é"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			source, err := Static(tt.value)
			if err != nil {
				t.Fatalf("Static(%q) = %v, want no error", tt.value, err)
			}

			got, err := source.Token(t.Context())
			if err != nil || got != tt.want {
				t.Errorf("token = %q, %v, want %q", got, err, tt.want)
			}
		})
	}
}

func TestStaticRejectsATokenThatAHeaderCannotHold(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"line break":        "first-half\nsecond-half",
		"carriage return":   "first-half\rsecond-half",
		"header in between": "first-half\r\nX-Other: 1",
		"NUL":               "first-half\x00second-half",
		"DEL":               "first-half\x7fsecond-half",
	}

	for name, value := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			source, err := Static(value)
			if source != nil {
				t.Errorf("source = %v, want nil", source)
			}

			if !errors.Is(err, ErrMalformed) {
				t.Fatalf("error = %v, want %v", err, ErrMalformed)
			}

			if strings.Contains(err.Error(), "first-half") {
				t.Errorf("error = %q, want no content of the value", err)
			}
		})
	}
}

func TestCallsOnAStalledFileSystemShareOneRead(t *testing.T) {
	t.Parallel()

	var reads atomic.Int32

	release := make(chan struct{})
	source := &fileSource{path: "token", read: stalledRead(&reads, release)}

	var wg sync.WaitGroup

	for range 5 {
		wg.Go(func() {
			_, err := tokenWithin(t, source, 50*time.Millisecond)

			if unavailable, ok := errors.AsType[*UnavailableError](err); !ok || unavailable.Message != msgFileNoAnswer {
				t.Errorf("error = %v, want %q", err, msgFileNoAnswer)
			}
		})
	}

	wg.Wait()

	for range 3 {
		if _, err := tokenWithin(t, source, 10*time.Millisecond); err == nil {
			t.Fatal("token = no error, want the error of a read that does not end")
		}
	}

	if got := reads.Load(); got != 1 {
		t.Errorf("reads = %d, want 1 read in flight for all calls", got)
	}

	close(release)

	value, err := tokenWithin(t, source, 5*time.Second)
	if err != nil || value != stalledValue {
		t.Errorf("token after the file system answers = %q, %v, want %q", value, err, stalledValue)
	}
}

func TestAReadThatEndedIsNotTheResultOfTheNextCall(t *testing.T) {
	t.Parallel()

	var reads atomic.Int32

	source := &fileSource{path: "token", read: func(string) (string, error) {
		return []string{"first-token", "second-token"}[reads.Add(1)-1], nil
	}}

	for _, want := range []string{"first-token", "second-token"} {
		if got, err := tokenWithin(t, source, 5*time.Second); err != nil || got != want {
			t.Errorf("token = %q, %v, want %q", got, err, want)
		}
	}
}
