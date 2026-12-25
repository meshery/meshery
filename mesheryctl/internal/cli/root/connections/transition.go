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
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"text/tabwriter"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/schemas/models/v1beta3/connection"
	"github.com/spf13/cobra"
)

const connectionDefinitionApiPath = "api/registry/connections"

var transitionUsageMsg = "Usage: mesheryctl connection transition [connection-name|connection-id] [status]\nRun 'mesheryctl connection transition --help' to see detailed help message"

var transitionConnectionCmd = &cobra.Command{
	Use:   "transition [connection-name|connection-id] [status]",
	Short: "Show or change the status of a connection",
	Long: `Show the statuses a connection can move to from its current status, or move it to one of them.
The allowed moves come from the connection definition of the connection's kind, the same ones the Connections page offers.
Find more information at: https://docs.meshery.io/reference/mesheryctl/connection/transition`,
	Example: `
// Show the statuses a connection can move to
mesheryctl connection transition [connection-name|connection-id]

// Connect a registered connection
mesheryctl connection transition [connection-name|connection-id] connected

// Disconnect a connection
mesheryctl connection transition [connection-name|connection-id] disconnected
`,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
			return utils.ErrInvalidArgument(fmt.Errorf("[connection-name|connection-id] isn't specified\n\n%s", transitionUsageMsg))
		}
		if len(args) > 2 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", transitionUsageMsg))
		}
		if len(args) == 2 && strings.TrimSpace(args[1]) == "" {
			return utils.ErrInvalidArgument(fmt.Errorf("[status] is empty\n\n%s", transitionUsageMsg))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		nameOrID := strings.TrimSpace(args[0])

		var selected *connection.Connection
		var err error
		if isArgumentUUID(nameOrID) {
			selected, err = fetchConnectionByID(nameOrID)
		} else {
			selected, err = fetchConnectionByName(nameOrID)
		}
		if err != nil {
			return err
		}
		if selected == nil || selected.ID == uuid.Nil {
			return utils.ErrNotFound(fmt.Errorf("no connection found for the given name or ID: %s", nameOrID))
		}

		label := connectionLabel(selected)
		current := string(selected.Status)
		transitions, err := fetchConnectionTransitions(selected.Kind, current)
		if err != nil {
			return err
		}

		out := cmd.OutOrStdout()
		if len(args) == 1 {
			return printConnectionTransitions(out, label, selected.Kind, current, transitions)
		}

		target, ok := matchTransition(transitions, args[1])
		if !ok {
			return utils.ErrInvalidArgument(fmt.Errorf("a %s connection cannot move from %q to %q\n%s",
				selected.Kind, current, strings.TrimSpace(args[1]), allowedTransitionsText(transitions)))
		}

		body, err := json.Marshal(map[string]string{"status": target})
		if err != nil {
			return utils.ErrMarshal(err)
		}
		resp, err := api.Update(fmt.Sprintf("%s/%s", connectionApiPath, selected.ID.String()), bytes.NewReader(body), map[string]string{"Content-Type": "application/json"})
		if err != nil {
			return err
		}
		_ = resp.Body.Close()

		_, err = fmt.Fprintf(out, "Connection %s moved from %s to %s\n", label, current, target)
		return err
	},
}

// fetchConnectionTransitions returns the moves the definition of kind allows
// from status. The registry can hold several definitions of one kind (one per
// model version); like the Connections page, one definition is used per
// kind: the first that describes a state machine.
func fetchConnectionTransitions(kind, status string) ([]connection.ConnectionStateTransition, error) {
	query := url.Values{}
	query.Set("kind", kind)
	query.Set("pagesize", "all")
	page, err := api.Fetch[connection.ConnectionDefinitionPage](fmt.Sprintf("%s?%s", connectionDefinitionApiPath, query.Encode()))
	if err != nil {
		return nil, err
	}
	for _, definition := range page.ConnectionDefinitions {
		if definition == nil || len(definition.TransitionMap) == 0 {
			continue
		}
		return definition.TransitionMap[status], nil
	}
	return nil, utils.ErrNotFound(fmt.Errorf("no connection definition with status transitions is registered for kind %q", kind))
}

// matchTransition finds the requested status among the allowed moves, ignoring
// case and surrounding spaces, and returns it as the definition spells it.
func matchTransition(transitions []connection.ConnectionStateTransition, requested string) (string, bool) {
	requested = strings.TrimSpace(requested)
	for _, transition := range transitions {
		if strings.EqualFold(string(transition.NextState), requested) {
			return string(transition.NextState), true
		}
	}
	return "", false
}

func allowedTransitionsText(transitions []connection.ConnectionStateTransition) string {
	if len(transitions) == 0 {
		return "No moves are allowed from this status."
	}
	next := make([]string, 0, len(transitions))
	for _, transition := range transitions {
		next = append(next, string(transition.NextState))
	}
	return "Allowed: " + strings.Join(next, ", ")
}

func printConnectionTransitions(out io.Writer, label, kind, current string, transitions []connection.ConnectionStateTransition) error {
	if _, err := fmt.Fprintf(out, "Connection %s (%s) is %s\n", label, kind, current); err != nil {
		return err
	}
	if len(transitions) == 0 {
		_, err := fmt.Fprintf(out, "No moves are allowed from %s for a %s connection\n", current, kind)
		return err
	}
	// Written to the command's writer, not os.Stdout as utils.PrintToTable
	// does, so the output can be captured and piped.
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "NEXT STATUS\tDESCRIPTION")
	for _, transition := range transitions {
		description := "N/A"
		if transition.Description != nil && strings.TrimSpace(*transition.Description) != "" {
			description = strings.TrimSpace(*transition.Description)
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\n", transition.NextState, description)
	}
	return w.Flush()
}

// connectionLabel names a connection by its name, or by its ID when it has
// none (local provider connections can be unnamed).
func connectionLabel(c *connection.Connection) string {
	if name := strings.TrimSpace(c.Name); name != "" {
		return name
	}
	return c.ID.String()
}
