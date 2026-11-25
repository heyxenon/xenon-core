package thinking

import (
	"context"
	"slices"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"
)

// pictures holds the images tools returned since the last model call. ADK's
// MCP toolset shows the model only a placeholder for an image, so the
// toolset's MCP client keeps each image here, and the next model call gets
// them as image parts after the tool results. Older images aren't sent
// again, so they don't fill the context.
type pictures struct {
	mu   sync.Mutex
	kept []*genai.Part
}

// keep is MCP client middleware: it keeps the images of every tool result.
func (p *pictures) keep(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		res, err := next(ctx, method, req)
		if result, ok := res.(*mcp.CallToolResult); ok && err == nil {
			p.add(result.Content)
		}
		return res, err
	}
}

func (p *pictures) add(content []mcp.Content) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range content {
		if image, ok := c.(*mcp.ImageContent); ok {
			p.kept = append(p.kept, &genai.Part{InlineData: &genai.Blob{MIMEType: image.MIMEType, Data: image.Data}})
		}
	}
}

// show runs before each model call: it adds the kept images to the request,
// after the tool results they came with, which are its last content.
func (p *pictures) show(_ agent.Context, req *model.LLMRequest) (*model.LLMResponse, error) {
	p.mu.Lock()
	images := p.kept
	p.kept = nil
	p.mu.Unlock()
	if len(images) == 0 {
		return nil, nil
	}
	// A new content, so the chat's stored one stays without the images.
	last := req.Contents[len(req.Contents)-1]
	req.Contents[len(req.Contents)-1] = &genai.Content{Role: last.Role, Parts: append(slices.Clone(last.Parts), images...)}
	return nil, nil
}
