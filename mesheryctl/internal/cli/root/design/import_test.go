package design

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
)

// Test_designImport_FlagValidation covers the required -f flag validation path
// on `mesheryctl design import` and asserts it returns ErrDesignFileNotProvided.
func Test_designImport_FlagValidation(t *testing.T) {
	tests := []struct {
		name       string
		run        func(t *testing.T) error
		want       error
		wantSubstr string
	}{
		{
			name: "given missing file flag when design import then error is thrown",
			run: func(t *testing.T) error {
				// `file` is a package-level flag target shared by every design
				// subcommand, so restore it rather than leaving it blank for
				// whatever test runs next.
				previous := file
				file = ""
				t.Cleanup(func() { file = previous })

				return importCmd.Args(importCmd, nil)
			},
			want: ErrDesignFileNotProvided(),
		},
		{
			name: "given whitespace file flag when design import then error is thrown",
			run: func(t *testing.T) error {
				previous := file
				file = "   "
				t.Cleanup(func() { file = previous })

				return importCmd.Args(importCmd, nil)
			},
			want: ErrDesignFileNotProvided(),
		},
		{
			name: "given unexpected positional argument when design import then error is thrown",
			run: func(t *testing.T) error {
				previous := file
				file = "design.yaml"
				t.Cleanup(func() { file = previous })

				return importCmd.Args(importCmd, []string{"unexpected-arg"})
			},
			wantSubstr: "design import does not accept positional arguments",
		},
		{
			name: "given multiple unexpected positional arguments when design import then error is thrown",
			run: func(t *testing.T) error {
				previous := file
				file = "design.yaml"
				t.Cleanup(func() { file = previous })

				return importCmd.Args(importCmd, []string{"arg1", "arg2"})
			},
			wantSubstr: "design import does not accept positional arguments",
		},
		{
			name: "given valid file with surrounding whitespace when design import then whitespace is trimmed and succeeds",
			run: func(t *testing.T) error {
				previous := file
				file = "  design.yaml  "
				t.Cleanup(func() { file = previous })

				err := importCmd.Args(importCmd, nil)
				if err != nil {
					return err
				}
				if file != "design.yaml" {
					return fmt.Errorf("expected trimmed file 'design.yaml', got %q", file)
				}
				return nil
			},
			want: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The Args validator logs before returning; without this the
			// nil logger panics.
			_ = utils.SetupMeshkitLoggerTesting(t, false)

			err := tt.run(t)
			if tt.want == nil && tt.wantSubstr == "" {
				if err != nil {
					t.Fatalf("expected nil error, got %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error, got nil")
			}
			if tt.wantSubstr != "" {
				assert.Contains(t, err.Error(), tt.wantSubstr)
				return
			}
			if err.Error() != tt.want.Error() {
				t.Fatalf("error mismatch\n got: %v\nwant: %v", err, tt.want)
			}
		})
	}
}

// Test_importPattern_SendsCamelCaseFileName is a regression test for the design
// import wire-contract fix. The /api/pattern/import File-import oneOf variant
// requires the camelCase `fileName` field; the legacy snake_case `file_name`
// left the variant unmatched and every file import failed with
// "Invalid design import request" (meshery-server-1422). This captures the exact
// JSON body mesheryctl puts on the wire and asserts the canonical field is sent.
func Test_importPattern_SendsCamelCaseFileName(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	defer resetVariables()
	defer utils.ResetCommandFlags(DesignCmd, t)

	utils.TokenFlag = utils.GetToken(t)

	var capturedBody map[string]interface{}
	httpmock.RegisterResponder(
		"POST",
		testContext.BaseURL+"/api/pattern/import",
		func(req *http.Request) (*http.Response, error) {
			raw, err := io.ReadAll(req.Body)
			assert.NoError(t, err)
			assert.NoError(t, json.Unmarshal(raw, &capturedBody))
			t.Logf("Captured /api/pattern/import request body keys: %v", mapKeys(capturedBody))
			t.Logf("fileName field value: %q", capturedBody["fileName"])
			return httpmock.NewStringResponse(
				200,
				`[{"id":"3817ec9a-1d83-4f6f-9154-0fd4408ba9f0","name":"SampleApp"}]`,
			), nil
		},
	)

	DesignCmd.SetArgs([]string{"import", "-f", "fixtures/sampleDesign.golden", "-n", "SampleApp"})
	assert.NoError(t, DesignCmd.Execute())

	// The fix: canonical camelCase `fileName` present, legacy snake_case absent.
	assert.Contains(t, capturedBody, "fileName", "request body must carry camelCase fileName")
	assert.NotContains(t, capturedBody, "file_name", "request body must not carry legacy snake_case file_name")
	assert.Equal(t, "sampleDesign.golden", capturedBody["fileName"])
}

