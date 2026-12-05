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
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/schemas/models/v1beta1/system"
	"github.com/meshery/schemas/models/v1beta3/connection"
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
)

const controllersAPI = "api/system/controllers/"

type connectionDiagnosticsReport struct {
	Components  map[string]diagnosticComponent `json:"components"`
	Diagnostics []reportDiagnostic             `json:"diagnostics"`
}

type diagnosticComponent struct {
	Status  string `json:"status,omitempty"`
	Version string `json:"version,omitempty"`
}

type reportDiagnostic struct {
	Code     string `json:"code"`
	NextStep string `json:"nextStep"`
}

var diagnosticNextSteps = map[string]string{
	"connection_inactive":    "Reconnect the Kubernetes connection and check controller status again.",
	"operator_deploy_failed": "Check that Meshery can access the cluster and deploy the Operator, then reconnect.",
	"operator_not_deployed":  "Check the connection's MeshSync mode and deploy the Operator if required.",
	"broker_unreachable":     "Check that the Broker is running and reachable from Meshery Server.",
	"broker_networking":      "Review the Broker transport in the connection details.",
}

// Accept release versions and conventional pre-release tags. Build metadata
// and arbitrary suffixes can carry deployment-specific information.
var diagnosticVersion = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-(alpha|beta|rc)(\.(0|[1-9][0-9]*))?)?$`)

func newDiagnosticComponent(status, version string) diagnosticComponent {
	component := diagnosticComponent{}
	switch normalized := strings.ToUpper(strings.TrimSpace(status)); normalized {
	case "DEPLOYED", "DEPLOYING", "UNDEPLOYED", "ENABLED", "RUNNING", "CONNECTED":
		component.Status = normalized
	case "NOT DEPLOYED", "NOTDEPLOYED":
		component.Status = "NOTDEPLOYED"
	default:
		// MeshSync and Broker can return "Connected <endpoint>".
		if strings.HasPrefix(normalized, "CONNECTED ") {
			component.Status = "CONNECTED"
		}
	}
	if diagnosticVersion.MatchString(version) {
		component.Version = version
	}
	return component
}

func collectConnectionDiagnostics(id uuid.UUID) (connectionDiagnosticsReport, error) {
	report := connectionDiagnosticsReport{
		Components:  make(map[string]diagnosticComponent),
		Diagnostics: make([]reportDiagnostic, 0),
	}
	query := "?" + url.Values{"connectionId": {id.String()}}.Encode()

	operator, err := api.Fetch[system.ControllerStatus](controllersAPI + "operator/status" + query)
	if err != nil {
		return report, utils.ErrFailRequest(fmt.Errorf("could not read Operator status from Meshery Server"))
	}
	if component := newDiagnosticComponent(string(operator.Status), operator.Version); component != (diagnosticComponent{}) {
		report.Components["operator"] = component
	}

	for _, controller := range []struct{ route, key string }{{"meshsync", "meshSync"}, {"broker", "broker"}} {
		info, err := api.Fetch[system.ControllerInfo](controllersAPI + controller.route + "/status" + query)
		if err != nil {
			return report, utils.ErrFailRequest(fmt.Errorf("could not read %s status from Meshery Server", controller.key))
		}
		if component := newDiagnosticComponent(info.Status, info.Version); component != (diagnosticComponent{}) {
			report.Components[controller.key] = component
		}
	}

	diagnostics, err := api.Fetch[system.ConnectionDiagnostics](controllersAPI + "diagnostics" + query)
	if err != nil {
		return report, utils.ErrFailRequest(fmt.Errorf("could not read connection diagnostics from Meshery Server"))
	}
	for _, diagnostic := range diagnostics.Diagnostics {
		if nextStep, ok := diagnosticNextSteps[diagnostic.Code]; ok {
			report.Diagnostics = append(report.Diagnostics, reportDiagnostic{Code: diagnostic.Code, NextStep: nextStep})
		}
	}
	return report, nil
}

func resolveDiagnosticConnection(target string) (uuid.UUID, error) {
	noMatch := utils.ErrInvalidArgument(errors.New("no matching Kubernetes connection found"))
	lookupFailed := utils.ErrFailRequest(errors.New("could not look up the Kubernetes connection"))

	if id, err := uuid.FromString(target); err == nil && id != uuid.Nil {
		conn, err := fetchConnectionByID(id.String())
		if err != nil {
			return uuid.Nil, lookupFailed
		}
		if conn != nil {
			if conn.ID != id {
				return uuid.Nil, lookupFailed
			}
			if !strings.EqualFold(conn.Kind, "kubernetes") {
				return uuid.Nil, utils.ErrInvalidArgument(errors.New("diagnostics require a Kubernetes connection"))
			}
			return id, nil
		}
	}

	const pageSize = 100
	query := url.Values{"kind": {"kubernetes"}, "search": {target}, "pageSize": {strconv.Itoa(pageSize)}, "order": {"createdAt asc"}}
	inconsistent := utils.ErrInvalidArgument(errors.New("could not verify the connection listing; use the connection UUID"))
	seen := make(map[uuid.UUID]struct{})
	var id uuid.UUID
	var total int
	for page := 0; ; page++ {
		query.Set("page", strconv.Itoa(page))
		result, err := api.Fetch[connection.ConnectionPage](connectionApiPath + "?" + query.Encode())
		if err != nil {
			return uuid.Nil, lookupFailed
		}
		if page == 0 {
			total = result.TotalCount
		}
		if result.TotalCount != total || len(result.Connections) != min(pageSize, total-len(seen)) {
			return uuid.Nil, inconsistent
		}
		for _, conn := range result.Connections {
			if conn == nil || conn.ID == uuid.Nil {
				return uuid.Nil, inconsistent
			}
			if _, exists := seen[conn.ID]; exists {
				return uuid.Nil, inconsistent
			}
			seen[conn.ID] = struct{}{}
			if conn.Name == target && strings.EqualFold(conn.Kind, "kubernetes") {
				if id != uuid.Nil {
					return uuid.Nil, utils.ErrInvalidArgument(errors.New("multiple Kubernetes connections have that name; use the connection UUID"))
				}
				id = conn.ID
			}
		}
		if len(seen) == total {
			break
		}
	}
	if id == uuid.Nil {
		return uuid.Nil, noMatch
	}
	return id, nil
}

func runConnectionDiagnostics(cmd *cobra.Command, target string, save bool) error {
	level := utils.Log.GetLevel()
	if level > logrus.InfoLevel {
		utils.Log.SetLevel(logrus.InfoLevel)
		defer utils.Log.SetLevel(level)
	}

	id, err := resolveDiagnosticConnection(target)
	if err != nil {
		return err
	}
	report, err := collectConnectionDiagnostics(id)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return utils.ErrMarshalIndent(err)
	}
	data = append(data, '\n')
	if save {
		path, err := saveConnectionDiagnostics(data)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintln(cmd.ErrOrStderr(), "Diagnostics saved to", path); err != nil {
			return err
		}
	}
	_, err = cmd.OutOrStdout().Write(data)
	return err
}

func saveConnectionDiagnostics(data []byte) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", utils.ErrRetrieveHomeDir(err)
	}
	dir := filepath.Join(home, ".meshery")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", utils.ErrCreateFile(dir, err)
	}
	file, err := os.CreateTemp(dir, "connection-diagnostics-*.json")
	if err != nil {
		return "", utils.ErrCreateFile(dir, err)
	}
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		_ = os.Remove(file.Name())
		return "", utils.ErrCreateFile(file.Name(), err)
	}
	return file.Name(), nil
}
