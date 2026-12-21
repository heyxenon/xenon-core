package providers

import "golang.org/x/oauth2"

// Config is a provider the person signs in to with their own account, from xenon.jsonc.
type Config struct {
	ID     string    `json:"id"`   // the model provider it is, e.g. "chatgpt"
	Name   string    `json:"name"` // shown to the person, e.g. "ChatGPT"
	SignIn SignIn    `json:"signIn"`
	API    API       `json:"api"`
	Models ModelList `json:"models"`
}

// SignIn is how the person signs in to a provider.
type SignIn struct {
	AuthorizeURL string   `json:"authorizeUrl"`
	TokenURL     string   `json:"tokenUrl"`
	Issuer       string   `json:"issuer"`    // whose published keys sign the ID token
	RevokeURL    string   `json:"revokeUrl"` // where signing out ends the sign-in, if set
	ClientID     string   `json:"clientId"`
	Scopes       []string `json:"scopes"`
	CallbackPort int      `json:"callbackPort"` // where the browser comes back to, on 127.0.0.1
	CallbackPath string   `json:"callbackPath"`

	AuthorizeParams map[string]string `json:"authorizeParams"` // for the sign-in page
	TokenParams     map[string]string `json:"tokenParams"`     // for trading the code for tokens
	// DeviceParam, if set, names this device to the provider, the same at
	// every sign-in.
	DeviceParam string `json:"deviceParam"`
	// ClientPerSignIn means the provider makes a client for each sign-in and
	// names it in the callback's client_id.
	ClientPerSignIn bool `json:"clientPerSignIn"`
	// PlanScope, if set, is the scope that lets xenon use the plan, which the
	// sign-in must grant.
	PlanScope string `json:"planScope"`
}

// API is how a provider's models are called with the sign-in.
type API struct {
	BaseURL       string         `json:"baseUrl"`       // the API the tokens are for
	Style         string         `json:"style"`         // "responses" or "completions", as catwalk names them
	Catalog       string         `json:"catalog"`       // the catwalk provider that lists the models, with their context windows
	RequestFields map[string]any `json:"requestFields"` // set on every request
	StreamOnly    bool           `json:"streamOnly"`    // the API takes only streamed requests
}

// ModelList is where the models an account offers are listed: URL answers
// a GET with the sign-in's token with JSON such as {"data":[{"id":"…"}]}.
type ModelList struct {
	URL   string            `json:"url"`
	List  string            `json:"list"`  // the field holding the list, e.g. "data"
	ID    string            `json:"id"`    // each model's field holding its ID, e.g. "id"
	Where map[string]string `json:"where"` // fields a model must have to be offered, e.g. {"visibility":"list"}
}

// oauth is this sign-in as clientID.
func (s SignIn) oauth(clientID, redirect string) *oauth2.Config {
	return &oauth2.Config{
		ClientID: clientID,
		Endpoint: oauth2.Endpoint{
			AuthURL:   s.AuthorizeURL,
			TokenURL:  s.TokenURL,
			AuthStyle: oauth2.AuthStyleInParams, // the client has no secret
		},
		RedirectURL: redirect,
		Scopes:      s.Scopes,
	}
}
