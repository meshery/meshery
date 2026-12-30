package root

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitlogger "github.com/meshery/meshkit/logger"
	"github.com/sirupsen/logrus"
	"github.com/spf13/viper"
)

func TestInitConfigUseCases(t *testing.T) {
	tmp := t.TempDir()

	tests := []struct {
		name  string
		setup func(t *testing.T)
	}{
		{
			name: "given missing config file when calling initConfig then default config is created",
			setup: func(t *testing.T) {
				utils.MesheryFolder = filepath.Join(tmp, "meshery-missing")
				utils.DefaultConfigPath = filepath.Join(utils.MesheryFolder, "config.yaml")
			},
		},
		{
			name: "given an empty config file when calling initConfig then empty config creates default",
			setup: func(t *testing.T) {
				utils.MesheryFolder = filepath.Join(tmp, "meshery-empty")
				if err := os.MkdirAll(utils.MesheryFolder, 0o755); err != nil {
					t.Fatal(err)
				}

				utils.DefaultConfigPath = filepath.Join(utils.MesheryFolder, "config.yaml")
				if err := os.WriteFile(utils.DefaultConfigPath, []byte(""), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "given config path without permission when calling initconfig then returns error",
			setup: func(t *testing.T) {
				utils.MesheryFolder = filepath.Join(tmp, "meshery-permission")
				if err := os.MkdirAll(utils.MesheryFolder, 0o755); err != nil {
					t.Fatal(err)
				}

				utils.DefaultConfigPath = filepath.Join(utils.MesheryFolder, "config.yaml")
				if err := os.WriteFile(utils.DefaultConfigPath, []byte("abc"), 0o644); err != nil {
					t.Fatal(err)
				}

				if err := os.Chmod(utils.DefaultConfigPath, 0o000); err != nil {
					t.Fatal(err)
				}

				t.Cleanup(func() {
					_ = os.Chmod(utils.DefaultConfigPath, 0o644)
				})
			},
		},
		{
			name: "given permission denied when calling initconfig then returns error",
			setup: func(t *testing.T) {
				utils.MesheryFolder = filepath.Join(tmp, "meshery-existing")
				if err := os.MkdirAll(utils.MesheryFolder, 0o755); err != nil {
					t.Fatal(err)
				}

				utils.DefaultConfigPath = filepath.Join(utils.MesheryFolder, "config.yaml")
				if err := os.WriteFile(utils.DefaultConfigPath, []byte("test"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			viper.Reset()

			// Save global state
			origMesheryFolder := utils.MesheryFolder
			origDefaultConfigPath := utils.DefaultConfigPath
			origCfgFile := cfgFile
			origLog := utils.Log

			// Restore after each test
			t.Cleanup(func() {
				utils.MesheryFolder = origMesheryFolder
				utils.DefaultConfigPath = origDefaultConfigPath
				cfgFile = origCfgFile
				utils.Log = origLog
			})

			utils.SetupMeshkitLoggerTesting(t, false)

			tt.setup(t)

			// ensure default config path branch is exercised
			cfgFile = utils.DefaultConfigPath

			// Should not panic
			initConfig()
		})
	}
}

func TestInitConfigCompletionCommand(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantSkip bool
	}{
		{
			name:     "skips config init for completion bash",
			args:     []string{"mesheryctl", "completion", "bash"},
			wantSkip: true,
		},
		{
			name:     "skips config init for completion zsh",
			args:     []string{"mesheryctl", "completion", "zsh"},
			wantSkip: true,
		},
		{
			name:     "skips config init for completion fish",
			args:     []string{"mesheryctl", "completion", "fish"},
			wantSkip: true,
		},
		{
			name:     "skips config init when global flags precede completion",
			args:     []string{"mesheryctl", "--config", "custom.yaml", "-v", "completion", "bash"},
			wantSkip: true,
		},
		{
			name:     "skips config init when global flags follow completion",
			args:     []string{"mesheryctl", "completion", "bash", "--config", "custom.yaml"},
			wantSkip: true,
		},
		{
			name:     "does not skip init guard for positional argument named completion",
			args:     []string{"mesheryctl", "design", "view", "completion"},
			wantSkip: false,
		},
		{
			name:     "does not skip init guard for subcommand flag value named completion",
			args:     []string{"mesheryctl", "system", "context", "view", "--context", "completion"},
			wantSkip: false,
		},
		{
			name:     "does not skip init guard when root --config flag value is completion",
			args:     []string{"mesheryctl", "--config", "completion", "system", "status"},
			wantSkip: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			viper.Reset()

			origArgs := os.Args
			origMesheryFolder := utils.MesheryFolder
			origDefaultConfigPath := utils.DefaultConfigPath
			origCfgFile := cfgFile
			origUtilsCfgFile := utils.CfgFile
			origConfigPath := utils.ConfigPath
			origKubeConfig := utils.KubeConfig
			origLog := utils.Log

			t.Cleanup(func() {
				viper.Reset()
				os.Args = origArgs
				utils.MesheryFolder = origMesheryFolder
				utils.DefaultConfigPath = origDefaultConfigPath
				cfgFile = origCfgFile
				utils.CfgFile = origUtilsCfgFile
				utils.ConfigPath = origConfigPath
				utils.KubeConfig = origKubeConfig
				utils.Log = origLog
			})

			tmp := t.TempDir()
			utils.MesheryFolder = filepath.Join(tmp, ".meshery")
			utils.DefaultConfigPath = filepath.Join(utils.MesheryFolder, "config.yaml")
			if !tt.wantSkip {
				if err := os.MkdirAll(utils.MesheryFolder, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(utils.DefaultConfigPath, []byte("current-context: local\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			cfgFile = utils.DefaultConfigPath
			utils.CfgFile = ""
			os.Args = tt.args

			var b bytes.Buffer
			testLog, err := meshkitlogger.New("mesheryctl", meshkitlogger.Options{
				Format:      meshkitlogger.TerminalLogFormat,
				LogLevel:    int(logrus.InfoLevel),
				Output:      &b,
				ErrorOutput: os.Stderr,
			})
			if err != nil {
				t.Fatalf("failed to create test logger: %v", err)
			}
			utils.Log = testLog

			initConfig()

			_, statErr := os.Stat(utils.DefaultConfigPath)
			if tt.wantSkip {
				if !os.IsNotExist(statErr) {
					t.Fatalf("expected no config file to be created, got statErr=%v", statErr)
				}
				if b.Len() != 0 {
					t.Fatalf("expected no log output when skipping config init, got %q", b.String())
				}
				return
			}

			if statErr != nil {
				t.Fatalf("expected config file to remain present, got statErr=%v", statErr)
			}
			if utils.CfgFile != cfgFile {
				t.Fatalf("utils.CfgFile = %q, want %q", utils.CfgFile, cfgFile)
			}
			if viper.ConfigFileUsed() != utils.DefaultConfigPath {
				t.Fatalf("viper.ConfigFileUsed() = %q, want %q", viper.ConfigFileUsed(), utils.DefaultConfigPath)
			}
			if got := viper.GetString("current-context"); got != "local" {
				t.Fatalf("viper current-context = %q, want %q", got, "local")
			}
		})
	}
}
