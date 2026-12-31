package handlers

import (
	"archive/tar"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

type roundtripProvider struct {
	*models.DefaultLocalProvider
	patterns map[string]*models.MesheryPattern
}

func (p *roundtripProvider) GetProviderToken(r *http.Request) (string, error) {
	return "test-token", nil
}

func (p *roundtripProvider) GetMesheryPattern(r *http.Request, id string, _ string) ([]byte, error) {
	pat, ok := p.patterns[id]
	if !ok {
		return nil, fmt.Errorf("pattern not found")
	}
	return json.Marshal(pat)
}

func (p *roundtripProvider) SaveMesheryPattern(token string, pattern *models.MesheryPattern) ([]byte, error) {
	if pattern.ID == nil {
		newID := uuid.Must(uuid.NewV4())
		pattern.ID = &newID
	}
	p.patterns[pattern.ID.String()] = pattern
	return json.Marshal(pattern)
}

func TestDesignExportImportRoundtrip(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("logger init: %v", err)
	}
	systemID := uuid.Must(uuid.NewV4())
	user := &models.User{
		ID:        uuid.Must(uuid.NewV4()),
		FirstName: "Test",
		LastName:  "User",
	}

	db, err := database.New(database.Options{
		Engine:   database.SQLITE,
		Filename: filepath.Join(t.TempDir(), "roundtrip.db"),
	})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := db.AutoMigrate(events.Event{}, models.MesheryPattern{}); err != nil {
		t.Fatalf("migrate tables: %v", err)
	}

	rm, err := registry.NewRegistryManager(&db)
	if err != nil {
		t.Fatalf("registry manager init: %v", err)
	}

	h := &Handler{
		config: &models.HandlerConfig{
			EventBroadcaster: models.NewBroadcaster("Events"),
		},
		log:             log,
		SystemID:        &systemID,
		registryManager: rm,
	}

	baseProvider := &models.DefaultLocalProvider{
		EventsPersister:  &models.EventsPersister{DB: &db},
		GenericPersister: &db,
	}

	testCases := []struct {
		name        string
		exportQuery string
		patternFile string
		patternName string
		sourceType  string
		expectError bool
	}{
		{
			name:        "1. Normal input",
			exportQuery: "",
			patternName: "normal-design",
			sourceType:  "design",
			patternFile: `name: normal-design
schemaVersion: designs.meshery.io/v1beta1
version: 0.0.1
components: []
`,
		},
		{
			name:        "2. Empty input",
			exportQuery: "",
			patternName: "empty-design",
			sourceType:  "design",
			patternFile: ``,
			expectError: true,
		},
		{
			name:        "3. Several items",
			exportQuery: "",
			patternName: "multi-service-design",
			sourceType:  "design",
			patternFile: `name: multi-service-design
schemaVersion: designs.meshery.io/v1beta1
version: 0.0.1
components:
  - name: service-a
    component:
      kind: Deployment
      version: apps/v1
  - name: service-b
    component:
      kind: Service
      version: v1
  - name: service-c
    component:
      kind: ConfigMap
      version: v1
`,
		},
		{
			name:        "4. Error case",
			exportQuery: "",
			patternName: "malformed-design",
			sourceType:  "design",
			patternFile: `name: [unclosed list
services: {broken:
`,
			expectError: true,
		},
		{
			name:        "5. Packaged design with metadata after components",
			exportQuery: "?pkg=true",
			patternName: "pkg-design",
			sourceType:  "design",
			patternFile: `components:
  - name: frontend
    component:
      kind: Service
      version: v1
    configuration:
      port: "8080"
relationships: []
metadata:
  displayName: &title pkg-design
version: 0.0.1
schemaVersion: designs.meshery.io/v1beta3
name: *title
`,
		},
		{
			name:        "6. Packaged design stored as JSON",
			exportQuery: "?pkg=true",
			patternName: "json-design",
			sourceType:  "design",
			patternFile: `{"components":[],"version":"1.0.0","name":"json-design","schemaVersion":"designs.meshery.io/v1beta3","metadata":{"revision":"001"}}`,
		},
		{
			name:        "7. Packaged design with inherited name and version",
			exportQuery: "?pkg=true",
			patternName: "merged-design",
			sourceType:  "design",
			patternFile: `components: []
relationships: []
<<: {name: merged-design, version: 1.0.0, metadata: {revision: "001"}}
schemaVersion: designs.meshery.io/v1beta3
`,
		},
		{
			name:        "8. Packaged design with explicit overrides and merged schema",
			exportQuery: "?pkg=true",
			patternName: "override-design",
			sourceType:  "design",
			patternFile: `components: []
metadata:
  defaults: &defaults
    schemaVersion: designs.meshery.io/v1beta3
    name: default-design
    version: "001"
<<: [*defaults, {version: 2.0.0}]
name: override-design
relationships: []
`,
		},
		{
			name:        "9. Packaged design with aliased keys overriding a merge",
			exportQuery: "?pkg=true",
			patternName: "alias-design",
			sourceType:  "design",
			patternFile: `metadata:
  fields: [&identity name, &schema schemaVersion, &release version]
components: []
relationships: []
<<: {name: default-design, version: 0.0.1}
*identity: alias-design
*schema: designs.meshery.io/v1beta3
*release: 1.0.0
`,
		},
		{
			name:        "10. Packaged design with reused scalar anchors",
			exportQuery: "?pkg=true",
			patternName: "anchor-design",
			sourceType:  "design",
			patternFile: `metadata:
  displayName: &label other
  previous: *label
  revision: &revision 1
name: &label anchor-design
version: &revision "001"
schemaVersion: designs.meshery.io/v1beta3
components:
  - name: *label
    configuration:
      revision: *revision
relationships: []
`,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			patID := uuid.Must(uuid.NewV4())
			prov := &roundtripProvider{
				DefaultLocalProvider: baseProvider,
				patterns: map[string]*models.MesheryPattern{
					patID.String(): {
						ID:            &patID,
						Name:          tc.patternName,
						PatternFile:   tc.patternFile,
						SourceContent: []byte(tc.patternFile),
						Type: sql.NullString{
							String: tc.sourceType,
							Valid:  true,
						},
					},
				},
			}

			// --- PATH A: Export ---
			exportURL := "/api/pattern/download/" + patID.String() + tc.exportQuery
			reqA := httptest.NewRequest(http.MethodGet, exportURL, nil)
			reqA = mux.SetURLVars(reqA, map[string]string{"id": patID.String()})
			reqA.Header.Set("token", "test-token")
			recA := httptest.NewRecorder()

			h.DownloadMesheryPatternHandler(recA, reqA, nil, user, prov)

			exportStatus := recA.Code
			exportBody := recA.Body.Bytes()
			contentType := recA.Header().Get("Content-Type")

			t.Logf("[%s] PATH A: Export HTTP Status=%d, Content-Type=%s, BodySize=%d",
				tc.name, exportStatus, contentType, len(exportBody))

			if tc.expectError {
				if exportStatus == http.StatusOK {
					t.Fatalf("[%s] Expected error on malformed input, but export returned HTTP 200.", tc.name)
				}
				t.Logf("[%s] Correctly failed at export stage with status %d.", tc.name, exportStatus)
				return
			}

			if exportStatus != http.StatusOK {
				t.Fatalf("[%s] Export failed: status=%d, body=%s", tc.name, exportStatus, string(exportBody))
			}

			// If export is a tar/archive (as with ?pkg=true), verify its structural integrity
			var extractedDesign []byte
			if tc.exportQuery == "?pkg=true" {
				archiveReader := bytes.NewReader(exportBody)
				tarReader := tar.NewReader(archiveReader)
				foundDesignFile := false
				foundPkgFile := false
				for {
					header, err := tarReader.Next()
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatalf("Corrupt tar archive encountered: %v", err)
					}
					if header.Name == tc.patternName+".yml" {
						foundDesignFile = true
						var readErr error
						extractedDesign, readErr = io.ReadAll(tarReader)
						if readErr != nil {
							t.Fatalf("Failed to read design file from tar archive: %v", readErr)
						}
					}
					if header.Name == "artifacthub-pkg.yml" {
						foundPkgFile = true
					}
				}
				if !foundDesignFile {
					t.Fatalf("Tar archive missing design file %s.yml", tc.patternName)
				}
				if !foundPkgFile {
					t.Fatalf("Tar archive missing metadata file artifacthub-pkg.yml")
				}

				// Check the packaged YAML itself before the import path normalizes it.
				require.YAMLEq(t, tc.patternFile, string(extractedDesign))
				var doc yaml.Node
				require.NoError(t, yaml.Unmarshal(extractedDesign, &doc))
				require.Len(t, doc.Content, 1)
				require.Equal(t, yaml.MappingNode, doc.Content[0].Kind)
				require.Zero(t, doc.Content[0].Style&yaml.FlowStyle)
				fields := doc.Content[0].Content
				require.GreaterOrEqual(t, len(fields), 6)
				require.Equal(t, "name", fields[0].Value)
				require.Equal(t, "schemaVersion", fields[2].Value)
				require.Equal(t, "version", fields[4].Value)

				// Check for trailing content after archive EOF, ensuring that any
				// remaining bytes beyond the tar end-of-archive marker consist strictly of zero padding
				trailingBytes, err := io.ReadAll(archiveReader)
				if err != nil {
					t.Fatalf("Error reading trailing content from tar stream: %v", err)
				}
				for i, b := range trailingBytes {
					if b != 0 {
						t.Fatalf("Archive has non-zero trailing content after archive EOF at offset %d: byte=%x", i, b)
					}
				}
				if len(exportBody)%512 != 0 {
					t.Errorf("Archive binary payload has invalid block alignment: length %d not a multiple of 512 (trailing bytes appended)", len(exportBody))
				}
			}

			// --- PATH B: Import ---
			payloadData := exportBody
			importFileName := tc.patternName + ".yml"
			if tc.exportQuery == "?pkg=true" {
				// The artifacthub package export is an archive containing both
				// <pattern-name>.yml and artifacthub-pkg.yml. For direct design import
				// via POST /api/pattern, the import endpoint accepts the design YAML
				// extracted from the package.
				payloadData = extractedDesign
			}
			var importBody pattern.MesheryPatternImportRequestBody
			if err := importBody.FromMesheryPatternImportFilePayload(pattern.MesheryPatternImportFilePayload{
				Name:     &tc.patternName,
				FileName: importFileName,
				File:     payloadData,
			}); err != nil {
				t.Fatalf("Failed to create import body: %v", err)
			}
			importJSON, _ := json.Marshal(importBody)

			reqB := httptest.NewRequest(http.MethodPost, "/api/pattern/import", bytes.NewReader(importJSON))
			reqB.Header.Set("token", "test-token")
			reqB = reqB.WithContext(context.WithValue(reqB.Context(), models.TokenCtxKey, "test-token"))
			recB := httptest.NewRecorder()

			h.DesignFileImportHandler(recB, reqB, nil, user, prov)

			importStatus := recB.Code
			importResp := recB.Body.Bytes()
			t.Logf("[%s] PATH B: Import HTTP Status=%d, Body=%s", tc.name, importStatus, string(importResp))

			if importStatus != http.StatusOK && importStatus != http.StatusCreated {
				t.Fatalf("Exported design could not be re-imported: status=%d body=%s", importStatus, string(importResp))
			}
		})
	}
}

