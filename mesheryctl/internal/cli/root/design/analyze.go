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
	"os"
	"slices"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	patternutils "github.com/meshery/meshery/server/models/pattern/utils"
	"github.com/meshery/meshery/server/policies/security"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/v1beta2/component"
	designv1beta3 "github.com/meshery/schemas/models/v1beta3/design"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"
)

type cmdDesignAnalyzeFlags struct {
	File         string
	OutputFormat string
	Evaluate     bool
}

var designAnalyzeFlagsProvided cmdDesignAnalyzeFlags

var analyzeDesignCmd = &cobra.Command{
	SilenceUsage: true,
	Use:          "analyze",
	Short:        "Run pre-deploy security checks on a design",
	Long: `Run pre-deploy security analysis on a local Meshery design file without connecting to a Kubernetes cluster.

Runs the pre-deploy security rules in server/policies/security (currently SEC-RBAC-001, SEC-NET-001, SEC-SECRET-001, and SEC-POD-001).
By default, runs offline and analyzes the design file as provided; does not run relationship evaluation or mutators, so unevaluated designs can report clean.

Pass --evaluate to evaluate relationships via Meshery Server in memory before analysis without modifying the local design file; findings from both the original and evaluated designs are merged and deduplicated so evaluation cleanup cannot drop an offline finding.

Exits 0 when no findings are reported, 2 when one or more findings are detected, and 1 when the command fails.

Find more information at: https://docs.meshery.io/reference/mesheryctl/design/analyze`,
	Example: `
// Analyze a design file offline (table output)
mesheryctl design analyze -f ./my-design.yaml

// Evaluate relationships via Meshery Server in memory, then analyze
mesheryctl design analyze -f ./my-design.yaml --evaluate

// Analyze a design file and emit JSON output
mesheryctl design analyze -f ./my-design.yaml --output-format json

// Analyze a design file and emit YAML output
mesheryctl design analyze -f ./my-design.yaml -o yaml
`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) > 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("unexpected argument(s): %q\n\nUsage: mesheryctl design analyze -f [file] [-o table|json|yaml]", args))
		}
		return nil
	},
	PreRunE: func(_ *cobra.Command, _ []string) error {
		format := normalizeAnalyzeOutputFormat(designAnalyzeFlagsProvided.OutputFormat)
		if format == "table" {
			return nil
		}
		if _, err := (&display.OutputFormatterFactory[security.Report]{}).New(format, security.Report{}); err != nil {
			return errAnalyzeUnsupportedFormat(format)
		}
		return nil
	},
	// Like `dev check`, mesheryctl's root.Execute exits 1 on every non-nil error.
	// To let CI distinguish security findings (exit 2) from command failures
	// (exit 1), the testable logic lives in executeAnalyze and only this thin
	// RunE wrapper calls os.Exit.
	RunE: func(cmd *cobra.Command, _ []string) error {
		if err := executeAnalyzeWithOptions(cmd.OutOrStdout(), designAnalyzeFlagsProvided.File, designAnalyzeFlagsProvided.OutputFormat, designAnalyzeFlagsProvided.Evaluate); err != nil {
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "Error:", err)
			if code := meshkiterrors.GetCode(err); code != "" && code != strings.Join(meshkiterrors.NoneString, "") {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Error code: %s\n", code)
			}
			os.Exit(exitCodeForAnalyzeError(err))
		}
		return nil
	},
}

const (
	analyzeExitClean    = 0
	analyzeExitError    = 1
	analyzeExitFindings = 2
)

func exitCodeForAnalyzeError(err error) int {
	if err == nil {
		return analyzeExitClean
	}
	if meshkiterrors.GetCode(err) == ErrDesignAnalysisFindingsCode {
		return analyzeExitFindings
	}
	return analyzeExitError
}

func executeAnalyze(out io.Writer, rawFilePath, rawFormat string) error {
	return executeAnalyzeWithOptions(out, rawFilePath, rawFormat, false)
}

func executeAnalyzeWithOptions(out io.Writer, rawFilePath, rawFormat string, evaluate bool) error {
	filePath := strings.TrimSpace(rawFilePath)
	if filePath == "" {
		return errAnalyzeFileNotProvided()
	}

	raw, err := os.ReadFile(filePath)
	if err != nil {
		return utils.ErrFileRead(err)
	}
	if strings.TrimSpace(string(raw)) == "" {
		return ErrInvalidDesignFile(errors.New("design file is empty"))
	}
	if err := ensureSingleYAMLDocument(raw); err != nil {
		return ErrParseDesignFile(err)
	}

	pf, err := parsePatternForDeploy(string(raw))
	if err != nil {
		if meshkiterrors.GetCode(err) == ErrParseDesignFileCode {
			return err
		}
		return ErrParseDesignFile(err)
	}
	if pf == nil || !hasAnalyzableComponent(pf.Components) {
		return ErrInvalidDesignFile(errors.New("design contains no components; expected a Meshery design file with at least one component"))
	}
	if evaluate {
		assignMissingComponentIDs(pf)
	}

	report := security.Analyze(*pf)
	if evaluate {
		evaluated, err := evaluatePatternInMemory(pf)
		if err != nil {
			return err
		}
		if evaluated == nil || !hasAnalyzableComponent(evaluated.Components) {
			return ErrInvalidDesignFile(errors.New("evaluated design contains no components"))
		}
		report = mergeAnalysisReports(report, security.Analyze(*evaluated))
	}
	if err := renderAnalysisReport(out, rawFormat, report); err != nil {
		return err
	}

	if len(report.Findings) > 0 {
		return ErrDesignAnalysisFindings(len(report.Findings))
	}
	return nil
}

