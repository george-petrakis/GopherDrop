package sends

import (
	"context"
	"errors"
	"testing"

	"github.com/kek-Sec/gopherdrop/internal/models"
	"github.com/kek-Sec/gopherdrop/internal/security"
)

func TestPasswordForCreate(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{"empty is no password", "", "", false},
		{"spaces", "   ", "", true},
		{"tab and newline", "\t\n", "", true},
		{"edges trimmed", " pw ", "pw", false},
		{"inner whitespace kept", " p w ", "p w", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := PasswordForCreate(tt.in)
			if tt.wantErr {
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("expected ErrInvalid, got %v", err)
				}
				if err.Error() != "invalid input: password must not be blank" {
					t.Fatalf("unexpected message %q", err.Error())
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestPasswordForRead(t *testing.T) {
	for in, want := range map[string]string{"": "", "   ": "", " pw ": "pw", "\tpw\n": "pw"} {
		if got := PasswordForRead(in); got != want {
			t.Fatalf("PasswordForRead(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCreateRejectsBlankPassword(t *testing.T) {
	svc, db, _ := newService(t)
	for _, typ := range []string{"text", "file"} {
		_, err := svc.Create(context.Background(), CreateInput{Type: typ, Data: []byte("x"), FileName: "a.txt", Password: "   "})
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: expected ErrInvalid, got %v", typ, err)
		}
	}
	var n int
	if err := db.Model(&models.Send{}).Count(&n).Error; err != nil || n != 0 {
		t.Fatalf("no row may exist after a rejected create: n=%d err=%v", n, err)
	}
}

func TestPasswordIsTrimmedOnCreateAndRead(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()

	created, err := svc.Create(ctx, CreateInput{Type: "text", Data: []byte("trimmed"), Password: " pw "})
	if err != nil || !created.PasswordProtected {
		t.Fatalf("create: %+v %v", created, err)
	}
	for _, supplied := range []string{"pw", " pw "} {
		got, err := svc.Get(ctx, created.Hash, supplied)
		if err != nil || string(got.Data) != "trimmed" {
			t.Fatalf("get with %q: %v %q", supplied, err, got.Data)
		}
	}
	if _, err := svc.Get(ctx, created.Hash, "   "); !errors.Is(err, ErrForbidden) {
		t.Fatalf("blank password on a protected send: %v", err)
	}
}

func TestLegacyPlaintextPasswordReadIsTrimmed(t *testing.T) {
	svc, db, _ := newService(t)
	insertLegacyText(t, db, "trimlegacyaaaaaa", "legacy trimmed", "pw", []byte(security.PadKey("pw")))

	got, err := svc.Get(context.Background(), "trimlegacyaaaaaa", " pw ")
	if err != nil || string(got.Data) != "legacy trimmed" {
		t.Fatalf("legacy read with padded password: %v %q", err, got.Data)
	}
}
