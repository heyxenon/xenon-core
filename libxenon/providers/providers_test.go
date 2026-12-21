package providers

import (
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/bind/bindtest"
	"github.com/heyxenon/xenon-core/libxenon/providers/oidctest"
)

// issuer is a fake sign-in server that, like OpenAI's, makes a client for
// each sign-in and takes only the latest refresh token.
type issuer struct {
	*httptest.Server
	mu         sync.Mutex
	lifetime   time.Duration                               // of the access tokens it gives
	refuse     bool                                        // every renewal
	wrongState bool                                        // sends the browser back with a state xenon didn't send
	idToken    func(claims map[string]any) *rsa.PrivateKey // changes the next ID token, and may sign it with another key
	renewals   int
	oidc       *oidctest.Issuer
}

func newIssuer(t *testing.T) *issuer {
	i := &issuer{lifetime: 10 * time.Minute}
	routes := http.NewServeMux()
	i.oidc = oidctest.New(t, routes)
	routes.HandleFunc("GET /authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		i.oidc.Asked(r)
		state := q.Get("state")
		if i.wrongState {
			state = "forged"
		}
		back := q.Get("redirect_uri") + "?" + url.Values{"code": {"code-1"}, "state": {state}, "client_id": {"client-9"}}.Encode()
		http.Redirect(w, r, back, http.StatusFound)
	})
	routes.HandleFunc("POST /token", i.token)
	i.Server = httptest.NewServer(routes)
	i.oidc.URL = i.URL
	t.Cleanup(i.Close)
	return i
}

func (i *issuer) token(w http.ResponseWriter, r *http.Request) {
	i.mu.Lock()
	defer i.mu.Unlock()
	_ = r.ParseForm()
	w.Header().Set("Content-Type", "application/json")
	if r.Form.Get("grant_type") == "refresh_token" {
		if i.refuse || r.Form.Get("refresh_token") != fmt.Sprintf("refresh-%d", i.renewals) {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		i.renewals++
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token":  fmt.Sprintf("access-%d", i.renewals),
		"refresh_token": fmt.Sprintf("refresh-%d", i.renewals),
		"token_type":    "Bearer",
		"expires_in":    i.lifetime.Seconds(),
		"scope":         "openid email use.plan",
		"id_token":      i.signed(),
	})
}

// signed is an ID token like OpenAI's for the client the sign-in made.
func (i *issuer) signed() string {
	claims := i.oidc.Claims("client-9", "a@b.c")
	var key *rsa.PrivateKey
	if i.idToken != nil {
		key = i.idToken(claims)
	}
	return i.oidc.Sign(claims, key)
}

func (i *issuer) set(lifetime time.Duration, refuse bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.lifetime, i.refuse = lifetime, refuse
}

func (i *issuer) provider() Config {
	return Config{ID: "plan", Name: "Plan", SignIn: SignIn{
		AuthorizeURL:    i.URL + "/authorize",
		TokenURL:        i.URL + "/token",
		Issuer:          i.URL,
		Scopes:          []string{"openid", "email", "use.plan"},
		CallbackPath:    "/auth/callback",
		ClientPerSignIn: true,
		PlanScope:       "use.plan",
	}}
}

// app opens pages the way a browser does, following the sign-in's redirect
// back to the callback.
type app struct {
	bindtest.Host
	mu    sync.Mutex
	heard []Status
}

func (a *app) OpenURL(page string) error {
	go func() { _, _ = http.Get(page) }()
	return nil
}

func (a *app) changed(s Status) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.heard = append(a.heard, s)
}

func (a *app) open(i *issuer) *Account {
	return Open([]Config{i.provider()}, a, "xenon://", a.changed)[0]
}

func accessToken(t *testing.T, a *Account) string {
	t.Helper()
	token, err := a.Token()
	if err != nil {
		t.Fatal(err)
	}
	return token.AccessToken
}
