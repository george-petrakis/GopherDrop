package sends

import (
	"crypto/subtle"
	"fmt"

	"github.com/kek-Sec/gopherdrop/internal/security"
)

// This file holds every piece of code that reads the pre 1.3.0 storage
// format: AES-256-CFB with a zero-padded key (the password, or the server
// secret when the send had none) and passwords stored in plaintext. It can be
// deleted together with the legacy tests once a later major release drops
// support for old sends.

// legacyKey returns the AES key of a legacy send: the password when one is
// given, otherwise the server secret, both zero-padded to 32 bytes.
func legacyKey(password string, secret []byte) []byte {
	if password != "" {
		return []byte(security.PadKey(password))
	}
	return []byte(security.PadKey(string(secret)))
}

// legacyPasswordMatches compares a legacy plaintext password in constant time.
func legacyPasswordMatches(stored, supplied string) bool {
	return subtle.ConstantTimeCompare([]byte(stored), []byte(supplied)) == 1
}

// decryptLegacy decrypts a legacy AES-CFB blob.
func decryptLegacy(blob string, key []byte) ([]byte, error) {
	plain, err := security.DecryptData(blob, key)
	if err != nil {
		return nil, fmt.Errorf("decrypt legacy send: %w", err)
	}
	return plain, nil
}
