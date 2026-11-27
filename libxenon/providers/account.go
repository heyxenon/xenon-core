package providers

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"github.com/heyxenon/xenon/libxenon/internal/words"
)

// App is what signing in needs from the app.
type App interface {
	// OpenURL shows the sign-in page in a browser.
	OpenURL(url string) error
	// Secret returns what SetSecret kept under name, or "" if nothing is.
	Secret(name string) (string, error)
	// SetSecret keeps secret under name where only this app can read it.
	SetSecret(name, secret string) error
}

// Status is an account as the app shows it: who is signed in, if anyone,
// and why the last sign-in or renewal failed, if it did.
type Status struct {
	Provider string      `json:"provider"`
	Name     string      `json:"name"`
	Email    string      `json:"email,omitempty"`
	Problem  *words.Word `json:"problem,omitempty"`
}

// kept is a sign-in as the app keeps it.
type kept struct {
	DeviceID string `json:"deviceId"` // for SignIn.DeviceParam
	Email    string `json:"email,omitempty"`
	ClientID string `json:"clientId,omitempty"`
	Refresh  string `json:"refresh,omitempty"` // "" while signed out
}

// Account is this device's sign-in to one provider, and a token source for
// its API.
type Account struct {
	Provider Config

	app     App
	changed func(Status)
	web     *http.Client

	signing sync.Mutex // one sign-in at a time, as each listens on the callback port

	mu      sync.Mutex // guards the fields below, and is held through a renewal
	kept    kept
	token   *oauth2.Token      // the access token, nil until it is first needed
	problem *words.Word        // why the last sign-in or renewal failed
	cancel  context.CancelFunc // ends the sign-in under way
}

// Open opens an account for each provider as the app keeps it, telling
// changed of every sign-in, sign-out and failure.
func Open(configs []Config, app App, changed func(Status)) []*Account {
	var opened []*Account
	for _, p := range configs {
		a := &Account{Provider: p, app: app, changed: changed, web: &http.Client{Timeout: 30 * time.Second}}
		saved, err := app.Secret(a.secretName())
		if err == nil && saved != "" {
			err = json.Unmarshal([]byte(saved), &a.kept)
		}
		if err != nil {
			log.Printf("accounts: the %s sign-in can't be read, so it starts signed out: %v", p.Name, err)
			a.kept = kept{}
		}
		opened = append(opened, a)
	}
	return opened
}

// Status says who is signed in.
func (a *Account) Status() Status {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.status()
}

// status is Status for a caller that holds mu.
func (a *Account) status() Status {
	s := Status{Provider: a.Provider.ID, Name: a.Provider.Name, Problem: a.problem}
	if a.kept.Refresh != "" {
		s.Email = a.kept.Email
	}
	return s
}

// said is the account word key, such as "cancelled", with the provider's
// name as its {provider}.
func (a *Account) said(key string) *words.Word {
	return &words.Word{Key: "account." + key, Args: words.Args{"provider": a.Provider.Name}}
}

// saidWhy is said with why, an error from outside xenon, as its {why}.
func (a *Account) saidWhy(key string, why error) *words.Word {
	w := a.said(key)
	w.Args["why"] = why.Error()
	return w
}

// secretName is what the app keeps the sign-in under.
func (a *Account) secretName() string {
	return "account." + a.Provider.ID
}

// keep has the app keep k and makes it the sign-in; the caller holds mu.
func (a *Account) keep(k kept) error {
	body, _ := json.Marshal(k)
	if err := a.app.SetSecret(a.secretName(), string(body)); err != nil {
		return a.saidWhy("couldnt_keep", err)
	}
	a.kept = k
	return nil
}

// forget signs this device out but keeps its device ID; the caller holds mu.
func (a *Account) forget() error {
	a.token = nil
	return a.keep(kept{DeviceID: a.kept.DeviceID})
}