// Test_importPattern_PlatformFileName checks the filename and default name.
func Test_importPattern_PlatformFileName(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	defer resetVariables()
	defer utils.ResetCommandFlags(DesignCmd, t)
	utils.TokenFlag = utils.GetToken(t)
	var body map[string]interface{}
	httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/pattern/import", func(req *http.Request) (*http.Response, error) {
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			return nil, err
		}
		return httpmock.NewStringResponse(200, `[{"id":"3817ec9a-1d83-4f6f-9154-0fd4408ba9f0","name":"SampleApp"}]`), nil
	})
	DesignCmd.SetArgs([]string{"import", "-f", filepath.Join("fixtures", "sampleDesign.golden")})
	if err := DesignCmd.Execute(); err != nil {
		t.Fatal(err)
	}
	assert.Equal(t, "sampleDesign.golden", body["fileName"])
	assert.Equal(t, "sampleDesign.golden", body["name"])
}

// Test_importPattern_DockerComposeForwardsFile pins issue #10478: a Docker
// Compose file is not rejected client-side. The CLI is a thin client, so the
// Compose source must reach POST /api/pattern/import with its file name and
// content intact, where the server's existing design import converter turns it
// into a design.
func Test_importPattern_DockerComposeForwardsFile(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	defer resetVariables()
	defer utils.ResetCommandFlags(DesignCmd, t)
	utils.TokenFlag = utils.GetToken(t)

	previousName := name
	name = ""
	t.Cleanup(func() { name = previousName })

	fixturePath := filepath.Join("fixtures", "docker-compose.yaml")
	fixture, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatal(err)
	}

	var capturedBody map[string]interface{}
	httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/pattern/import", func(req *http.Request) (*http.Response, error) {
		if err := json.NewDecoder(req.Body).Decode(&capturedBody); err != nil {
			return nil, err
		}
		return httpmock.NewStringResponse(200, `[{"id":"3817ec9a-1d83-4f6f-9154-0fd4408ba9f0","name":"docker-compose"}]`), nil
	})

	DesignCmd.SetArgs([]string{"import", "-f", fixturePath})
	assert.NoError(t, DesignCmd.Execute())

	assert.Equal(t, "docker-compose.yaml", capturedBody["fileName"], "the server identifies the source type from the file name")
	assert.Equal(t, "docker-compose.yaml", capturedBody["name"])
	assert.Equal(t, base64.StdEncoding.EncodeToString(fixture), capturedBody["file"])
}

// Test_importPattern_SendsContractUrlPayload covers the URL oneOf arm, the one
// the camelCase regression test above cannot reach. Both arms are now built from
// the same generated MesheryPatternImportRequestBody, so the URL arm has to carry
// exactly the contract's `url`/`name` fields - and specifically NOT the legacy
// `save` key, which was never part of the request contract and which the server's
// DesignFileImportHandler never read.
func Test_importPattern_SendsContractUrlPayload(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	output := utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	defer resetVariables()
	defer utils.ResetCommandFlags(DesignCmd, t)

	utils.TokenFlag = utils.GetToken(t)

	var capturedBody map[string]interface{}
	httpmock.RegisterResponder(
		"POST",
		testContext.BaseURL+"/api/pattern/import",
		func(req *http.Request) (*http.Response, error) {
			raw, err := io.ReadAll(req.Body)
			assert.NoError(t, err)
			assert.NoError(t, json.Unmarshal(raw, &capturedBody))
			t.Logf("Captured URL-import request body: %s", raw)
			return httpmock.NewStringResponse(
				200,
				`[{"id":"3817ec9a-1d83-4f6f-9154-0fd4408ba9f0","name":"RemoteApp"}]`,
			), nil
		},
	)

	DesignCmd.SetArgs([]string{
		"import", "-f", "https://example.com/design.yaml", "-n", "RemoteApp",
	})
	assert.NoError(t, DesignCmd.Execute())

	assert.Equal(t, "https://example.com/design.yaml", capturedBody["url"])
	assert.Equal(t, "RemoteApp", capturedBody["name"])
	assert.NotContains(t, capturedBody, "save", "`save` is not part of the import request contract")
	assert.ElementsMatch(t, []string{"url", "name"}, mapKeys(capturedBody))
	t.Logf("mesheryctl output: %s", output.String())
}

