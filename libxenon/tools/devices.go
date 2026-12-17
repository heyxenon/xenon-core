package tools

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heyxenon/xenon-core/libxenon/network"
)

type deviceList struct {
	This    string   `json:"this"` // the device the model runs on, which it can't otherwise tell
	Devices []device `json:"devices"`
}

type device struct {
	Name   string `json:"name"`
	Online bool   `json:"online"`
	network.State
}

// devices names this device and lists the others in the network.
func (d Device) devices(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
	self, err := d.SelfName()
	if err != nil {
		return nil, nil, err
	}
	peers, err := d.Peers(ctx)
	if err != nil {
		return nil, nil, err
	}
	list := deviceList{This: self, Devices: make([]device, 0, len(peers))}
	for _, p := range peers {
		list.Devices = append(list.Devices, device{Name: p.Name, Online: p.Online, State: p.State})
	}
	return nil, list, nil
}
