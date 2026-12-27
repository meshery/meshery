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
		ExpectError bool
	}{
		{"No arguments displays help", []string{}, false},
		{"Invalid command", []string{"invalid"}, true},
		{"Empty command argument", []string{""}, true},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			defer utils.ResetCommandFlags(PerfCmd, t)

			PerfCmd.SetArgs(tt.Args)
			err := PerfCmd.Execute()

			if tt.ExpectError {
				if err == nil {
					t.Fatalf("expected an error for args %v, got nil", tt.Args)
				}
				if !strings.Contains(err.Error(), "invalid") {
					t.Fatalf("expected an invalid-command error for args %v, got %v", tt.Args, err)
				}
				return
			}

			if err != nil {
				t.Fatalf("expected no error for args %v, got %v", tt.Args, err)
			}
		})
	}
}
