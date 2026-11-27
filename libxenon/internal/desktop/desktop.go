// Package desktop answers the bind.Host calls the desktop apps' Go side
// handles itself: the browser, and the Secret Service or Credential Manager.
package desktop

import (
	"errors"
	"os/exec"
	"runtime"

	"github.com/zalando/go-keyring"
)

// service is what the secrets are kept under.
const service = "xenon"

// Host answers OpenURL, Secret and SetSecret.
type Host struct{}

// OpenURL opens url in the default browser.
func (Host) OpenURL(url string) error {
	open := exec.Command("xdg-open", url)
	if runtime.GOOS == "windows" {
		open = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	}
	if err := open.Start(); err != nil {
		return err
	}
	go open.Wait() // reaps it once the browser has the page
	return nil
}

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
