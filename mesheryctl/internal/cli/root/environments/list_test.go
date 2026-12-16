package environments

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	mesheryctllogger "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/logger"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/v1beta1/environment"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

func TestListEnvironment(t *testing.T) {
	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	// test scenarios for fetching data
	tests := []utils.MesheryListCommandTest{
		{
			Name:             "List environments organization ID not provided",
			Args:             []string{"list"},
			URL:              "/api/environments",
			Fixture:          "list.environment.without.orgId.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(errors.New("[ orgId ] isn't specified\n\nUsage: mesheryctl environment list --orgId [orgId]\nRun 'mesheryctl environment list --help' to see detailed help message")),
		},
		{
			Name:             "List environments whitespace-only organization ID",
			Args:             []string{"list", "--orgId", "\t \n"},
			URL:              "/api/environments",
			Fixture:          "list.environment.without.orgId.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(errors.New("[ orgId ] isn't specified\n\nUsage: mesheryctl environment list --orgId [orgId]\nRun 'mesheryctl environment list --help' to see detailed help message")),
		},
		{
			Name:             "List environments whitespace-padded organization ID",
			Args:             []string{"list", "--orgId", " " + testConstants["orgId"] + "\t"},
			URL:              fmt.Sprintf("/%s?orgId=%s&page=0&pagesize=10", environmentApiPath, testConstants["orgId"]),
			Fixture:          "list.environment.response.golden",
			ExpectedResponse: "list.environment.success.golden",
			ExpectError:      false,
		},
		{
			Name:             "List environments non available",
			Args:             []string{"list", "--orgId", testConstants["orgId"]},
			URL:              fmt.Sprintf("/%s?orgId=%s&page=0&pagesize=10", environmentApiPath, testConstants["orgId"]),
			Fixture:          "list.environment.empty.response.golden",
			ExpectedResponse: "list.environment.empty.golden",
			ExpectError:      false,
		},
		{
			Name:             "List environments available",
			Args:             []string{"list", "--orgId", testConstants["orgId"]},
			URL:              fmt.Sprintf("/%s?orgId=%s&page=0&pagesize=10", environmentApiPath, testConstants["orgId"]),
			Fixture:          "list.environment.response.golden",
			ExpectedResponse: "list.environment.success.golden",
			ExpectError:      false,
		},
		{
			Name:             "given extra positional arguments when environment list then throw error",
			Args:             []string{"list", "extra-arg", "--orgId", testConstants["orgId"]},
			Fixture:          "list.environment.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", listUsageMsg)),
		},
		{
			Name:             "given --page 0 when environment list then throw invalid flag error",
			Args:             []string{"list", "--orgId", testConstants["orgId"], "--page", "0"},
			Fixture:          "list.environment.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --page '0'")),
		},
		{
			Name:             "given a negative --page when environment list then throw invalid flag error",
			Args:             []string{"list", "--orgId", testConstants["orgId"], "--page", "-1"},
			Fixture:          "list.environment.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --page '-1'")),
		},
		{
			Name:             "given --pagesize 0 when environment list then throw invalid flag error",
			Args:             []string{"list", "--orgId", testConstants["orgId"], "--pagesize", "0"},
			Fixture:          "list.environment.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --pagesize '0'")),
		},
		{
			Name:             "given a negative --pagesize when environment list then throw invalid flag error",
			Args:             []string{"list", "--orgId", testConstants["orgId"], "--pagesize", "-1"},
			Fixture:          "list.environment.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --pagesize '-1'")),
		},
		{
			Name:             "given valid --page and --pagesize when environment list then list environments",
			Args:             []string{"list", "--orgId", testConstants["orgId"], "--page", "2", "--pagesize", "5"},
			URL:              fmt.Sprintf("/%s?orgId=%s&page=1&pagesize=5", environmentApiPath, testConstants["orgId"]),
			Fixture:          "list.environment.response.golden",
			ExpectedResponse: "list.environment.page2.golden",
			ExpectError:      false,
		},
		{
			Name:             "list environments as JSON",
			Args:             []string{"list", "--orgId", testConstants["orgId"], "--output-format", "json"},
			URL:              fmt.Sprintf("/%s?orgId=%s&page=0&pagesize=10", environmentApiPath, testConstants["orgId"]),
			Fixture:          "list.environment.response.golden",
			ExpectedResponse: "list.environment.json.golden",
			ExpectError:      false,
		},
		{
			// The fixture is a static page-0 payload, so the golden keeps page 0;
			// the URL assertion below verifies page=1 and pagesize=5 are requested.
			Name:             "list environments as YAML for the requested page",
			Args:             []string{"list", "--orgId", testConstants["orgId"], "--output-format", "yaml", "--page", "2", "--pagesize", "5"},
			URL:              fmt.Sprintf("/%s?orgId=%s&page=1&pagesize=5", environmentApiPath, testConstants["orgId"]),
			Fixture:          "list.environment.response.golden",
			ExpectedResponse: "list.environment.yaml.golden",
			ExpectError:      false,
		},
		{
			Name:             "count takes precedence over JSON output",
			Args:             []string{"list", "--orgId", testConstants["orgId"], "--output-format", "json", "--count"},
			URL:              fmt.Sprintf("/%s?orgId=%s&page=0&pagesize=10", environmentApiPath, testConstants["orgId"]),
			Fixture:          "list.environment.response.golden",
			ExpectedResponse: "list.environment.count.golden",
			ExpectError:      false,
		},
		{
			Name:          "count still rejects an unsupported output format",
			Args:          []string{"list", "--orgId", testConstants["orgId"], "--output-format", "xml", "--count"},
			Fixture:       "list.environment.response.golden",
			ExpectError:   true,
			ExpectedError: utils.ErrFlagsInvalid(fmt.Errorf("invalid output format %q: choose table, json, or yaml", "xml")),
		},
		{
			Name:          "reject unsupported output format",
			Args:          []string{"list", "--orgId", testConstants["orgId"], "--output-format", "xml"},
			Fixture:       "list.environment.response.golden",
			ExpectError:   true,
			ExpectedError: utils.ErrFlagsInvalid(fmt.Errorf("invalid output format %q: choose table, json, or yaml", "xml")),
		},
	}

	mesheryctlflags.InitValidators(EnvironmentCmd)
	utils.InvokeMesheryctlTestListCommand(t, update, EnvironmentCmd, tests, currDir, "environments")
}

