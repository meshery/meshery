package connections

import (
	"fmt"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/schemas/models/v1beta3/connection"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
)

type cmdConnectionFlags struct {
	Count bool `json:"count" validate:"boolean"`
}

var connectionFlags cmdConnectionFlags

const connectionApiPath = "api/integrations/connections"

var (
	availableSubcommands = []*cobra.Command{listConnectionsCmd, deleteConnectionCmd, viewConnectionCmd, createConnectionCmd}
)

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
`,
	Args: func(cmd *cobra.Command, args []string) error {
		if utils.IsValidCountUsage(connectionFlags.Count, args) {
			return nil
		}
		if len(args) == 0 {
			return utils.ErrInvalidArgument(errors.New("no subcommand provided for connection"))
		}
		err := utils.ErrInvalidArgument(fmt.Errorf("'%s' is an invalid subcommand. Use 'mesheryctl connection --help' to display usage", args[0]))
		return utils.LogCommandError(cmd, err)
	},
	RunE: func(_ *cobra.Command, _ []string) error {
		connectionsResponse, err := api.Fetch[connection.ConnectionPage](connectionApiPath)

		if err != nil {
			return err
		}

		utils.DisplayCount("connection", int64(connectionsResponse.TotalCount))

		return nil
	},
}

func init() {
	ConnectionsCmd.AddCommand(availableSubcommands...)
	ConnectionsCmd.Flags().BoolVarP(&connectionFlags.Count, "count", "c", false, "Display the count of total available connections")
}
