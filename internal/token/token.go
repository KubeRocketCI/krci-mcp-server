// Package token gives the token of the Caller for one call of the KubeRocketCI API.
package token

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
)

const (
	EnvVar     = "KRCI_TOKEN"
	FileEnvVar = "KRCI_TOKEN_FILE"
)

// ErrMalformed: the token has a control character other than a tab.
var ErrMalformed = errors.New("the token has a line break or another control character")

// Public text: no message holds the token or the content of the token file.
const (
	msgFileUnreadable = "The token file that " + FileEnvVar + " names is not readable. " +
		"Make sure that the file exists and that the server can read it."
	msgFileNotRegular = "The path that " + FileEnvVar + " names is not a regular file. " +
		"Set the variable to a file that holds one token."
	msgFileNoAnswer = "The token file that " + FileEnvVar + " names gave no content in the time limit of the call. " +
		"Make sure that the file system of the file answers."
	msgFileEmpty = "The token file that " + FileEnvVar + " names is empty. " +
		"Write a token to the file."
	msgFileMalformed = "The token in the file that " + FileEnvVar + " names " +
		"has a line break or another control character. Write one token to the file."
)

type Source interface {
	Token(ctx context.Context) (string, error)
}

// UnavailableError carries public text: Message goes to the Caller.
type UnavailableError struct {
	Message string
}

func (e *UnavailableError) Error() string {
	return e.Message
}

// Static returns a source of one fixed token, trimmed of whitespace at both ends.
// It returns ErrMalformed for a value with a control character other than a tab.
func Static(value string) (Source, error) {
	value = strings.TrimSpace(value)
	if !headerSafe(value) {
		return nil, ErrMalformed
	}

	return staticSource{value: value}, nil
}

// File returns a source that reads the token from the file at path before each call.
func File(path string) Source {
	return &fileSource{path: path, read: readRegularFile}
}

type staticSource struct {
	value string
}

func (s staticSource) Token(context.Context) (string, error) {
	return s.value, nil
}

// fileSource keeps no token after a read ends.
// At most one read is in flight, so a file system that does not answer holds one goroutine.
// Calls that overlap one read share its token, which can predate a rotation of the file;
// the first read that starts after it ends takes the rotated token.
type fileSource struct {
	path string
	read func(path string) (string, error)

	mu     sync.Mutex
	flight *fileRead
}

// fileRead: value and err are set before done is closed.
type fileRead struct {
	done  chan struct{}
	value string
	err   error
}

// Token returns when ctx ends, also on a file system that does not answer.
func (s *fileSource) Token(ctx context.Context) (string, error) {
	read := s.join()

	select {
	case <-read.done:
		return read.value, read.err
	case <-ctx.Done():
		return "", &UnavailableError{Message: msgFileNoAnswer}
	}
}

func (s *fileSource) join() *fileRead {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.flight != nil {
		return s.flight
	}

	read := &fileRead{done: make(chan struct{})}
	s.flight = read

	go func() {
		read.value, read.err = s.read(s.path)

		s.mu.Lock()
		s.flight = nil
		s.mu.Unlock()

		close(read.done)
	}()

	return read
}

func readRegularFile(path string) (string, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|openFlags, 0)
	if err != nil {
		return "", &UnavailableError{Message: msgFileUnreadable}
	}
	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil {
		return "", &UnavailableError{Message: msgFileUnreadable}
	}

	if !info.Mode().IsRegular() {
		return "", &UnavailableError{Message: msgFileNotRegular}
	}

	content, err := io.ReadAll(file)
	if err != nil {
		return "", &UnavailableError{Message: msgFileUnreadable}
	}

	value := strings.TrimSpace(string(content))
	if value == "" {
		return "", &UnavailableError{Message: msgFileEmpty}
	}

	if !headerSafe(value) {
		return "", &UnavailableError{Message: msgFileMalformed}
	}

	return value, nil
}

// net/http sends no request with a control character other than a tab in a header value.
// Without this check such a token ends the call as api_unreachable.
func headerSafe(value string) bool {
	for i := range len(value) {
		if c := value[i]; (c < ' ' && c != '\t') || c == 0x7f {
			return false
		}
	}

	return true
}
