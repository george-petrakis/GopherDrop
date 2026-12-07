package handlers

import (
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jinzhu/gorm"

	"github.com/kek-Sec/gopherdrop/internal/stats"
)

// GetStats returns a public, aggregate-only, cached snapshot of lifetime and
// recent activity statistics.
func GetStats(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		payload, err := stats.Snapshot(db)
		if err != nil {
			log.Println("stats: failed to build stats payload:", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load stats"})
			return
		}
		c.JSON(http.StatusOK, payload)
	}
}

// resetStatsCacheForTests clears the in-memory stats cache so tests that use a
// fresh DB per case do not depend on cache identity.
func resetStatsCacheForTests() {
	stats.ResetCacheForTests()
}
