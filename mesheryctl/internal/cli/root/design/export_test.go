package design

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/files"
	"github.com/meshery/meshkit/models/oci"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta2/user"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
)

// TestErrDoRequestNilError ensures ErrDoRequest does not panic when err is nil.
func TestErrDoRequestNilError(t *testing.T) {
	err := models.ErrDoRequest(nil, "GET", "http://example.com/api/test")
	if err == nil {
		t.Fatal("expected non-nil error from ErrDoRequest, got nil")
	}
	if meshkiterrors.GetCode(err) != models.ErrDoRequestCode {
		t.Fatalf("expected code %s, got %s", models.ErrDoRequestCode, meshkiterrors.GetCode(err))
	}
}

// TestFetchPatternDataNonOKStatus ensures fetchPatternData handles non-200 responses
// gracefully without panicking.
func TestFetchPatternDataNonOKStatus(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	defer utils.ResetCommandFlags(DesignCmd, t)
	utils.TokenFlag = utils.GetToken(t)

	t.Run("404 Not Found", func(t *testing.T) {
		targetURL := testContext.BaseURL + "/api/pattern/test-id-404"
		httpmock.RegisterResponder("GET", targetURL, func(req *http.Request) (*http.Response, error) {
			return httpmock.NewStringResponse(http.StatusNotFound, "pattern not found"), nil
		})

		pattern, err := fetchPatternData(targetURL)
		if err == nil {
			t.Fatal("expected error on 404 response, got nil")
		}
		if pattern != nil {
			t.Fatalf("expected nil pattern on error, got %+v", pattern)
		}
		if meshkiterrors.GetCode(err) != utils.ErrNotFoundCode {
			t.Fatalf("expected ErrNotFoundCode (%s), got %s", utils.ErrNotFoundCode, meshkiterrors.GetCode(err))
		}
	})

	t.Run("201 Non-OK Status without MakeRequest error", func(t *testing.T) {
		targetURL := testContext.BaseURL + "/api/pattern/test-id-201"
		httpmock.RegisterResponder("GET", targetURL, func(req *http.Request) (*http.Response, error) {
			return httpmock.NewStringResponse(http.StatusCreated, "created"), nil
		})

		pattern, err := fetchPatternData(targetURL)
		if err == nil {
			t.Fatal("expected error on 201 response, got nil")
		}
		if pattern != nil {
			t.Fatalf("expected nil pattern on error, got %+v", pattern)
		}
		if meshkiterrors.GetCode(err) != utils.ErrResponseStatusCode {
			t.Fatalf("expected ErrResponseStatusCode (%s), got %s", utils.ErrResponseStatusCode, meshkiterrors.GetCode(err))
		}
	})
}

// TestFetchPatternIDByNameNonOKStatus ensures fetchPatternIDByName handles non-200 responses
// gracefully without panicking.
func TestFetchPatternIDByNameNonOKStatus(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	defer utils.ResetCommandFlags(DesignCmd, t)
	utils.TokenFlag = utils.GetToken(t)

	t.Run("500 Internal Server Error", func(t *testing.T) {
		patternName := "test-pattern-500"
		searchURL := fmt.Sprintf("%s/api/pattern?search=%s&pagesize=%d", testContext.BaseURL, url.QueryEscape(patternName), designNameSearchPageSize)
		httpmock.RegisterResponder("GET", searchURL, func(req *http.Request) (*http.Response, error) {
			return httpmock.NewStringResponse(http.StatusInternalServerError, "internal server error"), nil
		})

		id, err := fetchPatternIDByName(testContext.BaseURL, patternName)
		if err == nil {
			t.Fatal("expected error on 500 response, got nil")
		}
		if id != "" {
			t.Fatalf("expected empty id on error, got %s", id)
		}
		if meshkiterrors.GetCode(err) != utils.ErrMesheryServerInternalErrorCode {
			t.Fatalf("expected ErrMesheryServerInternalErrorCode (%s), got %s", utils.ErrMesheryServerInternalErrorCode, meshkiterrors.GetCode(err))
		}
	})

	t.Run("201 Non-OK Status without MakeRequest error", func(t *testing.T) {
		patternName := "test-pattern-201"
		searchURL := fmt.Sprintf("%s/api/pattern?search=%s&pagesize=%d", testContext.BaseURL, url.QueryEscape(patternName), designNameSearchPageSize)
		httpmock.RegisterResponder("GET", searchURL, func(req *http.Request) (*http.Response, error) {
			return httpmock.NewStringResponse(http.StatusCreated, "created"), nil
		})

		id, err := fetchPatternIDByName(testContext.BaseURL, patternName)
		if err == nil {
			t.Fatal("expected error on 201 response, got nil")
		}
		if id != "" {
			t.Fatalf("expected empty id on error, got %s", id)
		}
		if meshkiterrors.GetCode(err) != utils.ErrResponseStatusCode {
			t.Fatalf("expected ErrResponseStatusCode (%s), got %s", utils.ErrResponseStatusCode, meshkiterrors.GetCode(err))
		}
	})
}

