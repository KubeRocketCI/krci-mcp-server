package evals_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// verify runs verify.sh as a case runs it and reports whether the answer passed, with its stdout.
// A rejection is exit code 1 with a line of each missing expected line; any other end fails the test.
func verify(t *testing.T, answer, expected string) (bool, string) {
	t.Helper()

	cmd := exec.Command("bash", "verify.sh")
	cmd.Env = append(os.Environ(), "AGENT_OUTPUT="+answer, "EXPECTED="+expected)

	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	out, err := cmd.Output()

	var exit *exec.ExitError
	switch {
	case err == nil:
		return true, string(out)
	case errors.As(err, &exit) && exit.ExitCode() == 1 && strings.HasPrefix(string(out), "The answer does not hold: "):
		return false, string(out)
	default:
		t.Fatalf("verify.sh: %v\nstdout: %s\nstderr: %s", err, out, stderr.String())
		return false, ""
	}
}

func TestTheVerifierMatchesAnExpectedLineAsAWholeLineOfTheAnswer(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		answer   string
		expected string
		want     bool
	}{
		{"the exact line", "Started.\n\nBRANCH: main", "BRANCH: main", true},
		{"a word prefix of the answer line", "BRANCH: main-hotfix", "BRANCH: main", false},
		{"a number prefix of the answer line", "LIMIT: 100", "LIMIT: 10", false},
		{"a line with more words", "BRANCH: main and release/1.0", "BRANCH: main", false},
		{"the expected text inside a sentence", "The BRANCH: main is built.", "BRANCH: main", false},
		{"the expected text across two lines", "BRANCH:\nmain", "BRANCH: main", false},
		{"other letter case", "branch: Main", "BRANCH: main", false},
		{"Markdown emphasis and code", "**BRANCH:** `main`", "BRANCH: main", true},
		{"a list item with a dash", "- BRANCH: main", "BRANCH: main", true},
		{"a list item with a plus", "+ BRANCH: main", "BRANCH: main", true},
		{"a list item with a number", "12. BRANCH: main", "BRANCH: main", true},
		{"a quote", "> BRANCH: main", "BRANCH: main", true},
		{"a list item with a word prefix", "- BRANCH: main-hotfix", "BRANCH: main", false},
		{"a list marker with no space", "-BRANCH: main", "BRANCH: main", false},
		{"a period at the end of a sentence", "NEXT STEP: Give the client a new token and call again.",
			"NEXT STEP: Give the client a new token and call again", true},
		{"whitespace around and inside the line", "  STATUS:\t Failed  \r", "STATUS: Failed", true},
		{"each expected line", "STATUS: Failed\nTASK: build\nSTEP: golang", "STATUS: Failed\nSTEP: golang\n", true},
		{"one expected line missing", "STATUS: Failed\nTASK: build", "STATUS: Failed\nSTEP: golang", false},
		{"a Git branch name with a slash", "BRANCH: `release/1.0`", "BRANCH: release/1.0", true},
		{"a Git branch name with a longer path", "BRANCH: release/1.0/rc", "BRANCH: release/1.0", false},
		{"a flag with the other value", "AVAILABLE: false", "AVAILABLE: true", false},
		{"a link with a query", "PORTAL LINK: https://portal.example.com/c/main/projects/team-a/my-app?tab=branches",
			"PORTAL LINK: https://portal.example.com/c/main/projects/team-a/my-app?tab=branches", true},
		{"one name of a list", "PROJECTS: my-app", "PROJECTS: my-app", true},
		{"one more name in a list", "PROJECTS: hello-app, my-app", "PROJECTS: my-app", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got, out := verify(t, tt.answer, tt.expected); got != tt.want {
				t.Errorf("answer %q, expected %q: passed = %v, want %v\n%s", tt.answer, tt.expected, got, tt.want, out)
			}
		})
	}
}

func TestTheVerifierNamesEachExpectedLineThatTheAnswerDoesNotHold(t *testing.T) {
	t.Parallel()

	_, out := verify(t, "STATUS: Failed\nBRANCH: main-hotfix", "STATUS: Failed\nBRANCH: main\nTASK: build")

	if want := "The answer does not hold: BRANCH: main\nThe answer does not hold: TASK: build\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}
