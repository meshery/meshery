// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package system

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestStartCmdArgs verifies that system start rejects unexpected positional arguments upfront.
func TestStartCmdArgs(t *testing.T) {
	tests := []struct {
		Name          string
		Args          []string
		ExpectError   bool
		ExpectedError error
	}{
		{
			Name:        "valid with no positional arguments",
			Args:        []string{},
			ExpectError: false,
		},
		{
			Name:          "invalid with unexpected positional arguments",
			Args:          []string{"unexpected-arg"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", startUsageMsg)),
		},
		{
			Name:          "invalid with multiple positional arguments",
			Args:          []string{"arg1", "arg2"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", startUsageMsg)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			err := startCmd.Args(startCmd, tt.Args)
			if tt.ExpectError {
				assert.Error(t, err)
				utils.AssertMeshkitErrorsEqual(t, err, tt.ExpectedError)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestStartPreRunEValidatesBoundPlatformFlag(t *testing.T) {
	platformFlag := startCmd.PersistentFlags().Lookup("platform")
	require.NotNil(t, platformFlag)
	originalValue := platformFlag.Value.String()
	originalChanged := platformFlag.Changed
	originalSystemStart := systemStart
	t.Cleanup(func() {
		_ = platformFlag.Value.Set(originalValue)
		platformFlag.Changed = originalChanged
		systemStart = originalSystemStart
	})

	require.NoError(t, platformFlag.Value.Set("invalid"))
	platformFlag.Changed = true
	mesheryctlflags.InitValidators(startCmd)

	err := startCmd.PreRunE(startCmd, nil)
	require.Error(t, err)
	assert.Equal(t, utils.ErrFlagsInvalidCode, meshkiterrors.GetCode(err))
	assert.ErrorContains(t, err, "Invalid value for --platform 'invalid'")
}

// TestStartPreRunEPreflightUsesPlatformFlag verifies that --platform overrides
// the saved context platform before preflight health checks run, so a
// kubernetes-configured context does not require a reachable cluster when
// starting with -p docker.
func TestStartPreRunEPreflightUsesPlatformFlag(t *testing.T) {
	if utils.RerunWithoutDockerTLSEnv(t) {
		return
	}
	if runtime.GOOS == "windows" {
		t.Skip("the fake Docker daemon listens on a unix socket")
	}

	viper.Reset()
	t.Cleanup(viper.Reset)
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(configPath, []byte(`contexts:
  local:
    endpoint: http://localhost:9081
    platform: kubernetes
    version: latest
current-context: local
`), 0o600))
	previousCfgFile := utils.CfgFile
	utils.CfgFile = configPath
	t.Cleanup(func() { utils.CfgFile = previousCfgFile })
	viper.SetConfigFile(configPath)
	require.NoError(t, viper.ReadInConfig())

	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKER_HOST", startFakeDockerDaemon(t))
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "missing-kubeconfig"))
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")

	platformFlag := startCmd.PersistentFlags().Lookup("platform")
	require.NotNil(t, platformFlag)
	originalValue := platformFlag.Value.String()
	originalChanged := platformFlag.Changed
	originalSystemStart := systemStart
	originalPlatformFlag := utils.PlatformFlag
	originalTempContext := tempContext
	t.Cleanup(func() {
		_ = platformFlag.Value.Set(originalValue)
		platformFlag.Changed = originalChanged
		systemStart = originalSystemStart
		utils.PlatformFlag = originalPlatformFlag
		tempContext = originalTempContext
	})
	utils.PlatformFlag = ""
	tempContext = ""

	require.NoError(t, platformFlag.Value.Set(platformDocker))
	platformFlag.Changed = true
	mesheryctlflags.InitValidators(startCmd)

	require.NoError(t, startCmd.PreRunE(startCmd, nil))
}

func TestStartPreRunESkipsSavedVersionValidationOnReset(t *testing.T) {
	if utils.RerunWithoutDockerTLSEnv(t) {
		return
	}
	if runtime.GOOS == "windows" {
		t.Skip("the fake Docker daemon listens on a unix socket")
	}

	viper.Reset()
	t.Cleanup(viper.Reset)
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(configPath, []byte(`contexts:
  local:
    endpoint: http://localhost:9081
    platform: docker
    version: "v0.0.0%zz"
current-context: local
`), 0o600))
	previousCfgFile := utils.CfgFile
	utils.CfgFile = configPath
	t.Cleanup(func() { utils.CfgFile = previousCfgFile })
	viper.SetConfigFile(configPath)
	require.NoError(t, viper.ReadInConfig())

	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKER_HOST", startFakeDockerDaemon(t))
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "missing-kubeconfig"))
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")

	platformFlag := startCmd.PersistentFlags().Lookup("platform")
	resetFlag := startCmd.Flags().Lookup("reset")
	require.NotNil(t, platformFlag)
	require.NotNil(t, resetFlag)
	originalPlatformValue, originalPlatformChanged := platformFlag.Value.String(), platformFlag.Changed
	originalResetValue, originalResetChanged := resetFlag.Value.String(), resetFlag.Changed
	originalSystemStart := systemStart
	originalPlatformFlag := utils.PlatformFlag
	originalTempContext := tempContext
	t.Cleanup(func() {
		_ = platformFlag.Value.Set(originalPlatformValue)
		platformFlag.Changed = originalPlatformChanged
		_ = resetFlag.Value.Set(originalResetValue)
		resetFlag.Changed = originalResetChanged
		systemStart = originalSystemStart
		utils.PlatformFlag = originalPlatformFlag
		tempContext = originalTempContext
	})
	utils.PlatformFlag = ""
	tempContext = ""

	require.NoError(t, platformFlag.Value.Set(platformDocker))
	platformFlag.Changed = true
	require.NoError(t, resetFlag.Value.Set("true"))
	resetFlag.Changed = true
	mesheryctlflags.InitValidators(startCmd)

	require.NoError(t, startCmd.PreRunE(startCmd, nil))
}