// assignMissingComponentIDs gives components without an ID a unique UUID once,
// in memory, so findings from the original and evaluated designs can be matched
// by target component UUID without changing the design file on disk. It runs
// only for --evaluate so offline analysis leaves the parsed design untouched.
func assignMissingComponentIDs(pf *designv1beta3.PatternFile) {
	if pf == nil {
		return
	}
	for _, c := range pf.Components {
		if c != nil && c.ID == uuid.Nil {
			c.ID = uuid.Must(uuid.NewV4())
		}
	}
}

// evaluatePatternInMemory calls Meshery Server's relationship evaluation endpoint
// and returns the evaluated v1beta3 design without writing anything to disk.
func evaluatePatternInMemory(pf *designv1beta3.PatternFile) (*designv1beta3.PatternFile, error) {
	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		return nil, evaluateConfigError(err)
	}
	currentContext, err := mctlCfg.CheckIfCurrentContextIsValid()
	if err != nil {
		return nil, evaluateConfigError(err)
	}
	if strings.TrimSpace(currentContext.GetEndpoint()) == "" {
		return nil, evaluateConfigError(errors.New("current context has no Meshery server endpoint"))
	}

	v1, err := patternutils.PatternV1beta3ToV1beta1(pf)
	if err != nil {
		return nil, ErrParseDesignFile(err)
	}
	if v1 == nil {
		return nil, ErrParseDesignFile(errors.New("bridged pattern file is nil"))
	}

	evalResp, err := postEvaluationRequest(*v1, false, false)
	if err != nil {
		return nil, err
	}

	evaluated, err := patternutils.PatternV1beta1ToV1beta3(&evalResp.Design)
	if err != nil {
		return nil, ErrEvaluateDesignResponse(err)
	}
	if evaluated == nil {
		return nil, ErrEvaluateDesignResponse(errors.New("evaluated design is nil"))
	}
	return evaluated, nil
}

// evaluateConfigError wraps configuration errors with the command's requirement
// so users see how to configure a Meshery context instead of a raw config error.
func evaluateConfigError(err error) error {
	return utils.ErrLoadConfig(fmt.Errorf("`design analyze --evaluate` needs a usable mesheryctl context with a Meshery Server endpoint (run `mesheryctl system context create <name> --url <server-url> --set` or pass `--config`): %w", err))
}

// mergeAnalysisReports combines findings from the original and evaluated designs,
// deduplicating findings for the same rule and target component UUID so
// relationship cleanup (e.g., edge-non-binding-network-duixv.json removing
// matchLabels) cannot drop an offline finding, and scope changes during
// evaluation do not double-count the same target. When both reports flag the
// same target, the stronger finding (higher severity, larger blast radius,
// longer witness path, then evaluated over original) is kept.
func mergeAnalysisReports(orig, eval security.Report) security.Report {
	merged := make(map[string]security.Finding, len(orig.Findings)+len(eval.Findings))
	for _, f := range orig.Findings {
		key := findingDedupKey(f)
		if prev, ok := merged[key]; !ok || preferFinding(f, prev) {
			merged[key] = f
		}
	}
	for _, f := range eval.Findings {
		key := findingDedupKey(f)
		if prev, ok := merged[key]; !ok || preferFinding(f, prev) || findingsTie(f, prev) {
			merged[key] = f
		}
	}

	findings := make([]security.Finding, 0, len(merged))
	for _, f := range merged {
		findings = append(findings, f)
	}
	sort.SliceStable(findings, func(i, j int) bool {
		if findings[i].Severity != findings[j].Severity {
			return findings[i].Severity == security.SeverityCritical
		}
		if findings[i].Scope != findings[j].Scope {
			return findings[i].Scope < findings[j].Scope
		}
		if findings[i].RuleID != findings[j].RuleID {
			return findings[i].RuleID < findings[j].RuleID
		}
		return strings.Join(findings[i].ComponentIDs, ",") < strings.Join(findings[j].ComponentIDs, ",")
	})
	return security.Report{
		DesignID:   orig.DesignID,
		DesignName: orig.DesignName,
		Findings:   findings,
	}
}

func findingDedupKey(f security.Finding) string {
	target := f.TargetID
	if target == "" || target == uuid.Nil.String() {
		// Fallback for findings constructed without the target UUID.
		if len(f.Path) > 0 {
			switch f.RuleID {
			case security.RuleRBACWildcard, security.RuleSecretShared:
				target = f.Path[0]
			case security.RuleNetUnrestrictedIngress:
				target = f.Path[len(f.Path)-1]
			}
		}
		if target == "" {
			ids := slices.Clone(f.ComponentIDs)
			sort.Strings(ids)
			target = strings.Join(ids, ",")
		}
	}
	return f.RuleID + "\x00" + target
}

