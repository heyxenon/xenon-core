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
// it newly summarized: those in its time range that no earlier compaction
// within that range did. Events merged in later from another device within
// its range then still reach the model.
const coversKey = "covers"

// newlyCovers lists the IDs of the events compaction e newly summarized, or
// nil when it doesn't say.
func newlyCovers(e *session.Event) []string {
	ids, ok := e.CustomMetadata[coversKey].([]any) // as JSON gives it back
	if !ok {
		strings, _ := e.CustomMetadata[coversKey].([]string)
		return strings
	}
	strings := []string{}
	for _, id := range ids {
		if s, ok := id.(string); ok {
			strings = append(strings, s)
		}
	}
	return strings
}

// covers lists the IDs of the events compaction e summarized, through the
// compactions of chat within its time range that it took on, or nil when it
// doesn't say.
func covers(e *session.Event, chat []*session.Event) map[string]bool {
	own := newlyCovers(e)
	if own == nil {
		return nil
	}
	all := map[string]bool{}
	for _, id := range own {
		all[id] = true
	}
	for id := range within(e, chat) {
		all[id] = true
	}
	return all
}

// within lists the IDs of the events the compactions of chat within e's
// time range newly summarized, but for e itself.
func within(e *session.Event, chat []*session.Event) map[string]bool {
	c, ids := e.Actions.Compaction, map[string]bool{}
	for _, x := range chat {
		xc := x.Actions.Compaction
		if xc == nil || x.ID == e.ID || xc.StartTimestamp.Before(c.StartTimestamp) || xc.EndTimestamp.After(c.EndTimestamp) {
			continue
		}
		for _, id := range newlyCovers(x) {
			ids[id] = true
		}
	}
	return ids
}

// SetCovers records in compaction e the events of chat it newly summarizes:
// those in its time range but for those it leaves out and those the
// compactions within its range summarized.
func SetCovers(e *session.Event, chat []*session.Event) {
	c := e.Actions.Compaction
	summarized := within(e, chat)
	left := map[session.EventRef]bool{}
	for _, ref := range c.ExcludedEvents {
		left[session.EventRef{InvocationID: ref.InvocationID, Timestamp: ref.Timestamp.UTC()}] = true
	}
	ids := []string{}
	for _, held := range chat {
		if held.Actions.Compaction != nil || held.Timestamp.Before(c.StartTimestamp) || held.Timestamp.After(c.EndTimestamp) {
			continue
		}
		if !summarized[held.ID] && !left[session.EventRef{InvocationID: held.InvocationID, Timestamp: held.Timestamp.UTC()}] {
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
	c := e.Actions.Compaction
	if c == nil {
		return e
	}
	covered := covers(e, chat)
	if covered == nil {
		return e
	}
	var merged []session.EventRef
	for _, held := range chat {
		if held.Actions.Compaction == nil && !covered[held.ID] && !held.Timestamp.Before(c.StartTimestamp) && !held.Timestamp.After(c.EndTimestamp) {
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
// they came near the cap, so the chat's next turn starts small. It runs
// between turns: a running turn's history stays as its thoughts were made
// on. Only what came before the latest turn counts, so a large turn alone
// doesn't have every turn after it compact again.
func (a *Agent) compact(ctx context.Context, chat string, limit int) error {
	events, err := a.events(ctx, chat)
	if err != nil {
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
	if cut <= 0 || tokensBefore(turns[cut:]) < limit {
		return nil
	}
	end := turns[cut].Timestamp.Add(-time.Microsecond)
	raw := slices.DeleteFunc(slices.Clone(turns[:cut]), func(e *session.Event) bool { return e.Timestamp.After(end) })
	if prior != nil {
		covered := covers(prior, events)
		raw = slices.DeleteFunc(raw, func(e *session.Event) bool { return covered[e.ID] })
	}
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

// tokensBefore is how many tokens the first request of turn, whose events
// these are, took: about what the chat held before it.
func tokensBefore(turn []*session.Event) int {
	for _, e := range turn {
		if u := e.UsageMetadata; u != nil {
			return int(u.PromptTokenCount)
		}
	}
	return 0
}
