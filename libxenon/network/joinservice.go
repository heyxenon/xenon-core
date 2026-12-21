package network

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/secrets"
	"github.com/heyxenon/xenon-core/libxenon/internal/words"
)

// The join service's routes, here so the devices and the service agree: a
// device waiting asks for a code from the internet, and a device in the
// network sends the code its person typed, the name of a device to remove,
// or asks to delete the whole network.
const (
	CodesPath  = "/codes"
	AddPath    = "/add"
	RemovePath = "/remove"
	DeletePath = "/delete"
	ReportPath = "/report"
)

// Report is an answer the person reported as wrong, with their note; the
// app sends it only when they press Send, and nothing else of the chat.
type Report struct {
	Answer string `json:"answer"`
	Note   string `json:"note"`
}

// CodeAsk is what a device waiting sends for a code: the sign-in link it
// waits at, and its DeviceID, by which the service tells its old copy in the
// network and removes it, so it keeps its name rather than become "watch-2".
type CodeAsk struct {
	Link   string `json:"link"`
	Device string `json:"device"`
	Digits int    `json:"digits,omitempty"` // the code's length; a device that sends none gets six
}

// CodeDigits is how long a code is: eight digits make guessing one a hundred
// times harder than six.
const CodeDigits = 8

// CodeTyped is what a device in the network sends: the code its person typed.
type CodeTyped struct {
	Code string `json:"code"`
}

// RemoveAsk is what a device in the network sends to remove another one.
type RemoveAsk struct {
	Device string `json:"device"` // its name, e.g. "old-phone"
}

// Code adds a device that has no browser: it shows the code, and the person
// types it on a device already in their network, which then adds it.
type Code struct {
	Code    string `json:"code"`    // CodeDigits digits, or six for older devices
	Minutes int    `json:"minutes"` // how long it can be typed
}

// AskCode asks the join service at url for a code that adds this device,
// waiting to sign in at link, to the network of whoever types it; device is
// its DeviceID.
func AskCode(ctx context.Context, url, link, device string) (Code, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	response, err := post(ctx, client, url+CodesPath, CodeAsk{Link: link, Device: device, Digits: CodeDigits})
	if err != nil {
		return Code{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Code{}, fmt.Errorf("join service: %s", response.Status)
	}
	var code Code
	err = json.NewDecoder(response.Body).Decode(&code)
	return code, err
}

// deviceSecret holds the DeviceID. Leaving the network keeps it.
const deviceSecret = "network.device"

// DeviceID is a random ID that stays with this device in kept, its secrets,
// across reinstalls and joins, made the first time it is asked for.
func DeviceID(kept secrets.Store) (string, error) {
	id, err := kept.Secret(deviceSecret)
	if err != nil || id != "" {
		return id, err
	}
	id = rand.Text()
	return id, kept.SetSecret(deviceSecret, id)
}

// Add adds the device showing code to this network, through the join
// service at url inside it.
func (n *Node) Add(ctx context.Context, url, code string) error {
	client := n.HTTPClient()
	client.Timeout = 30 * time.Second
	response, err := post(ctx, client, url+AddPath, CodeTyped{Code: code})
	if err != nil {
		return &words.Word{Key: "devices.add_couldnt"}
	}
	response.Body.Close()
	switch response.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusNotFound:
		return &words.Word{Key: "devices.add_wrong_code"}
	case http.StatusTooManyRequests:
		return &words.Word{Key: "devices.add_too_many"}
	}
	return &words.Word{Key: "devices.add_couldnt"}
}

// Remove takes another device off this network for good, such as a lost
// phone, through the join service at url inside it, as only the server can.
func (n *Node) Remove(ctx context.Context, url, device string) error {
	client := n.HTTPClient()
	client.Timeout = 30 * time.Second
	response, err := post(ctx, client, url+RemovePath, RemoveAsk{Device: device})
	if err != nil {
		return &words.Word{Key: "devices.remove_couldnt"}
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		return &words.Word{Key: "devices.remove_couldnt"}
	}
	return nil
}

// DeleteNetwork deletes this network for good, through the join service at
// url inside it: every device of it, this one too, and the person's account.
// Each device then hears it was removed.
func (n *Node) DeleteNetwork(ctx context.Context, url string) error {
	client := n.HTTPClient()
	client.Timeout = 30 * time.Second
	response, err := post(ctx, client, url+DeletePath, struct{}{})
	if err != nil {
		return &words.Word{Key: "leave.delete_couldnt"}
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		return &words.Word{Key: "leave.delete_couldnt"}
	}
	return nil
}

// SendReport sends report to xenon through the join service at url inside
// this network.
func (n *Node) SendReport(ctx context.Context, url string, report Report) error {
	client := n.HTTPClient()
	client.Timeout = 30 * time.Second
	response, err := post(ctx, client, url+ReportPath, report)
	if err != nil {
		return &words.Word{Key: "chat.report_not_sent"}
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		return &words.Word{Key: "chat.report_not_sent"}
	}
	return nil
}

func post(ctx context.Context, client *http.Client, url string, body any) (*http.Response, error) {
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(encoded))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	return client.Do(request)
}