// Test_importPattern_EmptyResponseCollection pins the guard added when both oneOf
// arms were folded into postDesignImport: the server returns the saved design(s)
// as a collection, and both arms previously indexed response[0] unguarded, so an
// empty collection panicked with an index-out-of-range instead of surfacing an
// error the user can act on.
func Test_importPattern_EmptyResponseCollection(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	defer resetVariables()
	defer utils.ResetCommandFlags(DesignCmd, t)

	utils.TokenFlag = utils.GetToken(t)

	httpmock.RegisterResponder(
		"POST",
		testContext.BaseURL+"/api/pattern/import",
		func(_ *http.Request) (*http.Response, error) {
			return httpmock.NewStringResponse(200, `[]`), nil
		},
	)

	DesignCmd.SetArgs([]string{"import", "-f", "fixtures/sampleDesign.golden", "-n", "SampleApp"})

	err := DesignCmd.Execute()
	assert.Error(t, err, "an empty design collection must surface as an error, not a panic")
	assert.Equal(t, ErrDesignInvalidApiResponse("design import returned no design").Error(), err.Error())
	t.Logf("structured error returned instead of panicking: %v", err)
}

func Test_importPatternAcceptsSavedDesignIDAndNameWithoutPatternFile(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	defer resetVariables()

	utils.TokenFlag = utils.GetToken(t)
	httpmock.RegisterResponder(
		"POST",
		testContext.BaseURL+"/api/pattern/import",
		httpmock.NewStringResponder(
			http.StatusOK,
			`[{"id":"3817ec9a-1d83-4f6f-9154-0fd4408ba9f0","name":"standalone"}]`,
		),
	)

	imported, err := importPattern("fixtures/sampleDesign.golden", testContext.BaseURL+"/api/pattern/import")
	assert.NoError(t, err)
	if assert.NotNil(t, imported) {
		assert.Equal(t, "standalone", imported.Name)
		if assert.NotNil(t, imported.ID) {
			assert.Equal(t, "3817ec9a-1d83-4f6f-9154-0fd4408ba9f0", imported.ID.String())
		}
	}
}

func mapKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

func TestImportPatternURLDefaultNameExcludesQuery(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	defer resetVariables()
	utils.TokenFlag = utils.GetToken(t)
	var captured map[string]interface{}
	httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/pattern/import", func(req *http.Request) (*http.Response, error) {
		if err := json.NewDecoder(req.Body).Decode(&captured); err != nil {
			return nil, err
		}
		return httpmock.NewStringResponse(200, `[{"id":"3817ec9a-1d83-4f6f-9154-0fd4408ba9f0","name":"sample"}]`), nil
	})
	_, err := importPattern("https://example.com/design.yaml?token=secret#fragment", testContext.BaseURL+"/api/pattern/import")
	if err != nil {
		t.Fatal(err)
	}
	assert.Equal(t, "design.yaml", captured["name"])
	assert.Equal(t, "https://example.com/design.yaml?token=secret#fragment", captured["url"])
}

func TestImportPatternURLWithoutPathNameRequiresNameFlag(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	defer resetVariables()
	utils.TokenFlag = utils.GetToken(t)
	oldName := name
	name = ""
	defer func() { name = oldName }()
	_, err := importPattern("https://example.com?token=secret", testContext.BaseURL+"/api/pattern/import")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "--name")
}

func TestDesignImportRejectsWhitespaceOnlyName(t *testing.T) {
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	oldName, oldFile := name, file
	t.Cleanup(func() {
		name, file = oldName, oldFile
	})
	defer utils.ResetCommandFlags(DesignCmd, t)

	if err := importCmd.Flags().Parse([]string{"-f", "fixtures/sampleDesign.golden", "--name", " \t "}); err != nil {
		t.Fatal(err)
	}
	err := importCmd.Args(importCmd, nil)
	if err == nil {
		t.Fatal("expected whitespace-only flag value to be rejected")
	}
	assert.EqualError(t, err, utils.ErrInvalidArgument(fmt.Errorf("flag --name must not be blank")).Error())
}

