package providers

import (
	"errors"
	"net/http"
	"net/url"
)

// SignOut forgets the sign-in here and asks the provider to end it, saying so
// in the error if it can't be reached.
func (a *Account) SignOut() error {
	a.mu.Lock()
	old := a.kept
	err := a.forget()
	if err == nil {
		a.problem = nil
	}
	status := a.status()
	a.mu.Unlock()
	if err != nil {
		return err
	}
	a.changed(status)
	if old.Refresh != "" && a.revoke(old) != nil {
		return a.said("revoke_failed")
	}
	return nil
}

// revoke asks the provider to end the sign-in k, so its refresh token stops
// working.
func (a *Account) revoke(k kept) error {
	endpoint := a.Provider.SignIn.RevokeURL
	if endpoint == "" {
		return nil
	}
	res, err := a.web.PostForm(endpoint, url.Values{
		"token":           {k.Refresh},
		"token_type_hint": {"refresh_token"},
		"client_id":       {k.ClientID},
	})
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errors.New(res.Status)
	}
	return nil
}
