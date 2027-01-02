package models

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/gofrs/uuid"
)

// TestSaveMesheryPattern_SendsPatternDataWrapperKey verifies that
// SaveMesheryPattern serializes the upsert body with the "patternData"
// wrapper key that Meshery Cloud's MesheryPatternRequestBody.PatternData
// JSON tag requires. A regression to "patternFile" or "pattern_data" at
// the wrapper would cause Cloud to decode PatternData as nil and return
// 400 "invalid request", which the server translates to the user-visible
// "Bad request. The design might be corrupt" on the save path.
func TestSaveMesheryPattern_SendsPatternDataWrapperKey(t *testing.T) {
	// Errors encountered inside the httptest handler goroutine are
	// recorded onto these atomics and asserted after SaveMesheryPattern
	// returns — calling t.Fatalf from a goroutine other than the test's
	// would crash the test runner with "testing: Fatal called from
	// goroutine".
	var (
		capturedBody []byte
		handlerErr   atomic.Value // stored as error
	)
	setErr := func(err error) { handlerErr.Store(&err) }

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/patterns" {
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			setErr(err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		capturedBody = body

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`[]`))
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)
	provider.Capabilities = Capabilities{{Feature: PersistMesheryPatterns, Endpoint: "/patterns"}}

	id, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate pattern id: %v", err)
	}
	pattern := &MesheryPattern{
		ID:          &id,
		Name:        "Untitled Design",
		PatternFile: "name: Untitled Design\n",
	}

	if _, err := provider.SaveMesheryPattern("token", pattern); err != nil {
		t.Fatalf("expected save to succeed, got error: %v", err)
	}

	if recorded := handlerErr.Load(); recorded != nil {
		if e, ok := recorded.(*error); ok && e != nil && *e != nil {
			t.Fatalf("test server handler recorded an error: %v", *e)
		}
	}

	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(capturedBody, &envelope); err != nil {
		t.Fatalf("expected JSON envelope, got %v\nbody: %s", err, string(capturedBody))
	}

	if _, ok := envelope["patternData"]; !ok {
		t.Errorf("expected request body to carry wrapper key %q (Cloud's MesheryPatternRequestBody.PatternData JSON tag), got keys: %v\nbody: %s", "patternData", keysOf(envelope), string(capturedBody))
	}
	if _, ok := envelope["patternFile"]; ok {
		t.Errorf("unexpected wrapper key %q in request body — that's the legacy drift Cloud no longer accepts\nbody: %s", "patternFile", string(capturedBody))
	}
	if _, ok := envelope["pattern_data"]; ok {
		t.Errorf("unexpected snake_case wrapper key %q in request body — Cloud's tag is camelCase\nbody: %s", "pattern_data", string(capturedBody))
	}

	// Also verify that the inner pattern still carries its own "patternFile"
	// content field (distinct from the wrapper): this is the persisted
	// design yaml. Cloud's models.MesheryPattern.PatternFile JSON tag is
	// "patternFile", so the inner field tag must stay camelCase too.
	inner, ok := envelope["patternData"]
	if !ok {
		return // first assertion already failed
	}
	var innerFields map[string]json.RawMessage
	if err := json.Unmarshal(inner, &innerFields); err != nil {
		t.Fatalf("expected inner pattern_data object, got %v\nraw: %s", err, string(inner))
	}
	if _, ok := innerFields["patternFile"]; !ok {
		t.Errorf("expected inner %q camelCase tag on the pattern content field, got keys: %v", "patternFile", keysOf(innerFields))
	}
	if _, ok := innerFields["pattern_file"]; ok {
		t.Errorf("unexpected snake_case inner key %q — that's the drift; Cloud's tag is camelCase", "pattern_file")
	}
}

