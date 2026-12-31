package resolver

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
	"github.com/sirupsen/logrus"
)

// perfResultsStubProvider serves a fixed results page in the provider's REST
// format, and a single result only for the ID it was given.
type perfResultsStubProvider struct {
	models.Provider
	results []byte
	result  *models.MesheryResult
	// gotToken is the token GetResult was called with.
	gotToken string
}

func (p *perfResultsStubProvider) GetResult(token string, id uuid.UUID) (*models.MesheryResult, error) {
	p.gotToken = token
	if p.result == nil || id != p.result.ID {
		return nil, fmt.Errorf("no result with id %s", id)
	}
	return p.result, nil
}

func (p *perfResultsStubProvider) FetchResults(_, _, _, _, _, _ string) ([]byte, error) {
	return p.results, nil
}

func (p *perfResultsStubProvider) FetchAllResults(_, _, _, _, _, _, _ string) ([]byte, error) {
	return p.results, nil
}

func perfResultsTestResolver(t *testing.T) *Resolver {
	t.Helper()
	log, err := logger.New("test", logger.Options{Format: logger.TerminalLogFormat, LogLevel: int(logrus.ErrorLevel)})
	if err != nil {
		t.Fatalf("logger: %v", err)
	}
	return &Resolver{Log: log}
}

func TestPerformanceResultQueriesMapProviderFields(t *testing.T) {
	resultID := uuid.FromStringOrNil("4a6f2c1e-5b3d-4e8f-9a7b-1c2d3e4f5a6b")
	profileID := uuid.FromStringOrNil("9a1c3c5e-6c4f-4a7b-8f3e-2d1b0a9c8e7f")
	started := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

	// Marshal the provider's own page type, so the test follows its wire format.
	body, err := json.Marshal(models.MesheryResultPage{
		Page:       1,
		PageSize:   2,
		TotalCount: 3,
		Results: []*models.MesheryResult{{
			ID:                 resultID,
			Name:               "saturday-run",
			Mesh:               "istio",
			PerformanceProfile: &profileID,
			TestID:             "test-1",
			Result:             map[string]any{"RequestedQPS": "10"},
			ServerMetrics:      map[string]any{"cpu": 1.5},
			ServerBoardConfig:  map[string]any{"board": "b1"},
			TestStartTime:      &started,
			UpdatedAt:          "2026-03-04T05:07:00Z",
			CreatedAt:          "2026-03-04T05:06:07Z",
			Owner:              "090e7114-509a-4046-81f1-9c5fb8daf724",
		}},
	})
	if err != nil {
		t.Fatalf("marshal provider page: %v", err)
	}

	want := &model.PerfPageResult{
		Page:       1,
		PageSize:   2,
		TotalCount: 3,
		Results: []*model.MesheryResult{{
			MesheryID:          strPtr(resultID.String()),
			Name:               strPtr("saturday-run"),
			Mesh:               strPtr("istio"),
			PerformanceProfile: strPtr(profileID.String()),
			TestID:             strPtr("test-1"),
			RunnerResults:      map[string]any{"RequestedQPS": "10"},
			ServerMetrics:      strPtr(`{"cpu":1.5}`),
			ServerBoardConfig:  strPtr(`{"board":"b1"}`),
			TestStartTime:      strPtr("2026-03-04T05:06:07Z"),
			UpdatedAt:          strPtr("2026-03-04T05:07:00Z"),
			CreatedAt:          strPtr("2026-03-04T05:06:07Z"),
			Owner:              strPtr("090e7114-509a-4046-81f1-9c5fb8daf724"),
		}},
	}

	r := perfResultsTestResolver(t)
	provider := &perfResultsStubProvider{results: body}
	ctx := catalogTestContext(nil)

	byProfile, err := r.fetchResults(ctx, provider, model.PageFilter{}, profileID.String())
	if err != nil {
		t.Fatalf("fetchResults: unexpected error: %v", err)
	}
	all, err := r.fetchAllResults(ctx, provider, model.PageFilter{})
	if err != nil {
		t.Fatalf("fetchAllResults: unexpected error: %v", err)
	}

	for name, got := range map[string]*model.PerfPageResult{"fetchResults": byProfile, "fetchAllResults": all} {
		if !reflect.DeepEqual(got, want) {
			gotJSON, _ := json.MarshalIndent(got, "", "  ")
			wantJSON, _ := json.MarshalIndent(want, "", "  ")
			t.Errorf("%s: results page mismatch\ngot:  %s\nwant: %s", name, gotJSON, wantJSON)
		}
	}
}

