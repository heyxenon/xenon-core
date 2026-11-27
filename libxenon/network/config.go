package network

// Config says how to join. The last three differ per device, so the app
// sets them; the rest comes from xenon.json.
type Config struct {
	ControlURL  string `json:"controlUrl"`
	JoinSeconds int    `json:"joinSeconds"`
	PeerPort    uint16 `json:"peerPort"`
	DevicesURL  string `json:"devicesUrl"` // cmd/xenon-devices, which removes devices

	Hostname string `json:"-"`
	Dir      string `json:"-"` // where the device keeps its keys
	State    State  `json:"-"` // what it tells the others at first
}
