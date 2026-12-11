// Package apistub serves fixed answers of the KubeRocketCI API to the unit tests and the evaluation set.
package apistub

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
)

const (
	routesFile = "routes.json"

	// scenarioPath + name selects a scenario with POST.
	scenarioPath = "/stub/scenario/"

	// readyPath answers GET with the process ID of the stub.
	readyPath = "/stub/ready"

	// unmatchedPath answers POST with the requests that had no fixed file, then forgets them.
	unmatchedPath = "/stub/unmatched"
)

// Route is the answer to one request of a scenario.
type Route struct {
	Method string `json:"method"`
	// Path has the /rest prefix.
	Path string `json:"path"`
	// Queries are the accepted query strings, in any field order. Default: the empty query.
	Queries []string `json:"queries"`
	Status  int      `json:"status"`
	// Files are the answers in the sequence of the requests. The last file answers each later request.
	Files []string `json:"files"`

	bodies [][]byte
}

func (r Route) Bodies() [][]byte {
	return r.bodies
}

func (r Route) validate() error {
	if r.Method == "" || r.Method != strings.ToUpper(r.Method) {
		return fmt.Errorf("the route %s %s: method %s is not an HTTP method in upper case", r.Method, r.Path, r.Method)
	}

	if !strings.HasPrefix(r.Path, "/") {
		return fmt.Errorf("the route %s %s: path %s has no leading slash", r.Method, r.Path, r.Path)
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
	key, err := requestKey(req.Method, req.URL.Path, req.URL.RawQuery)
	if err != nil {
		return 0, nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.selected == "" {
		s.unmatched = append(s.unmatched, Unmatched{Request: key})

		return 0, nil, fmt.Errorf("the stub has no fixed file for the request %s: no scenario is selected", key)
	}

	scenario := s.scenarios[s.selected]

	index, ok := scenario.byRequest[key]
	if !ok {
		s.unmatched = append(s.unmatched, Unmatched{Scenario: s.selected, Request: key})

		return 0, nil, fmt.Errorf("the stub has no fixed file for the request %s in the scenario %s", key, s.selected)
	}

	route := scenario.Routes[index]
	next := min(s.served[index], len(route.bodies)-1)
	s.served[index]++

	return route.Status, route.bodies[next], nil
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
