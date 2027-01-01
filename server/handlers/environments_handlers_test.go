package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/schemas/models/v1beta3/environment"
	"gorm.io/gorm"
)

// TestEnvironmentPayloadWire_UnmarshalJSON exercises the dual-accept body
// contract for POST /api/environments. The wrapper must route both
// `organizationId` (canonical) and `organization_id` (legacy) onto the
// underlying schemas-generated OrgID field, with canonical taking
// precedence when both are present. Mirrors
// TestWorkspacePayloadWire_UnmarshalJSON.
func TestEnvironmentPayloadWire_UnmarshalJSON(t *testing.T) {
	const (
		canonicalUUID = "11111111-1111-1111-1111-111111111111"
		legacyUUID    = "22222222-2222-2222-2222-222222222222"
	)

	cases := []struct {
		name    string
		body    string
		wantOrg string
	}{
		{
			name:    "canonical organizationId only",
			body:    `{"name":"env","organizationId":"` + canonicalUUID + `"}`,
			wantOrg: canonicalUUID,
		},
		{
			name:    "legacy organization_id only",
			body:    `{"name":"env","organization_id":"` + legacyUUID + `"}`,
			wantOrg: legacyUUID,
		},
		{
			name:    "both supplied, canonical wins",
			body:    `{"name":"env","organizationId":"` + canonicalUUID + `","organization_id":"` + legacyUUID + `"}`,
			wantOrg: canonicalUUID,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var wire environmentPayloadWire
			if err := json.Unmarshal([]byte(tc.body), &wire); err != nil {
				t.Fatalf("unexpected unmarshal error: %v", err)
			}
			if got := wire.OrgID.String(); got != tc.wantOrg {
				t.Fatalf("OrgID = %q, want %q", got, tc.wantOrg)
			}
			if wire.Name != "env" {
				t.Fatalf("Name = %q, want %q", wire.Name, "env")
			}
		})
	}
}

