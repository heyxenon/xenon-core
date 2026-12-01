package plugins

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/adhocore/gronx"
	"github.com/dop251/goja"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// runMost is how long one run may take.
const runMost = 2 * time.Minute

// Run runs each plugin that is on when its time comes, through tools, until
// ctx ends.
func (p *Plugins) Run(ctx context.Context, tools mcp.Transport) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	last := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			p.runDue(ctx, tools, last, now)
			last = now
		}
	}
}

// runDue starts each plugin that is on and was due between since and now.
func (p *Plugins) runDue(ctx context.Context, tools mcp.Transport, since, now time.Time) {
	list, err := p.List()
	if err != nil {
		return
	}
	for _, plugin := range list {
		if plugin.On && due(plugin.When, since.In(p.Zone), now) {
			go p.runOnce(ctx, tools, plugin)
		}
	}
}

// due reports whether when came after since and by now.
func due(when string, since, now time.Time) bool {
	next, err := gronx.NextTickAfter(when, since, false)
	return err == nil && !next.After(now)
}

// runOnce runs a plugin and keeps why it failed, or that it didn't.
func (p *Plugins) runOnce(ctx context.Context, tools mcp.Transport, plugin Plugin) {
	problem := ""
	if err := run(ctx, tools, plugin); err != nil {
		problem = err.Error()
	}
	if problem != plugin.Problem {
		p.change(plugin.Name, func(kept *Plugin) { kept.Problem = problem })
	}
}

// run runs a plugin's code, which reaches the device only through
// xenon.call, and only to the plugin's own tools.
func run(ctx context.Context, tools mcp.Transport, plugin Plugin) error {
	ctx, cancel := context.WithTimeout(ctx, runMost)
	defer cancel()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "xenon"}, nil).Connect(ctx, tools, nil)
	if err != nil {
		return err
	}
	defer session.Close()
	vm := goja.New()
	stop := context.AfterFunc(ctx, func() { vm.Interrupt("Stopped after two minutes.") })
	defer stop()
	call := func(tool string, args map[string]any) any {
		answer, err := callTool(ctx, session, plugin, tool, args)
		if err != nil {
			panic(vm.NewGoError(err))
		}
		return answer
	}
	if err := vm.Set("xenon", map[string]any{"call": call}); err != nil {
		return err
	}
	_, err = vm.RunString(plugin.Code)
	return plainError(err)
}

// callTool runs one of the plugin's tools: its structured answer, or else
// its text.
func callTool(ctx context.Context, session *mcp.ClientSession, plugin Plugin, tool string, args map[string]any) (any, error) {
	if !slices.Contains(plugin.Tools, tool) {
		return nil, fmt.Errorf("%s isn't one of the tools %s may use.", tool, plugin.Title)
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return nil, err
	}
	var text []string
	for _, c := range result.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			text = append(text, t.Text)
		}
	}
	if result.IsError {
		return nil, fmt.Errorf("%s: %s", tool, strings.Join(text, " "))
	}
	if result.StructuredContent != nil {
		return result.StructuredContent, nil
	}
	return strings.Join(text, "\n"), nil
}

// plainError is what went wrong in a run, without goja's stack.
func plainError(err error) error {
	var stopped *goja.InterruptedError
	var thrown *goja.Exception
	switch {
	case errors.As(err, &stopped):
		return fmt.Errorf("%v", stopped.Value())
	case errors.As(err, &thrown):
		if inner := thrown.Unwrap(); inner != nil {
			return inner
		}
		return errors.New(thrown.Value().String())
	}
	return err
}