func TestPackagedDesignYAMLCollectionAliases(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
	}{
		{"simple collection alias", "metadata: {defaults: &m [one, two]}\nname: *m"},
		{"nested alias", "metadata: {label: &l example, defaults: &m {label: *l}}\nname: *m"},
		{"inherited nested alias", "metadata: {label: &l example, defaults: &m {label: *l}}\n<<: {name: *m}"},
		{"inline collection with nested alias", "metadata: {label: &l example}\nname: [*l]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := tc.input + "\nversion: 1.0.0\n"
			out, err := packagedDesignYAML([]byte(input))
			require.NoError(t, err)

			var want, got map[string]any
			require.NoError(t, yaml.Unmarshal([]byte(input), &want))
			require.NoError(t, yaml.Unmarshal(out, &got))
			require.Equal(t, want, got)
			require.True(t, bytes.HasPrefix(out, []byte("version: ")), "scalar identity fields should still move first")
		})
	}
}

// TestOriginalOCIExportImportRoundtrip covers importing an OCI image tarball,
// downloading its original source, and reimporting the unchanged archive.
// The CLI's file extension and byte preservation are tested separately in
// TestExportDesignFileExtension.
func TestOriginalOCIExportImportRoundtrip(t *testing.T) {
	archive := legacyOCIExport(t)
	t.Run("regular archive members", func(t *testing.T) {
		checkOriginalOCIExportImportRoundtrip(t, archive)
	})
	t.Run("linked archive members", func(t *testing.T) {
		checkOriginalOCIExportImportRoundtrip(t, linkedOCIArchive(t, archive))
	})
	sparse := sparseOCIArchive(t, archive)
	t.Run("GNU sparse archive members", func(t *testing.T) {
		checkOriginalOCIExportImportRoundtrip(t, sparse)
	})
	data, ok := fileInTar(archive, "manifest.json")
	require.True(t, ok)
	var manifest tarball.Manifest
	require.NoError(t, json.Unmarshal([]byte(data), &manifest))
	require.Len(t, manifest, 1)
	t.Run("unreferenced hard link to config", func(t *testing.T) {
		checkOriginalOCIExportImportRoundtrip(t, appendOCIHardLink(t, archive, "config-alias", manifest[0].Config))
	})
	t.Run("hard link to GNU sparse config", func(t *testing.T) {
		checkOriginalOCIExportImportRoundtrip(t, appendOCIHardLink(t, sparse, "config-alias", manifest[0].Config))
	})
}

