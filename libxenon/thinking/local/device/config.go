package device

// Config is xenon.jsonc's "device", in "local": what this device keeps for
// the rest of it (README.md#settings).
type Config struct {
	MarginMB        int64 `json:"marginMB"`
	NPURoomMB       int64 `json:"npuRoomMB"`
	BackgroundCores int   `json:"backgroundCores"`
}
