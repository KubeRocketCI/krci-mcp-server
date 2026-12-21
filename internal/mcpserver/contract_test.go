package mcpserver_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

// set: the request fields that the tool sets itself; no tool input field has their names.
// own: the tool input fields that the server reads itself and does not send.
var operations = map[string]struct {
	method, path string
	set          []string
	own          []string
}{
	"krci_list_pipeline_runs":    {method: "get", path: "/v1/pipelineruns"},
	"krci_get_pipeline_run":      {method: "get", path: "/v1/pipelineruns/{name}", own: []string{"waitSeconds"}},
	"krci_get_pipeline_run_logs": {method: "get", path: "/v1/pipelineruns/{name}/logs"},
	"krci_start_build":           {method: "post", path: "/v1/projects/{project}/branches/{branch}/builds"},
	"krci_create_branch":         {method: "post", path: "/v1/projects/{project}/branches"},
	"krci_start_pipeline_run":    {method: "post", path: "/v1/pipelineruns"},
	"krci_rerun_pipeline_run":    {method: "post", path: "/v1/pipelineruns/{name}/reruns"},
	"krci_stop_pipeline_run":     {method: "patch", path: "/v1/pipelineruns/{name}", set: []string{"state"}},
	"krci_list_projects":         {method: "get", path: "/v1/projects"},
	"krci_get_project":           {method: "get", path: "/v1/projects/{project}"},
	"krci_list_deployments":      {method: "get", path: "/v1/deployments"},
	"krci_list_environments":     {method: "get", path: "/v1/deployments/{deployment}/environments"},
	"krci_list_environment_projects": {
		method: "get", path: "/v1/deployments/{deployment}/environments/{environment}/projects",
	},
	"krci_start_deploy":        {method: "post", path: "/v1/deployments/{deployment}/environments/{environment}/deploys"},
	"krci_list_branches":       {method: "get", path: "/v1/projects/{project}/branches"},
	"krci_find_branches":       {method: "get", path: "/v1/branches"},
	"krci_get_branch":          {method: "get", path: "/v1/projects/{project}/branches/{branch}"},
	"krci_get_sca":             {method: "get", path: "/v1/projects/{project}/branches/{branch}/sca"},
	"krci_list_sca_findings":   {method: "get", path: "/v1/projects/{project}/branches/{branch}/sca/findings"},
	"krci_list_sca_components": {method: "get", path: "/v1/projects/{project}/branches/{branch}/sca/components"},

	"krci_get_sonar_project":      {method: "get", path: "/v1/sonar/projects/{projectKey}"},
	"krci_get_sonar_quality_gate": {method: "get", path: "/v1/sonar/projects/{projectKey}/quality-gate"},
	"krci_list_sonar_issues":      {method: "get", path: "/v1/sonar/projects/{projectKey}/issues"},
}

type fieldSchema struct {
	Type      string `json:"type"`
	Enum      []any  `json:"enum"`
	Pattern   string `json:"pattern"`
	MinLength *int   `json:"minLength"`
	MaxLength *int   `json:"maxLength"`
}

type objectSchema struct {
	Properties map[string]fieldSchema `json:"properties"`
	Required   []string               `json:"required"`
}

type contractOperation struct {
	Parameters []struct {
		Name     string      `json:"name"`
		In       string      `json:"in"`
		Required bool        `json:"required"`
		Schema   fieldSchema `json:"schema"`
	} `json:"parameters"`
	RequestBody *struct {
		Content map[string]struct {
			Schema objectSchema `json:"schema"`
		} `json:"content"`
	} `json:"requestBody"`
}

func (o contractOperation) requestFields() (fields map[string]fieldSchema, required []string) {
	fields = map[string]fieldSchema{}

	for _, parameter := range o.Parameters {
		fields[parameter.Name] = parameter.Schema
		if parameter.Required {
			required = append(required, parameter.Name)
		}
	}

	if o.RequestBody != nil {
		body := o.RequestBody.Content["application/json"].Schema
		maps.Copy(fields, body.Properties)

		required = append(required, body.Required...)
	}

	return fields, required
}