func TestPrepareStartContextReloadsConfigAfterReset(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(configPath, []byte(`contexts:
  local:
    endpoint: http://localhost:9081
    token: default
    platform: docker
    channel: stable
    version: latest
current-context: local
tokens:
  - location: auth.json
    name: default
`), 0o600))

	previousCfgFile, previousDefaultPath := utils.CfgFile, utils.DefaultConfigPath
	utils.CfgFile, utils.DefaultConfigPath = configPath, configPath
	t.Cleanup(func() {
		utils.CfgFile, utils.DefaultConfigPath = previousCfgFile, previousDefaultPath
	})
	previousSilent := utils.SilentFlag
	utils.SilentFlag = true
	t.Cleanup(func() { utils.SilentFlag = previousSilent })
	previousSystemStart := systemStart
	systemStart = cmdSystemStart{Reset: true}
	t.Cleanup(func() { systemStart = previousSystemStart })
	previousTempContext := tempContext
	tempContext = ""
	t.Cleanup(func() { tempContext = previousTempContext })
	previousFetch := fetchManifestsFunc
	t.Cleanup(func() { fetchManifestsFunc = previousFetch })
	utils.SetupMeshkitLoggerTesting(t, false)

	viper.SetConfigFile(configPath)
	require.NoError(t, viper.ReadInConfig())

	fetchManifestsFunc = func(*config.MesheryCtlConfig) error {
		// Simulate another mesheryctl process creating and selecting a context
		// on disk while reset is fetching manifests; the global viper instance
		// stays unaware until prepareStartContext reloads the file.
		v := viper.New()
		v.SetConfigFile(configPath)
		if err := v.ReadInConfig(); err != nil {
			return err
		}
		cfg, err := config.GetMesheryCtl(v)
		if err != nil {
			return err
		}
		cfg.Contexts["created"] = config.Context{
			Endpoint: "http://created.example.com:9081",
			Token:    "default",
			Platform: "docker",
			Channel:  "stable",
			Version:  "latest",
		}
		cfg.CurrentContext = "created"
		v.Set("contexts", cfg.Contexts)
		v.Set("current-context", cfg.CurrentContext)
		v.Set("tokens", cfg.Tokens)
		return v.WriteConfigAs(configPath)
	}

	mctlCfg, currCtx, _, _, _, err := prepareStartContext()
	require.NoError(t, err)
	require.NotNil(t, mctlCfg)
	require.NotNil(t, currCtx)
	assert.Equal(t, "created", mctlCfg.GetCurrentContextName())
	assert.Equal(t, "http://created.example.com:9081", currCtx.GetEndpoint())

	v := viper.New()
	v.SetConfigFile(configPath)
	require.NoError(t, v.ReadInConfig())
	onDisk, err := config.GetMesheryCtl(v)
	require.NoError(t, err)
	assert.Equal(t, "created", onDisk.CurrentContext)
	assert.Contains(t, onDisk.Contexts, "created")
	assert.Equal(t, "http://created.example.com:9081", onDisk.Contexts["created"].Endpoint)
	assert.Contains(t, onDisk.Contexts, "local")
}

