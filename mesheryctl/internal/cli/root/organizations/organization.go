package organizations

import (
	"errors"
	"fmt"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/spf13/cobra"
)

var (
	availableSubcommands = []*cobra.Command{listOrgCmd}
	organizationsApiPath = "api/identity/orgs"
	count                bool
	fetchOrganizations   = api.Fetch[models.OrganizationsPage]
)

var OrgCmd = &cobra.Command{

	Use:   "organization",
	Short: "Interact with registered organizations",
	Long: `Interact with registered organizations to display detailed information
Find more information at: https://docs.meshery.io/reference/mesheryctl/organization`,
	Example: `
// Number of registered orgs
mesheryctl organization --count

// List registered orgs
mesheryctl organization list
	`,
	Args: func(cmd *cobra.Command, args []string) error {
		count, _ = cmd.Flags().GetBool("count")
		if len(args) == 0 && !count {
			if err := cmd.Usage(); err != nil {
				return err
			}
			return utils.ErrInvalidArgument(errors.New("please provide a subcommand with the command"))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		if count {
			orgs, err := fetchOrganizations(fmt.Sprintf("%s?pagesize=all", organizationsApiPath))
			if err != nil {
				return err
			}
			if orgs == nil {
				return utils.ErrInvalidAPIResponse(fmt.Errorf("expected an organizations page object, got nil (%s)", utils.ErrInvalidAPIResponseCode))
			}
			utils.DisplayCount("organizations", int64(orgs.TotalCount))
			return nil
		}

		if ok := utils.IsValidSubcommand(availableSubcommands, args[0]); !ok {
			return utils.ErrInvalidArgument(fmt.Errorf("'%s' is an invalid command. Use 'mesheryctl organization --help' to display usage guide", args[0]))
		}

		return nil
	},
}

func init() {
	OrgCmd.Flags().BoolP("count", "", false, "total number of registered organizations")
	OrgCmd.AddCommand(availableSubcommands...)

}
