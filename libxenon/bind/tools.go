package bind

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heyxenon/xenon/libxenon/network"
	"github.com/heyxenon/xenon/libxenon/tools"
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
		client, server := mcp.NewInMemoryTransports()
		if _, err := t.x.tools.Connect(ctx, server, nil); err != nil {
			return nil, err
		}
		return client.Connect(ctx)
	}
	return (&mcp.StreamableClientTransport{
		Endpoint:   fmt.Sprintf("http://%s:%d%s", t.device, t.x.config.PeerPort, tools.Path),
		HTTPClient: node.HTTPClient(),
	}).Connect(ctx)
}

// ownTools reaches this device's own tools. The device's name is known only
// once Start has joined.
type ownTools struct{ x *Xenon }

func (t ownTools) Connect(ctx context.Context) (mcp.Connection, error) {
	node, err := t.x.node()
	if err != nil {
		return nil, err
	}
	return toolsOn{t.x, node.Name}.Connect(ctx)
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
