// Package oidctest signs ID tokens the way an OpenID Connect issuer does,
// for the fake sign-in servers in tests.
package oidctest

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
)

// Issuer publishes its key and signs ID tokens with it. URL is where the
// fake sign-in server serves, set once it starts.
type Issuer struct {
	URL   string
	key   *rsa.PrivateKey
	mu    sync.Mutex
	nonce string // the last sign-in sent
}

// New is an issuer that serves its discovery and keys on routes.
func New(t *testing.T, routes *http.ServeMux) *Issuer {
	i := &Issuer{key: Key(t)}
	routes.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": i.URL, "authorization_endpoint": i.URL + "/authorize", "token_endpoint": i.URL + "/token",
			"jwks_uri": i.URL + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	routes.HandleFunc("GET /keys", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &i.key.PublicKey, KeyID: "k", Algorithm: "RS256", Use: "sig"}}})
	})
	return i
}

// Key is a new signing key, for a token signed by someone else.
func Key(t *testing.T) *rsa.PrivateKey {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// Asked notes the nonce of the sign-in page asked for by r.
func (i *Issuer) Asked(r *http.Request) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.nonce = r.URL.Query().Get("nonce")
}

// Claims are a valid ID token's for client, carrying the last nonce.
func (i *Issuer) Claims(client, email string) map[string]any {
	i.mu.Lock()
	defer i.mu.Unlock()
	return map[string]any{
		"iss": i.URL, "aud": client, "sub": "person", "email": email, "nonce": i.nonce,
		"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
	}
}

// Sign is claims as an ID token signed by key, or by the issuer's own when
// key is nil.
func (i *Issuer) Sign(claims map[string]any, key *rsa.PrivateKey) string {
	if key == nil {
		key = i.key
	}
	signer, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: "k"}}, nil)
	payload, _ := json.Marshal(claims)
	signed, _ := signer.Sign(payload)
	token, _ := signed.CompactSerialize()
	return token
}