func TestDesignImportAllowsBlankDeprecatedSourceType(t *testing.T) {
	for _, value := range []string{"", " \t "} {
		t.Run(fmt.Sprintf("%q", value), func(t *testing.T) {
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			oldSourceType, oldFile := sourceType, file
			t.Cleanup(func() {
				sourceType, file = oldSourceType, oldFile
			})
			defer utils.ResetCommandFlags(DesignCmd, t)

			if err := importCmd.Flags().Parse([]string{"-f", "fixtures/sampleDesign.golden", "--source-type", value}); err != nil {
				t.Fatal(err)
			}
			assert.NoError(t, importCmd.Args(importCmd, nil))
		})
	}
}

func TestDesignImportArgsTrimName(t *testing.T) {
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	oldName, oldFile := name, file
	t.Cleanup(func() {
		name, file = oldName, oldFile
	})
	defer utils.ResetCommandFlags(DesignCmd, t)

	if err := importCmd.Flags().Parse([]string{
		"-f", "fixtures/sampleDesign.golden",
		"--name", "  Sample Design  ",
	}); err != nil {
		t.Fatal(err)
	}

	if err := importCmd.Args(importCmd, nil); err != nil {
		t.Fatalf("expected nonblank values to be accepted, got %v", err)
	}
	assert.Equal(t, "Sample Design", name)
}

func TestImportPatternRejectsUnsupportedURLSchemes(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	defer resetVariables()
	defer utils.ResetCommandFlags(DesignCmd, t)
	utils.TokenFlag = utils.GetToken(t)

	oldName := name
	name = "Sample Design"
	t.Cleanup(func() { name = oldName })

	patternURL := testContext.BaseURL + "/api/pattern/import"
	var postCalls int
	httpmock.RegisterResponder("POST", patternURL, func(_ *http.Request) (*http.Response, error) {
		postCalls++
		return httpmock.NewStringResponse(200, `[{"id":"3817ec9a-1d83-4f6f-9154-0fd4408ba9f0","name":"Sample Design"}]`), nil
	})

	tests := []struct {
		file       string
		wantScheme string
	}{
		{file: "ftp://example.com/design.yaml", wantScheme: "ftp"},
		{file: "file:///tmp/design.yaml", wantScheme: "file"},
		{file: "FTP://example.com/design.yaml", wantScheme: "ftp"},
	}

	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			_, err := importPattern(tt.file, patternURL)
			if err == nil {
				t.Fatalf("expected unsupported URL scheme %q to be rejected", tt.wantScheme)
			}
			assert.EqualError(t, err, ErrInvalidDesignFile(fmt.Errorf("unsupported URL scheme %q: only http and https are supported", tt.wantScheme)).Error())
		})
	}

	assert.Zero(t, postCalls, "unsupported schemes must be rejected before sending the import request")
}

func TestImportPatternAcceptsCaseInsensitiveHTTPSchemes(t *testing.T) {
	for _, rawURL := range []string{"HTTP://example.com/design.yaml", "HTTPS://example.com/design.yaml"} {
		t.Run(rawURL, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			defer utils.StopMockery(t)
			defer resetVariables()
			defer utils.ResetCommandFlags(DesignCmd, t)
			utils.TokenFlag = utils.GetToken(t)

			var captured map[string]interface{}
			patternURL := testContext.BaseURL + "/api/pattern/import"
			httpmock.RegisterResponder("POST", patternURL, func(req *http.Request) (*http.Response, error) {
				if err := json.NewDecoder(req.Body).Decode(&captured); err != nil {
					return nil, err
				}
				return httpmock.NewStringResponse(200, `[{"id":"3817ec9a-1d83-4f6f-9154-0fd4408ba9f0","name":"design.yaml"}]`), nil
			})

			_, err := importPattern(rawURL, patternURL)
			assert.NoError(t, err)
			assert.Equal(t, rawURL, captured["url"])
			assert.Equal(t, "design.yaml", captured["name"])
		})
	}
}

func TestParseDesignImportURLTreatsWindowsDrivePathsAsLocal(t *testing.T) {
	for _, file := range []string{`C:\design.yaml`, `D:/design.yaml`} {
		t.Run(file, func(t *testing.T) {
			parsed, err := parseDesignImportURL(file)
			assert.NoError(t, err)
			assert.Nil(t, parsed)
		})
	}
}

