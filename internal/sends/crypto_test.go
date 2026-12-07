package sends

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jinzhu/gorm"

	"github.com/kek-Sec/gopherdrop/internal/models"
	"github.com/kek-Sec/gopherdrop/internal/security"
)

const cryptoPassword = "pw-crypto-check"

func loadRow(t *testing.T, db *gorm.DB, hash string) models.Send {
	t.Helper()
	var m models.Send
	if err := db.First(&m, "hash = ?", hash).Error; err != nil {
		t.Fatalf("load row: %v", err)
	}
	return m
}

// insertLegacyText stores a send in the pre 1.3.0 format: AES-CFB with a
// zero-padded key and, optionally, a plaintext password.
func insertLegacyText(t *testing.T, db *gorm.DB, hash, plaintext, storedPassword string, key []byte) {
	t.Helper()
	enc, err := security.EncryptData([]byte(plaintext), key)
	if err != nil {
		t.Fatal(err)
	}
	row := models.Send{
		Hash:      hash,
		Type:      "text",
		Data:      enc,
		Password:  storedPassword,
		ExpiresAt: time.Now().Add(time.Hour),
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
}

func TestNewSendsUseV2Format(t *testing.T) {
	svc, db, cfg := newService(t)
	ctx := context.Background()

	text, err := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("text-marker"), Password: cryptoPassword})
	if err != nil {
		t.Fatal(err)
	}
	row := loadRow(t, db, text.Hash)
	if !strings.HasPrefix(row.Data, "v2:") {
		t.Fatalf("text Data should be a v2 envelope, got prefix %.6s", row.Data)
	}
	if !strings.HasPrefix(row.Password, "$gd-argon2id$") || strings.Contains(row.Password, cryptoPassword) {
		t.Fatal("Password should be an argon2id hash without the plaintext")
	}

	file, err := svc.Create(ctx, CreateInput{Type: "file", Data: []byte("file-marker"), FileName: "a.txt", Password: cryptoPassword})
	if err != nil {
		t.Fatal(err)
	}
	onDisk, err := os.ReadFile(filepath.Join(cfg.StoragePath, file.Hash))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(onDisk, []byte("v2:")) || bytes.Contains(onDisk, []byte("file-marker")) {
		t.Fatal("file on disk should be a v2 envelope without the plaintext")
	}

	open, err := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("open")})
	if err != nil {
		t.Fatal(err)
	}
	row = loadRow(t, db, open.Hash)
	if !strings.HasPrefix(row.Data, "v2:") || row.Password != "" {
		t.Fatalf("a send without a password keeps Password empty and uses v2: %+v", row)
	}
}

func TestV2PasswordRules(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()
	created, err := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("guarded"), Password: cryptoPassword})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Get(ctx, created.Hash, ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("empty password: %v", err)
	}
	if _, err := svc.Get(ctx, created.Hash, "wrong"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("wrong password: %v", err)
	}
	got, err := svc.Get(ctx, created.Hash, cryptoPassword)
	if err != nil || string(got.Data) != "guarded" {
		t.Fatalf("right password: %v %q", err, got.Data)
	}
}

func TestV2SendWithoutPasswordIgnoresSuppliedPassword(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()
	created, _ := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("open")})
	got, err := svc.Get(ctx, created.Hash, "anything")
	if err != nil || string(got.Data) != "open" {
		t.Fatalf("supplied password must be ignored: %v %q", err, got.Data)
	}
}

func TestTamperedV2DataIsInternalError(t *testing.T) {
	svc, db, _ := newService(t)
	ctx := context.Background()
	created, _ := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("guarded"), Password: cryptoPassword, OneTime: true})

	row := loadRow(t, db, created.Hash)
	tampered := []byte(row.Data)
	i := len(tampered) - 6
	if tampered[i] == 'A' {
		tampered[i] = 'B'
	} else {
		tampered[i] = 'A'
	}
	db.Model(&models.Send{}).Where("hash = ?", created.Hash).UpdateColumn("data", string(tampered))

	_, err := svc.Get(ctx, created.Hash, cryptoPassword)
	if !errors.Is(err, security.ErrDecrypt) {
		t.Fatalf("expected ErrDecrypt, got %v", err)
	}
	if errors.Is(err, ErrForbidden) || errors.Is(err, ErrNotFound) {
		t.Fatalf("a tampered row must be an internal error, got %v", err)
	}
	if countSends(t, db, created.Hash) != 1 {
		t.Fatal("a failed decrypt must not burn a one-time send")
	}
}

func TestSwappedV2DataFailsToOpen(t *testing.T) {
	svc, db, _ := newService(t)
	ctx := context.Background()
	a, _ := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("first")})
	b, _ := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("second")})

	rowA := loadRow(t, db, a.Hash)
	db.Model(&models.Send{}).Where("hash = ?", b.Hash).UpdateColumn("data", rowA.Data)

	if _, err := svc.Get(ctx, b.Hash, ""); !errors.Is(err, security.ErrDecrypt) {
		t.Fatalf("data copied between rows must fail the AAD check, got %v", err)
	}
}

