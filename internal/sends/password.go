package sends

import (
	"fmt"
	"strings"
)

// PasswordForCreate applies the password policy to a password chosen when creating a send. Leading
// and trailing whitespace (unicode.IsSpace, i.e. strings.TrimSpace) is removed, as pre-1.3.0 REST
// already did. A non-empty input that is only whitespace is rejected with ErrInvalid
// ("password must not be blank") instead of silently creating an unprotected send.
func PasswordForCreate(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	pw := strings.TrimSpace(raw)
	if pw == "" {
		return "", fmt.Errorf("%w: password must not be blank", ErrInvalid)
	}
	return pw, nil
}

// PasswordForRead applies the same trimming to a password supplied for reading. A blank result
// means no password was supplied.
//
// Reads are trimmed too because legacy plaintext passwords were stored trimmed and header
// transport does not preserve edge whitespace, so trimming on both sides is the only consistent rule.
func PasswordForRead(raw string) string {
	return strings.TrimSpace(raw)
}