func TestListEnvironmentStructuredResponse(t *testing.T) {
	// Execute in a child process so Cobra's shared command, flags, and writers
	// stay untouched in the parent and stdout and stderr are real process streams.
	if args := flag.Args(); len(args) >= 4 && args[0] == "environment-list" {
		configPath, format, body := args[1], args[2], args[3]
		utils.SetupCustomContextEnv(t, configPath)
		utils.StartMockery(t)
		utils.TokenFlag = utils.GetToken(t)
		utils.Log = mesheryctllogger.GetMeshkitLogger(logrus.InfoLevel)
		var logged bytes.Buffer
		utils.Log.UpdateErrorLogOutput(io.MultiWriter(os.Stderr, &logged))
		orgID := testConstants["orgId"]
		url := fmt.Sprintf("%s/%s?orgId=%s&page=0&pagesize=10", utils.MesheryEndpoint, environmentApiPath, orgID)
		httpmock.RegisterResponder(http.MethodGet, url, httpmock.NewStringResponder(http.StatusOK, body))
		mesheryctlflags.InitValidators(EnvironmentCmd)
		EnvironmentCmd.SilenceUsage = true
		EnvironmentCmd.SetArgs([]string{"list", "--orgId", orgID, "-o", format})
		err := EnvironmentCmd.Execute()
		if body == "null" {
			var apiErr *meshkiterrors.Error
			require.ErrorAs(t, err, &apiErr)
			require.Equal(t, utils.ErrInvalidAPIResponseCode, apiErr.Code)
			require.Equal(t, err.Error()+"\n", logged.String())
		}
		if len(args) > 4 {
			EnvironmentCmd.SetArgs(args[4:])
			err = EnvironmentCmd.Execute()
		}
		if err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}

	configPath := utils.CopyMeshconfigFixture(t, utils.SharedTestConfigPath(t))
	emptyPage := utils.NewGoldenFile(t, "list.environment.empty.response.golden", filepath.Join(utils.CallerDir(t), "fixtures")).Load()
	for _, format := range []string{"json", "yaml"} {
		for _, tc := range []struct {
			name     string
			body     string
			wantErr  bool
			nextArgs []string
		}{
			{name: "null", body: "null", wantErr: true},
			{name: "empty page", body: emptyPage},
			{name: "unknown flag after null", body: "null", wantErr: true, nextArgs: []string{"list", "--unknown-flag"}},
		} {
			t.Run(format+"/"+tc.name, func(t *testing.T) {
				cmd := exec.Command(os.Args[0], "-test.run=^TestListEnvironmentStructuredResponse$", "--", "environment-list", configPath, format, tc.body)
				cmd.Args = append(cmd.Args, tc.nextArgs...)
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				output, err := cmd.Output()
				if tc.wantErr {
					var exitErr *exec.ExitError
					require.ErrorAs(t, err, &exitErr)
					require.Equal(t, 1, exitErr.ExitCode())
					lines := strings.Split(strings.TrimSuffix(stderr.String(), "\n"), "\n")
					if len(tc.nextArgs) > 0 {
						require.Len(t, lines, 3)
						require.Equal(t, "Error: unknown flag: --unknown-flag", lines[2])
					} else {
						require.Len(t, lines, 2)
					}
					require.Equal(t, "Error: "+lines[0], lines[1])
					require.Contains(t, lines[0], utils.ErrInvalidAPIResponseCode)
					require.Contains(t, lines[0], "expected an environments page object, got null")
					require.Contains(t, lines[0], "Probable Cause: Error occurred while generating a response body")
					require.Contains(t, lines[0], "Suggested Remediation: Check your network connection and the status of Meshery Server via `mesheryctl system status`.")
					require.Empty(t, output)
					return
				}
				require.NoError(t, err, stderr.String())
				require.Empty(t, stderr.String())
				if format == "json" {
					require.JSONEq(t, emptyPage, string(output))
				} else {
					require.YAMLEq(t, emptyPage, string(output))
				}
			})
		}
	}
}

