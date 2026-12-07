// Package mcpserver exposes GopherDrop as a Model Context Protocol server.
//
// The server offers four tools (create_text_send, create_file_send,
// check_send, get_send) and read-only resources. It is transport agnostic:
// New builds a *mcp.Server over a Backend, and callers attach stdio or
// streamable HTTP. Nothing in this package logs, so secrets, hashes, file
// names and tokens cannot leak through it.
package mcpserver

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// serverInstructions is shown to MCP clients and the model.
const serverInstructions = "GopherDrop shares secrets through unguessable links. " +
	"Creating a send is safe; reading one with get_send exposes the secret to this conversation and burns one-time sends. " +
	"Never put passwords into URLs or messages."

// Options configures New.
type Options struct {
	// Version is reported as the server version and in the limits resource.
	Version string
	// PublicURL is the externally visible base URL used to build share links.
	// When empty, create results carry no url.
	PublicURL string
	// Limits is served as the gopherdrop://limits resource and bounds inputs.
	Limits Limits
}

// New returns an MCP server with the GopherDrop tools and resources over b.
// It performs no I/O.
func New(b Backend, opts Options) *mcp.Server {
	srv := mcp.NewServer(
		&mcp.Implementation{Name: "gopherdrop", Version: opts.Version},
		&mcp.ServerOptions{
			Instructions: serverInstructions,
			// An empty capability set drops the default logging capability;
			// tools and resources are inferred from what is registered.
			Capabilities: &mcp.ServerCapabilities{},
		},
	)
	registerTools(srv, b, opts)
	registerResources(srv, b, opts)
	return srv
}

// MaxRequestBodyBytes returns the largest JSON-RPC request body worth
// accepting for a given maximum file size: the base64 encoding of a maximal
// file plus 64 KiB of envelope.
func MaxRequestBodyBytes(maxFileSize int64) int64 {
	if maxFileSize < 0 {
		maxFileSize = 0
	}
	return encodedLen(maxFileSize) + 64<<10
}

// encodedLen returns the length of n bytes in padded standard base64.
func encodedLen(n int64) int64 {
	return (n + 2) / 3 * 4
}