// TestGetOwnerNameNonOKStatus ensures getOwnerName handles non-200 responses
// gracefully without panicking.
func TestGetOwnerNameNonOKStatus(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	defer utils.ResetCommandFlags(DesignCmd, t)
	utils.TokenFlag = utils.GetToken(t)

	t.Run("401 Unauthorized", func(t *testing.T) {
		ownerID := "owner-401"
		profileURL := fmt.Sprintf("%s/api/user/profile/%s", testContext.BaseURL, ownerID)
		httpmock.RegisterResponder("GET", profileURL, func(req *http.Request) (*http.Response, error) {
			return httpmock.NewStringResponse(http.StatusUnauthorized, "unauthorized"), nil
		})

		owner, err := getOwnerName(ownerID, testContext.BaseURL)
		if err == nil {
			t.Fatal("expected error on 401 response, got nil")
		}
		if owner != "" {
			t.Fatalf("expected empty owner name on error, got %s", owner)
		}
		if meshkiterrors.GetCode(err) != utils.ErrFailReqStatusCode {
			t.Fatalf("expected ErrFailReqStatusCode (%s), got %s", utils.ErrFailReqStatusCode, meshkiterrors.GetCode(err))
		}
	})

	t.Run("201 Non-OK Status without MakeRequest error", func(t *testing.T) {
		ownerID := "owner-201"
		profileURL := fmt.Sprintf("%s/api/user/profile/%s", testContext.BaseURL, ownerID)
		httpmock.RegisterResponder("GET", profileURL, func(req *http.Request) (*http.Response, error) {
			return httpmock.NewStringResponse(http.StatusCreated, "created"), nil
		})

		owner, err := getOwnerName(ownerID, testContext.BaseURL)
		if err == nil {
			t.Fatal("expected error on 201 response, got nil")
		}
		if owner != "" {
			t.Fatalf("expected empty owner name on error, got %s", owner)
		}
		if meshkiterrors.GetCode(err) != utils.ErrResponseStatusCode {
			t.Fatalf("expected ErrResponseStatusCode (%s), got %s", utils.ErrResponseStatusCode, meshkiterrors.GetCode(err))
		}
	})
}

// TestFetchPatternDataSuccess ensures fetchPatternData decodes valid response.
func TestFetchPatternDataSuccess(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	defer utils.ResetCommandFlags(DesignCmd, t)
	utils.TokenFlag = utils.GetToken(t)

	expectedPattern := models.MesheryPattern{
		Name: "my-design",
	}

	targetURL := testContext.BaseURL + "/api/pattern/my-design-id"
	httpmock.RegisterResponder("GET", targetURL, func(req *http.Request) (*http.Response, error) {
		respBytes, _ := json.Marshal(expectedPattern)
		return httpmock.NewBytesResponse(http.StatusOK, respBytes), nil
	})

	pattern, err := fetchPatternData(targetURL)
	if err != nil {
		t.Fatalf("unexpected error from fetchPatternData: %v", err)
	}
	if pattern == nil || pattern.Name != "my-design" {
		t.Fatalf("expected pattern name 'my-design', got %+v", pattern)
	}
}

