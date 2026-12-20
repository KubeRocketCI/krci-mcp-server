package apistub_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/KubeRocketCI/krci-mcp-server/internal/apistub"
)

const (
	restPrefix       = "/rest"
	componentsPrefix = "#/components/schemas/"
	defsPrefix       = "#/$defs/"
)

type contract struct {
	Paths map[string]map[string]struct {
		RequestBody struct {
			Content map[string]struct {
				Schema any `json:"schema"`
			} `json:"content"`
		} `json:"requestBody"`
		Responses map[string]struct {
			Content map[string]struct {
				Schema any `json:"schema"`
			} `json:"content"`
		} `json:"responses"`
	} `json:"paths"`
	Components struct {
		Schemas map[string]any `json:"schemas"`
	} `json:"components"`

	mu      sync.Mutex
	schemas map[string]*jsonschema.Resolved
}

func contractCopy(t *testing.T) *contract {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join("..", "krciapi", "openapi", "spec.json"))
	if err != nil {
		t.Fatal(err)
	}

	spec := &contract{schemas: map[string]*jsonschema.Resolved{}}
	if err := json.Unmarshal(raw, spec); err != nil {
		t.Fatal(err)
	}

	return spec
}

func (c *contract) check(method, requestPath string, status int, body []byte) error {
	schema, err := c.responseSchema(method, requestPath, status)
	if err != nil {
		return err
	}

	var instance any
	if err := json.Unmarshal(body, &instance); err != nil {
		return err
	}

	return schema.Validate(instance)
}

// The mandatory fields of the call are not checked: body is a part of a request.
// A null field is a field that the request does not have: only its name is checked.
func (c *contract) checkRequestFields(method, requestPath string, body map[string]any) error {
	apiPath, ok := strings.CutPrefix(requestPath, restPrefix)
	if !ok {
		return fmt.Errorf("the path %s has no %s prefix", requestPath, restPrefix)
	}

	template, ok := c.template(apiPath, strings.ToLower(method))
	if !ok {
		return fmt.Errorf("the contract has no call %s %s", method, apiPath)
	}

	request := c.Paths[template][strings.ToLower(method)].RequestBody.Content["application/json"].Schema

	root, ok := jsonSchema(request).(map[string]any)
	if !ok {
		return fmt.Errorf("the contract has no request body for %s %s", method, template)
	}

	properties, _ := root["properties"].(map[string]any)
	fields := maps.Clone(body)

	for name, value := range body {
		if value != nil {
			continue
		}

		if _, ok := properties[name]; !ok {
			return fmt.Errorf("the request body of %s %s has no field %s", method, template, name)
		}

		delete(fields, name)
	}

	delete(root, "required")
	root["additionalProperties"] = false
	root["$defs"] = jsonSchema(c.Components.Schemas)

	raw, err := json.Marshal(root)
	if err != nil {
		return err
	}

	var schema jsonschema.Schema
	if err := json.Unmarshal(raw, &schema); err != nil {
		return err
	}

	resolved, err := schema.Resolve(nil)
	if err != nil {
		return err
	}

	return resolved.Validate(fields)
}