// TestEnvironmentPayloadWire_RejectsAdministrativePurpose exercises the
// invariant that Purpose is never client-settable: incoming request bodies
// carrying "purpose": "administrative" must be refused at decode time.
func TestEnvironmentPayloadWire_RejectsAdministrativePurpose(t *testing.T) {
	cases := []struct {
		name      string
		body      string
		wantError bool
	}{
		{
			name:      "administrative purpose rejected",
			body:      `{"name":"env","organizationId":"11111111-1111-1111-1111-111111111111","purpose":"administrative"}`,
			wantError: true,
		},
		{
			name:      "user purpose accepted",
			body:      `{"name":"env","organizationId":"11111111-1111-1111-1111-111111111111","purpose":"user"}`,
			wantError: false,
		},
		{
			name:      "omitted purpose accepted",
			body:      `{"name":"env","organizationId":"11111111-1111-1111-1111-111111111111"}`,
			wantError: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var wire environmentPayloadWire
			err := json.Unmarshal([]byte(tc.body), &wire)
			if tc.wantError && err == nil {
				t.Fatalf("expected error for body %s, got nil", tc.body)
			}
			if !tc.wantError && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

// TestEnvironmentPayloadWire_MarshalsCanonicalCamelCase is the regression
// test for the bug where environment creation failed for every Layer5 Cloud
// user: the handler previously wrapped the deprecated v1beta1
// environment.EnvironmentPayload (json tag `organization_id`). Unmarshaling
// a client's camelCase `organizationId` into that wrapper succeeded, but
// remote_provider.go re-marshals the unwrapped EnvironmentPayload to build
// the outbound request to the remote provider - and that second marshal
// used the v1beta1 struct's own snake_case tag, silently downgrading the
// org id back to `organization_id` on the wire to Layer5 Cloud. Layer5
// Cloud's endpoint expects camelCase, so the org id was never populated,
// which violated a NOT NULL/FK constraint on the environments table and
// produced a 500 (surfaced to the UI as a misleading 404 "unable to get
// result", from the handler always mapping remote errors to
// ErrGetResult/http.StatusNotFound).
//
// This asserts the fix: EnvironmentPayload now comes from v1beta3, whose
// native tag is camelCase, so the outbound marshal is correct regardless
// of which spelling the client sent.
func TestEnvironmentPayloadWire_MarshalsCanonicalCamelCase(t *testing.T) {
	const orgUUID = "33333333-3333-3333-3333-333333333333"

	cases := []struct {
		name string
		body string
	}{
		{name: "client sent canonical organizationId", body: `{"name":"env","organizationId":"` + orgUUID + `"}`},
		{name: "client sent legacy organization_id", body: `{"name":"env","organization_id":"` + orgUUID + `"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var wire environmentPayloadWire
			if err := json.Unmarshal([]byte(tc.body), &wire); err != nil {
				t.Fatalf("unexpected unmarshal error: %v", err)
			}

			// Simulate remote_provider.go's SaveEnvironment/UpdateEnvironment,
			// which re-marshals the unwrapped EnvironmentPayload to build the
			// outbound request to the remote provider.
			out, err := json.Marshal(&wire.EnvironmentPayload)
			if err != nil {
				t.Fatalf("unexpected marshal error: %v", err)
			}

			var onWire map[string]interface{}
			if err := json.Unmarshal(out, &onWire); err != nil {
				t.Fatalf("unexpected re-unmarshal error: %v", err)
			}

			if _, present := onWire["organization_id"]; present {
				t.Fatalf("outbound payload regressed to snake_case organization_id: %s", out)
			}
			if got, _ := onWire["organizationId"].(string); got != orgUUID {
				t.Fatalf("outbound payload organizationId = %q, want %q (full body: %s)", got, orgUUID, out)
			}
		})
	}
}

// environmentFailingProvider embeds DefaultLocalProvider and fails every
// environment call with a caller-supplied error, so the tests below can assert
// what the handler does with a provider failure.
type environmentFailingProvider struct {
	*models.DefaultLocalProvider
	err error
}

func newEnvironmentFailingProvider(err error) *environmentFailingProvider {
	base := &models.DefaultLocalProvider{}
	base.Initialize()
	return &environmentFailingProvider{DefaultLocalProvider: base, err: err}
}

func (m *environmentFailingProvider) SaveEnvironment(_ *http.Request, _ *environment.EnvironmentPayload, _ string, _ bool) ([]byte, error) {
	return nil, m.err
}

func (m *environmentFailingProvider) GetEnvironments(_, _, _, _, _, _, _ string) ([]byte, error) {
	return nil, m.err
}

func (m *environmentFailingProvider) DeleteEnvironment(_ *http.Request, _ string) ([]byte, error) {
	return nil, m.err
}

func (m *environmentFailingProvider) UpdateEnvironment(_ *http.Request, _ *environment.EnvironmentPayload, _ string) (*environment.Environment, error) {
	return nil, m.err
}

func (m *environmentFailingProvider) GetConnectionsOfEnvironment(_ *http.Request, _, _, _, _, _, _ string) ([]byte, error) {
	return nil, m.err
}

// decodeErrorBody parses the JSON error envelope every non-2xx response
// carries (see docs/content/en/project/contributing/error-contract.md).
func decodeErrorBody(t *testing.T, body []byte) struct {
	Error                string   `json:"error"`
	Code                 string   `json:"code"`
	ProbableCause        []string `json:"probableCause"`
	SuggestedRemediation []string `json:"suggestedRemediation"`
	LongDescription      []string `json:"longDescription"`
} {
	t.Helper()
	var decoded struct {
		Error                string   `json:"error"`
		Code                 string   `json:"code"`
		ProbableCause        []string `json:"probableCause"`
		SuggestedRemediation []string `json:"suggestedRemediation"`
		LongDescription      []string `json:"longDescription"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("error body did not parse as JSON: %v (body=%q)", err, body)
	}
	return decoded
}

// TestSaveEnvironmentHandler_PropagatesProviderStatus is the regression test
// for the bug that showed an Org Admin a success message for an environment
// that was never created.
//
// The handler used to answer every provider failure with
// writeMeshkitError(w, ErrGetResult(err), http.StatusNotFound): a hardcoded 404
// carrying meshery-server-1033 ("unable to get result", probable cause "Result
// Identifier provided is not valid"). A remote-provider 403 therefore reached
// the browser as a 404 describing the performance-results subsystem, and the
// UI did not recognise it as a failure at all.
//
// The contract asserted here: the provider's real status reaches the client,
// and the error code names the operation that actually failed.
func TestSaveEnvironmentHandler_PropagatesProviderStatus(t *testing.T) {
	cases := []struct {
		name         string
		providerErr  error
		wantStatus   int
		wantCodeIs   string
		wantCauseHas string
	}{
		{
			name:        "provider 403 surfaces as 403, not 404",
			providerErr: models.ErrPost(errors.New("failed to save the environment"), "Environment", http.StatusForbidden),
			wantStatus:  http.StatusForbidden,
			wantCodeIs:  ErrSaveEnvironmentCode,
		},
		{
			name:        "provider 409 surfaces as 409",
			providerErr: models.ErrPost(errors.New("environment already exists"), "Environment", http.StatusConflict),
			wantStatus:  http.StatusConflict,
			wantCodeIs:  ErrSaveEnvironmentCode,
		},
		{
			name:        "provider 500 surfaces as 500",
			providerErr: models.ErrPost(errors.New("internal error"), "Environment", http.StatusInternalServerError),
			wantStatus:  http.StatusInternalServerError,
			wantCodeIs:  ErrSaveEnvironmentCode,
		},
		{
			name:        "unreachable provider defaults to 502, never 404",
			providerErr: models.ErrUnreachableRemoteProvider(errors.New("dial tcp: connection refused")),
			wantStatus:  http.StatusBadGateway,
			wantCodeIs:  ErrSaveEnvironmentCode,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			provider := newEnvironmentFailingProvider(tc.providerErr)

			body := `{"name":"prod","description":"","organizationId":"11111111-1111-1111-1111-111111111111"}`
			req := httptest.NewRequest(http.MethodPost, "/api/environments", strings.NewReader(body))
			rec := httptest.NewRecorder()

			h.SaveEnvironment(rec, req, nil, nil, provider)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if rec.Code == http.StatusCreated {
				t.Fatal("a failed create must never answer 201 - that is what made the UI show success")
			}

			decoded := decodeErrorBody(t, rec.Body.Bytes())
			if decoded.Code != tc.wantCodeIs {
				t.Errorf("code = %q, want %q", decoded.Code, tc.wantCodeIs)
			}
			if decoded.Code == ErrGetResultCode {
				t.Errorf("code regressed to the performance-results code %s", ErrGetResultCode)
			}
			if strings.Contains(decoded.Error, "unable to get result") {
				t.Errorf("message regressed to the results wording: %q", decoded.Error)
			}
			if len(decoded.SuggestedRemediation) == 0 {
				t.Error("expected environment-specific remediation on the wire")
			}
		})
	}
}

// environmentAllowThenDenyProvider serves one successful SaveEnvironment call
// and refuses every later one, so the test below can drive the same request
// twice and observe both outcomes from a single stub.
type environmentAllowThenDenyProvider struct {
	*models.DefaultLocalProvider
	calls   int
	denyErr error
}

func newEnvironmentAllowThenDenyProvider(denyErr error) *environmentAllowThenDenyProvider {
	base := &models.DefaultLocalProvider{}
	base.Initialize()
	return &environmentAllowThenDenyProvider{DefaultLocalProvider: base, denyErr: denyErr}
}

func (m *environmentAllowThenDenyProvider) SaveEnvironment(_ *http.Request, _ *environment.EnvironmentPayload, _ string, _ bool) ([]byte, error) {
	m.calls++
	if m.calls == 1 {
		return []byte(`{"id":"env-1","name":"prod"}`), nil
	}
	return nil, m.denyErr
}

// TestSaveEnvironmentHandler_AllowsThenRefusesSameRequest closes the
// "same request, one refused" gap: one SaveEnvironment request body driven
// twice against a stub provider must succeed with 201 while the provider
// allows it and be refused with exactly 403 once the provider says no.
//
// The refusal is built with the exact expression RemoteProvider.SaveEnvironment
// evaluates when the upstream provider answers 403 (server/models/remote_provider.go,
// non-2xx branch): models.ErrPost with the provider's own message, object and
// status. No distinct ErrPermissionDenied value exists in this repository or
// its Meshery-module dependencies, so this - the error the provider really
// returns on this path - is the genuine refusal body. The status assertion is
// deliberately exact: provider statuses are lost on most provider-error paths,
// so accepting any non-2xx would pass while the reason is being remapped.
func TestSaveEnvironmentHandler_AllowsThenRefusesSameRequest(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	provider := newEnvironmentAllowThenDenyProvider(
		models.ErrPost(errors.New("failed to save the environment"), "Environment", http.StatusForbidden),
	)

	const body = `{"name":"prod","description":"","organizationId":"11111111-1111-1111-1111-111111111111"}`
	// One request, driven twice: request bodies are single-use streams, so
	// each drive gets a fresh request carrying the identical bytes.
	newReq := func() *http.Request {
		return httptest.NewRequest(http.MethodPost, "/api/environments", strings.NewReader(body))
	}

	allowed := httptest.NewRecorder()
	h.SaveEnvironment(allowed, newReq(), nil, nil, provider)
	if allowed.Code != http.StatusCreated {
		t.Fatalf("allowed request: status = %d, want %d (body=%q)", allowed.Code, http.StatusCreated, allowed.Body.String())
	}

	refused := httptest.NewRecorder()
	h.SaveEnvironment(refused, newReq(), nil, nil, provider)
	if refused.Code != http.StatusForbidden {
		t.Fatalf("refused request: status = %d, want %d (body=%q)", refused.Code, http.StatusForbidden, refused.Body.String())
	}
}

// TestGetEnvironmentsHandler_PropagatesProviderStatus covers the read path with
// the same contract: a provider 403 must not be reported as a 404.
func TestGetEnvironmentsHandler_PropagatesProviderStatus(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	provider := newEnvironmentFailingProvider(
		models.ErrFetch(errors.New("forbidden"), "Environments", http.StatusForbidden),
	)

	req := httptest.NewRequest(http.MethodGet, "/api/environments?orgId=11111111-1111-1111-1111-111111111111", nil)
	req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
	rec := httptest.NewRecorder()

	h.GetEnvironments(rec, req, nil, nil, provider)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusForbidden, rec.Body.String())
	}
	if decoded := decodeErrorBody(t, rec.Body.Bytes()); decoded.Code != ErrGetEnvironmentsCode {
		t.Errorf("code = %q, want %q", decoded.Code, ErrGetEnvironmentsCode)
	}
}

// TestGetEnvironmentsHandler_InvalidPagination_ReturnsBadRequest asserts that a
// rejected page or pagesize is answered with 400, not a provider-failure status.
func TestGetEnvironmentsHandler_InvalidPagination_ReturnsBadRequest(t *testing.T) {
	cases := []struct {
		name     string
		query    string
		provider error
	}{
		{"page", "page=-1", models.ErrPageNumber(errors.New("bad page"))},
		{"pagesize", "pagesize=abc", models.ErrPageSize(errors.New("bad pagesize"))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			provider := newEnvironmentFailingProvider(tc.provider)

			req := httptest.NewRequest(http.MethodGet, "/api/environments?orgId=11111111-1111-1111-1111-111111111111&"+tc.query, nil)
			req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
			rec := httptest.NewRecorder()

			h.GetEnvironments(rec, req, nil, nil, provider)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusBadRequest, rec.Body.String())
			}
		})
	}
}

