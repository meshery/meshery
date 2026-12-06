package models

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/core"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestComponentMetadataCache_BoundedLRUAndTTL(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	cache := newComponentMetadataCache(2, 5*time.Minute, 1*time.Minute)
	cache.now = func() time.Time { return now }

	k1 := componentMetadataKey{apiVersion: "v1", kind: "Pod"}
	k2 := componentMetadataKey{apiVersion: "apps/v1", kind: "Deployment"}
	k3 := componentMetadataKey{apiVersion: "v1", kind: "Service"}

	cache.set(k1, map[string]interface{}{"displayName": "Pod"}, "kubernetes", cache.ttl)
	cache.set(k2, map[string]interface{}{"displayName": "Deployment"}, "kubernetes", cache.ttl)

	// Access k1 so k2 becomes the least recently used entry.
	data, model, ok := cache.get(k1)
	if !ok || model != "kubernetes" || data["displayName"] != "Pod" {
		t.Fatalf("expected cache hit for k1, got ok=%v model=%q data=%v", ok, model, data)
	}

	// Mutating the returned map must not mutate the cached entry.
	data["displayName"] = "Mutated"
	data2, _, ok := cache.get(k1)
	if !ok || data2["displayName"] != "Pod" {
		t.Fatalf("expected cached entry to be isolated from caller mutation, got %v", data2)
	}

	// Inserting k3 should evict k2 (LRU), keeping k1 and k3.
	cache.set(k3, map[string]interface{}{"displayName": "Service"}, "kubernetes", cache.ttl)
	if _, _, ok := cache.get(k2); ok {
		t.Fatalf("expected k2 to be evicted by LRU")
	}
	if _, _, ok := cache.get(k1); !ok {
		t.Fatalf("expected k1 to remain in cache")
	}
	if _, _, ok := cache.get(k3); !ok {
		t.Fatalf("expected k3 to remain in cache")
	}

	// Advance past TTL and verify expiration.
	now = now.Add(5*time.Minute + time.Second)
	if _, _, ok := cache.get(k1); ok {
		t.Fatalf("expected k1 to expire after TTL")
	}
}

func setupComponentMetadataTestDB(t testing.TB) (*gorm.DB, *atomic.Int64) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite db: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to get sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)

	var queryCount atomic.Int64
	if err := db.Callback().Query().Before("gorm:query").Register("count_queries", func(tx *gorm.DB) {
		queryCount.Add(1)
	}); err != nil {
		t.Fatalf("failed to register query callback: %v", err)
	}
	return db, &queryCount
}

func TestGetComponentMetadata_SQLQueryCountReduction(t *testing.T) {
	db, queryCount := setupComponentMetadataTestDB(t)
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	mh := NewMeshsyncDataHandler(
		nil,
		database.Handler{DB: db},
		log,
		nil,
		core.Uuid{},
		core.Uuid{},
		core.Uuid{},
		"",
		nil,
	)

	// 5 unique (apiVersion, kind) pairs queried 20 times each = 100 calls.
	// Without caching this would execute 100+ queries; with caching it must be O(unique types) = 5.
	types := []componentMetadataKey{
		{apiVersion: "v1", kind: "Pod"},
		{apiVersion: "v1", kind: "Service"},
		{apiVersion: "v1", kind: "ConfigMap"},
		{apiVersion: "apps/v1", kind: "Deployment"},
		{apiVersion: "apps/v1", kind: "ReplicaSet"},
	}

	for i := 0; i < 20; i++ {
		for _, typ := range types {
			data, _ := mh.getComponentMetadata(typ.apiVersion, typ.kind)
			if data == nil {
				t.Fatalf("expected non-nil fallback metadata for %v", typ)
			}
		}
	}

	if got := queryCount.Load(); got != int64(len(types)) {
		t.Fatalf("expected %d SQL queries (1 per unique type), got %d", len(types), got)
	}
}

func TestGetComponentMetadata_ConcurrentRace(t *testing.T) {
	db, _ := setupComponentMetadataTestDB(t)
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	mh := NewMeshsyncDataHandler(
		nil,
		database.Handler{DB: db},
		log,
		nil,
		core.Uuid{},
		core.Uuid{},
		core.Uuid{},
		"",
		nil,
	)

	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				kind := fmt.Sprintf("Kind-%d", (id+i)%5)
				data, _ := mh.getComponentMetadata("v1", kind)
				if data == nil {
					t.Errorf("expected non-nil metadata for %s", kind)
				}
			}
		}(g)
	}
	wg.Wait()
}

func BenchmarkGetComponentMetadata_Cached(b *testing.B) {
	db, _ := setupComponentMetadataTestDB(b)
	log, _ := logger.New("bench", logger.Options{})
	mh := NewMeshsyncDataHandler(nil, database.Handler{DB: db}, log, nil, core.Uuid{}, core.Uuid{}, core.Uuid{}, "", nil)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = mh.getComponentMetadata("v1", "Pod")
	}
}

func BenchmarkGetComponentMetadata_Uncached(b *testing.B) {
	db, _ := setupComponentMetadataTestDB(b)
	log, _ := logger.New("bench", logger.Options{})
	mh := NewMeshsyncDataHandler(nil, database.Handler{DB: db}, log, nil, core.Uuid{}, core.Uuid{}, core.Uuid{}, "", nil)
	mh.componentMetadataCache = nil

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = mh.getComponentMetadata("v1", "Pod")
	}
}
