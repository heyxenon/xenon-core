package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	"github.com/heyxenon/xenon/libxenon/network"
)

// Routes adds to routes what the other devices call on this one, so the
// person can see and switch this device's plugins from any of theirs.
func (p *Plugins) Routes(routes *http.ServeMux) {
	routes.HandleFunc("GET /plugins", p.serveList)
	routes.HandleFunc("PUT /plugins/{name}/on", p.serveOn)
	routes.HandleFunc("POST /plugins/{name}/run", p.serveRun)
	routes.HandleFunc("DELETE /plugins/{name}", p.serveRemove)
	routes.HandleFunc("GET /plugins/{name}/runs", p.serveRuns)
	routes.HandleFunc("POST /plugins/{name}/notices", p.serveNotice)
	routes.HandleFunc("POST /plugins/{name}/drafts", p.serveDraft)
	routes.HandleFunc("POST /plugins/signal", p.serveSignal)
}

func (p *Plugins) serveList(w http.ResponseWriter, _ *http.Request) {
	list, err := p.List()
	answer(w, list, err)
}

func (p *Plugins) serveOn(w http.ResponseWriter, r *http.Request) {
	var on bool
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64)).Decode(&on); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	answer(w, struct{}{}, p.SetOn(r.PathValue("name"), on))
}

func (p *Plugins) serveRun(w http.ResponseWriter, r *http.Request) {
	// The run outlives the call that asked for it.
	answer(w, struct{}{}, p.RunNow(context.WithoutCancel(r.Context()), r.PathValue("name")))
}

func (p *Plugins) serveRemove(w http.ResponseWriter, r *http.Request) {
	answer(w, struct{}{}, p.Remove(r.PathValue("name")))
}

func (p *Plugins) serveRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := p.Runs(r.PathValue("name"))
	answer(w, runs, err)
}

// serveNotice posts the notice of a plugin kept here whose model answered on
// the calling device, so the answer comes back to the plugin here. Only a
// plugin that lists notify posts one.
func (p *Plugins) serveNotice(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	args := map[string]any{}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&args); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	plugin, err := p.Get(name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if !slices.Contains(plugin.Tools, "notify") {
		http.Error(w, fmt.Sprintf("notify isn't one of the tools %s may use.", plugin.Title), http.StatusForbidden)
		return
	}
	posted, err := p.notifyFor(name, args)
	answer(w, posted, err)
}

// serveDraft posts the reply that a model on the calling device drafted for
// a plugin kept here, so its Send replies here, where the notice came.
func (p *Plugins) serveDraft(w http.ResponseWriter, r *http.Request) {
	var in struct{ Key, Text string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	plugin, err := p.Get(r.PathValue("name"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if !slices.Contains(plugin.Tools, "act_on_notice") {
		http.Error(w, fmt.Sprintf("act_on_notice isn't one of the tools %s may use.", plugin.Title), http.StatusForbidden)
		return
	}
	posted, err := p.draftFor(limits{Plugin: plugin.Name, Title: plugin.Title, Draft: in.Key}, map[string]any{"text": in.Text})
	answer(w, posted, err)
}

func (p *Plugins) serveSignal(w http.ResponseWriter, r *http.Request) {
	var s Signal
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&s); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.From = network.Caller(r)
	answer(w, struct{}{}, p.Hear(r.Context(), s))
}

func answer(w http.ResponseWriter, v any, err error) {
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	json.NewEncoder(w).Encode(v)
}
