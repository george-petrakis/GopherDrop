package stats_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/kek-Sec/gopherdrop/internal/models"
	"github.com/kek-Sec/gopherdrop/internal/stats"
	"github.com/kek-Sec/gopherdrop/internal/testutil"
)

func TestRecordAndSnapshot(t *testing.T) {
	db := testutil.DB(t)
	db.Create(&models.Send{Hash: "a", Type: "text", ExpiresAt: time.Now().Add(time.Hour)})
	db.Create(&models.Send{Hash: "b", Type: "text", ExpiresAt: time.Now().Add(-time.Hour)})

	stats.Record(db, "text", 5)
	stats.Record(db, "file", 7)

	p, err := stats.Snapshot(db)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if p.Lifetime != (stats.Lifetime{Total: 2, Texts: 1, Files: 1, Bytes: 12}) {
		t.Fatalf("unexpected lifetime: %+v", p.Lifetime)
	}
	if p.Active.Total != 1 {
		t.Fatalf("expected 1 active send, got %d", p.Active.Total)
	}
	if len(p.Daily) != 30 {
		t.Fatalf("expected 30 daily entries, got %d", len(p.Daily))
	}
	last := p.Daily[29]
	if last.Date != time.Now().UTC().Format("2006-01-02") || last.Texts != 1 || last.Files != 1 || last.Bytes != 12 {
		t.Fatalf("unexpected last day: %+v", last)
	}
	if _, err := time.Parse(time.RFC3339, p.Since); err != nil {
		t.Fatalf("since is not RFC 3339: %q", p.Since)
	}

	// A second snapshot within the TTL is served from the cache.
	stats.Record(db, "text", 1)
	again, _ := stats.Snapshot(db)
	if again.Lifetime.Total != 2 {
		t.Fatalf("expected the cached snapshot, got total=%d", again.Lifetime.Total)
	}
	stats.ResetCacheForTests()
	fresh, _ := stats.Snapshot(db)
	if fresh.Lifetime.Total != 3 {
		t.Fatalf("expected a rebuilt snapshot, got total=%d", fresh.Lifetime.Total)
	}
}

func TestPayloadJSONKeys(t *testing.T) {
	db := testutil.DB(t)
	p, _ := stats.Snapshot(db)
	raw, _ := json.Marshal(p)

	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"lifetime", "active", "daily", "since"} {
		if _, ok := m[k]; !ok {
			t.Fatalf("missing key %q in %s", k, raw)
		}
	}
	lt := m["lifetime"].(map[string]any)
	for _, k := range []string{"total", "texts", "files", "bytes"} {
		if _, ok := lt[k]; !ok {
			t.Fatalf("missing lifetime key %q", k)
		}
	}
}
