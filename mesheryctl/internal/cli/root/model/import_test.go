package model

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"

	// this import will be kept during the /api/meshmodels deprecation window
	// https://github.com/meshery/schemas/blob/1ff443e239d14d2a4415e4dca2bdfa4e306b52e2/build/lib/config.js#L116
	"github.com/meshery/meshery/server/models"
	schemav1beta1 "github.com/meshery/schemas/models/v1beta1"
	"github.com/stretchr/testify/assert"
)

func TestHasCSVs(t *testing.T) {
	tests := []struct {
		name           string
		dirPath        string
		expectedResult bool
	}{
		{
			name:           "directory with CSVs",
			dirPath:        "./fixtures/with_csvs",
			expectedResult: true,
		},
		{
			name:           "directory without CSVs",
			dirPath:        "./fixtures/without_csvs",
			expectedResult: false,
		},
		{
			name:           "non-existent directory",
			dirPath:        "./fixtures/invalid_path",
			expectedResult: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res := hasCSVs(tc.dirPath)

			assert.Equal(t, tc.expectedResult, res)
		})
	}
}

func TestImportModelReturnsErrorForURLImportFailure(t *testing.T) {
	defer utils.ResetCommandFlags(ModelCmd, t)
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	errMessage := "internal server error"
	utils.TokenFlag = utils.GetToken(t)
	mesheryctlflags.InitValidators(ModelCmd)

	httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/registry/register",
		httpmock.NewStringResponder(500, errMessage))

	buf := utils.SetupMeshkitLoggerTesting(t, false)
	ModelCmd.SetArgs([]string{"import", "https://example.com/model"})
	ModelCmd.SetOut(buf)

	err := ModelCmd.Execute()
	if err == nil {
		t.Fatal("expected an error but command succeeded")
	}

	utils.AssertMeshkitErrorsEqual(t, err, utils.ErrMesheryServerInternalError(errors.New(errMessage)))
}

func setupModelImportTest(t *testing.T) (*utils.TestHelper, *bytes.Buffer) {
	t.Helper()
	t.Cleanup(func() {
		utils.ResetCommandFlags(ModelCmd, t)
	})
	testContext := utils.InitTestEnvironment(t)
	t.Cleanup(func() {
		utils.StopMockery(t)
	})
	oldToken := utils.TokenFlag
	t.Cleanup(func() {
		utils.TokenFlag = oldToken
	})
	utils.TokenFlag = utils.GetToken(t)
	mesheryctlflags.InitValidators(ModelCmd)

	buf := utils.SetupMeshkitLoggerTesting(t, false)
	ModelCmd.SetOut(buf)
	return testContext, buf
}

func TestImportModelArgsValidation(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		expectedErr error
	}{
		{
			name:        "missing --file flag and positional argument",
			args:        []string{"import"},
			expectedErr: utils.ErrInvalidArgument(fmt.Errorf("either --file [ file | filepath | URL ] or an argument must be specified\n\n%s", errImportUsageMsg)),
		},
		{
			name:        "both --file flag and positional argument provided",
			args:        []string{"import", "--file", "a.tar", "b.tar"},
			expectedErr: utils.ErrInvalidArgument(fmt.Errorf("cannot specify both a positional argument and the --file flag\n\n%s", errImportUsageMsg)),
		},
		{
			name:        "both -f flag and positional argument provided",
			args:        []string{"import", "-f", "https://example.com/a", "https://example.com/b"},
			expectedErr: utils.ErrInvalidArgument(fmt.Errorf("cannot specify both a positional argument and the --file flag\n\n%s", errImportUsageMsg)),
		},
		{
			name:        "whitespace-only --file flag with positional argument",
			args:        []string{"import", "--file", "   ", "b.tar"},
			expectedErr: utils.ErrInvalidArgument(fmt.Errorf("cannot specify both a positional argument and the --file flag\n\n%s", errImportUsageMsg)),
		},
		{
			name:        "empty --file flag",
			args:        []string{"import", "--file", ""},
			expectedErr: utils.ErrInvalidArgument(fmt.Errorf("file path cannot be empty\n\n%s", errImportUsageMsg)),
		},
		{
			name:        "whitespace-only --file flag",
			args:        []string{"import", "--file", "   "},
			expectedErr: utils.ErrInvalidArgument(fmt.Errorf("file path cannot be empty\n\n%s", errImportUsageMsg)),
		},
		{
			name:        "empty positional argument",
			args:        []string{"import", ""},
			expectedErr: utils.ErrInvalidArgument(fmt.Errorf("either --file [ file | filepath | URL ] or an argument must be specified\n\n%s", errImportUsageMsg)),
		},
		{
			name:        "whitespace-only positional argument",
			args:        []string{"import", "   "},
			expectedErr: utils.ErrInvalidArgument(fmt.Errorf("either --file [ file | filepath | URL ] or an argument must be specified\n\n%s", errImportUsageMsg)),
		},
		{
			name:        "too many positional arguments",
			args:        []string{"import", "a.tar", "b.tar"},
			expectedErr: utils.ErrInvalidArgument(fmt.Errorf("too many arguments\n\n%s", errImportUsageMsg)),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setupModelImportTest(t)
			ModelCmd.SetArgs(tc.args)

			err := ModelCmd.Execute()
			if err == nil {
				t.Fatalf("expected error %v, got nil", tc.expectedErr)
			}

			utils.AssertMeshkitErrorsEqual(t, err, tc.expectedErr)
			assert.Equal(t, 0, httpmock.GetTotalCallCount())
		})
	}
}

