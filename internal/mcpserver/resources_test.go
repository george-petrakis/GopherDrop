package mcpserver_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kek-Sec/gopherdrop/internal/config"
)

func resourceNames(t *testing.T, cs *mcp.ClientSession) map[string]string {
	t.Helper()
	res, err := cs.ListResources(context.Background(), nil)
	require.NoError(t, err)
	out := map[string]string{}
	for _, r := range res.Resources {
		out[r.URI] = r.Name
	}
	return out
}

func TestLimitsResource(t *testing.T) {
	eachBackend(t, nil, func(t *testing.T, e env) {
		cs := e.cs
		cfg := e.cfg

		assert.Equal(t, "limits", resourceNames(t, cs)["gopherdrop://limits"])

		res, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "gopherdrop://limits"})
		require.NoError(t, err)
		require.Len(t, res.Contents, 1)
		assert.Equal(t, "application/json", res.Contents[0].MIMEType)

		var body map[string]any
		require.NoError(t, json.Unmarshal([]byte(res.Contents[0].Text), &body))
		assert.EqualValues(t, cfg.MaxFileSize, body["max_file_size"])
		assert.Equal(t, "24h0m0s", body["default_expiry"])
		assert.Equal(t, "1/s burst 6", body["create_rate"])
		assert.Equal(t, true, body["stats_enabled"])
		assert.Equal(t, "9.9.9", body["mcp_version"])
	})
}

func TestStatsResourceWhenEnabled(t *testing.T) {
	eachBackend(t, nil, func(t *testing.T, e env) {
		cs := e.cs

		var c created
		ok(t, cs, "create_text_send", map[string]any{"text": "x"}, &c)

		assert.Equal(t, "stats", resourceNames(t, cs)["gopherdrop://stats"])
		res, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "gopherdrop://stats"})
		require.NoError(t, err)
		require.Len(t, res.Contents, 1)

		var body struct {
			Lifetime struct {
				Total int64 `json:"total"`
				Texts int64 `json:"texts"`
			} `json:"lifetime"`
		}
		require.NoError(t, json.Unmarshal([]byte(res.Contents[0].Text), &body))
		assert.EqualValues(t, 1, body.Lifetime.Total)
		assert.EqualValues(t, 1, body.Lifetime.Texts)
	})
}

func TestStatsResourceDisabled(t *testing.T) {
	eachBackend(t, func(c *config.Config) { c.StatsEnabled = false }, func(t *testing.T, e env) {
		cs := e.cs

		names := resourceNames(t, cs)
		assert.Contains(t, names, "gopherdrop://limits")
		assert.NotContains(t, names, "gopherdrop://stats")

		_, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "gopherdrop://stats"})
		require.Error(t, err)
	})
}

func TestSendsAreNotResources(t *testing.T) {
	eachBackend(t, nil, func(t *testing.T, e env) {
		cs := e.cs

		var c created
		ok(t, cs, "create_text_send", map[string]any{"text": "x", "one_time": true}, &c)

		_, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "gopherdrop://send/" + c.Hash})
		require.Error(t, err)

		// The failed read must not have burned the send.
		var ch checked
		ok(t, cs, "check_send", map[string]any{"hash": c.Hash}, &ch)
		assert.True(t, ch.Exists)
	})
}