// TestExportDesignNonOKDownloadStatus ensures exportDesign returns a status-based error
// when the download endpoint responds with a non-200 status that MakeRequest accepts.
func TestExportDesignNonOKDownloadStatus(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	defer utils.ResetCommandFlags(DesignCmd, t)
	utils.TokenFlag = utils.GetToken(t)

	design := "test-design-201"
	patternBytes, _ := json.Marshal(models.MesheryPattern{Name: design})
	patternURL := fmt.Sprintf("%s/api/pattern/%s", testContext.BaseURL, design)
	httpmock.RegisterResponder("GET", patternURL, func(req *http.Request) (*http.Response, error) {
		return httpmock.NewBytesResponse(http.StatusOK, patternBytes), nil
	})

	downloadURL := fmt.Sprintf("%s/api/pattern/download/%s", testContext.BaseURL, design)
	httpmock.RegisterResponder("GET", downloadURL, func(req *http.Request) (*http.Response, error) {
		return httpmock.NewStringResponse(http.StatusCreated, "created"), nil
	})

	err := exportDesign(testContext.BaseURL, design, "")
	if err == nil {
		t.Fatal("expected error on non-200 download response, got nil")
	}
	if meshkiterrors.GetCode(err) != utils.ErrResponseStatusCode {
		t.Fatalf("expected ErrResponseStatusCode (%s), got %s", utils.ErrResponseStatusCode, meshkiterrors.GetCode(err))
	}
}

