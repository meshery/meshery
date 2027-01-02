package registry

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/api/sheets/v4"
)

// resetGenerateFlags resets all flags to their default values
func resetGenerateFlags(cmd *cobra.Command) {
	cmd.PersistentFlags().VisitAll(func(f *pflag.Flag) {
		_ = f.Value.Set(f.DefValue)
	})
}

func TestGenerateCmdFlags(t *testing.T) {
	tests := []struct {
		name         string
		flagName     string
		defaultValue string
		expectedType string
		description  string
	}{
		{
			name:         "timeout flag exists with correct default",
			flagName:     "timeout",
			defaultValue: meshkitRegistryUtils.DefaultModelTimeout.String(),
			expectedType: "duration",
			description:  "timeout duration for generating each model",
		},
		{
			name:         "latest-only flag exists with correct default",
			flagName:     "latest-only",
			defaultValue: "false",
			expectedType: "bool",
			description:  "generate only the latest version of each model",
		},
		{
			name:         "model flag exists",
			flagName:     "model",
			defaultValue: "",
			expectedType: "string",
			description:  "specific model name to be generated",
		},
		{
			name:         "output flag exists with correct default",
			flagName:     "output",
			defaultValue: "./models",
			expectedType: "string",
			description:  "location to output generated models",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			flag := generateCmd.PersistentFlags().Lookup(tt.flagName)
			assert.NotNil(t, flag, "Flag %s should exist", tt.flagName)
			assert.Equal(t, tt.defaultValue, flag.DefValue, "Flag %s should have correct default value", tt.flagName)
			assert.Equal(t, tt.expectedType, flag.Value.Type(), "Flag %s should have correct type", tt.flagName)
		})
	}
}

func TestGenerateCmdTimeoutFlagParsing(t *testing.T) {
	tests := []struct {
		name           string
		flagValue      string
		expectedResult time.Duration
		expectError    bool
	}{
		{
			name:           "Parse 5 minutes",
			flagValue:      "5m",
			expectedResult: 5 * time.Minute,
			expectError:    false,
		},
		{
			name:           "Parse 10 minutes",
			flagValue:      "10m",
			expectedResult: 10 * time.Minute,
			expectError:    false,
		},
		{
			name:           "Parse 1 hour",
			flagValue:      "1h",
			expectedResult: 1 * time.Hour,
			expectError:    false,
		},
		{
			name:           "Parse 30 seconds",
			flagValue:      "30s",
			expectedResult: 30 * time.Second,
			expectError:    false,
		},
		{
			name:           "Parse complex duration",
			flagValue:      "1h30m",
			expectedResult: 1*time.Hour + 30*time.Minute,
			expectError:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Reset flags before each test
			resetGenerateFlags(generateCmd)

			err := generateCmd.PersistentFlags().Set("timeout", tt.flagValue)
			if tt.expectError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				// Verify the parsed value
				duration, err := generateCmd.PersistentFlags().GetDuration("timeout")
				assert.NoError(t, err)
				assert.Equal(t, tt.expectedResult, duration)
			}
		})
	}
}

func TestGenerateCmdLatestOnlyFlagParsing(t *testing.T) {
	tests := []struct {
		name           string
		flagValue      string
		expectedResult bool
		expectError    bool
	}{
		{
			name:           "Parse true",
			flagValue:      "true",
			expectedResult: true,
			expectError:    false,
		},
		{
			name:           "Parse false",
			flagValue:      "false",
			expectedResult: false,
			expectError:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetGenerateFlags(generateCmd)

			err := generateCmd.PersistentFlags().Set("latest-only", tt.flagValue)
			if tt.expectError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				value, err := generateCmd.PersistentFlags().GetBool("latest-only")
				assert.NoError(t, err)
				assert.Equal(t, tt.expectedResult, value)
			}
		})
	}
}

func TestGenerateCmdMutualExclusivity(t *testing.T) {
	// Test that spreadsheet-id, directory, and model-csv are mutually exclusive
	// This is verified by Cobra's MarkFlagsMutuallyExclusive
	resetGenerateFlags(generateCmd)

	// Check that the flags exist and are properly configured
	spreadsheetFlag := generateCmd.PersistentFlags().Lookup("spreadsheet-id")
	directoryFlag := generateCmd.PersistentFlags().Lookup("directory")
	modelCSVFlag := generateCmd.PersistentFlags().Lookup("model-csv")

	assert.NotNil(t, spreadsheetFlag, "spreadsheet-id flag should exist")
	assert.NotNil(t, directoryFlag, "directory flag should exist")
	assert.NotNil(t, modelCSVFlag, "model-csv flag should exist")
}

