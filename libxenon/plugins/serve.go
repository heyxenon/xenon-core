package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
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
// plugin that is on and lists notify posts one.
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
	switch {
	case !plugin.On:
		http.Error(w, fmt.Sprintf("%s is off.", plugin.Title), http.StatusConflict)
		return
	case !slices.Contains(plugin.Tools, "notify"):
		http.Error(w, fmt.Sprintf("notify isn't one of the tools %s may use.", plugin.Title), http.StatusForbidden)
		return
	}
	posted, err := p.notifyFor(name, args)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest) // a notice the model can fix
		return
	}
	reply(w, posted, nil)
}

// reply writes v as JSON, or err as the call's failure.
func reply(w http.ResponseWriter, v any, err error) {
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	json.NewEncoder(w).Encode(v)
}