func TestProcessEnvironmentData_NilResponse(t *testing.T) {
	rows, total := processEnvironmentData(nil)
	if len(rows) != 0 {
		t.Fatalf("expected 0 rows on nil response, got %d", len(rows))
	}
	if total != 0 {
		t.Fatalf("expected 0 total on nil response, got %d", total)
	}
}

func TestProcessEnvironmentData_EmptyDescriptionFallback(t *testing.T) {
	envPage := &environment.EnvironmentPage{
		TotalCount: 3,
		Environments: []environment.Environment{
			{
				Name:        "empty-desc-env",
				Description: "",
			},
			{
				Name:        "whitespace-desc-env",
				Description: "   \t\n  ",
			},
			{
				Name:        "valid-desc-env",
				Description: "Production Environment",
			},
		},
	}
	rows, total := processEnvironmentData(envPage)
	if total != 3 {
		t.Fatalf("expected total 3, got %d", total)
	}
	if len(rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(rows))
	}
	if rows[0][3] != "N/A" {
		t.Fatalf("expected empty description 'N/A', got %q", rows[0][3])
	}
	if rows[1][3] != "N/A" {
		t.Fatalf("expected whitespace-only description 'N/A', got %q", rows[1][3])
	}
	if rows[2][3] != "Production Environment" {
		t.Fatalf("expected preserved description 'Production Environment', got %q", rows[2][3])
	}
}

