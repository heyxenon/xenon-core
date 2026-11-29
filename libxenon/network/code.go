package network

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/heyxenon/xenon/libxenon/internal/words"
)

// The join service's routes, here so the devices and the service agree: a
// device waiting asks for a code from the internet, and a device in the
// network sends the code its person typed.
const (
	CodesPath = "/codes"
	AddPath   = "/add"
)

// CodeAsk is what a device waiting sends for a code: the sign-in link it
// waits at, and the hostname it joins with, which the service frees from an
// offline copy of the same device, so it isn't renamed "watch-2".
type CodeAsk struct {
	Link     string `json:"link"`
	Hostname string `json:"hostname"`
}

// CodeTyped is what a device in the network sends: the code its person typed.
type CodeTyped struct {
	Code string `json:"code"`
}

// Code adds a device that has no browser: it shows the code, and the person
// types it on a device already in their network, which then adds it.
type Code struct {
	Code    string `json:"code"`    // six digits, e.g. "482913"
	Minutes int    `json:"minutes"` // how long it can be typed
}

// AskCode asks the join service at url for a code that adds this device,
// waiting to sign in at link as hostname, to the network of whoever types it.
func AskCode(ctx context.Context, url, link, hostname string) (Code, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	response, err := post(ctx, client, url+CodesPath, CodeAsk{Link: link, Hostname: hostname})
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