// TestFetchPatternIDByName verifies the lookup against the response the server
// sends, built from its own type so the test can't drift from the wire format.
func TestFetchPatternIDByName(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	utils.TokenFlag = utils.GetToken(t)

	patternID := uuid.Must(uuid.NewV4())
	otherID := uuid.Must(uuid.NewV4())

	tests := []struct {
		name     string
		patterns []models.MesheryPattern
		total    uint
		wantID   string
		wantErr  string
	}{
		{name: "one match returns its ID", patterns: []models.MesheryPattern{{ID: &patternID, Name: "my-design"}}, wantID: patternID.String()},
		// The server's search matches substrings, so "my-design" also returns
		// "my-design-v2"; that design must not be exported instead.
		{name: "a substring match is not the design", patterns: []models.MesheryPattern{{ID: &otherID, Name: "my-design-v2"}}},
		{name: "an exact match wins over a substring match", patterns: []models.MesheryPattern{{ID: &otherID, Name: "my-design-v2"}, {ID: &patternID, Name: "my-design"}}, wantID: patternID.String()},
		{name: "a name that differs only in case matches", patterns: []models.MesheryPattern{{ID: &patternID, Name: "My-Design"}}, wantID: patternID.String()},
		// The page holds fewer designs than the server counted, so the design
		// carrying the name may sit on a later page: refuse, do not guess.
		{name: "a truncated page is ambiguous", patterns: []models.MesheryPattern{{ID: &otherID, Name: "my-design-v2"}}, total: 10001, wantErr: utils.ErrInvalidArgumentCode},
		// Even a visible exact match is refused, because another design with the
		// same name can sit on a later page and the prompt would never list it.
		{name: "a truncated page with a visible exact match is ambiguous", patterns: []models.MesheryPattern{{ID: &patternID, Name: "my-design"}}, total: 10001, wantErr: utils.ErrInvalidArgumentCode},
		{name: "no match returns an error", patterns: []models.MesheryPattern{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			total := tt.total
			if total == 0 {
				total = uint(len(tt.patterns))
			}
			body, err := json.Marshal(models.PatternsAPIResponse{TotalCount: total, Patterns: tt.patterns})
			if err != nil {
				t.Fatal(err)
			}
			searchURL := fmt.Sprintf("%s/api/pattern?search=%s&pagesize=%d", testContext.BaseURL, url.QueryEscape("my-design"), designNameSearchPageSize)
			httpmock.RegisterResponder("GET", searchURL, httpmock.NewStringResponder(http.StatusOK, string(body)))

			id, err := fetchPatternIDByName(testContext.BaseURL, "my-design")
			if tt.wantID == "" {
				wantCode := tt.wantErr
				if wantCode == "" {
					wantCode = meshkiterrors.GetCode(ErrDesignNotFound("my-design"))
				}
				if meshkiterrors.GetCode(err) != wantCode {
					t.Fatalf("expected error code %s, got %v", wantCode, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if id != tt.wantID {
				t.Fatalf("expected id %s, got %s", tt.wantID, id)
			}
		})
	}
}

func TestExportFileExtension(t *testing.T) {
	tests := []struct {
		designType, sourceType, want string
	}{
		{"current", "", ".yaml"},
		{"oci", "", ".tar"},
		{"original", string(models.HelmChart), ".tar.gz"},
		{"original", string(models.K8sManifest), ".yaml"},
		{"original", string(models.DockerCompose), ".yaml"},
	}
	for _, tt := range tests {
		t.Run(tt.designType+"/"+tt.sourceType, func(t *testing.T) {
			if got := exportFileExtension(tt.designType, tt.sourceType, ""); got != tt.want {
				t.Fatalf("exportFileExtension(%q, %q) = %q, want %q", tt.designType, tt.sourceType, got, tt.want)
			}
		})
	}
}

// TestExportDesignFileExtension runs exportDesign end to end and checks the
// name of the file it writes for each export type.
func TestExportDesignFileExtension(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	utils.TokenFlag = utils.GetToken(t)

	const design = "a12b3c4d-5e6f-4890-abcd-ef1234567890"

	archive := exportOCIArchive(t, "0.0.1")
	longName := strings.Repeat("é", 119)
	longFirst := strings.Repeat("é", 114) + "_ef1234567890.tar"
	longRepeated := strings.Repeat("é", 112) + "_ef1234567890(%d).tar"
	tests := []struct {
		name, designType, sourceType, downloadPath, wantFile, contentType, repeatFormat, displayName string
	}{
		{"current design is yaml", "current", "meshery-design", "", "my-design_ef1234567890.yaml", "", "(%d)my-design_ef1234567890.yaml", ""},
		{"generated OCI archive is a tar", "oci", string(models.Design), "?oci=true", "my-design_ef1234567890.tar", "application/tar", "my-design_ef1234567890(%d).tar", ""},
		{"original kubernetes manifest is yaml", "original", string(models.K8sManifest), "/Kubernetes%20Manifest", "my-design_ef1234567890.yaml", "", "(%d)my-design_ef1234567890.yaml", ""},
		{"original kubernetes manifest with tar media type is yaml", "original", string(models.K8sManifest), "/Kubernetes%20Manifest", "my-design_ef1234567890.yaml", "application/x-tar", "(%d)my-design_ef1234567890.yaml", ""},
		{"original docker compose with tar media type is yaml", "original", string(models.DockerCompose), "/Docker%20Compose", "my-design_ef1234567890.yaml", "application/x-tar", "(%d)my-design_ef1234567890.yaml", ""},
		{"original helm chart is a gzipped tar", "original", string(models.HelmChart), "/Helm%20Chart", "my-design_ef1234567890.tar.gz", "application/x-tar", "(%d)my-design_ef1234567890.tar.gz", ""},
		{"original OCI archive is a tar", "original", "meshery-design", "/meshery-design", "my-design_ef1234567890.tar", "application/tar", "my-design_ef1234567890(%d).tar", ""},
		{"original Design archive is a tar", "original", string(models.Design), "/Design", "my-design_ef1234567890.tar", "application/x-tar", "my-design_ef1234567890(%d).tar", ""},
		{"original text design is yaml", "original", "meshery-design", "/meshery-design", "my-design_ef1234567890.yaml", "application/x-yaml", "(%d)my-design_ef1234567890.yaml", ""},
		{"original legacy text design is yaml", "original", string(models.Design), "/Design", "my-design_ef1234567890.yaml", "application/x-yaml", "(%d)my-design_ef1234567890.yaml", ""},
		{"original of a design created in Meshery is the design yaml", "original", "", "", "my-design_ef1234567890.yaml", "application/x-yaml", "(%d)my-design_ef1234567890.yaml", ""},
		{"original of a design whose source type is not valid is the design yaml", "original", string(models.HelmChart), "", "my-design_ef1234567890.yaml", "application/x-yaml", "(%d)my-design_ef1234567890.yaml", ""},
		{"long original OCI archive can be reimported", "original", "meshery-design", "/meshery-design", longFirst, "application/tar", longRepeated, longName},
		{"long generated OCI archive can be reimported", "oci", "meshery-design", "?oci=true", longFirst, "application/tar", longRepeated, longName},
	}

	// The source type is a nullable column, so the server can send a leftover
	// string with Valid false; such a design has no usable source type.
	invalidSourceType := map[string]bool{
		"original of a design whose source type is not valid is the design yaml": true,
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Each case registers its own routes, so a route an earlier case
			// registered cannot answer a request this case should not make.
			httpmock.Reset()
			pattern := models.MesheryPattern{Name: "my-design"}
			if tt.displayName != "" {
				pattern.Name = tt.displayName
			}
			pattern.Type.String, pattern.Type.Valid = tt.sourceType, tt.sourceType != "" && !invalidSourceType[tt.name]

			patternBytes, err := json.Marshal(pattern)
			if err != nil {
				t.Fatal(err)
			}

			httpmock.RegisterResponder(
				"GET",
				fmt.Sprintf("%s/api/pattern/%s", testContext.BaseURL, design),
				httpmock.NewBytesResponder(http.StatusOK, patternBytes),
			)

			content := []byte("content")
			isTar := filepath.Ext(tt.wantFile) == ".tar"
			if isTar {
				content = archive
			}
			httpmock.RegisterResponder(
				"GET",
				fmt.Sprintf("%s/api/pattern/download/%s%s", testContext.BaseURL, design, tt.downloadPath),
				func(*http.Request) (*http.Response, error) {
					response := httpmock.NewBytesResponse(http.StatusOK, content)
					if tt.contentType != "" {
						response.Header.Set("Content-Type", tt.contentType)
					}
					return response, nil
				},
			)

			prevOutputDir := outputDir
			outputDir = filepath.Join(t.TempDir(), "exports")
			defer func() { outputDir = prevOutputDir }()

			if err := exportDesign(testContext.BaseURL, design, tt.designType); err != nil {
				t.Fatalf("exportDesign: %v", err)
			}
			const repeats = 11
			start := make(chan struct{})
			results := make(chan error, repeats)
			for range repeats {
				go func() {
					<-start
					results <- exportDesign(testContext.BaseURL, design, tt.designType)
				}()
			}
			close(start)
			for range repeats {
				if err := <-results; err != nil {
					t.Errorf("exportDesign: %v", err)
				}
			}

			filenames := []string{tt.wantFile}
			for i := 1; i <= repeats; i++ {
				filenames = append(filenames, fmt.Sprintf(tt.repeatFormat, i))
			}
			var importDir string
			if isTar {
				importDir = t.TempDir()
			}
			for _, filename := range filenames {
				got, err := os.ReadFile(filepath.Join(outputDir, filename))
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got, content) {
					t.Errorf("exported file %s differs from the downloaded source", filename)
				}
				if isTar {
					if len(filename)+10 > 255 {
						t.Errorf("archive name leaves insufficient room for the temporary extraction suffix: %q", filename)
					}
					_, err := files.SanitizeFile(got, filename, importDir, files.ValidIacExtensions)
					if err != nil {
						t.Errorf("prepare %q for import: %v", filename, err)
					}
				}
			}
		})
	}
}