// TestPrepareStartContextSavesProviderFlag pins the save that a confirmed
// `system provider switch` relies on: the provider reaches start through its
// --provider flag, and start writes it to the context before deploying.
func TestPrepareStartContextSavesProviderFlag(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(configPath, []byte(`contexts:
  local:
    endpoint: http://localhost:9081
    token: default
    platform: docker
    provider: Meshery
    channel: stable
    version: latest
current-context: local
tokens:
  - location: auth.json
    name: default
`), 0o600))

	previousCfgFile, previousDefaultPath := utils.CfgFile, utils.DefaultConfigPath
	utils.CfgFile, utils.DefaultConfigPath = configPath, configPath
	t.Cleanup(func() {
		utils.CfgFile, utils.DefaultConfigPath = previousCfgFile, previousDefaultPath
	})
	previousSystemStart := systemStart
	systemStart = cmdSystemStart{Provider: "Local"}
	t.Cleanup(func() { systemStart = previousSystemStart })
	previousTempContext := tempContext
	tempContext = ""
	t.Cleanup(func() { tempContext = previousTempContext })
	utils.SetupMeshkitLoggerTesting(t, false)

	viper.SetConfigFile(configPath)
	require.NoError(t, viper.ReadInConfig())

	_, currCtx, _, _, _, err := prepareStartContext()
	require.NoError(t, err)
	assert.Equal(t, "Local", currCtx.GetProvider())

	v := viper.New()
	v.SetConfigFile(configPath)
	require.NoError(t, v.ReadInConfig())
	onDisk, err := config.GetMesheryCtl(v)
	require.NoError(t, err)
	assert.Equal(t, "Local", onDisk.Contexts["local"].Provider)
}

func TestPrepareStartContextResetKeepsMeshconfigSectionsFromEnvironment(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
	}{
		{
			name: "CONTEXTS set",
			env:  map[string]string{"CONTEXTS": "unrelated"},
		},
		{
			name: "TOKENS set",
			env:  map[string]string{"TOKENS": "unrelated"},
		},
		{
			name: "CONTEXTS and TOKENS set",
			env: map[string]string{
				"CONTEXTS": "unrelated",
				"TOKENS":   "unrelated",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			configPath := filepath.Join(t.TempDir(), "config.yaml")
			require.NoError(t, os.WriteFile(configPath, []byte(`contexts:
  local:
    endpoint: http://localhost:9081
    token: default
    platform: docker
    channel: stable
    version: latest
current-context: local
tokens:
  - location: auth.json
    name: default
`), 0o600))

			previousCfgFile, previousDefaultPath := utils.CfgFile, utils.DefaultConfigPath
			utils.CfgFile, utils.DefaultConfigPath = configPath, configPath
			t.Cleanup(func() {
				utils.CfgFile, utils.DefaultConfigPath = previousCfgFile, previousDefaultPath
			})
			previousSilent := utils.SilentFlag
			utils.SilentFlag = true
			t.Cleanup(func() { utils.SilentFlag = previousSilent })
			previousSystemStart := systemStart
			systemStart = cmdSystemStart{Reset: true}
			t.Cleanup(func() { systemStart = previousSystemStart })
			previousTempContext := tempContext
			tempContext = ""
			t.Cleanup(func() { tempContext = previousTempContext })
			previousFetch := fetchManifestsFunc
			t.Cleanup(func() { fetchManifestsFunc = previousFetch })
			utils.SetupMeshkitLoggerTesting(t, false)

			// Write a distinct endpoint during manifest fetch because resetContextInConfig
			// resets endpoint back to utils.TemplateContext.Endpoint (while preserving
			// platform "docker", which already differs from TemplateContext.Platform "kubernetes").
			fetchManifestsFunc = func(*config.MesheryCtlConfig) error {
				v := viper.New()
				v.SetConfigFile(configPath)
				if err := v.ReadInConfig(); err != nil {
					return err
				}
				cfg, err := config.GetMesheryCtl(v)
				if err != nil {
					return err
				}
				localCtx := cfg.Contexts["local"]
				localCtx.Endpoint = "http://reloaded.example.com:9081"
				cfg.Contexts["local"] = localCtx
				v.Set("contexts", cfg.Contexts)
				v.Set("current-context", cfg.CurrentContext)
				v.Set("tokens", cfg.Tokens)
				return v.WriteConfigAs(configPath)
			}
			for name, value := range tt.env {
				t.Setenv(name, value)
			}
			t.Setenv("MESHERY_SERVER_CALLBACK_URL", "https://example.com/api/user/token")

			// Mirror initConfig configuring the global viper before commands run.
			viper.SetConfigFile(configPath)
			config.ConfigureViperEnv(viper.GetViper())
			require.NoError(t, viper.ReadInConfig())

			mctlCfg, currCtx, _, callbackURL, _, err := prepareStartContext()
			require.NoError(t, err)
			require.NotNil(t, mctlCfg)
			require.NotNil(t, currCtx)
			assert.Equal(t, "local", mctlCfg.GetCurrentContextName())
			assert.Equal(t, "http://reloaded.example.com:9081", currCtx.GetEndpoint())
			assert.Equal(t, platformDocker, currCtx.GetPlatform())
			assert.Equal(t, []config.Token{{Name: "default", Location: "auth.json"}}, mctlCfg.Tokens)
			// Documented variables are still read from the environment.
			assert.Equal(t, "https://example.com/api/user/token", callbackURL)
		})
	}
}

