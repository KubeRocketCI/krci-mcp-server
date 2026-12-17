package krciapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KubeRocketCI/krci-mcp-server/internal/krciapi"
)

func ownVersion(t *testing.T) (major, minor, patch int) {
	t.Helper()

	major, minor, patch = parseVersion(t, krciapi.ContractVersion())
	if major < 1 {
		t.Fatalf("contract version %q: want a major version of 1 or more", krciapi.ContractVersion())
	}

	return major, minor, patch
}

func ownMajor(t *testing.T) int {
	t.Helper()

	major, _, _ := ownVersion(t)

	return major
}

func parseVersion(t *testing.T, version string) (major, minor, patch int) {
	t.Helper()

	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		t.Fatalf("version %q: want major.minor.patch", version)
	}

	numbers := make([]int, len(parts))

	for i, part := range parts {
		number, err := strconv.Atoi(part)
		if err != nil {
			t.Fatalf("version %q: %v", version, err)
		}

		numbers[i] = number
	}

	return numbers[0], numbers[1], numbers[2]
}

func TestTheContractVersionIsInfoVersionOfTheContractCopy(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile(filepath.Join("openapi", "spec.json"))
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

	if got := krciapi.ContractVersion(); got != spec.Info.Version {
		t.Errorf("contract version = %q, want info.version %q", got, spec.Info.Version)
	}

	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(spec.Info.Version) {
		t.Errorf("info.version = %q, want major.minor.patch", spec.Info.Version)
	}
}