func TestParseDesignImportURLTreatsColonFileNamesAsLocal(t *testing.T) {
	// A colon is legal in a Linux/macOS file name, so url.Parse must not turn
	// the prefix into a URL scheme and bypass the local file read error.
	for _, file := range []string{"designs:2024.yaml", "foo:bar/design.yml", "2024:designs/design.yml", "my file:v1.yml", "_tmp:design.yml"} {
		t.Run(file, func(t *testing.T) {
			parsed, err := parseDesignImportURL(file)
			assert.NoError(t, err)
			assert.Nil(t, parsed)

			_, err = importPattern(file, "http://127.0.0.1:1/api/pattern/import")
			assert.Equal(t, utils.ErrFileReadCode, meshkiterrors.GetCode(err))
		})
	}
}

func TestParseDesignImportURLRejectsSingleLetterSchemes(t *testing.T) {
	file := "x://example.com/design.yaml"
	_, err := parseDesignImportURL(file)
	assert.EqualError(t, err, ErrInvalidDesignFile(fmt.Errorf("unsupported URL scheme %q: only http and https are supported", "x")).Error())
}

func TestParseDesignImportURLRequiresHostname(t *testing.T) {
	_, err := parseDesignImportURL("http://:80/design.yaml")
	assert.EqualError(t, err, ErrInvalidDesignFile(fmt.Errorf("URL %q must include a host", "http://:80/design.yaml")).Error())

	parsed, err := parseDesignImportURL("http://a:80/design.yaml")
	assert.NoError(t, err)
	if assert.NotNil(t, parsed) {
		assert.Equal(t, "a", parsed.Hostname())
	}
}

// The server saves a Helm chart it could only partly read and says so in a
// Warning header. Every command that imports goes through postDesignImport.
func TestPostDesignImportPrintsServerWarnings(t *testing.T) {
	const warning = "Some of the chart's disabled resources may be missing from it. Open the import notification in Meshery to see why."
	const saved = `[{"id":"3817ec9a-1d83-4f6f-9154-0fd4408ba9f0","name":"shop"}]`
	for _, tc := range []struct {
		name    string
		body    string
		headers []string
		want    string
		wantErr bool
	}{
		{"warning", saved, []string{`299 - "` + warning + `"`}, warning, false},
		{"no warning", saved, nil, "", false},
		{"malformed warning", saved, []string{"broken"}, "", false},
		{"no warning for a response that cannot be read", "<html>", []string{`299 - "` + warning + `"`}, "", true},
		{"no warning when no design was saved", "[]", []string{`299 - "` + warning + `"`}, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			logs := utils.SetupMeshkitLoggerTesting(t, false)
			defer utils.StopMockery(t)
			utils.TokenFlag = utils.GetToken(t)
			patternURL := testContext.BaseURL + "/api/pattern/import"
			httpmock.RegisterResponder("POST", patternURL, func(*http.Request) (*http.Response, error) {
				resp := httpmock.NewStringResponse(200, tc.body)
				resp.Header = http.Header{"Warning": tc.headers}
				return resp, nil
			})

			imported, err := postDesignImport(patternURL, []byte("{}"))
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, want an error: %v", err, tc.wantErr)
			}
			if !tc.wantErr {
				assert.Equal(t, "shop", imported.Name)
			}
			if tc.want == "" {
				assert.Empty(t, logs.String())
			} else {
				assert.Contains(t, logs.String(), tc.want)
			}
		})
	}
}

func TestPostDesignImportPreservesMakeRequestError(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	t.Cleanup(func() {
		utils.StopMockery(t)
		resetVariables()
	})
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	utils.TokenFlag = utils.GetToken(t)

	importURL := testContext.BaseURL + "/api/pattern/import"
	httpmock.Reset()
	httpmock.RegisterResponder(http.MethodPost, importURL,
		httpmock.NewStringResponder(http.StatusInternalServerError, "server boom"))

	_, err := postDesignImport(importURL, []byte(`{"url":"https://example.com/design.yaml"}`))
	if assert.Error(t, err) {
		assert.NotContains(t, err.Error(), "Unable to create a response from request")
		assert.Contains(t, err.Error(), "server boom")
		assert.Equal(t, utils.ErrMesheryServerInternalErrorCode, meshkiterrors.GetCode(err))
	}
	assert.Equal(t, 1, httpmock.GetCallCountInfo()["POST "+importURL])
}
