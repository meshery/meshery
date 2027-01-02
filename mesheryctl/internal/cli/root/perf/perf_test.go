package perf

import (
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

func TestPerfCmd(t *testing.T) {
	utils.SetupContextEnv(t)

	tests := []struct {
		Name        string
		Args        []string
		ExpectError string
		ExpectHelp  bool
	}{
		{"No arguments displays help", []string{}, "", true},
		{"Invalid command", []string{"invalid"}, `unknown command "invalid" for "perf"`, false},
		{"Empty command argument", []string{""}, "'' is an invalid command for 'perf'", false},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			defer func() {
				PerfCmd.SetArgs(nil)
				PerfCmd.SetOut(nil)
				PerfCmd.SetErr(nil)
				utils.ResetCommandFlags(PerfCmd, t)
			}()

			var out strings.Builder
			PerfCmd.SetOut(&out)
			PerfCmd.SetErr(&out)
			PerfCmd.SetArgs(tt.Args)
			err := PerfCmd.Execute()

			if tt.ExpectError != "" {
				if err == nil {
					t.Fatalf("expected an error for args %v, got nil", tt.Args)
				}
				if !strings.Contains(err.Error(), tt.ExpectError) {
					t.Fatalf("expected error containing %q for args %v, got %v", tt.ExpectError, tt.Args, err)
				}
				return
			}

			if err != nil {
				t.Fatalf("expected no error for args %v, got %v", tt.Args, err)
			}

			if tt.ExpectHelp {
				help := out.String()
				for _, want := range []string{"Usage:", "perf [flags]", "Load generation and performance characterization"} {
					if !strings.Contains(help, want) {
						t.Fatalf("expected help output to contain %q, got:\n%s", want, help)
					}
				}
			}
		})
	}
}
