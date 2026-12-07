package config

import "crypto/subtle"

// publicExampleSecretKeys lists SECRET_KEY values that are published as examples in this
// repository's compose files, Readme, test fixtures and history. They are public, so they
// must be rejected at startup. They are compared as plain values, nothing is hashed.
var publicExampleSecretKeys = []string{ // #nosec G101 -- public example values, rejected at startup
	"supersecretkeysupersecretkey32",
	"change-me-to-a-long-random-string",
	"supersecret",
}

// isPublishedSecretKey reports whether k exactly matches a public example key.
func isPublishedSecretKey(k string) bool {
	got := []byte(k)
	match := 0
	for _, p := range publicExampleSecretKeys {
		match |= subtle.ConstantTimeCompare(got, []byte(p))
	}
	return match == 1
}
