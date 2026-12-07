// Package testutil holds helpers shared by tests. It is imported only from
// _test.go files.
package testutil

import (
	"strings"
	"testing"
	"time"

	"github.com/jinzhu/gorm"
	_ "github.com/jinzhu/gorm/dialects/sqlite"

	"github.com/kek-Sec/gopherdrop/internal/config"
	"github.com/kek-Sec/gopherdrop/internal/models"
	"github.com/kek-Sec/gopherdrop/internal/stats"
)

// DB returns a fresh in-memory sqlite database with every model migrated and
// the stat counters row seeded. It is closed when the test ends. A single
// connection is used so concurrent goroutines see the same in-memory database.
func DB(t testing.TB) *gorm.DB {
	t.Helper()
	db, err := gorm.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	db.DB().SetMaxOpenConns(1)
	for _, m := range []interface{}{&models.Send{}, &models.StatCounters{}, &models.StatDay{}} {
		if err := db.AutoMigrate(m).Error; err != nil {
			t.Fatalf("migrate test db: %v", err)
		}
	}
	if err := db.Create(&models.StatCounters{ID: 1, Since: time.Now()}).Error; err != nil {
		t.Fatalf("seed stat counters: %v", err)
	}
	stats.ResetCacheForTests()
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// Config returns a test configuration with an obviously fake secret key and a
// per-test storage directory.
func Config(t testing.TB) config.Config {
	t.Helper()
	return config.Config{
		SecretKey:    strings.Repeat("x", 32),
		MaxFileSize:  1 << 20,
		StoragePath:  t.TempDir(),
		StatsEnabled: true,
	}
}
