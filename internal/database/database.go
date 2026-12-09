// Package database handles database connection and maintenance routines.
package database

import (
	"fmt"
	"log"
	"time"

	"github.com/jinzhu/gorm"
	_ "github.com/lib/pq"

	"github.com/kek-Sec/gopherdrop/internal/config"
	"github.com/kek-Sec/gopherdrop/internal/models"
)

// Connection retry at startup. The database is often not ready yet when the server starts,
// for example when Docker restarts every container at once after a host reboot and ignores
// compose's depends_on. The budget counts the waits between attempts, not the attempts.
const (
	connectBackoffStart = 500 * time.Millisecond
	connectBackoffMax   = 10 * time.Second
	connectRetryBudget  = 2 * time.Minute
)

// InitDB connects to PostgreSQL using environment variables. It retries with exponential
// backoff while the database is unreachable and exits the process once the budget is spent.
func InitDB(cfg config.Config) *gorm.DB {
	dsn := "host=" + cfg.DBHost + " user=" + cfg.DBUser + " password=" + cfg.DBPass + " dbname=" + cfg.DBName + " sslmode=" + cfg.DBSSLMode
	open := func() (*gorm.DB, error) { return gorm.Open("postgres", dsn) }
	db, err := openWithRetry(open, connectRetryBudget, connectBackoffStart, connectBackoffMax, time.Sleep)
	if err != nil {
		log.Fatal(err)
	}
	return db
}

// openWithRetry calls open until it succeeds or the waits between attempts would exceed
// budget. The wait starts at backoff and doubles up to maxBackoff. sleep is injected so
// tests do not wait.
func openWithRetry(open func() (*gorm.DB, error), budget, backoff, maxBackoff time.Duration,
	sleep func(time.Duration)) (*gorm.DB, error) {
	var waited time.Duration
	for attempt := 1; ; attempt++ {
		db, err := open()
		if err == nil {
			if attempt > 1 {
				log.Printf("database connected after %d attempts", attempt)
			}
			return db, nil
		}
		if waited+backoff > budget {
			return nil, fmt.Errorf("database unreachable after %d attempts over %s: %w", attempt, waited, err)
		}
		log.Printf("database not ready (attempt %d), retrying in %s: %v", attempt, backoff, err)
		sleep(backoff)
		waited += backoff
		backoff = min(backoff*2, maxBackoff)
	}
}

// CleanupExpired periodically removes expired sends from the database.
func CleanupExpired(db *gorm.DB) {
	for {
		time.Sleep(time.Hour)
		var sends []models.Send
		db.Where("expires_at < ?", time.Now()).Find(&sends)
		for _, s := range sends {
			if s.Type == "file" && s.FilePath != "" {
				removeFile(s.FilePath)
			}
			db.Delete(&s)
		}
	}
}
