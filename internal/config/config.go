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

	// LegacySecretKey (LEGACY_SECRET_KEY) is used only to decrypt sends without a password that were
	// created before 1.3.0. Read raw, never trimmed. Never logged.
	LegacySecretKey string
	// LegacyEmptySecretKey (LEGACY_EMPTY_SECRET_KEY) declares that pre-1.3.0 versions ran with an
	// empty SECRET_KEY, so legacy passwordless sends are read with the empty key.
	LegacyEmptySecretKey bool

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

// MinSecretKeyLen is the minimum length of SECRET_KEY.
const MinSecretKeyLen = 32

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
	// Read raw: pre-1.3.0 versions padded the untrimmed value, so it must not be trimmed.
	cfg.LegacySecretKey = os.Getenv("LEGACY_SECRET_KEY")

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

	legacyEmpty := strings.ToLower(strings.TrimSpace(os.Getenv("LEGACY_EMPTY_SECRET_KEY")))
	cfg.LegacyEmptySecretKey = legacyEmpty == "true" || legacyEmpty == "1"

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
		return errors.New("SECRET_KEY must be set; generate one with: openssl rand -hex 32. " +
			"If this instance previously ran with an empty SECRET_KEY and has existing sends, set a new strong " +
			"SECRET_KEY and LEGACY_EMPTY_SECRET_KEY=true so old passwordless sends stay readable")
	}
	// The published check runs first: two of the published samples are shorter than the minimum, and
	// their holders must be told about LEGACY_SECRET_KEY rather than just to lengthen the key.
	if isPublishedSecretKey(c.SecretKey) {
		return errors.New("SECRET_KEY is a published example value; generate a new one with openssl rand -hex 32 " +
			"and set LEGACY_SECRET_KEY to the old value (see the upgrade notes in the Readme)")
	}
	if len(c.SecretKey) < MinSecretKeyLen {
		return errors.New("SECRET_KEY must be at least 32 characters; generate one with: openssl rand -hex 32. " +
			"If this instance already has sends, keep the old key readable: set LEGACY_SECRET_KEY to the old value " +
			"(or LEGACY_EMPTY_SECRET_KEY=true if it was empty), otherwise passwordless sends become unreadable " +
			"(see the upgrade notes in the Readme)")
	}
	if c.LegacySecretKey != "" && c.LegacyEmptySecretKey {
		return errors.New("LEGACY_SECRET_KEY and LEGACY_EMPTY_SECRET_KEY cannot both be set")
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

// LegacySecret returns the secret that pre-1.3.0 versions used for sends without a password:
// LegacySecretKey if set, "" if LegacyEmptySecretKey, otherwise SecretKey.
func (c Config) LegacySecret() string {
	switch {
	case c.LegacySecretKey != "":
		return c.LegacySecretKey
	case c.LegacyEmptySecretKey:
		return ""
	default:
		return c.SecretKey
	}
}

// LegacySecretSource names where LegacySecret comes from, for a startup log line:
// "LEGACY_SECRET_KEY", "LEGACY_EMPTY_SECRET_KEY" or "SECRET_KEY". Never the value.
func (c Config) LegacySecretSource() string {
	switch {
	case c.LegacySecretKey != "":
		return "LEGACY_SECRET_KEY"
	case c.LegacyEmptySecretKey:
		return "LEGACY_EMPTY_SECRET_KEY"
	default:
		return "SECRET_KEY"
	}
}
