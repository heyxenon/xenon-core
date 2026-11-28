// Package secrets is where the app keeps what only it may read.
package secrets

// Store keeps secrets only this app can read, where they outlive a reinstall.
type Store interface {
	// Secret returns what SetSecret kept under name, or "" if nothing is.
	Secret(name string) (string, error)
	SetSecret(name, secret string) error
}
