package providers

import (
	"crypto/rsa"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/providers/oidctest"
)

// reader is an app whose browser hands back the page the sign-in ends on.
type reader struct {
	*app
	pages chan string
}

func (r reader) OpenURL(page string) error {
	go func() {
		res, err := http.Get(page)
		if err != nil {
			r.pages <- err.Error()
			return
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		r.pages <- string(body)
	}()
	return nil
}

// TestForgedStatePage checks that a sign-in that came back with another
// state ends on the failure page, never on "You're in".
func TestForgedStatePage(t *testing.T) {
	i := newIssuer(t)
	i.wrongState = true
	a := reader{&app{}, make(chan string, 1)}
	account := Open([]Config{i.provider()}, a, "xenon://", a.changed)[0]
	if _, err := account.SignIn(t.Context()); err == nil {
		t.Fatal("a forged state signed in")
	}
	if page := <-a.pages; !strings.Contains(page, "Something went wrong") || strings.Contains(page, "You’re in") {
		t.Fatal("the browser didn't end on the failure page")
	}
}

// TestIDTokenChecked checks that a sign-in whose ID token is forged, for
// another client, out of date or from another sign-in doesn't sign in.
func TestIDTokenChecked(t *testing.T) {
	other := oidctest.Key(t)
	for name, change := range map[string]func(map[string]any) *rsa.PrivateKey{
		"signed with another key": func(map[string]any) *rsa.PrivateKey { return other },
		"for another client":      func(c map[string]any) *rsa.PrivateKey { c["aud"] = "client-1"; return nil },
		"from another issuer":     func(c map[string]any) *rsa.PrivateKey { c["iss"] = "https://elsewhere.example"; return nil },
		"run out":                 func(c map[string]any) *rsa.PrivateKey { c["exp"] = time.Now().Add(-time.Hour).Unix(); return nil },
		"from another sign-in":    func(c map[string]any) *rsa.PrivateKey { c["nonce"] = "old"; return nil },
	} {
		i := newIssuer(t)
		i.idToken = change
		a := &app{}
		_, err := a.open(i).SignIn(t.Context())
		if w, ok := errors.AsType[*words.Word](err); !ok || w.Key != "account.not_from_xenon" {
			t.Errorf("an ID token %s gave %v, want not_from_xenon", name, err)
		}
	}
}
