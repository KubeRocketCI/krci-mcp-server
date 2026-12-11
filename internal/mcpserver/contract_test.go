package mcpserver_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

var operations = map[string]struct{ method, path string }{
	"krci_list_pipeline_runs":    {"get", "/v1/pipelineruns"},
	"krci_get_pipeline_run":      {"get", "/v1/pipelineruns/{name}"},
	"krci_get_pipeline_run_logs": {"get", "/v1/pipelineruns/{name}/logs"},
	"krci_start_build":           {"post", "/v1/pipelineruns/build"},
}

type fieldSchema struct {
	Type string `json:"type"`
	Enum []any  `json:"enum"`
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
			Schema struct {
				Properties map[string]fieldSchema `json:"properties"`
				Required   []string               `json:"required"`
			} `json:"schema"`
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
		}

		for _, field := range contractRequired {
			if !slices.Contains(input.Required, field) {
				t.Errorf("tool %s: the contract requires %s, the tool input does not", name, field)
			}
		}
	}
}
