package sends

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jinzhu/gorm"

	"github.com/kek-Sec/gopherdrop/internal/models"
	"github.com/kek-Sec/gopherdrop/internal/security"
	"github.com/kek-Sec/gopherdrop/internal/testutil"
)

func requireInternalError(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected an internal error, got none")
	}
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrForbidden) {
		t.Fatalf("expected an internal error, got %v", err)
	}
}

func TestNewSendsRecordV2Format(t *testing.T) {
	svc, db, _ := newService(t)
	ctx := context.Background()
	for _, in := range []CreateInput{
		{Type: "text", Data: []byte("a")},
		{Type: "text", Data: []byte("b"), Password: cryptoPassword},
		{Type: "file", Data: []byte("c"), FileName: "c.txt"},
		{Type: "file", Data: []byte("d"), FileName: "d.txt", Password: cryptoPassword},
	} {
		created, err := svc.Create(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		if got := loadRow(t, db, created.Hash).CryptoFormat; got != models.CryptoFormatV2 {
			t.Fatalf("crypto format = %d, want %d", got, models.CryptoFormatV2)
		}
	}
}

func TestStrippedV2PrefixIsInternalErrorAndNotBurned(t *testing.T) {
	for _, password := range []string{"", cryptoPassword} {
		t.Run("text password="+password, func(t *testing.T) {
			svc, db, _ := newService(t)
			ctx := context.Background()
			created, err := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("guarded"), Password: password, OneTime: true})
			if err != nil {
				t.Fatal(err)
			}
			row := loadRow(t, db, created.Hash)
			db.Model(&models.Send{}).Where("hash = ?", created.Hash).UpdateColumn("data", strings.TrimPrefix(row.Data, "v2:"))

			_, err = svc.Get(ctx, created.Hash, password)
			requireInternalError(t, err)
			if countSends(t, db, created.Hash) != 1 {
				t.Fatal("a corrupted send must not be burned")
			}
		})

		t.Run("file password="+password, func(t *testing.T) {
			svc, db, _ := newService(t)
			ctx := context.Background()
			created, err := svc.Create(ctx, CreateInput{Type: "file", Data: []byte("guarded"), FileName: "a.bin", Password: password, OneTime: true})
			if err != nil {
				t.Fatal(err)
			}
			row := loadRow(t, db, created.Hash)
			raw, err := os.ReadFile(row.FilePath)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(row.FilePath, []byte(strings.TrimPrefix(string(raw), "v2:")), 0600); err != nil {
				t.Fatal(err)
			}

			_, err = svc.Get(ctx, created.Hash, password)
			requireInternalError(t, err)
			if countSends(t, db, created.Hash) != 1 {
				t.Fatal("a corrupted send must not be burned")
			}
			if _, err := os.Stat(row.FilePath); err != nil {
				t.Fatalf("a corrupted send must keep its file: %v", err)
			}
		})
	}
}

func TestEnvelopeBlobOnLegacyFormatRowIsInternalError(t *testing.T) {
	svc, db, _ := newService(t)
	ctx := context.Background()
	open, err := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("open")})
	if err != nil {
		t.Fatal(err)
	}
	guarded, err := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("guarded"), Password: cryptoPassword})
	if err != nil {
		t.Fatal(err)
	}
	openRow, guardedRow := loadRow(t, db, open.Hash), loadRow(t, db, guarded.Hash)

	tests := []struct {
		name     string
		hash     string
		format   int
		data     string
		password string
		supplied string
	}{
		{"format 0, no password", "envformat0aaaaaa", models.CryptoFormatLegacy, openRow.Data, "", ""},
		{"format 0, plaintext password", "envformat0bbbbbb", models.CryptoFormatLegacy, openRow.Data, cryptoPassword, cryptoPassword},
		{"format 1, hashed password", "envformat1aaaaaa", models.CryptoFormatLegacyHashed, guardedRow.Data, guardedRow.Password, cryptoPassword},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			row := models.Send{
				Hash: tt.hash, Type: "text", Data: tt.data, Password: tt.password, OneTime: true,
				ExpiresAt: time.Now().Add(time.Hour), CryptoFormat: tt.format,
			}
			if err := db.Create(&row).Error; err != nil {
				t.Fatal(err)
			}
			_, err := svc.Get(ctx, tt.hash, tt.supplied)
			requireInternalError(t, err)
			if countSends(t, db, tt.hash) != 1 {
				t.Fatal("an inconsistent send must not be burned")
			}
		})
	}
}

