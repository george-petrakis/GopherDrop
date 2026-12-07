package mcpserver

import (
	"fmt"

	"github.com/kek-Sec/gopherdrop/internal/config"
	"github.com/kek-Sec/gopherdrop/internal/ratelimit"
	"github.com/kek-Sec/gopherdrop/internal/sends"
)

// Limits describes the server limits that clients may want to know about.
// It is served as the gopherdrop://limits resource.
type Limits struct {
	MaxFileSize   int64  `json:"max_file_size"`
	DefaultExpiry string `json:"default_expiry"`
	CreateRate    string `json:"create_rate"`
	StatsEnabled  bool   `json:"stats_enabled"`
}

// LimitsFromConfig derives the advertised limits from the server configuration.
func LimitsFromConfig(cfg config.Config) Limits {
	return Limits{
		MaxFileSize:   cfg.MaxFileSize,
		DefaultExpiry: sends.DefaultExpiry.String(),
		CreateRate:    fmt.Sprintf("%g/s burst %d", float64(ratelimit.CreateRate), ratelimit.CreateBurst),
		StatsEnabled:  cfg.StatsEnabled,
	}
}