func TestImportModelTrimsWhitespaceInputs(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		expectedURL string
	}{
		{
			name:        "trims whitespace around --file URL",
			args:        []string{"import", "--file", "  https://example.com/model  "},
			expectedURL: "https://example.com/model",
		},
		{
			name:        "trims whitespace around positional URL",
			args:        []string{"import", "  https://example.com/model  "},
			expectedURL: "https://example.com/model",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			testContext, _ := setupModelImportTest(t)

			var capturedURL string
			var capturedUploadType string
			httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/registry/register",
				func(req *http.Request) (*http.Response, error) {
					body, err := io.ReadAll(req.Body)
					if err != nil {
						return nil, err
					}
					var payload struct {
						UploadType string `json:"uploadType"`
						ImportBody struct {
							Url string `json:"url"`
						} `json:"importBody"`
					}
					if err := json.Unmarshal(body, &payload); err != nil {
						return nil, err
					}
					capturedUploadType = payload.UploadType
					capturedURL = payload.ImportBody.Url
					return httpmock.NewStringResponse(200, `{"entityCount":{"modelCount":1},"entityTypeSummary":{"successfulModels":[{"DisplayName":"Test","Model":"test","Version":"v1.0.0"}]},"modelName":["test"]}`), nil
				})

			ModelCmd.SetArgs(tc.args)

			err := ModelCmd.Execute()
			assert.NoError(t, err)
			assert.Equal(t, "urlImport", capturedUploadType)
			assert.Equal(t, tc.expectedURL, capturedURL)
		})
	}
}

// The relationships CSV is optional, so both commands have to send a directory
// that holds only the models and components CSVs.
func TestModelFromCSVDirectory(t *testing.T) {
	tests := []struct {
		name    string
		command string
		files   []string
	}{
		{
			name:    "import with a relationships CSV",
			command: "import",
			files:   []string{"Models.csv", "Components.csv", "Relationships.csv"},
		},
		{
			name:    "import without a relationships CSV",
			command: "import",
			files:   []string{"Models.csv", "Components.csv"},
		},
		{
			name:    "generate with a relationships CSV",
			command: "generate",
			files:   []string{"Models.csv", "Components.csv", "Relationships.csv"},
		},
		{
			name:    "generate without a relationships CSV",
			command: "generate",
			files:   []string{"Models.csv", "Components.csv"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			testContext, _ := setupModelImportTest(t)

			dir := t.TempDir()
			sent := map[string]string{}
			for _, file := range tc.files {
				data, err := os.ReadFile(filepath.Join("fixtures", "templates", "template-csvs", file))
				assert.NoError(t, err)
				assert.NoError(t, os.WriteFile(filepath.Join(dir, file), data, 0o600))
				sent[file] = base64.StdEncoding.EncodeToString(data)
			}

			var request schemav1beta1.ImportRequest
			httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/registry/register",
				func(req *http.Request) (*http.Response, error) {
					if err := json.NewDecoder(req.Body).Decode(&request); err != nil {
						return nil, err
					}
					return httpmock.NewStringResponse(200, `{"entityCount":{"modelCount":1},"entityTypeSummary":{"successfulModels":[{"DisplayName":"Test","Model":"test","Version":"v1.0.0"}]},"modelName":["test"]}`), nil
				})

			ModelCmd.SetArgs([]string{tc.command, "--file", dir})

			assert.NoError(t, ModelCmd.Execute())
			assert.Equal(t, "csv", request.UploadType)
			assert.Equal(t, "data:text/csv;base64,"+sent["Models.csv"], request.ImportBody.ModelCsv)
			assert.Equal(t, "data:text/csv;base64,"+sent["Components.csv"], request.ImportBody.ComponentCsv)
			assert.Equal(t, "data:text/csv;base64,"+sent["Relationships.csv"], request.ImportBody.RelationshipCSV)
		})
	}
}

