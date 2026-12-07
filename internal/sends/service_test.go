package sends

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jinzhu/gorm"

	"github.com/kek-Sec/gopherdrop/internal/config"
	"github.com/kek-Sec/gopherdrop/internal/models"
	"github.com/kek-Sec/gopherdrop/internal/testutil"
)

func newService(t *testing.T) (*Service, *gorm.DB, config.Config) {
	t.Helper()
	db := testutil.DB(t)
	cfg := testutil.Config(t)
	return New(cfg, db), db, cfg
}

func countSends(t *testing.T, db *gorm.DB, hash string) int {
	t.Helper()
	var n int
	if err := db.Model(&models.Send{}).Where("hash = ?", hash).Count(&n).Error; err != nil {
		t.Fatalf("count sends: %v", err)
	}
	return n
}

func TestTextRoundTrip(t *testing.T) {
	svc, db, _ := newService(t)
	ctx := context.Background()

	created, err := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("hello secret")})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.Hash == "" || created.OneTime || created.PasswordProtected {
		t.Fatalf("unexpected created value: %+v", created)
	}

	var row models.Send
	db.First(&row, "hash = ?", created.Hash)
	if strings.Contains(row.Data, "hello secret") {
		t.Fatal("stored data must not contain the plaintext")
	}

	got, err := svc.Get(ctx, created.Hash, "")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Type != "text" || string(got.Data) != "hello secret" || got.FileName != "" {
		t.Fatalf("unexpected retrieved value: %+v", got)
	}
}

func TestFileRoundTrip(t *testing.T) {
	svc, db, cfg := newService(t)
	ctx := context.Background()
	payload := []byte{0x00, 0x01, 0xfe, 0xff, 'a', 'b', 'c'}

	created, err := svc.Create(ctx, CreateInput{Type: "file", Data: payload, FileName: "dir/report.pdf"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	onDisk, err := os.ReadFile(filepath.Join(cfg.StoragePath, created.Hash))
	if err != nil {
		t.Fatalf("encrypted file should exist: %v", err)
	}
	if bytes.Contains(onDisk, payload) {
		t.Fatal("file on disk must not contain the plaintext")
	}
	var row models.Send
	db.First(&row, "hash = ?", created.Hash)
	if row.FileName != "report.pdf" {
		t.Fatalf("expected sanitised file name, got %q", row.FileName)
	}

	got, err := svc.Get(ctx, created.Hash, "")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Type != "file" || !bytes.Equal(got.Data, payload) || got.FileName != "report.pdf" {
		t.Fatalf("unexpected retrieved value: %+v", got)
	}
}

func TestPasswordRules(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()

	created, err := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("pw protected"), Password: "xxxxxxxx"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !created.PasswordProtected {
		t.Fatal("expected PasswordProtected")
	}

	if _, err := svc.Get(ctx, created.Hash, ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("empty password: expected ErrForbidden, got %v", err)
	}
	if _, err := svc.Get(ctx, created.Hash, "wrong"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("wrong password: expected ErrForbidden, got %v", err)
	}
	got, err := svc.Get(ctx, created.Hash, "xxxxxxxx")
	if err != nil {
		t.Fatalf("right password: %v", err)
	}
	if string(got.Data) != "pw protected" {
		t.Fatalf("unexpected data %q", got.Data)
	}

	requires, err := svc.Check(ctx, created.Hash)
	if err != nil || !requires {
		t.Fatalf("check: requires=%v err=%v", requires, err)
	}
}

func TestCheck(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()

	open, _ := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("a")})
	if requires, err := svc.Check(ctx, open.Hash); err != nil || requires {
		t.Fatalf("open send: requires=%v err=%v", requires, err)
	}
	if _, err := svc.Check(ctx, "doesnotexist"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestOneTimeBurnText(t *testing.T) {
	svc, db, _ := newService(t)
	ctx := context.Background()

	created, _ := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("burn me"), OneTime: true})
	if !created.OneTime {
		t.Fatal("expected OneTime")
	}
	if _, err := svc.Get(ctx, created.Hash, ""); err != nil {
		t.Fatalf("first get: %v", err)
	}
	if _, err := svc.Get(ctx, created.Hash, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second get: expected ErrNotFound, got %v", err)
	}
	if countSends(t, db, created.Hash) != 0 {
		t.Fatal("row should be deleted after burn")
	}
}

