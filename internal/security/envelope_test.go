package security

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

var (
	testIKM = bytes.Repeat([]byte("x"), 32)
	testAAD = []byte("gopherdrop/v2|text|xxxxxxxxxxxxxxxx")
)

func TestSealOpenRoundTrip(t *testing.T) {
	for _, plain := range [][]byte{
		[]byte("hello secret"),
		{0x00, 0x01, 0xfe, 0xff},
		bytes.Repeat([]byte("y"), 100000),
	} {
		env, err := Seal(testIKM, testAAD, plain)
		if err != nil {
			t.Fatalf("seal: %v", err)
		}
		if !IsEnvelope(env) || !strings.HasPrefix(env, "v2:") {
			t.Fatalf("missing envelope prefix: %.10s", env)
		}
		got, err := Open(testIKM, testAAD, env)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		if !bytes.Equal(got, plain) {
			t.Fatal("round trip changed the data")
		}
	}
}

func TestSealIsRandomised(t *testing.T) {
	a, _ := Seal(testIKM, testAAD, []byte("same"))
	b, _ := Seal(testIKM, testAAD, []byte("same"))
	if a == b {
		t.Fatal("two seals of the same input must differ")
	}
}

func TestSealDoesNotLeakPlaintext(t *testing.T) {
	env, _ := Seal(testIKM, testAAD, []byte("plaintext-marker"))
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(env, EnvelopePrefix))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("plaintext-marker")) {
		t.Fatal("envelope contains the plaintext")
	}
}

func TestOpenFailures(t *testing.T) {
	env, err := Seal(testIKM, testAAD, []byte("hello secret"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(env, EnvelopePrefix))
	if err != nil {
		t.Fatal(err)
	}
	flip := func(i int) string {
		c := append([]byte(nil), raw...)
		c[i] ^= 0x01
		return EnvelopePrefix + base64.StdEncoding.EncodeToString(c)
	}

	tests := []struct {
		name string
		ikm  []byte
		aad  []byte
		env  string
	}{
		{"wrong ikm", bytes.Repeat([]byte("z"), 32), testAAD, env},
		{"wrong aad", testIKM, []byte("gopherdrop/v2|file|xxxxxxxxxxxxxxxx"), env},
		{"flipped salt byte", testIKM, testAAD, flip(0)},
		{"flipped nonce byte", testIKM, testAAD, flip(16)},
		{"flipped ciphertext byte", testIKM, testAAD, flip(28)},
		{"flipped tag byte", testIKM, testAAD, flip(len(raw) - 1)},
		{"truncated", testIKM, testAAD, EnvelopePrefix + base64.StdEncoding.EncodeToString(raw[:len(raw)-1])},
		{"too short", testIKM, testAAD, EnvelopePrefix + base64.StdEncoding.EncodeToString(raw[:20])},
		{"empty body", testIKM, testAAD, EnvelopePrefix},
		{"bad base64", testIKM, testAAD, EnvelopePrefix + "!!!"},
		{"missing prefix", testIKM, testAAD, strings.TrimPrefix(env, EnvelopePrefix)},
		{"empty", testIKM, testAAD, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Open(tt.ikm, tt.aad, tt.env)
			if !errors.Is(err, ErrDecrypt) {
				t.Fatalf("expected ErrDecrypt, got %v", err)
			}
			if got != nil {
				t.Fatal("no plaintext may be returned on failure")
			}
		})
	}
}

func TestIsEnvelopeDistinguishesLegacy(t *testing.T) {
	legacy, err := EncryptData([]byte("legacy"), []byte(PadKey("secret")))
	if err != nil {
		t.Fatal(err)
	}
	if IsEnvelope(legacy) {
		t.Fatal("a legacy CFB blob must not look like an envelope")
	}
	if strings.Contains(legacy, ":") {
		t.Fatal("legacy base64 must never contain a colon")
	}
}
