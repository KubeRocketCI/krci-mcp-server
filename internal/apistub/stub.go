// Package apistub serves fixed answers of the KubeRocketCI API to the unit tests and the evaluation set.
package apistub

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/KubeRocketCI/krci-mcp-server/internal/krciapi"
)

const (
	routesFile = "routes.json"

	configFile = "config.json"
	configPath = "/rest/v1/config"

	// scenarioPath + name selects a scenario with POST.
	scenarioPath = "/stub/scenario/"

	// readyPath answers GET with the process ID of the stub.
	readyPath = "/stub/ready"

	// unmatchedPath answers POST with the requests that had no fixed file, then forgets them.
	unmatchedPath = "/stub/unmatched"
)

var bodyMethods = []string{http.MethodPost, http.MethodPut, http.MethodPatch}

// Route is the answer to one request of a scenario.
type Route struct {
	Method string `json:"method"`
	// Path has the /rest prefix. It is the path as sent: a slash in a path parameter is %2F.
	Path string `json:"path"`
	// Queries are the accepted query strings, in any field order. Default: the empty query.
	Queries []string `json:"queries"`
	// Body holds the fields that the JSON body of the request must have, each with an equal value.
	// Default: each body.
	Body   map[string]any `json:"body"`
	Status int            `json:"status"`
	// Files are the answers in the sequence of the requests. The last file answers each later request.
	Files []string `json:"files"`

	bodies [][]byte
}

func (r Route) Bodies() [][]byte {
	return r.bodies
}

func (r Route) holdsBody(requestBody []byte) bool {
	if len(r.Body) == 0 {
		return true
	}

	var fields map[string]any
	if err := json.Unmarshal(requestBody, &fields); err != nil {
		return false
	}

	for name, want := range r.Body {
		if got, ok := fields[name]; !ok || !reflect.DeepEqual(got, want) {
			return false
		}
	}

	return true
}

func (r Route) validate() error {
	if r.Method == "" || r.Method != strings.ToUpper(r.Method) {
		return fmt.Errorf("the route %s %s: method %s is not an HTTP method in upper case", r.Method, r.Path, r.Method)
	}

	if !strings.HasPrefix(r.Path, "/") {
		return fmt.Errorf("the route %s %s: path %s has no leading slash", r.Method, r.Path, r.Path)
	}

	if r.Body != nil && !slices.Contains(bodyMethods, r.Method) {
		return fmt.Errorf("the route %s %s: body is for the methods %s", r.Method, r.Path, strings.Join(bodyMethods, ", "))
	}

	if r.Status < 100 || r.Status > 599 {
		return fmt.Errorf("the route %s %s: status %d is not an HTTP status", r.Method, r.Path, r.Status)
	}

	return nil
}

type Scenario struct {
	Name   string
	Routes []Route

	byRequest map[string]int
}

// Unmatched is a request that had no fixed file.
type Unmatched struct {
	// Scenario is the selected scenario; empty with no selection.
	Scenario string `json:"scenario"`
	Request  string `json:"request"`
}

// Stub is an http.Handler that serves one scenario at a time.
type Stub struct {
	scenarios map[string]Scenario
	config    *Route
	configKey string

	mu        sync.Mutex
	selected  string
	served    map[int]int
	unmatched []Unmatched
}

// New loads each directory of fsys as a scenario: routes.json and the files it names.
func New(fsys fs.FS) (*Stub, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("read the scenarios: %w", err)
	}

	stub := &Stub{scenarios: map[string]Scenario{}}

	for _, entry := range entries {
		if !entry.IsDir() {
			if entry.Name() == configFile {
				if err := stub.loadConfig(fsys); err != nil {
					return nil, err
				}
			}

			continue
		}

		scenario, err := load(fsys, entry.Name())
		if err != nil {
			return nil, fmt.Errorf("scenario %s: %w", entry.Name(), err)
		}

		stub.scenarios[scenario.Name] = scenario
	}

	return stub, nil
}

func (s *Stub) loadConfig(fsys fs.FS) error {
	raw, err := fs.ReadFile(fsys, configFile)
	if err != nil {
		return err
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return fmt.Errorf("%s is not a JSON object", configFile)
	}

	// A string always marshals.
	fields["contractVersion"], _ = json.Marshal(krciapi.ContractVersion())

	// A map of JSON values always marshals.
	body, _ := json.Marshal(fields)

	key, err := requestKey(http.MethodGet, configPath, "")
	if err != nil {
		return err
	}

	s.configKey = key
	s.config = &Route{
		Method:  http.MethodGet,
		Path:    configPath,
		Queries: []string{""},
		Status:  http.StatusOK,
		Files:   []string{configFile},
		bodies:  [][]byte{body},
	}

	return nil
}

func load(fsys fs.FS, name string) (Scenario, error) {
	raw, err := fs.ReadFile(fsys, path.Join(name, routesFile))
	if err != nil {
		return Scenario{}, err
	}

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()

	var routes []Route
	if err := decoder.Decode(&routes); err != nil {
		return Scenario{}, fmt.Errorf("%s: %w", routesFile, err)
	}

	used := map[string]bool{routesFile: true}
	byRequest := map[string]int{}

	for i := range routes {
		route := &routes[i]
		if err := route.validate(); err != nil {
			return Scenario{}, err
		}

		if len(route.Queries) == 0 {
			route.Queries = []string{""}
		}

		for _, query := range route.Queries {
			key, err := requestKey(route.Method, route.Path, query)
			if err != nil {
				return Scenario{}, err
			}

			if _, ok := byRequest[key]; ok {
				return Scenario{}, fmt.Errorf("two routes for the request %s", key)
			}

			byRequest[key] = i
		}

		if len(route.Files) == 0 {
			return Scenario{}, fmt.Errorf("the route %s %s has no file", route.Method, route.Path)
		}

		for _, file := range route.Files {
			body, err := fs.ReadFile(fsys, path.Join(name, file))
			if err != nil {
				return Scenario{}, err
			}

			if !json.Valid(body) {
				return Scenario{}, fmt.Errorf("%s is not JSON", file)
			}

			route.bodies = append(route.bodies, body)
			used[file] = true
		}
	}

	entries, err := fs.ReadDir(fsys, name)
	if err != nil {
		return Scenario{}, err
	}

	for _, entry := range entries {
		if !used[entry.Name()] {
			return Scenario{}, fmt.Errorf("no route names the file %s", entry.Name())
		}
	}

	return Scenario{Name: name, Routes: routes, byRequest: byRequest}, nil
}

