package resolver

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/meshery/meshery/server/handlers"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	meshmodel "github.com/meshery/meshkit/models/meshmodel/registry"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type resetTestProvider struct {
	models.Provider
}

func TestResetAndSeedDatabase_UpdatesHandlerRegistryManager(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		if strings.Contains(err.Error(), "requires cgo") {
			t.Skip("skipping database test: sqlite requires cgo")
		}
		t.Fatalf("failed to open sqlite db: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to get sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	dbHandler := &database.Handler{DB: db, Mutex: &sync.Mutex{}}
	staleRM := &meshmodel.RegistryManager{}
	h := &handlers.Handler{}
	h.SetRegistryManager(staleRM)

	log, err := logger.New("test-resolver", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	r := &Resolver{
		Log:    log,
		Config: &models.HandlerConfig{},
	}
	ctx := context.WithValue(context.Background(), models.HandlerKey, h)
	provider := &resetTestProvider{}

	if err := r.resetAndSeedDatabase(ctx, provider, dbHandler); err != nil {
		t.Fatalf("resetAndSeedDatabase failed: %v", err)
	}

	// Wait briefly for the background seeding goroutine to release the reset lock
	// so tests remain isolated.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if models.TryAcquireResetLock() {
			models.ReleaseResetLock()
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	gotRM := h.GetRegistryManager()
	if gotRM == nil {
		t.Fatal("expected Handler.GetRegistryManager() to be non-nil after hard reset")
	}
	if gotRM == staleRM {
		t.Fatal("expected Handler.GetRegistryManager() to be replaced after GraphQL hard reset")
	}
}
