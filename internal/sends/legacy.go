package sends

import (
	"github.com/kek-Sec/gopherdrop/internal/security"
)

// legacyKey returns the AES key for a send: the password when one was
// supplied, otherwise the server secret, both zero-padded to 32 bytes.
func legacyKey(password string, secret []byte) []byte {
	if password != "" {
		return []byte(security.PadKey(password))
	}
	return []byte(security.PadKey(string(secret)))
}
