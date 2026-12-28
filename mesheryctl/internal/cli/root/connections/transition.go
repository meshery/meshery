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
			selected, err = fetchConnectionByExactName(nameOrID)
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
				selected.Kind, current, args[1], allowedTransitionsText(transitions)))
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

// fetchConnectionByExactName finds a connection by its exact name. The server's
// search is a substring match, and a write must not land on a connection the
// user did not name.
func fetchConnectionByExactName(name string) (*connection.Connection, error) {
	query := url.Values{"search": {name}, "pagesize": {"all"}}
	page, err := api.Fetch[connection.ConnectionPage](fmt.Sprintf("%s?%s", connectionApiPath, query.Encode()))
	if err != nil || page == nil {
		return nil, err
	}
	var exact []*connection.Connection
	for _, c := range filterNonNilConnections(page.Connections) {
		if c.Name == name {
			exact = append(exact, c)
		}
	}
	switch len(exact) {
	case 0:
		return nil, nil
	case 1:
		return exact[0], nil
	default:
		return selectConnectionPrompt(exact)
	}
}

// fetchConnectionTransitions returns the moves allowed from status. The registry
// keeps a copy of a definition per boot, so the newest copy with a transitionMap
// wins, as it does when the server seeds connections.
func fetchConnectionTransitions(kind, status string) ([]connection.ConnectionStateTransition, error) {
	query := url.Values{"kind": {kind}, "pagesize": {"all"}}
	page, err := api.Fetch[connection.ConnectionDefinitionPage](fmt.Sprintf("%s?%s", connectionDefinitionApiPath, query.Encode()))
	if err != nil {
		return nil, err
	}
	var newest *connection.ConnectionDefinition
	for _, definition := range page.ConnectionDefinitions {
		if definition == nil || len(definition.TransitionMap) == 0 {
			continue
		}
		if newest == nil || definition.CreatedAt.After(newest.CreatedAt) {
			newest = definition
		}
	}
	if newest == nil {
		return nil, utils.ErrNotFound(fmt.Errorf("no connection definition with status transitions is registered for kind %q", kind))
	}
	return newest.TransitionMap[status], nil
}

// matchTransition finds requested among the moves, spelled as the definition spells it.
func matchTransition(transitions []connection.ConnectionStateTransition, requested string) (string, bool) {
	for _, transition := range transitions {
		if string(transition.NextState) == requested {
			return requested, true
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
	// The command's writer, unlike utils.PrintToTable's os.Stdout.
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

// connectionLabel is the name, or the ID of an unnamed (local provider) connection.
func connectionLabel(c *connection.Connection) string {
	if name := strings.TrimSpace(c.Name); name != "" {
		return name
	}
	return c.ID.String()
}
