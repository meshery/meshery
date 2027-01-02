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

package design

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/require"
)

const costTestPrices = `currency: USD
cpuCoreMonth: 20
memoryGiBMonth: 3
storageGiBMonth: 0.10
`

// costTestComponent builds one component. spec is YAML flow style, so a test
// reads as the one line it checks.
func costTestComponent(index int, kind, apiVersion, name, spec string) string {
	return fmt.Sprintf(`  - id: 00000000-0000-4000-8000-%012d
    displayName: %s
    component: {kind: %s, version: %s}
    model: {name: kubernetes}
    configuration: {spec: %s}
`, index+1, name, kind, apiVersion, spec)
}

func costTestDesign(components ...string) string {
	return "name: cost-test\nschemaVersion: designs.meshery.io/v1beta3\nversion: 0.0.1\ncomponents:\n" + strings.Join(components, "")
}

// runCost runs the real command on a design and price file.
func runCost(t *testing.T, design, prices string, args ...string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	designPath, pricesPath := filepath.Join(dir, "design.yaml"), filepath.Join(dir, "prices.yaml")
	require.NoError(t, os.WriteFile(designPath, []byte(design), 0o600))
	require.NoError(t, os.WriteFile(pricesPath, []byte(prices), 0o600))
	return executeCost(t, append([]string{designPath, "--prices", pricesPath}, args...)...)
}