func TestV2TypeConfusionFailsToOpen(t *testing.T) {
	svc, db, _ := newService(t)
	ctx := context.Background()
	created, _ := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("text body")})
	db.Model(&models.Send{}).Where("hash = ?", created.Hash).UpdateColumn("type", "file")
	if _, err := db.DB().Exec("UPDATE sends SET file_path = ? WHERE hash = ?", filepath.Join(t.TempDir(), "missing"), created.Hash); err != nil {
		t.Fatal(err)
	}
	row := loadRow(t, db, created.Hash)
	if err := os.WriteFile(row.FilePath, []byte(row.Data), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Get(ctx, created.Hash, ""); !errors.Is(err, security.ErrDecrypt) {
		t.Fatalf("a text envelope served as a file must fail the AAD check, got %v", err)
	}
}

func TestLegacyTextWithoutPasswordIsReadable(t *testing.T) {
	svc, db, cfg := newService(t)
	ctx := context.Background()
	insertLegacyText(t, db, "legacytextaaaaaa", "legacy open", "", []byte(security.PadKey(cfg.SecretKey)))

	got, err := svc.Get(ctx, "legacytextaaaaaa", "")
	if err != nil || string(got.Data) != "legacy open" {
		t.Fatalf("legacy read: %v %q", err, got.Data)
	}
	got, err = svc.Get(ctx, "legacytextaaaaaa", "ignored-password")
	if err != nil || string(got.Data) != "legacy open" {
		t.Fatalf("a supplied password must be ignored on a send without one: %v %q", err, got.Data)
	}
}

func TestLegacyPlaintextPasswordRules(t *testing.T) {
	svc, db, _ := newService(t)
	ctx := context.Background()
	insertLegacyText(t, db, "legacypwaaaaaaaa", "legacy guarded", cryptoPassword, []byte(security.PadKey(cryptoPassword)))

	if _, err := svc.Get(ctx, "legacypwaaaaaaaa", ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("empty password: %v", err)
	}
	if _, err := svc.Get(ctx, "legacypwaaaaaaaa", "wrong"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("wrong password: %v", err)
	}
	got, err := svc.Get(ctx, "legacypwaaaaaaaa", cryptoPassword)
	if err != nil || string(got.Data) != "legacy guarded" {
		t.Fatalf("right password: %v %q", err, got.Data)
	}
	requires, err := svc.Check(ctx, "legacypwaaaaaaaa")
	if err != nil || !requires {
		t.Fatalf("check: %v %v", requires, err)
	}
}

func TestLegacyFileIsReadable(t *testing.T) {
	svc, db, cfg := newService(t)
	ctx := context.Background()
	payload := []byte{0x00, 0x10, 0xff, 'z'}
	enc, err := security.EncryptData(payload, []byte(security.PadKey(cfg.SecretKey)))
	if err != nil {
		t.Fatal(err)
	}
	fp := filepath.Join(cfg.StoragePath, "legacyfileaaaaaa")
	if err := os.WriteFile(fp, []byte(enc), 0600); err != nil {
		t.Fatal(err)
	}
	row := models.Send{Hash: "legacyfileaaaaaa", Type: "file", FilePath: fp, FileName: "old.bin", ExpiresAt: time.Now().Add(time.Hour)}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}

	got, err := svc.Get(ctx, "legacyfileaaaaaa", "")
	if err != nil {
		t.Fatalf("legacy file read: %v", err)
	}
	if got.Type != "file" || got.FileName != "old.bin" || !bytes.Equal(got.Data, payload) {
		t.Fatalf("unexpected retrieved value: %+v", got)
	}
}

func TestLegacyPlaintextRowWithEnvelopeIsInternalError(t *testing.T) {
	svc, db, _ := newService(t)
	ctx := context.Background()
	created, _ := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("x")})
	db.Model(&models.Send{}).Where("hash = ?", created.Hash).UpdateColumn("password", cryptoPassword)

	_, err := svc.Get(ctx, created.Hash, cryptoPassword)
	if err == nil || errors.Is(err, ErrForbidden) || errors.Is(err, ErrNotFound) {
		t.Fatalf("expected an internal error, got %v", err)
	}
}

func TestMalformedStoredHashIsInternalError(t *testing.T) {
	svc, db, _ := newService(t)
	ctx := context.Background()
	created, _ := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("x"), Password: cryptoPassword})
	db.Model(&models.Send{}).Where("hash = ?", created.Hash).UpdateColumn("password", "$gd-argon2id$garbage")

	_, err := svc.Get(ctx, created.Hash, cryptoPassword)
	if !errors.Is(err, security.ErrMalformedHash) {
		t.Fatalf("expected ErrMalformedHash, got %v", err)
	}
	if errors.Is(err, ErrForbidden) {
		t.Fatal("a malformed hash is a server problem, not a wrong password")
	}
}

