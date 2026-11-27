package providers

import (
	"io"
	"net/http"
	"strings"
	"testing"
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
	a := reader{&app{secrets: map[string]string{}}, make(chan string, 1)}
	account := Open([]Config{i.provider()}, a, a.changed)[0]
	if _, err := account.SignIn(t.Context()); err == nil {
		t.Fatal("a forged state signed in")
	}
	if page := <-a.pages; !strings.Contains(page, "Something went wrong") || strings.Contains(page, "You’re in") {
		t.Fatal("the browser didn't end on the failure page")
	}
}
