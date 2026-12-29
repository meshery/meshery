// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package connections

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/viewoutput"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/v1beta3/connection"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
)

type connectionViewFlags struct {
	outputFormat string
	save         bool
	diagnostics  bool
}

var connectionViewFlagsProvided connectionViewFlags

var viewConnectionCmd = &cobra.Command{
	Use:   "view",
	Short: "View a connection",
	Long: `View a connection by its ID or name.
Use --diagnostics to print a shareable JSON report for one Kubernetes connection.
With --save, a copy is written to ~/.meshery/connection-diagnostics-*.json.
Find more information at: https://docs.meshery.io/reference/mesheryctl/connection/view`,
	Example: `
// View details of a specific connection in default format (yaml)
mesheryctl connection view [connection-name|connection-id]

// View details of a specific connection in JSON format
mesheryctl connection view [connection-name|connection-id] --output-format json

// View details of a specific connection in json format and save it to a file
mesheryctl connection view [connection-name|connection-id] --output-format json --save

// Export a shareable diagnostics report for a Kubernetes connection
mesheryctl connection view [connection-name|connection-id] --diagnostics --output-format json --save
	`,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("%s\n%s", errNoArgMsg, viewUsageMsg))
		}

		if len(args) > 1 {
			return utils.ErrInvalidArgument(fmt.Errorf("%s\n%s", errMultiArgMsg, viewUsageMsg))
		}

		if args[0] == "" || (!connectionViewFlagsProvided.diagnostics && strings.TrimSpace(args[0]) == "") {
			return utils.ErrInvalidArgument(fmt.Errorf("%s\n%s", errNoArgMsg, viewUsageMsg))
		}

		if connectionViewFlagsProvided.diagnostics {
			if cmd.Flags().Changed("output-format") && strings.ToLower(connectionViewFlagsProvided.outputFormat) != "json" {
				return utils.ErrInvalidArgument(errors.New("diagnostics output format must be JSON"))
			}
			return nil
		}

		return display.ValidateOutputFormat(connectionViewFlagsProvided.outputFormat)
	},

	RunE: func(cmd *cobra.Command, args []string) error {
		if connectionViewFlagsProvided.diagnostics {
			return runConnectionDiagnostics(cmd, args[0], connectionViewFlagsProvided.save)
		}

		connectionNameOrID := strings.TrimSpace(args[0])

		var selectedConnection *connection.Connection

		if isArgumentUUID(connectionNameOrID) {
			fetchedConnection, err := fetchConnectionByID(connectionNameOrID)
			if err != nil {
				return err
			}
			selectedConnection = fetchedConnection
		} else {
			fetchedConnection, err := fetchConnectionByName(connectionNameOrID)
			if err != nil {
				return err
			}

			selectedConnection = fetchedConnection
		}

		if selectedConnection == nil || selectedConnection.ID == uuid.Nil {
			_, err := fmt.Fprintln(cmd.OutOrStdout(), "No connection(s) found for the given name or ID:", connectionNameOrID)
			return err
		}

		savePath := ""

		if connectionViewFlagsProvided.save {
			// Get the home directory of the user to save the output file.
			homeDir, err := os.UserHomeDir()
			if err != nil {
				return utils.ErrRetrieveHomeDir(
					errors.Wrap(err, "failed to determine user home directory"),
				)
			}

			fileName := formatConnectionSaveFileName(
				fmt.Sprintf("%v", selectedConnection.Name),
				selectedConnection.ID.String(),
				connectionViewFlagsProvided.outputFormat,
			)

			savePath = filepath.Join(homeDir, ".meshery", fileName)
		}

		return viewoutput.HandleViewOutput(
			connectionViewFlagsProvided.outputFormat,
			*selectedConnection,
			cmd.OutOrStdout(),
			savePath,
		)
	},
}

// formatConnectionSaveFileName includes the short ID so two different
// same-named connections save to different files instead of overwriting
// each other. Connections from local providers can exist without a name;
// then the full ID is used, and a zero ID falls back to "unknown".
func formatConnectionSaveFileName(name string, id string, outputFormat string) string {
	rawID := utils.SanitizeFileName(id)
	isZeroID := rawID == "" || rawID == "00000000-0000-0000-0000-000000000000"
	shortID := utils.TruncateID(rawID)
	if isZeroID {
		shortID = "unknown"
	}
	sanitizedName := utils.SanitizeFileName(name)
	if sanitizedName == "" {
		if isZeroID {
			return fmt.Sprintf("connection_unknown.%s", strings.ToLower(outputFormat))
		}
		return fmt.Sprintf("connection_%s.%s", rawID, strings.ToLower(outputFormat))
	}
	return fmt.Sprintf("connection_%s_%s.%s", sanitizedName, shortID, strings.ToLower(outputFormat))
}

var runSelectPrompt = utils.RunSelectPrompt

func filterNonNilConnections(connectionsList []*connection.Connection) []*connection.Connection {
	valid := make([]*connection.Connection, 0, len(connectionsList))
	for _, conn := range connectionsList {
		if conn != nil {
			valid = append(valid, conn)
		}
	}
	return valid
}

func selectConnectionPrompt(connectionsList []*connection.Connection) (*connection.Connection, error) {
	validConnections := filterNonNilConnections(connectionsList)
	if len(validConnections) == 0 {
		return nil, nil
	}

	connectionNames := make([]string, len(validConnections))

	for i, conn := range validConnections {
		connectionNames[i] = fmt.Sprintf("ID: %s, Name: %s, Type: %s", conn.ID.String(), conn.Name, conn.ConnectionType)
	}

	i, err := runSelectPrompt("Select connection", connectionNames)
	if err != nil {
		return nil, err
	}

	return validConnections[i], nil
}

func isArgumentUUID(arg string) bool {
	_, err := uuid.FromString(arg)
	return err == nil
}

func fetchConnectionByID(connectionID string) (*connection.Connection, error) {
	url := fmt.Sprintf("%s/%s", connectionApiPath, connectionID)
	fetchedConnection, err := api.Fetch[connection.Connection](url)
	if err != nil {
		if meshkiterrors.GetCode(err) == utils.ErrNotFoundCode {
			return nil, nil
		}
		return nil, err
	}
	return fetchedConnection, nil
}

func fetchConnectionByName(connectionName string) (*connection.Connection, error) {
	viewUrlValue := url.Values{}
	viewUrlValue.Add("search", connectionName)
	viewUrlValue.Add("pagesize", "all")

	urlPath := fmt.Sprintf("%s?%s", connectionApiPath, viewUrlValue.Encode())

	connectionsResponse, err := api.Fetch[connection.ConnectionPage](urlPath)
	if err != nil {
		return nil, err
	}

	if connectionsResponse == nil {
		return nil, nil
	}

	validConnections := filterNonNilConnections(connectionsResponse.Connections)
	switch len(validConnections) {
	case 0:
		return nil, nil
	case 1:
		return validConnections[0], nil
	default:
		return selectConnectionPrompt(validConnections)
	}
}

func DiagnosticsRequested() bool {
	return connectionViewFlagsProvided.diagnostics
}

func init() {
	viewConnectionCmd.Flags().BoolVar(&connectionViewFlagsProvided.diagnostics, "diagnostics", false, "Export a shareable JSON diagnostics report for one Kubernetes connection")
	viewConnectionCmd.Flags().StringVarP(&connectionViewFlagsProvided.outputFormat, "output-format", "o", "yaml", "(optional) format to display in [json|yaml]")
	viewConnectionCmd.Flags().BoolVarP(&connectionViewFlagsProvided.save, "save", "s", false, "(optional) save output as a JSON/YAML file")
}
