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

package workspaces

import (
	"github.com/meshery/meshkit/errors"
)

var ErrWorkspaceEnvironmentCode = "mesheryctl-1300"

// errWorkspaceEnvironment keeps the message the server sent back (carried by
// cause), such as an unknown workspace or environment. action reads like
// "add environment to"; environmentID is empty for list.
func errWorkspaceEnvironment(action, workspaceID, environmentID string, cause error) error {
	e := errors.New(ErrWorkspaceEnvironmentCode, errors.Alert,
		[]string{"Failed to " + action + " workspace"},
		[]string{"Meshery Server could not " + action + " workspace"},
		[]string{"The workspace or environment does not exist or is not visible to you", " Meshery Server refused the request; its message is shown above"},
		[]string{"Check the IDs with `mesheryctl workspace list --orgId [orgId]` and `mesheryctl environment list --orgId [orgId]`", " Act on the server's message and try again"},
	)
	// MeshKit joins the parts of each list with "." and no space, so the
	// details go into the first part.
	e.LongDescription[0] += " " + workspaceID
	if environmentID != "" {
		e.LongDescription[0] += " (environment " + environmentID + ")"
	}
	// GetLDescription answers "None" for an error that is not a MeshKit one.
	if description := errors.GetLDescription(cause); description != "" && description != "None" {
		e.LongDescription[0] += ": " + description
	} else if cause != nil {
		e.LongDescription[0] += ": " + cause.Error()
	}
	return e
}