// TestDeleteEnvironmentHandler_PropagatesProviderStatus covers the delete path.
func TestDeleteEnvironmentHandler_PropagatesProviderStatus(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	provider := newEnvironmentFailingProvider(
		models.ErrFetch(errors.New("forbidden"), "Environment", http.StatusForbidden),
	)

	req := httptest.NewRequest(http.MethodDelete, "/api/environments/11111111-1111-1111-1111-111111111111", nil)
	req = mux.SetURLVars(req, map[string]string{"id": "11111111-1111-1111-1111-111111111111"})
	rec := httptest.NewRecorder()

	h.DeleteEnvironmentHandler(rec, req, nil, nil, provider)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusForbidden, rec.Body.String())
	}
	if decoded := decodeErrorBody(t, rec.Body.Bytes()); decoded.Code != ErrDeleteEnvironmentCode {
		t.Errorf("code = %q, want %q", decoded.Code, ErrDeleteEnvironmentCode)
	}
}

// TestUpdateEnvironmentHandler_NotFound confirms that updating a nonexistent
// environment (when the provider returns ErrResultNotFound) maps to HTTP 404
// rather than a 500 or 502, carrying ErrUpdateEnvironmentCode.
func TestUpdateEnvironmentHandler_NotFound(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	provider := newEnvironmentFailingProvider(
		models.ErrResultNotFound(gorm.ErrRecordNotFound),
	)

	body := `{"name":"updated","organizationId":"11111111-1111-1111-1111-111111111111"}`
	req := httptest.NewRequest(http.MethodPut, "/api/environments/22222222-2222-2222-2222-222222222222", strings.NewReader(body))
	req = mux.SetURLVars(req, map[string]string{"id": "22222222-2222-2222-2222-222222222222"})
	rec := httptest.NewRecorder()

	h.UpdateEnvironmentHandler(rec, req, nil, nil, provider)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusNotFound, rec.Body.String())
	}
	decoded := decodeErrorBody(t, rec.Body.Bytes())
	if decoded.Code != ErrUpdateEnvironmentCode {
		t.Errorf("code = %q, want %q", decoded.Code, ErrUpdateEnvironmentCode)
	}
}

