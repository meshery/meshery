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
	"encoding/json"
	"strings"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/errors"
)

var ErrWorkspaceEnvironmentCode = "mesheryctl-1300"

// errWorkspaceEnvironment keeps the message the server sent back (carried by
// cause), such as an unknown workspace or environment. action reads like
// "add environment to"; environmentID is empty for list.
func errWorkspaceEnvironment(action, workspaceID, environmentID string, cause error) error {
	// The error reference is generated from the literals below, so the action
	// and the IDs replace them afterwards.
	e := errors.New(ErrWorkspaceEnvironmentCode, errors.Alert,
		[]string{"Failed to list or change the environments of a workspace"},
		[]string{"Meshery Server refused to list, add or remove an environment of a workspace"},
		[]string{"The workspace or environment does not exist or is not visible to you", " Meshery Server refused the request; its message is shown above"},
		[]string{"Check the IDs with `mesheryctl workspace list --orgId [orgId]` and `mesheryctl environment list --orgId [orgId]`", " Act on the server's message and try again"},
	)
	e.ShortDescription = []string{"Failed to " + action + " workspace"}

	description := "Meshery Server could not " + action + " workspace " + workspaceID
	if environmentID != "" {
		description += " (environment " + environmentID + ")"
	}
	// GetLDescription answers "None" for an error that is not a MeshKit one.
	if message := errors.GetLDescription(cause); message != "" && message != "None" {
		description += ": " + serverMessage(message)
	} else if cause != nil {
		description += ": " + serverMessage(cause.Error())
	}
	e.LongDescription = []string{description}
	return e
}

var ErrWorkspaceDesignCode = "mesheryctl-1305"

// errWorkspaceDesign keeps the message the server sent back (carried by
// cause), such as an unknown workspace or design. action reads like
// "add design to"; designID is empty for list.
func errWorkspaceDesign(action, workspaceID, designID string, cause error) error {
	// The error reference is generated from the literals below, so the action
	// and the IDs replace them afterwards.
	e := errors.New(ErrWorkspaceDesignCode, errors.Alert,
		[]string{"Failed to list or change the designs of a workspace"},
		[]string{"Meshery Server refused to list, add or remove a design of a workspace"},
		[]string{"The workspace or design does not exist or is not visible to you", " Meshery Server refused the request; its message is shown above"},
		[]string{"Check the IDs with `mesheryctl workspace list --orgId [orgId]` and `mesheryctl design list`", " Act on the server's message and try again"},
	)
	e.ShortDescription = []string{"Failed to " + action + " workspace"}

	description := "Meshery Server could not " + action + " workspace " + workspaceID
	if designID != "" {
		description += " (design " + designID + ")"
	}
	// GetLDescription answers "None" for an error that is not a MeshKit one.
	if message := errors.GetLDescription(cause); message != "" && message != "None" {
		description += ": " + serverMessage(message)
	} else if cause != nil {
		description += ": " + serverMessage(cause.Error())
	}
	e.LongDescription = []string{description}
	return utils.WithServerAdvice(e, cause)
}

var ErrWorkspaceTeamCode = "mesheryctl-1306"

// errWorkspaceTeam keeps the message the server sent back (carried by
// cause), such as an unknown workspace or team. action reads like
// "add team to"; teamID is empty for list.
func errWorkspaceTeam(action, workspaceID, teamID string, cause error) error {
	// The error reference is generated from the literals below, so the action
	// and the IDs replace them afterwards.
	e := errors.New(ErrWorkspaceTeamCode, errors.Alert,
		[]string{"Failed to list or change the teams of a workspace"},
		[]string{"Meshery Server refused to list, add or remove a team of a workspace"},
		[]string{"The workspace or team does not exist or is not visible to you", " Meshery Server refused the request; its message is shown above"},
		[]string{"Check the workspace ID with `mesheryctl workspace list --orgId [orgId]` and the team ID with your Remote Provider, which manages teams", " Act on the server's message and try again"},
	)
	e.ShortDescription = []string{"Failed to " + action + " workspace"}

	description := "Meshery Server could not " + action + " workspace " + workspaceID
	if teamID != "" {
		description += " (team " + teamID + ")"
	}
	// GetLDescription answers "None" for an error that is not a MeshKit one.
	if message := errors.GetLDescription(cause); message != "" && message != "None" {
		description += ": " + serverMessage(message)
	} else if cause != nil {
		description += ": " + serverMessage(cause.Error())
	}
	e.LongDescription = []string{description}
	return utils.WithServerAdvice(e, cause)
}

// serverMessage replaces the JSON error body at the end of a request error's
// text with the message inside it. Meshery Server answers a refused request
// with {"error": ..., "longDescription": [...]}. Any other text is kept as is.
func serverMessage(text string) string {
	start := strings.Index(text, "{")
	if start < 0 {
		return text
	}
	var body struct {
		Error           string   `json:"error"`
		LongDescription []string `json:"longDescription"`
	}
	if err := json.Unmarshal([]byte(text[start:]), &body); err != nil {
		return text
	}
	if len(body.LongDescription) > 0 {
		return text[:start] + strings.Join(body.LongDescription, " ")
	}
	if body.Error != "" {
		return text[:start] + body.Error
	}
	return text
}