// An unset timestamp decodes to the zero time; it must be shown as N/A, not as
// 0001-01-01 00:00:00, while a real timestamp is formatted as before.
func TestProcessEnvironmentData_UnsetTimestampShowsNA(t *testing.T) {
	created := time.Date(2025, time.January, 2, 3, 4, 5, 0, time.UTC)
	envPage := &environment.EnvironmentPage{
		TotalCount: 2,
		Environments: []environment.Environment{
			{Name: "never-updated", CreatedAt: created},
			{Name: "no-timestamps"},
		},
	}
	rows, total := processEnvironmentData(envPage)
	if total != 2 {
		t.Fatalf("expected total 2, got %d", total)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	// A real timestamp is formatted; an unset one in either column is N/A.
	if got := rows[0][4]; got != "2025-01-02 03:04:05" {
		t.Errorf("created column = %q, want %q", got, "2025-01-02 03:04:05")
	}
	if got := rows[0][5]; got != "N/A" {
		t.Errorf("updated column for an unset timestamp = %q, want %q", got, "N/A")
	}
	if got := rows[1][4]; got != "N/A" {
		t.Errorf("created column for an unset timestamp = %q, want %q", got, "N/A")
	}
	if got := rows[1][5]; got != "N/A" {
		t.Errorf("updated column for an unset timestamp = %q, want %q", got, "N/A")
	}
}

// TestListEnvironmentPreservesLargeIntegers pins that structured output keeps
// JSON numbers intact. Decoding the page into map[string]any turned every
// number into float64, so a metadata value such as 9007199254740993 was
// printed as 9007199254740992 without any error.
func TestListEnvironmentPreservesLargeIntegers(t *testing.T) {
	if args := flag.Args(); len(args) >= 4 && args[0] == "environment-list-bigint" {
		configPath, body, format := args[1], args[2], args[3]
		utils.SetupCustomContextEnv(t, configPath)
		utils.StartMockery(t)
		utils.TokenFlag = utils.GetToken(t)
		utils.Log = mesheryctllogger.GetMeshkitLogger(logrus.InfoLevel)
		orgID := testConstants["orgId"]
		url := fmt.Sprintf("%s/%s?orgId=%s&page=0&pagesize=10", utils.MesheryEndpoint, environmentApiPath, orgID)
		httpmock.RegisterResponder(http.MethodGet, url, httpmock.NewStringResponder(http.StatusOK, body))
		mesheryctlflags.InitValidators(EnvironmentCmd)
		EnvironmentCmd.SilenceUsage = true
		EnvironmentCmd.SetArgs([]string{"list", "--orgId", orgID, "-o", format})
		if err := EnvironmentCmd.Execute(); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}

	configPath := utils.CopyMeshconfigFixture(t, utils.SharedTestConfigPath(t))
	body := `{"page":0,"pageSize":1,"totalCount":1,"environments":[{"id":"0dd47d1a-d1c9-47dc-897c-40bf4a71d96b","name":"example","organizationId":"da154170-4582-46d7-8c0f-ea5f1964776d","createdAt":"2025-01-02T03:04:05Z","updatedAt":"2025-01-02T03:04:05Z","metadata":{"build":9007199254740993}}]}`

	run := func(t *testing.T, format, responseBody string) ([]byte, string, error) {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestListEnvironmentPreservesLargeIntegers$", "--", "environment-list-bigint", configPath, responseBody, format)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		output, err := cmd.Output()
		return output, stderr.String(), err
	}

	t.Run("json keeps the number as a JSON number", func(t *testing.T) {
		output, stderr, err := run(t, "json", body)
		require.NoError(t, err, stderr)
		require.Contains(t, string(output), `"build": 9007199254740993`)
		require.NotContains(t, string(output), "9007199254740992")
	})

	t.Run("yaml keeps the number exact", func(t *testing.T) {
		output, stderr, err := run(t, "yaml", body)
		require.NoError(t, err, stderr)
		require.Contains(t, string(output), "build: 9007199254740993")
		require.NotContains(t, string(output), "9007199254740992")
	})

	t.Run("trailing data after the page object is rejected", func(t *testing.T) {
		_, stderr, err := run(t, "json", body+"garbage")
		require.Error(t, err)
		require.Contains(t, stderr, "unexpected data after the environments page object")
	})
}
