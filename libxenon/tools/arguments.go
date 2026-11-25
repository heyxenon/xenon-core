package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// plainArguments rewords go-sdk's check of a tool's arguments. go-sdk checks
// them against the tool's schema before the tool runs, and words what's
// wrong in JSON Schema terms ("maximum: 1500/1 is greater than 1000.000000");
// this says instead what the argument takes ("x is 0 to 1000.").
func plainArguments(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		res, err := next(ctx, method, req)
		if err != nil {
			return res, err
		}
		result, ok := res.(*mcp.CallToolResult)
		if !ok || !result.IsError || !strings.HasPrefix(firstText(result), `validating "arguments"`) {
			return res, nil
		}
		call := req.(*mcp.CallToolRequest).Params
		if problem := argumentProblem(schemaOf(call.Name), call.Arguments); problem != "" {
			result.Content = []mcp.Content{&mcp.TextContent{Text: problem}}
		}
		return result, nil
	}
}

func firstText(result *mcp.CallToolResult) string {
	if len(result.Content) == 0 {
		return ""
	}
	text, _ := result.Content[0].(*mcp.TextContent)
	if text == nil {
		return ""
	}
	return text.Text
}

// schemaOf is a tool's input schema from the catalogue, or nil if the
// catalogue gives none, as for a tool without arguments.
func schemaOf(name string) *jsonschema.Schema {
	i := slices.IndexFunc(catalogue, func(e entry) bool { return e.Name == name })
	if i < 0 || catalogue[i].InputSchema == nil {
		return nil
	}
	// The catalogue holds the schema as decoded JSON; a second trip through
	// JSON gives a jsonschema.Schema.
	raw, err := json.Marshal(catalogue[i].InputSchema)
	if err != nil {
		return nil
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(raw, &schema); err != nil {
		return nil
	}
	return &schema
}

// argumentProblem says in a sentence what is wrong with a tool's arguments,
// or "" if it can't tell.
func argumentProblem(schema *jsonschema.Schema, raw json.RawMessage) string {
	var args map[string]any
	if schema == nil || json.Unmarshal(raw, &args) != nil {
		return ""
	}
	for _, name := range schema.Required {
		if _, ok := args[name]; !ok {
			return fmt.Sprintf("%s is missing.", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(args)) {
		property, ok := schema.Properties[name]
		if !ok {
			return fmt.Sprintf("There is no argument called %s.", name)
		}
		if !fits(property, args[name]) {
			return rule(name, property)
		}
	}
	return ""
}

// fits checks one argument against its own part of the schema.
func fits(property *jsonschema.Schema, value any) bool {
	resolved, err := property.Resolve(nil)
	return err == nil && resolved.Validate(value) == nil
}

// rule says what an argument takes, e.g. "x is 0 to 1000."
func rule(name string, p *jsonschema.Schema) string {
	switch {
	case len(p.Enum) > 0:
		return fmt.Sprintf("%s is %s.", name, oneOf(p.Enum))
	case p.Minimum != nil && p.Maximum != nil:
		return fmt.Sprintf("%s is %v to %v.", name, *p.Minimum, *p.Maximum)
	case p.Minimum != nil:
		return fmt.Sprintf("%s is at least %v.", name, *p.Minimum)
	case p.Maximum != nil:
		return fmt.Sprintf("%s is at most %v.", name, *p.Maximum)
	}
	kinds := map[string]string{
		"integer": "a whole number",
		"number":  "a number",
		"boolean": "true or false",
		"array":   "a list",
		"object":  "an object",
	}
	if kind, ok := kinds[p.Type]; ok {
		return fmt.Sprintf("%s is %s.", name, kind)
	}
	return fmt.Sprintf("%s is text.", name)
}

// oneOf lists values as "up, down, left or right".
func oneOf(values []any) string {
	words := make([]string, len(values))
	for i, v := range values {
		words[i] = fmt.Sprint(v)
	}
	if len(words) == 1 {
		return words[0]
	}
	return strings.Join(words[:len(words)-1], ", ") + " or " + words[len(words)-1]
}