// Only a missing relationships CSV is fine. One that is there but cannot be
// read has to stop both commands before anything is sent.
func TestModelFromCSVDirectoryWithUnreadableRelationships(t *testing.T) {
	for _, command := range []string{"import", "generate"} {
		t.Run(command, func(t *testing.T) {
			setupModelImportTest(t)

			dir := t.TempDir()
			for _, file := range []string{"Models.csv", "Components.csv"} {
				data, err := os.ReadFile(filepath.Join("fixtures", "templates", "template-csvs", file))
				assert.NoError(t, err)
				assert.NoError(t, os.WriteFile(filepath.Join(dir, file), data, 0o600))
			}
			// An empty file has no header to read. GetCsv skips directories, so
			// a directory with this name would count as no relationships CSV.
			assert.NoError(t, os.WriteFile(filepath.Join(dir, "Relationships.csv"), nil, 0o600))

			ModelCmd.SetArgs([]string{command, "--file", dir})

			assert.Error(t, ModelCmd.Execute())
			assert.Equal(t, 0, httpmock.GetTotalCallCount())
		})
	}
}

func TestDisplaySuccessfulRelationships_PanicGuards(t *testing.T) {
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	tests := []struct {
		name              string
		response          *models.RegistryAPIResponse
		model             string
		expectedStrings   []string
		unexpectedStrings []string
	}{
		{
			name: "valid relationship with from and to",
			response: &models.RegistryAPIResponse{
				EntityTypeSummary: models.EntityTypeSummary{
					SuccessfulRelationships: []map[string]interface{}{
						{
							"Kind":             "hierarchical",
							"Subtype":          "inventory",
							"RelationshipType": "parent",
							"Model":            "kubernetes",
							"Selectors": []interface{}{
								map[string]interface{}{
									"allow": map[string]interface{}{
										"from": []interface{}{
											map[string]interface{}{"kind": "Namespace"},
										},
										"to": []interface{}{
											map[string]interface{}{"kind": "Pod"},
										},
									},
								},
							},
						},
					},
				},
			},
			model:           "kubernetes",
			expectedStrings: []string{"Namespace", "Pod"},
		},
		{
			name: "empty from slice does not panic",
			response: &models.RegistryAPIResponse{
				EntityTypeSummary: models.EntityTypeSummary{
					SuccessfulRelationships: []map[string]interface{}{
						{
							"Kind":             "hierarchical",
							"Subtype":          "inventory",
							"RelationshipType": "parent",
							"Model":            "kubernetes",
							"Selectors": []interface{}{
								map[string]interface{}{
									"allow": map[string]interface{}{
										"from": []interface{}{},
										"to": []interface{}{
											map[string]interface{}{"kind": "Pod"},
										},
									},
								},
							},
						},
					},
				},
			},
			model: "kubernetes",
		},
		{
			name: "empty to slice does not panic",
			response: &models.RegistryAPIResponse{
				EntityTypeSummary: models.EntityTypeSummary{
					SuccessfulRelationships: []map[string]interface{}{
						{
							"Kind":             "hierarchical",
							"Subtype":          "inventory",
							"RelationshipType": "parent",
							"Model":            "kubernetes",
							"Selectors": []interface{}{
								map[string]interface{}{
									"allow": map[string]interface{}{
										"from": []interface{}{
											map[string]interface{}{"kind": "Namespace"},
										},
										"to": []interface{}{},
									},
								},
							},
						},
					},
				},
			},
			model: "kubernetes",
		},
		{
			name: "missing or empty kind in from and to maps does not panic",
			response: &models.RegistryAPIResponse{
				EntityTypeSummary: models.EntityTypeSummary{
					SuccessfulRelationships: []map[string]interface{}{
						{
							"Kind":             "hierarchical",
							"Subtype":          "inventory",
							"RelationshipType": "parent",
							"Model":            "kubernetes",
							"Selectors": []interface{}{
								map[string]interface{}{
									"allow": map[string]interface{}{
										"from": []interface{}{
											map[string]interface{}{},
										},
										"to": []interface{}{
											map[string]interface{}{"kind": ""},
										},
									},
								},
								map[string]interface{}{
									"allow": map[string]interface{}{
										"from": []interface{}{
											map[string]interface{}{"kind": nil},
										},
										"to": []interface{}{
											map[string]interface{}{"kind": 12345},
										},
									},
								},
							},
						},
					},
				},
			},
			model: "kubernetes",
		},
		{
			name: "malformed and non-slice selectors do not panic",
			response: &models.RegistryAPIResponse{
				EntityTypeSummary: models.EntityTypeSummary{
					SuccessfulRelationships: []map[string]interface{}{
						{
							"Kind":      123,
							"Selectors": "not-a-slice",
							"Model":     "kubernetes",
						},
						{
							"Kind":  "edge",
							"Model": "kubernetes",
							"Selectors": []interface{}{
								"not-a-map",
								map[string]interface{}{
									"allow": "not-a-map",
								},
								map[string]interface{}{
									"allow": map[string]interface{}{
										"from": "not-a-slice",
										"to":   123,
									},
								},
								map[string]interface{}{
									"allow": map[string]interface{}{
										"from": []interface{}{"not-a-map"},
										"to":   []interface{}{123},
									},
								},
							},
						},
					},
				},
			},
			model: "kubernetes",
		},
		{
			name: "missing or non-string Kind, Subtype, RelationshipType, or Model is skipped without panic",
			response: &models.RegistryAPIResponse{
				EntityTypeSummary: models.EntityTypeSummary{
					SuccessfulRelationships: []map[string]interface{}{
						{
							"Kind":             nil,
							"Subtype":          "inventory",
							"RelationshipType": "parent",
							"Model":            "kubernetes",
							"Selectors": []interface{}{
								map[string]interface{}{
									"allow": map[string]interface{}{
										"from": []interface{}{map[string]interface{}{"kind": "InvalidKindNode"}},
										"to":   []interface{}{map[string]interface{}{"kind": "TargetNode"}},
									},
								},
							},
						},
						{
							"Kind":             "hierarchical",
							"Subtype":          123,
							"RelationshipType": "parent",
							"Model":            "kubernetes",
							"Selectors": []interface{}{
								map[string]interface{}{
									"allow": map[string]interface{}{
										"from": []interface{}{map[string]interface{}{"kind": "InvalidSubtypeNode"}},
										"to":   []interface{}{map[string]interface{}{"kind": "TargetNode"}},
									},
								},
							},
						},
						{
							"Kind":             "hierarchical",
							"Subtype":          "inventory",
							"RelationshipType": false,
							"Model":            "kubernetes",
							"Selectors": []interface{}{
								map[string]interface{}{
									"allow": map[string]interface{}{
										"from": []interface{}{map[string]interface{}{"kind": "InvalidRelTypeNode"}},
										"to":   []interface{}{map[string]interface{}{"kind": "TargetNode"}},
									},
								},
							},
						},
						{
							"Kind":             "hierarchical",
							"Subtype":          "inventory",
							"RelationshipType": "parent",
							"Model":            nil,
							"Selectors": []interface{}{
								map[string]interface{}{
									"allow": map[string]interface{}{
										"from": []interface{}{map[string]interface{}{"kind": "InvalidModelNode"}},
										"to":   []interface{}{map[string]interface{}{"kind": "TargetNode"}},
									},
								},
							},
						},
					},
				},
			},
			model:             "kubernetes",
			unexpectedStrings: []string{"InvalidKindNode", "InvalidSubtypeNode", "InvalidRelTypeNode", "InvalidModelNode"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rescueStdout := os.Stdout
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatalf("failed to create pipe: %v", err)
			}
			os.Stdout = w

			defer func() {
				_ = w.Close()
				_ = r.Close()
				os.Stdout = rescueStdout
			}()

			defer func() {
				if rVal := recover(); rVal != nil {
					t.Fatalf("displaySuccessfulRelationships panicked on %s: %v", tt.name, rVal)
				}
			}()

			displaySuccessfulRelationships(tt.response, tt.model)

			_ = w.Close()
			var buf bytes.Buffer
			_, _ = io.Copy(&buf, r)
			output := buf.String()

			for _, expected := range tt.expectedStrings {
				assert.Contains(t, output, expected)
			}
			for _, unexpected := range tt.unexpectedStrings {
				assert.NotContains(t, output, unexpected)
			}
		})
	}
}