func severityRank(s security.Severity) int {
	if s == security.SeverityCritical {
		return 2
	}
	return 1
}

func preferFinding(candidate, current security.Finding) bool {
	if cr, pr := severityRank(candidate.Severity), severityRank(current.Severity); cr != pr {
		return cr > pr
	}
	if candidate.BlastRadius != current.BlastRadius {
		return candidate.BlastRadius > current.BlastRadius
	}
	return len(candidate.Path) > len(current.Path)
}

func findingsTie(a, b security.Finding) bool {
	return severityRank(a.Severity) == severityRank(b.Severity) &&
		a.BlastRadius == b.BlastRadius &&
		len(a.Path) == len(b.Path)
}

func normalizeAnalyzeOutputFormat(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

func renderAnalysisReport(out io.Writer, format string, report security.Report) error {
	normalized := normalizeAnalyzeOutputFormat(format)
	switch normalized {
	case "table":
		if len(report.Findings) == 0 {
			if _, err := fmt.Fprintln(out, "No security findings."); err != nil {
				return utils.ErrTableRender(err)
			}
			return nil
		}
		tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		if _, err := fmt.Fprintln(tw, "RULE\tSEVERITY\tSCOPE\tBLAST RADIUS\tPATH"); err != nil {
			return utils.ErrTableRender(err)
		}
		seenRem := make(map[string]bool)
		var remediations []struct {
			ruleID string
			text   string
		}
		for _, f := range report.Findings {
			path := strings.Join(f.Path, " -> ")
			if path == "" {
				path = strings.Join(f.ComponentIDs, ", ")
			}
			if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\n", f.RuleID, f.Severity, f.Scope, f.BlastRadius, path); err != nil {
				return utils.ErrTableRender(err)
			}
			if f.Remediation != "" {
				key := f.RuleID + "\x00" + f.Remediation
				if !seenRem[key] {
					seenRem[key] = true
					remediations = append(remediations, struct {
						ruleID string
						text   string
					}{ruleID: f.RuleID, text: f.Remediation})
				}
			}
		}
		if err := tw.Flush(); err != nil {
			return utils.ErrTableRender(err)
		}
		if len(remediations) > 0 {
			if _, err := fmt.Fprintln(out, "\nRemediations:"); err != nil {
				return utils.ErrTableRender(err)
			}
			for _, r := range remediations {
				if _, err := fmt.Fprintf(out, "- %s: %s\n", r.ruleID, r.text); err != nil {
					return utils.ErrTableRender(err)
				}
			}
		}
		return nil
	default:
		formatter, err := (&display.OutputFormatterFactory[security.Report]{}).New(normalized, report)
		if err != nil {
			return errAnalyzeUnsupportedFormat(normalized)
		}
		return formatter.WithOutput(out).Display()
	}
}

func ensureSingleYAMLDocument(raw []byte) error {
	if json.Valid(raw) {
		return nil
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var first yaml.Node
	if err := dec.Decode(&first); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("design file is empty")
		}
		return err
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return fmt.Errorf("unexpected trailing YAML content: %w", err)
	}
	return errors.New("multiple YAML documents are not supported; provide a single Meshery design document")
}

func hasAnalyzableComponent(components []*component.ComponentDefinition) bool {
	for _, c := range components {
		if c != nil && !c.Metadata.IsAnnotation {
			return true
		}
	}
	return false
}

func errAnalyzeFileNotProvided() error {
	err := ErrDesignFileNotProvided()
	var mErr *meshkiterrors.Error
	if errors.As(err, &mErr) {
		mErr.LongDescription = []string{"Local design file path isn't specified"}
		mErr.ProbableCause = []string{"The '-f' flag is missing or empty in the 'mesheryctl design analyze' command"}
		mErr.SuggestedRemediation = []string{
			"Provide the path to a local Meshery design file using the '-f' flag.",
			"Usage: mesheryctl design analyze -f <design> [-o table|json|yaml]\nExample: mesheryctl design analyze -f ./my-design.yaml",
		}
	}
	return err
}

func errAnalyzeUnsupportedFormat(format string) error {
	err := display.ErrUnsupportedFormat(format)
	var mErr *meshkiterrors.Error
	if errors.As(err, &mErr) {
		mErr.SuggestedRemediation = []string{"Specify a supported output format. Choices are 'table', 'json', or 'yaml'."}
	}
	return err
}

func init() {
	analyzeDesignCmd.Flags().StringVarP(&designAnalyzeFlagsProvided.File, "file", "f", "", "Path to a local Meshery design file (YAML or JSON)")
	analyzeDesignCmd.Flags().StringVarP(&designAnalyzeFlagsProvided.OutputFormat, "output-format", "o", "table", "Output format [table|json|yaml]")
	analyzeDesignCmd.Flags().BoolVar(&designAnalyzeFlagsProvided.Evaluate, "evaluate", false, "Evaluate relationships via Meshery Server in memory before analysis (does not modify the file)")
}
