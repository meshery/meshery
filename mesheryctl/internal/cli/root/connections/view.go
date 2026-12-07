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
}

var connectionViewFlagsProvided connectionViewFlags

var viewConnectionCmd = &cobra.Command{
	Use:   "view",
	Short: "View a connection",
	Long: `View a connection by its ID or name.
Find more information at: https://docs.meshery.io/reference/mesheryctl/connection/view`,
	Example: `
// View details of a specific connection in default format (yaml)
mesheryctl connection view [connection-name|connection-id]

// View details of a specific connection in JSON format
mesheryctl connection view [connection-name|connection-id] --output-format json

// View details of a specific connection in json format and save it to a file
mesheryctl connection view [connection-name|connection-id] --output-format json --save
	`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
			return utils.ErrInvalidArgument(fmt.Errorf("%s\n%s", errNoArgMsg, viewUsageMsg))
		}

		if len(args) > 1 {
			return utils.ErrInvalidArgument(fmt.Errorf("%s\n%s", errMultiArgMsg, viewUsageMsg))
		}

		if strings.TrimSpace(args[0]) == "" {
			return utils.ErrInvalidArgument(fmt.Errorf("%s\n%s", errNoArgMsg, viewUsageMsg))
		}

		return display.ValidateOutputFormat(connectionViewFlagsProvided.outputFormat)
	},

	RunE: func(cmd *cobra.Command, args []string) error {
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

			// Connections from local providers can exist without a name.
			connectionString := func(c connection.Connection) string {
				name := utils.SanitizeFileName(fmt.Sprintf("%v", c.Name))
				if name == "" {
					name = utils.SanitizeFileName(c.ID.String())
				}
				if name == "" {
					name = "unknown"
				}
				return name
			}(*selectedConnection)

			fileName := fmt.Sprintf(
				"connection_%s.%s",
				connectionString,
				strings.ToLower(connectionViewFlagsProvided.outputFormat),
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

	if !utils.IsInteractiveTerminal() {
		return nil, display.ErrAmbiguousSelection(int64(len(validConnections)))
	}

	connectionNames := make([]string, len(validConnections))

	for i, conn := range validConnections {
		connectionNames[i] = fmt.Sprintf("ID: %s, Name: %s, Type: %s", conn.ID.String(), conn.Name, conn.ConnectionType)
	}

	i, err := runSelectPrompt("Select connection", connectionNames)
	if err != nil {
		return nil, err
	}
	if i < 0 || i >= len(validConnections) {
		return nil, utils.ErrInvalidArgument(fmt.Errorf("selected connection index %d out of range [0, %d)", i, len(validConnections)))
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
	var exactMatches []*connection.Connection
	if connectionName != "" {
		for _, conn := range validConnections {
			if conn.Name == connectionName {
				exactMatches = append(exactMatches, conn)
			}
		}
	}

	candidates := validConnections
	if len(exactMatches) > 0 {
		candidates = exactMatches
	}

	switch len(candidates) {
	case 0:
		return nil, nil
	case 1:
		return candidates[0], nil
	default:
		return selectConnectionPrompt(candidates)
	}
}

func init() {
	viewConnectionCmd.Flags().StringVarP(&connectionViewFlagsProvided.outputFormat, "output-format", "o", "yaml", "(optional) format to display in [json|yaml]")
	viewConnectionCmd.Flags().BoolVarP(&connectionViewFlagsProvided.save, "save", "s", false, "(optional) save output as a JSON/YAML file")
}
