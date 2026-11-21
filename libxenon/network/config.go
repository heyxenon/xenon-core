package network

// Config says how to join. The last four differ per device, so the app
// sets them; the rest comes from xenon.json.
type Config struct {
	ControlURL  string `json:"controlUrl"`
	JoinSeconds int    `json:"joinSeconds"`
	PeerPort    uint16 `json:"peerPort"`

	Hostname string `json:"-"`
	DeviceID string `json:"-"` // stays the same across reinstalls
	Dir      string `json:"-"` // where the device keeps its keys
	Hello    Hello  `json:"-"`
}
