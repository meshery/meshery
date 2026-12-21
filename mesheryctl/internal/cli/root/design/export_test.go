package design

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/gofrs/uuid"
	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/files"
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
		searchURL := fmt.Sprintf("%s/api/pattern?search=%s", testContext.BaseURL, url.QueryEscape(patternName))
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
		searchURL := fmt.Sprintf("%s/api/pattern?search=%s", testContext.BaseURL, url.QueryEscape(patternName))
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

	tests := []struct {
		name     string
		patterns []models.MesheryPattern
		wantID   string
	}{
		{name: "one match returns its ID", patterns: []models.MesheryPattern{{ID: &patternID, Name: "my-design"}}, wantID: patternID.String()},
		{name: "no match returns an error", patterns: []models.MesheryPattern{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, err := json.Marshal(models.PatternsAPIResponse{TotalCount: uint(len(tt.patterns)), Patterns: tt.patterns})
			if err != nil {
				t.Fatal(err)
			}
			searchURL := fmt.Sprintf("%s/api/pattern?search=%s", testContext.BaseURL, url.QueryEscape("my-design"))
			httpmock.RegisterResponder("GET", searchURL, httpmock.NewStringResponder(http.StatusOK, string(body)))

			id, err := fetchPatternIDByName(testContext.BaseURL, "my-design")
			if tt.wantID == "" {
				wantCode := meshkiterrors.GetCode(ErrDesignNotFound("my-design"))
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

func TestGenerateFilename(t *testing.T) {
	const id = "a12b3c4d-5e6f-4890-abcd-ef1234567890"
	tests := []struct {
		designType, sourceType, want string
	}{
		{"current", "", "my-design_ef1234567890.yaml"},
		{"oci", "", "my-design_ef1234567890.tar"},
		{"original", string(models.HelmChart), "my-design_ef1234567890.tar.gz"},
		{"original", string(models.K8sManifest), "my-design_ef1234567890.yaml"},
		{"original", string(models.DockerCompose), "my-design_ef1234567890.yaml"},
	}
	for _, tt := range tests {
		t.Run(tt.designType+"/"+tt.sourceType, func(t *testing.T) {
			if got, _ := generateFilename("my-design", id, tt.designType, tt.sourceType, ""); got != tt.want {
				t.Fatalf("generateFilename(%q, %q) = %q, want %q", tt.designType, tt.sourceType, got, tt.want)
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

	// The CLI does not parse OCI archives, but must preserve binary tar bytes.
	var archive bytes.Buffer
	tw := tar.NewWriter(&archive)
	payload := []byte{0, 0xff, 0x80, 0x01, 0x02}
	if err := tw.WriteHeader(&tar.Header{Name: "payload", Mode: 0o644, Size: int64(len(payload))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}

	longName := strings.Repeat("é", 119)
	generatedName := strings.Repeat("é", 116)
	tests := []struct {
		name, designType, sourceType, downloadPath, wantFile, contentType, repeatFormat, displayName string
	}{
		{"current design is yaml", "current", "meshery-design", "", "my-design_ef1234567890.yaml", "", "(%d)my-design_ef1234567890", ""},
		{"generated OCI archive keeps its full name", "oci", string(models.Design), "?oci=true", generatedName + "_ef1234567890.tar", "application/tar", "(%d)" + generatedName + "_ef1234567890.tar", generatedName},
		{"original kubernetes manifest is yaml", "original", string(models.K8sManifest), "/Kubernetes%20Manifest", "my-design_ef1234567890.yaml", "", "(%d)my-design_ef1234567890", ""},
		{"original kubernetes manifest with tar media type is yaml", "original", string(models.K8sManifest), "/Kubernetes%20Manifest", "my-design_ef1234567890.yaml", "application/x-tar", "(%d)my-design_ef1234567890", ""},
		{"original docker compose with tar media type is yaml", "original", string(models.DockerCompose), "/Docker%20Compose", "my-design_ef1234567890.yaml", "application/x-tar", "(%d)my-design_ef1234567890", ""},
		{"original helm chart is a gzipped tar", "original", string(models.HelmChart), "/Helm%20Chart", "my-design_ef1234567890.tar.gz", "application/x-tar", "(%d)my-design_ef1234567890.tar", ""},
		{"original OCI archive is a tar", "original", "meshery-design", "/meshery-design", "my-design_ef1234567890.tar", "application/tar", "my-design_ef1234567890(%d).tar", ""},
		{"original Design archive is a tar", "original", string(models.Design), "/Design", "my-design_ef1234567890.tar", "application/x-tar", "my-design_ef1234567890(%d).tar", ""},
		{"original text design is yaml", "original", "meshery-design", "/meshery-design", "my-design_ef1234567890.yaml", "application/x-yaml", "(%d)my-design_ef1234567890", ""},
		{"original legacy text design is yaml", "original", string(models.Design), "/Design", "my-design_ef1234567890.yaml", "application/x-yaml", "(%d)my-design_ef1234567890", ""},
		{"long original OCI archive can be reimported", "original", "meshery-design", "/meshery-design", "_ef1234567890.tar", "application/tar", "_ef1234567890(%d).tar", longName},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pattern := models.MesheryPattern{Name: "my-design"}
			if tt.displayName != "" {
				pattern.Name = tt.displayName
			}
			pattern.Type.String, pattern.Type.Valid = tt.sourceType, true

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
			originalOCI := tt.designType == "original" && isTar
			if isTar {
				content = archive.Bytes()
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
			var prefix string
			if originalOCI && tt.displayName != "" {
				entries, err := os.ReadDir(outputDir)
				if err != nil || len(entries) != 1 {
					t.Fatalf("first export wrote %d files: %v", len(entries), err)
				}
				var ok bool
				prefix, ok = strings.CutSuffix(entries[0].Name(), tt.wantFile)
				if !ok || prefix == "" || !strings.HasPrefix(tt.displayName, prefix) || !utf8.ValidString(prefix) {
					t.Fatalf("expected a valid shortened display name followed by %q, got %q", tt.wantFile, entries[0].Name())
				}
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

			filenames := []string{prefix + tt.wantFile}
			for i := 1; i <= repeats; i++ {
				filenames = append(filenames, prefix+fmt.Sprintf(tt.repeatFormat, i))
			}
			var importDir string
			if originalOCI {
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
				if originalOCI {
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
