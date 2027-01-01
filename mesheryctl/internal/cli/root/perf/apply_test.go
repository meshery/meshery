package perf

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	perfprofile "github.com/meshery/schemas/models/v1beta3/performance_profile"
	"github.com/spf13/viper"
)

func clearPerfFlags(t *testing.T) {
	t.Helper()
	globals := []*string{
		&profileName,
		&testURL,
		&testName,
		&testMesh,
		&qps,
		&concurrentRequests,
		&testDuration,
		&loadGenerator,
		&loadTestBody,
		&filePath,
	}
	saved := make([]string, len(globals))
	for i, g := range globals {
		saved[i] = *g
		*g = ""
	}
	t.Cleanup(func() {
		for i, g := range globals {
			*g = saved[i]
		}
	})
}

// TestPerformanceTestParams_FallbackWith verifies that unset fields are populated from fallback,
// while already populated fields remain intact.
func TestPerformanceTestParams_FallbackWith(t *testing.T) {
	primary := PerformanceTestParams{
		Name: "primary-name",
		URL:  "https://primary.example.com",
		QPS:  "100",
	}

	fallback := PerformanceTestParams{
		Name:               "fallback-name",
		URL:                "https://fallback.example.com",
		Mesh:               "istio",
		QPS:                "50",
		ConcurrentRequests: "10",
		Duration:           "45s",
		LoadGenerator:      "fortio",
		Body:               "payload",
	}

	primary.FallbackWith(fallback)

	if primary.Name != "primary-name" {
		t.Errorf("expected Name to remain 'primary-name', got %q", primary.Name)
	}
	if primary.URL != "https://primary.example.com" {
		t.Errorf("expected URL to remain 'https://primary.example.com', got %q", primary.URL)
	}
	if primary.QPS != "100" {
		t.Errorf("expected QPS to remain '100', got %q", primary.QPS)
	}
	if primary.Mesh != "istio" {
		t.Errorf("expected Mesh to fallback to 'istio', got %q", primary.Mesh)
	}
	if primary.ConcurrentRequests != "10" {
		t.Errorf("expected ConcurrentRequests to fallback to '10', got %q", primary.ConcurrentRequests)
	}
	if primary.Duration != "45s" {
		t.Errorf("expected Duration to fallback to '45s', got %q", primary.Duration)
	}
	if primary.LoadGenerator != "fortio" {
		t.Errorf("expected LoadGenerator to fallback to 'fortio', got %q", primary.LoadGenerator)
	}
	if primary.Body != "payload" {
		t.Errorf("expected Body to fallback to 'payload', got %q", primary.Body)
	}
}

// TestPerformanceTestParams_Validate tests validation rules for URL, duration, QPS, concurrency, and test body.
func TestPerformanceTestParams_Validate(t *testing.T) {
	// Valid params pass validation
	valid := PerformanceTestParams{
		URL:                "https://valid.example.com",
		Duration:           "30s",
		QPS:                "10",
		ConcurrentRequests: "2",
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("expected valid params to pass validation, got: %v", err)
	}

	// Valid whole-second millisecond duration passes validation
	validMillis := PerformanceTestParams{
		URL:      "https://valid.example.com",
		Duration: "2000ms",
	}
	if err := validMillis.Validate(); err != nil {
		t.Fatalf("expected whole-second duration '2000ms' to pass validation, got: %v", err)
	}

	// Missing URL
	noURL := PerformanceTestParams{URL: ""}
	err := noURL.Validate()
	if err == nil || meshkiterrors.GetCode(err) != ErrNoTestURLCode {
		t.Errorf("expected ErrNoTestURLCode, got %v", err)
	}

	// Invalid URL
	invalidURL := PerformanceTestParams{URL: "invalid-url"}
	err = invalidURL.Validate()
	if err == nil || meshkiterrors.GetCode(err) != ErrNotValidURLCode {
		t.Errorf("expected ErrNotValidURLCode, got %v", err)
	}

	// Invalid Duration (non-parseable string)
	invalidDuration := PerformanceTestParams{
		URL:      "https://valid.example.com",
		Duration: "abc",
	}
	if err = invalidDuration.Validate(); err == nil {
		t.Error("expected invalid duration 'abc' to fail validation, got nil")
	}

	// Invalid Duration (sub-second duration rejected by splitTestDuration)
	subSecondDuration := PerformanceTestParams{
		URL:      "https://valid.example.com",
		Duration: "500ms",
	}
	if err = subSecondDuration.Validate(); err == nil {
		t.Error("expected sub-second duration '500ms' to fail validation, got nil")
	}

	// Invalid QPS
	invalidQPS := PerformanceTestParams{
		URL: "https://valid.example.com",
		QPS: "not-an-int",
	}
	err = invalidQPS.Validate()
	if err == nil || meshkiterrors.GetCode(err) != ErrConvertQPSCode {
		t.Errorf("expected ErrConvertQPSCode, got %v", err)
	}

	// Invalid ConcurrentRequests
	invalidConcurrency := PerformanceTestParams{
		URL:                "https://valid.example.com",
		ConcurrentRequests: "invalid-concurrency",
	}
	err = invalidConcurrency.Validate()
	if err == nil || meshkiterrors.GetCode(err) != ErrConvertConcurrentRequestCode {
		t.Errorf("expected ErrConvertConcurrentRequestCode, got %v", err)
	}

	// Negative QPS and ConcurrentRequests
	for _, tc := range []struct {
		params PerformanceTestParams
		code   string
	}{
		{PerformanceTestParams{URL: "https://valid.example.com", QPS: "-5"}, ErrConvertQPSCode},
		{PerformanceTestParams{URL: "https://valid.example.com", ConcurrentRequests: "-3"}, ErrConvertConcurrentRequestCode},
	} {
		if err := tc.params.Validate(); err == nil || meshkiterrors.GetCode(err) != tc.code {
			t.Errorf("expected %s for %+v, got %v", tc.code, tc.params, err)
		}
	}
	zero := PerformanceTestParams{URL: "https://valid.example.com", QPS: "0", ConcurrentRequests: "0"}
	if err := zero.Validate(); err != nil {
		t.Errorf("expected QPS 0 and ConcurrentRequests 0 to be valid, got %v", err)
	}

	// Body pointing to existing file on disk
	tempDir := t.TempDir()
	bodyFilePath := filepath.Join(tempDir, "request-body.json")
	expectedContent := `{"test":"content"}`
	if err := os.WriteFile(bodyFilePath, []byte(expectedContent), 0644); err != nil {
		t.Fatalf("failed to write body file: %v", err)
	}
	bodyFileParams := PerformanceTestParams{
		URL:  "https://valid.example.com",
		Body: bodyFilePath,
	}
	if err := bodyFileParams.Validate(); err != nil {
		t.Fatalf("unexpected validation error: %v", err)
	}
	if bodyFileParams.Body != expectedContent {
		t.Errorf("expected body to be loaded from file, got %q", bodyFileParams.Body)
	}

	// Body as string payload (not a file)
	rawBodyParams := PerformanceTestParams{
		URL:  "https://valid.example.com",
		Body: `{"raw":"json"}`,
	}
	if err := rawBodyParams.Validate(); err != nil {
		t.Fatalf("unexpected validation error: %v", err)
	}
	if rawBodyParams.Body != `{"raw":"json"}` {
		t.Errorf("expected raw string body to be preserved, got %q", rawBodyParams.Body)
	}
}

