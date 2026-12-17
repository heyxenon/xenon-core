package chats

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
)

// Routes adds to routes what the other devices call on this one for the chats.
func (c *Chats) Routes(routes *http.ServeMux) {
	routes.HandleFunc("GET /chats/{chat}/summary", c.serveSummary)
	routes.HandleFunc("GET /chats/{chat}/events", c.serveEvents)
	routes.HandleFunc("GET /chats/{chat}/pictures/{hash}", c.servePicture)
	routes.HandleFunc("POST /chats/{chat}/messages", c.serveMessage)
	routes.HandleFunc("POST /chats/{chat}/stop", c.serveStop)
	routes.HandleFunc("DELETE /chats/{chat}/queue/{message}", c.serveUnqueue)
	routes.HandleFunc("POST /chats/pull", c.servePull)
}

func (c *Chats) serveSummary(w http.ResponseWriter, r *http.Request) {
	s, err := c.summary(r.Context(), r.PathValue("chat"))
	network.Reply(w, s, err)
}

func (c *Chats) serveEvents(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if !query.Has("writer") {
		http.Error(w, errUpdate.Error(), http.StatusBadRequest)
		return
	}
	var after time.Time
	if s := query.Get("after"); s != "" {
		var err error
		if after, err = time.Parse(time.RFC3339Nano, s); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	events, err := c.eventsBy(r.Context(), r.PathValue("chat"), query.Get("writer"), after)
	network.Reply(w, events, err)
}

func (c *Chats) serveMessage(w http.ResponseWriter, r *http.Request) {
	var f Forwarded
	if err := network.Decode(w, r, &f); err != nil || f.Message.Chat != r.PathValue("chat") ||
		f.Message.ID == "" || strings.TrimSpace(f.Message.Text) == "" {
		http.Error(w, (&words.Word{Key: "chat.not_a_message"}).Error(), http.StatusBadRequest)
		return
	}
	if c.outdatedPeer(network.Caller(r), f.Protocol) {
		http.Error(w, errUpdate.Error(), http.StatusBadRequest)
		return
	}
	receipt, err := c.receive(r.Context(), network.Caller(r), f)
	network.Reply(w, receipt, err)
}

func (c *Chats) serveStop(w http.ResponseWriter, r *http.Request) {
	c.stopHere(r.PathValue("chat"))
	network.Reply(w, struct{}{}, nil)
}

func (c *Chats) serveUnqueue(w http.ResponseWriter, r *http.Request) {
	network.Reply(w, struct{}{}, c.unqueueHere(r.Context(), r.PathValue("chat"), r.PathValue("message")))
}

func (c *Chats) servePull(w http.ResponseWriter, r *http.Request) {
	var theirs Copies
	if network.Decode(w, r, &theirs) != nil || c.outdatedPeer(network.Caller(r), theirs.Protocol) {
		http.Error(w, errUpdate.Error(), http.StatusBadRequest)
		return
	}
	ctx, cancel := detached(r)
	defer cancel()
	network.Reply(w, struct{}{}, c.catchUpAll(ctx, c.joined(), network.Caller(r), theirs.Chats))
}

// detached is a context for catching up with the caller of r that lasts
// even if the caller stops waiting, so a catch-up isn't cut off halfway.
func detached(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), catchUpWait)
}
