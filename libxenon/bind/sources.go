package bind

import (
	"encoding/json"
	"errors"
	"strings"

	"charm.land/catwalk/v3/pkg/catwalk"

	"github.com/heyxenon/xenon/libxenon/providers"
	"github.com/heyxenon/xenon/libxenon/thinking"
)

// source is one way this device can answer, as the Model page lists it: an
// account signed in, a cloud provider with a saved key, or the model in use.
type source struct {
	ID       string `json:"id"`       // e.g. "account:chatgpt", "cloud:anthropic"
	Kind     string `json:"kind"`     // "account" or "cloud"
	Provider string `json:"provider"` // as the call "model" takes it
	Name     string `json:"name"`     // what the page shows, e.g. "Anthropic"
	Email    string `json:"email,omitempty"`
	Model    string `json:"model"` // the name the call "model" takes; for an account or a provider, the one in use, or ""
	State    string `json:"state"` // "ready" or "failed"
	Why      string `json:"why,omitempty"`
	InUse    bool   `json:"inUse"`
}

// have is what this device has to answer with.
type have struct {
	accounts []providers.Status // the accounts signed in
	keyed    []catwalk.Provider // the cloud providers with a saved key
}

// using is the model this device answers with, or the one it couldn't.
type using struct {
	model thinking.Model
	state string // "ready" or "failed"
	why   string // with "failed"
}

// sourcesOf lists h in the page's order, then the model in use if none of them is it.
func sourcesOf(h have, use using) []source {
	list := []source{}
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
	return append(list, source{
		ID: "cloud:" + use.model.Name, Kind: "cloud", Provider: use.model.Provider,
		Name: modelName(use.model.Provider, use.model.Name), Model: use.model.Name,
		State: use.state, Why: use.why, InUse: true,
	})
}

// uses reports whether m is a model of source s's account or provider.
func uses(s source, m thinking.Model) bool {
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
	return reply(x.sourceList(), nil)
}

// tellSources tells the app the list of sources, which changed.
func (x *Xenon) tellSources() {
	x.send("sources", x.sourceList())
}

func (x *Xenon) sourceList() []source {
	return sourcesOf(x.have(), x.inUse())
}

// have finds what this device has to answer with.
func (x *Xenon) have() have {
	var h have
	for _, a := range x.accounts {
		if a.SignedIn() {
			h.accounts = append(h.accounts, a.Status())
		}
	}
	for _, p := range thinking.Models() {
		if key, err := x.host.Secret(keyName(string(p.ID))); err == nil && key != "" {
			h.keyed = append(h.keyed, p)
		}
	}
	return h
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

// removeSource lets go of the source {"id"}, unless it is in use.
func (x *Xenon) removeSource(args string) (string, error) {
	var in struct{ ID string }
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "", err
	}
	kind, name, _ := strings.Cut(in.ID, ":")
	if uses(source{Provider: name}, x.inUse().model) {
		return "", errors.New("That model is in use. Choose another one first.")
	}
	var err error
	switch kind {
	case "account":
		var a *providers.Account
		if a, err = x.accountOf(name); err == nil {
			err = a.SignOut()
		}
	case "cloud":
		err = x.host.SetSecret(keyName(name), "")
	default:
		err = errors.New("There is no source " + in.ID + ".")
	}
	if err != nil {
		return "", err
	}
	x.tellSources()
	return "{}", nil
}
