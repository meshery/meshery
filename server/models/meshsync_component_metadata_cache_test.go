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

	// Mutating the returned map (including nested maps/slices) must not mutate the cached entry.
	data["displayName"] = "Mutated"
	data2, _, ok := cache.get(k1)
	if !ok || data2["displayName"] != "Pod" {
		t.Fatalf("expected cached entry to be isolated from caller mutation, got %v", data2)
	}

	nestedInput := map[string]interface{}{
		"styles": map[string]interface{}{"primaryColor": "#00B39F"},
		"tags":   []interface{}{"core"},
	}
	nestedCache := newComponentMetadataCache(2, 5*time.Minute, 1*time.Minute)
	kNested := componentMetadataKey{apiVersion: "v1", kind: "Namespace"}
	nestedCache.set(kNested, nestedInput, "kubernetes", nestedCache.ttl)
	// Mutate original input after set.
	nestedInput["styles"].(map[string]interface{})["primaryColor"] = "#FF0000"
	nestedInput["tags"].([]interface{})[0] = "mutated"
	gotNested, _, ok := nestedCache.get(kNested)
	if !ok {
		t.Fatalf("expected kNested hit")
	}
	if gotNested["styles"].(map[string]interface{})["primaryColor"] != "#00B39F" || gotNested["tags"].([]interface{})[0] != "core" {
		t.Fatalf("expected nested input mutation not to affect cache, got %v", gotNested)
	}
	// Mutate retrieved nested map/slice and verify next get is unaffected.
	gotNested["styles"].(map[string]interface{})["primaryColor"] = "#123456"
	gotNested["tags"].([]interface{})[0] = "changed"
	gotNested2, _, ok := nestedCache.get(kNested)
	if !ok || gotNested2["styles"].(map[string]interface{})["primaryColor"] != "#00B39F" || gotNested2["tags"].([]interface{})[0] != "core" {
		t.Fatalf("expected nested retrieval mutation not to affect cache, got %v", gotNested2)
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

func TestGetComponentMetadata_SeededSuccessAndTransientError(t *testing.T) {
	db, queryCount := setupComponentMetadataTestDB(t)
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	if err := db.Exec(`CREATE TABLE model_dbs (id TEXT PRIMARY KEY, name TEXT)`).Error; err != nil {
		t.Fatalf("failed to create model_dbs: %v", err)
	}
	if err := db.Exec(`CREATE TABLE component_definition_dbs (id TEXT PRIMARY KEY, model_id TEXT, component TEXT)`).Error; err != nil {
		t.Fatalf("failed to create component_definition_dbs: %v", err)
	}
	if err := db.Exec(`INSERT INTO model_dbs (id, name) VALUES ('11111111-1111-1111-1111-111111111111', 'kubernetes')`).Error; err != nil {
		t.Fatalf("failed to insert model: %v", err)
	}
	if err := db.Exec(`INSERT INTO component_definition_dbs (id, model_id, component) VALUES ('22222222-2222-2222-2222-222222222222', '11111111-1111-1111-1111-111111111111', '{"version":"v1","kind":"Pod"}')`).Error; err != nil {
		t.Fatalf("failed to insert component: %v", err)
	}

	mh := NewMeshsyncDataHandler(nil, database.Handler{DB: db}, log, nil, core.Uuid{}, core.Uuid{}, core.Uuid{}, "", nil)

	// 10 repeated lookups for seeded (v1, Pod) should execute 2 SQL queries once (component + model), then 0.
	for i := 0; i < 10; i++ {
		data, model := mh.getComponentMetadata("v1", "Pod")
		if data == nil || model != "kubernetes" {
			t.Fatalf("expected model=kubernetes and non-nil data, got model=%q data=%v", model, data)
		}
	}
	if got := queryCount.Load(); got != 2 {
		t.Fatalf("expected 2 SQL queries for seeded component+model, got %d", got)
	}

	// Inject a transient DB error on the next query; it must not be cached.
	var failNext atomic.Bool
	failNext.Store(true)
	if err := db.Callback().Query().Before("gorm:query").Register("inject_transient_err", func(tx *gorm.DB) {
		if failNext.Swap(false) {
			_ = tx.AddError(fmt.Errorf("transient connection reset"))
		}
	}); err != nil {
		t.Fatalf("failed to register transient error callback: %v", err)
	}

	_, _ = mh.getComponentMetadata("v1", "Service")
	afterErr := queryCount.Load()
	_, _ = mh.getComponentMetadata("v1", "Service")
	if got := queryCount.Load(); got <= afterErr {
		t.Fatalf("expected lookup after transient error to re-query DB, got before=%d after=%d", afterErr, got)
	}
}
