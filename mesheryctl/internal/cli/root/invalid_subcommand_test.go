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
// without a blank line before the docs link.
func TestUnknownSubcommandIsInvalidArgument(t *testing.T) {
	for _, cmd := range []*cobra.Command{model.ModelCmd, perf.PerfCmd, registry.RegistryCmd, relationships.RelationshipCmd} {
		t.Run(cmd.Name(), func(t *testing.T) {
			err := cmd.RunE(cmd, []string{"foo"})
			if err == nil {
				t.Fatal("expected an error for an unknown subcommand")
			}
			if code := meshkiterrors.GetCode(err); code != utils.ErrInvalidArgumentCode {
				t.Errorf("got error code %q, want %q", code, utils.ErrInvalidArgumentCode)
			}
			if strings.Contains(err.Error(), "\n\nSee ") {
				t.Errorf("error %q has a blank line before the docs link", err.Error())
			}
		})
	}
}