func TestPasswordFieldMustMatchFormat(t *testing.T) {
	svc, db, _ := newService(t)
	ctx := context.Background()
	created, err := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("x"), OneTime: true})
	if err != nil {
		t.Fatal(err)
	}
	data := loadRow(t, db, created.Hash).Data

	tests := []struct {
		name     string
		format   int
		password string
	}{
		{"v2 with a plaintext password", models.CryptoFormatV2, cryptoPassword},
		{"legacy hashed with a plaintext password", models.CryptoFormatLegacyHashed, cryptoPassword},
		{"legacy hashed with an empty password", models.CryptoFormatLegacyHashed, ""},
		{"unknown format", 7, ""},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hash := "badformataaaaaa" + string(rune('a'+i))
			row := models.Send{
				Hash: hash, Type: "text", Data: data, Password: tt.password, OneTime: true,
				ExpiresAt: time.Now().Add(time.Hour), CryptoFormat: tt.format,
			}
			if err := db.Create(&row).Error; err != nil {
				t.Fatal(err)
			}
			_, err := svc.Get(ctx, hash, cryptoPassword)
			requireInternalError(t, err)
			if countSends(t, db, hash) != 1 {
				t.Fatal("an inconsistent send must not be burned")
			}
		})
	}
}

func TestPreColumnRowsReadAsLegacy(t *testing.T) {
	db, err := gorm.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.DB().SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	// The sends table as 1.2.x created it: no crypto_format column.
	const ddl = `CREATE TABLE sends (hash varchar(255), type varchar(255), data varchar(255), file_path varchar(255),
		file_name varchar(255), password varchar(255), one_time bool, expires_at datetime, created_at datetime,
		updated_at datetime, PRIMARY KEY (hash))`
	if _, err := db.DB().Exec(ddl); err != nil {
		t.Fatal(err)
	}

	cfg := testutil.Config(t)
	insert := func(hash, plaintext, password string, key []byte) {
		t.Helper()
		enc, err := security.EncryptData([]byte(plaintext), key)
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.DB().Exec(`INSERT INTO sends (hash, type, data, password, one_time, expires_at) VALUES (?, 'text', ?, ?, 0, ?)`,
			hash, enc, password, time.Now().Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
	}
	insert("precolopenaaaaaa", "open legacy", "", []byte(security.PadKey(cfg.SecretKey)))
	insert("precolpwaaaaaaaa", "guarded legacy", cryptoPassword, []byte(security.PadKey(cryptoPassword)))

	if err := db.AutoMigrate(&models.Send{}).Error; err != nil {
		t.Fatal(err)
	}
	var nulls int
	if err := db.DB().QueryRow(`SELECT count(*) FROM sends WHERE crypto_format IS NULL`).Scan(&nulls); err != nil || nulls != 2 {
		t.Fatalf("pre-existing rows must have a NULL crypto_format: %d %v", nulls, err)
	}

	svc := New(cfg, db)
	ctx := context.Background()
	got, err := svc.Get(ctx, "precolopenaaaaaa", "")
	if err != nil || string(got.Data) != "open legacy" {
		t.Fatalf("NULL format without password: %v %q", err, got.Data)
	}
	got, err = svc.Get(ctx, "precolpwaaaaaaaa", cryptoPassword)
	if err != nil || string(got.Data) != "guarded legacy" {
		t.Fatalf("NULL format with password: %v %q", err, got.Data)
	}

	n, err := MigrateLegacyPasswords(ctx, db)
	if err != nil || n != 1 {
		t.Fatalf("migrate: n=%d err=%v", n, err)
	}
	row := loadRow(t, db, "precolpwaaaaaaaa")
	if row.CryptoFormat != models.CryptoFormatLegacyHashed || !security.IsPasswordHash(row.Password) {
		t.Fatalf("migrated row: format=%d", row.CryptoFormat)
	}
	if loadRow(t, db, "precolopenaaaaaa").CryptoFormat != models.CryptoFormatLegacy {
		t.Fatal("a legacy row without a password stays format 0")
	}
	got, err = svc.Get(ctx, "precolpwaaaaaaaa", cryptoPassword)
	if err != nil || string(got.Data) != "guarded legacy" {
		t.Fatalf("migrated row: %v %q", err, got.Data)
	}
}

func TestLegacyPasswordThatLooksLikeAHash(t *testing.T) {
	svc, db, _ := newService(t)
	ctx := context.Background()
	const lookalike = "$gd-argon2id$not-a-real-hash"
	insertLegacyText(t, db, "lookalikeaaaaaaa", "lookalike secret", lookalike, []byte(security.PadKey(lookalike)))

	got, err := svc.Get(ctx, "lookalikeaaaaaaa", lookalike)
	if err != nil || string(got.Data) != "lookalike secret" {
		t.Fatalf("before migration: %v %q", err, got.Data)
	}

	n, err := MigrateLegacyPasswords(ctx, db)
	if err != nil || n != 1 {
		t.Fatalf("migrate: n=%d err=%v", n, err)
	}
	row := loadRow(t, db, "lookalikeaaaaaaa")
	if row.CryptoFormat != models.CryptoFormatLegacyHashed || row.Password == lookalike {
		t.Fatalf("the row must be hashed and marked: format=%d", row.CryptoFormat)
	}

	got, err = svc.Get(ctx, "lookalikeaaaaaaa", lookalike)
	if err != nil || string(got.Data) != "lookalike secret" {
		t.Fatalf("after migration: %v %q", err, got.Data)
	}
	if _, err := svc.Get(ctx, "lookalikeaaaaaaa", "wrong"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("wrong password: %v", err)
	}
}
