package bind

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/heyxenon/xenon/libxenon/internal/words"
	"github.com/heyxenon/xenon/libxenon/thinking"
)

// endpoints are the servers the person added; their keys are in the keychain.
func (x *Xenon) endpoints() []thinking.Endpoint {
	var saved []thinking.Endpoint
	if body, err := os.ReadFile(x.endpointsFile()); err == nil {
		_ = json.Unmarshal(body, &saved) // a damaged file only forgets them
	}
	return saved
}

func (x *Xenon) endpointsByProvider() map[string]thinking.Endpoint {
	byProvider := map[string]thinking.Endpoint{}
	for _, e := range x.endpoints() {
		byProvider[e.Provider()] = e
	}
	return byProvider
}

func (x *Xenon) endpointsFile() string {
	return filepath.Join(x.dir, "endpoints.json")
}

func (x *Xenon) saveEndpoints(list []thinking.Endpoint) error {
	body, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return os.WriteFile(x.endpointsFile(), body, 0o600)
}

// forgetEndpoint drops the endpoint saved under provider.
func (x *Xenon) forgetEndpoint(provider string) error {
	return x.saveEndpoints(slices.DeleteFunc(x.endpoints(), func(e thinking.Endpoint) bool { return e.Provider() == provider }))
}

// endpointForm is what the form sends: an empty key keeps the saved one.
type endpointForm struct {
	thinking.Endpoint
	Key string `json:"key"`
}

// keyOf is the key typed, else the one saved for the endpoint of that name.
func (x *Xenon) keyOf(f endpointForm) string {
	if f.Key != "" {
		return f.Key
	}
	key, _ := x.host.Secret(keyName(f.Provider()))
	return key
}

// endpointModels answers with the models the server in the form lists,
// which is none for a server that doesn't list them.
func (x *Xenon) endpointModels(args string) (string, error) {
	var f endpointForm
	if err := json.Unmarshal([]byte(args), &f); err != nil {
		return "", err
	}
	if err := checkEndpoint(&f.Endpoint); err != nil {
		return "", err
	}
	models, err := f.Models(x.ctx, x.keyOf(f))
	return reply(append([]string{}, models...), err)
}

// addEndpoint checks the server in the form, then keeps it and its key. It
// answers with the provider and model to answer with. When the server lists
// its models, the model must be one; with none listed, it is as typed.
func (x *Xenon) addEndpoint(args string) (string, error) {
	var f endpointForm
	if err := json.Unmarshal([]byte(args), &f); err != nil {
		return "", err
	}
	if err := checkEndpoint(&f.Endpoint); err != nil {
		return "", err
	}
	key := x.keyOf(f)
	listed, err := f.Models(x.ctx, key)
	if err != nil {
		return "", err
	}
	switch {
	case f.Model == "" && len(listed) > 0:
		f.Model = listed[0]
	case f.Model == "":
		return "", &words.Word{Key: "model.endpoint_needs_model"}
	case len(listed) > 0 && !slices.Contains(listed, f.Model):
		return "", &words.Word{Key: "model.endpoint_no_model", Args: words.Args{"model": f.Model, "name": f.Name}}
	}
	if err := x.keepKey(f.Provider(), f.Key); err != nil {
		return "", err
	}
	kept := slices.DeleteFunc(x.endpoints(), func(e thinking.Endpoint) bool { return e.Name == f.Name })
	if err := x.saveEndpoints(append(kept, f.Endpoint)); err != nil {
		return "", err
	}
	x.tellSources()
	return reply(map[string]string{"provider": f.Provider(), "model": f.Model, "name": f.Name}, nil)
}

// checkEndpoint fills in a name from the URL when there is none, and
// refuses a URL or protocol the server can't be reached by.
func checkEndpoint(e *thinking.Endpoint) error {
	e.URL = strings.TrimSpace(e.URL)
	u, err := url.Parse(e.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return &words.Word{Key: "model.endpoint_url", Args: words.Args{"url": e.URL}}
	}
	if e.Protocol != thinking.OpenAI && e.Protocol != thinking.Anthropic {
		return &words.Word{Key: "model.endpoint_protocol"}
	}
	if e.Name = strings.TrimSpace(e.Name); e.Name == "" {
		e.Name = u.Host
	}
	e.Model = strings.TrimSpace(e.Model)
	return nil
}
