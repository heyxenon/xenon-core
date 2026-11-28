package bind

import (
	"encoding/json"
	"errors"
	"strings"

	"charm.land/catwalk/v3/pkg/catwalk"

	"github.com/heyxenon/xenon/libxenon/providers"
	"github.com/heyxenon/xenon/libxenon/thinking"
)

// source is one way this device can answer, as the Model page lists it: a
// model downloaded here, an account signed in, a cloud provider with a saved
// key, or the model in use.
type source struct {
	ID       string `json:"id"`       // e.g. "local:unsloth/Qwen3.5-0.8B-GGUF:Q4_0", "account:chatgpt", "cloud:anthropic"
	Kind     string `json:"kind"`     // "local", "account" or "cloud"
	Provider string `json:"provider"` // as the call "model" takes it
	Name     string `json:"name"`     // what the page shows, e.g. "Qwen3.5 0.8B" or "Anthropic"
	Email    string `json:"email,omitempty"`
	Model    string `json:"model"` // the name the call "model" takes; for an account or a provider, the one in use, or ""
	State    string `json:"state"` // "ready", "loading" or "failed"
	Why      string `json:"why,omitempty"`
	InUse    bool   `json:"inUse"`
}

// have is what this device has to answer with.
type have struct {
	downloaded []string           // the local models' names
	accounts   []providers.Status // the accounts signed in
	keyed      []catwalk.Provider // the cloud providers with a saved key
}

// inUse is the model chosen last, which may still be loading or have
// failed to load.
type inUse struct {
	model thinking.Model
	state string // "ready", "loading" or "failed"
	why   string // with "failed"
}

// sourcesOf lists the local models, then the accounts, then the cloud
// providers, and last the model in use if none of them is it, as a local one
// still downloading.
func sourcesOf(h have, use inUse) []source {
	list := []source{}
	for _, name := range h.downloaded {
		list = append(list, source{ID: "local:" + name, Kind: "local", Provider: thinking.Local, Name: modelName(thinking.Local, name), Model: name})
	}
	for _, a := range h.accounts {
		list = append(list, source{ID: "account:" + a.Provider, Kind: "account", Provider: a.Provider, Name: a.Name, Email: a.Email})
	}
	for _, p := range h.keyed {
		list = append(list, source{ID: "cloud:" + string(p.ID), Kind: "cloud", Provider: string(p.ID), Name: p.Name})
	}
	inList := false
	for i := range list {
		list[i].State = "ready"
		if uses(list[i], use.model) {
			list[i].Model, list[i].State, list[i].Why, list[i].InUse = use.model.Name, use.state, use.why, true
			inList = true
		}
	}
	if inList || use.model.Name == "" {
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

// uses reports whether m is source s: the same local model, or a model of
// the same account or provider.
func uses(s source, m thinking.Model) bool {
	if s.Kind == "local" {
		return m.Provider == thinking.Local && m.Name == s.Model
	}
	return m.Provider == s.Provider && m.Name != ""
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
	h, err := x.have()
	if err != nil {
		return nil, err
	}
	return sourcesOf(h, x.inUse()), nil
}

// have finds what this device has: the local models downloaded here, the
// accounts signed in, and the cloud providers whose key the app keeps
// under the provider's ID.
func (x *Xenon) have() (have, error) {
	var h have
	var err error
	if h.downloaded, err = thinking.Downloaded(x.dir); err != nil {
		return have{}, err
	}
	for _, a := range x.accounts {
		if s := a.Status(); s.Email != "" {
			h.accounts = append(h.accounts, s)
		}
	}
	for _, p := range thinking.Models() {
		if p.ID == thinking.Local {
			continue
		}
		if key, err := x.host.Secret(string(p.ID)); err == nil && key != "" {
			h.keyed = append(h.keyed, p)
		}
	}
	return h, nil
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

// removeSource takes {"id"} and lets go of that source, unless it is in
// use: it deletes a downloaded model, signs out of an account, or forgets a
// cloud provider's key.
func (x *Xenon) removeSource(args string) (string, error) {
	var in struct{ ID string }
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "", err
	}
	kind, name, _ := strings.Cut(in.ID, ":")
	use := x.inUse().model
	if (kind == "local" && use.Provider == thinking.Local && use.Name == name) || (kind != "local" && use.Provider == name) {
		return "", errors.New("That model is in use. Choose another one first.")
	}
	var err error
	switch kind {
	case "local":
		err = thinking.RemoveDownloaded(x.dir, name)
	case "account":
		var a *providers.Account
		if a, err = x.account(name); err == nil {
			err = a.SignOut()
		}
	case "cloud":
		err = x.host.SetSecret(name, "")
	default:
		err = errors.New("There is no source " + in.ID + ".")
	}
	if err != nil {
		return "", err
	}
	x.tellSources()
	return "{}", nil
}

// addFile takes {"files":[{"name","path"}]}, each with "fd" in place of
// "path" for a file descriptor, which it closes: a GGUF model file the
// person picked and, if they picked it too, its vision file. It copies them
// into this device's models, telling the app "adding" {"copied","total"}
// in bytes as it goes, and answers with the model's name for the call
// "model", e.g. {"model":"Qwen3-8B-Q4_K_M"}.
func (x *Xenon) addFile(args string) (string, error) {
	var in struct{ Files []thinking.PickedFile }
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "", err
	}
	name, err := thinking.AddFile(x.dir, in.Files, func(copied, total int64) {
		x.send("adding", map[string]int64{"copied": copied, "total": total})
	})
	if err != nil {
		return "", err
	}
	x.tellSources()
	return reply(map[string]string{"model": name}, nil)
}