func TestExportDesignLongHelmArchive(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	utils.TokenFlag = utils.GetToken(t)

	const design = "a12b3c4d-5e6f-4890-abcd-ef1234567890"
	// A chart that renders a real resource: a metadata-only chart renders an
	// empty manifest and the import path rejects it as empty, so this fixture
	// is what backs the "can be reimported" claim below.
	chartPath, err := chartutil.Save(&chart.Chart{
		Metadata: &chart.Metadata{APIVersion: "v2", Name: "my-chart", Version: "0.1.0"},
		Templates: []*chart.File{{
			Name: "templates/configmap.yaml",
			Data: []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: my-config\ndata:\n  key: value\n"),
		}},
	}, t.TempDir())
	require.NoError(t, err)
	archive, err := os.ReadFile(chartPath)
	require.NoError(t, err)

	names := []string{
		strings.Repeat("h", 225) + "_ef1234567890.tar.gz",
		"(1)" + strings.Repeat("h", 222) + "_ef1234567890.tar.gz",
	}
	for _, sourceType := range []string{"Helm Chart", "helmchart", "helm-chart"} {
		t.Run(sourceType, func(t *testing.T) {
			pattern := models.MesheryPattern{Name: strings.Repeat("h", 230)}
			pattern.Type.String, pattern.Type.Valid = sourceType, true
			patternBytes, err := json.Marshal(pattern)
			require.NoError(t, err)
			httpmock.RegisterResponder("GET", testContext.BaseURL+"/api/pattern/"+design,
				httpmock.NewBytesResponder(http.StatusOK, patternBytes))
			httpmock.RegisterResponder("GET", testContext.BaseURL+"/api/pattern/download/"+design+"/"+url.PathEscape(sourceType),
				func(*http.Request) (*http.Response, error) {
					response := httpmock.NewBytesResponse(http.StatusOK, archive)
					response.Header.Set("Content-Type", "application/x-tar")
					return response, nil
				})

			prevOutputDir := outputDir
			outputDir = t.TempDir()
			t.Cleanup(func() { outputDir = prevOutputDir })
			importDir := t.TempDir()
			for _, name := range names {
				require.NoError(t, exportDesign(testContext.BaseURL, design, "original"))
				data, err := os.ReadFile(filepath.Join(outputDir, name))
				require.NoError(t, err)
				require.Equal(t, archive, data)
				file, err := files.SanitizeFile(data, name, importDir, files.ValidIacExtensions)
				require.NoError(t, err)
				identified, err := files.IdentifyFile(file)
				require.NoError(t, err)
				require.Equal(t, core.HelmChart, identified.Type)
				// Prove the exported archive is reimportable for real: the
				// import path renders the chart and rejects an empty manifest,
				// so assert the export renders at least one resource.
				manifest, err := files.ConvertHelmChartToKubernetesManifest(identified)
				require.NoError(t, err)
				require.Contains(t, manifest, "kind: ConfigMap")
			}
		})
	}
}

