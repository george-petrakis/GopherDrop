package config

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
)

// publishedSecretKeyDigests holds lowercase hex SHA-256 digests of SECRET_KEY values that were
// published as examples in this repository's compose files, Readme, test fixtures and history.
// Digests are stored instead of the values so the literals are not repeated in source.
var publishedSecretKeyDigests = []string{
	"de2bf7ac6554dd22c35f245628ab32a05bbf2a984715ac5600a5d001f40374b6",
	"b3cf5152a10b7a596ff461bfb6e04203341d08239fc80a56ce135f187ef29e6e",
	"f75778f7425be4db0369d09af37a6c2b9a83dea0e53e7bd57412e4b060e607f7",
}

// isPublishedSecretKey reports whether k exactly matches a published example key.
func isPublishedSecretKey(k string) bool {
	sum := sha256.Sum256([]byte(k))
	got := []byte(hex.EncodeToString(sum[:]))
	match := 0
	for _, d := range publishedSecretKeyDigests {
		match |= subtle.ConstantTimeCompare(got, []byte(d))
	}
	return match == 1
}
