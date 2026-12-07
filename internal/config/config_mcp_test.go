package config

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLoadConfig_MCPDefaults(t *testing.T) {
	t.Setenv("MCP_ENABLED", "")
	t.Setenv("MCP_AUTH_TOKEN", "")
	t.Setenv("PUBLIC_URL", "")

	cfg := LoadConfig()

	assert.False(t, cfg.MCPEnabled)
	assert.Empty(t, cfg.MCPAuthToken)
	assert.Empty(t, cfg.PublicURL)
}

func TestLoadConfig_MCPEnabledParsing(t *testing.T) {
	tests := []struct {
		value string
		want  bool
	}{
		{"true", true},
		{"TRUE", true},
		{" True ", true},
		{"1", true},
		{"", false},
		{"false", false},
		{"0", false},
		{"yes", false},
		{"on", false},
		{"enabled", false},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			t.Setenv("MCP_ENABLED", tt.value)
			assert.Equal(t, tt.want, LoadConfig().MCPEnabled)
		})
	}
}

func TestLoadConfig_MCPTokenAndPublicURLTrimmed(t *testing.T) {
	token := strings.Repeat("x", 32)
	t.Setenv("MCP_AUTH_TOKEN", token+"\n")
	t.Setenv("PUBLIC_URL", " https://drop.example.com/ ")

	cfg := LoadConfig()

	assert.Equal(t, token, cfg.MCPAuthToken)
	assert.Equal(t, "https://drop.example.com", cfg.PublicURL)
}

func TestValidate_MCPToken(t *testing.T) {
	base := Config{SecretKey: validKey, MCPEnabled: true}

	missing := base
	assert.EqualError(t, missing.Validate(), "MCP_ENABLED=true requires MCP_AUTH_TOKEN with at least 32 characters")

	short := base
	short.MCPAuthToken = strings.Repeat("x", MinMCPAuthTokenLen-1)
	assert.EqualError(t, short.Validate(), "MCP_ENABLED=true requires MCP_AUTH_TOKEN with at least 32 characters")

	exact := base
	exact.MCPAuthToken = strings.Repeat("x", MinMCPAuthTokenLen)
	assert.NoError(t, exact.Validate())

	long := base
	long.MCPAuthToken = strings.Repeat("x", 64)
	assert.NoError(t, long.Validate())
}

func TestValidate_MCPDisabledNeedsNoToken(t *testing.T) {
	assert.NoError(t, Config{SecretKey: validKey}.Validate())
	assert.NoError(t, Config{SecretKey: validKey, MCPAuthToken: "short"}.Validate())
}

func TestValidate_NeverPrintsToken(t *testing.T) {
	token := strings.Repeat("s", 8)
	err := Config{SecretKey: validKey, MCPEnabled: true, MCPAuthToken: token}.Validate()
	if assert.Error(t, err) {
		assert.NotContains(t, err.Error(), token)
		assert.NotContains(t, err.Error(), "8")
	}

	// Also via the environment, the way main loads it.
	t.Setenv("SECRET_KEY", validKey)
	t.Setenv("MCP_ENABLED", "true")
	t.Setenv("MCP_AUTH_TOKEN", token)
	err = LoadConfig().Validate()
	if assert.Error(t, err) {
		assert.NotContains(t, err.Error(), token)
	}
}

func TestValidate_PublicURL(t *testing.T) {
	valid := []string{"", "https://drop.example.com", "http://localhost:8080", "https://example.com/base"}
	for _, u := range valid {
		assert.NoError(t, Config{SecretKey: validKey, PublicURL: u}.Validate(), u)
	}

	invalid := []string{"drop.example.com", "ftp://drop.example.com", "https://", "/relative", "javascript:alert(1)", "http://[::1"}
	for _, u := range invalid {
		assert.EqualError(t, Config{SecretKey: validKey, PublicURL: u}.Validate(),
			"PUBLIC_URL must be an absolute http or https URL", u)
	}
}
