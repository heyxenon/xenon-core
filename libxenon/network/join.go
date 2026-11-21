package network

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
)

// joinPath is where the join service answers, on the control server's host.
const joinPath = "/join/"

// Joined is what the join service gives a device that joins a network.
type Joined struct {
	Key   string `json:"key"`   // for Up; works once
	Owner string `json:"owner"` // for inviting and removing; keep it secret
	Name  string `json:"name"`  // the device's name in the network, e.g. "mac"
}

// CreateNetwork makes a new network with this device in it. deviceID stays
// the same across reinstalls, so a device joining again replaces its old entry.
func CreateNetwork(ctx context.Context, c Config, deviceID string) (Joined, error) {
	return post[Joined](ctx, c, "network", "", map[string]string{"device": c.Hostname, "device_id": deviceID})
}

// Invite makes a code that lets one more device join for a few minutes.
func Invite(ctx context.Context, c Config, owner string) (string, error) {
	invite, err := post[struct{ Code string }](ctx, c, "invite", owner, struct{}{})
	return invite.Code, err
}

// Redeem joins this device to the network an invite code is for.
func Redeem(ctx context.Context, c Config, code, deviceID string) (Joined, error) {
	return post[Joined](ctx, c, "redeem", "", map[string]string{"code": code, "device": c.Hostname, "device_id": deviceID})
}

// Remove takes a device off the network, by its name in the network.
func Remove(ctx context.Context, c Config, owner, device string) error {
	_, err := post[struct{}](ctx, c, "remove", owner, map[string]string{"device": device})
	return err
}

// post calls the join service and decodes its answer. Its errors are plain
// sentences meant for people, so they are passed on as they are.
func post[T any](ctx context.Context, c Config, call, owner string, body any) (T, error) {
	var answer T
	sent, err := json.Marshal(body)
	if err != nil {
		return answer, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.ControlURL+joinPath+call, bytes.NewReader(sent))
	if err != nil {
		return answer, err
	}
	req.Header.Set("Content-Type", "application/json")
	if owner != "" {
		req.Header.Set("Authorization", "Bearer "+owner)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return answer, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var said struct{ Error string }
		json.NewDecoder(resp.Body).Decode(&said)
		if said.Error == "" {
			said.Error = "join service: " + resp.Status
		}
		return answer, errors.New(said.Error)
	}
	err = json.NewDecoder(resp.Body).Decode(&answer)
	return answer, err
}
