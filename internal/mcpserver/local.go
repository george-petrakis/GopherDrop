package mcpserver

import (
	"context"

	"github.com/jinzhu/gorm"

	"github.com/kek-Sec/gopherdrop/internal/config"
	"github.com/kek-Sec/gopherdrop/internal/ratelimit"
	"github.com/kek-Sec/gopherdrop/internal/sends"
	"github.com/kek-Sec/gopherdrop/internal/stats"
)

// LocalBackend serves the MCP tools straight from the sends service and
// database of the running server. Creates draw from the same rate-limit
// bucket as the REST create endpoints.
type LocalBackend struct {
	svc          *sends.Service
	db           *gorm.DB
	statsEnabled bool
}

// NewLocalBackend returns a LocalBackend over db.
func NewLocalBackend(cfg config.Config, db *gorm.DB) *LocalBackend {
	return &LocalBackend{svc: sends.New(cfg, db), db: db, statsEnabled: cfg.StatsEnabled}
}

// Create consumes one shared rate-limit token and creates the send. It returns
// ratelimit.ErrLimited when the bucket is empty.
func (b *LocalBackend) Create(ctx context.Context, in sends.CreateInput) (sends.Created, error) {
	if !ratelimit.Create.Allow() {
		return sends.Created{}, ratelimit.ErrLimited
	}
	return b.svc.Create(ctx, in)
}

// Get reads and decrypts a send.
func (b *LocalBackend) Get(ctx context.Context, hash, password string) (sends.Retrieved, error) {
	return b.svc.Get(ctx, hash, password)
}

// Check reports whether a send exists and needs a password.
func (b *LocalBackend) Check(ctx context.Context, hash string) (bool, error) {
	return b.svc.Check(ctx, hash)
}

// Stats returns the cached aggregate statistics, or ErrStatsDisabled.
func (b *LocalBackend) Stats(_ context.Context) (stats.Payload, error) {
	if !b.statsEnabled {
		return stats.Payload{}, ErrStatsDisabled
	}
	return stats.Snapshot(b.db)
}