func (c *contract) responseSchema(method, requestPath string, status int) (*jsonschema.Resolved, error) {
	apiPath, ok := strings.CutPrefix(requestPath, restPrefix)
	if !ok {
		return nil, fmt.Errorf("the path %s has no %s prefix", requestPath, restPrefix)
	}

	template, ok := c.template(apiPath, strings.ToLower(method))
	if !ok {
		return nil, fmt.Errorf("the contract has no call %s %s", method, apiPath)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	key := fmt.Sprintf("%s %s %d", method, template, status)
	if resolved, ok := c.schemas[key]; ok {
		return resolved, nil
	}

	response, ok := c.Paths[template][strings.ToLower(method)].Responses[strconv.Itoa(status)]
	if !ok {
		return nil, fmt.Errorf("the contract has no status %d for %s %s", status, method, template)
	}

	root, ok := jsonSchema(response.Content["application/json"].Schema).(map[string]any)
	if !ok {
		return nil, fmt.Errorf("the contract has no JSON schema for %s %s with the status %d", method, template, status)
	}

	root["$defs"] = jsonSchema(c.Components.Schemas)

	raw, err := json.Marshal(root)
	if err != nil {
		return nil, err
	}

	var schema jsonschema.Schema
	if err := json.Unmarshal(raw, &schema); err != nil {
		return nil, err
	}

	resolved, err := schema.Resolve(nil)
	if err != nil {
		return nil, err
	}

	c.schemas[key] = resolved

	return resolved, nil
}

// template returns the contract path that apiPath matches; a path with no parameter wins.
func (c *contract) template(apiPath, method string) (string, bool) {
	if _, ok := c.Paths[apiPath][method]; ok {
		return apiPath, true
	}

	segments := strings.Split(apiPath, "/")

	for candidate, operations := range c.Paths {
		if _, ok := operations[method]; !ok {
			continue
		}

		parts := strings.Split(candidate, "/")
		if len(parts) != len(segments) {
			continue
		}

		match := true

		for i, part := range parts {
			if part != segments[i] && !strings.HasPrefix(part, "{") {
				match = false
				break
			}
		}

		if match {
			return candidate, true
		}
	}

	return "", false
}

// jsonSchema moves the shared schemas of an OpenAPI 3.1 schema to the place JSON Schema expects.
func jsonSchema(node any) any {
	switch value := node.(type) {
	case []any:
		items := make([]any, len(value))
		for i, item := range value {
			items[i] = jsonSchema(item)
		}

		return items
	case map[string]any:
		object := make(map[string]any, len(value))

		for key, item := range value {
			if ref, ok := item.(string); ok && key == "$ref" {
				object[key] = defsPrefix + strings.TrimPrefix(ref, componentsPrefix)
				continue
			}

			object[key] = jsonSchema(item)
		}

		return object
	default:
		return node
	}
}

func TestTheContractCheckFailsOnAnAnswerThatIsNotInTheContract(t *testing.T) {
	t.Parallel()

	spec := contractCopy(t)

	run := `{"name": "r", "namespace": "n", "project": null, "branch": null, "sourceBranch": null, "changeNumber": null,
	  "changeUrl": null, "author": null, "type": null, "pipeline": null, "deployment": null, "environment": null,
	  "status": "Failed", "message": null, "startTime": null, "completionTime": null, "commitSha": null,
	  "gitTag": null, "rerunOf": null, "autoDeploy": false, "versions": null,
	  "origin": "live", "portalUrl": "https://portal.example.com/r"}`

	tests := []struct {
		name    string
		method  string
		path    string
		status  int
		body    string
		wantErr bool
	}{
		{"a list answer", "GET", "/rest/v1/pipelineruns", 200,
			`{"items": [` + run + `], "nextCursor": null, "archive": "ready"}`, false},
		{"a list answer with no items", "GET", "/rest/v1/pipelineruns", 200,
			`{"nextCursor": null, "archive": "ready"}`, true},
		{"an item with a status that is no status", "GET", "/rest/v1/pipelineruns", 200,
			`{"items": [` + strings.Replace(run, `"Failed"`, `"Broken"`, 1) + `], "nextCursor": null, "archive": "ready"}`, true},
		{"an item with a number as the name", "GET", "/rest/v1/pipelineruns", 200,
			`{"items": [` + strings.Replace(run, `"name": "r"`, `"name": 1`, 1) + `], "nextCursor": null, "archive": "ready"}`, true},
		{"a log state", "GET", "/rest/v1/pipelineruns/r/logs", 200, `{"state": "unavailable", "reason": "taskNotRun"}`, false},
		{"a log state that is no state", "GET", "/rest/v1/pipelineruns/r/logs", 200, `{"state": "gone"}`, true},
		{"an error object", "GET", "/rest/v1/pipelineruns/r", 404,
			`{"error": {"code": "NOT_FOUND", "reason": "pipelinerun_not_found", "message": "m"}}`, false},
		{"an error object with no message", "GET", "/rest/v1/pipelineruns/r", 404, `{"error": {"code": "NOT_FOUND"}}`, true},
		{"a status that the call does not have", "GET", "/rest/v1/pipelineruns/r", 409, `{}`, true},
		{"a stop outcome", "PATCH", "/rest/v1/pipelineruns/r", 200, `{"namespace": "n", "name": "r", "result": "stopping"}`, false},
		{"a stop outcome with no result", "PATCH", "/rest/v1/pipelineruns/r", 200, `{"namespace": "n", "name": "r"}`, true},
		{"a start answer", "POST", "/rest/v1/pipelineruns", 201, `{"kind": "created", "pipelineRun": ` + run + `}`, false},
		{"a start answer with the status 200", "POST", "/rest/v1/pipelineruns", 200,
			`{"kind": "created", "pipelineRun": ` + run + `}`, true},
		{"a call that the contract does not have", "DELETE", "/rest/v1/pipelineruns/r", 200, `{}`, true},
		{"a path with no /rest prefix", "GET", "/v1/pipelineruns", 200, `{}`, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := spec.check(tt.method, tt.path, tt.status, []byte(tt.body))
			if (err != nil) != tt.wantErr {
				t.Errorf("check = %v, want an error: %v", err, tt.wantErr)
			}
		})
	}
}

