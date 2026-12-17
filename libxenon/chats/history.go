package chats

import (
	"context"
	"errors"
	"slices"
	"time"

	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"

	"github.com/heyxenon/xenon-core/libxenon/thinking"
)

// Entry is a stored event as the apps show it in a chat's history: what
// the person said, which may be several messages sent while a turn ran, or
// a step of xenon's answer.
type Entry struct {
	ID     string        `json:"id"`     // the event's
	Author string        `json:"author"` // "user" or "xenon"
	At     time.Time     `json:"at"`
	Device string        `json:"device"` // the device that stored it
	Parts  []*genai.Part `json:"parts"`  // its text, thoughts and tool calls
	// Stopped is set on a reply that was stopped: it holds what the reply
	// had written by then.
	Stopped bool `json:"stopped,omitempty"`
}

// History lists what chat holds, as the apps show it: nothing yet for a
// chat whose first message waits for its turn.
func (c *Chats) History(ctx context.Context, chat string) ([]Entry, error) {
	entries := []Entry{}
	s, err := c.get(ctx, chat, 0)
	if errors.Is(err, session.ErrNotFound) {
		return entries, nil
	}
	if err != nil {
		return nil, err
	}
	for e := range s.Events().All() {
		if entry, ok := shown(e); ok {
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

// shown is how the apps show a stored event, if they show it: what the
// person said, or what xenon wrote, thought and called. Tool results and
// compaction's summaries are for the model only.
func shown(e *session.Event) (Entry, bool) {
	var parts []*genai.Part
	switch e.Author {
	case "user":
		for _, m := range thinking.Said(e) {
			parts = append(parts, &genai.Part{Text: m.Text})
		}
	case thinking.AppName:
		parts = written(e.Content)
	}
	if len(parts) == 0 {
		return Entry{}, false
	}
	return Entry{ID: e.ID, Author: e.Author, At: e.Timestamp, Device: deviceOf(e), Parts: parts, Stopped: thinking.Stopped(e)}, true
}

// written keeps the parts of xenon's content that the apps show, without
// what only the model needs, such as thought signatures. Text written with
// a tool call shows as a thought: it is the model at work, not its reply.
func written(content *genai.Content) []*genai.Part {
	if content == nil {
		return nil
	}
	working := slices.ContainsFunc(content.Parts, func(p *genai.Part) bool { return p.FunctionCall != nil })
	var parts []*genai.Part
	for _, p := range content.Parts {
		switch {
		case p.FunctionCall != nil:
			call := &genai.FunctionCall{Name: p.FunctionCall.Name, Args: p.FunctionCall.Args}
			parts = append(parts, &genai.Part{FunctionCall: call})
		case p.Text != "":
			parts = append(parts, &genai.Part{Text: p.Text, Thought: p.Thought || working})
		}
	}
	return parts
}
