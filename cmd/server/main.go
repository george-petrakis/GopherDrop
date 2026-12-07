// Package main starts the GopherDrop server.
package main

import (
	"context"
	"log"
	"net/http"
	"time"

	"github.com/kek-Sec/gopherdrop/internal/config"
	"github.com/kek-Sec/gopherdrop/internal/database"
	"github.com/kek-Sec/gopherdrop/internal/models"
	"github.com/kek-Sec/gopherdrop/internal/routes"
	"github.com/kek-Sec/gopherdrop/internal/sends"
)

var version = "dev"

// main initializes configuration, database, and the HTTP server.
func main() {
	log.Printf("Starting GopherDrop: %s", version)

	// Load configuration
	cfg := config.LoadConfig()
	cfg.Version = version
	if err := cfg.Validate(); err != nil {
		log.Fatalf("invalid configuration: %v", err)
	}
	log.Printf("legacy sends without a password are read with the key from %s", cfg.LegacySecretSource())

	// Initialize database
	db := database.InitDB(cfg)
	db.AutoMigrate(&models.Send{})
	db.AutoMigrate(&models.StatCounters{})
	db.AutoMigrate(&models.StatDay{})

	// Seed the lifetime stat counters row if it doesn't exist yet. This row
	// is the single source of truth for the "since" timestamp reported by
	// GET /stats, and must never be deleted or decremented.
	var counters models.StatCounters
	if db.Where("id = ?", 1).First(&counters).RecordNotFound() {
		db.Create(&models.StatCounters{ID: 1, Since: time.Now()})
	}

	// Hash legacy plaintext send passwords in place. Sends created before
	// 1.3.0 stay readable through the legacy reader.
	go func() {
		n, err := sends.MigrateLegacyPasswords(context.Background(), db)
		if err != nil {
			log.Printf("crypto migration failed after hashing %d legacy send passwords", n)
			return
		}
		log.Printf("crypto migration: hashed %d legacy send passwords", n)
	}()

	go database.CleanupExpired(db)

	// Setup router
	r := routes.SetupRouter(cfg, db)

	// Configure HTTP server with timeouts
	server := &http.Server{
		Addr:         cfg.ListenAddr,
		Handler:      r,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// Start the server
	log.Printf("Listening on %s", cfg.ListenAddr)
	log.Fatal(server.ListenAndServe())
}
