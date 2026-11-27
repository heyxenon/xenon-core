package tools

import (
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Path is where a device serves its tools to the network's other devices.
const Path = "/mcp"

// Routes adds to routes what the other devices call on this one: its tools
// s, which carry every feature only the model uses.
func Routes(routes *http.ServeMux, s *mcp.Server) {
	// Stateless, so there are no sessions to keep or time out.
	routes.Handle(Path, mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s },
		&mcp.StreamableHTTPOptions{Stateless: true}))
}