// TestUpdateEnvironmentHandler_RawGormRecordNotFoundMapsTo404 confirms that even if
// a provider returns raw gorm.ErrRecordNotFound, UpdateEnvironmentHandler still maps
// it defensively to HTTP 404 rather than 500/502.
func TestUpdateEnvironmentHandler_RawGormRecordNotFoundMapsTo404(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	provider := newEnvironmentFailingProvider(gorm.ErrRecordNotFound)

	body := `{"name":"updated","organizationId":"11111111-1111-1111-1111-111111111111"}`
	req := httptest.NewRequest(http.MethodPut, "/api/environments/22222222-2222-2222-2222-222222222222", strings.NewReader(body))
	req = mux.SetURLVars(req, map[string]string{"id": "22222222-2222-2222-2222-222222222222"})
	rec := httptest.NewRecorder()

	h.UpdateEnvironmentHandler(rec, req, nil, nil, provider)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusNotFound, rec.Body.String())
	}
	decoded := decodeErrorBody(t, rec.Body.Bytes())
	if decoded.Code != ErrUpdateEnvironmentCode {
		t.Errorf("code = %q, want %q", decoded.Code, ErrUpdateEnvironmentCode)
	}
}

// TestGetConnectionsOfEnvironmentHandler_InvalidPagination_ReturnsBadRequest
// asserts that a rejected page or pagesize is answered with 400 and the
// pagination error code, not a provider-failure status.
func TestGetConnectionsOfEnvironmentHandler_InvalidPagination_ReturnsBadRequest(t *testing.T) {
	cases := []struct {
		name     string
		query    string
		provider error
		wantCode string
	}{
		{"page", "page=-1", models.ErrPageNumber(errors.New("bad page")), models.ErrPageNumberCode},
		{"pagesize", "pagesize=abc", models.ErrPageSize(errors.New("bad pagesize")), models.ErrPageSizeCode},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			provider := newEnvironmentFailingProvider(tc.provider)

			req := httptest.NewRequest(http.MethodGet, "/api/environments/22222222-2222-2222-2222-222222222222/connections?"+tc.query, nil)
			req = mux.SetURLVars(req, map[string]string{"environmentID": "22222222-2222-2222-2222-222222222222"})
			rec := httptest.NewRecorder()

			h.GetConnectionsOfEnvironmentHandler(rec, req, nil, nil, provider)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusBadRequest, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.wantCode) {
				t.Errorf("body = %q, want it to contain code %q", rec.Body.String(), tc.wantCode)
			}
		})
	}
}

