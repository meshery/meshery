package components

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ghodss/yaml"
	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/schemas/models/v1beta3/component"
)

// expectedViewFlagError generates the expected error for an invalid view flag
func expectedViewFlagError(outputFormat string) error {
	fv := mesheryctlflags.GetFlagValidator()
	return fv.Validate(&componentViewFlags{OutputFormat: outputFormat})
}

func TestComponentView(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}

	currDir := filepath.Dir(filename)

	tests := []utils.MesheryListCommandTest{
		{
			Name:           "given no argument provided when component view then throw error",
			Args:           []string{"view"},
			URL:            "/api/registry/components",
			Fixture:        "components.empty.api.response.golden",
			IsOutputGolden: false,
			ExpectError:    true,
			ExpectedError:  utils.ErrInvalidArgument(fmt.Errorf("%s\n%s", errInvalidArg, viewUsageMsg)),
		},
		{
			Name:           "given whitespace argument provided when component view then throw error",
			Args:           []string{"view", "   "},
			URL:            "/api/registry/components",
			Fixture:        "components.empty.api.response.golden",
			IsOutputGolden: false,
			ExpectError:    true,
			ExpectedError:  utils.ErrInvalidArgument(fmt.Errorf("%s\n%s", errInvalidArg, viewUsageMsg)),
		},
		{
			Name:             "given non-existent component provided when component view then display no component found",
			Args:             []string{"view", "foo"},
			URL:              fmt.Sprintf("/%s?page=0&pagesize=10&search=foo", componentApiPath),
			Fixture:          "components.empty.api.response.golden",
			ExpectedResponse: "",
			IsOutputGolden:   false,
			ExpectError:      true,
			ExpectedError:    utils.ErrNotFound(fmt.Errorf("%s%s", errNoComponentFound, "foo")),
		},
		{
			Name:           "given multiple component name is provided when running component view then throw error",
			Args:           []string{"view", "Test", "ACL"},
			URL:            fmt.Sprintf("/%s?pagesize=all&search=Test&search=ACL", componentApiPath),
			Fixture:        "components.empty.api.response.golden",
			IsOutputGolden: false,
			ExpectError:    true,
			ExpectedError:  utils.ErrInvalidArgument(fmt.Errorf("%s\n%s", errInvalidArg, viewUsageMsg)),
		},
		{
			Name:             "given valid component provided when component view then display detailed information",
			Args:             []string{"view", "Test"},
			URL:              fmt.Sprintf("/%s?page=0&pagesize=10&search=Test", componentApiPath),
			Fixture:          "components.api.response.golden",
			ExpectedResponse: "components.view.output.golden",
			IsOutputGolden:   true,
			ExpectError:      false,
		},
		{
			Name:             "given padded component name when component view then display detailed information",
			Args:             []string{"view", "  Test  "},
			URL:              fmt.Sprintf("/%s?page=0&pagesize=10&search=Test", componentApiPath),
			Fixture:          "components.api.response.golden",
			ExpectedResponse: "components.view.output.golden",
			IsOutputGolden:   true,
			ExpectError:      false,
		},
		{
			Name:           "given invalid argument value provided for --output-format flag when component view then throw error",
			Args:           []string{"view", "Test", "--output-format", "invalid"},
			URL:            fmt.Sprintf("/%s?pagesize=all&search=Test", componentApiPath),
			Fixture:        "components.api.response.golden",
			IsOutputGolden: false,
			ExpectError:    true,
			ExpectedError:  expectedViewFlagError("invalid"),
		},
		{
			Name:             "given valid component provided and --output-format flag when component view then display detail information in the specified output format",
			Args:             []string{"view", "Test", "--output-format", "json"},
			URL:              fmt.Sprintf("/%s?page=0&pagesize=10&search=Test", componentApiPath),
			Fixture:          "components.api.response.golden",
			ExpectedResponse: "components.view.json.output.golden",
			IsOutputGolden:   true,
			ExpectError:      false,
		},
		{
			Name:             "given a valid UUID provided when component view then display detailed information of the component",
			Args:             []string{"view", "fda1c4e7-14ae-4435-8236-adfb9cea0395"},
			URL:              fmt.Sprintf("/%s?id=fda1c4e7-14ae-4435-8236-adfb9cea0395&page=0&pagesize=10", componentApiPath),
			Fixture:          "components.api.response.golden",
			ExpectedResponse: "components.view.output.golden",
			IsOutputGolden:   true,
			ExpectError:      false,
		},
		{
			Name:             "given padded valid UUID when component view then display detailed information of the component",
			Args:             []string{"view", "  fda1c4e7-14ae-4435-8236-adfb9cea0395  "},
			URL:              fmt.Sprintf("/%s?id=fda1c4e7-14ae-4435-8236-adfb9cea0395&page=0&pagesize=10", componentApiPath),
			Fixture:          "components.api.response.golden",
			ExpectedResponse: "components.view.output.golden",
			IsOutputGolden:   true,
			ExpectError:      false,
		},
		{
			Name:          "given a non-existent UUID is provided when running mesheryctl component view non-existent-uuid then an error message is displayed",
			Args:          []string{"view", "a12b3c4d-5e6f-4890-abcd-ef1234567890"},
			URL:           fmt.Sprintf("/%s?id=a12b3c4d-5e6f-4890-abcd-ef1234567890&page=0&pagesize=10", componentApiPath),
			Fixture:       "components.empty.api.response.golden",
			ExpectError:   true,
			ExpectedError: utils.ErrNotFound(fmt.Errorf("%s%s", errNoComponentFound, "a12b3c4d-5e6f-4890-abcd-ef1234567890")),
		},
	}

	mesheryctlflags.InitValidators(ComponentCmd)
	utils.InvokeMesheryctlTestListCommand(t, update, ComponentCmd, tests, currDir, "component")
}

