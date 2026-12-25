package connections

import (
	"fmt"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/schemas/models/v1beta3/connection"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

const connectionApiPath = "api/integrations/connections"

var availableSubcommands = []*cobra.Command{listConnectionsCmd, deleteConnectionCmd, viewConnectionCmd, createConnectionCmd, transitionConnectionCmd}

var ConnectionsCmd = &cobra.Command{
	Use:   "connection",
	Short: "Manage Meshery connections",
	Long: `View and manage your Meshery connections.
Find more information at: https://docs.meshery.io/reference/mesheryctl/connection`,
	Example: `
// Display total count of all available connections
mesheryctl connection --count

// Create a new Kubernetes connection using a specific type
mesheryctl connection create --type aks
mesheryctl connection create --type eks
mesheryctl connection create --type gke
mesheryctl connection create --type minikube

// List all the connections
mesheryctl connection list
mesheryctl connection list --count

// View details of a specific connection
mesheryctl connection view [connection-name|connection-id]

// Delete a connection
mesheryctl connection delete [connection_id]

// Show the statuses a connection can move to, then move it
mesheryctl connection transition [connection-name|connection-id]
mesheryctl connection transition [connection-name|connection-id] connected
`,
	Args: func(cmd *cobra.Command, args []string) error {
		countFlag, _ := cmd.Flags().GetBool("count")
		if len(args) == 0 && !countFlag {
			return utils.ErrInvalidArgument(errors.New("no subcommand provided for connection"))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		countFlag, _ := cmd.Flags().GetBool("count")
		if countFlag {
			connectionsResponse, err := api.Fetch[*connection.ConnectionPage](connectionApiPath)

			if err != nil {
				return err
			}

			if connectionsResponse == nil || *connectionsResponse == nil {
				return utils.ErrInvalidAPIResponse(fmt.Errorf("expected a connections page object, got nil (%s)", utils.ErrInvalidAPIResponseCode))
			}

			utils.DisplayCount("connection", int64((*connectionsResponse).TotalCount))

			return nil
		}

		if ok := utils.IsValidSubcommand(availableSubcommands, args[0]); !ok {
			return utils.ErrInvalidArgument(fmt.Errorf("'%s' is an invalid subcommand. Use 'mesheryctl connection --help' to display usage", args[0]))
		}
		_, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return utils.ErrLoadConfig(err)
		}
		err = cmd.Usage()
		if err != nil {
			return err
		}
		return nil
	},
}

func init() {
	ConnectionsCmd.AddCommand(availableSubcommands...)
	ConnectionsCmd.Flags().BoolP("count", "c", false, "Display the count of total available connections")
}