func lengthText(length *int) string {
	if length == nil {
		return "none"
	}

	return strconv.Itoa(*length)
}

func contractOperations(t *testing.T) map[string]map[string]contractOperation {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join("..", "krciapi", "openapi", "spec.json"))
	if err != nil {
		t.Fatal(err)
	}

	var spec struct {
		Paths map[string]map[string]contractOperation `json:"paths"`
	}
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}

	return spec.Paths
}

func TestEachToolInputFieldIsARequestFieldOfItsCallInTheContractCopy(t *testing.T) {
	t.Parallel()

	api, _ := newStubAPI(t, respondJSON(http.StatusOK, `{}`))
	tools := listTools(t, connect(t, api.URL, staticSource(t)))
	paths := contractOperations(t)

	for name, tool := range tools {
		call, ok := operations[name]
		if !ok {
			t.Errorf("tool %s has no call in the operations of this test", name)
			continue
		}

		operation, ok := paths[call.path][call.method]
		if !ok {
			t.Errorf("tool %s: the contract copy has no %s %s", name, call.method, call.path)
			continue
		}

		fields, contractRequired := operation.requestFields()

		for _, field := range call.set {
			if _, ok := fields[field]; !ok {
				t.Errorf("tool %s: the field %s that the tool sets is not a request field of %s %s",
					name, field, call.method, call.path)
			}
		}

		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}

		var input struct {
			Properties map[string]fieldSchema `json:"properties"`
			Required   []string               `json:"required"`
		}
		if err := json.Unmarshal(raw, &input); err != nil {
			t.Fatal(err)
		}

		for _, field := range call.own {
			if _, ok := input.Properties[field]; !ok {
				t.Errorf("tool %s has no input field %s", name, field)
			}

			if _, ok := fields[field]; ok {
				t.Errorf("tool %s: the field %s that the server reads itself is a request field of %s %s",
					name, field, call.method, call.path)
			}
		}

		for field, schema := range input.Properties {
			if slices.Contains(call.own, field) {
				continue
			}

			if slices.Contains(call.set, field) {
				t.Errorf("tool %s: the input field %s is a field that the tool sets", name, field)
				continue
			}

			contract, ok := fields[field]
			if !ok {
				t.Errorf("tool %s: the input field %s is not a request field of %s %s", name, field, call.method, call.path)
				continue
			}

			if schema.Type != contract.Type {
				t.Errorf("tool %s: the input field %s has the type %q, the contract %q", name, field, schema.Type, contract.Type)
			}

			if !equalJSON(t, schema.Enum, contract.Enum) {
				t.Errorf("tool %s: the input field %s has the values %v, the contract %v", name, field, schema.Enum, contract.Enum)
			}

			// A tool input field with no pattern or maxLength leaves the check to the KubeRocketCI API.
			if schema.Pattern != "" && schema.Pattern != contract.Pattern {
				t.Errorf("tool %s: the input field %s has the pattern %q, the contract %q",
					name, field, schema.Pattern, contract.Pattern)
			}

			if schema.MaxLength != nil && (contract.MaxLength == nil || *schema.MaxLength != *contract.MaxLength) {
				t.Errorf("tool %s: the input field %s has the maxLength %d, the contract %s",
					name, field, *schema.MaxLength, lengthText(contract.MaxLength))
			}

			if schema.MinLength != nil && (contract.MinLength == nil || *schema.MinLength != *contract.MinLength) {
				t.Errorf("tool %s: the input field %s has the minLength %d, the contract %s",
					name, field, *schema.MinLength, lengthText(contract.MinLength))
			}
		}

		for _, field := range contractRequired {
			if !slices.Contains(input.Required, field) && !slices.Contains(call.set, field) {
				t.Errorf("tool %s: the contract requires %s, the tool input does not", name, field)
			}
		}
	}
}