func TestOneTimeBurnFileRemovesBlob(t *testing.T) {
	svc, _, cfg := newService(t)
	ctx := context.Background()

	created, _ := svc.Create(ctx, CreateInput{Type: "file", Data: []byte("burn file"), FileName: "a.txt", OneTime: true})
	fp := filepath.Join(cfg.StoragePath, created.Hash)
	if _, err := os.Stat(fp); err != nil {
		t.Fatalf("blob should exist before the read: %v", err)
	}
	if _, err := svc.Get(ctx, created.Hash, ""); err != nil {
		t.Fatalf("first get: %v", err)
	}
	if _, err := os.Stat(fp); !os.IsNotExist(err) {
		t.Fatalf("blob should be removed after burn, stat err: %v", err)
	}
	if _, err := svc.Get(ctx, created.Hash, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second get: expected ErrNotFound, got %v", err)
	}
}

func TestWrongPasswordDoesNotBurn(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()

	created, _ := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("keep"), Password: "xxxxxxxx", OneTime: true})
	if _, err := svc.Get(ctx, created.Hash, "wrong"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
	if _, err := svc.Get(ctx, created.Hash, "xxxxxxxx"); err != nil {
		t.Fatalf("send should still be readable: %v", err)
	}
}

func TestConcurrentOneTimeGetHasOneWinner(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()

	created, _ := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("race"), OneTime: true})

	const readers = 2
	var wg sync.WaitGroup
	results := make(chan error, readers)
	start := make(chan struct{})
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := svc.Get(ctx, created.Hash, "")
			results <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	var ok, notFound int
	for err := range results {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrNotFound):
			notFound++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if ok != 1 || notFound != readers-1 {
		t.Fatalf("expected exactly one winner, got ok=%d notFound=%d", ok, notFound)
	}
}

func TestExpiredSendIsDeleted(t *testing.T) {
	svc, db, cfg := newService(t)
	ctx := context.Background()

	created, _ := svc.Create(ctx, CreateInput{Type: "file", Data: []byte("old"), FileName: "a.txt", ExpiresIn: time.Minute})
	fp := filepath.Join(cfg.StoragePath, created.Hash)

	svc.now = func() time.Time { return time.Now().Add(time.Hour) }

	if _, err := svc.Get(ctx, created.Hash, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if countSends(t, db, created.Hash) != 0 {
		t.Fatal("expired row should be deleted")
	}
	if _, err := os.Stat(fp); !os.IsNotExist(err) {
		t.Fatalf("expired blob should be removed, stat err: %v", err)
	}
}

func TestExpiredCheckIsDeleted(t *testing.T) {
	svc, db, _ := newService(t)
	ctx := context.Background()

	created, _ := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("old"), ExpiresIn: time.Minute})
	svc.now = func() time.Time { return time.Now().Add(time.Hour) }

	if _, err := svc.Check(ctx, created.Hash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if countSends(t, db, created.Hash) != 0 {
		t.Fatal("expired row should be deleted")
	}
}

func TestSizeCap(t *testing.T) {
	db := testutil.DB(t)
	cfg := testutil.Config(t)
	cfg.MaxFileSize = 10
	svc := New(cfg, db)
	ctx := context.Background()

	if _, err := svc.Create(ctx, CreateInput{Type: "text", Data: bytes.Repeat([]byte("a"), 10)}); err != nil {
		t.Fatalf("payload at the limit should be accepted: %v", err)
	}
	for _, typ := range []string{"text", "file"} {
		_, err := svc.Create(ctx, CreateInput{Type: typ, Data: bytes.Repeat([]byte("a"), 11)})
		if !errors.Is(err, ErrTooLarge) {
			t.Fatalf("%s: expected ErrTooLarge, got %v", typ, err)
		}
	}
}

func TestDefaultExpiry(t *testing.T) {
	svc, db, _ := newService(t)
	before := time.Now()

	created, err := svc.Create(context.Background(), CreateInput{Type: "text", Data: []byte("a")})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if d := created.ExpiresAt.Sub(before); d < DefaultExpiry-time.Minute || d > DefaultExpiry+time.Minute {
		t.Fatalf("expected ~24h expiry, got %v", d)
	}
	if created.ExpiresAt.Location() != time.UTC {
		t.Fatal("ExpiresAt should be UTC")
	}
	var row models.Send
	db.First(&row, "hash = ?", created.Hash)
	if !row.ExpiresAt.After(before.Add(DefaultExpiry - time.Minute)) {
		t.Fatalf("stored expiry too early: %v", row.ExpiresAt)
	}
}

