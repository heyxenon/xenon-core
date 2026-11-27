package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// headscale is Headscale's REST API. Headscale keeps each network as one
// user.
type headscale struct {
	url    string
	apiKey string
	client *http.Client
}

type node struct {
	ID        string `json:"id"`
	NodeKey   string `json:"nodeKey"`
	GivenName string `json:"givenName"`
	User      struct {
		ID string `json:"id"`
	} `json:"user"`
}

// findNode finds the device called name in network, or nil if there's none.
func (h headscale) findNode(ctx context.Context, network, name string) (*node, error) {
	var list struct {
		Nodes []node `json:"nodes"`
	}
	if err := h.call(ctx, http.MethodGet, "/api/v1/node", &list); err != nil {
		return nil, err
	}
	for _, n := range list.Nodes {
		if n.User.ID == network && n.GivenName == name {
			return &n, nil
		}
	}
	return nil, nil
}

func (h headscale) deleteNode(ctx context.Context, id string) error {
	return h.call(ctx, http.MethodDelete, "/api/v1/node/"+id, nil)
}

// call sends a request to the API and decodes the answer into answer, if
// it isn't nil.
func (h headscale) call(ctx context.Context, method, path string, answer any) error {
	request, err := http.NewRequestWithContext(ctx, method, h.url+path, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+h.apiKey)
	response, err := h.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 1024))
		return fmt.Errorf("headscale: %s %s: %s: %s", method, path, response.Status, body)
	}
	if answer == nil {
		return nil
	}
	return json.NewDecoder(response.Body).Decode(answer)
}
