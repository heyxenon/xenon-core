package bind

import (
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"slices"

	"charm.land/catwalk/v3/pkg/catwalk"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
	"github.com/heyxenon/xenon-core/libxenon/providers"
	"github.com/heyxenon/xenon-core/libxenon/thinking"
	"github.com/heyxenon/xenon-core/libxenon/thinking/lend"
	"github.com/heyxenon/xenon-core/libxenon/thinking/local"
)

// source is one way this device can answer, as the Model page lists it: an
// account signed in, a cloud provider with a saved key, a model another
// device lends, or the model in use, which may run on this device.
type source struct {
	ID       string `json:"id"`       // e.g. "account:chatgpt", "cloud:anthropic", "local:unsloth/Qwen3.5-0.8B-GGUF:Q4_0", "device:laptop:unsloth/…"
	Kind     string `json:"kind"`     // "account", "cloud", "endpoint", "local" or "device"
	Provider string `json:"provider"` // as the call "model" takes it
	Name     string `json:"name"`     // what the page shows, e.g. "Anthropic"
	Email    string `json:"email,omitempty"`
	Device   string `json:"device,omitempty"` // the label of the device that lends it
	Model    string `json:"model"`            // the name the call "model" takes; for an account or a provider, the one in use, else the one it used last, or ""
	State    string `json:"state"`            // "ready" or "failed"; a local model also "starting" or "stopped"; a lent one also "busy", "offline" or "notlent"
	Why      string `json:"why,omitempty"`
	InUse    bool   `json:"inUse"`

	Downloaded int `json:"downloaded,omitempty"` // the percent of a local model downloaded, while it starts
	// NotDownloaded is a model xenon offers, in use but not downloaded yet,
	// which the page shows with the models to download.
	NotDownloaded bool `json:"notDownloaded,omitempty"`
}

// have is what this device has to answer with.
type have struct {
	accounts   []providers.Status  // the accounts signed in
	keyed      []catwalk.Provider  // the cloud providers with a saved key
	endpoints  []thinking.Endpoint // the person's own servers
	local      []catwalk.Model     // the models xenon offers to run here
	downloaded []catwalk.Model     // those of them downloaded here
	last       map[string]string   // the model each account or provider used last, by provider
	peers      []network.Peer      // the other devices, with the models they lend
}

// using is the model this device answers with, or the one it couldn't.
type using struct {
	model thinking.Model
	state string // "ready" or "failed"; a local model also "starting" or "stopped"
	why   string // with "failed"

	downloaded int  // the percent of a local model downloaded, while it starts
	asking     bool // a borrowed call of this device's is still answering
}

// sourcesOf lists h in the page's order, then the model in use if none of them is it.
func sourcesOf(h have, use using) []source {
	list := []source{}
	for _, a := range h.accounts {
		list = append(list, source{ID: "account:" + a.Provider, Kind: "account", Provider: a.Provider, Name: a.Name, Email: a.Email, Model: h.last[a.Provider]})
	}
	for _, p := range h.keyed {
		list = append(list, source{ID: "cloud:" + string(p.ID), Kind: "cloud", Provider: string(p.ID), Name: p.Name, Model: h.last[string(p.ID)]})
	}
	for _, e := range h.endpoints {
		list = append(list, source{ID: e.Provider(), Kind: "endpoint", Provider: e.Provider(), Name: e.Name, Model: h.last[e.Provider()]})
	}
	for _, m := range h.downloaded {
		list = append(list, source{ID: "local:" + m.ID, Kind: "local", Provider: local.Provider, Name: m.Name, Model: m.ID})
	}
	for _, p := range h.peers {
		if lent := p.State.Lends; p.Online && lent.Model != "" {
			list = append(list, lentSource(p, h.local, lentShown(lent)))
		}
	}
	inList := false
	for i := range list {
		s := &list[i]
		s.State = cmp.Or(s.State, "ready")
		if !uses(*s, use.model) {
			continue
		}
		s.Model, s.InUse, inList = use.model.Name, true, true
		if s.Kind == "device" && use.state != "failed" {
			if s.State == "busy" && use.asking {
				s.State = "ready" // busy with this device's own call
			}
			continue
		}
		s.State, s.Why, s.Downloaded = use.state, use.why, use.downloaded
	}
	if inList || use.model.Name == "" {
		return list
	}
	if device, ok := lend.DeviceOf(use.model.Provider); ok {
		return append(list, lentAway(device, use, h))
	}
	kind := "cloud"
	if use.model.Provider == local.Provider {
		kind = "local"
	}
	notDownloaded := kind == "local" && slices.ContainsFunc(h.local, func(m catwalk.Model) bool { return m.ID == use.model.Name })
	return append(list, source{
		ID: kind + ":" + use.model.Name, Kind: kind, Provider: use.model.Provider,
		Name: modelName(use.model.Provider, use.model.Name, h.local), Model: use.model.Name,
		State: use.state, Why: use.why, InUse: true, Downloaded: use.downloaded, NotDownloaded: notDownloaded,
	})
}

