package security

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
)

var encodedPattern = regexp.MustCompile(`^\$gd-argon2id\$v=19\$m=19456,t=2,p=1\$[A-Za-z0-9+/]{22}\$[A-Za-z0-9+/]{43}$`)

func TestHashVerifyRoundTrip(t *testing.T) {
	ctx := context.Background()
	encoded, ikm, err := HashPassword(ctx, "xxxxxxxx")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if len(ikm) != 32 {
		t.Fatalf("ikm length %d, want 32", len(ikm))
	}
	if !IsPasswordHash(encoded) {
		t.Fatal("IsPasswordHash should accept the encoded value")
	}

	got, ok, err := VerifyPassword(ctx, "xxxxxxxx", encoded)
	if err != nil || !ok {
		t.Fatalf("verify: ok=%v err=%v", ok, err)
	}
	if !bytes.Equal(got, ikm) {
		t.Fatal("verify must return the same ikm as hash")
	}
}

func TestVerifyWrongPassword(t *testing.T) {
	ctx := context.Background()
	encoded, _, err := HashPassword(ctx, "xxxxxxxx")
	if err != nil {
		t.Fatal(err)
	}
	ikm, ok, err := VerifyPassword(ctx, "yyyyyyyy", encoded)
	if err != nil || ok || ikm != nil {
		t.Fatalf("wrong password: ikm=%v ok=%v err=%v", ikm, ok, err)
	}
}

func TestHashesOfSamePasswordDiffer(t *testing.T) {
	ctx := context.Background()
	a, ikmA, _ := HashPassword(ctx, "xxxxxxxx")
	b, ikmB, _ := HashPassword(ctx, "xxxxxxxx")
	if a == b {
		t.Fatal("two hashes of one password must differ (random salt)")
	}
	if bytes.Equal(ikmA, ikmB) {
		t.Fatal("two derivations of one password must differ")
	}
}

func TestEncodedFormat(t *testing.T) {
	encoded, _, err := HashPassword(context.Background(), "xxxxxxxx")
	if err != nil {
		t.Fatal(err)
	}
	if !encodedPattern.MatchString(encoded) {
		t.Fatalf("encoded hash has an unexpected shape: %q", encoded)
	}
	if strings.Contains(encoded, "xxxxxxxx") {
		t.Fatal("encoded hash must not contain the password")
	}
}

func TestVerifierIsNotTheContentKey(t *testing.T) {
	_, ikm, err := HashPassword(context.Background(), "xxxxxxxx")
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := deriveVerifier(ikm)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(verifier, ikm) {
		t.Fatal("the stored verifier must differ from ikm")
	}
}

func TestVerifyMalformedHash(t *testing.T) {
	salt := strings.Repeat("A", 22)
	verifier := strings.Repeat("A", 43)
	valid := fmt.Sprintf("$gd-argon2id$v=19$m=19456,t=2,p=1$%s$%s", salt, verifier)

	tests := []struct {
		name    string
		encoded string
	}{
		{"empty", ""},
		{"plaintext", "xxxxxxxx"},
		{"standard argon2id id", strings.Replace(valid, "gd-argon2id", "argon2id", 1)},
		{"wrong version", strings.Replace(valid, "v=19", "v=16", 1)},
		{"missing field", fmt.Sprintf("$gd-argon2id$v=19$m=19456,t=2,p=1$%s", salt)},
		{"extra field", valid + "$extra"},
		{"memory too small", strings.Replace(valid, "m=19456", "m=8191", 1)},
		{"memory too large", strings.Replace(valid, "m=19456", "m=262145", 1)},
		{"memory huge", strings.Replace(valid, "m=19456", "m=4294967295", 1)},
		{"time zero", strings.Replace(valid, "t=2", "t=0", 1)},
		{"time too large", strings.Replace(valid, "t=2", "t=11", 1)},
		{"threads zero", strings.Replace(valid, "p=1", "p=0", 1)},
		{"threads too large", strings.Replace(valid, "p=1", "p=5", 1)},
		{"non numeric param", strings.Replace(valid, "t=2", "t=x", 1)},
		{"param order", strings.Replace(valid, "m=19456,t=2", "t=2,m=19456", 1)},
		{"missing param", strings.Replace(valid, "m=19456,t=2,p=1", "m=19456,t=2", 1)},
		{"salt too short", strings.Replace(valid, salt, strings.Repeat("A", 20), 1)},
		{"salt bad base64", strings.Replace(valid, salt, strings.Repeat("!", 22), 1)},
		{"verifier too short", strings.Replace(valid, verifier, strings.Repeat("A", 42), 1)},
		{"verifier too long", strings.Replace(valid, verifier, strings.Repeat("A", 44), 1)},
		{"verifier bad base64", strings.Replace(valid, verifier, strings.Repeat("!", 43), 1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ikm, ok, err := VerifyPassword(context.Background(), "xxxxxxxx", tt.encoded)
			if !errors.Is(err, ErrMalformedHash) {
				t.Fatalf("expected ErrMalformedHash, got ikm=%v ok=%v err=%v", ikm, ok, err)
			}
			if ok || ikm != nil {
				t.Fatal("a malformed hash must never verify")
			}
		})
	}

	// The control row: the same shape with valid fields parses, and a random
	// verifier simply does not match.
	if _, ok, err := VerifyPassword(context.Background(), "xxxxxxxx", valid); err != nil || ok {
		t.Fatalf("well-formed hash with a foreign verifier: ok=%v err=%v", ok, err)
	}
}

func TestIsPasswordHash(t *testing.T) {
	if IsPasswordHash("password123") || IsPasswordHash("") {
		t.Fatal("plaintext must not be classified as a hash")
	}
	if !IsPasswordHash(PasswordHashPrefix + "anything") {
		t.Fatal("prefix should classify as a hash")
	}
}