// TestIsNotFoundError verifies that isNotFoundError returns true for:
// - wrapped models.ErrResultNotFound
// - raw gorm.ErrRecordNotFound
// - HTTP 404 status from provider
// and returns false for other errors and statuses.
func TestIsNotFoundError(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		want   bool
	}{
		{
			name:   "wrapped ErrResultNotFound with 404 status",
			err:    models.ErrResultNotFound(gorm.ErrRecordNotFound),
			status: http.StatusNotFound,
			want:   true,
		},
		{
			name:   "wrapped ErrResultNotFound with fallback status",
			err:    models.ErrResultNotFound(errors.New("record not found")),
			status: http.StatusInternalServerError,
			want:   true,
		},
		{
			name:   "raw gorm.ErrRecordNotFound with fallback status",
			err:    gorm.ErrRecordNotFound,
			status: http.StatusInternalServerError,
			want:   true,
		},
		{
			name:   "generic error with 404 status",
			err:    errors.New("upstream reported 404"),
			status: http.StatusNotFound,
			want:   true,
		},
		{
			name:   "generic error with 500 status",
			err:    errors.New("database failure"),
			status: http.StatusInternalServerError,
			want:   false,
		},
		{
			name:   "generic error with 502 status",
			err:    errors.New("bad gateway"),
			status: http.StatusBadGateway,
			want:   false,
		},
		{
			name:   "nil error with 200 status",
			err:    nil,
			status: http.StatusOK,
			want:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := isNotFoundError(tc.err, tc.status)
			if got != tc.want {
				t.Errorf("isNotFoundError(%v, %d) = %v, want %v", tc.err, tc.status, got, tc.want)
			}
		})
	}
}

// TestEnvironmentHandlers_MalformedBody_ReturnsBadRequest asserts that a
// request body that is not valid JSON is answered with 400, not 500: the
// failure is the client's (truncated and empty bodies alike), and the workspace and connection handlers already
// answer it that way.
func TestEnvironmentHandlers_MalformedBody_ReturnsBadRequest(t *testing.T) {
	bodies := map[string]string{
		"truncated": `{"name": "prod",`,
		"empty":     "",
	}
	const envID = "22222222-2222-2222-2222-222222222222"

	cases := []struct {
		name string
		call func(h *Handler, rec *httptest.ResponseRecorder, p models.Provider, body string)
	}{
		{"save", func(h *Handler, rec *httptest.ResponseRecorder, p models.Provider, body string) {
			req := httptest.NewRequest(http.MethodPost, "/api/environments", strings.NewReader(body))
			h.SaveEnvironment(rec, req, nil, nil, p)
		}},
		{"update", func(h *Handler, rec *httptest.ResponseRecorder, p models.Provider, body string) {
			req := httptest.NewRequest(http.MethodPut, "/api/environments/"+envID, strings.NewReader(body))
			req = mux.SetURLVars(req, map[string]string{"id": envID})
			h.UpdateEnvironmentHandler(rec, req, nil, nil, p)
		}},
	}
	for _, tc := range cases {
		for bodyName, body := range bodies {
			t.Run(tc.name+"/"+bodyName, func(t *testing.T) {
				h := newTestHandler(t, map[string]models.Provider{}, "")
				rec := httptest.NewRecorder()
				tc.call(h, rec, newEnvironmentFailingProvider(errors.New("must not be reached")), body)
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusBadRequest, rec.Body.String())
				}
			})
		}
	}
}