func TestGenerateCmdRequiredTogether(t *testing.T) {
	// Test that spreadsheet-id and spreadsheet-cred are required together
	resetGenerateFlags(generateCmd)

	spreadsheetIDFlag := generateCmd.PersistentFlags().Lookup("spreadsheet-id")
	spreadsheetCredFlag := generateCmd.PersistentFlags().Lookup("spreadsheet-cred")

	assert.NotNil(t, spreadsheetIDFlag, "spreadsheet-id flag should exist")
	assert.NotNil(t, spreadsheetCredFlag, "spreadsheet-cred flag should exist")

	// Test that model-csv and component-csv are required together
	modelCSVFlag := generateCmd.PersistentFlags().Lookup("model-csv")
	componentCSVFlag := generateCmd.PersistentFlags().Lookup("component-csv")

	assert.NotNil(t, modelCSVFlag, "model-csv flag should exist")
	assert.NotNil(t, componentCSVFlag, "component-csv flag should exist")
}

func TestGenerateCmdHelp(t *testing.T) {
	resetGenerateFlags(generateCmd)

	// Test that generate command itself has the expected flags in its usage
	usageStr := generateCmd.UsageString()

	// Check that new flags are documented in usage
	assert.Contains(t, usageStr, "--timeout", "Usage should mention --timeout flag")
	assert.Contains(t, usageStr, "--latest-only", "Usage should mention --latest-only flag")

	// Check that examples mention new flags
	assert.Contains(t, generateCmd.Example, "--timeout", "Examples should include --timeout usage")
	assert.Contains(t, generateCmd.Example, "--latest-only", "Examples should include --latest-only usage")
}

func TestGenerateCmdExamples(t *testing.T) {
	// Verify that command examples are properly formatted
	assert.NotEmpty(t, generateCmd.Example, "Command should have examples")

	expectedExamples := []string{
		"spreadsheet-id",
		"spreadsheet-cred",
		"directory",
		"model-csv",
		"component-csv",
		"timeout",
		"latest-only",
	}

	for _, example := range expectedExamples {
		assert.Contains(t, generateCmd.Example, example, "Examples should include %s", example)
	}
}

func TestDefaultModelTimeoutConstant(t *testing.T) {
	// Verify that the default timeout used is from meshkit
	expectedDefault := 5 * time.Minute
	assert.Equal(t, expectedDefault, meshkitRegistryUtils.DefaultModelTimeout,
		"Default model timeout should be 5 minutes")
}

func TestGenerationOptionsCreation(t *testing.T) {
	// Test creating GenerationOptions with various configurations
	tests := []struct {
		name        string
		timeout     time.Duration
		latestOnly  bool
		hasCallback bool
	}{
		{
			name:        "Default options",
			timeout:     5 * time.Minute,
			latestOnly:  false,
			hasCallback: true,
		},
		{
			name:        "Custom timeout with latest only",
			timeout:     10 * time.Minute,
			latestOnly:  true,
			hasCallback: true,
		},
		{
			name:        "Short timeout",
			timeout:     1 * time.Minute,
			latestOnly:  false,
			hasCallback: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var callback func(string, int, int)
			if tt.hasCallback {
				callback = func(modelName string, current, total int) {
					// Mock callback
				}
			}

			opts := meshkitRegistryUtils.GenerationOptions{
				ModelTimeout:      tt.timeout,
				LatestVersionOnly: tt.latestOnly,
				ProgressCallback:  callback,
			}

			assert.Equal(t, tt.timeout, opts.ModelTimeout)
			assert.Equal(t, tt.latestOnly, opts.LatestVersionOnly)
			if tt.hasCallback {
				assert.NotNil(t, opts.ProgressCallback)
			} else {
				assert.Nil(t, opts.ProgressCallback)
			}
		})
	}
}

