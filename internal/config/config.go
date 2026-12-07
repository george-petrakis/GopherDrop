// Package config provides application configuration loading from environment variables.
package config

import (
	"errors"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// Config holds all environment-based configuration.
type Config struct {
	DBHost       string
	DBUser       string
	DBPass       string
	DBName       string
	DBSSLMode    string
	SecretKey    string
	ListenAddr   string
	StoragePath  string
	MaxFileSize  int64
	StatsEnabled bool

	// MCPEnabled mounts the MCP endpoint (POST /mcp) when true (MCP_ENABLED).
	MCPEnabled bool
	// MCPAuthToken is the bearer token required by POST /mcp (MCP_AUTH_TOKEN).
	// It must never be logged or included in an error.
	MCPAuthToken string
	// PublicURL is the externally visible base URL used to build share links
	// (PUBLIC_URL), without a trailing slash.
	PublicURL string
	// Version is the build version. It is set by main, not read from the environment.
	Version string
}

// MinMCPAuthTokenLen is the minimum length of MCP_AUTH_TOKEN when MCP is enabled.
const MinMCPAuthTokenLen = 32

// LoadConfig returns a Config object populated from environment variables.
func LoadConfig() Config {
	cfg := Config{
		DBHost:      os.Getenv("DB_HOST"),
		DBUser:      os.Getenv("DB_USER"),
		DBPass:      os.Getenv("DB_PASSWORD"),
		DBName:      os.Getenv("DB_NAME"),
		DBSSLMode:   os.Getenv("DB_SSLMODE"),
		SecretKey:   os.Getenv("SECRET_KEY"),
		ListenAddr:  os.Getenv("LISTEN_ADDR"),
		StoragePath: os.Getenv("STORAGE_PATH"),
	}

	if cfg.ListenAddr == "" {
		cfg.ListenAddr = ":8080"
	}
	if cfg.StoragePath == "" {
		cfg.StoragePath = "/tmp"
	}

	maxFileSizeStr := os.Getenv("MAX_FILE_SIZE")
	if maxFileSizeStr == "" {
		// Default 10MB if not set
		cfg.MaxFileSize = 10 * 1024 * 1024
	} else {
		size, err := strconv.ParseInt(maxFileSizeStr, 10, 64)
		if err != nil {
			cfg.MaxFileSize = 10 * 1024 * 1024
		} else {
			cfg.MaxFileSize = size
		}
	}

	statsEnabledStr := strings.ToLower(strings.TrimSpace(os.Getenv("STATS_ENABLED")))
	cfg.StatsEnabled = statsEnabledStr != "false" && statsEnabledStr != "0"

	mcpEnabled := strings.ToLower(strings.TrimSpace(os.Getenv("MCP_ENABLED")))
	cfg.MCPEnabled = mcpEnabled == "true" || mcpEnabled == "1"
	// Trimmed because secret stores often append a trailing newline.
	cfg.MCPAuthToken = strings.TrimSpace(os.Getenv("MCP_AUTH_TOKEN"))
	cfg.PublicURL = strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_URL")), "/")

	return cfg
}

// Validate checks the configuration for values the server cannot run safely
// with. Error messages never contain secret values.
func (c Config) Validate() error {
	if c.SecretKey == "" {
		return errors.New("SECRET_KEY must be set")
	}
	if c.MCPEnabled && len(c.MCPAuthToken) < MinMCPAuthTokenLen {
		return errors.New("MCP_ENABLED=true requires MCP_AUTH_TOKEN with at least 32 characters")
	}
	if c.PublicURL != "" {
		u, err := url.Parse(c.PublicURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("PUBLIC_URL must be an absolute http or https URL")
		}
	}
	return nil
}