func TestExportDesignMixedOCI(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	utils.TokenFlag = utils.GetToken(t)

	const design = "a12b3c4d-5e6f-4890-abcd-ef1234567890"
	pattern := models.MesheryPattern{Name: strings.Repeat("m", 230)}
	pattern.Type.String, pattern.Type.Valid = string(core.MesheryDesign), true
	data, err := json.Marshal(pattern)
	require.NoError(t, err)
	httpmock.RegisterResponder("GET", testContext.BaseURL+"/api/pattern/"+design,
		httpmock.NewBytesResponder(http.StatusOK, data))

	archives := map[string][]byte{
		"original": exportOCIArchive(t, "0.0.1"),
		"oci":      exportOCIArchive(t, "0.0.2"),
	}
	for mode, path := range map[string]string{"original": "/meshery-design", "oci": "?oci=true"} {
		httpmock.RegisterResponder("GET", testContext.BaseURL+"/api/pattern/download/"+design+path,
			func(*http.Request) (*http.Response, error) {
				response := httpmock.NewBytesResponse(http.StatusOK, archives[mode])
				response.Header.Set("Content-Type", "application/tar")
				return response, nil
			})
	}

	for _, tc := range []struct {
		name, first, second string
		parallel            bool
	}{
		{"original then generated", "original", "oci", false},
		{"generated then original", "oci", "original", false},
		{"original and generated in parallel", "original", "oci", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prevOutputDir := outputDir
			outputDir = t.TempDir()
			t.Cleanup(func() { outputDir = prevOutputDir })

			if tc.parallel {
				start := make(chan struct{})
				results := make(chan error, 2)
				for _, mode := range []string{tc.first, tc.second} {
					go func() {
						<-start
						results <- exportDesign(testContext.BaseURL, design, mode)
					}()
				}
				close(start)
				firstErr, secondErr := <-results, <-results
				require.NoError(t, firstErr)
				require.NoError(t, secondErr)
			} else {
				require.NoError(t, exportDesign(testContext.BaseURL, design, tc.first))
				require.NoError(t, exportDesign(testContext.BaseURL, design, tc.second))
			}

			entries, err := os.ReadDir(outputDir)
			require.NoError(t, err)
			require.Len(t, entries, 2)
			var exported [][]byte
			importDir := t.TempDir()
			for _, filename := range []string{
				strings.Repeat("m", 228) + "_ef1234567890.tar",
				strings.Repeat("m", 225) + "_ef1234567890(1).tar",
			} {
				data, err := os.ReadFile(filepath.Join(outputDir, filename))
				require.NoError(t, err)
				exported = append(exported, data)
				file, err := files.SanitizeFile(data, filename, importDir, files.ValidIacExtensions)
				require.NoError(t, err)
				designFile, err := files.IdentifyFile(file)
				require.NoError(t, err)
				require.Equal(t, core.MesheryDesign, designFile.Type)
			}
			want := [][]byte{archives[tc.first], archives[tc.second]}
			if tc.parallel {
				require.ElementsMatch(t, want, exported)
			} else {
				require.Equal(t, want, exported)
			}
		})
	}
}

