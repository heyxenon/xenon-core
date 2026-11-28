package bind

import "github.com/heyxenon/xenon/libxenon/thinking"

// source is one way this device can answer, as the Model page lists it.
type source struct {
	ID       string `json:"id"`       // e.g. "cloud:claude-opus-5-5"
	Kind     string `json:"kind"`     // "cloud"
	Provider string `json:"provider"` // as the call "model" takes it
	Name     string `json:"name"`     // what the page shows, e.g. "Claude Opus 5.5"
	Model    string `json:"model"`    // the name the call "model" takes
	State    string `json:"state"`    // "ready" or "failed"
	Why      string `json:"why,omitempty"`
	InUse    bool   `json:"inUse"`
}

// using is the model this device answers with, or the one it couldn't.
type using struct {
	model thinking.Model
	state string // "ready" or "failed"
	why   string // with "failed"
}

// sourcesOf lists the model in use, if there is one.
func sourcesOf(use using) []source {
	if use.model.Name == "" {
		return []source{}
	}
	return []source{{
		ID: "cloud:" + use.model.Name, Kind: "cloud", Provider: use.model.Provider,
		Name: modelName(use.model.Provider, use.model.Name), Model: use.model.Name,
		State: use.state, Why: use.why, InUse: true,
	}}
}

// modelName is how the page names a model: its name in the list of models,
// or else its ID.
func modelName(provider, id string) string {
	for _, p := range thinking.Models() {
		if string(p.ID) != provider {
			continue
		}
		for _, m := range p.Models {
			if m.ID == id {
				return m.Name
			}
		}
	}
	return id
}

// sources answers the call "sources" with the list of sources.
func (x *Xenon) sources() (string, error) {
	return reply(sourcesOf(x.inUse()), nil)
}

// tellSources tells the app the list of sources, which changed.
func (x *Xenon) tellSources() {
	x.send("sources", sourcesOf(x.inUse()))
}

// inUse is the model this device answers with and how it is.
func (x *Xenon) inUse() using {
	x.mu.Lock()
	defer x.mu.Unlock()
	use := using{model: x.model, state: "ready"}
	if x.agentErr != nil {
		use.state, use.why = "failed", x.agentErr.Error()
	}
	return use
}
