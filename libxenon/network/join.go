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
	Token string `json:"owner"` // proves this device is a member, to invite and remove; keep it secret
	Name  string `json:"name"`  // the device's name in the network, e.g. "mac"
}

// CreateNetwork makes a new network with this device in it. previous is the
// device's token for the network it is in now, or "": once the new one
// exists, the device is taken out of the old one.
func CreateNetwork(ctx context.Context, c Config, previous string) (Joined, error) {
	return post[Joined](ctx, c, "network", "", joining(c, previous))
}

// Invite makes a code that lets one more device join for a few minutes.
func Invite(ctx context.Context, c Config, token string) (string, error) {
	invite, err := post[struct{ Code string }](ctx, c, "invite", token, struct{}{})
	return invite.Code, err
}

// Redeem joins this device to the network an invite code is for. previous
// works as in CreateNetwork; a wrong code leaves the device where it was.
func Redeem(ctx context.Context, c Config, code, previous string) (Joined, error) {
	body := joining(c, previous)
	body["code"] = code
	return post[Joined](ctx, c, "redeem", "", body)
}

// Remove takes a device off the network, by its name in the network.
func Remove(ctx context.Context, c Config, token, device string) error {
	_, err := post[struct{}](ctx, c, "remove", token, map[string]string{"device": device})
	return err
}

// joining is what the join service needs to know about a joining device. A
// device joining again under the same DeviceID replaces its old entry.
func joining(c Config, previous string) map[string]string {
	return map[string]string{"device": c.Hostname, "device_id": c.DeviceID, "previous": previous}
}

// post calls the join service and decodes its answer. Its errors are plain
// sentences meant for people, so they are passed on as they are.
func post[T any](ctx context.Context, c Config, call, token string, body any) (T, error) {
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
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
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
