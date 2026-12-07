package mcpserver

import (
	"context"
	"errors"

	"github.com/kek-Sec/gopherdrop/internal/sends"
	"github.com/kek-Sec/gopherdrop/internal/stats"
)

// ErrStatsDisabled is returned by Backend.Stats when statistics are turned off.
var ErrStatsDisabled = errors.New("stats disabled")

// ErrUpstream marks a failure to reach or use a remote GopherDrop API. It is
// mapped to a generic tool error and never carries URLs, headers or bodies.
var ErrUpstream = errors.New("gopherdrop api request failed")

// Backend is the storage side of the MCP tools. Implementations return the
// error values of package sends (ErrNotFound, ErrForbidden, ErrTooLarge,
// ErrInvalid), ratelimit.ErrLimited, ErrStatsDisabled or ErrUpstream, which
// the tool layer maps to fixed, secret-free messages.
type Backend interface {
	// Create stores a new send.
	Create(ctx context.Context, in sends.CreateInput) (sends.Created, error)
	// Get reads and decrypts a send, burning it when it is one-time.
	Get(ctx context.Context, hash, password string) (sends.Retrieved, error)
	// Check reports whether a send exists and needs a password, without reading it.
	Check(ctx context.Context, hash string) (requiresPassword bool, err error)
	// Stats returns aggregate statistics, or ErrStatsDisabled when they are off.
	Stats(ctx context.Context) (stats.Payload, error)
}