func fixedFiles(t *testing.T) *apistub.Stub {
	t.Helper()

	stub, err := apistub.New(apistub.Fixtures())
	if err != nil {
		t.Fatal(err)
	}

	return stub
}

const configScenario = "(root)"

func fixedScenarios(t *testing.T) []apistub.Scenario {
	t.Helper()

	stub := fixedFiles(t)

	scenarios := stub.Scenarios()
	if len(scenarios) == 0 {
		t.Fatal("no scenario in the fixed files")
	}

	config, ok := stub.Config()
	if !ok {
		t.Fatal("the fixed files have no config.json")
	}

	return append(scenarios, apistub.Scenario{Name: configScenario, Routes: []apistub.Route{config}})
}

func TestEachFixedFileIsAnAnswerOfItsCallInTheContractCopy(t *testing.T) {
	t.Parallel()

	spec := contractCopy(t)

	for _, scenario := range fixedScenarios(t) {
		for _, route := range scenario.Routes {
			for i, body := range route.Bodies() {
				if err := spec.check(route.Method, route.Path, route.Status, body); err != nil {
					t.Errorf("%s/%s: not an answer of %s %s with the status %d: %v",
						scenario.Name, route.Files[i], route.Method, route.Path, route.Status, err)
				}
			}
		}
	}
}

func TestTheRequestCheckFailsOnABodyFieldThatIsNotInTheContract(t *testing.T) {
	t.Parallel()

	spec := contractCopy(t)

	const buildPath = "/rest/v1/projects/my-app/branches/main/builds"

	tests := []struct {
		name    string
		method  string
		path    string
		body    string
		wantErr bool
	}{
		{"a request field", "POST", buildPath, `{"params": {"image": "golang:1.27"}}`, false},
		{"a field that the call does not have", "POST", buildPath, `{"param": {"image": "golang:1.27"}}`, true},
		{"a path parameter as a body field", "POST", buildPath, `{"branch": "main"}`, true},
		{"a text value where the contract has an object", "POST", buildPath, `{"params": "image"}`, true},
		{"a number as a param value", "POST", buildPath, `{"params": {"image": 1}}`, true},
		{"a call with no request body", "GET", "/rest/v1/pipelineruns", `{"params": {}}`, true},
		{"a request field that is null", "POST", buildPath, `{"params": {"image": "golang:1.27"}, "namespace": null}`, false},
		{"a null field that the call does not have", "POST", buildPath, `{"namspace": null}`, true},
		{"a value that is not in the enum", "PATCH", "/rest/v1/pipelineruns/r", `{"state": "running"}`, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var body map[string]any
			if err := json.Unmarshal([]byte(tt.body), &body); err != nil {
				t.Fatal(err)
			}

			err := spec.checkRequestFields(tt.method, tt.path, body)
			if (err != nil) != tt.wantErr {
				t.Errorf("checkRequestFields = %v, want an error: %v", err, tt.wantErr)
			}
		})
	}
}