func executeCost(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := newCostCmd()
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.SetContext(context.WithValue(context.Background(), mesheryctlflags.FlagValidatorKey, mesheryctlflags.GetFlagValidator()))
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func runCostJSON(t *testing.T, design string, args ...string) costReport {
	t.Helper()
	out, err := runCost(t, design, costTestPrices, append(args, "-o", "json")...)
	require.NoError(t, err)
	var report costReport
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	return report
}

const (
	costWebSpec = `{replicas: 3, template: {spec: {containers: [{name: web, resources: {requests: {cpu: 500m, memory: 512Mi}}}]}}}`
	costDBSpec  = `{template: {spec: {containers: [{name: db, resources: {requests: {cpu: 1, memory: 2Gi}}}]}}, volumeClaimTemplates: [{metadata: {name: data}, spec: {resources: {requests: {storage: 20Gi}}}}]}`
)

func costIssueDesign() string {
	return costTestDesign(
		costTestComponent(0, "Deployment", "apps/v1", "web", costWebSpec),
		costTestComponent(1, "StatefulSet", "apps/v1", "db", costDBSpec),
		costTestComponent(2, "Deployment", "apps/v1", "worker", `{template: {spec: {containers: [{name: worker}]}}}`),
		costTestComponent(3, "Service", "v1", "web", `{}`),
	)
}

func TestDesignCostTable(t *testing.T) {
	out, err := runCost(t, costIssueDesign(), costTestPrices)
	require.NoError(t, err)
	require.Equal(t, `COMPONENT       REPLICAS  CPU  MEMORY   STORAGE  USD/MONTH
Deployment/web  3         1.5  1.5 GiB  -        34.50
StatefulSet/db  1         1    2 GiB    20 GiB   28.00
Total                                            62.50

Skipped, not in the total:
  Deployment/worker: sets no CPU or memory requests

Kinds with no price: Service
`, out)
}

func TestDesignCostJSON(t *testing.T) {
	report := runCostJSON(t, costIssueDesign())
	require.Equal(t, "USD", report.Currency)
	require.Equal(t, 62.5, report.TotalMonthly)
	require.Equal(t, []costComponent{
		{Kind: "Deployment", Name: "web", Replicas: 3, CPUCores: 1.5, MemoryGiB: 1.5, MonthlyCost: 34.5},
		{Kind: "StatefulSet", Name: "db", Replicas: 1, CPUCores: 1, MemoryGiB: 2, StorageGiB: 20, MonthlyCost: 28},
	}, report.Components)
	require.Equal(t, []costNote{{Kind: "Deployment", Name: "worker", Reason: "sets no CPU or memory requests"}}, report.Skipped)
	require.Empty(t, report.Incomplete)
	require.Equal(t, []string{"Service"}, report.UnpricedKinds)
}

func TestDesignCostMaxMonthly(t *testing.T) {
	for budget, over := range map[string]bool{"50": true, "62.49": true, "0": true, "62.5": false, "100": false} {
		t.Run(budget, func(t *testing.T) {
			out, err := runCost(t, costIssueDesign(), costTestPrices, "--max-monthly", budget)
			require.Contains(t, out, "62.50", "the estimate is printed either way")
			if !over {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, errOverBudget)
			require.EqualError(t, err, "over budget: 62.50 USD is above --max-monthly "+budget)
		})
	}
}

func TestDesignCostOverheadCountsTowardBudget(t *testing.T) {
	pod := `{overhead: {cpu: 250m, memory: 128Mi}, containers: [{name: a, resources: {requests: {cpu: 1, memory: 1Gi}}}]}`
	design := costTestDesign(costTestComponent(0, "Pod", "v1", "pod", pod))

	out, err := runCost(t, design, costTestPrices, "--max-monthly", "25")
	require.Contains(t, out, "28.38")
	require.ErrorIs(t, err, errOverBudget)
}

// Every case sets only what it checks; cpu is per replica.
func TestDesignCostPodRequests(t *testing.T) {
	tests := []struct {
		name       string
		pod        string
		cpu        float64
		memoryGiB  float64
		incomplete string
	}{
		{name: "limits only", pod: `{containers: [{name: a, resources: {limits: {cpu: 2, memory: 1Gi}}}]}`, cpu: 2, memoryGiB: 1},
		{name: "request wins over limit", pod: `{containers: [{name: a, resources: {requests: {cpu: 1, memory: 1Gi}, limits: {cpu: 4, memory: 4Gi}}}]}`, cpu: 1, memoryGiB: 1},
		{name: "limit fills only the missing request", pod: `{containers: [{name: a, resources: {requests: {cpu: 1}, limits: {cpu: 4, memory: 4Gi}}}]}`, cpu: 1, memoryGiB: 4},
		{name: "containers add up", pod: `{containers: [{name: a, resources: {requests: {cpu: 250m, memory: 1Gi}}}, {name: b, resources: {requests: {cpu: 750m, memory: 1Gi}}}]}`, cpu: 1, memoryGiB: 2},
		{name: "large init container wins", pod: `{initContainers: [{name: i, resources: {requests: {cpu: 3, memory: 512Mi}}}], containers: [{name: a, resources: {requests: {cpu: 1, memory: 1Gi}}}]}`, cpu: 3, memoryGiB: 1},
		{name: "init containers do not add up", pod: `{initContainers: [{name: i, resources: {requests: {cpu: 1}}}, {name: j, resources: {requests: {cpu: 1}}}], containers: [{name: a, resources: {requests: {cpu: 1, memory: 1Gi}}}]}`, cpu: 1, memoryGiB: 1},
		{name: "sidecar adds to containers", pod: `{initContainers: [{name: s, restartPolicy: Always, resources: {requests: {cpu: 1, memory: 1Gi}}}], containers: [{name: a, resources: {requests: {cpu: 1, memory: 1Gi}}}]}`, cpu: 2, memoryGiB: 2},
		{name: "init container runs next to an earlier sidecar", pod: `{initContainers: [{name: s, restartPolicy: Always, resources: {requests: {cpu: 1, memory: 1Gi}}}, {name: i, resources: {requests: {cpu: 4}}}], containers: [{name: a, resources: {requests: {cpu: 1, memory: 1Gi}}}]}`, cpu: 5, memoryGiB: 2},
		{name: "pod-level request replaces containers", pod: `{resources: {requests: {cpu: 4, memory: 4Gi}}, containers: [{name: a, resources: {requests: {cpu: 1}}}]}`, cpu: 4, memoryGiB: 4},
		{name: "pod-level limit when containers request nothing", pod: `{resources: {limits: {cpu: 4, memory: 4Gi}}, containers: [{name: a, resources: {requests: {cpu: 1}}}]}`, cpu: 1, memoryGiB: 4},
		{name: "overhead adds to containers", pod: `{overhead: {cpu: 250m, memory: 1Gi}, containers: [{name: a, resources: {requests: {cpu: 1, memory: 1Gi}}}]}`, cpu: 1.25, memoryGiB: 2},
		{name: "overhead adds to pod-level request", pod: `{overhead: {cpu: 250m, memory: 1Gi}, resources: {requests: {cpu: 4, memory: 4Gi}}, containers: [{name: a}]}`, cpu: 4.25, memoryGiB: 5},
		{name: "overhead without requests", pod: `{overhead: {cpu: 250m}, containers: [{name: a}]}`, cpu: 0.25, incomplete: "sets no CPU request; sets no memory request"},
		{name: "no memory request", pod: `{containers: [{name: a, resources: {requests: {cpu: 1}}}]}`, cpu: 1, incomplete: "sets no memory request"},
		{name: "one container without requests", pod: `{containers: [{name: a, resources: {requests: {cpu: 1, memory: 1Gi}}}, {name: log}]}`, cpu: 1, memoryGiB: 1, incomplete: `container "log" sets no CPU request; container "log" sets no memory request`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report := runCostJSON(t, costTestDesign(
				costTestComponent(0, "Pod", "v1", "pod", tt.pod),
				costTestComponent(1, "Deployment", "apps/v1", "deploy", `{replicas: 2, template: {spec: `+tt.pod+`}}`),
			))
			require.Len(t, report.Components, 2)
			pod, deploy := report.Components[0], report.Components[1]
			require.Equal(t, tt.cpu, pod.CPUCores)
			require.Equal(t, tt.memoryGiB, pod.MemoryGiB)
			require.Equal(t, tt.cpu*20+tt.memoryGiB*3, pod.MonthlyCost)
			require.Equal(t, 2*pod.MonthlyCost, deploy.MonthlyCost)
			require.Equal(t, 3*pod.MonthlyCost, report.TotalMonthly)
			if tt.incomplete == "" {
				require.Empty(t, report.Incomplete)
			} else {
				require.Equal(t, tt.incomplete, report.Incomplete[0].Reason)
			}
		})
	}
}