func TestImageRepository(t *testing.T) {
	tests := []struct {
		name  string
		image string
		want  string
	}{
		{
			name:  "standard tagged image",
			image: "meshery/meshery:stable-latest",
			want:  "meshery/meshery",
		},
		{
			name:  "untagged image",
			image: "meshery/meshery",
			want:  "meshery/meshery",
		},
		{
			name:  "tagged image with registry port",
			image: "localhost:5000/meshery/meshery:stable-latest",
			want:  "localhost:5000/meshery/meshery",
		},
		{
			name:  "untagged image with registry port",
			image: "registry.example.com:5000/org/app",
			want:  "registry.example.com:5000/org/app",
		},
		{
			name:  "image with digest",
			image: "localhost:5000/meshery/meshery@sha256:abc123",
			want:  "localhost:5000/meshery/meshery",
		},
		{
			name:  "image with tag and digest",
			image: "localhost:5000/meshery/meshery:v1.0.0@sha256:abc123",
			want:  "localhost:5000/meshery/meshery",
		},
		{
			name:  "single-segment tagged image",
			image: "ubuntu:22.04",
			want:  "ubuntu",
		},
		{
			name:  "single-segment untagged image",
			image: "ubuntu",
			want:  "ubuntu",
		},
		{
			name:  "ipv6 registry with port and tag",
			image: "[::1]:5000/meshery/meshery:v1.0.0",
			want:  "[::1]:5000/meshery/meshery",
		},
		{
			name:  "ipv6 registry with port and no tag",
			image: "[::1]:5000/meshery/meshery",
			want:  "[::1]:5000/meshery/meshery",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, imageRepository(tt.image))
		})
	}
}

func TestBuildAllowedDockerServicesPreservesRegistryPort(t *testing.T) {
	origServices := make(map[string]utils.Service, len(utils.Services))
	for k, v := range utils.Services {
		origServices[k] = v
	}
	origProvider := systemStart.Provider
	t.Cleanup(func() {
		utils.Services = origServices
		systemStart.Provider = origProvider
	})

	systemStart.Provider = ""
	utils.Services = map[string]utils.Service{
		"meshery": {
			Image: "localhost:5000/meshery/meshery:stable-latest",
		},
		"meshery-istio": {
			Image: "registry.internal:5000/meshery/meshery-istio:edge-latest",
		},
		"watchtower": {
			Image: "containrrr/watchtower:latest",
		},
	}

	currCtx := &config.Context{
		Components: []string{"meshery-istio"},
		Channel:    "stable",
		Provider:   "Local",
	}

	allowed, err := buildAllowedDockerServices(currCtx, "v0.8.0", "http://localhost:9081")
	require.NoError(t, err)
	assert.Equal(t, "localhost:5000/meshery/meshery:stable-v0.8.0", allowed["meshery"].Image)
	assert.Equal(t, "registry.internal:5000/meshery/meshery-istio:stable-latest", allowed["meshery-istio"].Image)
	assert.Equal(t, "containrrr/watchtower:latest", allowed["watchtower"].Image)
}

func TestBuildAllowedDockerServicesSkipsWatchtowerRewrite(t *testing.T) {
	origServices := make(map[string]utils.Service, len(utils.Services))
	for k, v := range utils.Services {
		origServices[k] = v
	}
	origProvider := systemStart.Provider
	t.Cleanup(func() {
		utils.Services = origServices
		systemStart.Provider = origProvider
	})

	systemStart.Provider = ""
	utils.Services = map[string]utils.Service{
		"meshery": {
			Image: "localhost:5000/meshery/meshery:stable-latest",
		},
		"meshery-istio": {
			Image: "registry.internal:5000/meshery/meshery-istio:edge-latest",
		},
		"watchtower": {
			Image: "containrrr/watchtower:latest",
		},
	}

	currCtx := &config.Context{
		Components: []string{"watchtower", "meshery-istio"},
		Channel:    "stable",
		Provider:   "Local",
	}

	allowed, err := buildAllowedDockerServices(currCtx, "v0.8.0", "http://localhost:9081")
	require.NoError(t, err)
	assert.Equal(t, "containrrr/watchtower:latest", allowed["watchtower"].Image)
	assert.Equal(t, "containrrr/watchtower:latest", utils.Services["watchtower"].Image)
	assert.Equal(t, "registry.internal:5000/meshery/meshery-istio:stable-latest", allowed["meshery-istio"].Image)
	assert.Equal(t, "localhost:5000/meshery/meshery:stable-v0.8.0", allowed["meshery"].Image)
}
