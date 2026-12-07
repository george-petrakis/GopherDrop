// Package stats records and serves aggregate, content-free send statistics.
package stats

import (
	"log"
	"sync"
	"time"

	"github.com/jinzhu/gorm"

	"github.com/kek-Sec/gopherdrop/internal/models"
)

// cacheTTL controls how long a built snapshot is reused before being
// recomputed. This keeps the endpoint effectively free to call and removes
// the need for a rate limiter on it.
const cacheTTL = 30 * time.Second

// Lifetime holds the monotonic lifetime counters.
type Lifetime struct {
	Total int64 `json:"total"`
	Texts int64 `json:"texts"`
	Files int64 `json:"files"`
	Bytes int64 `json:"bytes"`
}

// Active holds the number of sends that have not yet expired.
type Active struct {
	Total int64 `json:"total"`
}

// Day is a single zero-filled day in the daily series.
type Day struct {
	Date  string `json:"date"`
	Texts int64  `json:"texts"`
	Files int64  `json:"files"`
	Bytes int64  `json:"bytes"`
}

// Payload is the full statistics snapshot served by GET /stats.
type Payload struct {
	Lifetime Lifetime `json:"lifetime"`
	Active   Active   `json:"active"`
	Daily    []Day    `json:"daily"`
	Since    string   `json:"since"`
}

var (
	cacheMu      sync.RWMutex
	cacheAt      time.Time
	cacheDB      *gorm.DB
	cachePayload *Payload
)

// Record best-effort increments the lifetime and daily stat counters for a
// newly created send. It never returns an error and must never influence the
// outcome of send creation. Counters are monotonic and must never be touched
// on the delete or expiry paths.
//
// It runs inline (synchronously) rather than in a goroutine: send creation is
// rate limited (see package ratelimit), so single-row write contention on the
// two hot rows below is a non-issue in practice, and staying synchronous keeps
// the in-memory sqlite test DB deterministic. Both statements are upserts so
// they self-heal if the startup seed row is ever missing.
func Record(db *gorm.DB, stype string, payloadBytes int64) {
	if db == nil {
		return
	}

	var textInc, fileInc int64
	switch stype {
	case "text":
		textInc = 1
	case "file":
		fileInc = 1
	}

	if err := db.Exec(
		`INSERT INTO stat_counters (id, total_sends, text_sends, file_sends, total_bytes, since)
		 VALUES (1, 1, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET total_sends = stat_counters.total_sends + 1, text_sends = stat_counters.text_sends + ?, file_sends = stat_counters.file_sends + ?, total_bytes = stat_counters.total_bytes + ?`,
		textInc, fileInc, payloadBytes, time.Now().UTC(),
		textInc, fileInc, payloadBytes,
	).Error; err != nil {
		log.Println("stats: failed to update stat_counters:", err)
	}

	day := time.Now().UTC().Format("2006-01-02")
	if err := db.Exec(
		`INSERT INTO stat_days (day, texts, files, bytes) VALUES (?, ?, ?, ?)
		 ON CONFLICT(day) DO UPDATE SET texts = stat_days.texts + ?, files = stat_days.files + ?, bytes = stat_days.bytes + ?`,
		day, textInc, fileInc, payloadBytes,
		textInc, fileInc, payloadBytes,
	).Error; err != nil {
		log.Println("stats: failed to update stat_days:", err)
	}
}

// Snapshot returns the cached statistics payload, rebuilding it when the
// cache is older than 30 seconds or was built for a different database.
func Snapshot(db *gorm.DB) (Payload, error) {
	if hit, ok := cached(db); ok {
		return hit, nil
	}

	cacheMu.Lock()
	defer cacheMu.Unlock()

	// Re-check under the write lock in case another goroutine already
	// rebuilt the cache while we were waiting.
	if cacheDB == db && time.Since(cacheAt) < cacheTTL && cachePayload != nil {
		return *cachePayload, nil
	}

	var counters models.StatCounters
	if db.Where("id = ?", 1).First(&counters).RecordNotFound() {
		counters = models.StatCounters{ID: 1, Since: time.Now()}
	}

	var activeTotal int64
	if err := db.Model(&models.Send{}).Where("expires_at > ?", time.Now()).Count(&activeTotal).Error; err != nil {
		return Payload{}, err
	}

	daily, err := dailySeries(db)
	if err != nil {
		return Payload{}, err
	}

	payload := Payload{
		Lifetime: Lifetime{
			Total: counters.TotalSends,
			Texts: counters.TextSends,
			Files: counters.FileSends,
			Bytes: counters.TotalBytes,
		},
		Active: Active{Total: activeTotal},
		Daily:  daily,
		Since:  counters.Since.UTC().Format(time.RFC3339),
	}

	cacheDB = db
	cachePayload = &payload
	cacheAt = time.Now()

	return payload, nil
}

// ResetCacheForTests clears the in-memory snapshot cache. Production code
// never needs to call it; it exists so tests that spin up a fresh in-memory DB
// per test case are not at the mercy of Go reusing a prior *gorm.DB address
// for the cache identity check.
func ResetCacheForTests() {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	cacheDB = nil
	cacheAt = time.Time{}
	cachePayload = nil
}

func cached(db *gorm.DB) (Payload, bool) {
	cacheMu.RLock()
	defer cacheMu.RUnlock()

	if cacheDB == db && time.Since(cacheAt) < cacheTTL && cachePayload != nil {
		return *cachePayload, true
	}
	return Payload{}, false
}

// dailySeries returns exactly 30 zero-filled daily entries, oldest first,
// covering the last 30 UTC days ending today.
func dailySeries(db *gorm.DB) ([]Day, error) {
	today := time.Now().UTC().Truncate(24 * time.Hour)
	windowStart := today.AddDate(0, 0, -29)

	// Bound the scan to the visible window. Days are stored as ISO "YYYY-MM-DD"
	// so a lexicographic >= comparison is also chronological.
	var rows []models.StatDay
	if err := db.Where("day >= ?", windowStart.Format("2006-01-02")).Find(&rows).Error; err != nil {
		return nil, err
	}

	byDay := make(map[string]models.StatDay, len(rows))
	for _, r := range rows {
		byDay[r.Day.UTC().Format("2006-01-02")] = r
	}

	daily := make([]Day, 0, 30)
	for i := 0; i < 30; i++ {
		key := windowStart.AddDate(0, 0, i).Format("2006-01-02")
		if row, ok := byDay[key]; ok {
			daily = append(daily, Day{Date: key, Texts: row.Texts, Files: row.Files, Bytes: row.Bytes})
		} else {
			daily = append(daily, Day{Date: key})
		}
	}

	return daily, nil
}
