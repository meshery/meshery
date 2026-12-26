package environments

import (
	"fmt"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/errors"
)

var (
	ErrCreateEnvironmentCode     = "mesheryctl-1195"
	ErrEnvironmentConnectionCode = "mesheryctl-1299"
	ErrUpdateEnvironmentCode     = "mesheryctl-1301"
)

// errCreateEnvironment keeps the status code and the message the server sent
// back (carried by cause), so the user can see why the environment was refused.
func errCreateEnvironment(name, orgId string, cause error) error {
	// MeshKit joins the parts of each list with "." and no space, so the
	// later parts start with a space and the cause goes into the first part.
	e := errors.New(ErrCreateEnvironmentCode, errors.Alert,
		[]string{fmt.Sprintf("Failed to create environment %s in organization %s", name, orgId)},
		[]string{"There was an error while creating the environment"},
		[]string{"Ensure Meshery server is running and reachable", " Check if the organization ID is correct"},
		[]string{"Start Meshery server and try again", " Provide a valid organization ID"},
	)
	if description := errors.GetLDescription(cause); description != "" {
		e.LongDescription[0] += ": " + description
	}
	return utils.WithServerAdvice(e, cause)
}

// errEnvironmentConnection keeps the message the server sent back (carried by
// cause), such as an unknown environment or connection. action reads like
// "assign connection to"; connectionID is empty for list.
func errEnvironmentConnection(action, environmentID, connectionID string, cause error) error {
	e := errors.New(ErrEnvironmentConnectionCode, errors.Alert,
		[]string{"Failed to " + action + " environment"},
		[]string{"Meshery Server could not " + action + " environment"},
		[]string{"Meshery Server refused the request, and its message shown above says why", " The environment or connection may not exist or may not be visible to you"},
		[]string{"Check the IDs with `mesheryctl environment list --orgId [orgId]` and `mesheryctl connection list`"},
	)
	// MeshKit joins the parts of each list with "." and no space, so the
	// details go into the first part.
	e.LongDescription[0] += " " + environmentID
	if connectionID != "" {
		e.LongDescription[0] += " (connection " + connectionID + ")"
	}
	// GetLDescription answers "None" for an error that is not a MeshKit one.
	if description := errors.GetLDescription(cause); description != "" && description != "None" {
		e.LongDescription[0] += ": " + description
	} else if cause != nil {
		e.LongDescription[0] += ": " + cause.Error()
	}
	return utils.WithServerAdvice(e, cause)
}

// errUpdateEnvironment keeps the status code and the message the server sent
// back (carried by cause), so the user can see why the update was refused.
func errUpdateEnvironment(environmentID string, cause error) error {
	e := errors.New(ErrUpdateEnvironmentCode, errors.Alert,
		[]string{"Failed to update environment"},
		[]string{"There was an error while updating the environment"},
		[]string{"Meshery Server refused or failed the update; its message is shown above", " The environment does not exist or is not visible to you"},
		[]string{"Act on the server's message and try again", " If the environment is missing, check its ID with `mesheryctl environment list --orgId [orgId]`"},
	)
	e.ShortDescription[0] += " " + environmentID
	if description := errors.GetLDescription(cause); description != "" {
		e.LongDescription[0] += ": " + description
	}
	return utils.WithServerAdvice(e, cause)
}
