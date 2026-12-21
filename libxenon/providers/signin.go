package providers

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"golang.org/x/oauth2"
)

const signInTime = 5 * time.Minute

// SignIn has the person sign in in the browser, after ending any sign-in
// under way, and gives up after five minutes or on Cancel.
func (a *Account) SignIn(ctx context.Context) (Status, error) {
	a.Cancel()
	a.signing.Lock()
	defer a.signing.Unlock()
	ctx, cancel := context.WithTimeout(ctx, signInTime)
	defer cancel()
	a.mu.Lock()
	a.cancel = cancel
	deviceID := a.kept.DeviceID
	a.mu.Unlock()
	if deviceID == "" {
		deviceID = "urn:uuid:" + uuid.NewString()
	}

	token, err := a.signIn(ctx, deviceID)
	a.mu.Lock()
	if err == nil {
		a.token, a.problem = token, nil
	} else if !errors.As(err, &a.problem) {
		a.problem = a.said("sign_in_failed")
	}
	status := a.status()
	a.mu.Unlock()
	a.changed(status)
	return status, err
}

// Cancel ends the sign-in under way, if any.
func (a *Account) Cancel() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		a.cancel()
	}
}

// signIn runs the sign-in in the browser, keeps it, and returns its first
// access token. The browser's page waits to say how it went.
func (a *Account) signIn(ctx context.Context, deviceID string) (token *oauth2.Token, err error) {
	s := a.Provider.SignIn
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", s.CallbackPort))
	if err != nil {
		return nil, a.said("port_taken")
	}
	redirect := "http://" + listener.Addr().String() + s.CallbackPath
	verifier, state, nonce := oauth2.GenerateVerifier(), rand.Text(), rand.Text()
	asked := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(verifier), oauth2.SetAuthURLParam("nonce", nonce)}
	for param, value := range s.AuthorizeParams {
		asked = append(asked, oauth2.SetAuthURLParam(param, value))
	}
	if s.DeviceParam != "" {
		asked = append(asked, oauth2.SetAuthURLParam(s.DeviceParam, deviceID))
	}

	back, server := serveCallback(listener, s.CallbackPath, a.appLink)
	defer stop(server)
	defer func() { back.end(err == nil) }()

	answer, err := a.answer(ctx, back, s.oauth(s.ClientID, redirect).AuthCodeURL(state, asked...))
	if err != nil {
		return nil, err
	}
	k, token, err := a.trade(ctx, answer, attempt{state, verifier, nonce}, redirect, deviceID)
	if err == nil {
		a.mu.Lock()
		err = a.keep(k)
		a.mu.Unlock()
	}
	return token, err
}

// answer shows page in the browser and waits for the browser to come back
// with the sign-in's answer.
func (a *Account) answer(ctx context.Context, back *callback, page string) (url.Values, error) {
	if err := a.app.OpenURL(page); err != nil {
		return nil, a.saidWhy("page_couldnt_open", err)
	}
	select {
	case answer := <-back.answers:
		return answer, nil
	case <-ctx.Done():
		return nil, a.said("cancelled")
	}
}

// attempt is what this sign-in sent, which its answer must match.
type attempt struct{ state, verifier, nonce string }

// trade checks the browser's answer and trades its code for tokens.
func (a *Account) trade(ctx context.Context, answer url.Values, sent attempt, redirect, deviceID string) (kept, *oauth2.Token, error) {
	s := a.Provider.SignIn
	switch {
	case answer.Get("state") != sent.state:
		return kept{}, nil, a.said("not_from_xenon")
	case answer.Has("error"):
		return kept{}, nil, a.said("cancelled")
	}
	clientID := s.ClientID
	if s.ClientPerSignIn {
		clientID = answer.Get("client_id")
	}
	traded := []oauth2.AuthCodeOption{oauth2.VerifierOption(sent.verifier)}
	for param, value := range s.TokenParams {
		traded = append(traded, oauth2.SetAuthURLParam(param, value))
	}
	ctx = context.WithValue(ctx, oauth2.HTTPClient, a.web)
	token, err := s.oauth(clientID, redirect).Exchange(ctx, answer.Get("code"), traded...)
	if err != nil {
		return kept{}, nil, a.saidWhy("didnt_finish", err)
	}
	scope, _ := token.Extra("scope").(string)
	if s.PlanScope != "" && !slices.Contains(strings.Fields(scope), s.PlanScope) {
		return kept{}, nil, a.said("no_plan")
	}
	email, err := a.emailOf(ctx, token, clientID, sent.nonce)
	if err != nil {
		return kept{}, nil, a.said("not_from_xenon")
	}
	if email == "" {
		return kept{}, nil, a.said("no_email")
	}
	return kept{DeviceID: deviceID, Email: email, ClientID: clientID, Refresh: token.RefreshToken}, token, nil
}

// emailOf reads the email from token's ID token once it checks out, as the
// provider's sign-in guide asks: signed with the issuer's published keys, from
// that issuer, for this sign-in's client, not expired, and with its nonce.
func (a *Account) emailOf(ctx context.Context, token *oauth2.Token, clientID, nonce string) (string, error) {
	raw, _ := token.Extra("id_token").(string)
	ctx = oidc.ClientContext(ctx, a.web)
	issuer, err := oidc.NewProvider(ctx, a.Provider.SignIn.Issuer)
	if err != nil {
		return "", err
	}
	id, err := issuer.Verifier(&oidc.Config{ClientID: clientID}).Verify(ctx, raw)
	if err != nil {
		return "", err
	}
	if id.Nonce != nonce {
		return "", errors.New("the ID token is for another sign-in")
	}
	var claims struct {
		Email string `json:"email"`
	}
	err = id.Claims(&claims)
	return claims.Email, err
}
