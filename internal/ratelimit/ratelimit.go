// Package ratelimit provides the process-wide token bucket that limits how
// quickly sends can be created, regardless of the transport (REST or MCP).
package ratelimit

import (
	"errors"
	"sync"

	"golang.org/x/time/rate"
)

const (
	// CreateRate is the sustained number of sends that may be created per second.
	CreateRate rate.Limit = 1
	// CreateBurst is the number of creations allowed in a burst before limiting.
	CreateBurst = 6
)

// ErrLimited is returned by callers when the bucket is empty.
var ErrLimited = errors.New("rate limited")

// Limiter is a concurrency-safe token bucket whose bucket can be replaced.
type Limiter struct {
	mu  sync.Mutex
	lim *rate.Limiter
	r   rate.Limit
	b   int
}

// New returns a Limiter that refills at r tokens per second up to burst tokens.
// The bucket starts full.
func New(r rate.Limit, burst int) *Limiter {
	return &Limiter{lim: rate.NewLimiter(r, burst), r: r, b: burst}
}

// Allow reports whether one event may happen now, consuming a token if so.
func (l *Limiter) Allow() bool {
	l.mu.Lock()
	lim := l.lim
	l.mu.Unlock()
	return lim.Allow()
}

// Reset replaces the bucket with a full one. Tests use it to isolate cases.
func (l *Limiter) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lim = rate.NewLimiter(l.r, l.b)
}

// Create is the single bucket shared by every code path that creates sends.
var Create = New(CreateRate, CreateBurst)
