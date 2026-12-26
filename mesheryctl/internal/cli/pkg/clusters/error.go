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

package clusters

import (
	"fmt"
	"strings"

	"github.com/meshery/meshkit/errors"
)

const (
	ErrConfirmClusterRemovalCode = "mesheryctl-1303"
	ErrNoConnectedClustersCode   = "mesheryctl-1304"
	ErrClusterSelectionCode      = "mesheryctl-1305"
)

func ErrConfirmClusterRemoval(err error) error {
	return errors.New(ErrConfirmClusterRemovalCode, errors.Alert,
		[]string{"Unable to read cluster removal confirmation. Pass --yes for non-interactive use"},
		[]string{err.Error()},
		[]string{"Interactive confirmation could not be read"},
		[]string{"Pass --yes for non-interactive use"})
}

func ErrNoConnectedClusters() error {
	return errors.New(ErrNoConnectedClustersCode, errors.Alert,
		[]string{"No Kubernetes cluster is connected, so there is nothing to act on"},
		[]string{"The command acts on the Kubernetes clusters connected to this Meshery Server, and none are connected"},
		[]string{"Meshery has no connected Kubernetes clusters"},
		[]string{"Connect a Kubernetes cluster using mesheryctl connection create --type <aks|eks|gke|minikube> or the Meshery UI and retry"})
}

func ErrClusterSelection(reason string, available []Target) error {
	return errors.New(ErrClusterSelectionCode, errors.Alert,
		[]string{"No Kubernetes cluster was selected to act on"},
		// MeshKit joins the parts of a list with "." and no space, so the
		// available clusters go into the same entry as the reason.
		[]string{reason + ". " + availableClusters(available)},
		[]string{"No cluster was named with --contexts, or a named cluster is not connected to this Meshery Server"},
		[]string{"Pass --contexts with one or more connection IDs from 'mesheryctl connection list --kind kubernetes', or 'all' for every connected cluster"})
}

func availableClusters(available []Target) string {
	if len(available) == 0 {
		return "No Kubernetes cluster is connected to this Meshery Server"
	}
	listed := make([]string, len(available))
	for i, target := range available {
		listed[i] = fmt.Sprintf("%s (%s) %s", target.Name, target.server(), target.ConnectionID)
	}
	return "Available clusters: " + strings.Join(listed, "; ")
}
