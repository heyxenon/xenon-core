// Package desktop answers the bind.Host calls the desktop apps' Go side
// handles itself: the browser, and the Secret Service or Credential Manager.
package desktop

import (
	"os/exec"
	"runtime"
)

// Host answers OpenURL, Secret and SetSecret.
type Host struct {
	Dir string // the app's own folder
}

// OpenURL opens url in the default browser.
func (Host) OpenURL(url string) error {
	open := exec.Command("xdg-open", url)
	if runtime.GOOS == "windows" {
		open = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	}
	if err := open.Start(); err != nil {
		return err
	}
	// reaps it once the browser has the page
	go func() { _ = open.Wait() }()
	return nil
}
