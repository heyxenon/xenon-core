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
	e, ok := entryNamed(name)
	if !ok || e.InputSchema == nil {
		return nil
	}
	// The catalogue holds the schema as decoded JSON; a second trip through
	// JSON gives a jsonschema.Schema.
	raw, err := json.Marshal(e.InputSchema)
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
			return fmt.Sprintf("There is no argument called %s; it takes %s.", name, argumentNames(schema))
		}
		if !fits(property, args[name]) {
			if problem := listProblem(name, property, args[name]); problem != "" {
				return problem
			}
			return rule(name, property, args[name])
		}
	}
	return ""
}

// argumentNames names a tool's arguments, as a model given only its name
// and first sentence guesses them.
func argumentNames(schema *jsonschema.Schema) string {
	names := slices.Sorted(maps.Keys(schema.Properties))
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

// listProblem says what is wrong with a list argument: that it's empty, or
// which item doesn't fit and why. It gives "" for anything else.
func listProblem(name string, list *jsonschema.Schema, value any) string {
	items, ok := value.([]any)
	if !ok || list.Items == nil {
		return ""
	}
	words := itemsOf(name)
	if len(items) == 0 && list.MinItems != nil && *list.MinItems == 1 {
		return words.none()
	}
	for i, item := range items {
		if !fits(list.Items, item) {
			return itemProblem(words.label(i), words.noun, list.Items, item)
		}
	}
	return ""
}

// listItems words the items of a list argument: those of steps are each a
// "step", while those of a name that isn't a plural, such as pattern, are
// each an "item".
type listItems struct {
	list   string // the argument's name, e.g. "steps"
	noun   string // one of its items, e.g. "step"
	plural bool   // whether list is noun with an s
}

func itemsOf(list string) listItems {
	noun, plural := strings.CutSuffix(list, "s")
	if !plural {
		noun = "item"
	}
	return listItems{list: list, noun: noun, plural: plural}
}

// label names one item, e.g. "Step 2", or "Item 2 of pattern".
func (l listItems) label(i int) string {
	if l.plural {
		return fmt.Sprintf("%s%s %d", strings.ToUpper(l.noun[:1]), l.noun[1:], i+1)
	}
	return fmt.Sprintf("Item %d of %s", i+1, l.list)
}

// none asks for an item in an empty list, e.g. "Give at least one step."
func (l listItems) none() string {
	if l.plural {
		return fmt.Sprintf("Give at least one %s.", l.noun)
	}
	return fmt.Sprintf("Give at least one item in %s.", l.list)
}

// itemProblem says why one item of a list doesn't fit, e.g. "Step 1 has
// swipe and tap; give each step just one."
func itemProblem(label, one string, schema *jsonschema.Schema, item any) string {
	object, ok := item.(map[string]any)
	if !ok {
		return rule(label, schema, item)
	}
	keys := slices.Sorted(maps.Keys(object))
	switch {
	case schema.MinProperties != nil && len(keys) < *schema.MinProperties:
		return fmt.Sprintf("%s is empty.", label)
	case schema.MaxProperties != nil && *schema.MaxProperties == 1 && len(keys) > 1:
		return fmt.Sprintf("%s has %s; give each %s just one.", label, joined(keys, "and"), one)
	}
	// Each entry's value against what that entry takes, e.g. text for tap.
	for _, key := range keys {
		want := schema.AdditionalProperties
		if property, ok := schema.Properties[key]; ok {
			want = property
		}
		if want != nil && !fits(want, object[key]) {
			return fmt.Sprintf("%s's %s takes %s.", label, key, takes(want, object[key]))
		}
	}
	return rule(label, schema, item)
}

// fits checks one argument against its own part of the schema.
func fits(property *jsonschema.Schema, value any) bool {
	resolved, err := property.Resolve(nil)
	return err == nil && resolved.Validate(value) == nil
}

// rule says what an argument takes, e.g. "x is 0 to 1000."
func rule(name string, p *jsonschema.Schema, value any) string {
	return fmt.Sprintf("%s is %s.", name, takes(p, value))
}

// takes says in words what a schema allows, e.g. "0 to 1000". For a value of
// the wrong kind, such as "x" for a number, it names the kind.
func takes(p *jsonschema.Schema, value any) string {
	switch {
	case len(p.Enum) > 0:
		return oneOf(p.Enum)
	case !fits(&jsonschema.Schema{Type: p.Type}, value):
		return kind(p.Type)
	case p.Minimum != nil && p.Maximum != nil:
		return fmt.Sprintf("%v to %v", *p.Minimum, *p.Maximum)
	case p.Minimum != nil:
		return fmt.Sprintf("at least %v", *p.Minimum)
	case p.Maximum != nil:
		return fmt.Sprintf("at most %v", *p.Maximum)
	}
	return kind(p.Type)
}

// kind names a JSON Schema type in words, e.g. "a whole number".
func kind(schemaType string) string {
	kinds := map[string]string{
		"integer": "a whole number",
		"number":  "a number",
		"boolean": "true or false",
		"array":   "a list",
		"object":  "an object",
	}
	if words, ok := kinds[schemaType]; ok {
		return words
	}
	return "text"
}

// oneOf lists values as "up, down, left or right".
func oneOf(values []any) string {
	words := make([]string, len(values))
	for i, v := range values {
		words[i] = fmt.Sprint(v)
	}
	return joined(words, "or")
}

// joined lists words as "swipe, tap and type", with last joining the last two.
func joined(words []string, last string) string {
	if len(words) == 1 {
		return words[0]
	}
	return strings.Join(words[:len(words)-1], ", ") + " " + last + " " + words[len(words)-1]
}