func TestEnvironmentHandlers_NilAndTypedNilProvider(t *testing.T) {
	const testEnvID = "22222222-2222-2222-2222-222222222222"
	var localNil *models.DefaultLocalProvider
	var remoteNil *models.RemoteProvider

	providers := []struct {
		name     string
		provider models.Provider
	}{
		{name: "untyped nil", provider: nil},
		{name: "typed-nil DefaultLocalProvider", provider: localNil},
		{name: "typed-nil RemoteProvider", provider: remoteNil},
	}

	handlers := []struct {
		name string
		make func(t *testing.T) *Handler
	}{
		{name: "initialized handler", make: func(t *testing.T) *Handler { return newTestHandler(t, map[string]models.Provider{}, "") }},
		{name: "nil logger", make: func(*testing.T) *Handler { return &Handler{config: &models.HandlerConfig{}} }},
		{name: "nil handler", make: func(*testing.T) *Handler { return nil }},
	}

	envCalls := []struct {
		name   string
		method string
		body   string
		call   func(h *Handler, w http.ResponseWriter, r *http.Request, p models.Provider)
	}{
		{"GetEnvironments", http.MethodGet, "", func(h *Handler, w http.ResponseWriter, r *http.Request, p models.Provider) {
			h.GetEnvironments(w, r, nil, nil, p)
		}},
		{"GetEnvironmentByID", http.MethodGet, "", func(h *Handler, w http.ResponseWriter, r *http.Request, p models.Provider) {
			h.GetEnvironmentByIDHandler(w, r, nil, nil, p)
		}},
		{"SaveEnvironment", http.MethodPost, `{"name":"prod"}`, func(h *Handler, w http.ResponseWriter, r *http.Request, p models.Provider) {
			h.SaveEnvironment(w, r, nil, nil, p)
		}},
		{"DeleteEnvironment", http.MethodDelete, "", func(h *Handler, w http.ResponseWriter, r *http.Request, p models.Provider) {
			h.DeleteEnvironmentHandler(w, r, nil, nil, p)
		}},
		{"UpdateEnvironment", http.MethodPut, `{"name":"prod"}`, func(h *Handler, w http.ResponseWriter, r *http.Request, p models.Provider) {
			h.UpdateEnvironmentHandler(w, r, nil, nil, p)
		}},
		{"AddConnectionToEnvironment", http.MethodPost, "", func(h *Handler, w http.ResponseWriter, r *http.Request, p models.Provider) {
			h.AddConnectionToEnvironmentHandler(w, r, nil, nil, p)
		}},
		{"RemoveConnectionFromEnvironment", http.MethodDelete, "", func(h *Handler, w http.ResponseWriter, r *http.Request, p models.Provider) {
			h.RemoveConnectionFromEnvironmentHandler(w, r, nil, nil, p)
		}},
		{"GetConnectionsOfEnvironment", http.MethodGet, "", func(h *Handler, w http.ResponseWriter, r *http.Request, p models.Provider) {
			h.GetConnectionsOfEnvironmentHandler(w, r, nil, nil, p)
		}},
	}

	newEnvReq := func(method, body string) *http.Request {
		req := httptest.NewRequest(method, "/api/environments/"+testEnvID+"?orgId="+testEnvID, strings.NewReader(body))
		req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
		return mux.SetURLVars(req, map[string]string{
			"id":            testEnvID,
			"environmentID": testEnvID,
			"connectionID":  testEnvID,
		})
	}

	for _, tc := range envCalls {
		for _, p := range providers {
			for _, hc := range handlers {
				t.Run(tc.name+"/"+p.name+"/"+hc.name, func(t *testing.T) {
					h := hc.make(t)
					rec := httptest.NewRecorder()
					func() {
						defer func() {
							if r := recover(); r != nil {
								t.Fatalf("handler panicked: %v", r)
							}
						}()
						tc.call(h, rec, newEnvReq(tc.method, tc.body), p.provider)
					}()
					if rec.Code != http.StatusInternalServerError {
						t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusInternalServerError, rec.Body.String())
					}
					decoded := decodeErrorBody(t, rec.Body.Bytes())
					if decoded.Code != ErrNilProviderCode {
						t.Fatalf("code = %q, want %q (body=%q)", decoded.Code, ErrNilProviderCode, rec.Body.String())
					}
				})
			}
		}
	}
}