func TestEachRouteBodyHoldsRequestFieldsOfItsCallInTheContractCopy(t *testing.T) {
	t.Parallel()

	spec := contractCopy(t)

	for _, scenario := range fixedFiles(t).Scenarios() {
		for _, route := range scenario.Routes {
			if route.Body == nil {
				continue
			}

			if err := spec.checkRequestFields(route.Method, route.Path, route.Body); err != nil {
				t.Errorf("%s: the body of the route %s %s: %v", scenario.Name, route.Method, route.Path, err)
			}
		}
	}
}

func errorTags(t *testing.T) map[string]bool {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join("..", "krciapi", "openapi", "spec.json"))
	if err != nil {
		t.Fatal(err)
	}

	var spec any
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}

	tags := map[string]bool{}

	var walk func(node any)
	walk = func(node any) {
		switch node := node.(type) {
		case map[string]any:
			list, _ := node["x-krci-reasons"].([]any)
			for _, value := range list {
				if tag, ok := value.(string); ok {
					tags[tag] = true
				}
			}

			for _, child := range node {
				walk(child)
			}
		case []any:
			for _, child := range node {
				walk(child)
			}
		}
	}
	walk(spec)

	return tags
}

func TestEachErrorReasonOfAFixedFileIsATagOfTheContractCopy(t *testing.T) {
	t.Parallel()

	tags := errorTags(t)
	if !tags["unauthenticated"] {
		t.Fatal("the contract copy has no tag unauthenticated: the tag search is wrong")
	}

	checked := 0

	for _, scenario := range fixedFiles(t).Scenarios() {
		for _, route := range scenario.Routes {
			if route.Status < 400 {
				continue
			}

			for i, body := range route.Bodies() {
				var envelope struct {
					Error struct {
						Reason string `json:"reason"`
					} `json:"error"`
				}
				if err := json.Unmarshal(body, &envelope); err != nil {
					t.Fatalf("%s/%s: %v", scenario.Name, route.Files[i], err)
				}

				if reason := envelope.Error.Reason; reason != "" {
					checked++

					if !tags[reason] {
						t.Errorf("%s/%s: the reason %q is not a tag of the contract copy", scenario.Name, route.Files[i], reason)
					}
				}
			}
		}
	}

	if checked == 0 {
		t.Error("no fixed file holds an error reason")
	}
}

// The log states that the tests of the tools take from the fixed files.
var logStates = []string{"available", "noMatch", "notReady runInProgress", "unavailable taskNotRun"}

func TestTheFixedFilesHoldEachLogState(t *testing.T) {
	t.Parallel()

	found := map[string]string{}

	for _, scenario := range fixedFiles(t).Scenarios() {
		for _, route := range scenario.Routes {
			if !strings.HasSuffix(route.Path, "/logs") {
				continue
			}

			for i, body := range route.Bodies() {
				var log struct {
					State  string `json:"state"`
					Reason string `json:"reason"`
				}
				if err := json.Unmarshal(body, &log); err != nil {
					t.Fatalf("%s/%s: %v", scenario.Name, route.Files[i], err)
				}

				found[strings.TrimSpace(log.State+" "+log.Reason)] = scenario.Name + "/" + route.Files[i]
			}
		}
	}

	for _, state := range logStates {
		if found[state] == "" {
			t.Errorf("no fixed file holds the log state %q", state)
		}
	}
}

// The names and addresses of the cluster that gave the answers.
var realNames = []string{
	"nip.io", "127.0.0.1", "test-go-app", "test-java-lib", "krci-gitops", "krci-ci", `"krci"`, "namespace krci",
	"/krci/", "krci%2F", "%2Fkrci", "/c/core/",
	"a4other", "a4test", `"demo"`, "/demo", "-demo-", "sample-app",
}