func TestMigrateLegacyPasswords(t *testing.T) {
	svc, db, cfg := newService(t)
	ctx := context.Background()
	insertLegacyText(t, db, "migratepwaaaaaaa", "migrated", cryptoPassword, []byte(security.PadKey(cryptoPassword)))
	insertLegacyText(t, db, "migrateopenaaaaa", "no password", "", []byte(security.PadKey(cfg.SecretKey)))
	fresh, _ := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("fresh"), Password: cryptoPassword})
	freshBefore := loadRow(t, db, fresh.Hash).Password

	n, err := MigrateLegacyPasswords(ctx, db)
	if err != nil || n != 1 {
		t.Fatalf("migrate: n=%d err=%v", n, err)
	}

	row := loadRow(t, db, "migratepwaaaaaaa")
	if !strings.HasPrefix(row.Password, "$gd-argon2id$") || strings.Contains(row.Password, cryptoPassword) {
		t.Fatal("legacy password should now be an argon2id hash")
	}
	if loadRow(t, db, fresh.Hash).Password != freshBefore {
		t.Fatal("rows that already hold a hash must not be rewritten")
	}
	if loadRow(t, db, "migrateopenaaaaa").Password != "" {
		t.Fatal("rows without a password must stay without one")
	}

	got, err := svc.Get(ctx, "migratepwaaaaaaa", cryptoPassword)
	if err != nil || string(got.Data) != "migrated" {
		t.Fatalf("migrated row with the right password: %v %q", err, got.Data)
	}
	if _, err := svc.Get(ctx, "migratepwaaaaaaa", "wrong"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("migrated row with a wrong password: %v", err)
	}
	if _, err := svc.Get(ctx, "migratepwaaaaaaa", ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("migrated row with no password: %v", err)
	}

	n, err = MigrateLegacyPasswords(ctx, db)
	if err != nil || n != 0 {
		t.Fatalf("second run must be a no-op: n=%d err=%v", n, err)
	}
}

func TestMigrateLegacyPasswordsHonoursContext(t *testing.T) {
	_, db, _ := newService(t)
	insertLegacyText(t, db, "migratectxaaaaaa", "x", cryptoPassword, []byte(security.PadKey(cryptoPassword)))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	n, err := MigrateLegacyPasswords(ctx, db)
	if !errors.Is(err, context.Canceled) || n != 0 {
		t.Fatalf("expected context.Canceled with n=0, got n=%d err=%v", n, err)
	}
	if loadRow(t, db, "migratectxaaaaaa").Password != cryptoPassword {
		t.Fatal("a cancelled migration must not change rows")
	}
}

func TestErrorsDoNotLeakSecrets(t *testing.T) {
	svc, db, _ := newService(t)
	ctx := context.Background()
	created, _ := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("leak-marker"), Password: cryptoPassword})
	row := loadRow(t, db, created.Hash)
	db.Model(&models.Send{}).Where("hash = ?", created.Hash).UpdateColumn("data", "v2:AAAA")

	_, err := svc.Get(ctx, created.Hash, cryptoPassword)
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, secret := range []string{created.Hash, cryptoPassword, "leak-marker", row.Password} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaks a secret: %v", err)
		}
	}
}

func TestMigrateLegacyPasswordsResumesAfterRowFailure(t *testing.T) {
	_, db, _ := newService(t)
	hashes := []string{"resumeoneaaaaaaa", "resumetwoaaaaaaa", "resumethreeaaaaa"}
	for _, h := range hashes {
		insertLegacyText(t, db, h, "x", cryptoPassword, []byte(security.PadKey(cryptoPassword)))
	}
	if err := db.Exec(`CREATE TRIGGER block_one BEFORE UPDATE ON sends
		WHEN OLD.hash = 'resumetwoaaaaaaa'
		BEGIN SELECT RAISE(ABORT, 'blocked'); END`).Error; err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	n, err := MigrateLegacyPasswords(ctx, db)
	if n != 2 || err == nil {
		t.Fatalf("first pass: want 2 migrated and an error, got n=%d err=%v", n, err)
	}
	if !strings.Contains(err.Error(), "1 legacy send passwords not migrated") {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, secret := range []string{cryptoPassword, "resumetwoaaaaaaa"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaks a secret: %v", err)
		}
	}

	if err := db.Exec(`DROP TRIGGER block_one`).Error; err != nil {
		t.Fatal(err)
	}
	n, err = MigrateLegacyPasswords(ctx, db)
	if n != 1 || err != nil {
		t.Fatalf("second pass: want 1 migrated and no error, got n=%d err=%v", n, err)
	}
	for _, h := range hashes {
		if row := loadRow(t, db, h); row.CryptoFormat != models.CryptoFormatLegacyHashed {
			t.Fatalf("row %s: format=%d", h, row.CryptoFormat)
		}
	}
}
