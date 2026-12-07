package thinking

import (
	"context"
	"slices"
	"time"

	"google.golang.org/adk/v2/session"
)

// overflowAt is how full of the context window a running turn's prompt may
// get before the turn compacts as it runs, rather than fail.
const overflowAt = 0.9

// coversKey names, in a compaction's custom metadata, the IDs of the events
// it summarized, so events merged in later from another device within its
// time range still reach the model.
const coversKey = "covers"

// Covers lists the IDs of the events compaction e summarized, or nil when
// it doesn't say.
func Covers(e *session.Event) map[string]bool {
	ids, ok := e.CustomMetadata[coversKey].([]any) // as JSON gives it back
	if !ok {
		if strings, ok := e.CustomMetadata[coversKey].([]string); ok {
			ids = make([]any, len(strings))
			for i, s := range strings {
				ids[i] = s
			}
		}
	}
	if ids == nil {
		return nil
	}
	covers := map[string]bool{}
	for _, id := range ids {
		if s, ok := id.(string); ok {
			covers[s] = true
		}
	}
	return covers
}

// SetCovers records in compaction e the events of chat it summarizes: those
// in its time range but for those it leaves out.
func SetCovers(e *session.Event, chat []*session.Event) {
	c := e.Actions.Compaction
	left := map[session.EventRef]bool{}
	for _, ref := range c.ExcludedEvents {
		left[session.EventRef{InvocationID: ref.InvocationID, Timestamp: ref.Timestamp.UTC()}] = true
	}
	ids := []string{}
	for _, held := range chat {
		if held.Actions.Compaction != nil || held.Timestamp.Before(c.StartTimestamp) || held.Timestamp.After(c.EndTimestamp) {
			continue
		}
		if !left[session.EventRef{InvocationID: held.InvocationID, Timestamp: held.Timestamp.UTC()}] {
			ids = append(ids, held.ID)
		}
	}
	if e.CustomMetadata == nil {
		e.CustomMetadata = map[string]any{}
	}
	e.CustomMetadata[coversKey] = ids
}

// LeaveOutMerged returns compaction e with the events of chat it never
// summarized, but whose times fall in its range, left out of it, so they
// reach the model. It returns e itself when there are none.
func LeaveOutMerged(e *session.Event, chat []*session.Event) *session.Event {
	c, covers := e.Actions.Compaction, Covers(e)
	if c == nil || covers == nil {
		return e
	}
	var merged []session.EventRef
	for _, held := range chat {
		if held.Actions.Compaction == nil && !covers[held.ID] && !held.Timestamp.Before(c.StartTimestamp) && !held.Timestamp.After(c.EndTimestamp) {
			merged = append(merged, session.EventRef{InvocationID: held.InvocationID, Timestamp: held.Timestamp})
		}
	}
	if len(merged) == 0 {
		return e
	}
	copied, cc := *e, *c
	cc.ExcludedEvents = slices.Concat(c.ExcludedEvents, merged)
	copied.Actions.Compaction = &cc
	return &copied
}

// compact summarizes chat's turns but its latest into one compaction once
// the latest request came near the cap, so the chat's next turn starts
// small. It runs between turns: a running turn's history stays as its
// thoughts were made on.
func (a *Agent) compact(ctx context.Context, chat string, limit int) error {
	events, err := a.events(ctx, chat)
	if err != nil || len(events) == 0 || promptTokens(events) < limit {
		return err
	}
	var prior *session.Event // the latest compaction, which the new one takes on
	var turns []*session.Event
	for _, e := range events {
		if e.Actions.Compaction == nil {
			turns = append(turns, e)
		} else if prior == nil || e.Timestamp.After(prior.Timestamp) {
			prior = e
		}
	}
	if len(turns) == 0 {
		return nil
	}
	latest := turns[len(turns)-1].InvocationID
	cut := slices.IndexFunc(turns, func(e *session.Event) bool { return e.InvocationID == latest })
	if cut <= 0 {
		return nil
	}
	end := turns[cut].Timestamp.Add(-time.Microsecond)
	raw := slices.DeleteFunc(slices.Clone(turns[:cut]), func(e *session.Event) bool { return e.Timestamp.After(end) })
	covered := map[string]bool{}
	if prior != nil {
		covered = Covers(prior)
	}
	raw = slices.DeleteFunc(raw, func(e *session.Event) bool { return covered[e.ID] })
	if len(raw) < 2 {
		return nil
	}
	start := raw[0].Timestamp
	summarize := raw
	if prior != nil {
		if earlier := prior.Actions.Compaction.StartTimestamp; earlier.Before(start) {
			start = earlier
		}
		summarize = slices.Concat([]*session.Event{prior}, raw)
	}
	result, err := a.summarizer.SummarizeEvents(ctx, summarize)
	if err != nil || result.Content == nil {
		return err
	}
	got, err := a.config.Chats.Get(ctx, &session.GetRequest{AppName: AppName, UserID: UserID, SessionID: chat})
	if err != nil {
		return err
	}
	summary := session.NewEvent(ctx, "")
	summary.Author = "user" // as ADK authors a summary: context, not something the agent said
	summary.Actions.Compaction = &session.EventCompaction{StartTimestamp: start, EndTimestamp: end, CompactedContent: result.Content}
	summary.UsageMetadata = result.Usage
	return a.config.Chats.AppendEvent(ctx, got.Session, summary)
}

// promptTokens is how many tokens the latest request and its reply took,
// about what the next request starts from.
func promptTokens(events []*session.Event) int {
	for _, e := range slices.Backward(events) {
		if u := e.UsageMetadata; u != nil && e.Actions.Compaction == nil {
			return int(u.PromptTokenCount + u.CandidatesTokenCount)
		}
	}
	return 0
}
