package sends

import (
	"context"
	"strings"
	"testing"

	"github.com/kek-Sec/gopherdrop/internal/config"
	"github.com/kek-Sec/gopherdrop/internal/security"
	"github.com/kek-Sec/gopherdrop/internal/testutil"
)

const legacyTestKey = "legacy-test-key"

func TestLegacyPasswordlessReadUsesLegacySecret(t *testing.T) {
	tests := []struct {
		name      string
		configure func(c *config.Config)
		oldKey    string
	}{
		{"legacy key", func(c *config.Config) { c.LegacySecretKey = legacyTestKey }, legacyTestKey},
		{"legacy empty key", func(c *config.Config) { c.LegacyEmptySecretKey = true }, ""},
		{"default is SECRET_KEY", func(c *config.Config) {}, strings.Repeat("x", 32)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.DB(t)
			cfg := testutil.Config(t)
			tt.configure(&cfg)
			svc := New(cfg, db)

			insertLegacyText(t, db, "legacykeyaaaaaaa", "old secret", "", []byte(security.PadKey(tt.oldKey)))

			got, err := svc.Get(context.Background(), "legacykeyaaaaaaa", "")
			if err != nil || string(got.Data) != "old secret" {
				t.Fatalf("legacy read: %v %q", err, got.Data)
			}
		})
	}
}

func TestLegacySecretNeverTouchesV2(t *testing.T) {
	db := testutil.DB(t)
	cfg := testutil.Config(t)
	cfg.LegacySecretKey = legacyTestKey
	ctx := context.Background()

	created, err := New(cfg, db).Create(ctx, CreateInput{Type: "text", Data: []byte("new secret")})
	if err != nil {
		t.Fatal(err)
	}

	cfg.LegacySecretKey = "a-different-legacy-key"
	got, err := New(cfg, db).Get(ctx, created.Hash, "")
	if err != nil || string(got.Data) != "new secret" {
		t.Fatalf("a v2 send must not depend on the legacy secret: %v %q", err, got.Data)
	}
}
