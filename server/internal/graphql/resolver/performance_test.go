package resolver

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/core"
	"github.com/sirupsen/logrus"
)

// perfStubProvider serves a fixed performance profile page in the provider's REST format.
type perfStubProvider struct {
	models.Provider
	profiles []byte
}

func (p *perfStubProvider) GetPerformanceProfiles(_, _, _, _, _ string) ([]byte, error) {
	return p.profiles, nil
}

func TestGetPerformanceProfilesMapsProviderFields(t *testing.T) {
	id := uuid.FromStringOrNil("9a1c3c5e-6c4f-4a7b-8f3e-2d1b0a9c8e7f")
	owner := uuid.FromStringOrNil("090e7114-509a-4046-81f1-9c5fb8daf724")
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	updated := time.Date(2026, 2, 3, 4, 5, 6, 123456000, time.UTC)
	lastRun := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

	// Marshal the provider's own page type, so the test follows its wire format.
	body, err := json.Marshal(models.PerformanceProfilePage{
		Page:       1,
		PageSize:   2,
		TotalCount: 3,
		Profiles: []models.PerformanceProfile{{
			ID:                id,
			Name:              "saturday",
			Owner:             owner,
			LoadGenerators:    []string{"fortio"},
			Endpoints:         []string{"http://example.com"},
			ServiceMesh:       "istio",
			ConcurrentRequest: 4,
			QPS:               10,
			Duration:          "30s",
			RequestHeaders:    `{"a":"b"}`,
			RequestCookies:    "c=d",
			RequestBody:       "{}",
			ContentType:       "application/json",
			Metadata:          core.Map{"k": "v"},
			LastRun:           core.NullTime{Time: lastRun, Valid: true},
			TotalResults:      5,
			CreatedAt:         created,
			UpdatedAt:         updated,
		}},
	})
	if err != nil {
		t.Fatalf("marshal provider page: %v", err)
	}

	log, err := logger.New("test", logger.Options{Format: logger.TerminalLogFormat, LogLevel: int(logrus.ErrorLevel)})
	if err != nil {
		t.Fatalf("logger: %v", err)
	}
	r := &Resolver{Log: log}
	got, err := r.getPerformanceProfiles(catalogTestContext(nil), &perfStubProvider{profiles: body}, model.PageFilter{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := &model.PerfPageProfiles{
		Page:       1,
		PageSize:   2,
		TotalCount: 3,
		Profiles: []*model.PerfProfile{{
			ID:                id.String(),
			Name:              strPtr("saturday"),
			Owner:             owner.String(),
			LoadGenerators:    []*string{strPtr("fortio")},
			Endpoints:         []*string{strPtr("http://example.com")},
			ServiceMesh:       strPtr("istio"),
			ConcurrentRequest: 4,
			QPS:               intPtr(10),
			Duration:          "30s",
			RequestHeaders:    strPtr(`{"a":"b"}`),
			RequestCookies:    strPtr("c=d"),
			RequestBody:       strPtr("{}"),
			ContentType:       strPtr("application/json"),
			Metadata:          map[string]any{"k": "v"},
			LastRun:           strPtr("2026-03-04T05:06:07Z"),
			TotalResults:      intPtr(5),
			CreatedAt:         strPtr("2026-01-02T03:04:05Z"),
			UpdatedAt:         strPtr("2026-02-03T04:05:06.123456Z"),
		}},
	}
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.MarshalIndent(got, "", "  ")
		wantJSON, _ := json.MarshalIndent(want, "", "  ")
		t.Errorf("profiles page mismatch\ngot:  %s\nwant: %s", gotJSON, wantJSON)
	}
}

// A profile that never ran has no last run, rather than the zero time.
func TestGetPerformanceProfilesLeavesUnsetLastRunEmpty(t *testing.T) {
	body, err := json.Marshal(models.PerformanceProfilePage{
		Profiles: []models.PerformanceProfile{{Name: "never-run"}},
	})
	if err != nil {
		t.Fatalf("marshal provider page: %v", err)
	}

	log, err := logger.New("test", logger.Options{Format: logger.TerminalLogFormat, LogLevel: int(logrus.ErrorLevel)})
	if err != nil {
		t.Fatalf("logger: %v", err)
	}
	r := &Resolver{Log: log}
	got, err := r.getPerformanceProfiles(catalogTestContext(nil), &perfStubProvider{profiles: body}, model.PageFilter{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.Profiles) != 1 {
		t.Fatalf("got %d profiles, want 1", len(got.Profiles))
	}
	if p := got.Profiles[0]; p.LastRun != nil || p.CreatedAt != nil || p.UpdatedAt != nil {
		t.Errorf("unset times are reported: lastRun=%v createdAt=%v updatedAt=%v", p.LastRun, p.CreatedAt, p.UpdatedAt)
	}
}

func TestGetPerformanceProfilesKeepsEmptyListsNonNil(t *testing.T) {
	tests := []struct {
		name     string
		profiles []models.PerformanceProfile
	}{
		{name: "page without profiles", profiles: []models.PerformanceProfile{}},
		{name: "profile with empty lists", profiles: []models.PerformanceProfile{{
			LoadGenerators: []string{},
			Endpoints:      []string{},
		}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, err := json.Marshal(models.PerformanceProfilePage{Profiles: tt.profiles})
			if err != nil {
				t.Fatalf("marshal provider page: %v", err)
			}
			log, err := logger.New("test", logger.Options{Format: logger.TerminalLogFormat, LogLevel: int(logrus.ErrorLevel)})
			if err != nil {
				t.Fatalf("logger: %v", err)
			}
			r := &Resolver{Log: log}
			got, err := r.getPerformanceProfiles(catalogTestContext(nil), &perfStubProvider{profiles: body}, model.PageFilter{})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Profiles == nil || len(got.Profiles) != len(tt.profiles) {
				t.Fatalf("got profiles %#v, want a non-nil list of %d", got.Profiles, len(tt.profiles))
			}
			for _, p := range got.Profiles {
				if p.LoadGenerators == nil || p.Endpoints == nil {
					t.Errorf("empty lists became nil: loadGenerators=%#v endpoints=%#v", p.LoadGenerators, p.Endpoints)
				}
			}
		})
	}
}

func intPtr(i int) *int { return &i }

type perfProfilesStubProvider struct {
	models.Provider
	getProfilesPayload []byte
}

func (p *perfProfilesStubProvider) GetPerformanceProfiles(_, _, _, _, _ string) ([]byte, error) {
	return p.getProfilesPayload, nil
}

func TestGetPerformanceProfilesRedactsCertificateFile(t *testing.T) {
	const certSecret = "-----BEGIN CERTIFICATE-----\nSECRET-CERT-DATA\n-----END CERTIFICATE-----"
	payload := []byte(`{"page":0,"page_size":10,"total_count":1,"profiles":[` +
		`{"id":"abcdefab-abcd-abcd-abcd-abcdefabcdef","name":"tls-profile",` +
		`"metadata":{"additional_options":["-k"],"ca_certificate":{"name":"ca.crt","file":` +
		mustJSONString(t, certSecret) +
		`}}}]}`)

	provider := &perfProfilesStubProvider{getProfilesPayload: payload}
	ctx := context.WithValue(context.Background(), models.ProviderCtxKey, provider)
	ctx = context.WithValue(ctx, models.TokenCtxKey, "valid-token")

	res, err := (&Resolver{}).Query().GetPerformanceProfiles(ctx, model.PageFilter{Page: "0", PageSize: "10"})
	if err != nil {
		t.Fatalf("GetPerformanceProfiles: %v", err)
	}
	if len(res.Profiles) != 1 {
		t.Fatalf("profiles length = %d, want 1", len(res.Profiles))
	}
	metadata := res.Profiles[0].Metadata
	caCert, ok := metadata["ca_certificate"].(map[string]any)
	if !ok {
		t.Fatalf("expected ca_certificate metadata, got %+v", metadata)
	}
	if _, exists := caCert["file"]; exists {
		t.Fatalf("expected certificate file data to be redacted, got %+v", caCert)
	}
	if caCert["name"] != "ca.crt" {
		t.Fatalf("certificate name = %v, want ca.crt", caCert["name"])
	}
	if _, exists := metadata["additional_options"]; !exists {
		t.Fatalf("expected unrelated metadata preserved, got %+v", metadata)
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal response: %v", err)
	}
	if strings.Contains(string(raw), "SECRET-CERT-DATA") {
		t.Fatalf("GraphQL response leaked certificate file data: %s", raw)
	}
}

func mustJSONString(t *testing.T, value string) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal string: %v", err)
	}
	return string(raw)
}