// A cursor is base64url JSON of an object: a word that starts with eyJ, the encoding of {".
// The shortest cursor of the Portal, {"v":1,"q":"<22 characters>"}, has 48 characters.
var cursorPattern = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{45,}`)

// realNamesIn gives each real name in text and in each cursor that text holds.
// The error names each cursor that is not base64url JSON with the version 1 and a filter hash.
func realNamesIn(text string) ([]string, error) {
	texts := []string{text}

	var errs []error

	for _, cursor := range cursorPattern.FindAllString(text, -1) {
		decoded, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil {
			errs = append(errs, fmt.Errorf("the cursor %s is not base64url: %w", cursor, err))
			continue
		}

		texts = append(texts, string(decoded))

		var head struct {
			V int    `json:"v"`
			Q string `json:"q"`
		}
		if err := json.Unmarshal(decoded, &head); err != nil || head.V != 1 || head.Q == "" {
			errs = append(errs, fmt.Errorf("the cursor %s is not JSON with the version 1 and a filter hash", cursor))
		}
	}

	var found []string

	for _, name := range realNames {
		if slices.ContainsFunc(texts, func(text string) bool { return strings.Contains(text, name) }) {
			found = append(found, name)
		}
	}

	return found, errors.Join(errs...)
}

func cursorOf(position string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"q":"4JIX6f9zKCvZ2rZpPOLUd9",` + position + `}`))
}

func TestTheRealNameCheckDecodesEachCursor(t *testing.T) {
	t.Parallel()

	notJSON := base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"q":"4JIX6f9zKCvZ2rZpPOLUd9","k":1797004857000`))

	tests := []struct {
		name    string
		text    string
		want    []string
		wantErr bool
	}{
		{"a fake name", `{"name": "build-my-app-main-q2gdh"}`, nil, false},
		{"a real name", `{"name": "build-test-go-app-main-q2gdh"}`, []string{"test-go-app"}, false},
		{"a cursor with a fake name", `{"nextCursor": "` + cursorOf(`"k":1797004857000,"l":"build-my-app-main-q2gdh","h":null`) + `"}`,
			nil, false},
		{"a cursor with a real name", `{"nextCursor": "` + cursorOf(`"k":1797004857000,"l":"build-test-go-app-main-q2gdh","h":null`) + `"}`,
			[]string{"test-go-app"}, false},
		{"a cursor with a real name in a query", "/rest/v1/projects?cursor=" + cursorOf(`"k":[],"n":"krci-gitops"`) + "&limit=2",
			[]string{"krci-gitops"}, false},
		// 49 characters: no base64url text has a length of 4n+1.
		{"a cursor that is not base64url", `{"nextCursor": "eyJ2IjoxLCJxIjoiNEpJWDZmOXpLQ3ZaMnJacFBPTFVkOSIsI"}`, nil, true},
		{"a cursor that is not JSON", `{"nextCursor": "` + notJSON + `"}`, nil, true},
		{"a cursor with no filter hash",
			`{"nextCursor": "` + base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"k":["release/1.0"],"n":"my-app-release-1-0"}`)) + `"}`,
			nil, true},
		{"a real name next to a cursor that is not JSON", `{"name": "test-go-app", "nextCursor": "` + notJSON + `"}`,
			[]string{"test-go-app"}, true},
		{"text with eyJ inside a word", `{"message": "monkeyJSONmonkeyJSONmonkeyJSONmonkeyJSON"}`, nil, false},
		{"a short text that starts with eyJ", `{"message": "eyJ is the start"}`, nil, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := realNamesIn(tt.text)
			if (err != nil) != tt.wantErr {
				t.Fatalf("realNamesIn(%q) error = %v, want an error: %v", tt.text, err, tt.wantErr)
			}

			if !slices.Equal(got, tt.want) {
				t.Errorf("realNamesIn(%q) = %q, want %q", tt.text, got, tt.want)
			}
		})
	}
}

func TestNoFixedFileHoldsARealNameOrAddress(t *testing.T) {
	t.Parallel()

	check := func(where, text string) {
		names, err := realNamesIn(text)
		if err != nil {
			t.Errorf("%s: %v", where, err)
		}

		for _, name := range names {
			t.Errorf("%s holds %q", where, name)
		}
	}

	for _, scenario := range fixedScenarios(t) {
		for _, route := range scenario.Routes {
			// A map of JSON values always marshals.
			body, _ := json.Marshal(route.Body)
			request := route.Path + "?" + strings.Join(route.Queries, "&") + " " + string(body)

			check(scenario.Name+": the route "+request, request)

			for i, body := range route.Bodies() {
				check(scenario.Name+"/"+route.Files[i], string(body))
			}
		}
	}
}

var pipelineRunReadPath = regexp.MustCompile(`^/rest/v1/pipelineruns/[^/]+$`)

func basicFields(t *testing.T) []string {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join("..", "krciapi", "openapi", "spec.json"))
	if err != nil {
		t.Fatal(err)
	}

	var spec struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]json.RawMessage `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}

	fields := slices.Collect(maps.Keys(spec.Components.Schemas["PipelineRunBasic"].Properties))
	if len(fields) == 0 {
		t.Fatal("the contract copy has no schema PipelineRunBasic")
	}

	return fields
}