// getPerfResult maps a single result the same way as the page queries: JSON
// for server metrics and board config, RFC 3339 for the start time and the
// result's own performance profile ID.
func TestGetPerfResultMapsProviderFields(t *testing.T) {
	resultID := uuid.FromStringOrNil("4a6f2c1e-5b3d-4e8f-9a7b-1c2d3e4f5a6b")
	profileID := uuid.FromStringOrNil("9a1c3c5e-6c4f-4a7b-8f3e-2d1b0a9c8e7f")
	started := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

	provider := &perfResultsStubProvider{result: &models.MesheryResult{
		ID:                 resultID,
		Name:               "saturday-run",
		Mesh:               "istio",
		PerformanceProfile: &profileID,
		TestID:             "test-1",
		Result:             map[string]any{"RequestedQPS": "10"},
		ServerMetrics:      map[string]any{"cpu": 1.5},
		ServerBoardConfig:  map[string]any{"board": "b1"},
		TestStartTime:      &started,
		UpdatedAt:          "2026-03-04T05:07:00Z",
		CreatedAt:          "2026-03-04T05:06:07Z",
		Owner:              "090e7114-509a-4046-81f1-9c5fb8daf724",
	}}

	got, err := perfResultsTestResolver(t).getPerfResult(catalogTestContext(nil), provider, resultID.String())
	if err != nil {
		t.Fatalf("getPerfResult: unexpected error: %v", err)
	}
	if provider.gotToken != "token" {
		t.Errorf("GetResult got token %q, want the request's token", provider.gotToken)
	}
	want := &model.MesheryResult{
		MesheryID:          strPtr(resultID.String()),
		Name:               strPtr("saturday-run"),
		Mesh:               strPtr("istio"),
		PerformanceProfile: strPtr(profileID.String()),
		TestID:             strPtr("test-1"),
		RunnerResults:      map[string]any{"RequestedQPS": "10"},
		ServerMetrics:      strPtr(`{"cpu":1.5}`),
		ServerBoardConfig:  strPtr(`{"board":"b1"}`),
		TestStartTime:      strPtr("2026-03-04T05:06:07Z"),
		UpdatedAt:          strPtr("2026-03-04T05:07:00Z"),
		CreatedAt:          strPtr("2026-03-04T05:06:07Z"),
		Owner:              strPtr("090e7114-509a-4046-81f1-9c5fb8daf724"),
	}
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.MarshalIndent(got, "", "  ")
		wantJSON, _ := json.MarshalIndent(want, "", "  ")
		t.Errorf("result mismatch\ngot:  %s\nwant: %s", gotJSON, wantJSON)
	}
}

// A result whose provider left fields unset maps them to null, not to
// "<nil>", Go map syntax or the all-zero profile UUID.
func TestGetPerfResultLeavesUnsetFieldsNull(t *testing.T) {
	resultID := uuid.FromStringOrNil("4a6f2c1e-5b3d-4e8f-9a7b-1c2d3e4f5a6b")
	provider := &perfResultsStubProvider{result: &models.MesheryResult{ID: resultID}}

	got, err := perfResultsTestResolver(t).getPerfResult(catalogTestContext(nil), provider, resultID.String())
	if err != nil {
		t.Fatalf("getPerfResult: unexpected error: %v", err)
	}
	want := &model.MesheryResult{MesheryID: strPtr(resultID.String())}
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.MarshalIndent(got, "", "  ")
		wantJSON, _ := json.MarshalIndent(want, "", "  ")
		t.Errorf("result mismatch\ngot:  %s\nwant: %s", gotJSON, wantJSON)
	}
}

// getPerfResult asks the provider for the ID it was given.
func TestGetPerfResultForwardsTheRequestedID(t *testing.T) {
	provider := &perfResultsStubProvider{result: &models.MesheryResult{
		ID: uuid.FromStringOrNil("4a6f2c1e-5b3d-4e8f-9a7b-1c2d3e4f5a6b"),
	}}
	other := "9a1c3c5e-6c4f-4a7b-8f3e-2d1b0a9c8e7f"
	if _, err := perfResultsTestResolver(t).getPerfResult(catalogTestContext(nil), provider, other); err == nil {
		t.Fatal("getPerfResult returned the stored result for a different ID")
	}
}

// An empty page still has a list of results, not null.
func TestPerformanceResultQueriesKeepEmptyPageNonNull(t *testing.T) {
	body, err := json.Marshal(models.MesheryResultPage{Results: []*models.MesheryResult{}})
	if err != nil {
		t.Fatalf("marshal provider page: %v", err)
	}

	r := perfResultsTestResolver(t)
	got, err := r.fetchAllResults(catalogTestContext(nil), &perfResultsStubProvider{results: body}, model.PageFilter{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Results == nil || len(got.Results) != 0 {
		t.Errorf("got results %#v, want an empty non-nil list", got.Results)
	}
}
