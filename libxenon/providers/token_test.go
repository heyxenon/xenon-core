package providers

import (
	"testing"
	"time"
)

// TestTokenRenewal checks that a token is renewed within five minutes of
// running out, the new refresh token is kept, and a refused renewal signs
// out.
func TestTokenRenewal(t *testing.T) {
	i := newIssuer(t)
	i.set(4*time.Minute, false)
	a := &app{secrets: map[string]string{}}
	account := a.open(i)
	if s, err := account.SignIn(t.Context()); err != nil || s.Email != "a@b.c" {
		t.Fatalf("signing in got %+v, %v", s, err)
	}

	i.set(10*time.Minute, false)
	if got := accessToken(t, account); got != "access-1" {
		t.Fatalf("a token with four minutes left gave %q, want it renewed to access-1", got)
	}
	if got := accessToken(t, account); got != "access-1" {
		t.Fatalf("a token with ten minutes left gave %q, want it kept", got)
	}

	reopened := a.open(i)
	if got := accessToken(t, reopened); got != "access-2" {
		t.Fatalf("after opening again got %q, want access-2 from the kept refresh token", got)
	}

	i.set(10*time.Minute, true)
	refused := a.open(i)
	if _, err := refused.Token(); err == nil {
		t.Fatal("a refused renewal gave a token")
	}
	if s := refused.Status(); s.Email != "" || s.Problem == nil {
		t.Fatalf("after a refused renewal the account is %+v, want signed out with the problem", s)
	}
	if last := a.heard[len(a.heard)-1]; last.Email != "" || last.Problem == nil {
		t.Fatalf("the app last heard %+v, want signed out with the problem", last)
	}
}
