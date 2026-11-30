package plugins

import (
	"encoding/json"
	"net/http"
)

// Routes adds to routes what the other devices call on this one for the
// plugins kept here.
func (p *Plugins) Routes(routes *http.ServeMux) {
	routes.HandleFunc("POST /plugins/{name}/notices", p.serveNotice)
}

// serveNotice posts the notice of a plugin kept here whose model answered on
// the calling device, so the answer comes back to the plugin here.
func (p *Plugins) serveNotice(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	args := map[string]any{}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&args); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if _, err := p.Get(name); err != nil {
		answer(w, nil, err)
		return
	}
	posted, err := p.notifyFor(name, args)
	answer(w, posted, err)
}

func answer(w http.ResponseWriter, v any, err error) {
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	json.NewEncoder(w).Encode(v)
}
