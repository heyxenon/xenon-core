package bind

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heyxenon/xenon/libxenon/network"
)

// toolsOn reaches a device's tools over the network.
type toolsOn struct {
	x      *Xenon
	device string
}

func (t toolsOn) Connect(ctx context.Context) (mcp.Connection, error) {
	node, err := t.x.node()
	if err != nil {
		return nil, err
	}
	return (&mcp.StreamableClientTransport{
		Endpoint:   fmt.Sprintf("http://%s:%d/mcp", t.device, t.x.config.PeerPort),
		HTTPClient: node.HTTPClient(),
	}).Connect(ctx)
}

// ownTools reaches this device's own tools the way the other devices do. Its
// name is known only once Start has joined.
type ownTools struct{ x *Xenon }

func (t ownTools) Connect(ctx context.Context) (mcp.Connection, error) {
	node, err := t.x.node()
	if err != nil {
		return nil, err
	}
	return toolsOn{t.x, node.Name}.Connect(ctx)
}

func (x *Xenon) peers(ctx context.Context) ([]network.Peer, error) {
	node, err := x.node()
	if err != nil {
		return nil, err
	}
	return node.Peers(ctx)
}

func (x *Xenon) node() (*network.Node, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.net == nil {
		return nil, errors.New("not on the network yet")
	}
	return x.net, nil
}