func TestBuildDescription(t *testing.T) {
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	tests := []struct {
		name  string
		input interface{}
		want  string
	}{
		{
			name:  "normal text",
			input: []interface{}{"first", "second"},
			want:  "first second",
		},
		{
			name:  "empty list",
			input: []interface{}{},
			want:  "",
		},
		{
			name:  "missing description",
			input: nil,
			want:  "",
		},
		{
			name:  "item that is not a string",
			input: []interface{}{"first", 42, nil, "second"},
			want:  "first second",
		},
		{
			name:  "value that is not a list",
			input: "plain text",
			want:  "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, buildDescription(tt.input, "description"))
		})
	}
}

func TestBuildDescriptionList(t *testing.T) {
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	tests := []struct {
		name  string
		input interface{}
		want  string
	}{
		{
			name:  "normal text",
			input: []interface{}{"first", "second"},
			want:  "- first\n  - second",
		},
		{
			name:  "empty list",
			input: []interface{}{},
			want:  "",
		},
		{
			name:  "missing description",
			input: nil,
			want:  "",
		},
		{
			name:  "item that is not a string",
			input: []interface{}{"first", 42, nil, "second"},
			want:  "- first\n  - second",
		},
		{
			name:  "value that is not a list",
			input: map[string]interface{}{"first": "second"},
			want:  "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, buildDescriptionList(tt.input, "description"))
		})
	}
}