func exportOCIArchive(t *testing.T, version string) []byte {
	t.Helper()
	dir := t.TempDir()
	design := fmt.Sprintf("name: my-design\nschemaVersion: designs.meshery.io/v1beta3\nversion: %s\ncomponents: []\n", version)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "design.yml"), []byte(design), 0o600))
	image, err := oci.BuildImage(dir)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "design.tar")
	require.NoError(t, oci.SaveOCIArtifact(image, path, "my-design"))
	archive, err := os.ReadFile(path)
	require.NoError(t, err)
	return archive
}

// TestExportDesignSanitizesName checks that the design name is made safe
// before it is used in the file path, so a name with path separators or ".."
// cannot write outside --output or into a new subdirectory.
func TestExportDesignSanitizesName(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	utils.TokenFlag = utils.GetToken(t)

	const design = "a12b3c4d-5e6f-4890-abcd-ef1234567890"
	tests := []struct {
		name, designName, wantFile string
	}{
		{"parent directory reference", "../escape", ".._escape_ef1234567890.yaml"},
		{"path separator and space", "team/web app", "team_web_app_ef1234567890.yaml"},
		{"windows separator", `team\web`, "team_web_ef1234567890.yaml"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			patternBytes, err := json.Marshal(models.MesheryPattern{Name: tt.designName})
			if err != nil {
				t.Fatal(err)
			}
			httpmock.RegisterResponder("GET", fmt.Sprintf("%s/api/pattern/%s", testContext.BaseURL, design),
				httpmock.NewBytesResponder(http.StatusOK, patternBytes))
			httpmock.RegisterResponder("GET", fmt.Sprintf("%s/api/pattern/download/%s", testContext.BaseURL, design),
				httpmock.NewStringResponder(http.StatusOK, "content"))

			root := t.TempDir()
			prevOutputDir := outputDir
			outputDir = filepath.Join(root, "out")
			defer func() { outputDir = prevOutputDir }()

			if err := exportDesign(testContext.BaseURL, design, "current"); err != nil {
				t.Fatalf("exportDesign: %v", err)
			}

			var written []string
			_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					rel, _ := filepath.Rel(root, path)
					written = append(written, rel)
				}
				return nil
			})
			want := filepath.Join("out", tt.wantFile)
			if len(written) != 1 || written[0] != want {
				t.Fatalf("expected only %s to be written, got %v", want, written)
			}
		})
	}
}