// TestParseSMPConfigFile verifies SMP configuration file loading and error handling.
func TestParseSMPConfigFile(t *testing.T) {
	// Nonexistent file
	_, err := parseSMPConfigFile("nonexistent.yaml")
	if err == nil || meshkiterrors.GetCode(err) != ErrReadFilepathCode {
		t.Errorf("expected ErrReadFilepathCode for missing file, got %v", err)
	}

	tempDir := t.TempDir()

	// Invalid YAML
	badYamlPath := filepath.Join(tempDir, "bad.yaml")
	if err := os.WriteFile(badYamlPath, []byte("test: [invalid: yaml"), 0644); err != nil {
		t.Fatalf("failed to write file: %v", err)
	}
	_, err = parseSMPConfigFile(badYamlPath)
	if err == nil || meshkiterrors.GetCode(err) != ErrFailUnmarshalFileCode {
		t.Errorf("expected ErrFailUnmarshalFileCode for bad YAML, got %v", err)
	}

	// Empty config with no clients
	emptyClientsPath := filepath.Join(tempDir, "empty-clients.yaml")
	if err := os.WriteFile(emptyClientsPath, []byte("mesh: istio\ntest:\n  name: test\n"), 0644); err != nil {
		t.Fatalf("failed to write file: %v", err)
	}
	_, err = parseSMPConfigFile(emptyClientsPath)
	if err == nil || meshkiterrors.GetCode(err) != ErrInvalidTestConfigFileCode {
		t.Errorf("expected ErrInvalidTestConfigFileCode for empty clients, got %v", err)
	}

	// Valid SMP file
	validPath := filepath.Join(tempDir, "valid-smp.yaml")
	validYAML := `
mesh: linkerd
test:
  name: smp-test
  duration: 2m
  clients:
    - endpointUrls:
        - https://smp.example.com
      rps: 300
      connections: 15
      loadGenerator: fortio
      body: "sample-body"
`
	if err := os.WriteFile(validPath, []byte(validYAML), 0644); err != nil {
		t.Fatalf("failed to write valid SMP file: %v", err)
	}
	params, err := parseSMPConfigFile(validPath)
	if err != nil {
		t.Fatalf("unexpected error parsing valid SMP file: %v", err)
	}
	if params.Name != "smp-test" {
		t.Errorf("expected Name 'smp-test', got %q", params.Name)
	}
	if params.URL != "https://smp.example.com" {
		t.Errorf("expected URL 'https://smp.example.com', got %q", params.URL)
	}
	if params.Mesh != "linkerd" {
		t.Errorf("expected Mesh 'linkerd', got %q", params.Mesh)
	}
	if params.QPS != "300" {
		t.Errorf("expected QPS '300', got %q", params.QPS)
	}
	if params.ConcurrentRequests != "15" {
		t.Errorf("expected ConcurrentRequests '15', got %q", params.ConcurrentRequests)
	}
	if params.Duration != "2m" {
		t.Errorf("expected Duration '2m', got %q", params.Duration)
	}
	if params.LoadGenerator != "fortio" {
		t.Errorf("expected LoadGenerator 'fortio', got %q", params.LoadGenerator)
	}
	if params.Body != "sample-body" {
		t.Errorf("expected Body 'sample-body', got %q", params.Body)
	}

	// Omitted rps and connections stay empty so profile/default fallback applies
	omittedPath := filepath.Join(tempDir, "omitted-rps-connections.yaml")
	omittedYAML := `
test:
  name: omitted-test
  clients:
    - endpointUrls:
        - https://smp.example.com
`
	if err := os.WriteFile(omittedPath, []byte(omittedYAML), 0o600); err != nil {
		t.Fatalf("failed to write omitted SMP file: %v", err)
	}
	omittedParams, err := parseSMPConfigFile(omittedPath)
	if err != nil {
		t.Fatalf("unexpected error parsing omitted SMP file: %v", err)
	}
	if omittedParams.QPS != "" {
		t.Errorf("expected omitted rps to leave QPS empty, got %q", omittedParams.QPS)
	}
	if omittedParams.ConcurrentRequests != "" {
		t.Errorf("expected omitted connections to leave ConcurrentRequests empty, got %q", omittedParams.ConcurrentRequests)
	}

	// Explicit zero values are preserved as "0"
	zeroPath := filepath.Join(tempDir, "zero-rps-connections.yaml")
	zeroYAML := `
test:
  name: zero-test
  clients:
    - endpointUrls:
        - https://smp.example.com
      rps: 0
      connections: 0
`
	if err := os.WriteFile(zeroPath, []byte(zeroYAML), 0o600); err != nil {
		t.Fatalf("failed to write zero SMP file: %v", err)
	}
	zeroParams, err := parseSMPConfigFile(zeroPath)
	if err != nil {
		t.Fatalf("unexpected error parsing zero SMP file: %v", err)
	}
	if zeroParams.QPS != "0" {
		t.Errorf("expected explicit rps: 0 to yield QPS '0', got %q", zeroParams.QPS)
	}
	if zeroParams.ConcurrentRequests != "0" {
		t.Errorf("expected explicit connections: 0 to yield ConcurrentRequests '0', got %q", zeroParams.ConcurrentRequests)
	}
}

