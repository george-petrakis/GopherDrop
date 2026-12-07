package mcpserver_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/kek-Sec/gopherdrop/internal/config"
	"github.com/kek-Sec/gopherdrop/internal/mcpserver"
	"github.com/kek-Sec/gopherdrop/internal/ratelimit"
	"github.com/kek-Sec/gopherdrop/internal/routes"
	"github.com/kek-Sec/gopherdrop/internal/testutil"
)

const testPublicURL = "https://drop.example.com"

func init() {
	gin.SetMode(gin.TestMode)
	// Keep the HTTP backend router's access log out of test output. Tests
	// that inspect it swap the writer before building a session.
	gin.DefaultWriter = io.Discard
}

// Backend names for the table tests.
const (
	backendLocal = "local"
	backendHTTP  = "http"
)

var backendNames = []string{backendLocal, backendHTTP}

// env is one connected MCP client session plus the configuration behind it.
type env struct {
	cs      *mcp.ClientSession
	cfg     config.Config
	backend string
}

// eachBackend runs fn once per Backend implementation. LocalBackend calls the
// sends service directly; HTTPBackend goes through a real gin router served by
// httptest, so both must produce identical tool behaviour.
func eachBackend(t *testing.T, mutate func(*config.Config), fn func(t *testing.T, e env)) {
	t.Helper()
	for _, name := range backendNames {
		t.Run(name, func(t *testing.T) {
			fn(t, newEnv(t, name, mutate))
		})
	}
}

// newEnv starts an MCP server over the named backend on a fresh test database
// and returns a connected client session. It resets the shared rate limiter.
func newEnv(t *testing.T, backend string, mutate func(*config.Config)) env {
	t.Helper()
	ratelimit.Create.Reset()
	cfg := testutil.Config(t)
	cfg.PublicURL = testPublicURL
	cfg.Version = "9.9.9"
	if mutate != nil {
		mutate(&cfg)
	}
	db := testutil.DB(t)

	var (
		b      mcpserver.Backend
		limits = mcpserver.LimitsFromConfig(cfg)
	)
	switch backend {
	case backendLocal:
		b = mcpserver.NewLocalBackend(cfg, db)
	case backendHTTP:
		ts := httptest.NewServer(routes.SetupRouter(cfg, db))
		t.Cleanup(ts.Close)
		hb := mcpserver.NewHTTPBackend(ts.URL, ts.Client())
		var err error
		limits, err = hb.FetchLimits(context.Background())
		require.NoError(t, err)
		b = hb
	default:
		t.Fatalf("unknown backend %q", backend)
	}

	srv := mcpserver.New(b, mcpserver.Options{
		Version:   cfg.Version,
		PublicURL: cfg.PublicURL,
		Limits:    limits,
	})

	ctx := context.Background()
	ct, st := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, st, nil)
	require.NoError(t, err)
	t.Cleanup(func() { ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	require.NoError(t, err)
	t.Cleanup(func() { cs.Close() })
	return env{cs: cs, cfg: cfg, backend: backend}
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
