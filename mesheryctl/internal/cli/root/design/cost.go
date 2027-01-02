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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models/pattern/core"
	"github.com/meshery/schemas/models/v1beta2/component"
	designv1beta3 "github.com/meshery/schemas/models/v1beta3/design"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
	corev1 "k8s.io/api/core/v1"
)

const bytesPerGiB = 1 << 30

// errOverBudget is returned after the estimate is printed, so the command
// exits non-zero and can gate CI.
var errOverBudget = errors.New("over budget")

type costDesignFlags struct {
	Prices       string  `json:"prices"        validate:"required"`
	OutputFormat string  `json:"output-format" validate:"required,oneof=table json"`
	Nodes        int     `json:"nodes"         validate:"gte=0"`
	MaxMonthly   float64 `json:"max-monthly"`
}

// costPrices is the price file. The prices are pointers so that a missing
// price is an error while an explicit 0 is allowed.
type costPrices struct {
	Currency        string   `yaml:"currency"`
	CPUCoreMonth    *float64 `yaml:"cpuCoreMonth"`
	MemoryGiBMonth  *float64 `yaml:"memoryGiBMonth"`
	StorageGiBMonth *float64 `yaml:"storageGiBMonth"`
}

// costComponent is one priced component. CPU, memory and storage are totals
// across all replicas.
type costComponent struct {
	Kind        string  `json:"kind"`
	Name        string  `json:"name"`
	Replicas    int64   `json:"replicas"`
	CPUCores    float64 `json:"cpuCores"`
	MemoryGiB   float64 `json:"memoryGiB"`
	StorageGiB  float64 `json:"storageGiB"`
	MonthlyCost float64 `json:"monthlyCost"`
}

// costNote names a component that is missing from the total, fully or in part.
type costNote struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

type costReport struct {
	File         string          `json:"file"`
	Currency     string          `json:"currency"`
	Components   []costComponent `json:"components"`
	TotalMonthly float64         `json:"totalMonthly"`
	// Skipped components are not in the total at all.
	Skipped []costNote `json:"skipped"`
	// Incomplete components are in the total, but leave a request unset.
	Incomplete []costNote `json:"incomplete"`
	// UnpricedKinds are the other kinds in the design, such as Service.
	UnpricedKinds []string `json:"unpricedKinds"`
}

// The types below hold only the fields a price depends on, so an unrelated
// field that does not match the Kubernetes API cannot fail the estimate.
type costSpec struct {
	// A resolved $(#ref...) value is a string; json.Number accepts both forms.
	Replicas             *json.Number                       `json:"replicas"`
	Template             struct{ Spec costPodSpec }         `json:"template"`
	VolumeClaimTemplates []costClaim                        `json:"volumeClaimTemplates"`
	Resources            *corev1.VolumeResourceRequirements `json:"resources"`
}

type costClaim struct {
	Metadata struct{ Name string } `json:"metadata"`
	Spec     struct {
		Resources corev1.VolumeResourceRequirements `json:"resources"`
	} `json:"spec"`
}

type costPodSpec struct {
	Containers     []costContainer `json:"containers"`
	InitContainers []costContainer `json:"initContainers"`
	Resources      costResources   `json:"resources"`
	// Overhead is what running the pod itself costs, on top of its containers.
	Overhead corev1.ResourceList `json:"overhead"`
}

type costContainer struct {
	Name          string        `json:"name"`
	RestartPolicy string        `json:"restartPolicy"`
	Resources     costResources `json:"resources"`
}

type costResources struct {
	Requests corev1.ResourceList `json:"requests"`
	Limits   corev1.ResourceList `json:"limits"`
}

// costKinds maps each kind the command knows to its API group, so a custom
// resource that reuses a name such as Deployment is not priced as a workload.
var costKinds = map[string]string{
	"Pod":                   "",
	"ReplicationController": "",
	"PersistentVolumeClaim": "",
	"Deployment":            "apps",
	"ReplicaSet":            "apps",
	"StatefulSet":           "apps",
	"DaemonSet":             "apps",
	"Job":                   "batch",
	"CronJob":               "batch",
}

var costCmd = newCostCmd()