func TestEnvironmentHandlers_TypedNilProviderPrecedence(t *testing.T) {
	var localNil *models.DefaultLocalProvider
	var remoteNil *models.RemoteProvider

	providers := []struct {
		name     string
		provider models.Provider
	}{
		{name: "untyped nil", provider: nil},
		{name: "typed-nil DefaultLocalProvider", provider: localNil},
		{name: "typed-nil RemoteProvider", provider: remoteNil},
	}

	cases := []struct {
		name string
		call func(h *Handler, w http.ResponseWriter, p models.Provider)
	}{
		{
			name: "GetEnvironments without token or orgId",
			call: func(h *Handler, w http.ResponseWriter, p models.Provider) {
				req := httptest.NewRequest(http.MethodGet, "/api/environments", nil)
				h.GetEnvironments(w, req, nil, nil, p)
			},
		},
		{
			name: "GetEnvironmentByID invalid UUID",
			call: func(h *Handler, w http.ResponseWriter, p models.Provider) {
				req := httptest.NewRequest(http.MethodGet, "/api/environments/not-a-uuid", nil)
				req = mux.SetURLVars(req, map[string]string{"id": "not-a-uuid"})
				h.GetEnvironmentByIDHandler(w, req, nil, nil, p)
			},
		},
		{
			name: "SaveEnvironment malformed body",
			call: func(h *Handler, w http.ResponseWriter, p models.Provider) {
				req := httptest.NewRequest(http.MethodPost, "/api/environments", strings.NewReader("{bad"))
				h.SaveEnvironment(w, req, nil, nil, p)
			},
		},
		{
			name: "UpdateEnvironment invalid UUID and malformed body",
			call: func(h *Handler, w http.ResponseWriter, p models.Provider) {
				req := httptest.NewRequest(http.MethodPut, "/api/environments/not-a-uuid", strings.NewReader("{bad"))
				req = mux.SetURLVars(req, map[string]string{"id": "not-a-uuid"})
				h.UpdateEnvironmentHandler(w, req, nil, nil, p)
			},
		},
	}

	for _, p := range providers {
		for _, tc := range cases {
			t.Run(tc.name+"/"+p.name, func(t *testing.T) {
				h := newTestHandler(t, map[string]models.Provider{}, "")
				rec := httptest.NewRecorder()
				tc.call(h, rec, p.provider)
				if rec.Code != http.StatusInternalServerError {
					t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusInternalServerError, rec.Body.String())
				}
				decoded := decodeErrorBody(t, rec.Body.Bytes())
				if decoded.Code != ErrNilProviderCode {
					t.Fatalf("code = %q, want %q (body=%q)", decoded.Code, ErrNilProviderCode, rec.Body.String())
				}
			})
		}
	}
}

func TestEnvironmentHandlers_NilLogger_Safe(t *testing.T) {
	const testEnvID = "22222222-2222-2222-2222-222222222222"
	h := &Handler{config: &models.HandlerConfig{}}
	failingProvider := newEnvironmentFailingProvider(errors.New("provider failure"))

	t.Run("GetEnvironments missing orgId", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/environments", nil)
		req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
		rec := httptest.NewRecorder()
		h.GetEnvironments(rec, req, nil, nil, failingProvider)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
		}
	})

	t.Run("SaveEnvironment invalid JSON", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/environments", strings.NewReader("{bad"))
		rec := httptest.NewRecorder()
		h.SaveEnvironment(rec, req, nil, nil, failingProvider)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
		}
	})

	t.Run("SaveEnvironment provider error", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/environments", strings.NewReader(`{"name":"prod"}`))
		rec := httptest.NewRecorder()
		h.SaveEnvironment(rec, req, nil, nil, failingProvider)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusBadGateway, rec.Body.String())
		}
	})

	t.Run("UpdateEnvironment provider error", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPut, "/api/environments/"+testEnvID, strings.NewReader(`{"name":"prod"}`))
		req = mux.SetURLVars(req, map[string]string{"id": testEnvID})
		rec := httptest.NewRecorder()
		h.UpdateEnvironmentHandler(rec, req, nil, nil, failingProvider)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusBadGateway, rec.Body.String())
		}
	})
}

type environmentSpyProvider struct {
	*models.DefaultLocalProvider
	saveCalls          int
	updateCalls        int
	lastSavedPayload   *environment.EnvironmentPayload
	lastUpdatedPayload *environment.EnvironmentPayload
}

func newEnvironmentSpyProvider() *environmentSpyProvider {
	base := &models.DefaultLocalProvider{}
	base.Initialize()
	return &environmentSpyProvider{DefaultLocalProvider: base}
}

func (m *environmentSpyProvider) SaveEnvironment(_ *http.Request, payload *environment.EnvironmentPayload, _ string, _ bool) ([]byte, error) {
	m.saveCalls++
	cp := *payload
	m.lastSavedPayload = &cp
	return []byte(`{"id":"11111111-1111-1111-1111-111111111111","name":"prod"}`), nil
}

func (m *environmentSpyProvider) UpdateEnvironment(_ *http.Request, payload *environment.EnvironmentPayload, _ string) (*environment.Environment, error) {
	m.updateCalls++
	cp := *payload
	m.lastUpdatedPayload = &cp
	return &environment.Environment{Name: payload.Name}, nil
}