func TestDesignCostDaemonSetNeedsNodes(t *testing.T) {
	design := costTestDesign(costTestComponent(0, "DaemonSet", "apps/v1", "agent", `{template: {spec: {containers: [{name: a, resources: {requests: {cpu: 1, memory: 1Gi}}}]}}}`))

	report := runCostJSON(t, design)
	require.Empty(t, report.Components)
	require.Equal(t, "runs once per node, set --nodes to price it", report.Skipped[0].Reason)

	report = runCostJSON(t, design, "--nodes", "3")
	require.Empty(t, report.Skipped)
	require.Equal(t, int64(3), report.Components[0].Replicas)
	require.Equal(t, 69.0, report.TotalMonthly)
}

func TestDesignCostStorage(t *testing.T) {
	report := runCostJSON(t, costTestDesign(
		costTestComponent(0, "PersistentVolumeClaim", "v1", "disk", `{resources: {requests: {storage: 100Gi}}}`),
		costTestComponent(1, "PersistentVolumeClaim", "v1", "empty", `{}`),
		costTestComponent(2, "StatefulSet", "apps/v1", "db", `{replicas: 2, template: {spec: {containers: [{name: db}]}}, volumeClaimTemplates: [{metadata: {name: data}, spec: {resources: {requests: {storage: 50Gi}}}}, {metadata: {name: logs}}]}`),
	))
	require.Equal(t, []costComponent{
		{Kind: "PersistentVolumeClaim", Name: "disk", Replicas: 1, StorageGiB: 100, MonthlyCost: 10},
		{Kind: "StatefulSet", Name: "db", Replicas: 2, StorageGiB: 100, MonthlyCost: 10},
	}, report.Components)
	require.Equal(t, []costNote{{Kind: "PersistentVolumeClaim", Name: "empty", Reason: "sets no storage request"}}, report.Skipped)
	require.Equal(t, `sets no CPU or memory requests; volume claim template "logs" sets no storage request`, report.Incomplete[0].Reason)
}

