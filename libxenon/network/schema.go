package network

import "time"

// State is what a device tells the others about itself. A feature that has
// more to tell adds a field here.
type State struct {
	Label    string   `json:"label"` // what people see, e.g. "My Mac"
	Kind     Kind     `json:"kind"`
	Platform Platform `json:"platform"`

	// Host is the phone or computer it runs on: the same for every xenon there, and unrelated across networks.
	Host string `json:"host"`

	// Control: who can press on whom, and who is pressing now.
	Presses      bool   `json:"presses"`      // it can press on itself now, e.g. its accessibility is on
	ControlledBy string `json:"controlledBy"` // the device pressing through it now, or ""; set by whoever presses

	// Buddy: it poses as a Bluetooth keyboard and mouse for devices that can't press on themselves.
	Buddy       bool     `json:"buddy"`       // it can be one (Android, Linux, Windows, Mac; never an iPhone)
	BuddyFor    []string `json:"buddyFor"`    // the devices it is paired with, e.g. ["iphone"]
	LinkedTo    string   `json:"linkedTo"`    // the one it is connected to now, or ""
	Touch       bool     `json:"touch"`       // it also poses as a touchscreen
	Doorbell    bool     `json:"doorbell"`    // it serves a doorbell, a Bluetooth LE service that wakes a paused xenon
	Listens     bool     `json:"listens"`     // it listens for doorbells, which wake it when paused and tell a keyboard which bond is it
	NoBluetooth bool     `json:"noBluetooth"` // it would listen, but the person hasn't allowed xenon Bluetooth there

	// Offering: an iPhone shows the sheet that starts its broadcast now, for its keyboard to press Start Sharing.
	Offering bool `json:"offering"`
	Front    bool `json:"front"` // an iPhone's xenon is the app in front, where iOS lets it offer the sheet

	Lacks []string `json:"lacks,omitempty"` // what its app said the OS hasn't allowed xenon, e.g. ["your calendar"]

	Model string `json:"model"` // the ID of the model it answers chats with, or "" when it has none

	Lends Lent `json:"lends,omitzero"` // the model on it the other devices can use, while it lends one

	Hears []string `json:"hears"` // the events its app tells plugins of, such as "notice"

	// Pause all for plugins, and when it last changed, which every device
	// follows once it hears of a later change.
	PluginsPaused   bool      `json:"pluginsPaused"`
	PluginsPausedAt time.Time `json:"pluginsPausedAt"`
}

// Lent is the model a device lends: the others send it the model calls of
// their own turns, and keep the turn, its tools and the chat themselves.
type Lent struct {
	Model  string `json:"model"`            // its ID, e.g. "unsloth/Qwen3.5-4B-GGUF:Q4_0"
	State  string `json:"state"`            // "ready", "starting" or "stopped"
	Window int    `json:"window,omitempty"` // the tokens it holds, once it runs
	Busy   bool   `json:"busy,omitempty"`   // a call from another device is running on it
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