// TestExtractProfileParams verifies mapping from PerformanceProfile into PerformanceTestParams.
func TestExtractProfileParams(t *testing.T) {
	profile := perfprofile.PerformanceProfile{
		Name:              "my-profile",
		Endpoints:         []string{"https://profile.example.com"},
		LoadGenerators:    []string{"wrk2"},
		ConcurrentRequest: 8,
		QPS:               75,
		Duration:          "15s",
		ServiceMesh:       "osm",
		RequestBody:       `{"profile":true}`,
	}

	params := extractProfileParams(profile)

	if params.URL != "https://profile.example.com" {
		t.Errorf("expected URL 'https://profile.example.com', got %q", params.URL)
	}
	if params.LoadGenerator != "wrk2" {
		t.Errorf("expected LoadGenerator 'wrk2', got %q", params.LoadGenerator)
	}
	if params.ConcurrentRequests != "8" {
		t.Errorf("expected ConcurrentRequests '8', got %q", params.ConcurrentRequests)
	}
	if params.QPS != "75" {
		t.Errorf("expected QPS '75', got %q", params.QPS)
	}
	if params.Duration != "15s" {
		t.Errorf("expected Duration '15s', got %q", params.Duration)
	}
	if params.Mesh != "osm" {
		t.Errorf("expected Mesh 'osm', got %q", params.Mesh)
	}
	if params.Body != `{"profile":true}` {
		t.Errorf("expected Body '{\"profile\":true}', got %q", params.Body)
	}
}

// TestResolvePerformanceParams_Precedence verifies the strict precedence: Flags > File > Profile > Defaults.
func TestResolvePerformanceParams_Precedence(t *testing.T) {
	clearPerfFlags(t)

	tempDir := t.TempDir()
	smpFile := filepath.Join(tempDir, "smp.yaml")
	smpContent := `
mesh: istio
test:
  name: file-name
  duration: 1m
  clients:
    - endpointUrls:
        - https://file.example.com
      rps: 200
      connections: 5
      loadGenerator: fortio
      body: "file-body"
`
	if err := os.WriteFile(smpFile, []byte(smpContent), 0644); err != nil {
		t.Fatalf("failed to write smp file: %v", err)
	}

	profile := perfprofile.PerformanceProfile{
		Name:              "profile-name",
		Endpoints:         []string{"https://profile.example.com"},
		LoadGenerators:    []string{"wrk2"},
		ConcurrentRequest: 2,
		QPS:               100,
		Duration:          "30s",
		ServiceMesh:       "linkerd",
		RequestBody:       "profile-body",
	}

	// Flag overrides URL and QPS
	flags := PerformanceTestParams{
		URL: "https://flag.example.com",
		QPS: "500",
	}

	resolved, err := resolvePerformanceParams(flags, smpFile, &profile, true)
	if err != nil {
		t.Fatalf("unexpected error resolving params: %v", err)
	}

	// Flags win over File and Profile
	if resolved.URL != "https://flag.example.com" {
		t.Errorf("expected URL from flag, got %q", resolved.URL)
	}
	if resolved.QPS != "500" {
		t.Errorf("expected QPS from flag, got %q", resolved.QPS)
	}

	// File wins over Profile when flag is unset
	if resolved.Name != "file-name" {
		t.Errorf("expected Name from file, got %q", resolved.Name)
	}
	if resolved.Mesh != "istio" {
		t.Errorf("expected Mesh from file, got %q", resolved.Mesh)
	}
	if resolved.Duration != "1m" {
		t.Errorf("expected Duration from file, got %q", resolved.Duration)
	}
	if resolved.ConcurrentRequests != "5" {
		t.Errorf("expected ConcurrentRequests from file, got %q", resolved.ConcurrentRequests)
	}
	if resolved.Body != "file-body" {
		t.Errorf("expected Body from file, got %q", resolved.Body)
	}
}

// TestResolvePerformanceParams_ProfileFallback verifies fallback to profile when no file is provided.
func TestResolvePerformanceParams_ProfileFallback(t *testing.T) {
	clearPerfFlags(t)

	profile := perfprofile.PerformanceProfile{
		Name:              "profile-target",
		Endpoints:         []string{"https://profile.example.com"},
		LoadGenerators:    []string{"wrk2"},
		ConcurrentRequest: 4,
		QPS:               80,
		Duration:          "45s",
		ServiceMesh:       "consul",
		RequestBody:       "profile-payload",
	}

	flags := PerformanceTestParams{
		Name: "custom-test-name",
	}

	resolved, err := resolvePerformanceParams(flags, "", &profile, true)
	if err != nil {
		t.Fatalf("unexpected error resolving profile params: %v", err)
	}

	if resolved.Name != "custom-test-name" {
		t.Errorf("expected Name from flags, got %q", resolved.Name)
	}
	if resolved.URL != "https://profile.example.com" {
		t.Errorf("expected URL from profile, got %q", resolved.URL)
	}
	if resolved.LoadGenerator != "wrk2" {
		t.Errorf("expected LoadGenerator from profile, got %q", resolved.LoadGenerator)
	}
	if resolved.ConcurrentRequests != "4" {
		t.Errorf("expected ConcurrentRequests from profile, got %q", resolved.ConcurrentRequests)
	}
	if resolved.QPS != "80" {
		t.Errorf("expected QPS from profile, got %q", resolved.QPS)
	}
	if resolved.Duration != "45s" {
		t.Errorf("expected Duration from profile, got %q", resolved.Duration)
	}
	if resolved.Mesh != "consul" {
		t.Errorf("expected Mesh from profile, got %q", resolved.Mesh)
	}
	if resolved.Body != "profile-payload" {
		t.Errorf("expected Body from profile, got %q", resolved.Body)
	}
}

// TestResolvePerformanceParams_SMPFileFallsBackToProfile verifies that when an SMP file omits
// optional parameters (such as duration, mesh, loadGenerator, endpointUrls, or body), unresolved
// fields fall back to the existing performance profile while fields set in the SMP file still win.
func TestResolvePerformanceParams_SMPFileFallsBackToProfile(t *testing.T) {
	clearPerfFlags(t)

	tempDir := t.TempDir()
	smpFile := filepath.Join(tempDir, "partial-smp.yaml")
	smpContent := `
test:
  name: partial-smp-test
  clients:
    - rps: 150
      connections: 6
`
	if err := os.WriteFile(smpFile, []byte(smpContent), 0o600); err != nil {
		t.Fatalf("failed to write partial smp file: %v", err)
	}

	profile := perfprofile.PerformanceProfile{
		Name:              "existing-profile",
		Endpoints:         []string{"https://profile.example.com"},
		LoadGenerators:    []string{"wrk2"},
		ConcurrentRequest: 2,
		QPS:               50,
		Duration:          "45s",
		ServiceMesh:       "linkerd",
		RequestBody:       "profile-body",
	}

	resolved, err := resolvePerformanceParams(PerformanceTestParams{}, smpFile, &profile, false)
	if err != nil {
		t.Fatalf("unexpected error resolving partial SMP file with profile: %v", err)
	}

	if resolved.Name != "partial-smp-test" {
		t.Errorf("expected Name from SMP file, got %q", resolved.Name)
	}
	if resolved.QPS != "150" {
		t.Errorf("expected QPS from SMP file, got %q", resolved.QPS)
	}
	if resolved.ConcurrentRequests != "6" {
		t.Errorf("expected ConcurrentRequests from SMP file, got %q", resolved.ConcurrentRequests)
	}
	if resolved.URL != "https://profile.example.com" {
		t.Errorf("expected URL to fall back to profile, got %q", resolved.URL)
	}
	if resolved.Duration != "45s" {
		t.Errorf("expected Duration to fall back to profile, got %q", resolved.Duration)
	}
	if resolved.Mesh != "linkerd" {
		t.Errorf("expected Mesh to fall back to profile, got %q", resolved.Mesh)
	}
	if resolved.LoadGenerator != "wrk2" {
		t.Errorf("expected LoadGenerator to fall back to profile, got %q", resolved.LoadGenerator)
	}
	if resolved.Body != "profile-body" {
		t.Errorf("expected Body to fall back to profile, got %q", resolved.Body)
	}
}

