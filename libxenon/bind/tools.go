package bind

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
	"github.com/heyxenon/xenon-core/libxenon/tools"
)

// toolsOn reaches a device's tools: another device's over the network, this
// device's own in this process.
type toolsOn struct {
	x      *Xenon
	device string
}

func (t toolsOn) Connect(ctx context.Context) (mcp.Connection, error) {
	node, err := t.x.node()
	if err != nil {
		return nil, err
	}
	if t.device == node.Name {
		return t.x.tools.Connect(ctx)
	}
	client := node.HTTPClient()
	client.Transport = refusals{client.Transport}
	return (&mcp.StreamableClientTransport{
		Endpoint:   node.URL(t.device, tools.Path),
		HTTPClient: client,
	}).Connect(ctx)
}

// refusals turns a device's refusal, a 403 that says why as a Word, into
// that Word as the error, which the MCP client would otherwise drop.
type refusals struct{ http.RoundTripper }

func (r refusals) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := r.RoundTripper.RoundTrip(req)
	if err != nil || resp.StatusCode != http.StatusForbidden {
		return resp, err
	}
	said, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	if w := words.Of(strings.TrimSpace(string(said))); w != nil {
		return nil, w
	}
	return nil, errors.New(http.StatusText(http.StatusForbidden))
}

// ownTools reaches this device's own tools in this process, so the model has
// them before the device joins the network; the tools that need the network
// say so until it has.
type ownTools struct{ x *Xenon }

func (t ownTools) Connect(ctx context.Context) (mcp.Connection, error) {
	return t.x.tools.Connect(ctx)
}

func (x *Xenon) selfName() (string, error) {
	node, err := x.node()
	if err != nil {
		return "", err
	}
	return node.Name, nil
}

func (x *Xenon) peers(ctx context.Context) ([]network.Peer, error) {
	node, err := x.node()
	if err != nil {
		return nil, err
	}
	return node.Peers(ctx)
}

// everyone is the devices of the network, this one included, as online.
func (x *Xenon) everyone(ctx context.Context) ([]network.Peer, error) {
	peers, err := x.peers(ctx)
	if err != nil {
		return nil, err
	}
	node, err := x.node()
	if err != nil {
		return nil, err
	}
	return append(peers, network.Peer{Name: node.Name, IP: node.IP, Online: true, State: node.StateOf(node.Name)}), nil
}

func (x *Xenon) node() (*network.Node, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.net == nil {
		return nil, errors.New("This device isn't on the network yet.")
	}
	return x.net, nil
}

// ownState is this device's state, or none before it joins.
func (x *Xenon) ownState() network.State {
	node, err := x.node()
	if err != nil {
		return network.State{}
	}
	return node.StateOf(node.Name)
}