// TestEnvironmentHandlers_PurposeValidation verifies that SaveEnvironment and
// UpdateEnvironmentHandler refuse non-"user" purpose values with HTTP 400 and
// ErrInvalidEnvironmentPurposeCode without calling the provider, while
// accepting "user" and omitted/null purpose (defaulting to "user" on create
// and leaving Purpose nil/unchanged on update).
func TestEnvironmentHandlers_PurposeValidation(t *testing.T) {
	const orgID = "11111111-1111-1111-1111-111111111111"
	const envID = "22222222-2222-2222-2222-222222222222"

	cases := []struct {
		name              string
		body              string
		wantReject        bool
		wantUpdatePurpose bool
	}{
		{
			name:       "administrative purpose rejected",
			body:       `{"name":"prod","organizationId":"` + orgID + `","purpose":"administrative"}`,
			wantReject: true,
		},
		{
			name:       "admin purpose rejected",
			body:       `{"name":"prod","organizationId":"` + orgID + `","purpose":"admin"}`,
			wantReject: true,
		},
		{
			name:       "empty string purpose rejected",
			body:       `{"name":"prod","organizationId":"` + orgID + `","purpose":""}`,
			wantReject: true,
		},
		{
			name:              "user purpose accepted",
			body:              `{"name":"prod","organizationId":"` + orgID + `","purpose":"user"}`,
			wantReject:        false,
			wantUpdatePurpose: true,
		},
		{
			name:       "omitted purpose accepted",
			body:       `{"name":"prod","organizationId":"` + orgID + `"}`,
			wantReject: false,
		},
		{
			name:       "null purpose accepted",
			body:       `{"name":"prod","organizationId":"` + orgID + `","purpose":null}`,
			wantReject: false,
		},
	}

	for _, tc := range cases {
		t.Run("save/"+tc.name, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			provider := newEnvironmentSpyProvider()

			req := httptest.NewRequest(http.MethodPost, "/api/environments", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			h.SaveEnvironment(rec, req, nil, nil, provider)

			if tc.wantReject {
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusBadRequest, rec.Body.String())
				}
				if provider.saveCalls != 0 {
					t.Fatalf("provider.SaveEnvironment called %d times, want 0", provider.saveCalls)
				}
				if decoded := decodeErrorBody(t, rec.Body.Bytes()); decoded.Code != ErrInvalidEnvironmentPurposeCode {
					t.Errorf("code = %q, want %q", decoded.Code, ErrInvalidEnvironmentPurposeCode)
				}
				return
			}

			if rec.Code != http.StatusCreated {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusCreated, rec.Body.String())
			}
			if provider.saveCalls != 1 {
				t.Fatalf("provider.SaveEnvironment called %d times, want 1", provider.saveCalls)
			}
			if provider.lastSavedPayload == nil || provider.lastSavedPayload.Purpose == nil || *provider.lastSavedPayload.Purpose != environment.EnvironmentPayloadPurposeUser {
				t.Fatalf("saved payload Purpose = %v, want %q", provider.lastSavedPayload, environment.EnvironmentPayloadPurposeUser)
			}
		})

		t.Run("update/"+tc.name, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			provider := newEnvironmentSpyProvider()

			req := httptest.NewRequest(http.MethodPut, "/api/environments/"+envID, strings.NewReader(tc.body))
			req = mux.SetURLVars(req, map[string]string{"id": envID})
			rec := httptest.NewRecorder()
			h.UpdateEnvironmentHandler(rec, req, nil, nil, provider)

			if tc.wantReject {
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusBadRequest, rec.Body.String())
				}
				if provider.updateCalls != 0 {
					t.Fatalf("provider.UpdateEnvironment called %d times, want 0", provider.updateCalls)
				}
				if decoded := decodeErrorBody(t, rec.Body.Bytes()); decoded.Code != ErrInvalidEnvironmentPurposeCode {
					t.Errorf("code = %q, want %q", decoded.Code, ErrInvalidEnvironmentPurposeCode)
				}
				return
			}

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusOK, rec.Body.String())
			}
			if provider.updateCalls != 1 {
				t.Fatalf("provider.UpdateEnvironment called %d times, want 1", provider.updateCalls)
			}
			if tc.wantUpdatePurpose {
				if provider.lastUpdatedPayload == nil || provider.lastUpdatedPayload.Purpose == nil || *provider.lastUpdatedPayload.Purpose != environment.EnvironmentPayloadPurposeUser {
					t.Fatalf("updated payload Purpose = %v, want %q", provider.lastUpdatedPayload, environment.EnvironmentPayloadPurposeUser)
				}
			} else if provider.lastUpdatedPayload == nil || provider.lastUpdatedPayload.Purpose != nil {
				t.Fatalf("updated payload Purpose = %v, want nil when omitted/null", provider.lastUpdatedPayload.Purpose)
			}
		})
	}
}
