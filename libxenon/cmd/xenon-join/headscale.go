package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"tailscale.com/tailcfg"
)

// headscale is Headscale's API. Headscale keeps each network as one user.
type headscale struct {
	url     string
	key     string
	client  *http.Client
	devices *devices // the DeviceIDs of the nodes added through it
}

// register adds the device waiting to network, first deleting its old copies
// there.
func (h headscale) register(ctx context.Context, network tailcfg.UserID, device waiting) error {
	user, err := h.userName(ctx, network)
	if err != nil {
		return err
	}
	if err := h.deleteOldCopies(ctx, user, device.device); err != nil {
		return err
	}
	asked := map[string]string{"user": user, "authId": device.registration}
	var added struct {
		Node struct {
			ID string `json:"id"`
		} `json:"node"`
	}
	if err := h.call(ctx, http.MethodPost, "/api/v1/auth/register", asked, &added); err != nil {
		return err
	}
	if device.device == "" {
		return nil
	}
	return h.devices.add(added.Node.ID, device.device)
}

// deleteOldCopies deletes user's offline nodes that this service added for
// device: the same device, which lost its keys and joins again. Headscale
// keeps names unique, and would call it "watch-2" while an old copy stays.
// Another device, even one with the same name, is never touched.
func (h headscale) deleteOldCopies(ctx context.Context, user, device string) error {
	if device == "" {
		return nil
	}
	var found struct {
		Nodes []struct {
			ID     string `json:"id"`
			Online bool   `json:"online"`
		} `json:"nodes"`
	}
	if err := h.call(ctx, http.MethodGet, "/api/v1/node?user="+url.QueryEscape(user), nil, &found); err != nil {
		return err
	}
	for _, node := range found.Nodes {
		if node.Online || h.devices.of(node.ID) != device {
			continue
		}
		if err := h.call(ctx, http.MethodDelete, "/api/v1/node/"+node.ID, nil, nil); err != nil {
			return err
		}
		if err := h.devices.forget(node.ID); err != nil {
			return err
		}
	}
	return nil
}

// userName is the name of the user with id, as Headscale registers a device
// to a user by name.
func (h headscale) userName(ctx context.Context, id tailcfg.UserID) (string, error) {
	var found struct {
		Users []struct {
			Name string `json:"name"`
		} `json:"users"`
	}
	err := h.call(ctx, http.MethodGet, fmt.Sprintf("/api/v1/user?id=%d", id), nil, &found)
	if err != nil {
		return "", err
	}
	if len(found.Users) != 1 {
		return "", fmt.Errorf("headscale: %d users with id %d", len(found.Users), id)
	}
	return found.Users[0].Name, nil
}

// call sends body, if not nil, to the API as JSON, and decodes the answer
// into answer, if not nil.
func (h headscale) call(ctx context.Context, method, path string, body, answer any) error {
	var sent io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		sent = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, h.url+path, sent)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+h.key)
	request.Header.Set("Content-Type", "application/json")
	response, err := h.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		said, _ := io.ReadAll(io.LimitReader(response.Body, 1024))
		return fmt.Errorf("headscale: %s %s: %s: %s", method, path, response.Status, said)
	}
	if answer == nil {
		return nil
	}
	return json.NewDecoder(response.Body).Decode(answer)
}
