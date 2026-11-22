package network

// State is what a device tells the others about itself. A feature that has
// more to tell adds a field here.
type State struct {
	Label    string   `json:"label"` // what people see, e.g. "Gokul's Mac"
	Kind     Kind     `json:"kind"`
	Platform Platform `json:"platform"`
}

// Kind is the shape of a device: what it can be used for.
type Kind string

const (
	Phone   Kind = "phone"
	Tablet  Kind = "tablet"
	Watch   Kind = "watch"
	TV      Kind = "tv"
	Headset Kind = "headset"
	Laptop  Kind = "laptop"
	Desktop Kind = "desktop"
	Server  Kind = "server"
)

// Platform is the exact system a device runs, which the network's own OS
// field can't tell apart (it says "iOS" for an iPhone, a watch and a TV).
type Platform string

const (
	IOS       Platform = "ios"
	IPadOS    Platform = "ipados"
	WatchOS   Platform = "watchos"
	TvOS      Platform = "tvos"
	VisionOS  Platform = "visionos"
	MacOS     Platform = "macos"
	Android   Platform = "android"
	WearOS    Platform = "wearos"
	AndroidTV Platform = "androidtv"
	Windows   Platform = "windows"
	Linux     Platform = "linux"
)