// TestExportCmdRejectsUnknownType checks that an unknown --type fails before
// any request is made, instead of silently exporting the current design.
func TestExportCmdRejectsUnknownType(t *testing.T) {
	_ = utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	defer utils.ResetCommandFlags(DesignCmd, t)
	utils.TokenFlag = utils.GetToken(t)

	DesignCmd.SetArgs([]string{"export", "my-design", "--type", "helm"})
	err := DesignCmd.Execute()
	if err == nil {
		t.Fatal("expected an error for --type helm, got nil")
	}
	if meshkiterrors.GetCode(err) != utils.ErrInvalidArgumentCode {
		t.Fatalf("expected ErrInvalidArgument (%s), got %v", utils.ErrInvalidArgumentCode, err)
	}
	if n := httpmock.GetTotalCallCount(); n != 0 {
		t.Fatalf("expected no requests before rejecting --type, got %d", n)
	}
}

func TestExportOwnerNames(t *testing.T) {
	ctx := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	utils.TokenFlag = utils.GetToken(t)

	joinedID, fallbackID, failedID := uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4())
	blankID := uuid.Must(uuid.NewV4())
	lastName := "Example"
	joined := &user.User{FirstName: "Avery", LastName: &lastName}
	for id, profile := range map[uuid.UUID]struct {
		status int
		body   string
	}{
		joinedID:   {http.StatusOK, `{"firstName":"Unexpected","lastName":"Profile"}`},
		fallbackID: {http.StatusOK, `{"firstName":"Casey","lastName":"Example"}`},
		failedID:   {http.StatusServiceUnavailable, `{}`},
		blankID:    {http.StatusOK, `{"firstName":"","lastName":""}`},
	} {
		httpmock.RegisterResponder("GET", ctx.BaseURL+"/api/user/profile/"+id.String(),
			httpmock.NewStringResponder(profile.status, profile.body))
	}

	rows := []models.MesheryPattern{
		{UserID: &joinedID}, {UserID: &fallbackID, User: &user.User{}}, {UserID: &failedID},
		{UserID: &joinedID, User: joined}, {UserID: &fallbackID}, {UserID: &failedID},
		{UserID: &blankID}, {UserID: &blankID},
		{}, {User: &user.User{FirstName: "Avery"}},
	}
	require.Equal(t, []string{
		"Avery Example", "Casey Example", "N/A", "Avery Example", "Casey Example", "N/A", "N/A", "N/A", "N/A", "Avery",
	}, exportOwnerNames(rows, ctx.BaseURL))
	counts := httpmock.GetCallCountInfo()
	for id, want := range map[uuid.UUID]int{joinedID: 0, fallbackID: 1, failedID: 1, blankID: 1} {
		require.Equal(t, want, counts["GET "+ctx.BaseURL+"/api/user/profile/"+id.String()])
	}
}
