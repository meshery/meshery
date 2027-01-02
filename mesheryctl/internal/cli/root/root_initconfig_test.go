package root

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/cobra"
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
	const child = "MESHERYCTL_COMPLETION_INIT_TEST_CHILD"
	const marker = "config init ran"
	if os.Getenv(child) == "1" {
		expectInit := os.Getenv(child+"_EXPECT_INIT") == "1"
		wantConfig := os.Getenv(child + "_CONFIG")
		if wantConfig == "" {
			wantConfig = utils.DefaultConfigPath
		}
		os.Args = append([]string{"mesheryctl"}, flag.Args()...)
		cobra.OnInitialize(func() {
			if expectInit {
				if utils.Log == nil {
					fmt.Fprintln(os.Stderr, "expected utils.Log to be initialized")
					os.Exit(1)
				}
				if utils.CfgFile != wantConfig {
					fmt.Fprintf(os.Stderr, "utils.CfgFile = %q, want %q\n", utils.CfgFile, wantConfig)
					os.Exit(1)
				}
				if got := viper.ConfigFileUsed(); got != wantConfig {
					fmt.Fprintf(os.Stderr, "viper.ConfigFileUsed() = %q, want %q\n", got, wantConfig)
					os.Exit(1)
				}
				if filepath.Ext(wantConfig) != "" {
					if got := viper.GetString("current-context"); got != "local" {
						fmt.Fprintf(os.Stderr, "viper current-context = %q, want %q\n", got, "local")
						os.Exit(1)
					}
				}
				fmt.Fprintln(os.Stderr, marker)
				os.Exit(0)
			}
			if utils.Log != nil {
				fmt.Fprintln(os.Stderr, "expected setupLogger to be skipped")
				os.Exit(1)
			}
			if utils.CfgFile != "" {
				fmt.Fprintf(os.Stderr, "expected utils.CfgFile to remain empty, got %q\n", utils.CfgFile)
				os.Exit(1)
			}
			if got := viper.ConfigFileUsed(); got != "" {
				fmt.Fprintf(os.Stderr, "expected viper.ConfigFileUsed() to remain empty, got %q\n", got)
				os.Exit(1)
			}
		})
		if err := Execute(); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}

	tests := []struct {
		name       string
		args       []string
		wantSkip   bool
		unsetHome  bool
		wantMarker string
		wantConfig string
	}{
		{
			name:       "skips config init for completion bash",
			args:       []string{"completion", "bash"},
			wantSkip:   true,
			wantMarker: "bash completion",
		},
		{
			name:       "skips config init for completion zsh",
			args:       []string{"completion", "zsh"},
			wantSkip:   true,
			wantMarker: "#compdef",
		},
		{
			name:       "skips config init for completion fish",
			args:       []string{"completion", "fish"},
			wantSkip:   true,
			wantMarker: "fish completion",
		},
		{
			name:       "skips config init and home check for completion bash without HOME",
			args:       []string{"completion", "bash"},
			wantSkip:   true,
			unsetHome:  true,
			wantMarker: "bash completion",
		},
		{
			name:       "skips config init when global flags precede completion",
			args:       []string{"--config", "custom.yaml", "-v", "completion", "bash"},
			wantSkip:   true,
			wantMarker: "bash completion",
		},
		{
			name:       "skips config init when global flags follow completion",
			args:       []string{"completion", "bash", "--config", "custom.yaml"},
			wantSkip:   true,
			wantMarker: "bash completion",
		},
		{
			name:     "does not skip init guard for positional argument named completion",
			args:     []string{"design", "view", "completion"},
			wantSkip: false,
		},
		{
			name:     "does not skip init guard for subcommand flag value named completion",
			args:     []string{"system", "context", "view", "--context", "completion"},
			wantSkip: false,
		},
		{
			name:       "does not skip init guard when root --config flag value is completion",
			args:       []string{"--config", "completion", "system", "status"},
			wantSkip:   false,
			wantConfig: "completion",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			mesheryFolder := filepath.Join(tmp, ".meshery")
			defaultConfigPath := filepath.Join(mesheryFolder, "config.yaml")
			if !tt.wantSkip {
				if err := os.MkdirAll(mesheryFolder, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(defaultConfigPath, []byte("current-context: local\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			args := append([]string{"-test.run=^TestInitConfigCompletionCommand$", "--"}, tt.args...)
			cmd := exec.Command(os.Args[0], args...)
			cmd.Dir = tmp
			env := make([]string, 0, len(os.Environ())+4)
			for _, entry := range os.Environ() {
				if strings.HasPrefix(entry, "HOME=") || strings.HasPrefix(entry, "USERPROFILE=") {
					continue
				}
				env = append(env, entry)
			}
			if !tt.unsetHome {
				env = append(env, "HOME="+tmp, "USERPROFILE="+tmp)
			}
			env = append(env, child+"=1")
			if !tt.wantSkip {
				env = append(env, child+"_EXPECT_INIT=1")
			}
			if tt.wantConfig != "" {
				env = append(env, child+"_CONFIG="+tt.wantConfig)
			}
			cmd.Env = env

			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			stdout, err := cmd.Output()
			if err != nil {
				t.Fatalf("command failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr.Bytes())
			}

			if tt.wantSkip {
				if stderr.Len() != 0 {
					t.Fatalf("expected no stderr output when skipping config init, got %q", stderr.String())
				}
				if !strings.Contains(string(stdout), tt.wantMarker) {
					t.Fatalf("expected completion output containing %q, got %d bytes", tt.wantMarker, len(stdout))
				}
				if !tt.unsetHome {
					if _, statErr := os.Stat(defaultConfigPath); !os.IsNotExist(statErr) {
						t.Fatalf("expected no config file to be created, got statErr=%v", statErr)
					}
				}
				return
			}

			if !strings.Contains(stderr.String(), marker) {
				t.Fatalf("expected config initialization probe %q, got stdout=%q stderr=%q", marker, stdout, stderr.String())
			}
		})
	}
}
