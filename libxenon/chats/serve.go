package chats

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/heyxenon/xenon/libxenon/network"
)

// Routes adds to routes what the other devices call on this one for the chats.
func (c *Chats) Routes(routes *http.ServeMux) {
	routes.HandleFunc("GET /chats", c.serveSummaries)
	routes.HandleFunc("GET /chats/{chat}/events", c.serveEvents)
	routes.HandleFunc("POST /chats/{chat}/news", c.serveNews)
	routes.HandleFunc("POST /chats/{chat}/step", c.serveStep)
	routes.HandleFunc("POST /chats/{chat}/messages", c.serveMessage)
	routes.HandleFunc("POST /chats/{chat}/stop", c.serveStop)
	routes.HandleFunc("DELETE /chats/{chat}/queue/{message}", c.serveUnqueue)
	routes.HandleFunc("POST /chats/pull", c.servePull)
}

func (c *Chats) serveSummaries(w http.ResponseWriter, r *http.Request) {
	all, err := c.summaries(r.Context())
	answer(w, all, err)
}

func (c *Chats) serveEvents(w http.ResponseWriter, r *http.Request) {
	var since time.Time
	if s := r.URL.Query().Get("since"); s != "" {
		var err error
		if since, err = time.Parse(time.RFC3339Nano, s); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	events, err := c.eventsSince(r.Context(), r.PathValue("chat"), since)
	answer(w, events, err)
}

func (c *Chats) serveNews(w http.ResponseWriter, r *http.Request) {
	var news News
	if err := decode(w, r, &news); err != nil || news.Summary.Chat != r.PathValue("chat") {
		http.Error(w, "That isn't news of this chat.", http.StatusBadRequest)
		return
	}
	ctx, cancel := detached(r)
	defer cancel()
	answer(w, struct{}{}, c.hear(ctx, network.Caller(r), news))
}

func (c *Chats) serveStep(w http.ResponseWriter, r *http.Request) {
	var s relayedStep
	if err := decode(w, r, &s); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	c.takeStep(r.Context(), r.PathValue("chat"), network.Caller(r), s)
	answer(w, struct{}{}, nil)
}

func (c *Chats) serveMessage(w http.ResponseWriter, r *http.Request) {
	var f Forwarded
	if err := decode(w, r, &f); err != nil || f.Message.Chat != r.PathValue("chat") ||
		f.Message.ID == "" || strings.TrimSpace(f.Message.Text) == "" {
		http.Error(w, "That isn't a message for this chat.", http.StatusBadRequest)
		return
	}
	receipt, err := c.receive(r.Context(), network.Caller(r), f)
	answer(w, receipt, err)
}

func (c *Chats) serveStop(w http.ResponseWriter, r *http.Request) {
	c.stopHere(r.PathValue("chat"))
	answer(w, struct{}{}, nil)
}

func (c *Chats) serveUnqueue(w http.ResponseWriter, r *http.Request) {
	answer(w, struct{}{}, c.unqueueHere(r.Context(), r.PathValue("chat"), r.PathValue("message")))
}

func (c *Chats) servePull(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := detached(r)
	defer cancel()
	answer(w, struct{}{}, c.pullFrom(ctx, network.Caller(r)))
}

// detached is a context for catching up with the caller of r that lasts
// even if the caller stops waiting, so a catch-up isn't cut off halfway.
func detached(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), catchUpWait)
}

// maxBody bounds what a peer sends in one call: news, a step or a message.
const maxBody = 1 << 20

// decode reads r's JSON body into v, if it isn't over maxBody.
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(v)
}

func answer(w http.ResponseWriter, v any, err error) {
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	json.NewEncoder(w).Encode(v)
}