// TestResolvePerformanceParams_SMPOmittedVsExplicitZero verifies that omitted rps and
// connections in an SMP file fall back to the profile while explicit zeros override it.
func TestResolvePerformanceParams_SMPOmittedVsExplicitZero(t *testing.T) {
	clearPerfFlags(t)

	tempDir := t.TempDir()
	profile := perfprofile.PerformanceProfile{
		Name:              "existing-profile",
		Endpoints:         []string{"https://profile.example.com"},
		LoadGenerators:    []string{"fortio"},
		ConcurrentRequest: 2,
		QPS:               50,
		Duration:          "30s",
	}

	omittedFile := filepath.Join(tempDir, "omitted.yaml")
	omittedYAML := `
test:
  name: omitted-fallback
  clients:
    - endpointUrls:
        - https://file.example.com
`
	if err := os.WriteFile(omittedFile, []byte(omittedYAML), 0o600); err != nil {
		t.Fatalf("failed to write omitted smp file: %v", err)
	}

	resolved, err := resolvePerformanceParams(PerformanceTestParams{}, omittedFile, &profile, false)
	if err != nil {
		t.Fatalf("unexpected error resolving omitted SMP file: %v", err)
	}
	if resolved.QPS != "50" {
		t.Errorf("expected QPS to fall back to profile '50', got %q", resolved.QPS)
	}
	if resolved.ConcurrentRequests != "2" {
		t.Errorf("expected ConcurrentRequests to fall back to profile '2', got %q", resolved.ConcurrentRequests)
	}

	zeroFile := filepath.Join(tempDir, "explicit-zero.yaml")
	zeroYAML := `
test:
  name: explicit-zero-override
  clients:
    - endpointUrls:
        - https://file.example.com
      rps: 0
      connections: 0
`
	if err := os.WriteFile(zeroFile, []byte(zeroYAML), 0o600); err != nil {
		t.Fatalf("failed to write explicit-zero smp file: %v", err)
	}

	resolvedZero, err := resolvePerformanceParams(PerformanceTestParams{}, zeroFile, &profile, false)
	if err != nil {
		t.Fatalf("unexpected error resolving explicit-zero SMP file: %v", err)
	}
	if resolvedZero.QPS != "0" {
		t.Errorf("expected explicit rps: 0 to override profile QPS, got %q", resolvedZero.QPS)
	}
	if resolvedZero.ConcurrentRequests != "0" {
		t.Errorf("expected explicit connections: 0 to override profile concurrency, got %q", resolvedZero.ConcurrentRequests)
	}
}

// TestResolvePerformanceParams_ProfileBodyNotExpandedAsFile verifies that a saved
// profile's RequestBody is preserved as a literal payload even when it matches a local
// file path, while an explicit --body flag still reads from disk.
func TestResolvePerformanceParams_ProfileBodyNotExpandedAsFile(t *testing.T) {
	clearPerfFlags(t)

	secretFile := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secretFile, []byte("secret-file-contents"), 0o600); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	profile := perfprofile.PerformanceProfile{
		Name:              "saved-body-profile",
		Endpoints:         []string{"https://profile.example.com"},
		LoadGenerators:    []string{"fortio"},
		ConcurrentRequest: 1,
		QPS:               10,
		Duration:          "30s",
		RequestBody:       secretFile,
	}

	resolvedFromProfile, err := resolvePerformanceParams(PerformanceTestParams{}, "", &profile, false)
	if err != nil {
		t.Fatalf("unexpected error resolving profile body: %v", err)
	}
	if resolvedFromProfile.Body != secretFile {
		t.Errorf("expected saved profile body to stay literal %q, got %q", secretFile, resolvedFromProfile.Body)
	}

	resolvedFromFlag, err := resolvePerformanceParams(PerformanceTestParams{Body: secretFile}, "", &profile, false)
	if err != nil {
		t.Fatalf("unexpected error resolving flag body file: %v", err)
	}
	if resolvedFromFlag.Body != "secret-file-contents" {
		t.Errorf("expected flag body file to be read from disk, got %q", resolvedFromFlag.Body)
	}

	smpFile := filepath.Join(t.TempDir(), "smp-literal-body.yaml")
	smpYAML := "test:\n  name: smp-literal-body\n  clients:\n    - endpointUrls:\n        - https://file.example.com\n      body: '" + strings.ReplaceAll(secretFile, "'", "''") + "'\n"
	if err := os.WriteFile(smpFile, []byte(smpYAML), 0o600); err != nil {
		t.Fatalf("failed to write smp file: %v", err)
	}

	resolvedFromSMP, err := resolvePerformanceParams(PerformanceTestParams{}, smpFile, &profile, false)
	if err != nil {
		t.Fatalf("unexpected error resolving smp body: %v", err)
	}
	if resolvedFromSMP.Body != secretFile {
		t.Errorf("expected SMP file body to stay literal %q, got %q", secretFile, resolvedFromSMP.Body)
	}
}

