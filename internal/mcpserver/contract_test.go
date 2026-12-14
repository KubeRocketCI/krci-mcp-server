package mcpserver_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

// list: the request field that holds a list of objects; the tool input fields are the fields of one item.
// Default: the tool input fields are the request fields.
var operations = map[string]struct{ method, path, list string }{
	"krci_list_pipeline_runs":    {method: "get", path: "/v1/pipelineruns"},
	"krci_get_pipeline_run":      {method: "get", path: "/v1/pipelineruns/{name}"},
	"krci_get_pipeline_run_logs": {method: "get", path: "/v1/pipelineruns/{name}/logs"},
	"krci_start_build":           {method: "post", path: "/v1/pipelineruns/build"},
	"krci_start_pipeline_run":    {method: "post", path: "/v1/pipelineruns/start"},
	"krci_stop_pipeline_run":     {method: "post", path: "/v1/pipelineruns/stop", list: "runs"},
	"krci_list_projects":         {method: "get", path: "/v1/projects"},
	"krci_get_project":           {method: "get", path: "/v1/projects/{project}"},
	"krci_list_deployments":      {method: "get", path: "/v1/deployments"},
	"krci_list_environments":     {method: "get", path: "/v1/deployments/{deployment}/environments"},
	"krci_list_branches":         {method: "get", path: "/v1/projects/{project}/branches"},
	"krci_get_branch":            {method: "get", path: "/v1/projects/{project}/branches/{branch}"},
}

type fieldSchema struct {
	Type      string        `json:"type"`
	Enum      []any         `json:"enum"`
	Pattern   string        `json:"pattern"`
	MinLength *int          `json:"minLength"`
	MaxLength *int          `json:"maxLength"`
	Items     *objectSchema `json:"items"`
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

func (o contractOperation) requestFields(list string) (fields map[string]fieldSchema, required []string, err error) {
	if list != "" {
		if o.RequestBody == nil {
			return nil, nil, errors.New("no request body")
		}

		items := o.RequestBody.Content["application/json"].Schema.Properties[list].Items
		if items == nil {
			return nil, nil, fmt.Errorf("the request field %s is no list of objects", list)
		}

		return items.Properties, items.Required, nil
	}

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

	return fields, required, nil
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

		fields, contractRequired, err := operation.requestFields(call.list)
		if err != nil {
			t.Errorf("tool %s: %s %s: %v", name, call.method, call.path, err)
			continue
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

		for field, schema := range input.Properties {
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
			if !slices.Contains(input.Required, field) {
				t.Errorf("tool %s: the contract requires %s, the tool input does not", name, field)
			}
		}
	}
}
