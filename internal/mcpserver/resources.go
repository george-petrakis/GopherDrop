package mcpserver

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	limitsURI = "gopherdrop://limits"
	statsURI  = "gopherdrop://stats"
)

// limitsResource is the JSON body of the limits resource.
type limitsResource struct {
	Limits
	MCPVersion string `json:"mcp_version"`
}

// registerResources adds the read-only resources. There is deliberately no
// resource template for sends: reading a resource must never have side effects
// such as burning a one-time send.
func registerResources(srv *mcp.Server, b Backend, opts Options) {
	srv.AddResource(&mcp.Resource{
		URI:         limitsURI,
		Name:        "limits",
		Description: "Server limits: maximum file size, default expiry, create rate limit.",
		MIMEType:    "application/json",
	}, func(_ context.Context, _ *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		body, err := json.Marshal(limitsResource{Limits: opts.Limits, MCPVersion: opts.Version})
		if err != nil {
			return nil, errors.New("internal error")
		}
		return jsonResource(limitsURI, body), nil
	})

	if !opts.Limits.StatsEnabled {
		return
	}
	srv.AddResource(&mcp.Resource{
		URI:         statsURI,
		Name:        "stats",
		Description: "Aggregate, content-free usage statistics.",
		MIMEType:    "application/json",
	}, func(ctx context.Context, _ *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		payload, err := b.Stats(ctx)
		if errors.Is(err, ErrStatsDisabled) {
			return nil, mcp.ResourceNotFoundError(statsURI)
		}
		if err != nil {
			return nil, errors.New("internal error")
		}
		body, err := json.Marshal(payload)
		if err != nil {
			return nil, errors.New("internal error")
		}
		return jsonResource(statsURI, body), nil
	})
}

func jsonResource(uri string, body []byte) *mcp.ReadResourceResult {
	return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{
		URI:      uri,
		MIMEType: "application/json",
		Text:     string(body),
	}}}
}
