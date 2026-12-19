//go:build !store

package plugins

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/dop251/goja"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
)

// run runs a plugin's code, which reaches the device only through
// xenon.call, and only as l allows, and keeps what it stored once it
// succeeds.
func (p *Plugins) run(ctx context.Context, plugin Plugin, e Event, l limits) error {
	ctx, cancel := context.WithTimeout(ctx, runMost)
	defer cancel()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "xenon"}, nil).Connect(ctx, p.Tools, nil)
	if err != nil {
		return err
	}
	defer session.Close()
	vm := goja.New()
	stop := context.AfterFunc(ctx, func() { vm.Interrupt(word("plugins.stopped_long", words.Args{"minutes": int(runMost.Minutes())})) })
	defer stop()
	slow := time.AfterFunc(codeMost, func() { vm.Interrupt(word("plugins.stopped_slow", words.Args{"seconds": int(codeMost.Seconds())})) })
	defer slow.Stop()
	call := func(tool string, args map[string]any) (any, error) {
		slow.Stop()
		defer slow.Reset(codeMost)
		return p.callFor(ctx, session, l, tool, args)
	}
	data, err := p.readStorage(plugin.Name)
	if err != nil {
		return err
	}
	kept, resetErr := storageOf(data)
	storage := map[string]any{"get": kept.get, "set": kept.set, "remove": kept.remove}
	ask := func(question string, args map[string]any) (any, error) {
		slow.Stop()
		defer slow.Reset(codeMost)
		see, _ := args["see"].(string)
		then, _ := args["then"].(string)
		asked, err := p.askFor(ctx, e, l, askArgs{Question: question, See: see, Then: then})
		return map[string]any{"asked": asked}, err
	}
	signal := func(name string, args map[string]any) (any, error) {
		return call("signal", map[string]any{"name": name, "device": args["device"], "text": args["text"]})
	}
	if err := vm.Set("xenon", map[string]any{"call": call, "ask": ask, "signal": signal, "storage": storage}); err != nil {
		return err
	}
	if err := vm.Set("event", map[string]any(e)); err != nil {
		return err
	}
	if _, err := vm.RunString(plugin.Code); err != nil {
		return plainError(err)
	}
	if err := p.saveStorage(plugin.Name, kept, data); err != nil {
		return err
	}
	return resetErr
}

// plainError is what went wrong in a run, without goja's stack.
func plainError(err error) error {
	var stopped *goja.InterruptedError
	var thrown *goja.Exception
	switch {
	case errors.As(err, &stopped):
		return wordError(fmt.Sprint(stopped.Value())) // only xenon stops a run, with a Word
	case errors.As(err, &thrown):
		if inner := thrown.Unwrap(); inner != nil {
			return inner
		}
		return errors.New(thrown.Value().String())
	}
	return err
}

// get is undefined for a key never set, as for a missing property in JS.
func (s storage) get(key string) any {
	if value, ok := s[key]; ok {
		return value
	}
	return goja.Undefined()
}
