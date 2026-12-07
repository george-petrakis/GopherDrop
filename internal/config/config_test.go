package config

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLoadConfig_Defaults(t *testing.T) {
	// Clear environment variables to test defaults
	os.Clearenv()

	cfg := LoadConfig()

	assert.Equal(t, ":8080", cfg.ListenAddr, "ListenAddr should default to :8080")
	assert.Equal(t, "/tmp", cfg.StoragePath, "StoragePath should default to /tmp")
	assert.Equal(t, int64(10*1024*1024), cfg.MaxFileSize, "MaxFileSize should default to 10MB")
}

func TestLoadConfig_EnvVariables(t *testing.T) {
	// Set environment variables
	os.Setenv("DB_HOST", "localhost")
	os.Setenv("DB_USER", "testuser")
	os.Setenv("DB_PASSWORD", "testpass")
	os.Setenv("DB_NAME", "testdb")
	os.Setenv("DB_SSLMODE", "disable")
	os.Setenv("SECRET_KEY", "supersecret")
	os.Setenv("LISTEN_ADDR", ":9090")
	os.Setenv("STORAGE_PATH", "/var/data")
	os.Setenv("MAX_FILE_SIZE", "5242880") // 5MB

	cfg := LoadConfig()

	assert.Equal(t, "localhost", cfg.DBHost, "DBHost should match the environment variable")
	assert.Equal(t, "testuser", cfg.DBUser, "DBUser should match the environment variable")
	assert.Equal(t, "testpass", cfg.DBPass, "DBPass should match the environment variable")
	assert.Equal(t, "testdb", cfg.DBName, "DBName should match the environment variable")
	assert.Equal(t, "disable", cfg.DBSSLMode, "DBSSLMode should match the environment variable")
	assert.Equal(t, "supersecret", cfg.SecretKey, "SecretKey should match the environment variable")
	assert.Equal(t, ":9090", cfg.ListenAddr, "ListenAddr should match the environment variable")
	assert.Equal(t, "/var/data", cfg.StoragePath, "StoragePath should match the environment variable")
	assert.Equal(t, int64(5242880), cfg.MaxFileSize, "MaxFileSize should match the environment variable")
}

func TestLoadConfig_InvalidMaxFileSize(t *testing.T) {
	// Set invalid MAX_FILE_SIZE
	os.Setenv("MAX_FILE_SIZE", "invalid")

	cfg := LoadConfig()

	assert.Equal(t, int64(10*1024*1024), cfg.MaxFileSize, "MaxFileSize should default to 10MB on invalid input")
}

// validKey is an obviously fake key of the minimum length.
var validKey = strings.Repeat("x", MinSecretKeyLen)

func TestValidate_SecretKey(t *testing.T) {
	empty := Config{}.Validate()
	if assert.Error(t, empty) {
		assert.Contains(t, empty.Error(), "SECRET_KEY must be set; generate one with: openssl rand -hex 32")
		assert.Contains(t, empty.Error(), "LEGACY_EMPTY_SECRET_KEY")
	}
	short := Config{SecretKey: strings.Repeat("x", 31)}.Validate()
	if assert.Error(t, short) {
		assert.Contains(t, short.Error(), "SECRET_KEY must be at least 32 characters")
		assert.Contains(t, short.Error(), "LEGACY_SECRET_KEY")
		assert.Contains(t, short.Error(), "LEGACY_EMPTY_SECRET_KEY")
		assert.NotContains(t, short.Error(), strings.Repeat("x", 31))
	}
	assert.NoError(t, Config{SecretKey: validKey}.Validate())
	assert.NoError(t, Config{SecretKey: strings.Repeat("x", 48)}.Validate())
}

func TestValidate_RejectsPublishedSecretKeys(t *testing.T) {
	// Built from parts so the literals are not repeated as one string in source.
	published := []string{
		"supersecret" + "keysupersecretkey32",
		"change-me-to-a-long-" + "random-string",
		"super" + "secret",
	}
	for _, key := range published {
		err := Config{SecretKey: key}.Validate()
		if assert.Error(t, err, "published key of length %d", len(key)) {
			// Short samples must hit the published branch, not the length branch.
			assert.Contains(t, err.Error(), "published example value")
			assert.Contains(t, err.Error(), "LEGACY_SECRET_KEY")
			assert.NotContains(t, err.Error(), "at least 32 characters")
			assert.NotContains(t, err.Error(), key)
		}
	}
	// The check is exact and case-sensitive.
	assert.False(t, isPublishedSecretKey("Supersecret"+"keysupersecretkey32"))
	assert.False(t, isPublishedSecretKey("supersecret"+"keysupersecretkey32 "))
	assert.True(t, isPublishedSecretKey("supersecret"+"keysupersecretkey32"))
}

func TestValidate_PublishedKeyLongEnoughGetsLegacyHint(t *testing.T) {
	err := Config{SecretKey: "change-me-to-a-long-" + "random-string"}.Validate()
	if assert.Error(t, err) {
		assert.Contains(t, err.Error(), "published example value")
		assert.Contains(t, err.Error(), "LEGACY_SECRET_KEY")
	}
}

func TestValidate_LegacyOptions(t *testing.T) {
	assert.NoError(t, Config{SecretKey: validKey, LegacySecretKey: "x"}.Validate(), "legacy key has no strength rule")
	assert.NoError(t, Config{SecretKey: validKey, LegacyEmptySecretKey: true}.Validate())
	assert.EqualError(t,
		Config{SecretKey: validKey, LegacySecretKey: "old", LegacyEmptySecretKey: true}.Validate(),
		"LEGACY_SECRET_KEY and LEGACY_EMPTY_SECRET_KEY cannot both be set")
}

func TestLoadConfig_LegacyKeyIsRaw(t *testing.T) {
	t.Setenv("LEGACY_SECRET_KEY", " x ")
	assert.Equal(t, " x ", LoadConfig().LegacySecretKey)
}

func TestLoadConfig_LegacyEmptyParsing(t *testing.T) {
	tests := map[string]bool{"true": true, "1": true, "TRUE": true, "false": false, "": false, "yes": false}
	for value, want := range tests {
		t.Run(value, func(t *testing.T) {
			t.Setenv("LEGACY_EMPTY_SECRET_KEY", value)
			assert.Equal(t, want, LoadConfig().LegacyEmptySecretKey)
		})
	}
}

func TestLegacySecret(t *testing.T) {
	tests := []struct {
		name       string
		cfg        Config
		wantSecret string
		wantSource string
	}{
		{"default uses SECRET_KEY", Config{SecretKey: validKey}, validKey, "SECRET_KEY"},
		{"legacy key", Config{SecretKey: validKey, LegacySecretKey: "old"}, "old", "LEGACY_SECRET_KEY"},
		{"legacy empty", Config{SecretKey: validKey, LegacyEmptySecretKey: true}, "", "LEGACY_EMPTY_SECRET_KEY"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.wantSecret, tt.cfg.LegacySecret())
			assert.Equal(t, tt.wantSource, tt.cfg.LegacySecretSource())
		})
	}
}

func TestValidate_FromEnv(t *testing.T) {
	t.Setenv("SECRET_KEY", "")
	assert.Error(t, LoadConfig().Validate())

	t.Setenv("SECRET_KEY", validKey)
	assert.NoError(t, LoadConfig().Validate())
}
