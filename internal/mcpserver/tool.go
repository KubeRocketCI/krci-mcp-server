package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/KubeRocketCI/krci-mcp-server/internal/krciapi"
)

type toolset struct {
	name  string
	tools []serverTool
}

type serverTool interface {
	add(server *mcp.Server, env toolEnv)
}

type tool[In any] struct {
	definition mcp.Tool
	rules      map[string]propertyRule
	request    func(in In) krciapi.Request
	// check refuses an input combination that the schema cannot name in its error; nil: no check.
	check func(in In) error
	// wait gives the longest wait of the call for an end status of a PipelineRun; nil: one read.
	wait func(in In) time.Duration
}

// propertyRule adds what jsonschema.For cannot read from the struct tags.
type propertyRule struct {
	enum      []any
	pattern   string
	minLength int
	maxLength int
	notEnum   []any
	minimum   *float64
	maximum   *float64
}

func (t tool[In]) add(server *mcp.Server, env toolEnv) {
	definition := t.definition
	definition.InputSchema = inputSchema[In](t.rules)

	// A host shows the annotation title when the tool has no title (go-sdk v1.9.1, mcp/protocol.go:2050).
	// Not confirmed: which hosts read the annotation title only.
	annotations := *definition.Annotations
	annotations.Title = definition.Title
	definition.Annotations = &annotations

	handler := func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		if t.check != nil {
			if err := t.check(in); err != nil {
				return nil, nil, err
			}
		}

		if t.wait != nil {
			return result(env.waitForEnd(ctx, req, t.request(in), t.wait(in)))
		}

		return result(env.client.Call(ctx, t.request(in)))
	}

	mcp.AddTool(server, &definition, handler)
}

func inputSchema[In any](rules map[string]propertyRule) *jsonschema.Schema {
	schema, err := jsonschema.For[In](nil)
	if err != nil {
		panic(fmt.Sprintf("input schema: %v", err))
	}

	for name, r := range rules {
		if _, ok := schema.Properties[name]; !ok {
			panic(fmt.Sprintf("input schema: a rule for %s, which is no input property", name))
		}

		if r.maxLength < 0 {
			panic(fmt.Sprintf("input schema: %s has the maxLength %d", name, r.maxLength))
		}

		if r.minLength < 0 {
			panic(fmt.Sprintf("input schema: %s has the minLength %d", name, r.minLength))
		}
	}

	for name, property := range schema.Properties {
		dropNull(property)

		r := rules[name]
		property.Enum = r.enum
		property.Pattern = r.pattern

		if r.minLength > 0 {
			property.MinLength = &r.minLength
		}

		if r.maxLength > 0 {
			property.MaxLength = &r.maxLength
		}

		if len(r.notEnum) > 0 {
			property.Not = &jsonschema.Schema{Enum: r.notEnum}
		}

		property.Minimum = r.minimum
		property.Maximum = r.maximum
	}

	return schema
}

// A pointer field is optional and takes no null: the contract has no null in a request.
func dropNull(property *jsonschema.Schema) {
	types := slices.DeleteFunc(property.Types, func(t string) bool { return t == "null" })
	if len(types) == 1 {
		property.Type, property.Types = types[0], nil
	} else {
		property.Types = types
	}

	if property.Items == nil {
		return
	}

	for _, item := range property.Items.Properties {
		dropNull(item)
	}
}

func result(response json.RawMessage, err error) (*mcp.CallToolResult, any, error) {
	if callErr, ok := errors.AsType[*krciapi.Error](err); ok {
		return textResult(callErr.Object, true), nil, nil
	}

	// The end of the context or a defect of the tool: the SDK makes it an isError result.
	if err != nil {
		return nil, nil, err
	}

	return textResult(response, false), nil, nil
}

func textResult(text json.RawMessage, isError bool) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: string(text)}},
		IsError: isError,
	}
}