// TestComponentViewSaveFlattensSeparatorsInName verifies that --save writes one
// file for a component whose display name has path separators, and that the real
// ~/.meshery is never touched.
func TestComponentViewSaveFlattensSeparatorsInName(t *testing.T) {
	const componentID = "fda1c4e7-14ae-4435-8236-adfb9cea0395"

	mesheryctlflags.InitValidators(ComponentCmd)
	mesheryDir := utils.IsolateMesheryHome(t)

	run := utils.MesheryCommandRun{
		Cmd:        ComponentCmd,
		Args:       []string{"view", componentID, "--save"},
		CommandDir: utils.CallerDir(t),
		Mocks: []utils.MockURL{
			{
				URL:      fmt.Sprintf("/%s?id=%s&page=0&pagesize=10", componentApiPath, componentID),
				Response: "view.component.save.name.api.response.golden",
			},
		},
	}
	if _, err := utils.RunMesheryctlCommand(t, run); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	utils.AssertFileExists(t, filepath.Join(mesheryDir, "component_apps_v1_Deployment_test_fda1c4e7.yaml"))
}

func TestComponentViewSaveDoesNotOverwriteDifferentVersions(t *testing.T) {
	mesheryctlflags.InitValidators(ComponentCmd)
	mesheryDir := utils.IsolateMesheryHome(t)
	testContext := utils.InitTestEnvironment(t)
	t.Cleanup(func() { utils.StopMockery(t) })
	t.Cleanup(func() { utils.ResetCommandFlags(ComponentCmd, t) })
	origToken := utils.TokenFlag
	utils.TokenFlag = utils.GetToken(t)
	t.Cleanup(func() { utils.TokenFlag = origToken })
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	cases := []struct {
		id           string
		displayName  string
		version      string
		compVersion  string
		expectedFile string
	}{
		{
			id:           "11111111-1111-1111-1111-111111111111",
			displayName:  "Deployment",
			version:      "v1.0.0",
			compVersion:  "apps/v1",
			expectedFile: "component_Deployment_11111111.yaml",
		},
		{
			id:           "22222222-2222-2222-2222-222222222222",
			displayName:  "Deployment",
			version:      "v2.0.0",
			compVersion:  "apps/v2",
			expectedFile: "component_Deployment_22222222.yaml",
		},
		{
			id:           "11111111-1111-4111-8111-111111111111",
			displayName:  "",
			version:      "v1.0.0",
			compVersion:  "apps/v1",
			expectedFile: "component_11111111-1111-4111-8111-111111111111.yaml",
		},
		{
			id:           "11111111-2222-4222-8222-222222222222",
			displayName:  "   ",
			version:      "v2.0.0",
			compVersion:  "apps/v2",
			expectedFile: "component_11111111-2222-4222-8222-222222222222.yaml",
		},
		{
			id:           "00000000-0000-0000-0000-000000000000",
			displayName:  "Deployment",
			version:      "v1.0.0",
			compVersion:  "apps/v1",
			expectedFile: "component_Deployment_unknown.yaml",
		},
		{
			id:           "00000000-0000-0000-0000-000000000000",
			displayName:  "",
			version:      "v1.0.0",
			compVersion:  "apps/v1",
			expectedFile: "component_unknown.yaml",
		},
		{
			id:           "00000000-1111-4111-8111-111111111111",
			displayName:  "",
			version:      "v1.0.0",
			compVersion:  "apps/v1",
			expectedFile: "component_00000000-1111-4111-8111-111111111111.yaml",
		},
		{
			id:           "00000000-2222-4222-8222-222222222222",
			displayName:  "",
			version:      "v2.0.0",
			compVersion:  "apps/v2",
			expectedFile: "component_00000000-2222-4222-8222-222222222222.yaml",
		},
		{
			id:           "00000000-1111-4111-8111-111111111111",
			displayName:  "Deployment",
			version:      "v1.0.0",
			compVersion:  "apps/v1",
			expectedFile: "component_Deployment_00000000.yaml",
		},
	}

	for _, tc := range cases {
		body := fmt.Sprintf(`{
			"page": 0,
			"page_size": 1,
			"total_count": 1,
			"components": [{
				"id": %q,
				"schemaVersion": "components.meshery.io/v1beta1",
				"version": %q,
				"displayName": %q,
				"format": "JSON",
				"component": {
					"kind": "Deployment",
					"version": %q
				}
			}]
		}`, tc.id, tc.version, tc.displayName, tc.compVersion)

		mockURL := fmt.Sprintf("%s/%s?id=%s&page=0&pagesize=10", testContext.BaseURL, componentApiPath, tc.id)
		httpmock.RegisterResponder(http.MethodGet, mockURL, httpmock.NewStringResponder(http.StatusOK, body))

		buf := &bytes.Buffer{}
		ComponentCmd.SetOut(buf)
		ComponentCmd.SetErr(buf)
		ComponentCmd.SetArgs([]string{"view", tc.id, "--save"})
		if err := ComponentCmd.Execute(); err != nil {
			t.Fatalf("unexpected error for %s: %v", tc.id, err)
		}
	}

	matches, err := filepath.Glob(filepath.Join(mesheryDir, "component_*.yaml"))
	if err != nil {
		t.Fatalf("failed to glob %s: %v", mesheryDir, err)
	}
	if len(matches) != len(cases) {
		t.Fatalf("want %d saved component files, got %d (%v)", len(cases), len(matches), matches)
	}

	for _, tc := range cases {
		expectedPath := filepath.Join(mesheryDir, tc.expectedFile)
		data, err := os.ReadFile(expectedPath)
		if err != nil {
			t.Fatalf("expected saved file %s: %v", expectedPath, err)
		}
		var got component.ComponentDefinition
		if err := yaml.Unmarshal(data, &got); err != nil {
			t.Fatalf("failed to unmarshal %s: %v", expectedPath, err)
		}
		if got.ID.String() != tc.id || got.Version != tc.version || got.Component.Version != tc.compVersion {
			t.Fatalf("saved file %s = {id:%s version:%s compVersion:%s}, want {id:%s version:%s compVersion:%s}",
				expectedPath, got.ID, got.Version, got.Component.Version, tc.id, tc.version, tc.compVersion)
		}
	}
}