func TestContractVersionIsARequiredTextOfTheConfigAnswerInTheContractCopy(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile(filepath.Join("openapi", "spec.json"))
	if err != nil {
		t.Fatal(err)
	}

	var spec struct {
		Paths map[string]map[string]struct {
			Responses map[string]struct {
				Content map[string]struct {
					Schema struct {
						Properties map[string]struct {
							Type json.RawMessage `json:"type"`
						} `json:"properties"`
						Required []string `json:"required"`
					} `json:"schema"`
				} `json:"content"`
			} `json:"responses"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}

	schema := spec.Paths["/v1/config"]["get"].Responses["200"].Content["application/json"].Schema

	if string(schema.Properties["contractVersion"].Type) != `"string"` || !slices.Contains(schema.Required, "contractVersion") {
		t.Errorf("the contract copy has no required string contractVersion in the 200 answer of GET /v1/config: " +
			"set PORTAL_API_VERSION to a Portal commit whose contract has it, then run 'make generate'")
	}
}

func TestTheFirstCallReadsTheContractVersionWithTheTokenOfTheCallerBeforeItsRequest(t *testing.T) {
	t.Parallel()

	for _, address := range []string{"", "/portal/"} {
		t.Run(address, func(t *testing.T) {
			t.Parallel()

			api, rec := newAPI(t, respondJSON(http.StatusOK, `{"items":[]}`))
			client := newClient(t, api.URL+address, staticSource(t, tokenValue))

			if _, err := client.Call(t.Context(), listPipelineRuns); err != nil {
				t.Fatalf("call: %v", err)
			}

			prefix := strings.TrimRight(address, "/")
			want := []string{"GET " + prefix + configPath, "GET " + prefix + "/rest/v1/pipelineruns"}

			requests := rec.every()
			got := make([]string, 0, len(requests))

			for _, req := range requests {
				got = append(got, req.Method+" "+req.URL.Path)

				if bearer := req.Header.Get("Authorization"); bearer != "Bearer "+tokenValue {
					t.Errorf("%s %s: Authorization = %q, want the bearer of the Caller", req.Method, req.URL.Path, bearer)
				}
			}

			if strings.Join(got, ", ") != strings.Join(want, ", ") {
				t.Errorf("requests = %q, want %q", got, want)
			}
		})
	}
}

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.now = c.now.Add(d)
}

func TestAMatchOfTheContractVersionIsKeptForFiveMinutes(t *testing.T) {
	t.Parallel()

	api, rec := newAPI(t, respondJSON(http.StatusOK, `{"items":[]}`))
	client := newClient(t, api.URL, staticSource(t, tokenValue))

	fake := &clock{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	client.SetClock(fake.Now)

	steps := []struct {
		advance   time.Duration
		wantReads int
	}{
		{0, 1},
		{0, 1},
		{5*time.Minute - time.Nanosecond, 1},
		{time.Nanosecond, 2},
		{time.Minute, 2},
	}

	for i, step := range steps {
		fake.advance(step.advance)

		if _, err := client.Call(t.Context(), listPipelineRuns); err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}

		if got := rec.configReads(); got != step.wantReads {
			t.Errorf("after call %d: %d contract version reads, want %d", i+1, got, step.wantReads)
		}
	}

	if got := len(rec.all()); got != len(steps) {
		t.Errorf("the API got %d tool requests, want %d", got, len(steps))
	}
}

func needSentence(t *testing.T) string {
	t.Helper()

	major, minor, _ := ownVersion(t)

	return fmt.Sprintf("This MCP server uses contract version %s and needs a KubeRocketCI API of contract version %d, "+
		"minor version %d or newer.", krciapi.ContractVersion(), major, minor)
}

func versionMessage(t *testing.T, address, portal string) string {
	t.Helper()

	need := needSentence(t)

	if portal == "" {
		return fmt.Sprintf("The KubeRocketCI API at %s gives no contract version. %s Update the KubeRocketCI Portal.", address, need)
	}

	major := ownMajor(t)
	portalMajor, _, _ := parseVersion(t, portal)

	switch {
	case portalMajor < major:
		return fmt.Sprintf("The KubeRocketCI API at %s serves contract version %s. %s "+
			"Update the KubeRocketCI Portal, or use a release of the MCP server for contract version %d.",
			address, portal, need, portalMajor)
	case portalMajor == major:
		return fmt.Sprintf("The KubeRocketCI API at %s serves contract version %s. %s Update the KubeRocketCI Portal.",
			address, portal, need)
	default:
		return fmt.Sprintf("The KubeRocketCI API at %s serves contract version %s. %s Update the MCP server.", address, portal, need)
	}
}

func TestAnAPIOfAnotherMajorVersionGivesTheVersionErrorAndNoRequest(t *testing.T) {
	t.Parallel()

	major := ownMajor(t)

	for _, portal := range []string{fmt.Sprintf("%d.9.1", major-1), fmt.Sprintf("%d.0.0", major+1)} {
		t.Run(portal, func(t *testing.T) {
			t.Parallel()

			assertVersionError(t, portal)
		})
	}
}

func TestAnAPIOfTheSameMajorAndAnOlderMinorVersionGivesTheVersionErrorAndNoRequest(t *testing.T) {
	t.Parallel()

	major, minor, patch := ownVersion(t)
	if minor == 0 {
		t.Skipf("contract version %s: no older minor version of major version %d", krciapi.ContractVersion(), major)
	}

	tests := map[string]string{
		"previous minor, newer patch": fmt.Sprintf("%d.%d.%d", major, minor-1, patch+1),
		"first minor":                 fmt.Sprintf("%d.0.0", major),
	}

	for name, portal := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assertVersionError(t, portal)
		})
	}
}

func assertVersionError(t *testing.T, portal string) {
	t.Helper()

	api, rec := newPortal(t, respondConfig(portal), respondJSON(http.StatusOK, `{"items":[]}`))
	client := newClient(t, api.URL, staticSource(t, tokenValue))

	reason, message := serverError(t, callError(t, client, buildPipelineRun))

	if want := versionMessage(t, api.URL, portal); reason != "api_version_mismatch" || message != want {
		t.Errorf("error = %q %q\nwant api_version_mismatch %q", reason, message, want)
	}

	if got := len(rec.all()); got != 0 {
		t.Errorf("the API got %d tool requests, want 0", got)
	}
}

func TestAnAPIOfTheSameMajorAndTheSameOrANewerMinorVersionGetsTheRequest(t *testing.T) {
	t.Parallel()

	major, minor, patch := ownVersion(t)

	tests := map[string]string{
		"same minor, patch 0":     fmt.Sprintf("%d.%d.0", major, minor),
		"same minor, newer patch": fmt.Sprintf("%d.%d.%d", major, minor, patch+1),
		"newer minor, patch 0":    fmt.Sprintf("%d.%d.0", major, minor+1),
		"newer minor, any patch":  fmt.Sprintf("%d.%d.7", major, minor+42),
	}

	if patch > 0 {
		tests["same minor, older patch"] = fmt.Sprintf("%d.%d.%d", major, minor, patch-1)
	}

	for name, portal := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			api, rec := newPortal(t, respondConfig(portal), respondJSON(http.StatusOK, `{"items":[]}`))
			client := newClient(t, api.URL, staticSource(t, tokenValue))

			if _, err := client.Call(t.Context(), listPipelineRuns); err != nil {
				t.Fatalf("call to an API of contract version %s: %v", portal, err)
			}

			if got := len(rec.all()); got != 1 {
				t.Errorf("the API got %d tool requests, want 1", got)
			}
		})
	}
}

func malformedVersionMessage(t *testing.T, address string) string {
	t.Helper()

	return fmt.Sprintf("The KubeRocketCI API at %s gives a contract version that is not in the form major.minor.patch. "+
		"%s Update the KubeRocketCI Portal or the MCP server to a matching contract version.",
		address, needSentence(t))
}

const configFields = `"clusterName":"main","defaultNamespace":"team-a","sonarWebUrl":"","dependencyTrackWebUrl":""`

func TestAnAPIWithNoContractVersionGivesTheVersionError(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"no field":   `{` + configFields + `}`,
		"null":       `{` + configFields + `,"contractVersion":null}`,
		"empty text": `{` + configFields + `,"contractVersion":""}`,
	}

	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			api, rec := newPortal(t, respondJSON(http.StatusOK, body), respondJSON(http.StatusOK, `{"items":[]}`))
			client := newClient(t, api.URL, staticSource(t, tokenValue))

			reason, message := serverError(t, callError(t, client, listPipelineRuns))

			if want := versionMessage(t, api.URL, ""); reason != "api_version_mismatch" || message != want {
				t.Errorf("error = %q %q\nwant api_version_mismatch %q", reason, message, want)
			}

			if got := len(rec.all()); got != 0 {
				t.Errorf("the API got %d tool requests, want 0", got)
			}
		})
	}
}

func TestAnAPIWithAMalformedContractVersionGivesTheVersionErrorWithoutTheValue(t *testing.T) {
	t.Parallel()

	major := ownMajor(t)
	own := krciapi.ContractVersion()

	tests := map[string]string{
		"number":                fmt.Sprintf("%d", major),
		"two parts":             fmt.Sprintf(`"%d.7"`, major),
		"four parts":            fmt.Sprintf(`"%d.7.0.1"`, major),
		"v prefix":              `"v` + own + `"`,
		"pre-release":           `"` + own + `-rc.1"`,
		"sign":                  fmt.Sprintf(`"+%d.0.0"`, major),
		"leading zero, major":   fmt.Sprintf(`"0%d.0.0"`, major),
		"leading zero, minor":   fmt.Sprintf(`"%d.07.0"`, major),
		"leading zero, patch":   fmt.Sprintf(`"%d.0.00"`, major),
		"empty part":            fmt.Sprintf(`"%d..0"`, major),
		"text of a page":        `"page-of-an-ingress"`,
		"number out of range":   `"` + strings.Repeat("9", 40) + `.0.0"`,
		"object":                `{"major":` + strconv.Itoa(major) + `}`,
		"space around the text": `" ` + own + `"`,
	}

	for name, value := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			body := `{` + configFields + `,"contractVersion":` + value + `}`
			api, rec := newPortal(t, respondJSON(http.StatusOK, body), respondJSON(http.StatusOK, `{"items":[]}`))
			client := newClient(t, api.URL, staticSource(t, tokenValue))

			reason, message := serverError(t, callError(t, client, listPipelineRuns))

			if want := malformedVersionMessage(t, api.URL); reason != "api_version_mismatch" || message != want {
				t.Errorf("error = %q %q\nwant api_version_mismatch %q", reason, message, want)
			}

			if got := len(rec.all()); got != 0 {
				t.Errorf("the API got %d tool requests, want 0", got)
			}
		})
	}
}

func TestAMismatchOfTheContractVersionIsNotKept(t *testing.T) {
	t.Parallel()

	var portal atomic.Value
	portal.Store(fmt.Sprintf("%d.0.0", ownMajor(t)+1))

	api, rec := newPortal(t,
		func(w http.ResponseWriter, req *http.Request) {
			version, _ := portal.Load().(string)
			respondConfig(version)(w, req)
		},
		respondJSON(http.StatusOK, `{"items":[]}`))
	client := newClient(t, api.URL, staticSource(t, tokenValue))

	if reason, _ := serverError(t, callError(t, client, listPipelineRuns)); reason != "api_version_mismatch" {
		t.Fatalf("reason = %q, want api_version_mismatch", reason)
	}

	portal.Store(krciapi.ContractVersion())

	for i := range 2 {
		if _, err := client.Call(t.Context(), listPipelineRuns); err != nil {
			t.Fatalf("call %d after the API matches: %v", i+1, err)
		}
	}

	if got := rec.configReads(); got != 2 {
		t.Errorf("%d contract version reads, want 2: one for the mismatch, one for the match", got)
	}

	if got := len(rec.all()); got != 2 {
		t.Errorf("the API got %d tool requests, want 2", got)
	}
}

func TestAFailedReadOfTheContractVersionGivesItsErrorNoRequestAndIsNotKept(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		config     http.HandlerFunc
		wantObject func(address string) string
	}{
		"API error": {
			config: respondJSON(http.StatusUnauthorized,
				`{"error": {"code": "UNAUTHORIZED", "reason": "unauthenticated", "message": "The token is expired."}}`),
			wantObject: func(string) string {
				return `{"code":"UNAUTHORIZED","reason":"unauthenticated","message":"The token is expired."}`
			},
		},
		"page of an ingress": {
			config: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte("<html>page-of-an-ingress</html>"))
			},
			wantObject: func(address string) string {
				return `{"reason":"api_response_invalid","message":"The address ` + address +
					` returned HTTP 502 and no KubeRocketCI API response."}`
			},
		},
		"JSON list": {
			config: respondJSON(http.StatusOK, `["page-of-an-ingress"]`),
			wantObject: func(address string) string {
				return `{"reason":"api_response_invalid","message":"The address ` + address +
					` returned HTTP 200 and no KubeRocketCI API response."}`
			},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			api, rec := newPortal(t, tt.config, respondJSON(http.StatusOK, `{"items":[]}`))
			client := newClient(t, api.URL, staticSource(t, tokenValue))

			for i := range 2 {
				if got, want := string(callError(t, client, listPipelineRuns)), tt.wantObject(api.URL); got != want {
					t.Errorf("call %d: error object = %s\nwant %s", i+1, got, want)
				}
			}

			if got := rec.configReads(); got != 2 {
				t.Errorf("%d contract version reads, want 2", got)
			}

			if got := len(rec.all()); got != 0 {
				t.Errorf("the API got %d tool requests, want 0", got)
			}
		})
	}
}