func keysOf(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// visibilityCaptureServer is a fake remote provider for the save-visibility
// tests: it records the JSON body of the save POST and answers the
// single-object GET (used to preserve an existing object's visibility when
// a save omits it) from existingVisibility / existingStatus.
type visibilityCaptureServer struct {
	provider           *RemoteProvider
	capturedBody       []byte
	existingVisibility string
	existingStatus     int
}

func newVisibilityCaptureServer(t *testing.T, path string, feature Feature) *visibilityCaptureServer {
	t.Helper()
	cs := &visibilityCaptureServer{existingStatus: http.StatusNotFound}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == path:
			body, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			cs.capturedBody = body
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodGet:
			if cs.existingStatus != http.StatusOK {
				w.WriteHeader(cs.existingStatus)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"visibility":"` + cs.existingVisibility + `"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	cs.provider = newTestRemoteProvider(t, server.URL)
	cs.provider.Capabilities = Capabilities{{Feature: feature, Endpoint: path}}
	return cs
}

// savedVisibility extracts envelope[wrapperKey]["visibility"] from the
// captured save body.
func (cs *visibilityCaptureServer) savedVisibility(t *testing.T, wrapperKey string) string {
	t.Helper()
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(cs.capturedBody, &envelope); err != nil {
		t.Fatalf("expected JSON envelope, got %v\nbody: %s", err, string(cs.capturedBody))
	}
	inner, ok := envelope[wrapperKey]
	if !ok {
		t.Fatalf("expected wrapper key %q in request body, got keys: %v\nbody: %s", wrapperKey, keysOf(envelope), string(cs.capturedBody))
	}
	var innerFields map[string]json.RawMessage
	if err := json.Unmarshal(inner, &innerFields); err != nil {
		t.Fatalf("expected inner object under %q, got %v\nraw: %s", wrapperKey, err, string(inner))
	}
	raw, ok := innerFields["visibility"]
	if !ok {
		t.Fatalf("expected inner %q field in request body, got keys: %v\nbody: %s", "visibility", keysOf(innerFields), string(cs.capturedBody))
	}
	var visibility string
	if err := json.Unmarshal(raw, &visibility); err != nil {
		t.Fatalf("expected visibility to be a string, got %v\nraw: %s", err, string(raw))
	}
	return visibility
}

func mustVisibilityUUID(t *testing.T) uuid.UUID {
	t.Helper()
	id, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate id: %v", err)
	}
	return id
}

// TestSaveMesheryPattern_DefaultsEmptyVisibilityToPrivate pins the remote
// save path: a design saved without an explicit visibility must reach the
// provider as "private", never as "". The local persister already defaults
// "" to Private on insert; the remote path had no equivalent, so designs
// created "private" from clients that do not send the field (the designer
// sends only id, name and design file) were stored with an empty
// visibility and were readable by every organization member. The ID is
// client-minted and unknown to the provider (GET 404), which must also
// default to private.
func TestSaveMesheryPattern_DefaultsEmptyVisibilityToPrivate(t *testing.T) {
	cs := newVisibilityCaptureServer(t, "/patterns", PersistMesheryPatterns)
	id := mustVisibilityUUID(t)
	pattern := &MesheryPattern{ID: &id, Name: "Untitled Design", PatternFile: "name: Untitled Design\n"}
	if _, err := cs.provider.SaveMesheryPattern("token", pattern); err != nil {
		t.Fatalf("expected save to succeed, got error: %v", err)
	}
	if got := cs.savedVisibility(t, "patternData"); got != Private {
		t.Errorf("expected empty visibility to default to %q before reaching the provider, got %q", Private, got)
	}
}

// TestSaveMesheryPattern_WhitespaceVisibilityTreatedAsOmitted pins the
// blank-value case: a whitespace-only visibility is not an explicit
// value, and a stored whitespace-only visibility self-heals to Private
// instead of being preserved as an unrecognized, organization-readable
// value.
func TestSaveMesheryPattern_WhitespaceVisibilityTreatedAsOmitted(t *testing.T) {
	cs := newVisibilityCaptureServer(t, "/patterns", PersistMesheryPatterns)
	cs.existingStatus = http.StatusOK
	cs.existingVisibility = " "
	id := mustVisibilityUUID(t)
	pattern := &MesheryPattern{ID: &id, Name: "Design", PatternFile: "name: Design\n", Visibility: " "}
	if _, err := cs.provider.SaveMesheryPattern("token", pattern); err != nil {
		t.Fatalf("expected save to succeed, got error: %v", err)
	}
	if got := cs.savedVisibility(t, "patternData"); got != Private {
		t.Errorf("expected whitespace visibility to resolve to %q, got %q", Private, got)
	}
}

// TestSaveMesheryPattern_PreservesStoredVisibilityOnUpdate pins the update
// side: re-saving an existing public design from a client that omits
// visibility (the designer) must keep it public, not silently un-share it
// by defaulting to private, and must never send "" (which the provider
// stores as organization-readable, silently publishing a private design).
func TestSaveMesheryPattern_PreservesStoredVisibilityOnUpdate(t *testing.T) {
	for _, stored := range []string{Public, Private} {
		t.Run(stored, func(t *testing.T) {
			cs := newVisibilityCaptureServer(t, "/patterns", PersistMesheryPatterns)
			cs.existingStatus = http.StatusOK
			cs.existingVisibility = stored
			id := mustVisibilityUUID(t)
			pattern := &MesheryPattern{ID: &id, Name: "Design", PatternFile: "name: Design\n"}
			if _, err := cs.provider.SaveMesheryPattern("token", pattern); err != nil {
				t.Fatalf("expected save to succeed, got error: %v", err)
			}
			if got := cs.savedVisibility(t, "patternData"); got != stored {
				t.Errorf("expected stored visibility %q to be preserved, got %q", stored, got)
			}
		})
	}
}

// TestSaveMesheryPattern_ExplicitVisibilityWins pins that an explicitly
// supplied visibility is honored as sent (canonicalized for known values),
// even when it differs from the stored one.
func TestSaveMesheryPattern_ExplicitVisibilityWins(t *testing.T) {
	cs := newVisibilityCaptureServer(t, "/patterns", PersistMesheryPatterns)
	cs.existingStatus = http.StatusOK
	cs.existingVisibility = Private
	id := mustVisibilityUUID(t)
	pattern := &MesheryPattern{ID: &id, Name: "Public Design", PatternFile: "name: Public Design\n", Visibility: Public}
	if _, err := cs.provider.SaveMesheryPattern("token", pattern); err != nil {
		t.Fatalf("expected save to succeed, got error: %v", err)
	}
	if got := cs.savedVisibility(t, "patternData"); got != Public {
		t.Errorf("expected explicit visibility %q to be preserved, got %q", Public, got)
	}
}

// TestSaveMesheryPattern_VisibilityLookupFailureDefaultsPrivate pins the
// failure mode: if the stored visibility cannot be read, the save still
// proceeds (the user's work is not held hostage to a lookup) but defaults
// to private, the safe direction, instead of sending "".
func TestSaveMesheryPattern_VisibilityLookupFailureDefaultsPrivate(t *testing.T) {
	cs := newVisibilityCaptureServer(t, "/patterns", PersistMesheryPatterns)
	cs.existingStatus = http.StatusInternalServerError
	id := mustVisibilityUUID(t)
	pattern := &MesheryPattern{ID: &id, Name: "Design", PatternFile: "name: Design\n"}
	if _, err := cs.provider.SaveMesheryPattern("token", pattern); err != nil {
		t.Fatalf("expected save to succeed despite lookup failure, got error: %v", err)
	}
	if got := cs.savedVisibility(t, "patternData"); got != Private {
		t.Errorf("expected lookup failure to default to %q, got %q", Private, got)
	}
}

// TestSaveMesheryFilter_DefaultsEmptyVisibilityToPrivate is the filter side
// of TestSaveMesheryPattern_DefaultsEmptyVisibilityToPrivate.
func TestSaveMesheryFilter_DefaultsEmptyVisibilityToPrivate(t *testing.T) {
	cs := newVisibilityCaptureServer(t, "/filter", PersistMesheryFilters)
	filter := &MesheryFilter{Name: "rate-limit", FilterFile: []byte("wasm-bytes")}
	if _, err := cs.provider.SaveMesheryFilter("token", filter); err != nil {
		t.Fatalf("expected save to succeed, got error: %v", err)
	}
	if got := cs.savedVisibility(t, "filterData"); got != Private {
		t.Errorf("expected empty visibility to default to %q before reaching the provider, got %q", Private, got)
	}
}

// TestSaveMesheryFilter_PreservesStoredVisibilityOnUpdate is the filter
// side of TestSaveMesheryPattern_PreservesStoredVisibilityOnUpdate.
func TestSaveMesheryFilter_PreservesStoredVisibilityOnUpdate(t *testing.T) {
	cs := newVisibilityCaptureServer(t, "/filter", PersistMesheryFilters)
	cs.existingStatus = http.StatusOK
	cs.existingVisibility = Public
	id := mustVisibilityUUID(t)
	filter := &MesheryFilter{ID: &id, Name: "rate-limit", FilterFile: []byte("wasm-bytes")}
	if _, err := cs.provider.SaveMesheryFilter("token", filter); err != nil {
		t.Fatalf("expected save to succeed, got error: %v", err)
	}
	if got := cs.savedVisibility(t, "filterData"); got != Public {
		t.Errorf("expected stored visibility %q to be preserved, got %q", Public, got)
	}
}

// TestSaveMesheryFilter_PreservesExplicitPublicVisibility pins that an
// explicitly public filter still reaches the provider as "public".
func TestSaveMesheryFilter_PreservesExplicitPublicVisibility(t *testing.T) {
	cs := newVisibilityCaptureServer(t, "/filter", PersistMesheryFilters)
	filter := &MesheryFilter{Name: "Public Filter", FilterFile: []byte("wasm-bytes"), Visibility: Public}
	if _, err := cs.provider.SaveMesheryFilter("token", filter); err != nil {
		t.Fatalf("expected save to succeed, got error: %v", err)
	}
	if got := cs.savedVisibility(t, "filterData"); got != Public {
		t.Errorf("expected explicit visibility %q to be preserved, got %q", Public, got)
	}
}

// TestNormalizeVisibility pins canonicalization of known values and
// pass-through of provider-extensible unknown values.
func TestNormalizeVisibility(t *testing.T) {
	for in, want := range map[string]string{
		"private":   Private,
		"Private":   Private,
		" PUBLIC ":  Public,
		"Published": Published,
		"org-only":  "org-only",
		"":          "",
		" ":         " ",
	} {
		if got := normalizeVisibility(in); got != want {
			t.Errorf("normalizeVisibility(%q) = %q, want %q", in, got, want)
		}
	}
}
