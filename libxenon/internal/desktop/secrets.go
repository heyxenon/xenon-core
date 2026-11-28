package desktop

import (
	"errors"

	"github.com/zalando/go-keyring"
)

// service is what the secrets are kept under.
const service = "xenon"

// Secret returns the secret kept under name, or "" if none is.
func (Host) Secret(name string) (string, error) {
	secret, err := keyring.Get(service, name)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", nil
	}
	return secret, err
}

// SetSecret keeps secret under name, or forgets name's secret when secret is "".
func (Host) SetSecret(name, secret string) error {
	if secret == "" {
		if err := keyring.Delete(service, name); err != nil && !errors.Is(err, keyring.ErrNotFound) {
			return err
		}
		return nil
	}
	return keyring.Set(service, name, secret)
}