func TestInvalidInput(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()

	tests := []struct {
		name string
		in   CreateInput
	}{
		{"negative expiry", CreateInput{Type: "text", Data: []byte("a"), ExpiresIn: -time.Hour}},
		{"unsupported type", CreateInput{Type: "image", Data: []byte("a")}},
		{"empty type", CreateInput{Type: "", Data: []byte("a")}},
		{"empty text", CreateInput{Type: "text", Data: nil}},
		{"empty file", CreateInput{Type: "file", Data: []byte{}, FileName: "a.txt"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := svc.Create(ctx, tt.in); !errors.Is(err, ErrInvalid) {
				t.Fatalf("expected ErrInvalid, got %v", err)
			}
		})
	}
}

func TestStatsIncremented(t *testing.T) {
	svc, db, _ := newService(t)
	ctx := context.Background()

	if _, err := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("12345")}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx, CreateInput{Type: "file", Data: []byte("1234567"), FileName: "f"}); err != nil {
		t.Fatal(err)
	}

	var c models.StatCounters
	db.Where("id = ?", 1).First(&c)
	if c.TotalSends != 2 || c.TextSends != 1 || c.FileSends != 1 || c.TotalBytes != 12 {
		t.Fatalf("unexpected counters: %+v", c)
	}
}

func TestCreateDBFailureRemovesFileAndHidesPaths(t *testing.T) {
	svc, db, cfg := newService(t)
	db.Close()

	_, err := svc.Create(context.Background(), CreateInput{Type: "file", Data: []byte("data"), FileName: "my-file.txt"})
	if err == nil {
		t.Fatal("expected an error with a closed database")
	}
	if strings.Contains(err.Error(), cfg.StoragePath) || strings.Contains(err.Error(), "my-file") {
		t.Fatalf("error leaks a path or file name: %v", err)
	}
	entries, _ := os.ReadDir(cfg.StoragePath)
	if len(entries) != 0 {
		t.Fatalf("blob should be removed after a failed insert, found %d entries", len(entries))
	}
}

func TestGetMissingBlobErrorHidesPath(t *testing.T) {
	svc, _, cfg := newService(t)
	ctx := context.Background()

	created, _ := svc.Create(ctx, CreateInput{Type: "file", Data: []byte("data"), FileName: "a.txt"})
	if err := os.Remove(filepath.Join(cfg.StoragePath, created.Hash)); err != nil {
		t.Fatal(err)
	}

	_, err := svc.Get(ctx, created.Hash, "")
	if err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("expected an internal error, got %v", err)
	}
	if strings.Contains(err.Error(), created.Hash) || strings.Contains(err.Error(), cfg.StoragePath) {
		t.Fatalf("error leaks a path or hash: %v", err)
	}
}

func TestStoragePathDefaultsToTempDir(t *testing.T) {
	db := testutil.DB(t)
	cfg := testutil.Config(t)
	cfg.StoragePath = "  "
	svc := New(cfg, db)
	if svc.storagePath != os.TempDir() {
		t.Fatalf("expected os.TempDir(), got %q", svc.storagePath)
	}
}

func TestSanitizeFilename(t *testing.T) {
	long := strings.Repeat("a", 300)
	multibyte := strings.Repeat("é", 200) // 2 bytes each, 400 bytes total

	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain", "report.pdf", "report.pdf"},
		{"path stripped", "../../etc/passwd", "passwd"},
		{"directory stripped", "a/b/c.txt", "c.txt"},
		{"surrounding space", "  spaced.txt  ", "spaced.txt"},
		{"double quote", `a"b.txt`, "a_b.txt"},
		{"backslash", `a\b.txt`, "a_b.txt"},
		{"newline", "a\nb.txt", "a_b.txt"},
		{"control char", "a\x01b\x7fc", "a_b_c"},
		{"header injection", "x\"\r\nSet-Cookie: a=b", "x___Set-Cookie: a=b"},
		{"empty", "", "upload.bin"},
		{"blank", "   ", "upload.bin"},
		{"dot", ".", "upload.bin"},
		{"dotdot", "..", "upload.bin"},
		{"separator", "/", "upload.bin"},
		{"long truncated", long, long[:255]},
		{"unicode kept", "résumé.txt", "résumé.txt"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sanitizeFilename(tt.in); got != tt.want {
				t.Fatalf("sanitizeFilename(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}

	got := sanitizeFilename(multibyte)
	if len(got) > 255 || len(got)%2 != 0 || !strings.HasPrefix(multibyte, got) {
		t.Fatalf("multibyte name should be cut on a rune boundary, got %d bytes", len(got))
	}
}
