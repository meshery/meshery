package environments

import (
	"fmt"

	"github.com/meshery/meshkit/errors"
)

var ErrCreateEnvironmentCode = "mesheryctl-1195"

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
	return e
}