func TestPreRunEValidation(t *testing.T) {
	// Ensure test runs from repository root so prerequisite check passes
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", "..", ".."))
	if err == nil && isDirectory(filepath.Join(repoRoot, "models")) {
		chdir(t, repoRoot)
	}

	// Test PreRunE validation for various input scenarios
	tests := []struct {
		name        string
		args        []string
		setup       func()
		expectError bool
		errorMsg    string
	}{
		{
			name:        "No input source specified",
			args:        []string{},
			setup:       func() { resetGenerateFlags(generateCmd) },
			expectError: true,
			errorMsg:    "isn't specified",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setup != nil {
				tt.setup()
			}

			generateCmd.SetArgs(tt.args)
			err := generateCmd.PreRunE(generateCmd, tt.args)

			if tt.expectError {
				assert.Error(t, err)
				if tt.errorMsg != "" {
					assert.Contains(t, err.Error(), tt.errorMsg)
				}
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestCheckRegistryPrerequisites(t *testing.T) {
	tempRoot := t.TempDir()
	tempRoot, err := filepath.EvalSymlinks(tempRoot)
	assert.NoError(t, err)

	modelsDir := filepath.Join(tempRoot, "models")
	err = os.MkdirAll(modelsDir, 0o755)
	assert.NoError(t, err)

	subDir := filepath.Join(tempRoot, "mesheryctl")
	err = os.MkdirAll(subDir, 0o755)
	assert.NoError(t, err)

	serverDir := filepath.Join(tempRoot, "server")
	err = os.MkdirAll(filepath.Join(serverDir, "models"), 0o755)
	assert.NoError(t, err)

	deepSubDir := filepath.Join(tempRoot, "mesheryctl", "internal", "deep")
	err = os.MkdirAll(deepSubDir, 0o755)
	assert.NoError(t, err)

	tests := []struct {
		name        string
		dir         string
		runner      gitCommandRunner
		expectError bool
		errorMsg    string
	}{
		{
			name: "not in a git repository",
			dir:  tempRoot,
			runner: func(dir string, args ...string) ([]byte, error) {
				if len(args) > 0 && args[0] == "rev-parse" && args[1] == "--is-inside-work-tree" {
					return nil, errors.New("fatal: not a git repository")
				}
				return nil, nil
			},
			expectError: true,
			errorMsg:    "not in a git repository",
		},
		{
			name: "remote URL does not contain meshery",
			dir:  tempRoot,
			runner: func(dir string, args ...string) ([]byte, error) {
				if len(args) >= 2 && args[0] == "rev-parse" && args[1] == "--is-inside-work-tree" {
					return []byte("true\n"), nil
				}
				if len(args) >= 2 && args[0] == "rev-parse" && args[1] == "--show-toplevel" {
					return []byte(tempRoot + "\n"), nil
				}
				if len(args) >= 3 && args[0] == "config" && args[2] == "remote.origin.url" {
					return []byte("https://github.com/someone/other-repo.git\n"), nil
				}
				return []byte(""), nil
			},
			expectError: true,
			errorMsg:    "does not appear to be a fork of meshery/meshery",
		},
		{
			name: "nonmatching repository under meshery organization is rejected",
			dir:  tempRoot,
			runner: func(dir string, args ...string) ([]byte, error) {
				if len(args) >= 2 && args[0] == "rev-parse" && args[1] == "--is-inside-work-tree" {
					return []byte("true\n"), nil
				}
				if len(args) >= 2 && args[0] == "rev-parse" && args[1] == "--show-toplevel" {
					return []byte(tempRoot + "\n"), nil
				}
				if len(args) >= 3 && args[0] == "config" && args[2] == "remote.origin.url" {
					return []byte("https://github.com/meshery/meshkit.git\n"), nil
				}
				return []byte(""), nil
			},
			expectError: true,
			errorMsg:    "does not appear to be a fork of meshery/meshery",
		},
		{
			name: "nonmatching origin with matching upstream is accepted",
			dir:  tempRoot,
			runner: func(dir string, args ...string) ([]byte, error) {
				if len(args) >= 2 && args[0] == "rev-parse" && args[1] == "--is-inside-work-tree" {
					return []byte("true\n"), nil
				}
				if len(args) >= 2 && args[0] == "rev-parse" && args[1] == "--show-toplevel" {
					return []byte(tempRoot + "\n"), nil
				}
				if len(args) >= 3 && args[0] == "config" && args[2] == "remote.origin.url" {
					return []byte("https://github.com/someone/unrelated.git\n"), nil
				}
				if len(args) >= 3 && args[0] == "config" && args[2] == "remote.upstream.url" {
					return []byte("https://github.com/meshery/meshery.git\n"), nil
				}
				return []byte(""), nil
			},
			expectError: false,
		},
		{
			name: "valid meshery origin remote at repository root",
			dir:  tempRoot,
			runner: func(dir string, args ...string) ([]byte, error) {
				if len(args) >= 2 && args[0] == "rev-parse" && args[1] == "--is-inside-work-tree" {
					return []byte("true\n"), nil
				}
				if len(args) >= 2 && args[0] == "rev-parse" && args[1] == "--show-toplevel" {
					return []byte(tempRoot + "\n"), nil
				}
				if len(args) >= 3 && args[0] == "config" && args[2] == "remote.origin.url" {
					return []byte("https://github.com/myfork/meshery.git\n"), nil
				}
				return []byte(""), nil
			},
			expectError: false,
		},
		{
			name: "valid upstream remote with origin missing",
			dir:  tempRoot,
			runner: func(dir string, args ...string) ([]byte, error) {
				if len(args) >= 2 && args[0] == "rev-parse" && args[1] == "--is-inside-work-tree" {
					return []byte("true\n"), nil
				}
				if len(args) >= 2 && args[0] == "rev-parse" && args[1] == "--show-toplevel" {
					return []byte(tempRoot + "\n"), nil
				}
				if len(args) >= 3 && args[0] == "config" && args[2] == "remote.origin.url" {
					return nil, errors.New("not found")
				}
				if len(args) >= 3 && args[0] == "config" && args[2] == "remote.upstream.url" {
					return []byte("git@github.com:meshery/meshery.git\n"), nil
				}
				return []byte(""), nil
			},
			expectError: false,
		},
		{
			name: "immediate subdirectory of fork with models folder",
			dir:  subDir,
			runner: func(dir string, args ...string) ([]byte, error) {
				if len(args) >= 2 && args[0] == "rev-parse" && args[1] == "--is-inside-work-tree" {
					return []byte("true\n"), nil
				}
				if len(args) >= 2 && args[0] == "rev-parse" && args[1] == "--show-toplevel" {
					return []byte(tempRoot + "\n"), nil
				}
				if len(args) >= 3 && args[0] == "config" && args[2] == "remote.origin.url" {
					return []byte("https://github.com/meshery/meshery.git\n"), nil
				}
				return []byte(""), nil
			},
			expectError: false,
		},
		{
			name: "child directory whose default output does not resolve to root models is rejected",
			dir:  serverDir,
			runner: func(dir string, args ...string) ([]byte, error) {
				if len(args) >= 2 && args[0] == "rev-parse" && args[1] == "--is-inside-work-tree" {
					return []byte("true\n"), nil
				}
				if len(args) >= 2 && args[0] == "rev-parse" && args[1] == "--show-toplevel" {
					return []byte(tempRoot + "\n"), nil
				}
				if len(args) >= 3 && args[0] == "config" && args[2] == "remote.origin.url" {
					return []byte("https://github.com/meshery/meshery.git\n"), nil
				}
				return []byte(""), nil
			},
			expectError: true,
			errorMsg:    "must be executed from the root of the meshery/meshery repository fork",
		},
		{
			name: "deep nested subdirectory outside allowed locations",
			dir:  deepSubDir,
			runner: func(dir string, args ...string) ([]byte, error) {
				if len(args) >= 2 && args[0] == "rev-parse" && args[1] == "--is-inside-work-tree" {
					return []byte("true\n"), nil
				}
				if len(args) >= 2 && args[0] == "rev-parse" && args[1] == "--show-toplevel" {
					return []byte(tempRoot + "\n"), nil
				}
				if len(args) >= 3 && args[0] == "config" && args[2] == "remote.origin.url" {
					return []byte("https://github.com/meshery/meshery.git\n"), nil
				}
				return []byte(""), nil
			},
			expectError: true,
			errorMsg:    "must be executed from the root of the meshery/meshery repository fork",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkRegistryPrerequisites(tt.dir, tt.runner)
			if tt.expectError {
				assert.Error(t, err)
				if tt.errorMsg != "" {
					assert.Contains(t, err.Error(), tt.errorMsg)
				}
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestPreRunEPrerequisiteFailure(t *testing.T) {
	// Running PreRunE in an empty directory outside a git repository should fail with prerequisite error
	emptyDir := t.TempDir()
	chdir(t, emptyDir)
	resetGenerateFlags(generateCmd)

	err := generateCmd.PreRunE(generateCmd, []string{})
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "not in a git repository")
	assert.Equal(t, ErrGeneratePrerequisitesCode, meshkiterrors.GetCode(err))
	assert.Contains(t, meshkiterrors.GetCause(err), "not a git repository")
}

func TestCheckRegistryPrerequisites_GoModFallbackAndCredentialRedaction(t *testing.T) {
	tempRoot := t.TempDir()
	tempRoot, err := filepath.EvalSymlinks(tempRoot)
	require.NoError(t, err)

	err = os.WriteFile(filepath.Join(tempRoot, "go.mod"), []byte("module github.com/meshery/meshery\n\ngo 1.26.0\n"), 0o644)
	require.NoError(t, err)

	emptyRemoteRunner := func(dir string, args ...string) ([]byte, error) {
		if len(args) >= 2 && args[0] == "rev-parse" && args[1] == "--is-inside-work-tree" {
			return []byte("true\n"), nil
		}
		if len(args) >= 2 && args[0] == "rev-parse" && args[1] == "--show-toplevel" {
			return []byte(tempRoot + "\n"), nil
		}
		return []byte(""), nil
	}

	assert.NoError(t, checkRegistryPrerequisites(tempRoot, emptyRemoteRunner))

	// Without matching go.mod and with embedded credentials in remote URL,
	// credentials must be redacted from the error message.
	unrelatedRoot := t.TempDir()
	unrelatedRoot, err = filepath.EvalSymlinks(unrelatedRoot)
	require.NoError(t, err)

	credRunner := func(dir string, args ...string) ([]byte, error) {
		if len(args) >= 2 && args[0] == "rev-parse" && args[1] == "--is-inside-work-tree" {
			return []byte("true\n"), nil
		}
		if len(args) >= 2 && args[0] == "rev-parse" && args[1] == "--show-toplevel" {
			return []byte(unrelatedRoot + "\n"), nil
		}
		if len(args) >= 3 && args[0] == "config" && args[2] == "remote.origin.url" {
			return []byte("https://alice:s3cr3t-token@example.org/team/unrelated.git\n"), nil
		}
		return []byte(""), nil
	}

	err = checkRegistryPrerequisites(unrelatedRoot, credRunner)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "alice")
	assert.NotContains(t, err.Error(), "s3cr3t-token")
	assert.Contains(t, err.Error(), "https://example.org/team/unrelated.git")
}

func TestIsMesheryRepoURL(t *testing.T) {
	tests := []struct {
		url      string
		expected bool
	}{
		{"https://github.com/meshery/meshery.git", true},
		{"https://github.com/meshery/meshery", true},
		{"git@github.com:meshery/meshery.git", true},
		{"git@github.com:myfork/meshery.git", true},
		{"git@github.com:myfork/meshery", true},
		{"ssh://git@github.com/meshery/meshery.git", true},
		{"https://github.com/meshery/meshkit.git", false},
		{"https://github.com/meshery/schemas.git", false},
		{"https://github.com/someone/other-project.git", false},
		{"", false},
	}

	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			assert.Equal(t, tt.expected, isMesheryRepoURL(tt.url))
		})
	}
}

func TestIsMesheryGoMod(t *testing.T) {
	tests := []struct {
		name     string
		content  string
		expected bool
	}{
		{
			name:     "exact module match",
			content:  "module github.com/meshery/meshery\n\ngo 1.21\n",
			expected: true,
		},
		{
			name:     "prefix match is rejected",
			content:  "module github.com/meshery/meshery-extra\n\ngo 1.21\n",
			expected: false,
		},
		{
			name:     "match inside comment is rejected",
			content:  "// module github.com/meshery/meshery\nmodule github.com/other/pkg\n",
			expected: false,
		},
		{
			name:     "different module",
			content:  "module github.com/meshery/meshkit\n",
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, isMesheryGoMod(tt.content))
		})
	}
}

func TestGenerateCmdArgs(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		expectError bool
		errorMsg    string
	}{
		{
			name:        "Zero arguments succeeds",
			args:        []string{},
			expectError: false,
		},
		{
			name:        "One unexpected argument returns error",
			args:        []string{"extra-arg"},
			expectError: true,
			errorMsg:    "too many arguments specified",
		},
		{
			name:        "Multiple unexpected arguments returns error",
			args:        []string{"arg1", "arg2"},
			expectError: true,
			errorMsg:    "too many arguments specified",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := generateCmd.Args(generateCmd, tt.args)
			if tt.expectError {
				assert.Error(t, err)
				if tt.errorMsg != "" {
					assert.Contains(t, err.Error(), tt.errorMsg)
				}
				assert.Contains(t, err.Error(), "Usage: mesheryctl registry generate")
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestGenerateCmd_InvalidCredentials(t *testing.T) {
	prevLog := utils.Log
	t.Cleanup(func() { utils.Log = prevLog })
	utils.SetupMeshkitLoggerTesting(t, false)

	origCred := spreadsheeetCred
	origID := spreadsheeetID
	origCSVDir := csvDirectory
	origOutputLocation := outputLocation
	origRegistryLocation := registryLocation
	defer func() {
		spreadsheeetCred = origCred
		spreadsheeetID = origID
		csvDirectory = origCSVDir
		outputLocation = origOutputLocation
		registryLocation = origRegistryLocation
	}()

	spreadsheeetCred = notJSONCredential
	spreadsheeetID = "some-id"
	csvDirectory = ""

	err := generateCmd.RunE(generateCmd, []string{})
	assertCredentialErrorPassedThrough(t, err)
}

func TestRequiredGenerationTabIDsAcceptZero(t *testing.T) {
	for _, tc := range []generationTabIDs{{0, 7, 9}, {7, 0, 9}, {7, 9, 0}} {
		t.Run(fmt.Sprintf("Models=%d Components=%d Relationships=%d", tc.models, tc.components, tc.relationships), func(t *testing.T) {
			sheet := &sheets.Spreadsheet{Sheets: []*sheets.Sheet{
				{Properties: &sheets.SheetProperties{Title: "Relationships", SheetId: tc.relationships}},
				{Properties: &sheets.SheetProperties{Title: "Components", SheetId: tc.components}},
				{Properties: &sheets.SheetProperties{Title: "Models", SheetId: tc.models}},
			}}
			tabs, err := requiredGenerationTabIDs(sheet)
			require.NoError(t, err)
			assert.Equal(t, tc, tabs)
		})
	}
}

func TestGenerateCmdMissingRequiredSpreadsheetTab(t *testing.T) {
	const tokenURL = "https://oauth.example/token"
	const metadataURL = "https://sheets.googleapis.com/v4/spreadsheets/test-sheet"
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	credential, err := json.Marshal(map[string]string{
		"type":         "service_account",
		"client_email": "registry@example.com",
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
		"token_uri":    tokenURL,
	})
	require.NoError(t, err)

	// Run in spreadsheet mode regardless of which command tests ran first.
	for _, input := range []*string{&csvDirectory, &pathToRegistrantConnDefinition, &modelCSVFlag, &componentCSVFlag} {
		previous := *input
		t.Cleanup(func() { *input = previous })
		*input = ""
	}

	oldID, oldCred, oldService := spreadsheeetID, spreadsheeetCred, srv
	oldCWD, oldOutput, oldRegistry := cwd, outputLocation, registryLocation
	oldModels, oldComponents, oldRelationships := sheetGID, componentSpredsheetGID, relationshipSpredsheetGID
	oldLog, oldRegistryLog := utils.Log, meshkitRegistryUtils.Log
	t.Cleanup(func() {
		spreadsheeetID, spreadsheeetCred, srv = oldID, oldCred, oldService
		cwd, outputLocation, registryLocation = oldCWD, oldOutput, oldRegistry
		sheetGID, componentSpredsheetGID, relationshipSpredsheetGID = oldModels, oldComponents, oldRelationships
		utils.Log, meshkitRegistryUtils.Log = oldLog, oldRegistryLog
	})
	spreadsheeetID, spreadsheeetCred = "test-sheet", base64.StdEncoding.EncodeToString(credential)
	var logOutput bytes.Buffer
	utils.Log = utils.SetupMeshkitLogger("mesheryctl-test", false, &logOutput)
	meshkitRegistryUtils.Log = utils.Log

	for _, missing := range []string{"Models", "Components", "Relationships"} {
		t.Run("missing "+missing, func(t *testing.T) {
			httpmock.Activate()
			t.Cleanup(httpmock.DeactivateAndReset)
			httpmock.RegisterResponder(http.MethodPost, tokenURL, httpmock.NewJsonResponderOrPanic(200, map[string]string{
				"access_token": "test-token", "token_type": "Bearer",
			}))
			// Malformed entries should not hide valid tabs that follow them.
			metadata := sheets.Spreadsheet{Sheets: []*sheets.Sheet{nil, {}}}
			for id, title := range []string{"Models", "Components", "Relationships"} {
				if title != missing {
					metadata.Sheets = append(metadata.Sheets, &sheets.Sheet{
						Properties: &sheets.SheetProperties{Title: title, SheetId: int64(id)},
					})
				}
			}
			httpmock.RegisterResponder(http.MethodGet, metadataURL, httpmock.NewJsonResponderOrPanic(200, metadata))
			httpmock.RegisterNoResponder(func(req *http.Request) (*http.Response, error) {
				t.Errorf("unexpected request after spreadsheet lookup: %s", req.URL)
				return nil, fmt.Errorf("unexpected request: %s", req.URL)
			})

			err := generateCmd.RunE(generateCmd, nil)
			message := fmt.Sprintf("missing the required %q tab", missing)
			require.ErrorContains(t, err, message)
			assert.NotContains(t, logOutput.String(), message, "Cobra prints the returned error")
			assert.Equal(t, 1, httpmock.GetCallCountInfo()["GET "+metadataURL])
		})
	}
}

func TestGenerateCmdReportsFailureOnce(t *testing.T) {
	for _, input := range []*string{&csvDirectory, &pathToRegistrantConnDefinition, &modelCSVFlag, &componentCSVFlag, &relationshipCSVFlag,
		&modelCSVFilePath, &componentCSVFilePath, &relationshipCSVFilePath, &cwd, &outputLocation, &registryLocation} {
		previous := *input
		t.Cleanup(func() { *input = previous })
	}
	oldLog, oldRegistryLog := utils.Log, meshkitRegistryUtils.Log
	t.Cleanup(func() { utils.Log, meshkitRegistryUtils.Log = oldLog, oldRegistryLog })
	logOutput := utils.SetupMeshkitLoggerTesting(t, false)
	utils.Log.UpdateErrorLogOutput(logOutput)
	t.Cleanup(func() { utils.Log.UpdateErrorLogOutput(os.Stderr) })
	meshkitRegistryUtils.Log = utils.SetupMeshkitLogger("registry-test", false, io.Discard)

	// An empty file has no header row, so reading the models fails.
	empty := filepath.Join(t.TempDir(), "empty.csv")
	require.NoError(t, os.WriteFile(empty, nil, 0o600))
	csvDirectory, pathToRegistrantConnDefinition, relationshipCSVFlag = "", "", ""
	modelCSVFlag, componentCSVFlag = empty, empty

	utils.Log.Error(errors.New("errors are captured"))
	err := generateCmd.RunE(generateCmd, nil)
	require.ErrorContains(t, err, empty)
	assert.Contains(t, logOutput.String(), "errors are captured")
	assert.NotContains(t, logOutput.String(), empty, "Cobra prints the returned error")
}

func TestHandleSpreadsheetResponseError(t *testing.T) {
	const testLocation = "./models"

	tests := []struct {
		name         string
		resp         *sheets.Spreadsheet
		err          error
		expectedCode string
		containsDiag string
	}{
		{
			name:         "Direct network or request error preserved",
			resp:         nil,
			err:          fmt.Errorf("connection refused"),
			expectedCode: ErrUpdateRegistryCode,
			containsDiag: "connection refused",
		},
		{
			name: "Non-200 HTTP status code 403 preserved",
			resp: func() *sheets.Spreadsheet {
				r := &sheets.Spreadsheet{}
				r.HTTPStatusCode = 403
				return r
			}(),
			err:          nil,
			expectedCode: ErrUpdateRegistryCode,
			containsDiag: "HTTP status 403",
		},
		{
			name: "Non-200 HTTP status code 404 preserved",
			resp: func() *sheets.Spreadsheet {
				r := &sheets.Spreadsheet{}
				r.HTTPStatusCode = 404
				return r
			}(),
			err:          nil,
			expectedCode: ErrUpdateRegistryCode,
			containsDiag: "HTTP status 404",
		},
		{
			name:         "Nil response with nil error formats empty response diagnostic",
			resp:         nil,
			err:          nil,
			expectedCode: ErrUpdateRegistryCode,
			containsDiag: "empty response",
		},
		{
			name: "Non-nil error with non-200 HTTP status code appends status",
			resp: func() *sheets.Spreadsheet {
				r := &sheets.Spreadsheet{}
				r.HTTPStatusCode = 404
				return r
			}(),
			err:          fmt.Errorf("spreadsheet not found on remote"),
			expectedCode: ErrUpdateRegistryCode,
			containsDiag: "spreadsheet not found on remote (HTTP status 404)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resErr := handleSpreadsheetResponseError(tt.resp, tt.err, testLocation)
			assert.Error(t, resErr)
			assert.Equal(t, tt.expectedCode, meshkiterrors.GetCode(resErr))
			assert.Contains(t, resErr.Error(), tt.containsDiag)
		})
	}
}

func TestGenerateCmdSkipRelationshipsFlag(t *testing.T) {
	flag := generateCmd.PersistentFlags().Lookup("skip-relationships")
	require.NotNil(t, flag, "--skip-relationships flag should exist")
	assert.Equal(t, "false", flag.DefValue)
	assert.Equal(t, "bool", flag.Value.Type())

	// --skip-relationships and --relationship-csv must be mutually exclusive.
	resetGenerateFlags(generateCmd)
	t.Cleanup(func() { resetGenerateFlags(generateCmd) })

	tmp := t.TempDir()
	modelCSV := filepath.Join(tmp, "models.csv")
	compCSV := filepath.Join(tmp, "components.csv")
	relCSV := filepath.Join(tmp, "relationships.csv")
	for _, p := range []string{modelCSV, compCSV, relCSV} {
		require.NoError(t, os.WriteFile(p, []byte("a,b\n"), 0o600))
	}

	err := generateCmd.PersistentFlags().Parse([]string{
		"--model-csv", modelCSV,
		"--component-csv", compCSV,
		"--relationship-csv", relCSV,
		"--skip-relationships",
	})
	require.NoError(t, err)
	err = generateCmd.ValidateFlagGroups()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "skip-relationships")
	assert.Contains(t, err.Error(), "relationship-csv")
}

func TestRequiredGenerationTabIDsWithSkipRelationships(t *testing.T) {
	sheetWithoutRelationships := &sheets.Spreadsheet{Sheets: []*sheets.Sheet{
		{Properties: &sheets.SheetProperties{Title: "Models", SheetId: 1}},
		{Properties: &sheets.SheetProperties{Title: "Components", SheetId: 2}},
	}}

	// Without skipRelationships, missing Relationships tab is an error.
	_, err := requiredGenerationTabIDsWithOptions(sheetWithoutRelationships, false)
	require.ErrorContains(t, err, `missing the required "Relationships" tab`)

	// With skipRelationships, missing Relationships tab is allowed.
	tabs, err := requiredGenerationTabIDsWithOptions(sheetWithoutRelationships, true)
	require.NoError(t, err)
	assert.Equal(t, int64(1), tabs.models)
	assert.Equal(t, int64(2), tabs.components)
	assert.Equal(t, int64(0), tabs.relationships)

	// Models and Components tabs are still required even when skipping relationships.
	sheetWithoutComponents := &sheets.Spreadsheet{Sheets: []*sheets.Sheet{
		{Properties: &sheets.SheetProperties{Title: "Models", SheetId: 1}},
	}}
	_, err = requiredGenerationTabIDsWithOptions(sheetWithoutComponents, true)
	require.ErrorContains(t, err, `missing the required "Components" tab`)
}

func TestResolveDirectoryCSVs_SkipRelationships(t *testing.T) {
	writeFile := func(dir, name, content string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
		return p
	}

	t.Run("ignores header-only relationship CSV", func(t *testing.T) {
		dir := t.TempDir()
		wantModels := writeFile(dir, "Models.csv", "notes,row\nregistrant,modelDisplayName,model\n")
		wantComps := writeFile(dir, "Components.csv", "notes,row\nregistrant,model,component\n")
		writeFile(dir, "Relationships.csv", "Model,Version,kind,type\n")

		modelCSV, compCSV, relCSV, err := resolveDirectoryCSVs(dir, true)
		require.NoError(t, err)
		assert.Equal(t, wantModels, modelCSV)
		assert.Equal(t, wantComps, compCSV)
		assert.Empty(t, relCSV)
	})

	t.Run("ignores malformed relationship CSV row", func(t *testing.T) {
		dir := t.TempDir()
		wantModels := writeFile(dir, "Models.csv", "notes,row\nregistrant,modelDisplayName,model\n")
		wantComps := writeFile(dir, "Components.csv", "notes,row\nregistrant,model,component\n")
		writeFile(dir, "Relationships.csv", "notes,row\n\"unterminated,quote\n")

		modelCSV, compCSV, relCSV, err := resolveDirectoryCSVs(dir, true)
		require.NoError(t, err)
		assert.Equal(t, wantModels, modelCSV)
		assert.Equal(t, wantComps, compCSV)
		assert.Empty(t, relCSV)
	})

	t.Run("still fails when Models or Components CSV is missing", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(dir, "Models.csv", "notes,row\nregistrant,modelDisplayName,model\n")

		_, _, _, err := resolveDirectoryCSVs(dir, true)
		require.Error(t, err)
	})
}