func TestBuildEntityTypeLine_PanicGuards(t *testing.T) {
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	tests := []struct {
		name        string
		names       []interface{}
		entityTypes []interface{}
		modelName   string
		expected    string
	}{
		{
			name:        "valid components and relationships",
			names:       []interface{}{"test-model", "test-model"},
			entityTypes: []interface{}{"component", "relationship"},
			modelName:   "test-model",
			expected:    " 1 entity of type component and 1 entity of type relationship",
		},
		{
			name:        "non-string name and entity type do not panic",
			names:       []interface{}{123, nil, "test-model"},
			entityTypes: []interface{}{true, nil, "component"},
			modelName:   "test-model",
			expected:    " 1 entity of type component",
		},
		{
			name:        "empty inputs",
			names:       []interface{}{},
			entityTypes: []interface{}{},
			modelName:   "test-model",
			expected:    "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("buildEntityTypeLine panicked on %s: %v", tt.name, r)
				}
			}()
			line := buildEntityTypeLine(tt.names, tt.entityTypes, "desc", "cause", "remediation", tt.modelName)
			assert.Equal(t, tt.expected, line)
		})
	}
}

func TestBuildEntityTypeLineHandlesBothUnknownCasings(t *testing.T) {
	for _, tt := range []struct {
		name      string
		modelName string
	}{
		{name: "empty model name", modelName: ""},
		{name: "named model", modelName: "broken-model"},
	} {
		for _, entityType := range []string{"Unknown", "unknown"} {
			t.Run(tt.name+"/"+entityType, func(t *testing.T) {
				logs := utils.SetupMeshkitLoggerTesting(t, false)
				line := buildEntityTypeLine(
					[]interface{}{"broken-model"},
					[]interface{}{entityType},
					"long description", "", "", tt.modelName,
				)
				assert.Equal(t, "", line)
				assert.Contains(t, logs.String(),
					"Error encountered while importing model broken-model")
			})
		}
	}
}

// A path that does not exist is a mesheryctl file read error, not a server one.
func TestImportModelMissingPathIsFileReadError(t *testing.T) {
	setupModelImportTest(t)
	missing := filepath.Join(t.TempDir(), "nosuch.tar")
	ModelCmd.SetArgs([]string{"import", "-f", missing})

	err := ModelCmd.Execute()
	if err == nil {
		t.Fatal("expected an error for a path that does not exist")
	}
	if code := meshkiterrors.GetCode(err); code != utils.ErrFileReadCode {
		t.Errorf("got error code %q, want %q", code, utils.ErrFileReadCode)
	}
	// The user needs the path to fix the command, so it must stay in the text.
	if !strings.Contains(err.Error(), missing) {
		t.Errorf("error %q does not name the missing path %q", err.Error(), missing)
	}
}
