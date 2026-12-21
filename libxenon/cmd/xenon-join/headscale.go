package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"

	"tailscale.com/tailcfg"
	"tailscale.com/types/key"
)

var (
	errNoSuchDevice = errors.New("no such device in the network")
	errCaller       = errors.New("a device can't remove itself")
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
	if err := h.deleteOldCopies(ctx, user, device.id); err != nil {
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
	return h.devices.add(added.Node.ID, device.id)
}

// deleteOldCopies deletes user's offline nodes that this service added for
// device: the same device, which lost its keys and joins again. Headscale
// keeps names unique, and would call it "watch-2" while an old copy stays.
// Another device, even one with the same name, is never touched.
func (h headscale) deleteOldCopies(ctx context.Context, user, device string) error {
	nodes, err := h.nodes(ctx, user)
	if err != nil {
		return err
	}
	for _, node := range nodes {
		if node.Online || h.devices.of(node.ID) != device {
			continue
		}
		if err := h.deleteNode(ctx, node.ID); err != nil {
			return err
		}
	}
	return nil
}

// remove deletes the device called name from network. The caller, with
// its node key, can't remove itself: it leaves the network instead.
func (h headscale) remove(ctx context.Context, network tailcfg.UserID, name string, caller key.NodePublic) error {
	user, err := h.userName(ctx, network)
	if err != nil {
		return err
	}
	nodes, err := h.nodes(ctx, user)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(nodes, func(n node) bool { return n.GivenName == name })
	if i < 0 {
		return errNoSuchDevice
	}
	if nodes[i].NodeKey == caller.String() {
		return errCaller
	}
	return h.deleteNode(ctx, nodes[i].ID)
}

// deleteNetwork deletes network, the user called user, for good: each of its
// nodes, the caller's last so the answer still reaches it, then the user, as
// Headscale deletes only a user with no nodes.
func (h headscale) deleteNetwork(ctx context.Context, network tailcfg.UserID, user string, caller key.NodePublic) error {
	nodes, err := h.nodes(ctx, user)
	if err != nil {
		return err
	}
	if i := slices.IndexFunc(nodes, func(n node) bool { return n.NodeKey == caller.String() }); i >= 0 {
		last := len(nodes) - 1
		nodes[i], nodes[last] = nodes[last], nodes[i]
	}
	for _, n := range nodes {
		if err := h.deleteNode(ctx, n.ID); err != nil {
			return err
		}
	}
	return h.call(ctx, http.MethodDelete, fmt.Sprintf("/api/v1/user/%d", network), nil, nil)
}

// node is one of a user's nodes, as Headscale lists them.
type node struct {
	ID        string `json:"id"`
	GivenName string `json:"givenName"` // its name in the network
	NodeKey   string `json:"nodeKey"`
	Online    bool   `json:"online"`
}

// nodes lists user's nodes.
func (h headscale) nodes(ctx context.Context, user string) ([]node, error) {
	var found struct {
		Nodes []node `json:"nodes"`
	}
	err := h.call(ctx, http.MethodGet, "/api/v1/node?user="+url.QueryEscape(user), nil, &found)
	return found.Nodes, err
}

// deleteNode deletes the node with id, and the DeviceID kept for it.
func (h headscale) deleteNode(ctx context.Context, id string) error {
	if err := h.call(ctx, http.MethodDelete, "/api/v1/node/"+id, nil, nil); err != nil {
		return err
	}
	return h.devices.forget(id)
}

// account is one of Headscale's users: a person's network.
type account struct {
	Name       string `json:"name"`       // as Headscale registers a device to a user by name
	ProviderID string `json:"providerId"` // for one signed in with OIDC, the issuer and then the person's ID there
}

// account is the user with id.
func (h headscale) account(ctx context.Context, id tailcfg.UserID) (account, error) {
	var found struct {
		Users []account `json:"users"`
	}
	err := h.call(ctx, http.MethodGet, fmt.Sprintf("/api/v1/user?id=%d", id), nil, &found)
	if err != nil {
		return account{}, err
	}
	if len(found.Users) != 1 {
		return account{}, fmt.Errorf("headscale: %d users with id %d", len(found.Users), id)
	}
	return found.Users[0], nil
}

// userName is the name of the user with id.
func (h headscale) userName(ctx context.Context, id tailcfg.UserID) (string, error) {
	a, err := h.account(ctx, id)
	return a.Name, err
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
