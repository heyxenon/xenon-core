package providers

import (
	"context"
	"errors"
	"time"

	"golang.org/x/oauth2"
)

const renewEarly = 5 * time.Minute // so a long reply doesn't outlive its token

// Token returns an access token for the API, renewing it within five minutes
// of running out and signing out if the provider refuses.
func (a *Account) Token() (*oauth2.Token, error) {
	a.mu.Lock()
	wasSignedIn := a.signedIn()
	token, err := a.fresh()
	signedOut := wasSignedIn && !a.signedIn()
	status := a.status()
	a.mu.Unlock()
	if signedOut {
		a.changed(status)
	}
	return token, err
}

// fresh is Token for a caller that holds mu, so renewals never overlap: each
// replaces the refresh token the next one needs.
func (a *Account) fresh() (*oauth2.Token, error) {
	if a.kept.Refresh == "" {
		return nil, a.said("sign_in_first")
	}
	if a.token != nil && time.Until(a.token.Expiry) > renewEarly {
		return a.token, nil
	}
	// With no access token, the token source renews at once.
	expired := &oauth2.Token{RefreshToken: a.kept.Refresh}
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, a.web)
	renewed, err := a.Provider.SignIn.oauth(a.kept.ClientID, "").TokenSource(ctx, expired).Token()
	var refused *oauth2.RetrieveError
	if errors.As(err, &refused) && refused.ErrorCode == "invalid_grant" {
		_ = a.forget()
		a.problem = a.said("signed_out")
		return nil, a.problem
	}
	if err != nil {
		return nil, err
	}
	k := a.kept
	k.Refresh = renewed.RefreshToken // the provider may have replaced it
	if err := a.keep(k); err != nil {
		return nil, err
	}
	a.token = renewed
	return renewed, nil
}
