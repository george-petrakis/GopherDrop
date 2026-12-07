package routes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kek-Sec/gopherdrop/internal/testutil"
)

func TestLimitsEndpointShape(t *testing.T) {
	cfg := testutil.Config(t)
	router := SetupRouter(cfg, testutil.DB(t))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/limits", nil))
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Header().Get("Content-Type"), "application/json")

	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Len(t, body, 4, "exactly the documented keys")
	assert.EqualValues(t, cfg.MaxFileSize, body["max_file_size"])
	assert.Equal(t, "24h0m0s", body["default_expiry"])
	assert.Equal(t, "1/s burst 6", body["create_rate"])
	assert.Equal(t, true, body["stats_enabled"])
}

func TestLimitsEndpointReportsStatsDisabled(t *testing.T) {
	cfg := testutil.Config(t)
	cfg.StatsEnabled = false
	router := SetupRouter(cfg, testutil.DB(t))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/limits", nil))
	require.Equal(t, http.StatusOK, w.Code)

	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, false, body["stats_enabled"])
}

func TestLimitsEndpointNeedsNoAuthEvenWithMCPEnabled(t *testing.T) {
	cfg := testutil.Config(t)
	cfg.MCPEnabled = true
	cfg.MCPAuthToken = "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"
	router := SetupRouter(cfg, testutil.DB(t))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/limits", nil))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.NotContains(t, w.Body.String(), cfg.MCPAuthToken)
}
