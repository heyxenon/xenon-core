package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// zitadel is the Zitadel that Headscale signs people in with. Deleting a
// network deletes the person's user there too, so no account is left.
type zitadel struct {
	url    string // its issuer, which begins Headscale's provider IDs, e.g. https://auth.example.com
	token  string // a personal access token of a user allowed to delete users
	client *http.Client
}

// set says whether it is set up, so accounts can be deleted.
func (z zitadel) set() bool {
	return z.url != "" && z.token != ""
}

var errNoZitadel = errors.New("the person signed in through an identity provider xenon-join can't delete from: set ZITADEL_URL and ZITADEL_TOKEN")

// deleteUser deletes the Zitadel user that providerID names, as Headscale
// keeps it: the issuer, then the user's ID there. One already deleted counts.
func (z zitadel) deleteUser(ctx context.Context, providerID string) error {
	id, found := strings.CutPrefix(providerID, z.url+"/")
	if z.url == "" || !found || id == "" || strings.Contains(id, "/") {
		return fmt.Errorf("%w (%s)", errNoZitadel, providerID)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodDelete, z.url+"/v2/users/"+url.PathEscape(id), nil)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+z.token)
	response, err := z.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	said, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
	if response.StatusCode == http.StatusOK || gone(response.StatusCode, said) {
		return nil
	}
	return fmt.Errorf("zitadel: deleting user %s: %s: %s", id, response.Status, said)
}

// gone reports whether Zitadel answered that the user doesn't exist, in
// its API's own words rather than any 404 on the way, such as a wrong address.
func gone(status int, said []byte) bool {
	var answer struct{ Code int }
	return status == http.StatusNotFound && json.Unmarshal(said, &answer) == nil && answer.Code == 5 // gRPC's NotFound
}