func queriesOfView(route apistub.Route, view string) []string {
	queries := make([]string, len(route.Queries))
	for i, query := range route.Queries {
		queries[i] = strings.Replace(query, "view=basic", "view="+view, 1)
	}

	slices.Sort(queries)

	return queries
}

func TestEachBasicFixedFileOfAPipelineRunReadIsTheBasicFieldsOfTheFullFileOfTheSameRun(t *testing.T) {
	t.Parallel()

	fields := basicFields(t)
	pairs := 0

	for _, scenario := range fixedFiles(t).Scenarios() {
		for _, basic := range scenario.Routes {
			if basic.Method != http.MethodGet || basic.Status != http.StatusOK || !pipelineRunReadPath.MatchString(basic.Path) ||
				!slices.ContainsFunc(basic.Queries, func(query string) bool { return strings.Contains(query, "view=basic") }) {
				continue
			}

			wantQueries := queriesOfView(basic, "full")

			at := slices.IndexFunc(scenario.Routes, func(route apistub.Route) bool {
				if route.Method != basic.Method || route.Path != basic.Path {
					return false
				}

				queries := slices.Clone(route.Queries)
				slices.Sort(queries)

				return slices.Equal(queries, wantQueries)
			})
			if at < 0 {
				t.Errorf("%s: no route %s with the queries %q for the view full", scenario.Name, basic.Path, wantQueries)
				continue
			}

			full := scenario.Routes[at]
			if basic.Sequence == "" || basic.Sequence != full.Sequence {
				t.Errorf("%s: the routes of the views basic and full of %s have the sequences %q and %q; they must be one name",
					scenario.Name, basic.Path, basic.Sequence, full.Sequence)
			}

			if len(basic.Bodies()) != len(full.Bodies()) {
				t.Errorf("%s: %s has %d basic files and %d full files", scenario.Name, basic.Path, len(basic.Bodies()), len(full.Bodies()))
				continue
			}

			for i, body := range basic.Bodies() {
				pairs++

				var gotBasic, fullRun map[string]any
				if err := json.Unmarshal(body, &gotBasic); err != nil {
					t.Fatalf("%s/%s: %v", scenario.Name, basic.Files[i], err)
				}

				if err := json.Unmarshal(full.Bodies()[i], &fullRun); err != nil {
					t.Fatalf("%s/%s: %v", scenario.Name, full.Files[i], err)
				}

				wantBasic := map[string]any{}

				for _, field := range fields {
					if value, ok := fullRun[field]; ok {
						wantBasic[field] = value
					}
				}

				if !reflect.DeepEqual(gotBasic, wantBasic) {
					t.Errorf("%s/%s is not the PipelineRunBasic fields of %s", scenario.Name, basic.Files[i], full.Files[i])
				}
			}
		}
	}

	if pairs == 0 {
		t.Fatal("no fixed file of the view basic: the check found no pair")
	}
}

