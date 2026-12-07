package routes

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kek-Sec/gopherdrop/internal/config"
	"github.com/kek-Sec/gopherdrop/internal/ratelimit"
	"github.com/kek-Sec/gopherdrop/internal/testutil"
)

var mcpToken = strings.Repeat("x", 32)

const initializeBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"0"}}}`

// newMCPTestServer starts the full router over a test database.
func newMCPTestServer(t *testing.T, mutate func(*config.Config)) *httptest.Server {
	t.Helper()
	ratelimit.Create.Reset()
	cfg := testutil.Config(t)
	cfg.MCPEnabled = true
	cfg.MCPAuthToken = mcpToken
	cfg.PublicURL = "https://drop.example.com"
	cfg.Version = "9.9.9"
	if mutate != nil {
		mutate(&cfg)
	}
	ts := httptest.NewServer(SetupRouter(cfg, testutil.DB(t)))
	t.Cleanup(ts.Close)
	return ts
}

// bearerTransport adds a fixed Authorization header to every request.
type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if b.token != "" {
		r.Header.Set("Authorization", "Bearer "+b.token)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func postMCP(t *testing.T, ts *httptest.Server, header http.Header) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader(initializeBody))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestMCPNotMountedWhenDisabled(t *testing.T) {
	ts := newMCPTestServer(t, func(c *config.Config) { c.MCPEnabled = false })

	resp := postMCP(t, ts, http.Header{"Authorization": {"Bearer " + mcpToken}})
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestMCPRequiresBearer(t *testing.T) {
	ts := newMCPTestServer(t, nil)

	tests := []struct {
		name   string
		header http.Header
	}{
		{"no header", nil},
		{"wrong token", http.Header{"Authorization": {"Bearer " + strings.Repeat("y", 32)}}},
		{"truncated token", http.Header{"Authorization": {"Bearer " + mcpToken[:31]}}},
		{"wrong scheme", http.Header{"Authorization": {"Basic " + mcpToken}}},
		{"empty bearer", http.Header{"Authorization": {"Bearer "}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := postMCP(t, ts, tt.header)
			assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
		})
	}
}

func TestMCPFailsClosedWithoutConfiguredToken(t *testing.T) {
	// Validate refuses this configuration at startup; the router must also
	// refuse to serve it, whatever the client sends.
	ts := newMCPTestServer(t, func(c *config.Config) { c.MCPAuthToken = "" })

	for _, h := range []http.Header{nil, {"Authorization": {"Bearer "}}, {"Authorization": {"Bearer anything"}}} {
		resp := postMCP(t, ts, h)
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	}
}

func TestMCPInitializeAndToolsList(t *testing.T) {
	ts := newMCPTestServer(t, nil)

	ctx := context.Background()
	transport := &mcp.StreamableClientTransport{
		Endpoint:             ts.URL + "/mcp",
		HTTPClient:           &http.Client{Transport: bearerTransport{token: mcpToken}},
		DisableStandaloneSSE: true,
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, transport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { cs.Close() })

	assert.Equal(t, "gopherdrop", cs.InitializeResult().ServerInfo.Name)
	assert.Equal(t, "9.9.9", cs.InitializeResult().ServerInfo.Version)

	tools, err := cs.ListTools(ctx, nil)
	require.NoError(t, err)
	assert.Len(t, tools.Tools, 4)

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "create_text_send",
		Arguments: map[string]any{"text": "over http"},
	})
	require.NoError(t, err)
	require.False(t, res.IsError)
	raw, err := json.Marshal(res.StructuredContent)
	require.NoError(t, err)
	var created struct {
		Hash string `json:"hash"`
	}
	require.NoError(t, json.Unmarshal(raw, &created))
	assert.Len(t, created.Hash, 16)

	// The send is visible through the REST API too: one shared store.
	resp, err := http.Get(ts.URL + "/send/" + created.Hash)
	require.NoError(t, err)
	t.Cleanup(func() { resp.Body.Close() })
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestMCPOnlyAcceptsPost(t *testing.T) {
	ts := newMCPTestServer(t, nil)

	for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodPut} {
		req, err := http.NewRequest(method, ts.URL+"/mcp", nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+mcpToken)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		resp.Body.Close()
		assert.NotEqual(t, http.StatusOK, resp.StatusCode, method)
	}
}

func TestMCPOversizeBodyRejected(t *testing.T) {
	ts := newMCPTestServer(t, func(c *config.Config) { c.MaxFileSize = 1024 })

	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"create_text_send","arguments":{"text":"` +
		strings.Repeat("x", 200<<10) + `"}}}`
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+mcpToken)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { resp.Body.Close() })
	assert.GreaterOrEqual(t, resp.StatusCode, 400)
}

func TestMCPAccessLogHasNoTokenOrQuery(t *testing.T) {
	var buf bytes.Buffer
	prev := gin.DefaultWriter
	gin.DefaultWriter = &buf
	t.Cleanup(func() { gin.DefaultWriter = prev })
	prevOut := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prevOut) })

	ts := newMCPTestServer(t, nil)
	postMCP(t, ts, http.Header{"Authorization": {"Bearer " + mcpToken}})
	postMCP(t, ts, http.Header{"Authorization": {"Bearer " + strings.Repeat("y", 32)}})

	logged := buf.String()
	assert.Contains(t, logged, `/mcp`)
	assert.NotContains(t, logged, mcpToken)
	assert.NotContains(t, logged, strings.Repeat("y", 32))
	assert.NotContains(t, logged, "Authorization")
}
