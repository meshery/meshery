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
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/policies/security"
	"github.com/spf13/cobra"
)

type cmdDesignAnalyzeFlags struct {
	File         string
	OutputFormat string
}

var designAnalyzeFlagsProvided cmdDesignAnalyzeFlags

var analyzeDesignCmd = &cobra.Command{
	Use:   "analyze",
	Short: "Run offline security checks on a design",
	Long: `Run offline pre-deploy security analysis on a local Meshery design file without connecting to Meshery Server or a Kubernetes cluster.

Currently runs rule SEC-RBAC-001 (wildcard RBAC permissions on Roles and ClusterRoles).

Exits 0 when no findings are reported and non-zero when one or more findings are detected or the command fails.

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
		format := strings.ToLower(strings.TrimSpace(designAnalyzeFlagsProvided.OutputFormat))
		if format == "table" {
			return nil
		}
		_, err := (&display.OutputFormatterFactory[security.Report]{}).New(designAnalyzeFlagsProvided.OutputFormat, security.Report{})
		return err
	},
	RunE: func(cmd *cobra.Command, _ []string) error {
		filePath := strings.TrimSpace(designAnalyzeFlagsProvided.File)
		if filePath == "" {
			return ErrDesignFileNotProvided()
		}

		raw, err := os.ReadFile(filePath)
		if err != nil {
			return utils.ErrFileRead(err)
		}
		if strings.TrimSpace(string(raw)) == "" {
			return ErrInvalidDesignFile(errors.New("design file is empty"))
		}

		pf, err := parsePatternForDeploy(string(raw))
		if err != nil {
			return ErrParseDesignFile(err)
		}
		if pf == nil || len(pf.Components) == 0 {
			return ErrInvalidDesignFile(errors.New("design contains no components; expected a Meshery design file with at least one component"))
		}

		report := security.Analyze(*pf)
		if err := renderAnalysisReport(cmd.OutOrStdout(), designAnalyzeFlagsProvided.OutputFormat, report); err != nil {
			return err
		}

		if len(report.Findings) > 0 {
			cmd.SilenceUsage = true
			return ErrDesignAnalysisFindings(len(report.Findings))
		}
		return nil
	},
}

func renderAnalysisReport(out io.Writer, format string, report security.Report) error {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "table":
		if len(report.Findings) == 0 {
			_, err := fmt.Fprintln(out, "No security findings.")
			return err
		}
		tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		if _, err := fmt.Fprintln(tw, "RULE\tSEVERITY\tSCOPE\tBLAST RADIUS\tPATH"); err != nil {
			return err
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
				return err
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
			return err
		}
		if len(remediations) > 0 {
			if _, err := fmt.Fprintln(out, "\nRemediations:"); err != nil {
				return err
			}
			for _, r := range remediations {
				if _, err := fmt.Fprintf(out, "- %s: %s\n", r.ruleID, r.text); err != nil {
					return err
				}
			}
		}
		return nil
	default:
		formatter, err := (&display.OutputFormatterFactory[security.Report]{}).New(format, report)
		if err != nil {
			return err
		}
		return formatter.WithOutput(out).Display()
	}
}

func init() {
	analyzeDesignCmd.Flags().StringVarP(&designAnalyzeFlagsProvided.File, "file", "f", "", "Path to a local Meshery design file (YAML or JSON)")
	analyzeDesignCmd.Flags().StringVarP(&designAnalyzeFlagsProvided.OutputFormat, "output-format", "o", "table", "Output format [table|json|yaml]")
}
