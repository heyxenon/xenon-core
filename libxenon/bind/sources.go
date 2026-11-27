package bind

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/heyxenon/xenon/libxenon/thinking"
)

// source is one way this device can answer, as the Model page lists it: a
// model downloaded here, or the model in use.
type source struct {
	ID       string `json:"id"`       // e.g. "local:unsloth/Qwen3.5-0.8B-GGUF:Q4_0"
	Kind     string `json:"kind"`     // "local" or "cloud"
	Provider string `json:"provider"` // as the call "model" takes it
	Name     string `json:"name"`     // what the page shows, e.g. "Qwen3.5 0.8B"
	Model    string `json:"model"`    // the name the call "model" takes
	State    string `json:"state"`    // "ready", "loading" or "failed"
	Why      string `json:"why,omitempty"`
	InUse    bool   `json:"inUse"`
}

// inUse is the model chosen last, which may still be loading or have
// failed to load.
type inUse struct {
	model thinking.Model
	state string // "ready", "loading" or "failed"
	why   string // with "failed"
}

// sourcesOf lists the models downloaded here, then the model in use if it
// isn't one of them, as a cloud model or a local one still downloading.
func sourcesOf(downloaded []string, use inUse) []source {
	list := []source{}
	listed := false
	for _, name := range downloaded {
		s := source{ID: "local:" + name, Kind: "local", Provider: thinking.Local, Name: modelName(thinking.Local, name), Model: name, State: "ready"}
		if use.model.Provider == thinking.Local && use.model.Name == name {
			s.State, s.Why, s.InUse = use.state, use.why, true
			listed = true
		}
		list = append(list, s)
	}
	if listed || use.model.Name == "" {
		return list
	}
	kind := "cloud"
	if use.model.Provider == thinking.Local {
		kind = "local"
	}
	return append(list, source{
		ID: kind + ":" + use.model.Name, Kind: kind, Provider: use.model.Provider,
		Name: modelName(use.model.Provider, use.model.Name), Model: use.model.Name,
		State: use.state, Why: use.why, InUse: true,
	})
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
	list, err := x.sourceList()
	return reply(list, err)
}

// tellSources tells the app the list of sources, which changed.
func (x *Xenon) tellSources() {
	if list, err := x.sourceList(); err == nil {
		x.send("sources", list)
	}
}

func (x *Xenon) sourceList() ([]source, error) {
	downloaded, err := thinking.Downloaded(x.dir)
	if err != nil {
		return nil, err
	}
	return sourcesOf(downloaded, x.inUse()), nil
}

// inUse is the model chosen last and how it is.
func (x *Xenon) inUse() inUse {
	x.mu.Lock()
	defer x.mu.Unlock()
	use := inUse{model: x.choice, state: "ready"}
	switch {
	case x.loaded != x.chosen:
		use.state = "loading"
	case x.loadErr != nil:
		use.state, use.why = "failed", x.loadErr.Error()
	}
	return use
}

// removeSource takes {"id":"local:…"} and deletes that downloaded model,
// unless it is in use.
func (x *Xenon) removeSource(args string) (string, error) {
	var in struct{ ID string }
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "", err
	}
	name, local := strings.CutPrefix(in.ID, "local:")
	if !local {
		return "", errors.New("Only a downloaded model can be removed here.")
	}
	if use := x.inUse(); use.model.Provider == thinking.Local && use.model.Name == name {
		return "", errors.New("That model is in use. Choose another one first.")
	}
	if err := thinking.RemoveDownloaded(x.dir, name); err != nil {
		return "", err
	}
	x.tellSources()
	return "{}", nil
}
