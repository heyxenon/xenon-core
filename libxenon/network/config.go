package network

// Config says how to join. The first two come from the "network" section of
// xenon.json, which is the same on every device. The other two differ per
// device, so the app sets them in code.
type Config struct {
	ControlURL  string `json:"controlUrl"`  // e.g. "https://heyxenon.store"
	JoinSeconds int    `json:"joinSeconds"` // give up joining after this long

	Hostname string `json:"-"` // the name this device asks for, e.g. "mac"
	Dir      string `json:"-"` // where this device keeps its keys; the platform decides
}