func TestTheReadOfTheContractVersionAndTheRequestShareTheTimeLimit(t *testing.T) {
	t.Parallel()

	const (
		limit = 200 * time.Millisecond
		delay = 150 * time.Millisecond
	)

	slow := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, req *http.Request) {
			select {
			case <-time.After(delay):
				next(w, req)
			case <-req.Context().Done():
			}
		}
	}

	api, _ := newPortal(t, slow(respondConfig(krciapi.ContractVersion())), slow(respondJSON(http.StatusOK, `{"items":[]}`)))
	client := newClient(t, api.URL, staticSource(t, tokenValue))
	client.SetTimeLimit(limit)

	err := callWithin(t, client, listPipelineRuns)

	apiErr, ok := errors.AsType[*krciapi.Error](err)
	if !ok {
		t.Fatalf("error = %v, want *krciapi.Error: the two answers came after the time limit", err)
	}

	if reason, _ := serverError(t, apiErr.Object); reason != "api_timeout" {
		t.Errorf("reason = %q, want api_timeout", reason)
	}
}

func TestAReadOfTheContractVersionThatDoesNotAnswerEndsTheCall(t *testing.T) {
	t.Parallel()

	t.Run("at the time limit", func(t *testing.T) {
		t.Parallel()

		release := make(chan struct{})
		api, rec := newPortal(t, func(http.ResponseWriter, *http.Request) { <-release },
			respondJSON(http.StatusOK, `{"items":[]}`))
		t.Cleanup(func() { close(release) })

		client := newClient(t, api.URL, staticSource(t, tokenValue))
		client.SetTimeLimit(100 * time.Millisecond)

		reason, message := serverError(t, callError(t, client, buildPipelineRun))

		const want = "The KubeRocketCI API gave no answer in 0.1 seconds."
		if reason != "api_timeout" || message != want {
			t.Errorf("error = %q %q\nwant api_timeout %q", reason, message, want)
		}

		if got := len(rec.all()); got != 0 {
			t.Errorf("the API got %d tool requests, want 0", got)
		}
	})

	t.Run("at the cancel of the Caller", func(t *testing.T) {
		t.Parallel()

		release := make(chan struct{})
		started := make(chan struct{})
		api, rec := newPortal(t,
			func(http.ResponseWriter, *http.Request) {
				close(started)
				<-release
			},
			respondJSON(http.StatusOK, `{"items":[]}`))
		t.Cleanup(func() { close(release) })

		client := newClient(t, api.URL, staticSource(t, tokenValue))

		ctx, cancel := context.WithCancel(t.Context())

		go func() {
			<-started
			cancel()
		}()

		if _, err := client.Call(ctx, buildPipelineRun); !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want context.Canceled", err)
		}

		if got := len(rec.all()); got != 0 {
			t.Errorf("the API got %d tool requests, want 0", got)
		}
	})
}