func TestDesignCostSkipsJobsAndOtherGroups(t *testing.T) {
	spec := `{template: {spec: {containers: [{name: a, resources: {requests: {cpu: 1, memory: 1Gi}}}]}}}`
	report := runCostJSON(t, costTestDesign(
		costTestComponent(0, "Job", "batch/v1", "migrate", spec),
		costTestComponent(1, "Deployment", "apigatewayv2.services.k8s.aws/v1alpha1", "gateway", spec),
	))
	require.Empty(t, report.Components)
	require.Equal(t, "migrate", report.Skipped[0].Name)
	require.Equal(t, []string{"Deployment"}, report.UnpricedKinds)
}

func TestDesignCostSkipsIgnoredComponents(t *testing.T) {
	web := costTestComponent(0, "Deployment", "apps/v1", "web", costWebSpec)
	db := costTestComponent(1, "StatefulSet", "apps/v1", "db", costDBSpec)
	for status, want := range map[string]float64{"ignored": 34.5, "enabled": 62.5} {
		t.Run(status, func(t *testing.T) {
			design := costTestDesign(web, db+"    status: "+status+"\n")
			report := runCostJSON(t, design)
			require.Equal(t, want, report.TotalMonthly)
			_, err := runCost(t, design, costTestPrices, "--max-monthly", "50")
			if status == "ignored" {
				require.NoError(t, err)
				require.Equal(t, []costNote{{Kind: "StatefulSet", Name: "db", Reason: "is ignored, so Meshery does not deploy it"}}, report.Skipped)
				return
			}
			require.ErrorIs(t, err, errOverBudget)
			require.Empty(t, report.Skipped)
		})
	}
}

func TestDesignCostIgnoredReasonComesFirst(t *testing.T) {
	for kind, apiVersion := range map[string]string{"Job": "batch/v1", "CronJob": "batch/v1", "DaemonSet": "apps/v1"} {
		t.Run(kind, func(t *testing.T) {
			report := runCostJSON(t, costTestDesign(costTestComponent(0, kind, apiVersion, "a", `{}`)+"    status: ignored\n"))
			require.Equal(t, []costNote{{Kind: kind, Name: "a", Reason: "is ignored, so Meshery does not deploy it"}}, report.Skipped)
		})
	}
}

func TestDesignCostReplicas(t *testing.T) {
	spec := `{replicas: %s, template: {spec: {containers: [{name: a, resources: {requests: {cpu: 1, memory: 0}}}]}}}`
	for replicas, want := range map[string]int64{"0": 0, "null": 1, `"2"`: 2, `$(#ref.components.0.configuration.spec.replicas)`: 4} {
		t.Run(replicas, func(t *testing.T) {
			report := runCostJSON(t, costTestDesign(
				costTestComponent(0, "Deployment", "apps/v1", "source", fmt.Sprintf(spec, "4")),
				costTestComponent(1, "Deployment", "apps/v1", "web", fmt.Sprintf(spec, replicas)),
			))
			require.Equal(t, want, report.Components[1].Replicas)
			require.Equal(t, float64(want)*20, report.Components[1].MonthlyCost)
		})
	}
}

