package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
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

// serveList lists the plugins kept here for another device, without what
// their code threw, which stays on this device.
func (p *Plugins) serveList(w http.ResponseWriter, _ *http.Request) {
	list, err := p.List()
	for i := range list {
		list[i].Problem = keptHere(list[i].Problem)
	}
	network.Reply(w, list, err)
}

func (p *Plugins) serveOn(w http.ResponseWriter, r *http.Request) {
	var on bool
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64)).Decode(&on); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if network.Store && on {
		// The person turns it on here, where the app shows its code and tools first.
		network.Reply(w, struct{}{}, &words.Word{Key: "plugins.on_there"})
		return
	}
	network.Reply(w, struct{}{}, p.SetOn(r.PathValue("name"), on))
}

func (p *Plugins) serveRun(w http.ResponseWriter, r *http.Request) {
	// The run outlives the call that asked for it.
	network.Reply(w, struct{}{}, p.RunNow(context.WithoutCancel(r.Context()), r.PathValue("name")))
}

func (p *Plugins) serveRemove(w http.ResponseWriter, r *http.Request) {
	network.Reply(w, struct{}{}, p.Remove(r.PathValue("name")))
}

// serveRuns lists a plugin's runs for another device, without what its code
// threw, which stays on this device.
func (p *Plugins) serveRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := p.Runs(r.PathValue("name"))
	for i := range runs {
		runs[i].Why = keptHere(runs[i].Why)
	}
	network.Reply(w, runs, err)
}

// keptHere is why, for another device: xenon's own reasons as they are, and
// what a plugin's code threw, wrapped in plugins.why_threw, as a Word that
// says it shows only here.
func keptHere(why string) string {
	said := words.Of(why)
	if why == "" || said != nil && said.Key != "plugins.why_threw" {
		return why
	}
	return word("plugins.why_kept_here", nil)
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
	posted, err := p.notifyFor(r.Context(), name, args)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest) // a notice the model can fix
		return
	}
	network.Reply(w, posted, nil)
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
	switch {
	case !plugin.On:
		http.Error(w, fmt.Sprintf("%s is off.", plugin.Title), http.StatusConflict)
		return
	case !slices.Contains(plugin.Tools, "act_on_notice"):
		http.Error(w, fmt.Sprintf("act_on_notice isn't one of the tools %s may use.", plugin.Title), http.StatusForbidden)
		return
	}
	posted, err := p.draftFor(r.Context(), limits{Plugin: plugin.Name, Title: plugin.Title, Draft: in.Key}, map[string]any{"text": in.Text})
	network.Reply(w, posted, err)
}

func (p *Plugins) serveSignal(w http.ResponseWriter, r *http.Request) {
	var s Signal
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&s); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.From = network.Caller(r)
	network.Reply(w, struct{}{}, p.Hear(r.Context(), s))
}
