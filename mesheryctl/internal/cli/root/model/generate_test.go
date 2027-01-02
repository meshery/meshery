package model

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
)

func TestModelGenerate(t *testing.T) {
	utils.SetupContextEnv(t)
	utils.StartMockery(t)

	testContext := utils.NewTestHelper(t)

	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	testdataDir := filepath.Join(currDir, "testdata")
	fixturesDir := filepath.Join(currDir, "fixtures")

	apiURL := "/api/registry/register"

	type tc struct {
		Name             string
		Args             []string
		URL              string
		Fixture          string
		ExpectedResponse string
		ExpectHelp       bool
		ExpectErr        bool
		RaisedError      error
		HttpCode         int
		AssertRequest    func(t *testing.T, body []byte)
	}

	tests := []tc{
		{
			Name:             "model generate: no args prints help and errors",
			Args:             []string{"generate"},
			ExpectedResponse: "generate.no-args.output.golden",
			ExpectHelp:       true,
			ExpectErr:        true,
			RaisedError:      utils.ErrInvalidArgument(fmt.Errorf(errGenerateMissingArgsMsg, errGenerateUsageMsg)),
		},
		{
			Name:        "model generate: empty model selector",
			Args:        []string{"generate", testdataDir, "--model="},
			ExpectErr:   true,
			RaisedError: utils.ErrInvalidArgument(fmt.Errorf("--model must not be blank")),
		},
		{
			Name:        "model generate: whitespace-only model selector",
			Args:        []string{"generate", "--file", testdataDir, "-m", " \t "},
			ExpectErr:   true,
			RaisedError: utils.ErrInvalidArgument(fmt.Errorf("--model must not be blank")),
		},
		{
			Name:             "model generate: from CSV directory",
			Args:             []string{"generate", "--file", filepath.Join(fixturesDir, "templates", "template-csvs")},
			ExpectedResponse: "generate.dir.registered.output.golden",
			URL:              apiURL,
			Fixture:          "generate.api.ok.response.golden",
			HttpCode:         200,
		},
		{
			Name:             "model generate: from URL with template",
			Args:             []string{"generate", "--file", "https://github.com/cert-manager/cert-manager/releases/download/v1.13.0/cert-manager.crds.yaml", "--template", filepath.Join(fixturesDir, "templates", "template.json"), "--skip-registration=true"},
			URL:              apiURL,
			ExpectedResponse: "generate.dir.skipped.output.golden",
			HttpCode:         200,
			AssertRequest:    assertRegister(false),
		},
		{
			Name:        "model generate: --file with a positional path",
			Args:        []string{"generate", "--file", filepath.Join(fixturesDir, "templates", "template-csvs"), testdataDir},
			ExpectErr:   true,
			RaisedError: utils.ErrInvalidArgument(fmt.Errorf("cannot specify both a positional argument and the --file flag\n\n%s", errGenerateUsageMsg)),
		},
		{
			Name:        "model generate: positional path before -f",
			Args:        []string{"generate", testdataDir, "-f", filepath.Join(fixturesDir, "templates", "template-csvs")},
			ExpectErr:   true,
			RaisedError: utils.ErrInvalidArgument(fmt.Errorf("cannot specify both a positional argument and the --file flag\n\n%s", errGenerateUsageMsg)),
		},
		{
			Name:             "model generate: from CSV directory as a positional path",
			Args:             []string{"generate", filepath.Join(fixturesDir, "templates", "template-csvs"), "--skip-registration"},
			URL:              apiURL,
			ExpectedResponse: "generate.csv.skipped.output.golden",
			HttpCode:         200,
			AssertRequest:    assertRegister(false),
		},
		{
			Name:             "model generate: from CSV directory with skip-registration",
			Args:             []string{"generate", "--file", filepath.Join(fixturesDir, "templates", "template-csvs"), "--skip-registration"},
			URL:              apiURL,
			ExpectedResponse: "generate.csv.skipped.output.golden",
			HttpCode:         200,
			AssertRequest:    assertRegister(false),
		},
		{
			Name:             "model generate: from CSV directory with selected model",
			Args:             []string{"generate", "--file", filepath.Join(fixturesDir, "templates", "template-csvs"), "--model", "couchbase"},
			ExpectedResponse: "generate.dir.skip-register.output.golden",
			URL:              apiURL,
			Fixture:          "generate.api.ok.response.golden",
			HttpCode:         200,
			AssertRequest: func(t *testing.T, body []byte) {
				t.Helper()
				var payload struct {
					UploadType string `json:"uploadType"`
					ImportBody struct {
						Model struct {
							Model string `json:"model"`
						} `json:"model"`
					} `json:"importBody"`
				}
				err := json.Unmarshal(body, &payload)
				if err != nil {
					t.Fatalf("failed to unmarshal request body: %v", err)
				}
				if payload.UploadType != "csv" {
					t.Errorf("expected uploadType %q, got %q", "csv", payload.UploadType)
				}
				if payload.ImportBody.Model.Model != "couchbase" {
					t.Errorf("expected model %q, got %q", "couchbase", payload.ImportBody.Model.Model)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			httpmock.Reset()
			// Also clears Changed, which the --file conflict check reads.
			utils.ResetCommandFlags(ModelCmd, t)

			if tt.URL != "" {
				// Without a fixture the server answers with an empty body, as it
				// does when registration is skipped.
				var apiResponse []byte
				if tt.Fixture != "" {
					apiResponse = utils.NewGoldenFile(t, tt.Fixture, fixturesDir).LoadByte()
				}

				httpmock.RegisterResponder("POST", testContext.BaseURL+tt.URL, func(req *http.Request) (*http.Response, error) {
					if tt.AssertRequest != nil {
						reqBody, err := io.ReadAll(req.Body)
						if err != nil {
							t.Fatalf("failed to read request body: %v", err)
						}
						tt.AssertRequest(t, reqBody)
					}

					return httpmock.NewBytesResponse(tt.HttpCode, apiResponse), nil
				})
			}

			utils.TokenFlag = utils.GetToken(t)

			golden := utils.NewGoldenFile(t, tt.ExpectedResponse, testdataDir)

			b := utils.SetupMeshkitLoggerTesting(t, false)
			ModelCmd.SetOut(b)
			ModelCmd.SetArgs(tt.Args)
			mesheryctlflags.InitValidators(ModelCmd)
			err := ModelCmd.Execute()

			if tt.ExpectHelp || tt.ExpectErr {
				if err == nil {
					t.Fatal("expected an error, but got nil")
				}
				t.Logf("[%s] stderr (error):\n%s", tt.Name, err.Error())
				utils.AssertMeshkitErrorsEqual(t, tt.RaisedError, err)
				return
			}

			if err != nil {
				t.Fatalf("did not expect an error, but got: %v", err)
			}

			actualResponse := utils.StripAnsiEscapeCodes(b.String())
			t.Logf("[%s] stdout:\n%s", tt.Name, actualResponse)

			expectedResponse := strings.TrimSpace(golden.Load())
			utils.Equals(t, expectedResponse, strings.TrimSpace(actualResponse))
		})
	}

	utils.StopMockery(t)
}

// Only the relationships path may be empty. Every other path that cannot be
// read has to stop the command before anything is sent.
func TestCsvModelGeneratorFileErrors(t *testing.T) {
	modelFile := filepath.Join("fixtures", "templates", "template-csvs", "Models.csv")
	componentFile := filepath.Join("fixtures", "templates", "template-csvs", "Components.csv")

	tests := []struct {
		name      string
		generator CsvModelGenerator
	}{
		{
			name:      "no models path",
			generator: CsvModelGenerator{ComponentFile: componentFile},
		},
		{
			name:      "no components path",
			generator: CsvModelGenerator{ModelFile: modelFile},
		},
		{
			name: "relationships path that cannot be read",
			generator: CsvModelGenerator{
				ModelFile:        modelFile,
				ComponentFile:    componentFile,
				RelationshipFile: t.TempDir(),
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setupModelImportTest(t)

			err := tc.generator.Generate()

			assert.Equal(t, utils.ErrFileReadCode, meshkiterrors.GetCode(err))
			assert.Equal(t, 0, httpmock.GetTotalCallCount())
		})
	}
}

// assertRegister checks the register field of the import request sent to the server.
func assertRegister(want bool) func(t *testing.T, body []byte) {
	return func(t *testing.T, body []byte) {
		t.Helper()
		var payload struct {
			Register bool `json:"register"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("failed to unmarshal request body: %v", err)
		}
		if payload.Register != want {
			t.Errorf("expected register %v, got %v", want, payload.Register)
		}
	}
}
