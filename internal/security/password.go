package security

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/hkdf"
)

// PasswordHashPrefix starts every stored password hash. The identifier is
// custom (not the standard argon2id one) because the last field is an HKDF
// derived verifier, not a raw argon2 hash.
const PasswordHashPrefix = "$gd-argon2id$" // #nosec G101 -- format identifier, not a credential

const (
	keyLen = 32 // size of ikm, verifier and content keys

	argonTime    uint32 = 2
	argonMemory  uint32 = 19456 // KiB (19 MiB)
	argonThreads uint8  = 1
	argonVersion        = argon2.Version // 19
	saltLen             = 16

	maxArgonTime    = 10
	minArgonMemory  = 8192
	maxArgonMemory  = 262144
	maxArgonThreads = 4

	verifierInfo = "gopherdrop/v2/password-verifier"
)

// ErrMalformedHash means a stored password hash could not be parsed or has
// parameters outside the accepted bounds.
var ErrMalformedHash = errors.New("security: malformed password hash")

// IsPasswordHash reports whether s looks like a hash produced by HashPassword.
func IsPasswordHash(s string) bool {
	return strings.HasPrefix(s, PasswordHashPrefix)
}

// HashPassword derives a password verifier with argon2id. It returns the
// encoded string to store and the 32-byte argon2id output (ikm) that callers
// feed to Seal and Open. The stored verifier is an HKDF derivative of ikm, so
// it never reveals the encryption key.
func HashPassword(ctx context.Context, password string) (encoded string, ikm []byte, err error) {
	salt := make([]byte, saltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return "", nil, fmt.Errorf("generate salt: %w", err)
	}
	ikm, err = argon2id(ctx, []byte(password), salt, argonTime, argonMemory, argonThreads)
	if err != nil {
		return "", nil, err
	}
	verifier, err := deriveVerifier(ikm)
	if err != nil {
		return "", nil, err
	}
	encoded = fmt.Sprintf("%sv=%d$m=%d,t=%d,p=%d$%s$%s",
		PasswordHashPrefix, argonVersion, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(verifier))
	return encoded, ikm, nil
}

// VerifyPassword re-derives ikm with the salt and parameters of encoded and
// compares the verifier in constant time. On a mismatch it returns ok=false
// and a nil ikm. err is non-nil only for ErrMalformedHash or a cancelled ctx.
func VerifyPassword(ctx context.Context, password, encoded string) (ikm []byte, ok bool, err error) {
	p, err := parsePasswordHash(encoded)
	if err != nil {
		return nil, false, err
	}
	ikm, err = argon2id(ctx, []byte(password), p.salt, p.time, p.memory, p.threads)
	if err != nil {
		return nil, false, err
	}
	verifier, err := deriveVerifier(ikm)
	if err != nil {
		return nil, false, err
	}
	if subtle.ConstantTimeCompare(verifier, p.verifier) != 1 {
		return nil, false, nil
	}
	return ikm, true, nil
}

// deriveVerifier derives the stored verifier from ikm.
func deriveVerifier(ikm []byte) ([]byte, error) {
	out := make([]byte, keyLen)
	if _, err := io.ReadFull(hkdf.New(sha256.New, ikm, nil, []byte(verifierInfo)), out); err != nil {
		return nil, fmt.Errorf("derive verifier: %w", err)
	}
	return out, nil
}

type passwordHash struct {
	time     uint32
	memory   uint32
	threads  uint8
	salt     []byte
	verifier []byte
}

// parsePasswordHash strictly parses an encoded hash. The parameter bounds
// stop a tampered row from turning a login attempt into a memory DoS.
func parsePasswordHash(encoded string) (passwordHash, error) {
	var zero passwordHash
	if !IsPasswordHash(encoded) {
		return zero, ErrMalformedHash
	}
	parts := strings.Split(strings.TrimPrefix(encoded, PasswordHashPrefix), "$")
	if len(parts) != 4 || parts[0] != "v="+strconv.Itoa(argonVersion) {
		return zero, ErrMalformedHash
	}

	params := strings.Split(parts[1], ",")
	if len(params) != 3 {
		return zero, ErrMalformedHash
	}
	m, okM := parseParam(params[0], "m=", minArgonMemory, maxArgonMemory)
	t, okT := parseParam(params[1], "t=", 1, maxArgonTime)
	th, okP := parseParam(params[2], "p=", 1, maxArgonThreads)
	if !okM || !okT || !okP {
		return zero, ErrMalformedHash
	}
	// parseParam already bounds these far tighter; the explicit width checks
	// keep the narrowing conversions below visibly safe to static analysis.
	if m > math.MaxUint32 || t > math.MaxUint32 || th > math.MaxUint8 {
		return zero, ErrMalformedHash
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil || len(salt) < saltLen {
		return zero, ErrMalformedHash
	}
	verifier, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(verifier) != keyLen {
		return zero, ErrMalformedHash
	}

	return passwordHash{
		time:     uint32(t),
		memory:   uint32(m),
		threads:  uint8(th),
		salt:     salt,
		verifier: verifier,
	}, nil
}

// parseParam parses "<prefix><n>" and checks lo <= n <= hi.
func parseParam(s, prefix string, lo, hi uint64) (uint64, bool) {
	if !strings.HasPrefix(s, prefix) {
		return 0, false
	}
	n, err := strconv.ParseUint(strings.TrimPrefix(s, prefix), 10, 32)
	if err != nil || n < lo || n > hi {
		return 0, false
	}
	return n, true
}
