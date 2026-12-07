package mcpserver

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/auth"
)

// NewTokenVerifier returns a verifier that accepts exactly one static bearer
// token. Both sides are hashed before the constant-time comparison so the
// token length is not revealed. An empty expected token rejects everything,
// so a missing configuration fails closed.
func NewTokenVerifier(expected string) auth.TokenVerifier {
	want := sha256.Sum256([]byte(expected))
	return func(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		if expected == "" {
			return nil, fmt.Errorf("%w", auth.ErrInvalidToken)
		}
		got := sha256.Sum256([]byte(token))
		if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			return nil, fmt.Errorf("%w", auth.ErrInvalidToken)
		}
		return &auth.TokenInfo{UserID: "mcp"}, nil
	}
}
