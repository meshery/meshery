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
	"strings"
	"text/tabwriter"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/policies/security"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/v1beta2/component"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

type cmdDesignAnalyzeFlags struct {
	File         string
	OutputFormat string
}

var designAnalyzeFlagsProvided cmdDesignAnalyzeFlags

var analyzeDesignCmd = &cobra.Command{
	SilenceUsage: true,
	Use:          "analyze",
	Short:        "Run offline security checks on a design",
	Long: `Run offline pre-deploy security analysis on a local Meshery design file without connecting to Meshery Server or a Kubernetes cluster.

Runs the pre-deploy security rules in server/policies/security (currently SEC-RBAC-001 and SEC-NET-001).
Analyzes the design file as provided; does not run relationship evaluation or mutators, so unevaluated designs can report clean.

Exits 0 when no findings are reported, 2 when one or more findings are detected, and 1 when the command fails.

Find more information at: https://docs.meshery.io/reference/mesheryctl/design/analyze`,
	Example: `
// Analyze a design file (table output)
mesheryctl design analyze -f ./my-design.yaml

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
		if err := executeAnalyze(cmd.OutOrStdout(), designAnalyzeFlagsProvided.File, designAnalyzeFlagsProvided.OutputFormat); err != nil {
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

	report := security.Analyze(*pf)
	if err := renderAnalysisReport(out, rawFormat, report); err != nil {
		return err
	}

	if len(report.Findings) > 0 {
		return ErrDesignAnalysisFindings(len(report.Findings))
	}
	return nil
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
}
