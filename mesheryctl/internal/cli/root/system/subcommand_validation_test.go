package system

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSystemChildSubcommandValidation(t *testing.T) {
	setupContextTestEnv(t)
	t.Cleanup(BreakupFunc)

	tests := []struct {
		name        string
		args        []string
		wantContain string
		wantOptions string
	}{
		{
			name:        "channel rejects top-level system subcommand",
			args:        []string{"channel", "reset"},
			wantContain: "'reset' is an invalid subcommand",
			wantOptions: "set, switch, view",
		},
		{
			name:        "config rejects top-level system subcommand",
			args:        []string{"config", "start"},
			wantContain: `invalid command: "start".`,
		},
		{
			name:        "context rejects top-level system subcommand",
			args:        []string{"context", "start"},
			wantContain: "'start' is an invalid command",
			wantOptions: "create, delete, list, switch, view",
		},
		{
			name:        "provider rejects top-level system subcommand",
			args:        []string{"provider", "start"},
			wantContain: "'start' is an invalid subcommand",
			wantOptions: "list, reset, set, switch, view",
		},
		{
			name:        "token rejects top-level system subcommand",
			args:        []string{"token", "status"},
			wantContain: `invalid command: "status"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := setupSystemOutCmdTest(t)
			SystemCmd.SetErr(buf)
			t.Cleanup(func() {
				SystemCmd.SetOut(nil)
				SystemCmd.SetErr(nil)
				buf.Reset()
			})

			SystemCmd.SetArgs(tt.args)
			err := SystemCmd.Execute()
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantContain)
			if tt.wantOptions != "" {
				assert.Contains(t, err.Error(), tt.wantOptions)
			}
		})
	}
}