func newCostCmd() *cobra.Command {
	var flags costDesignFlags
	cmd := &cobra.Command{
		Use:   "cost [file]",
		Short: "Estimate the monthly cost of a design file without a Meshery Server",
		Long: `Estimate what a design costs to run each month, from its CPU, memory and storage
requests and a price file you provide. The estimate runs offline and needs no Meshery
Server or cluster. Meshery ships no cloud prices.

The price file must include all four fields. Prices must be zero or greater; a zero
price is allowed:

    currency: USD
    cpuCoreMonth: 20
    memoryGiBMonth: 3
    storageGiBMonth: 0.10

The command reads a Meshery design file the same way as design lint, including
resolving $(#ref...) values. Requests are counted as Kubernetes does: a request
defaults to its limit, and init containers are taken into account. Pod overhead set
in the design is added. CPU and memory are multiplied by replicas. Storage comes from
PersistentVolumeClaims and StatefulSet volume claim templates. DaemonSets run once per
node, so they are priced only with --nodes.

Components with no CPU, memory, or storage requests are listed as skipped and are not
counted as free. Components with some missing resource requests are listed as
incomplete, and their estimates omit those resources. Jobs and CronJobs are listed as
skipped because they have no fixed monthly cost, and ignored components because Meshery
does not deploy them. Other unsupported component kinds are reported separately. The
estimate does not cover autoscaling, network traffic, managed cloud services or
discounts.

Missing or negative prices are errors. With --max-monthly, the command prints the
estimate and exits 1 when the total is above that amount; otherwise it exits 0.`,
		Example: `
// Estimate the monthly cost of a design file
mesheryctl design cost design.yaml --prices prices.yaml

// Exit 1 when the total is above a monthly budget, for CI
mesheryctl design cost design.yaml --prices prices.yaml --max-monthly 50

// Price DaemonSets for a cluster of 3 nodes
mesheryctl design cost design.yaml --prices prices.yaml --nodes 3

// Print the estimate as JSON
mesheryctl design cost design.yaml --prices prices.yaml --output-format json
`,
		Args: cobra.ExactArgs(1),
		PreRunE: func(cmd *cobra.Command, _ []string) error {
			flags.OutputFormat = strings.ToLower(strings.TrimSpace(flags.OutputFormat))
			if !isValidAmount(flags.MaxMonthly) {
				return utils.ErrInvalidArgument(errors.New("--max-monthly must be a number that is 0 or more"))
			}
			return mesheryctlflags.ValidateCmdFlags(cmd, &flags)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			prices, err := readCostPrices(flags.Prices)
			if err != nil {
				return err
			}
			pf, err := readCostDesign(args[0])
			if err != nil {
				return err
			}
			report, err := estimateCost(pf, prices, flags.Nodes)
			if err != nil {
				return err
			}
			report.File = args[0]
			if err := writeCostReport(cmd.OutOrStdout(), report, flags.OutputFormat); err != nil {
				return err
			}
			if cmd.Flags().Changed("max-monthly") && report.TotalMonthly > flags.MaxMonthly {
				return fmt.Errorf("%w: %.2f %s is above --max-monthly %s", errOverBudget, report.TotalMonthly, report.Currency, strconv.FormatFloat(flags.MaxMonthly, 'f', -1, 64))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&flags.Prices, "prices", "", "path to the YAML price file (required)")
	cmd.Flags().StringVarP(&flags.OutputFormat, "output-format", "o", "table", "(optional) format to display in [table|json]")
	cmd.Flags().IntVar(&flags.Nodes, "nodes", 0, "(optional) number of cluster nodes, to price DaemonSets")
	cmd.Flags().Float64Var(&flags.MaxMonthly, "max-monthly", 0, "(optional) exit 1 when the monthly total is above this amount")
	return cmd
}

// isValidAmount also rejects NaN and infinity, which YAML and flags both accept.
func isValidAmount(v float64) bool {
	return v >= 0 && !math.IsInf(v, 1)
}

func readCostPrices(path string) (costPrices, error) {
	var prices costPrices
	content, err := os.ReadFile(path)
	if err != nil {
		return prices, utils.ErrFileRead(err)
	}
	invalid := func(format string, args ...any) error {
		return utils.ErrInvalidArgument(fmt.Errorf("price file %s: "+format, append([]any{path}, args...)...))
	}
	// Reject unknown fields, so a misspelled price is named in the error.
	decoder := yaml.NewDecoder(bytes.NewReader(content))
	decoder.KnownFields(true)
	if err := decoder.Decode(&prices); err != nil && !errors.Is(err, io.EOF) {
		return prices, invalid("%w", err)
	}
	prices.Currency = strings.TrimSpace(prices.Currency)
	if prices.Currency == "" {
		return prices, invalid("currency is missing")
	}
	for _, price := range []struct {
		name  string
		value *float64
	}{
		{"cpuCoreMonth", prices.CPUCoreMonth},
		{"memoryGiBMonth", prices.MemoryGiBMonth},
		{"storageGiBMonth", prices.StorageGiBMonth},
	} {
		if price.value == nil {
			return prices, invalid("%s is missing", price.name)
		}
		if !isValidAmount(*price.value) {
			return prices, invalid("%s must be a number that is 0 or more, got %v", price.name, *price.value)
		}
	}
	return prices, nil
}

// readCostDesign reads a design and resolves its $(#ref...) values. A file
// that holds no component is an error, so a plain Kubernetes manifest is not
// reported as free.
func readCostDesign(path string) (*designv1beta3.PatternFile, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, utils.ErrFileRead(err)
	}
	if err := ensureDesignContent(content); err != nil {
		return nil, err
	}
	if err := ensureSingleYAMLDocument(content); err != nil {
		return nil, ErrParseDesignFile(err)
	}
	pf, err := core.NewPatternFile(content)
	if err != nil {
		return nil, ErrParseDesignFile(err)
	}
	if !hasAnalyzableComponent(pf.Components) {
		return nil, ErrInvalidDesignFile(errors.New("design contains no components; expected a Meshery design file with at least one component"))
	}
	if err := resolveReferences(&pf); err != nil {
		return nil, ErrInvalidDesignFile(err)
	}
	return &pf, nil
}

// estimateCost prices the components in design order. nodes is 0 when the
// cluster size is not known.
func estimateCost(pf *designv1beta3.PatternFile, prices costPrices, nodes int) (costReport, error) {
	report := costReport{
		Currency:      prices.Currency,
		Components:    []costComponent{},
		Skipped:       []costNote{},
		Incomplete:    []costNote{},
		UnpricedKinds: []string{},
	}
	var total float64
	for _, c := range pf.Components {
		if c.Metadata.IsAnnotation {
			continue
		}
		kind, name := c.Component.Kind, c.DisplayName
		if !isCostKind(kind, c.Component.Version) {
			if !slices.Contains(report.UnpricedKinds, kind) {
				report.UnpricedKinds = append(report.UnpricedKinds, kind)
			}
			continue
		}
		skip := func(reason string) {
			report.Skipped = append(report.Skipped, costNote{Kind: kind, Name: name, Reason: reason})
		}
		// Checked before the rules for each kind, because they only matter for components that are deployed.
		if c.Status != nil && *c.Status == component.Ignored {
			skip("is ignored, so Meshery does not deploy it")
			continue
		}
		if kind == "Job" || kind == "CronJob" {
			skip("runs to completion, so it has no fixed monthly cost")
			continue
		}
		if kind == "DaemonSet" && nodes == 0 {
			skip("runs once per node, set --nodes to price it")
			continue
		}

		usage, err := componentUsage(kind, c.Configuration["spec"], nodes)
		if err != nil {
			return report, ErrInvalidDesignFile(fmt.Errorf("%s/%s: %w", kind, name, err))
		}
		if !usage.priced {
			skip(strings.Join(usage.unset, "; "))
			continue
		}
		if len(usage.unset) > 0 {
			report.Incomplete = append(report.Incomplete, costNote{Kind: kind, Name: name, Reason: strings.Join(usage.unset, "; ")})
		}
		replicas := float64(usage.replicas)
		cpu, memory, storage := usage.cpu*replicas, usage.memory*replicas/bytesPerGiB, usage.storage*replicas/bytesPerGiB
		cost := cpu**prices.CPUCoreMonth + memory**prices.MemoryGiBMonth + storage**prices.StorageGiBMonth
		total += cost
		report.Components = append(report.Components, costComponent{
			Kind: kind, Name: name, Replicas: usage.replicas,
			CPUCores: roundTo(cpu, 3), MemoryGiB: roundTo(memory, 3), StorageGiB: roundTo(storage, 3),
			MonthlyCost: roundTo(cost, 2),
		})
	}
	// Round only the sum, so many small components do not add up to an error.
	report.TotalMonthly = roundTo(total, 2)
	return report, nil
}

func isCostKind(kind, apiVersion string) bool {
	want, known := costKinds[kind]
	if !known || apiVersion == "" {
		return known
	}
	group, _, hasGroup := strings.Cut(apiVersion, "/")
	if !hasGroup {
		group = ""
	}
	return group == want
}

// costUsage is what one replica requests, in cores and bytes. priced is false
// when nothing is requested, and unset says which requests are missing.
type costUsage struct {
	replicas             int64
	cpu, memory, storage float64
	priced               bool
	unset                []string
}

func componentUsage(kind string, rawSpec any, nodes int) (costUsage, error) {
	usage := costUsage{replicas: 1}
	encoded, err := json.Marshal(rawSpec)
	if err != nil {
		return usage, err
	}
	var spec costSpec
	pod := &spec.Template.Spec
	if kind == "Pod" {
		err = json.Unmarshal(encoded, pod)
	} else {
		err = json.Unmarshal(encoded, &spec)
	}
	if err != nil {
		return usage, err
	}

	if kind == "PersistentVolumeClaim" {
		if spec.Resources != nil {
			usage.storage, usage.priced, err = quantityOf(spec.Resources.Requests, corev1.ResourceStorage)
		}
		if !usage.priced {
			usage.unset = []string{"sets no storage request"}
		}
		return usage, err
	}

	switch {
	case kind == "DaemonSet":
		usage.replicas = int64(nodes)
	case spec.Replicas != nil:
		usage.replicas, err = spec.Replicas.Int64()
		if err != nil || usage.replicas < 0 {
			return usage, fmt.Errorf("replicas must be a whole number that is 0 or more, got %q", spec.Replicas.String())
		}
	}

	cpu, err := podRequest(pod, corev1.ResourceCPU)
	if err != nil {
		return usage, err
	}
	memory, err := podRequest(pod, corev1.ResourceMemory)
	if err != nil {
		return usage, err
	}
	usage.cpu, usage.memory = cpu.value, memory.value
	usage.priced = cpu.set || memory.set || cpu.overhead || memory.overhead
	if !usage.priced {
		usage.unset = append(usage.unset, "sets no CPU or memory requests")
	} else {
		usage.unset = append(usage.unset, cpu.missing("CPU")...)
		usage.unset = append(usage.unset, memory.missing("memory")...)
	}

	if kind == "StatefulSet" {
		for _, claim := range spec.VolumeClaimTemplates {
			storage, set, err := quantityOf(claim.Spec.Resources.Requests, corev1.ResourceStorage)
			if err != nil {
				return usage, err
			}
			if !set {
				usage.unset = append(usage.unset, fmt.Sprintf("volume claim template %q sets no storage request", claim.Metadata.Name))
				continue
			}
			usage.storage += storage
			usage.priced = true
		}
	}
	return usage, nil
}

// costRequest is a pod's request for one resource. unset names the containers
// that run for the pod's whole life and do not request it.
type costRequest struct {
	value    float64
	set      bool
	overhead bool
	unset    []string
}

func (r costRequest) missing(resource string) []string {
	if !r.set {
		return []string{fmt.Sprintf("sets no %s request", resource)}
	}
	var reasons []string
	for _, name := range r.unset {
		reasons = append(reasons, fmt.Sprintf("container %q sets no %s request", name, resource))
	}
	return reasons
}

// podRequest returns what the scheduler reserves for one pod: the effective
// request of its containers or pod-level resources, plus the pod overhead.
// Overhead alone is priced, while missing requests remain listed.
func podRequest(pod *costPodSpec, resource corev1.ResourceName) (costRequest, error) {
	request, err := effectiveRequest(pod, resource)
	if err != nil {
		return request, err
	}
	overhead, _, err := quantityOf(pod.Overhead, resource)
	request.value += overhead
	request.overhead = overhead > 0
	return request, err
}

// effectiveRequest is the pod's request without overhead. Containers and
// sidecars (init containers that always restart) run together, so they add up.
// Other init containers run one at a time next to the sidecars started before
// them, so only the largest of those steps counts, when it is above that sum.
// A pod-level request replaces the containers' requests, and a pod-level limit
// is used when no container requests the resource.
func effectiveRequest(pod *costPodSpec, resource corev1.ResourceName) (costRequest, error) {
	var request costRequest
	if value, set, err := quantityOf(pod.Resources.Requests, resource); err != nil || set {
		return costRequest{value: value, set: set}, err
	}

	var sidecars, largestInit float64
	for _, c := range pod.InitContainers {
		value, set, err := containerRequest(c, resource)
		if err != nil {
			return request, err
		}
		request.set = request.set || set
		if c.RestartPolicy != string(corev1.ContainerRestartPolicyAlways) {
			largestInit = max(largestInit, sidecars+value)
			continue
		}
		sidecars += value
		if !set {
			request.unset = append(request.unset, c.Name)
		}
	}
	request.value = sidecars
	for _, c := range pod.Containers {
		value, set, err := containerRequest(c, resource)
		if err != nil {
			return request, err
		}
		request.set = request.set || set
		request.value += value
		if !set {
			request.unset = append(request.unset, c.Name)
		}
	}
	request.value = max(request.value, largestInit)

	if !request.set {
		value, set, err := quantityOf(pod.Resources.Limits, resource)
		return costRequest{value: value, set: set}, err
	}
	return request, nil
}

// containerRequest falls back to the limit, as the API server does.
func containerRequest(c costContainer, resource corev1.ResourceName) (float64, bool, error) {
	value, set, err := quantityOf(c.Resources.Requests, resource)
	if err != nil || set {
		return value, set, err
	}
	return quantityOf(c.Resources.Limits, resource)
}

func quantityOf(list corev1.ResourceList, resource corev1.ResourceName) (float64, bool, error) {
	quantity, set := list[resource]
	if quantity.Sign() < 0 {
		return 0, set, fmt.Errorf("%s must not be negative, got %s", resource, quantity.String())
	}
	return quantity.AsApproximateFloat64(), set, nil
}

func roundTo(v float64, decimals int) float64 {
	scale := math.Pow10(decimals)
	return math.Round(v*scale) / scale
}

func writeCostReport(w io.Writer, report costReport, format string) error {
	if format == "json" {
		out, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return utils.ErrMarshal(err)
		}
		_, err = fmt.Fprintln(w, string(out))
		return err
	}

	amount := func(v float64, unit string) string {
		if v == 0 {
			return "-"
		}
		return strconv.FormatFloat(v, 'f', -1, 64) + unit
	}
	var b strings.Builder
	table := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintf(table, "COMPONENT\tREPLICAS\tCPU\tMEMORY\tSTORAGE\t%s/MONTH\n", report.Currency)
	for _, c := range report.Components {
		_, _ = fmt.Fprintf(table, "%s/%s\t%d\t%s\t%s\t%s\t%.2f\n", c.Kind, c.Name, c.Replicas,
			amount(c.CPUCores, ""), amount(c.MemoryGiB, " GiB"), amount(c.StorageGiB, " GiB"), c.MonthlyCost)
	}
	_, _ = fmt.Fprintf(table, "Total\t\t\t\t\t%.2f\n", report.TotalMonthly)
	if err := table.Flush(); err != nil {
		return utils.ErrTableRender(err)
	}

	writeCostNotes(&b, "Skipped, not in the total:", report.Skipped)
	writeCostNotes(&b, "Incomplete, the real cost is higher:", report.Incomplete)
	if len(report.UnpricedKinds) > 0 {
		fmt.Fprintf(&b, "\nKinds with no price: %s\n", strings.Join(report.UnpricedKinds, ", "))
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func writeCostNotes(b *strings.Builder, title string, notes []costNote) {
	if len(notes) == 0 {
		return
	}
	fmt.Fprintf(b, "\n%s\n", title)
	for _, n := range notes {
		fmt.Fprintf(b, "  %s/%s: %s\n", n.Kind, n.Name, n.Reason)
	}
}
