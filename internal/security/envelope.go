package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"

	"golang.org/x/crypto/hkdf"
)

// EnvelopePrefix starts every AES-256-GCM envelope. Legacy AES-CFB blobs are
// plain base64 and never contain a colon, so the prefix is unambiguous.
const EnvelopePrefix = "v2:"

const (
	envelopeSaltLen  = 16
	envelopeNonceLen = 12
	gcmTagLen        = 16
	keyInfo          = "gopherdrop/v2/aes-256-gcm-key"
)

// ErrDecrypt is returned by Open for every failure. It never carries details.
var ErrDecrypt = errors.New("security: decryption failed")

// IsEnvelope reports whether s is a v2 envelope.
func IsEnvelope(s string) bool {
	return strings.HasPrefix(s, EnvelopePrefix)
}

// Seal encrypts plaintext with AES-256-GCM under a key derived from ikm with
// HKDF-SHA256 and a fresh random salt. aad is authenticated but not stored.
// The result is "v2:" + base64(salt || nonce || ciphertext || tag). Every
// call uses a new salt, so each envelope has its own key and random nonces
// are safe.
func Seal(ikm, aad, plaintext []byte) (string, error) {
	salt := make([]byte, envelopeSaltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}
	aead, err := newAEAD(ikm, salt)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, envelopeNonceLen)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}

	out := make([]byte, 0, envelopeSaltLen+envelopeNonceLen+len(plaintext)+gcmTagLen)
	out = append(out, salt...)
	out = append(out, nonce...)
	out = aead.Seal(out, nonce, plaintext, aad)
	return EnvelopePrefix + base64.StdEncoding.EncodeToString(out), nil
}

// Open decrypts an envelope produced by Seal. It returns ErrDecrypt for every
// failure (missing prefix, bad base64, short input, wrong key or AAD, any
// modified byte) and never reports which one.
func Open(ikm, aad []byte, envelope string) ([]byte, error) {
	if !IsEnvelope(envelope) {
		return nil, ErrDecrypt
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(envelope, EnvelopePrefix))
	if err != nil || len(raw) < envelopeSaltLen+envelopeNonceLen+gcmTagLen {
		return nil, ErrDecrypt
	}
	salt := raw[:envelopeSaltLen]
	nonce := raw[envelopeSaltLen : envelopeSaltLen+envelopeNonceLen]
	ct := raw[envelopeSaltLen+envelopeNonceLen:]

	aead, err := newAEAD(ikm, salt)
	if err != nil {
		return nil, ErrDecrypt
	}
	plain, err := aead.Open(nil, nonce, ct, aad)
	if err != nil {
		return nil, ErrDecrypt
	}
	return plain, nil
}

// newAEAD derives the content key from ikm and salt and returns an AES-256-GCM AEAD.
func newAEAD(ikm, salt []byte) (cipher.AEAD, error) {
	key := make([]byte, keyLen)
	if _, err := io.ReadFull(hkdf.New(sha256.New, ikm, salt, []byte(keyInfo)), key); err != nil {
		return nil, fmt.Errorf("derive key: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("init cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init gcm: %w", err)
	}
	return aead, nil
}
