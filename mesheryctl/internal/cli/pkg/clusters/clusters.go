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

// Package clusters resolves the Kubernetes clusters a command acts on.
package clusters

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/schemas/models/v1beta3/connection"
	"github.com/spf13/cobra"
)

// Target is one Kubernetes cluster a command acts on.
type Target struct {
	ContextID    string
	ConnectionID string
	Name         string
	Server       string
}

const (
	connectionsPath  = "api/integrations/connections?kind=kubernetes&status=connected&pagesize=all"
	connectionsPage  = 100 // Meshery Server caps a page at 100 whatever pagesize asks for.
	contextsPath     = "api/system/kubernetes/contexts"
	contextsPageSize = 25
)

// AddFlag registers the --contexts flag on cmd.
func AddFlag(cmd *cobra.Command) {
	cmd.Flags().String("contexts", "", "Kubernetes clusters to target: comma-separated connection IDs (see 'mesheryctl connection list --kind kubernetes'), or 'all' for every cluster connected to this Meshery Server")
}

// Select resolves --contexts against the clusters connected to this Meshery
// Server, prints them, and returns them in the order the flag named them.
func Select(cmd *cobra.Command) ([]Target, error) {
	value, err := cmd.Flags().GetString("contexts")
	if err != nil {
		return nil, err
	}

	available, err := connected()
	if err != nil {
		return nil, err
	}
	if len(available) == 0 {
		return nil, ErrNoConnectedClusters()
	}

	targets, err := resolve(value, available)
	if err != nil {
		return nil, err
	}

	utils.Log.Info("Target clusters:")
	for _, target := range targets {
		utils.Log.Infof("  %s (%s)", target.Name, target.server())
	}
	return targets, nil
}

// ConfirmRemoval asks before a removal that reaches the given clusters.
func ConfirmRemoval(action string, targets []Target) (bool, error) {
	if utils.SilentFlag {
		return true, nil
	}

	names := make([]string, len(targets))
	for i, target := range targets {
		names[i] = fmt.Sprintf("%s (%s)", target.Name, target.server())
	}
	confirmed, err := utils.AskForConfirmation(fmt.Sprintf(
		"%s from %d Kubernetes cluster(s): %s. Are you sure you want to continue",
		action, len(targets), strings.Join(names, ", "),
	))
	if err != nil {
		return false, ErrConfirmClusterRemoval(err)
	}
	return confirmed, nil
}

// Query encodes targets as the repeated `contexts` parameters Meshery Server
// matches against its own Kubernetes context IDs.
func Query(targets []Target) string {
	query := url.Values{}
	for _, target := range targets {
		query.Add("contexts", target.ContextID)
	}
	return query.Encode()
}

func (t Target) server() string {
	if t.Server == "" {
		return "server URL unknown"
	}
	return t.Server
}

// connected lists the clusters this Meshery Server can act on.
//
// The connections API covers the whole account, including clusters of other
// Meshery Servers, and its metadata does not say which ID Meshery Server
// matches `contexts` against. The deprecated contexts endpoint is scoped to
// this server and returns that ID with the API server URL, but has no status
// filter, so only its connected entries are kept.
func connected() ([]Target, error) {
	contexts, err := serverContexts()
	if err != nil {
		return nil, err
	}

	var targets []Target
	requestPath := connectionsPath
	for page := 0; ; page++ {
		result, err := api.Fetch[connection.ConnectionPage](requestPath)
		if err != nil {
			return nil, err
		}
		for _, conn := range result.Connections {
			context, ok := contexts[conn.ID.String()]
			if !ok {
				continue
			}
			targets = append(targets, Target{
				ContextID:    context.ID,
				ConnectionID: conn.ID.String(),
				Name:         conn.Name,
				Server:       context.Server,
			})
		}
		if len(result.Connections) == 0 || (page+1)*connectionsPage >= result.TotalCount {
			break
		}
		requestPath = fmt.Sprintf("%s&page=%d", connectionsPath, page+1)
	}
	return targets, nil
}

// serverContexts indexes this server's Kubernetes contexts by connection ID.
func serverContexts() (map[string]*models.K8sContext, error) {
	byConnection := map[string]*models.K8sContext{}
	for page := 0; ; page++ {
		result, err := api.Fetch[models.MesheryK8sContextPage](
			fmt.Sprintf("%s?pagesize=%d&page=%d", contextsPath, contextsPageSize, page),
		)
		if err != nil {
			return nil, err
		}
		for _, context := range result.Contexts {
			if context != nil && context.ConnectionID != "" {
				byConnection[context.ConnectionID] = context
			}
		}
		if len(result.Contexts) == 0 || (page+1)*contextsPageSize >= result.TotalCount {
			break
		}
	}
	return byConnection, nil
}

// resolve turns the --contexts value into targets.
func resolve(value string, available []Target) ([]Target, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, ErrClusterSelection("--contexts is required", available)
	}

	values := strings.Split(value, ",")
	if len(values) > 1 {
		for _, named := range values {
			if strings.EqualFold(strings.TrimSpace(named), "all") {
				return nil, ErrClusterSelection("'all' cannot be combined with individual connection IDs", available)
			}
		}
	}

	named := make([]string, 0, len(values))
	for _, raw := range values {
		if entry := strings.TrimSpace(raw); entry != "" {
			named = append(named, entry)
		}
	}
	if len(named) == 1 && strings.EqualFold(named[0], "all") {
		named = named[:0]
		for _, target := range available {
			named = append(named, target.ConnectionID)
		}
	}
	if len(named) == 0 {
		return nil, ErrClusterSelection("--contexts is required", available)
	}

	var targets []Target
	seen := map[string]bool{}
	for _, entry := range named {
		target, ok := find(entry, available)
		if !ok {
			return nil, ErrClusterSelection(fmt.Sprintf("no connected Kubernetes cluster matches %q", entry), available)
		}
		if target.ContextID == "" {
			return nil, ErrClusterSelection(fmt.Sprintf("cluster %q has no Kubernetes context ID, so Meshery Server cannot target it", target.Name), available)
		}
		if seen[target.ContextID] {
			continue
		}
		seen[target.ContextID] = true
		targets = append(targets, target)
	}
	if len(targets) == 0 {
		return nil, ErrClusterSelection("--contexts is required", available)
	}
	return targets, nil
}

func find(named string, available []Target) (Target, bool) {
	for _, target := range available {
		if strings.EqualFold(named, target.ConnectionID) || strings.EqualFold(named, target.ContextID) {
			return target, true
		}
	}
	return Target{}, false
}
