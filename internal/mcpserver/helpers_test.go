package mcpserver_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/kek-Sec/gopherdrop/internal/config"
	"github.com/kek-Sec/gopherdrop/internal/mcpserver"
	"github.com/kek-Sec/gopherdrop/internal/ratelimit"
	"github.com/kek-Sec/gopherdrop/internal/testutil"
)

const testPublicURL = "https://drop.example.com"

// newSession starts an MCP server over a LocalBackend on a fresh test
// database and returns a connected client session.
func newSession(t *testing.T, mutate func(*config.Config)) (*mcp.ClientSession, config.Config) {
	t.Helper()
	ratelimit.Create.Reset()
	cfg := testutil.Config(t)
	cfg.PublicURL = testPublicURL
	cfg.Version = "9.9.9"
	if mutate != nil {
		mutate(&cfg)
	}
	db := testutil.DB(t)
	srv := mcpserver.New(mcpserver.NewLocalBackend(cfg, db), mcpserver.Options{
		Version:   cfg.Version,
		PublicURL: cfg.PublicURL,
		Limits:    mcpserver.LimitsFromConfig(cfg),
	})

	ctx := context.Background()
	ct, st := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, st, nil)
	require.NoError(t, err)
	t.Cleanup(func() { ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	require.NoError(t, err)
	t.Cleanup(func() { cs.Close() })
	return cs, cfg
}

// call invokes a tool and returns the raw result.
func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	return res
}

// ok calls a tool, requires success and decodes the structured output into out.
func ok(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, out any) *mcp.CallToolResult {
	t.Helper()
	res := call(t, cs, name, args)
	require.False(t, res.IsError, "tool %s failed: %s", name, errText(res))
	raw, err := json.Marshal(res.StructuredContent)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, out))
	return res
}

// errText returns the text of a tool error result.
func errText(res *mcp.CallToolResult) string {
	var sb strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	return sb.String()
}

// requireToolError calls a tool and requires a tool error with the exact message.
func requireToolError(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, msg string) {
	t.Helper()
	res := call(t, cs, name, args)
	require.True(t, res.IsError, "expected a tool error from %s", name)
	require.Equal(t, msg, errText(res))
}

type created struct {
	Hash              string `json:"hash"`
	URL               string `json:"url"`
	ExpiresAt         string `json:"expires_at"`
	OneTime           bool   `json:"one_time"`
	PasswordProtected bool   `json:"password_protected"`
}

type checked struct {
	Exists           bool `json:"exists"`
	RequiresPassword bool `json:"requires_password"`
}

type got struct {
	Type          string `json:"type"`
	Text          string `json:"text"`
	Filename      string `json:"filename"`
	Size          int    `json:"size"`
	ContentBase64 string `json:"content_base64"`
}
