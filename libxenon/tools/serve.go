package tools

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Path is where a device serves its tools to the network's other devices.
const Path = "/mcp"

// Tools are the tools a device serves: to its own model in this process, and
// to the network's other devices at Path.
type Tools struct{ server *mcp.Server }

// Routes adds to routes what the other devices call on this one: its tools,
// which carry every feature only the model uses.
func (t *Tools) Routes(routes *http.ServeMux) {
	// Stateless, so there are no sessions to keep or time out. A call ends
	// with its request, so a caller that stops waiting, as when its turn is
	// stopped, stops the work here too.
	routes.Handle(Path, mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return t.server },
		&mcp.StreamableHTTPOptions{Stateless: true, PropagateRequestCancellation: true}))
}

// Connect reaches the tools in this process, on a new connection each time,
// so Tools is the mcp.Transport of this device's own tools.
func (t *Tools) Connect(ctx context.Context) (mcp.Connection, error) {
	client, server := mcp.NewInMemoryTransports()
	if _, err := t.server.Connect(ctx, server, nil); err != nil {
		return nil, err
	}
	return client.Connect(ctx)
}
