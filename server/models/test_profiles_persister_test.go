package models

import (
	"encoding/json"
	"testing"

	perfprofile "github.com/meshery/schemas/models/v1beta3/performance_profile"
)

func TestDecodePerformanceTestConfigSupportsLegacyStoredJSON(t *testing.T) {
	data := []byte(`{
		"smp_version": "v0.7.1",
		"id": "legacy-id",
		"name": "legacy config",
		"labels": {"env": "dev"},
		"clients": [{
			"internal": true,
			"load_generator": "fortio",
			"protocol": 1,
			"connections": 3,
			"rps": 7,
			"headers": {"x-test": "yes"},
			"cookies": {"session": "abc"},
			"body": "{}",
			"content_type": "application/json",
			"endpoint_urls": ["https://meshery.io"],
			"ssl_certificate": "cert",
			"additional_options": "{\"quiet\":true}"
		}],
		"duration": "30s"
	}`)

	config, err := decodePerformanceTestConfig(data)
	if err != nil {
		t.Fatalf("decodePerformanceTestConfig returned error: %v", err)
	}

	if config.SmpVersion != "v0.7.1" || config.ID != "legacy-id" || config.Name != "legacy config" {
		t.Fatalf("decoded top-level fields incorrectly: %+v", config)
	}
	if len(config.Clients) != 1 {
		t.Fatalf("expected 1 client, got %d", len(config.Clients))
	}
	client := config.Clients[0]
	if client.LoadGenerator != "fortio" || client.Protocol != "http" || client.Connections != 3 || client.Rps != 7 {
		t.Fatalf("decoded client scalar fields incorrectly: %+v", client)
	}
	if len(client.EndpointUrls) != 1 || client.EndpointUrls[0] != "https://meshery.io" {
		t.Fatalf("decoded endpoint URLs incorrectly: %+v", client.EndpointUrls)
	}
	if client.ContentType != "application/json" || client.AdditionalOptions == "" {
		t.Fatalf("decoded optional client fields incorrectly: %+v", client)
	}
}

func TestDecodePerformanceTestConfigSupportsSchemaNativeJSON(t *testing.T) {
	original := &perfprofile.PerformanceTestConfig{
		SmpVersion: "v1",
		ID:         "schema-id",
		Name:       "schema config",
		Duration:   "15s",
		Clients: []perfprofile.PerformanceTestClient{
			{
				LoadGenerator: "fortio",
				Protocol:      "tcp",
				Connections:   2,
				Rps:           4,
				EndpointUrls:  []string{"tcp://127.0.0.1:8080"},
			},
		},
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("json.Marshal returned error: %v", err)
	}

	config, err := decodePerformanceTestConfig(data)
	if err != nil {
		t.Fatalf("decodePerformanceTestConfig returned error: %v", err)
	}

	if config.ID != original.ID || config.SmpVersion != original.SmpVersion || config.Clients[0].Protocol != "tcp" {
		t.Fatalf("schema-native config changed during decode: %+v", config)
	}
}

func TestSMPTestConfigFetch_SearchAndOrder(t *testing.T) {
	db := newMigratedDB(t)
	tpp := &TestProfilesPersister{DB: db}
	provider := &DefaultLocalProvider{TestProfilesPersister: tpp}

	// Use unix seconds/time compatible updates via GORM Time
	id1, err := provider.SMPTestConfigStore(nil, &perfprofile.PerformanceTestConfig{Name: "beta-cfg", Duration: "10s"})
	if err != nil {
		t.Fatalf("store beta-cfg: %v", err)
	}
	id2, err := provider.SMPTestConfigStore(nil, &perfprofile.PerformanceTestConfig{Name: "Alpha-load", Duration: "10s"})
	if err != nil {
		t.Fatalf("store Alpha-load: %v", err)
	}
	id3, err := provider.SMPTestConfigStore(nil, &perfprofile.PerformanceTestConfig{Name: "gamma-load", Duration: "10s"})
	if err != nil {
		t.Fatalf("store gamma-load: %v", err)
	}

	if err := db.Exec("UPDATE performance_test_configs SET updated_at = datetime('2026-12-01 10:00:00') WHERE id = ?", id1).Error; err != nil {
		t.Fatalf("update id1: %v", err)
	}
	if err := db.Exec("UPDATE performance_test_configs SET updated_at = datetime('2026-12-01 12:00:00') WHERE id = ?", id2).Error; err != nil {
		t.Fatalf("update id2: %v", err)
	}
	if err := db.Exec("UPDATE performance_test_configs SET updated_at = datetime('2026-12-01 11:00:00') WHERE id = ?", id3).Error; err != nil {
		t.Fatalf("update id3: %v", err)
	}

	getNames := func(raw []byte) (int, []string) {
		var page UserTestProfiles
		if err := json.Unmarshal(raw, &page); err != nil {
			t.Fatalf("unmarshal UserTestProfiles: %v", err)
		}
		names := make([]string, 0, len(page.TestConfigs))
		for _, c := range page.TestConfigs {
			names = append(names, c.Name)
		}
		return page.TotalCount, names
	}

	// Default order: updated_at desc
	raw, err := provider.SMPTestConfigFetch(nil, "0", "10", "", "")
	if err != nil {
		t.Fatalf("default fetch: %v", err)
	}
	total, names := getNames(raw)
	if total != 3 || len(names) != 3 || names[0] != "Alpha-load" || names[1] != "gamma-load" || names[2] != "beta-cfg" {
		t.Fatalf("default order got total=%d names=%v", total, names)
	}

	// Explicit updatedAt asc
	raw, err = provider.SMPTestConfigFetch(nil, "0", "10", "", "updatedAt asc")
	if err != nil {
		t.Fatalf("updatedAt asc fetch: %v", err)
	}
	total, names = getNames(raw)
	if total != 3 || names[0] != "beta-cfg" || names[1] != "gamma-load" || names[2] != "Alpha-load" {
		t.Fatalf("updatedAt asc got total=%d names=%v", total, names)
	}

	// Search + name desc + pagination
	raw, err = provider.SMPTestConfigFetch(nil, "0", "1", "LOAD", "name desc")
	if err != nil {
		t.Fatalf("search page 0 fetch: %v", err)
	}
	total, names = getNames(raw)
	if total != 2 || len(names) != 1 || names[0] != "gamma-load" {
		t.Fatalf("search+name desc page 0 got total=%d names=%v", total, names)
	}

	raw, err = provider.SMPTestConfigFetch(nil, "1", "1", "LOAD", "name desc")
	if err != nil {
		t.Fatalf("search page 1 fetch: %v", err)
	}
	total, names = getNames(raw)
	if total != 2 || len(names) != 1 || names[0] != "Alpha-load" {
		t.Fatalf("search+name desc page 1 got total=%d names=%v", total, names)
	}

	// Out-of-range page and non-matching search
	raw, err = provider.SMPTestConfigFetch(nil, "5", "10", "LOAD", "name asc")
	if err != nil {
		t.Fatalf("out-of-range page fetch: %v", err)
	}
	total, names = getNames(raw)
	if total != 2 || len(names) != 0 {
		t.Fatalf("out-of-range page got total=%d names=%v", total, names)
	}
}
