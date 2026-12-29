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

package events

import (
	"errors"
	"fmt"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/cobra"
)

var (
	availableSubcommands = []*cobra.Command{listEventCmd, watchEventCmd}
	eventsApiPath        = "api/system/events"
)

var EventCmd = &cobra.Command{
	Use:   "event",
	Short: "View the events recorded by Meshery",
	Long: `View the events recorded by Meshery, the same ones the notification center of Meshery UI shows
Find more information at: https://docs.meshery.io/reference/mesheryctl/event`,
	Example: `
// List events, newest first
mesheryctl event list

// Stream events in real time
mesheryctl event watch
`,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return utils.ErrInvalidArgument(errors.New("no subcommand specified. Usage: mesheryctl event [subcommand]\nRun 'mesheryctl event --help' to see detailed help message"))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		return utils.ErrInvalidArgument(fmt.Errorf("'%s' is an invalid subcommand. Please provide required options from [%s]. Use 'mesheryctl event --help' to display usage guide", args[0], utils.SubcommandNames(availableSubcommands)))
	},
}

func init() {
	EventCmd.AddCommand(availableSubcommands...)
}