// TestResolvePerformanceParams_ApplyDefaults verifies standard defaults are applied when unset across all sources.
func TestResolvePerformanceParams_ApplyDefaults(t *testing.T) {
	clearPerfFlags(t)

	flags := PerformanceTestParams{
		URL: "https://example.com",
	}

	resolved, err := resolvePerformanceParams(flags, "", nil, true)
	if err != nil {
		t.Fatalf("unexpected error resolving params with defaults: %v", err)
	}

	if resolved.Mesh != "None" {
		t.Errorf("expected default Mesh 'None', got %q", resolved.Mesh)
	}
	if resolved.QPS != "0" {
		t.Errorf("expected default QPS '0', got %q", resolved.QPS)
	}
	if resolved.ConcurrentRequests != "1" {
		t.Errorf("expected default ConcurrentRequests '1', got %q", resolved.ConcurrentRequests)
	}
	if resolved.Duration != "30s" {
		t.Errorf("expected default Duration '30s', got %q", resolved.Duration)
	}
	if resolved.LoadGenerator != "fortio" {
		t.Errorf("expected default LoadGenerator 'fortio', got %q", resolved.LoadGenerator)
	}
	if resolved.Name == "" {
		t.Error("expected random Name to be generated, got empty")
	}
}

// TestPerformanceTestParams_ApplyToGlobals verifies syncing parameters back to package global variables.
func TestPerformanceTestParams_ApplyToGlobals(t *testing.T) {
	clearPerfFlags(t)

	params := PerformanceTestParams{
		Name:               "global-name",
		URL:                "https://global.example.com",
		Mesh:               "osm",
		QPS:                "350",
		ConcurrentRequests: "12",
		Duration:           "2m",
		LoadGenerator:      "fortio",
		Body:               "global-body",
	}

	params.ApplyToGlobals()

	if testName != "global-name" {
		t.Errorf("expected testName 'global-name', got %q", testName)
	}
	if testURL != "https://global.example.com" {
		t.Errorf("expected testURL 'https://global.example.com', got %q", testURL)
	}
	if testMesh != "osm" {
		t.Errorf("expected testMesh 'osm', got %q", testMesh)
	}
	if qps != "350" {
		t.Errorf("expected qps '350', got %q", qps)
	}
	if concurrentRequests != "12" {
		t.Errorf("expected concurrentRequests '12', got %q", concurrentRequests)
	}
	if testDuration != "2m" {
		t.Errorf("expected testDuration '2m', got %q", testDuration)
	}
	if loadGenerator != "fortio" {
		t.Errorf("expected loadGenerator 'fortio', got %q", loadGenerator)
	}
	if loadTestBody != "global-body" {
		t.Errorf("expected loadTestBody 'global-body', got %q", loadTestBody)
	}
}

func TestSplitTestDuration(t *testing.T) {
	tests := []struct {
		name     string
		duration string
		value    string
	}{
		{name: "empty duration defaults to 30s", duration: "", value: "30"},
		{name: "number without a unit means seconds", duration: "30", value: "30"},
		{name: "seconds", duration: "10s", value: "10"},
		{name: "surrounding spaces are trimmed", duration: " 5m ", value: "300"},
		{name: "hours", duration: "2h", value: "7200"},
		{name: "uppercase unit", duration: "5M", value: "300"},
		{name: "combined units", duration: "1h30m", value: "5400"},
		{name: "fractional value that is a whole number of seconds", duration: "1.5m", value: "90"},
		{name: "milliseconds that are a whole number of seconds", duration: "2000ms", value: "2"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value, unit, err := splitTestDuration(tt.duration)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if value != tt.value || unit != "s" {
				t.Fatalf("expected %q to be sent as %ss, got value=%q unit=%q", tt.duration, tt.value, value, unit)
			}
		})
	}
}

func TestSplitTestDurationRejectsInvalidDuration(t *testing.T) {
	for _, duration := range []string{"500ms", "1500ms", "1.5", "0s", "0", "-5s", "abc", "s", "5x"} {
		t.Run(duration, func(t *testing.T) {
			if value, unit, err := splitTestDuration(duration); err == nil {
				t.Fatalf("expected %q to be rejected, got value=%q unit=%q", duration, value, unit)
			}
		})
	}
}

func resetVariables() {
	// reset the variables after each test
	profileName = ""
	testURL = ""
	testName = ""
	testMesh = "none"
	qps = "0"
	concurrentRequests = "1"
	testDuration = "30s"
	loadGenerator = "fortio"
	loadTestBody = ""
	filePath = ""
	outputFormatFlag = ""
	viewSingleProfile = false
	viewSingleResult = false
	additionalOptions = ""
	certPath = ""
	pageSize = 25
	pageNumber = 1
	requestHeaderFlags = nil
	requestCookieFlags = nil
	requestHeaders = ""
	requestCookies = ""
	contentType = ""
}

func TestCreatePerformanceProfile_ServerErrors(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	origToken := utils.TokenFlag
	utils.TokenFlag = filepath.Join(currDir, "fixtures", "auth.json")
	defer func() { utils.TokenFlag = origToken }()

	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		t.Fatalf("failed to get mesheryctl config: %v", err)
	}

	profileURL := testContext.BaseURL + "/api/performance/profiles"

	tests := []struct {
		name          string
		statusCode    int
		responseBody  string
		expectedInErr string
	}{
		{
			name:          "server returns 500 internal server error",
			statusCode:    http.StatusInternalServerError,
			responseBody:  `{"error":"failed to save profile in database"}`,
			expectedInErr: "failed to save profile in database",
		},
		{
			name:          "server returns 400 with empty body uses status code",
			statusCode:    http.StatusBadRequest,
			responseBody:  "",
			expectedInErr: "400",
		},
		{
			name:          "server returns 401 unauthorized",
			statusCode:    http.StatusUnauthorized,
			responseBody:  `{"error":"unauthorized access"}`,
			expectedInErr: "unauthorized access",
		},
		{
			name:          "server returns 204 no content",
			statusCode:    http.StatusNoContent,
			responseBody:  "",
			expectedInErr: "204",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetVariables()
			profileName = "test-profile"
			testURL = "https://meshery.io"

			httpmock.RegisterResponder("POST", profileURL,
				httpmock.NewStringResponder(tt.statusCode, tt.responseBody))

			id, name, err := createPerformanceProfile(mctlCfg)
			if err == nil {
				t.Fatalf("expected error for status code %d, got nil", tt.statusCode)
			}
			if !strings.Contains(err.Error(), tt.expectedInErr) {
				t.Errorf("expected error to contain %q, got %q", tt.expectedInErr, err.Error())
			}
			if id != "" || name != "" {
				t.Errorf("expected empty profile ID and name on error, got id=%q, name=%q", id, name)
			}
		})
	}
}

func TestCreatePerformanceProfile_RejectsInvalidDuration(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		t.Fatalf("failed to get mesheryctl config: %v", err)
	}

	profileURL := testContext.BaseURL + "/api/performance/profiles"
	httpmock.RegisterResponder("POST", profileURL, httpmock.NewStringResponder(http.StatusOK, `{}`))

	resetVariables()
	defer resetVariables()
	profileName = "test-profile"
	testURL = "https://meshery.io"
	testDuration = "500ms"

	if _, _, err := createPerformanceProfile(mctlCfg); err == nil {
		t.Fatal("expected an invalid duration to be rejected")
	}
	if calls := httpmock.GetCallCountInfo()["POST "+profileURL]; calls != 0 {
		t.Errorf("expected no profile to be created, got %d request(s)", calls)
	}
}