func TestEachFullFixedFileOfAPipelineRunReadHasAFileOfTheViewBasic(t *testing.T) {
	t.Parallel()

	for _, scenario := range fixedFiles(t).Scenarios() {
		for _, full := range scenario.Routes {
			if full.Method != http.MethodGet || !pipelineRunReadPath.MatchString(full.Path) {
				continue
			}

			hasView := func(view string) bool {
				return slices.ContainsFunc(full.Queries, func(query string) bool { return strings.Contains(query, "view="+view) })
			}

			if !hasView("full") && !hasView("basic") {
				t.Errorf("%s: the route %s has no query with a view; the tool always sends one", scenario.Name, full.Path)
				continue
			}

			if !hasView("full") {
				continue
			}

			counterpart := func(route apistub.Route) bool {
				return route.Method == full.Method && route.Path == full.Path &&
					slices.ContainsFunc(route.Queries, func(query string) bool { return strings.Contains(query, "view=basic") })
			}
			if !slices.ContainsFunc(scenario.Routes, counterpart) && full.Status == http.StatusOK {
				t.Errorf("%s: the route %s serves the view full and no route serves the view basic", scenario.Name, full.Path)
			}
		}
	}
}

func runObjects(node any) []map[string]any {
	var runs []map[string]any

	switch value := node.(type) {
	case map[string]any:
		if _, ok := value["commitSha"]; ok && value["portalUrl"] != nil {
			runs = append(runs, value)
		}

		for _, child := range value {
			runs = append(runs, runObjects(child)...)
		}
	case []any:
		for _, child := range value {
			runs = append(runs, runObjects(child)...)
		}
	}

	return runs
}

func TestTheGitTagOfAFixedRunIsNullBeforeItEndsAndItsVCSTagResultAfterIt(t *testing.T) {
	t.Parallel()

	inProgress := []string{"Pending", "Running", "Cancelling"}
	checked := 0

	for _, scenario := range fixedScenarios(t) {
		for _, route := range scenario.Routes {
			for i, body := range route.Bodies() {
				var decoded any
				if err := json.Unmarshal(body, &decoded); err != nil {
					t.Fatalf("%s/%s: %v", scenario.Name, route.Files[i], err)
				}

				for _, run := range runObjects(decoded) {
					checked++

					where := fmt.Sprintf("%s/%s: %v", scenario.Name, route.Files[i], run["name"])
					status, _ := run["status"].(string)

					if slices.Contains(inProgress, status) && run["gitTag"] != nil {
						t.Errorf("%s has the status %s and the gitTag %v: no VCS_TAG result exists before the end", where, status, run["gitTag"])
					}

					results, ok := run["results"].([]any)
					if !ok {
						continue
					}

					var want any

					for _, result := range results {
						if entry, ok := result.(map[string]any); ok && entry["name"] == "VCS_TAG" {
							want = entry["value"]
						}
					}

					if run["gitTag"] != want {
						t.Errorf("%s has the gitTag %v, its VCS_TAG result is %v", where, run["gitTag"], want)
					}
				}
			}
		}
	}

	if checked == 0 {
		t.Fatal("no PipelineRun object in the fixed files")
	}
}

// composedScenarios gives each scenario that holds copies of captured files the scenarios of those files.
var composedScenarios = map[string][]string{
	"build-from-project-search": {"projects", "projects-hello-app", "branches", "build-passes"},
	"branch-create":             {"branches"},
	"branch-create-forbidden":   {"branches-forbidden"},
	"rerun-failed-build":        {"build-fails", "rerun-created"},
	"sca-of-a-branch":           {"projects", "sca"},
	"sast-of-a-change":          {"sonar"},
}

func TestEachFileOfAComposedScenarioIsAFileOfOneOfItsSources(t *testing.T) {
	t.Parallel()

	fixtures := apistub.Fixtures()

	for scenario, sources := range composedScenarios {
		entries, err := fs.ReadDir(fixtures, scenario)
		if err != nil {
			t.Fatal(err)
		}

		for _, entry := range entries {
			if entry.Name() == "routes.json" {
				continue
			}

			copied, err := fs.ReadFile(fixtures, path.Join(scenario, entry.Name()))
			if err != nil {
				t.Fatal(err)
			}

			copyOfASource := slices.ContainsFunc(sources, func(source string) bool {
				captured, err := fs.ReadFile(fixtures, path.Join(source, entry.Name()))
				return err == nil && bytes.Equal(copied, captured)
			})

			if !copyOfASource {
				t.Errorf("%s/%s: no file of the same name and bytes in %v", scenario, entry.Name(), sources)
			}
		}
	}
}