// requestKey is equal for two requests with the same method, path and query fields.
func requestKey(method, requestPath, rawQuery string) (string, error) {
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return "", fmt.Errorf("query %q: %w", rawQuery, err)
	}

	key := method + " " + requestPath
	if encoded := query.Encode(); encoded != "" {
		key += "?" + encoded
	}

	return key, nil
}

func (s *Stub) Config() (Route, bool) {
	if s.config == nil {
		return Route{}, false
	}

	return *s.config, true
}

func (s *Stub) Scenarios() []Scenario {
	scenarios := make([]Scenario, 0, len(s.scenarios))
	for _, name := range slices.Sorted(maps.Keys(s.scenarios)) {
		scenarios = append(scenarios, s.scenarios[name])
	}

	return scenarios
}

// Select makes name the served scenario; each route starts at its first file.
func (s *Stub) Select(name string) error {
	if _, ok := s.scenarios[name]; !ok {
		return fmt.Errorf("the stub has no scenario %s; scenarios: %s",
			name, strings.Join(slices.Sorted(maps.Keys(s.scenarios)), ", "))
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.selected = name
	s.served = map[int]int{}

	return nil
}

func (s *Stub) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if name, ok := strings.CutPrefix(req.URL.Path, scenarioPath); ok && req.Method == http.MethodPost {
		if err := s.Select(name); err != nil {
			writeError(w, http.StatusNotFound, "NOT_FOUND", err.Error())
			return
		}

		write(w, http.StatusOK, []byte(`{}`))

		return
	}

	if req.URL.Path == unmatchedPath && req.Method == http.MethodPost {
		// A slice of structs of strings always marshals.
		body, _ := json.Marshal(s.takeUnmatched())
		write(w, http.StatusOK, body)

		return
	}

	if req.URL.Path == readyPath && req.Method == http.MethodGet {
		write(w, http.StatusOK, fmt.Appendf(nil, `{"pid":%d}`, os.Getpid()))
		return
	}

	status, body, err := s.answer(req)
	if err != nil {
		writeError(w, http.StatusNotImplemented, "NOT_IMPLEMENTED", err.Error())
		return
	}

	write(w, status, body)
}

func (s *Stub) answer(req *http.Request) (status int, body []byte, err error) {
	key, err := requestKey(req.Method, req.URL.EscapedPath(), req.URL.RawQuery)
	if err != nil {
		return 0, nil, err
	}

	requestBody, err := io.ReadAll(req.Body)
	if err != nil {
		return 0, nil, fmt.Errorf("read the body of the request %s: %w", key, err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.selected == "" {
		if body, ok := s.configAnswer(key); ok {
			return http.StatusOK, body, nil
		}

		s.unmatched = append(s.unmatched, Unmatched{Request: key})

		return 0, nil, fmt.Errorf("the stub has no fixed file for the request %s: no scenario is selected", key)
	}

	scenario := s.scenarios[s.selected]

	index, ok := scenario.byRequest[key]
	if !ok {
		if body, ok := s.configAnswer(key); ok {
			return http.StatusOK, body, nil
		}

		return 0, nil, s.noFile(key, "")
	}

	route := scenario.Routes[index]

	if !route.holdsBody(requestBody) {
		// A map of JSON values always marshals.
		want, _ := json.Marshal(route.Body)

		return 0, nil, s.noFile(key, fmt.Sprintf(" with the body %s; the route needs %s", bodyText(requestBody), want))
	}

	next := min(s.served[index], len(route.bodies)-1)
	s.served[index]++

	return route.Status, route.bodies[next], nil
}

func (s *Stub) configAnswer(key string) ([]byte, bool) {
	if s.config == nil || key != s.configKey {
		return nil, false
	}

	return s.config.bodies[0], true
}

// The caller holds mu. detail goes to the record only: the error reaches the model.
func (s *Stub) noFile(request, detail string) error {
	s.unmatched = append(s.unmatched, Unmatched{Scenario: s.selected, Request: request + detail})

	return fmt.Errorf("the stub has no fixed file for the request %s in the scenario %s", request, s.selected)
}

func bodyText(body []byte) string {
	var compact bytes.Buffer
	if err := json.Compact(&compact, body); err != nil {
		return strconv.Quote(string(body))
	}

	return compact.String()
}

// Not nil: the JSON of no request is an empty array.
func (s *Stub) takeUnmatched() []Unmatched {
	s.mu.Lock()
	defer s.mu.Unlock()

	taken := append([]Unmatched{}, s.unmatched...)
	s.unmatched = nil

	return taken
}

func write(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// writeError answers in the error form of the KubeRocketCI API: the server under test passes it to the Caller.
func writeError(w http.ResponseWriter, status int, code, message string) {
	// A map of strings always marshals.
	body, _ := json.Marshal(map[string]any{"error": map[string]string{"code": code, "message": message}})

	write(w, status, body)
}