// uses reports whether m is a model of source s's account or provider, or
// is s's model on this device or the one another device lends.
func uses(s source, m thinking.Model) bool {
	return m.Provider == s.Provider && m.Name != "" && (s.Kind != "local" && s.Kind != "device" || s.Model == m.Name)
}

// lentSource is the model peer p lends, in state.
func lentSource(p network.Peer, onDevice []catwalk.Model, state string) source {
	m := p.State.Lends.Model
	return source{
		ID: "device:" + p.Name + ":" + m, Kind: "device", Provider: lend.Provider(p.Name),
		Name: modelName(local.Provider, m, onDevice), Device: cmp.Or(p.State.Label, p.Name), Model: m, State: state,
	}
}

// lentShown is how the page shows a lent model: busy while another call runs on it.
func lentShown(lent network.Lent) string {
	if lent.Busy && lent.State == "ready" {
		return "busy"
	}
	return lent.State
}

// lentAway is the model in use, which device lent but lends no more: it is
// offline, or lends another model or none.
func lentAway(device string, use using, h have) source {
	p := network.Peer{Name: device}
	state := "offline"
	if i := slices.IndexFunc(h.peers, func(p network.Peer) bool { return p.Name == device }); i >= 0 {
		p = h.peers[i] // offline, it keeps the label it told last
		if p.Online {
			state = "notlent"
		}
	}
	p.State.Lends.Model = use.model.Name
	s := lentSource(p, h.local, state)
	s.InUse = true
	if use.state == "failed" {
		s.State, s.Why = use.state, use.why
	}
	return s
}

// modelName is how the page names a model: its name in the list of models,
// with onDevice those xenon offers to run here, or else its ID.
func modelName(provider, id string, onDevice []catwalk.Model) string {
	for _, p := range append(thinking.Models(), catwalk.Provider{ID: local.Provider, Models: onDevice}) {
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
	h := have{last: x.lastModels()}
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
	h.endpoints = x.endpoints()
	if node, err := x.node(); err == nil {
		h.peers, _ = node.Peers(x.ctx)
		for i, p := range h.peers {
			if !p.Online {
				h.peers[i].State.Label = node.Label(p.Name)
			}
		}
	}
	for _, m := range x.thinking.LocalModels {
		h.local = append(h.local, m.Model)
		if _, err := os.Stat(local.Folder(x.dir, m.ID)); err == nil {
			h.downloaded = append(h.downloaded, m.Model)
		}
	}
	return h
}

// inUse is the model this device answers with and how it is.
func (x *Xenon) inUse() using {
	x.mu.Lock()
	defer x.mu.Unlock()
	use := using{model: x.model, state: "ready", asking: lend.Asking()}
	if x.agentErr != nil {
		use.state, use.why = "failed", x.agentErr.Error()
	}
	var said *words.Word
	if errors.As(x.agentErr, &said) && localStates[said.Key] != "" {
		use.state, use.why = localStates[said.Key], ""
		use.downloaded, _ = said.Args["percent"].(int)
	}
	return use
}

// localStates are the states of a model on this device that doesn't
// answer, by the word for why, but for "failed".
var localStates = map[string]string{"model.stopped": "stopped", "model.starting": "starting", "model.downloading": "starting"}

// removeSource lets go of the source {"id"}, unless it is in use: it signs
// out of an account, forgets a provider's key, or deletes a model's files
// and those of a download cut off. Only an ID in the list is let go of.
func (x *Xenon) removeSource(args string) (string, error) {
	var in struct{ ID string }
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "", err
	}
	list := x.sourceList()
	i := slices.IndexFunc(list, func(s source) bool { return s.ID == in.ID })
	if i < 0 {
		return "", &words.Word{Key: "model.no_source"}
	}
	s := list[i]
	if s.InUse {
		return "", &words.Word{Key: "model.in_use"}
	}
	var err error
	switch s.Kind {
	case "account":
		var a *providers.Account
		if a, err = x.accountOf(s.Provider); err == nil {
			err = a.SignOut()
		}
	case "cloud":
		err = x.host.SetSecret(keyName(s.Provider), "")
	case "endpoint":
		err = errors.Join(x.forgetEndpoint(s.Provider), x.host.SetSecret(keyName(s.Provider), ""))
	case "local":
		folder := local.Folder(x.dir, s.Model) // a listed model not in use is downloaded, so its folder is found
		err = errors.Join(os.RemoveAll(folder), os.RemoveAll(folder+".part"))
	}
	if err != nil {
		return "", err
	}
	x.tellSources()
	return "{}", nil
}
