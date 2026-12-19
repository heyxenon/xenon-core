package network

import "github.com/heyxenon/xenon-core/libxenon/internal/secrets"

// Config says how to join. The last four differ per device, so the app
// sets them; the rest comes from xenon.jsonc.
type Config struct {
	ControlURL  string `json:"controlUrl"`
	JoinSeconds int    `json:"joinSeconds"`
	PeerPort    uint16 `json:"peerPort"`
	HostPort    uint16 `json:"hostPort"`  // the first loopback port where the xenon apps of one device find each other; 0 leaves each on its own
	JoinURL     string `json:"joinUrl"`   // the join service, for a device waiting to be added
	MemberURL   string `json:"memberUrl"` // the join service inside the network, for a device adding or removing one

	Hostname string        `json:"-"`
	Dir      string        `json:"-"` // where tsnet keeps its files
	Secrets  secrets.Store `json:"-"` // where the device keeps its keys across reinstalls; nil keeps them in Dir
	State    State         `json:"-"` // what it tells the others at first
}
