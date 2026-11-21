package network

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// Hello is what a device says about itself to the others.
type Hello struct {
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

// HelloOf asks a peer for its hello. Ask once OnPeers shows it online.
func (n *Node) HelloOf(ctx context.Context, peer string) (Hello, error) {
	var hello Hello
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://%s:%d/hello", peer, n.peerPort), nil)
	if err != nil {
		return hello, err
	}
	resp, err := n.ts.HTTPClient().Do(req)
	if err != nil {
		return hello, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return hello, fmt.Errorf("%s: hello: %s", peer, resp.Status)
	}
	err = json.NewDecoder(resp.Body).Decode(&hello)
	return hello, err
}