// TestProfileMetadataFromFlags verifies the metadata built from --options and
// --cert-path, and that invalid values are rejected.
func TestProfileMetadataFromFlags(t *testing.T) {
	dir := t.TempDir()
	optionsFile := filepath.Join(dir, "options.json")
	certFile := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(optionsFile, []byte(`{"MethodOverride":"POST"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(certFile, []byte("certificate data"), 0o600); err != nil {
		t.Fatal(err)
	}

	certificate := map[string]interface{}{"name": "ca.pem", "file": "certificate data"}

	tests := []struct {
		name     string
		options  string
		cert     string
		expected map[string]interface{}
		wantErr  bool
	}{
		{name: "no flags", expected: map[string]interface{}{}},
		{
			name:     "options as a json string",
			options:  `{"MethodOverride":"PUT"}`,
			expected: map[string]interface{}{"additional_options": `{"MethodOverride":"PUT"}`},
		},
		{
			name:     "options from a file",
			options:  optionsFile,
			expected: map[string]interface{}{"additional_options": `{"MethodOverride":"POST"}`},
		},
		{name: "options that are not json", options: "not-json", wantErr: true},
		{
			name:     "certificate stored under the keys the server reads",
			cert:     certFile,
			expected: map[string]interface{}{"ca_certificate": certificate},
		},
		{name: "certificate file that does not exist", cert: filepath.Join(dir, "missing.pem"), wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetVariables()
			defer resetVariables()
			additionalOptions = tt.options
			certPath = tt.cert

			metadata, err := profileMetadataFromFlags()
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected an error, got metadata %v", metadata)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(metadata, tt.expected) {
				t.Errorf("expected metadata %v, got %v", tt.expected, metadata)
			}
		})
	}
}

// TestCreatePerformanceProfile_RejectsMissingCertificate verifies that no profile
// is created when the --cert-path file can't be read.
func TestCreatePerformanceProfile_RejectsMissingCertificate(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		t.Fatalf("failed to get mesheryctl config: %v", err)
	}

	profileURL := testContext.BaseURL + "/api/performance/profiles"
	httpmock.RegisterResponder("POST", profileURL, httpmock.NewStringResponder(http.StatusOK, `{}`))

	resetVariables()
	defer resetVariables()
	profileName = "test-profile"
	testURL = "https://meshery.io"
	certPath = filepath.Join(t.TempDir(), "missing.pem")

	if _, _, err := createPerformanceProfile(mctlCfg); err == nil {
		t.Fatal("expected a missing certificate file to be rejected")
	}
	if calls := httpmock.GetCallCountInfo()["POST "+profileURL]; calls != 0 {
		t.Errorf("expected no profile to be created, got %d request(s)", calls)
	}
}

// existingProfileSchedule is the schedule stored on the mocked existing profile.
const existingProfileSchedule = "2c1f0a3e-5d4b-4c6e-9a7f-3b8d2e1f4a60"

// existingProfileRequests records the requests perf apply sends for an existing
// profile, and the profile it saved.
type existingProfileRequests struct {
	order []string
	saved perfprofile.PerformanceProfile
}

// mockExistingProfile serves an existing profile. As on the server, the profile
// list leaves out the schedule, which only the single-profile read returns.
func mockExistingProfile(t *testing.T, baseURL string, profileID string) *existingProfileRequests {
	t.Helper()

	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	origToken := utils.TokenFlag
	utils.TokenFlag = filepath.Join(filepath.Dir(filename), "fixtures", "auth.json")
	t.Cleanup(func() { utils.TokenFlag = origToken })

	fields := `"id":"` + profileID + `","name":"existing","qps":7,"duration":"30s",` +
		`"endpoints":["https://meshery.io"],"loadGenerators":["fortio"],` +
		`"metadata":{"additional_options":"{\"old\":true}","kept":"value"}`
	listedProfile := `{` + fields + `}`
	fullProfile := `{` + fields + `,"schedule":"` + existingProfileSchedule + `"}`

	requests := &existingProfileRequests{}
	profilesURL := baseURL + "/api/performance/profiles"
	httpmock.RegisterResponder("GET", profilesURL,
		httpmock.NewStringResponder(http.StatusOK, `{"profiles":[`+listedProfile+`],"totalCount":1}`))
	httpmock.RegisterResponder("GET", profilesURL+"/"+profileID, func(*http.Request) (*http.Response, error) {
		requests.order = append(requests.order, "fetch")
		return httpmock.NewStringResponse(http.StatusOK, fullProfile), nil
	})
	httpmock.RegisterResponder("POST", profilesURL, func(req *http.Request) (*http.Response, error) {
		requests.order = append(requests.order, "save")
		if err := json.NewDecoder(req.Body).Decode(&requests.saved); err != nil {
			return nil, err
		}
		return httpmock.NewStringResponse(http.StatusOK, fullProfile), nil
	})
	httpmock.RegisterResponder("GET", baseURL+"/api/user/performance/profiles/"+profileID+"/run",
		func(*http.Request) (*http.Response, error) {
			requests.order = append(requests.order, "run")
			return httpmock.NewStringResponse(http.StatusOK, "data: {\"status\":\"success\"}\n\n"), nil
		})

	return requests
}

// TestApplyUpdatesExistingProfileBeforeRun verifies that --options reaches an
// existing profile before the test starts, because the server reads it from the
// saved profile, and that the rest of the stored profile is kept.
func TestApplyUpdatesExistingProfileBeforeRun(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	const profileID = "906f8876-33b5-4a97-906e-7a409d3b8ae9"
	requests := mockExistingProfile(t, testContext.BaseURL, profileID)

	resetVariables()
	defer resetVariables()
	testURL = "https://meshery.io"
	additionalOptions = `{"MethodOverride":"POST"}`

	if err := applyCmd.RunE(applyCmd, []string{"existing"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !reflect.DeepEqual(requests.order, []string{"fetch", "save", "run"}) {
		t.Fatalf("expected the full profile to be fetched and saved before the run, got requests %v", requests.order)
	}
	saved := requests.saved
	if saved.ID.String() != profileID || saved.QPS != 7 {
		t.Errorf("expected the existing profile to be updated, got id=%s qps=%d", saved.ID, saved.QPS)
	}
	if saved.Schedule == nil || saved.Schedule.String() != existingProfileSchedule {
		t.Errorf("expected the stored schedule to be kept, got %v", saved.Schedule)
	}
	if got := saved.Metadata["additional_options"]; got != additionalOptions {
		t.Errorf("expected --options to replace the saved options, got %v", got)
	}
	if got := saved.Metadata["kept"]; got != "value" {
		t.Errorf("expected other metadata to be kept, got %v", got)
	}
}

// TestApplyDoesNotUpdateProfileWhenValidationFails verifies that a command that
// fails on its own inputs leaves the saved profile unchanged.
func TestApplyDoesNotUpdateProfileWhenValidationFails(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	requests := mockExistingProfile(t, testContext.BaseURL, "906f8876-33b5-4a97-906e-7a409d3b8ae9")

	resetVariables()
	defer resetVariables()
	testURL = "https://meshery.io"
	additionalOptions = `{"MethodOverride":"POST"}`
	testDuration = "500ms"

	if err := applyCmd.RunE(applyCmd, []string{"existing"}); err == nil {
		t.Fatal("expected an invalid duration to fail the command")
	}
	if len(requests.order) != 0 {
		t.Errorf("expected no profile update or run, got requests %v", requests.order)
	}
}

// TestApplyRejectsInvalidCountsBeforeContactingServer verifies that a bad --qps
// or --concurrent-requests fails before the profiles are fetched, so the user is
// not asked to create a profile first.
func TestApplyRejectsInvalidCountsBeforeContactingServer(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	mockExistingProfile(t, testContext.BaseURL, "906f8876-33b5-4a97-906e-7a409d3b8ae9")
	defer resetVariables()

	tests := []struct {
		name     string
		flag     *string
		value    string
		wantCode string
	}{
		{"qps is not a number", &qps, "abc", ErrConvertQPSCode},
		{"qps is not an integer", &qps, "1.5", ErrConvertQPSCode},
		{"qps is negative", &qps, "-1", ErrConvertQPSCode},
		{"concurrent requests is not a number", &concurrentRequests, "abc", ErrConvertConcurrentRequestCode},
		{"concurrent requests is negative", &concurrentRequests, "-1", ErrConvertConcurrentRequestCode},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetVariables()
			testURL = "https://meshery.io"
			*tt.flag = tt.value
			callsBefore := httpmock.GetTotalCallCount()

			err := applyCmd.RunE(applyCmd, []string{"existing"})
			if got := meshkiterrors.GetCode(err); got != tt.wantCode {
				t.Errorf("expected error code %s, got %s (%v)", tt.wantCode, got, err)
			}
			if calls := httpmock.GetTotalCallCount() - callsBefore; calls != 0 {
				t.Errorf("expected no request to the server, got %d", calls)
			}
		})
	}
}

func TestCreatePerformanceProfile_NullResponseGuardsAgainstPanic(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	origToken := utils.TokenFlag
	utils.TokenFlag = filepath.Join(currDir, "fixtures", "auth.json")
	defer func() { utils.TokenFlag = origToken }()

	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		t.Fatalf("failed to get mesheryctl config: %v", err)
	}

	profileURL := testContext.BaseURL + "/api/performance/profiles"

	resetVariables()
	profileName = "test-profile-null"
	testURL = "https://meshery.io"

	httpmock.RegisterResponder("POST", profileURL,
		httpmock.NewStringResponder(http.StatusOK, "null"))

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("createPerformanceProfile panicked on null response: %v", r)
		}
	}()

	id, name, err := createPerformanceProfile(mctlCfg)
	if err == nil {
		t.Fatal("expected error on null response, got nil")
	}
	if !strings.Contains(err.Error(), "empty performance profile") {
		t.Errorf("expected error to contain 'empty performance profile', got: %v", err)
	}
	if id != "" || name != "" {
		t.Errorf("expected empty profile ID and name, got id=%q, name=%q", id, name)
	}
}

func TestCreatePerformanceProfile_Success(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	origToken := utils.TokenFlag
	utils.TokenFlag = filepath.Join(currDir, "fixtures", "auth.json")
	defer func() { utils.TokenFlag = origToken }()

	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		t.Fatalf("failed to get mesheryctl config: %v", err)
	}

	profileURL := testContext.BaseURL + "/api/performance/profiles"

	successJSON := `{"id":"906f8876-33b5-4a97-906e-7a409d3b8ae9","name":"test-success-profile"}`

	tests := []struct {
		name       string
		statusCode int
	}{
		{name: "success with 200 OK", statusCode: http.StatusOK},
		{name: "success with 201 Created", statusCode: http.StatusCreated},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetVariables()
			profileName = "test-success-profile"
			testURL = "https://meshery.io"

			httpmock.RegisterResponder("POST", profileURL,
				httpmock.NewStringResponder(tt.statusCode, successJSON))

			id, name, err := createPerformanceProfile(mctlCfg)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if id != "906f8876-33b5-4a97-906e-7a409d3b8ae9" {
				t.Errorf("expected profile ID '906f8876-33b5-4a97-906e-7a409d3b8ae9', got %q", id)
			}
			if name != "test-success-profile" {
				t.Errorf("expected profile name 'test-success-profile', got %q", name)
			}
		})
	}
}

// TestApplyCreatesProfileWhenOnlyNonExactMatchReturned verifies that perf apply
// does not hijack an unrelated or substring-matched profile returned by the server
// (for example on Local provider where search is ignored) and instead creates the requested profile.
func TestApplyCreatesProfileWhenOnlyNonExactMatchReturned(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	origToken := utils.TokenFlag
	utils.TokenFlag = filepath.Join(filepath.Dir(filename), "fixtures", "auth.json")
	defer func() { utils.TokenFlag = origToken }()

	const (
		otherProfileID = "2ecc56ec-eb8e-434a-bec9-5fb876116309"
		newCreatedID   = "906f8876-33b5-4a97-906e-7a409d3b8ae9"
	)

	existingList := `{"page":0,"pageSize":25,"totalCount":1,"profiles":[{"id":"` + otherProfileID + `","name":"flexurl-test1"}]}`
	createdBody := `{"id":"` + newCreatedID + `","name":"flexurl-test2"}`

	createdRequestedName := ""
	ranNewProfile := false

	httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/performance/profiles",
		httpmock.NewStringResponder(http.StatusOK, existingList))
	httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/performance/profiles",
		func(req *http.Request) (*http.Response, error) {
			var payload map[string]interface{}
			if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
				return nil, err
			}
			if name, ok := payload["name"].(string); ok {
				createdRequestedName = name
			}
			return httpmock.NewStringResponse(http.StatusOK, createdBody), nil
		})
	httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/user/performance/profiles/"+otherProfileID+"/run",
		func(req *http.Request) (*http.Response, error) {
			t.Fatalf("unexpected run against non-exact profile %s", otherProfileID)
			return nil, nil
		})
	httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/user/performance/profiles/"+newCreatedID+"/run",
		func(req *http.Request) (*http.Response, error) {
			ranNewProfile = true
			return httpmock.NewStringResponse(http.StatusOK, "data: {\"status\":\"success\"}\n\n"), nil
		})

	resetVariables()
	defer resetVariables()
	origSilent := utils.SilentFlag
	utils.SilentFlag = true
	defer func() { utils.SilentFlag = origSilent }()

	testURL = "https://flexurl.app"
	qps = "10"
	concurrentRequests = "2"
	testDuration = "30s"

	if err := applyCmd.RunE(applyCmd, []string{"flexurl-test2"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if createdRequestedName != "flexurl-test2" {
		t.Errorf("expected created profile name 'flexurl-test2', got %q", createdRequestedName)
	}
	if !ranNewProfile {
		t.Error("expected load test to run against the newly created profile ID")
	}
}

// TestApplyRunStreamStatus verifies that perf apply inspects the SSE stream from /run:
// it prints "Test Completed!" only when a success event is received with no errors,
// and returns a MeshKit error surfacing the server message whenever any error event occurs.
func TestApplyRunStreamStatus(t *testing.T) {
	const profileID = "906f8876-33b5-4a97-906e-7a409d3b8ae9"

	tests := []struct {
		name             string
		streamBody       string
		wantErr          bool
		wantErrSubstring string
		wantCompletedLog bool
		wantWarning      string
	}{
		{
			name:             "every request failed",
			streamBody:       `data: {"status":"success","result":{"testId":"1","runnerResults":{"RetCodes":{"-1":5689}}}}` + "\n\n",
			wantCompletedLog: true,
			wantWarning:      "5689 of 5689 requests failed (no response: 5689)",
		},
		{
			name: "counts survive a second success event without results",
			streamBody: `data: {"status":"success","result":{"testId":"1","runnerResults":{"RetCodes":{"200":5,"503":2}}}}` + "\n\n" +
				`data: {"status":"success"}` + "\n\n",
			wantCompletedLog: true,
			wantWarning:      "2 of 7 requests failed (200: 5, 503: 2)",
		},
		{
			name:             "every request succeeded",
			streamBody:       `data: {"status":"success","result":{"testId":"1","runnerResults":{"RetCodes":{"200":10}}}}` + "\n\n",
			wantCompletedLog: true,
		},
		{
			name: "all success",
			streamBody: strings.Join([]string{
				`data: {"status":"info","message":"Initiating load test . . . "}`,
				`data: {"status":"info","message":"Load test completed for client 1 endpoint https://meshery.io, fetching metadata now"}`,
				`data: {"status":"info","message":"Done persisting the load test results."}`,
				`data: {"status":"success","result":{"testId":"1"}}`,
				"",
			}, "\n\n"),
			wantErr:          false,
			wantCompletedLog: true,
		},
		{
			name: "error event",
			streamBody: strings.Join([]string{
				`data: {"status":"info","message":"Initiating load test . . . "}`,
				`data: {"status":"error","message":"unable to perform load test for client 1 endpoint http://unreachable.invalid"}`,
				"",
			}, "\n\n"),
			wantErr:          true,
			wantErrSubstring: "unable to perform load test for client 1 endpoint http://unreachable.invalid",
			wantCompletedLog: false,
		},
		{
			name: "mixed endpoint error and success",
			streamBody: strings.Join([]string{
				`data: {"status":"info","message":"Initiating load test . . . "}`,
				`data: {"status":"error","message":"unable to perform load test for client 1 endpoint http://unreachable.invalid"}`,
				`data: {"status":"info","message":"Load test completed for client 2 endpoint https://meshery.io, fetching metadata now"}`,
				`data: {"status":"info","message":"Done persisting the load test results."}`,
				`data: {"status":"success","result":{"testId":"2"}}`,
				"",
			}, "\n\n"),
			wantErr:          true,
			wantErrSubstring: "unable to perform load test for client 1 endpoint http://unreachable.invalid",
			wantCompletedLog: false,
		},
		{
			name: "truncated stream with no success or error",
			streamBody: strings.Join([]string{
				`data: {"status":"info","message":"Initiating load test . . . "}`,
				"",
			}, "\n\n"),
			wantErr:          true,
			wantErrSubstring: "load test ended without a completion status",
			wantCompletedLog: false,
		},
		{
			name: "malformed SSE payload",
			streamBody: strings.Join([]string{
				`data: {"status":"info","message":"Initiating load test . . . "}`,
				`data: {not-valid-json`,
				`data: {"status":"success","result":{"testId":"1"}}`,
				"",
			}, "\n\n"),
			wantErr:          true,
			wantErrSubstring: "malformed SSE event payload",
			wantCompletedLog: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			defer utils.StopMockery(t)
			logBuf := utils.SetupMeshkitLoggerTesting(t, false)

			mockExistingProfile(t, testContext.BaseURL, profileID)
			httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/user/performance/profiles/"+profileID+"/run",
				httpmock.NewStringResponder(http.StatusOK, tt.streamBody))

			resetVariables()
			defer resetVariables()
			testURL = "https://meshery.io"

			err := applyCmd.RunE(applyCmd, []string{"existing"})
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if code := meshkiterrors.GetCode(err); code != utils.ErrMesheryServerInternalErrorCode {
					t.Errorf("expected error code %q, got %q (err=%v)", utils.ErrMesheryServerInternalErrorCode, code, err)
				}
				if !strings.Contains(err.Error(), tt.wantErrSubstring) {
					t.Errorf("expected error to contain %q, got %q", tt.wantErrSubstring, err.Error())
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			gotCompleted := strings.Contains(logBuf.String(), "Test Completed!")
			if gotCompleted != tt.wantCompletedLog {
				t.Errorf("Test Completed! logged = %v, want %v (logs: %q)", gotCompleted, tt.wantCompletedLog, logBuf.String())
			}
			if tt.wantWarning == "" {
				if strings.Contains(logBuf.String(), "requests failed") {
					t.Errorf("unexpected warning (logs: %q)", logBuf.String())
				}
			} else if !strings.Contains(logBuf.String(), tt.wantWarning) {
				t.Errorf("logs %q do not contain %q", logBuf.String(), tt.wantWarning)
			}
		})
	}
}
