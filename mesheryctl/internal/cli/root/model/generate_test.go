package model

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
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
			Name:             "model generate: from CSV directory",
			Args:             []string{"generate", "--file", filepath.Join(fixturesDir, "templates", "template-csvs")},
			ExpectedResponse: "generate.dir.registered.output.golden",
			URL:              apiURL,
			Fixture:          "generate.api.ok.response.golden",
			HttpCode:         200,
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

// TestModelGenerateFromURL covers URL inputs: the URL is downloaded by
// mesheryctl, a model file is registered like a local file, and a Kubernetes
// manifest keeps using the template flow. Non-200 responses are reported.
func TestModelGenerateFromURL(t *testing.T) {
	utils.SetupContextEnv(t)
	utils.StartMockery(t)
	t.Cleanup(func() { utils.StopMockery(t) })

	modelContent := []byte("{\n  \"schemaVersion\": \"models.meshery.io/v1beta2\",\n  \"name\": \"test-model\"\n}\n")
	manifestContent := []byte("apiVersion: v1\nkind: Pod\nmetadata:\n  name: test-pod\n")

	mux := http.NewServeMux()
	mux.HandleFunc("/model.json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(modelContent)
	})
	mux.HandleFunc("/manifest.yaml", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(manifestContent)
	})
	mux.HandleFunc("/manifest.json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"apiVersion":"v1","kind":"Pod","metadata":{"name":"test-pod"}}`))
	})
	mux.HandleFunc("/missing.json", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	modelServer := httptest.NewServer(mux)
	t.Cleanup(modelServer.Close)

	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	templatePath := filepath.Join(filepath.Dir(filename), "fixtures", "templates", "template.json")

	// Use the httptest client so the model URL is reached even while
	// httpmock intercepts the Meshery Server API calls.
	previousClient := modelDownloadClient
	modelDownloadClient = modelServer.Client()
	t.Cleanup(func() { modelDownloadClient = previousClient })

	runGenerate := func(t *testing.T, modelURL string, extraArgs ...string) error {
		t.Helper()
		utils.ResetCommandFlags(ModelCmd, t)
		utils.TokenFlag = utils.GetToken(t)

		b := utils.SetupMeshkitLoggerTesting(t, false)
		ModelCmd.SetOut(b)
		args := append([]string{"generate", "--file", modelURL, "--skip-registration"}, extraArgs...)
		ModelCmd.SetArgs(args)
		mesheryctlflags.InitValidators(ModelCmd)

		return ModelCmd.Execute()
	}

	t.Run("valid model URL is uploaded as a file", func(t *testing.T) {
		httpmock.Reset()

		var requestBody []byte
		httpmock.RegisterResponder(http.MethodPost, utils.MesheryEndpoint+"/api/registry/register", func(req *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(req.Body)
			if err != nil {
				t.Fatalf("failed to read request body: %v", err)
			}
			requestBody = body
			return httpmock.NewBytesResponse(http.StatusOK, nil), nil
		})

		modelURL := modelServer.URL + "/model.json"
		if err := runGenerate(t, modelURL); err != nil {
			t.Fatalf("did not expect an error, but got: %v", err)
		}

		var payload struct {
			UploadType string `json:"uploadType"`
			ImportBody struct {
				FileName  string `json:"file_name"`
				ModelFile []byte `json:"model_file"`
				Url       string `json:"url"`
			} `json:"importBody"`
		}
		if err := json.Unmarshal(requestBody, &payload); err != nil {
			t.Fatalf("failed to unmarshal request body: %v", err)
		}
		if payload.UploadType != "file" {
			t.Errorf("expected uploadType %q, got %q", "file", payload.UploadType)
		}
		if payload.ImportBody.FileName != "model.json" {
			t.Errorf("expected file name %q, got %q", "model.json", payload.ImportBody.FileName)
		}
		if string(payload.ImportBody.ModelFile) != string(modelContent) {
			t.Errorf("expected model file %q, got %q", modelContent, payload.ImportBody.ModelFile)
		}
		if payload.ImportBody.Url != modelURL {
			t.Errorf("expected url %q, got %q", modelURL, payload.ImportBody.Url)
		}
	})

	t.Run("404 surfaces the URL and status without calling the API", func(t *testing.T) {
		httpmock.Reset()

		modelURL := modelServer.URL + "/missing.json"
		err := runGenerate(t, modelURL)
		if err == nil {
			t.Fatal("expected an error, but got nil")
		}
		if !strings.Contains(err.Error(), "404") {
			t.Errorf("expected the error to contain the HTTP status, got: %v", err)
		}
		if !strings.Contains(err.Error(), modelURL) {
			t.Errorf("expected the error to contain the URL, got: %v", err)
		}
		if calls := httpmock.GetTotalCallCount(); calls != 0 {
			t.Errorf("expected no API calls, got %d", calls)
		}
	})

	t.Run("manifest URL with template keeps the template flow", func(t *testing.T) {
		httpmock.Reset()

		var requestBody []byte
		httpmock.RegisterResponder(http.MethodPost, utils.MesheryEndpoint+"/api/registry/register", func(req *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(req.Body)
			if err != nil {
				t.Fatalf("failed to read request body: %v", err)
			}
			requestBody = body
			return httpmock.NewBytesResponse(http.StatusOK, nil), nil
		})

		if err := runGenerate(t, modelServer.URL+"/manifest.yaml", "--template", templatePath); err != nil {
			t.Fatalf("did not expect an error, but got: %v", err)
		}

		var payload struct {
			UploadType string `json:"uploadType"`
			ImportBody struct {
				Model struct {
					Model string `json:"model"`
				} `json:"model"`
			} `json:"importBody"`
		}
		if err := json.Unmarshal(requestBody, &payload); err != nil {
			t.Fatalf("failed to unmarshal request body: %v", err)
		}
		if payload.UploadType != "url" {
			t.Errorf("expected uploadType %q, got %q", "url", payload.UploadType)
		}
		if payload.ImportBody.Model.Model != "cert-manager" {
			t.Errorf("expected model %q from the template, got %q", "cert-manager", payload.ImportBody.Model.Model)
		}
	})

	t.Run("manifest URL without template reports the missing template", func(t *testing.T) {
		httpmock.Reset()

		err := runGenerate(t, modelServer.URL+"/manifest.yaml")
		if err == nil {
			t.Fatal("expected an error, but got nil")
		}
		if !strings.Contains(err.Error(), "template") {
			t.Errorf("expected the error to mention the template, got: %v", err)
		}
	})

	t.Run("JSON manifest URL is recognized as a manifest", func(t *testing.T) {
		httpmock.Reset()

		err := runGenerate(t, modelServer.URL+"/manifest.json")
		if err == nil {
			t.Fatal("expected an error, but got nil")
		}
		if !strings.Contains(err.Error(), "template") {
			t.Errorf("expected the error to mention the template, got: %v", err)
		}
	})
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