func checkOriginalOCIExportImportRoundtrip(t *testing.T, archive []byte) {
	t.Helper()
	fixture := newPatternPOSTFixture(t)
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	provider := &identityImportProvider{fixture.provider}

	importArchive := func(name, filename string, content []byte) uuid.UUID {
		t.Helper()
		var body pattern.MesheryPatternImportRequestBody
		require.NoError(t, body.FromMesheryPatternImportFilePayload(pattern.MesheryPatternImportFilePayload{
			Name: &name, FileName: filename, File: content,
		}))
		data, err := json.Marshal(body)
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/api/pattern/import", bytes.NewReader(data))
		rec := httptest.NewRecorder()
		fixture.h.DesignFileImportHandler(rec, req, nil, user, provider)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var imported []models.MesheryPattern
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &imported))
		require.Len(t, imported, 1)
		require.NotNil(t, imported[0].ID)
		return *imported[0].ID
	}

	originalID := importArchive("original-oci", "source.tar", archive)
	saved := fixture.load(t, originalID)
	require.Equal(t, archive, saved.SourceContent)
	require.True(t, saved.Type.Valid)
	id := originalID.String()

	req := httptest.NewRequest(http.MethodGet, "/api/pattern/download/"+id+"/"+saved.Type.String, nil)
	req = mux.SetURLVars(req, map[string]string{"id": id, "sourcetype": saved.Type.String})
	rec := httptest.NewRecorder()
	fixture.h.GetMesheryPatternSourceHandler(rec, req, nil, user, provider)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "application/tar", rec.Header().Get("Content-Type"))
	require.Equal(t, archive, rec.Body.Bytes())

	kind, params, err := mime.ParseMediaType(rec.Header().Get("Content-Disposition"))
	require.NoError(t, err)
	require.Equal(t, "attachment", kind)
	require.Equal(t, id+".tar", params["filename"])

	reimportedID := importArchive("reimported-oci", params["filename"], rec.Body.Bytes())
	require.NotEqual(t, originalID, reimportedID)
	original := fixture.load(t, originalID)
	reimported := fixture.load(t, reimportedID)
	require.Equal(t, "original-oci", original.Name)
	require.Equal(t, "reimported-oci", reimported.Name)
	require.Equal(t, archive, original.SourceContent)
	require.Equal(t, archive, reimported.SourceContent)
}

