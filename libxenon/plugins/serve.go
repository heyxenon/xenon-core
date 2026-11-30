package plugins

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
)

// Routes adds to routes what the other devices call on this one for the
// plugins kept here.
func (p *Plugins) Routes(routes *http.ServeMux) {
	routes.HandleFunc("POST /plugins/{name}/notices", p.serveNotice)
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
