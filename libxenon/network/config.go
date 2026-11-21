package network

// Config says how to join. Hostname and Dir differ per device, so the app
// sets them; the rest comes from xenon.json.
type Config struct {
	ControlURL  string `json:"controlUrl"`
	JoinSeconds int    `json:"joinSeconds"`
	PeerPort    uint16 `json:"peerPort"`

	Hostname string `json:"-"`
	Dir      string `json:"-"` // where the device keeps its keys
}