func linkedOCIArchive(t *testing.T, archive []byte) []byte {
	t.Helper()
	reader := tar.NewReader(bytes.NewReader(archive))
	var linked bytes.Buffer
	writer := tar.NewWriter(&linked)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		require.Equal(t, byte(tar.TypeReg), header.Typeflag)
		require.Equal(t, filepath.Base(header.Name), header.Name)
		name := header.Name
		require.NoError(t, writer.WriteHeader(&tar.Header{
			Name: name, Typeflag: tar.TypeLink, Linkname: "links/" + name, Mode: 0o644,
		}))
		require.NoError(t, writer.WriteHeader(&tar.Header{
			Name: "links/" + name, Typeflag: tar.TypeSymlink, Linkname: "../members/" + name, Mode: 0o644,
		}))
		header.Name = "members/" + name
		require.NoError(t, writer.WriteHeader(header))
		_, err = io.Copy(writer, reader)
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	return linked.Bytes()
}

func sparseOCIArchive(t *testing.T, archive []byte) []byte {
	t.Helper()
	reader := tar.NewReader(bytes.NewReader(archive))
	var sparse bytes.Buffer
	writer := tar.NewWriter(&sparse)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		payload, err := io.ReadAll(reader)
		require.NoError(t, err)
		require.NotEmpty(t, payload)
		logicalSize := len(payload)
		if strings.HasSuffix(header.Name, ".tar.gz") {
			require.Zero(t, payload[logicalSize-1])
			payload = payload[:logicalSize-1]
		}
		header.Format = tar.FormatGNU
		header.Size = int64(len(payload))
		require.NoError(t, writer.WriteHeader(header))

		const tarBlockSize = 512
		block := sparse.Bytes()[sparse.Len()-tarBlockSize:]
		checksumField := block[148:156]
		sparseOffset, sparseLength, realSize := block[386:398], block[398:410], block[483:495]
		block[156] = tar.TypeGNUSparse
		copy(sparseOffset, "00000000000\x00")
		copy(sparseLength, fmt.Sprintf("%011o\x00", len(payload)))
		copy(realSize, fmt.Sprintf("%011o\x00", logicalSize))
		copy(checksumField, "        ")
		var checksum int
		for _, b := range block {
			checksum += int(b)
		}
		copy(checksumField, fmt.Sprintf("%06o\x00 ", checksum))

		_, err = writer.Write(payload)
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	return sparse.Bytes()
}