func TestDesignCostInvalidDesign(t *testing.T) {
	container := `{template: {spec: {containers: [{name: a, resources: {requests: {cpu: %s}}}]}}}`
	tests := map[string]struct{ design, code, message string }{
		"negative replicas":  {costTestDesign(costTestComponent(0, "Deployment", "apps/v1", "web", `{replicas: -1}`)), ErrInvalidDesignFileCode, "Deployment/web: replicas must be a whole number"},
		"negative request":   {costTestDesign(costTestComponent(0, "Deployment", "apps/v1", "web", fmt.Sprintf(container, "-1"))), ErrInvalidDesignFileCode, "Deployment/web: cpu must not be negative"},
		"malformed request":  {costTestDesign(costTestComponent(0, "Deployment", "apps/v1", "web", fmt.Sprintf(container, "lots"))), ErrInvalidDesignFileCode, "Deployment/web: quantities must match"},
		"unknown reference":  {costTestDesign(costTestComponent(0, "Deployment", "apps/v1", "web", `{replicas: $(#ref.components.9.displayName)}`)), ErrInvalidDesignFileCode, "components.9.displayName"},
		"Kubernetes file":    {"apiVersion: apps/v1\nkind: Deployment\n", ErrInvalidDesignFileCode, "design contains no components"},
		"empty file":         {"", ErrInvalidDesignFileCode, "design file is empty"},
		"multiple documents": {costIssueDesign() + "---\n" + costIssueDesign(), ErrParseDesignFileCode, "multiple YAML documents"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			out, err := runCost(t, tt.design, costTestPrices)
			require.ErrorContains(t, err, tt.message)
			require.Equal(t, tt.code, meshkiterrors.GetCode(err))
			require.Empty(t, out)
		})
	}
}

func TestDesignCostInvalidPrices(t *testing.T) {
	tests := map[string]struct{ prices, message string }{
		"empty file":       {"", "currency is missing"},
		"missing currency": {strings.Replace(costTestPrices, "currency: USD", "", 1), "currency is missing"},
		"missing price":    {strings.Replace(costTestPrices, "memoryGiBMonth: 3", "", 1), "memoryGiBMonth is missing"},
		"negative price":   {strings.Replace(costTestPrices, "20", "-20", 1), "cpuCoreMonth must be a number that is 0 or more, got -20"},
		"not a number":     {strings.Replace(costTestPrices, "20", ".nan", 1), "cpuCoreMonth must be a number that is 0 or more"},
		"infinite price":   {strings.Replace(costTestPrices, "20", ".inf", 1), "cpuCoreMonth must be a number that is 0 or more"},
		"misspelled price": {strings.Replace(costTestPrices, "cpuCoreMonth", "cpuMonth", 1), "field cpuMonth not found"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			out, err := runCost(t, costIssueDesign(), tt.prices)
			require.ErrorContains(t, err, tt.message)
			require.Equal(t, utils.ErrInvalidArgumentCode, meshkiterrors.GetCode(err))
			require.Empty(t, out)
		})
	}

	report, err := runCost(t, costIssueDesign(), strings.Replace(costTestPrices, "0.10", "0", 1))
	require.NoError(t, err, "a price of 0 is allowed")
	require.Contains(t, report, "60.50")
}

func TestDesignCostInvalidFlags(t *testing.T) {
	for name, args := range map[string][]string{
		"negative budget": {"--max-monthly", "-1"},
		"NaN budget":      {"--max-monthly", "NaN"},
		"negative nodes":  {"--nodes", "-1"},
		"unknown format":  {"--output-format", "xml"},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := runCost(t, costIssueDesign(), costTestPrices, args...)
			require.Error(t, err)
			require.Empty(t, out)
		})
	}

	_, err := executeCost(t, "design.yaml")
	require.ErrorContains(t, err, "prices")
	_, err = executeCost(t, "design.yaml", "--prices", filepath.Join(t.TempDir(), "missing.yaml"))
	require.Equal(t, utils.ErrFileReadCode, meshkiterrors.GetCode(err))
}
