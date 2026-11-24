package tools

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heyxenon/xenon/libxenon/network"
)

type deviceList struct {
	Devices []device `json:"devices"`
}

type device struct {
	Name   string `json:"name"`
	Online bool   `json:"online"`
	network.State
}

// devices lists the other devices in the network.
func (d Device) devices(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, deviceList, error) {
	peers, err := d.Peers(ctx)
	if err != nil {
		return nil, deviceList{}, err
	}
	list := deviceList{Devices: make([]device, 0, len(peers))}
	for _, p := range peers {
		list.Devices = append(list.Devices, device{Name: p.Name, Online: p.Online, State: p.State})
	}
	return nil, list, nil
}
