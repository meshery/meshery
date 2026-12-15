package models

import (
	"testing"

	"github.com/meshery/meshkit/database"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestDefaultLocalProviderRestoreExtensions_WithoutStoreLeavesProviderUntouched(t *testing.T) {
	provider := &DefaultLocalProvider{}
	provider.Initialize()

	provider.RestoreExtensions()

	if len(provider.Extensions.Navigator) != 0 || len(provider.Extensions.Account) != 0 {
		t.Fatalf("expected no extensions without a store, got %+v", provider.Extensions)
	}
}

func TestDefaultLocalProviderRestoreExtensions_LoadsStoredExtensions(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to inspect sqlite handle: %v", err)
	}
	// An in-memory sqlite database exists per connection, so keep one.
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&UserCapabilities{}); err != nil {
		t.Fatalf("failed to migrate capabilities schema: %v", err)
	}
	persister := &UserCapabilitiesPersister{DB: &database.Handler{DB: db}}

	stored := ProviderProperties{Extensions: Extensions{
		Navigator: NavigatorExtensions{{Title: "Kanvas"}},
		Account:   AccountExtensions{{Title: "Billing"}},
	}}
	if err := persister.WriteCapabilitiesForUser(LocalProviderUserID.String(), &stored); err != nil {
		t.Fatalf("failed to store capabilities: %v", err)
	}

	// A new provider on the same database is a restarted server.
	provider := &DefaultLocalProvider{UserCapabilitiesPersister: persister}
	provider.Initialize()
	if len(provider.Extensions.Navigator) != 0 {
		t.Fatalf("expected Initialize to start empty, got %+v", provider.Extensions.Navigator)
	}

	provider.RestoreExtensions()

	if len(provider.Extensions.Navigator) != 1 || provider.Extensions.Navigator[0].Title != "Kanvas" {
		t.Fatalf("expected the stored navigator extension to be restored, got %+v", provider.Extensions.Navigator)
	}
	if len(provider.Extensions.Account) != 1 || provider.Extensions.Account[0].Title != "Billing" {
		t.Fatalf("expected the stored account extension to be restored, got %+v", provider.Extensions.Account)
	}
	if err := provider.RemoveExtension("navigator", "Kanvas"); err != nil {
		t.Fatalf("a restored extension must be removable: %v", err)
	}
}
