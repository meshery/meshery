package root

import (
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/model"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/perf"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/registry"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/relationships"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/cobra"
)

// An unknown subcommand is an invalid argument, reported with its code and
// the docs link, without a blank line before the link.
func TestUnknownSubcommandIsInvalidArgument(t *testing.T) {
	tests := []struct {
		cmd  *cobra.Command
		arg  string
		want []string
	}{
		{model.ModelCmd, "foo", []string{"'foo' is an invalid subcommand", "See https://docs.meshery.io/reference/mesheryctl/model for usage details"}},
		{perf.PerfCmd, "foo", []string{"'foo' is an invalid command", "See https://docs.meshery.io/reference/mesheryctl/perf for usage details"}},
		{perf.PerfCmd, "aply", []string{"Did you mean this?\n\tapply", "See https://docs.meshery.io/reference/mesheryctl/perf for usage details"}},
		{registry.RegistryCmd, "foo", []string{"'foo' is an invalid command", "See https://docs.meshery.io/reference/mesheryctl/registry for usage details"}},
		{relationships.RelationshipCmd, "foo", []string{"'foo' is an invalid subcommand", "See https://docs.meshery.io/reference/mesheryctl/relationship for usage details"}},
	}
	for _, tt := range tests {
		t.Run(tt.cmd.Name()+" "+tt.arg, func(t *testing.T) {
			err := tt.cmd.RunE(tt.cmd, []string{tt.arg})
			if err == nil {
				t.Fatal("expected an error for an unknown subcommand")
			}
			if code := meshkiterrors.GetCode(err); code != utils.ErrInvalidArgumentCode {
				t.Errorf("got error code %q, want %q", code, utils.ErrInvalidArgumentCode)
			}
			msg := err.Error()
			for _, w := range tt.want {
				if !strings.Contains(msg, w) {
					t.Errorf("error %q does not contain %q", msg, w)
				}
			}
			if strings.Contains(msg, "\n\nSee ") {
				t.Errorf("error %q has a blank line before the docs link", msg)
			}
		})
	}
}
