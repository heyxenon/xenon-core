//go:build store

package usage

// Offered is whether this build can share counts at all: store builds send
// none, whatever the setting or secret.
const Offered = false
