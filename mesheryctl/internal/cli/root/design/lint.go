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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/gofrs/uuid"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models/pattern/core"
	"github.com/meshery/meshery/server/models/pattern/jsonschema"
	"github.com/meshery/meshery/server/models/pattern/stages"
	"github.com/meshery/schemas/models/v1beta2/relationship"
	designv1beta3 "github.com/meshery/schemas/models/v1beta3/design"
	"github.com/spf13/cobra"
)

const (
	lintSeverityError   = "error"
	lintSeverityWarning = "warning"
)

// errLintFailed is returned after the findings are printed, so the command
// exits non-zero and can gate CI.
var errLintFailed = errors.New("design lint failed")

type lintDesignFlags struct {
	OutputFormat string `json:"output-format" validate:"required,oneof=text json"`
	Strict       bool   `json:"strict"        validate:"boolean"`
	ModelsDir    string `json:"models-dir"    validate:"omitempty"`
}

var lintFlags = lintDesignFlags{OutputFormat: "text"}

// lintFinding is one problem in a design. Path is a JSON pointer into the
// design file.
type lintFinding struct {
	Severity string `json:"severity"`
	Rule     string `json:"rule"`
	Path     string `json:"path"`
	Message  string `json:"message"`
}

type lintReport struct {
	File     string `json:"file"`
	Errors   int    `json:"errors"`
	Warnings int    `json:"warnings"`
	// ComponentsWithoutSchema counts components that embed no schema and have
	// none in --models-dir, so their configuration was not checked.
	ComponentsWithoutSchema int           `json:"componentsWithoutSchema"`
	Findings                []lintFinding `json:"findings"`
}

func (r *lintReport) add(severity, rule, path, format string, args ...any) {
	r.Findings = append(r.Findings, lintFinding{Severity: severity, Rule: rule, Path: path, Message: fmt.Sprintf(format, args...)})
	if severity == lintSeverityError {
		r.Errors++
	} else {
		r.Warnings++
	}
}

var lintCmd = &cobra.Command{
	Use:   "lint [file]",
	Short: "Check a design file for problems without a Meshery Server",
	Long: `Check a design file for problems before applying it. The checks run offline and
need no Meshery Server:

  - every $(#ref...) value resolves, as the server resolves them before it validates
  - each component has an id, a kind and a model, and no two components share an id
  - a component's configuration matches the schema embedded in the design
  - every relationship selector id names a component in the design
  - no two components of the same kind share a name (warning)

With --models-dir, each component's kind, model and apiVersion must also exist in
that directory of model definitions, laid out like models/ in the Meshery
repository. The configuration is then checked against the schema found there
instead of the embedded one, as the server does.

Components that have no schema are counted and skipped by the schema check.
The command exits 1 when any error is found, and also on warnings with --strict.`,
	Example: `
// Lint a design file
mesheryctl design lint design.yaml

// Print the findings as JSON, for CI
mesheryctl design lint design.yaml --output-format json

// Fail on warnings too
mesheryctl design lint design.yaml --strict

// Also check that every component is defined in a local models directory
mesheryctl design lint design.yaml --models-dir ./models
`,
	Args: cobra.ExactArgs(1),
	PreRunE: func(cmd *cobra.Command, args []string) error {
		lintFlags.OutputFormat = strings.ToLower(strings.TrimSpace(lintFlags.OutputFormat))
		return mesheryctlflags.ValidateCmdFlags(cmd, &lintFlags)
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		content, err := os.ReadFile(args[0])
		if err != nil {
			return utils.ErrFileRead(err)
		}
		pf, err := core.NewPatternFile(content)
		if err != nil {
			return ErrParseDesignFile(err)
		}

		var registry *lintRegistry
		if lintFlags.ModelsDir != "" {
			if registry, err = newLintRegistry(lintFlags.ModelsDir); err != nil {
				return err
			}
		}

		report := lintDesign(&pf, registry)
		report.File = args[0]
		if err := writeLintReport(cmd.OutOrStdout(), report, lintFlags.OutputFormat); err != nil {
			return err
		}
		if report.Errors > 0 || (lintFlags.Strict && report.Warnings > 0) {
			return fmt.Errorf("%w: %d error(s), %d warning(s)", errLintFailed, report.Errors, report.Warnings)
		}
		return nil
	},
}

func init() {
	lintCmd.Flags().StringVarP(&lintFlags.OutputFormat, "output-format", "o", "text", "(optional) format to display in [text|json]")
	lintCmd.Flags().BoolVar(&lintFlags.Strict, "strict", false, "(optional) exit 1 on warnings too")
	lintCmd.Flags().StringVar(&lintFlags.ModelsDir, "models-dir", "", "(optional) directory of model definitions that components must exist in")
}

// lintDesign runs the offline checks. Findings are in design order:
// components first, then relationships. A nil registry skips the check that
// components are defined.
func lintDesign(pf *designv1beta3.PatternFile, registry *lintRegistry) lintReport {
	report := lintReport{Findings: []lintFinding{}}

	// Resolve $(#ref...) values first, as the server's Filler stage does
	// before its Validator, so a valid reference is not checked as raw text.
	if err := resolveReferences(pf); err != nil {
		report.add(lintSeverityError, "reference", "", "%s", err)
	}

	componentIDs := map[uuid.UUID]int{}
	// Keyed by the pair, so a kind or name containing a separator cannot collide.
	type kindName struct{ kind, name string }
	names := map[kindName]int{}
	for i, c := range pf.Components {
		path := fmt.Sprintf("/components/%d", i)
		label := fmt.Sprintf("component %q", c.DisplayName)

		if c.ID == uuid.Nil {
			report.add(lintSeverityError, "missing-field", path+"/id", "%s has no id", label)
		} else if first, seen := componentIDs[c.ID]; seen {
			report.add(lintSeverityError, "duplicate-id", path+"/id", "%s has the same id %s as /components/%d", label, c.ID, first)
		} else {
			componentIDs[c.ID] = i
		}
		if c.Component.Kind == "" {
			report.add(lintSeverityError, "missing-field", path+"/component/kind", "%s has no kind", label)
		} else {
			key := kindName{kind: c.Component.Kind, name: c.DisplayName}
			if first, seen := names[key]; seen {
				report.add(lintSeverityWarning, "duplicate-name", path+"/displayName", "%s of kind %s has the same name as /components/%d", label, c.Component.Kind, first)
			} else {
				names[key] = i
			}
		}
		modelName, modelVersion := c.ModelReference.Name, c.ModelReference.Model.Version
		if c.Model != nil && c.Model.Name != "" {
			modelName, modelVersion = c.Model.Name, c.Model.Model.Version
		}
		if modelName == "" {
			report.add(lintSeverityError, "missing-field", path+"/model", "%s has no model", label)
		}
		if registry != nil && c.Component.Version == "" {
			// The server does not look a component up without one.
			report.add(lintSeverityError, "missing-field", path+"/component/version", "%s has no apiVersion", label)
		}

		schema, schemaSource := c.Component.Schema, "embedded"
		hasSchema := schema != ""
		if registry != nil && c.Component.Kind != "" && modelName != "" {
			definition, found := lintRegistration(&report, registry, path, label, lintComponentRef{
				model: modelName, modelVersion: modelVersion, kind: c.Component.Kind, apiVersion: c.Component.Version,
			})
			// The server validates against the registered definition, so its
			// schema wins over an embedded one. When it is empty, the server
			// skips an annotation but fails to load it for anything else.
			if found {
				schema, schemaSource = definition.Component.Schema, "registered"
				hasSchema = schema != "" || !definition.Metadata.IsAnnotation
			}
		}
		if !hasSchema {
			report.ComponentsWithoutSchema++
			continue
		}
		lintConfiguration(&report, path, label, schemaSource, schema, c.Configuration)
	}

	for i, r := range pf.Relationships {
		if r == nil || r.Selectors == nil {
			continue
		}
		label := fmt.Sprintf("relationship %s (%s/%s/%s)", r.ID, r.Kind, r.RelationshipType, r.SubType)
		for s, set := range *r.Selectors {
			path := fmt.Sprintf("/relationships/%d/selectors/%d", i, s)
			lintSelectorItems(&report, componentIDs, label, path+"/allow/from", set.Allow.From)
			lintSelectorItems(&report, componentIDs, label, path+"/allow/to", set.Allow.To)
			if set.Deny != nil {
				lintSelectorItems(&report, componentIDs, label, path+"/deny/from", set.Deny.From)
				lintSelectorItems(&report, componentIDs, label, path+"/deny/to", set.Deny.To)
			}
		}
	}
	return report
}

// resolveReferences fills the design's $(#ref...) values in place with the
// server's own Filler stage, and returns the references it cannot resolve.
func resolveReferences(pf *designv1beta3.PatternFile) error {
	var resolveErr error
	data := &stages.Data{Pattern: pf}
	stages.Filler(true)(data, nil, func(_ *stages.Data, err error) {
		resolveErr = err
	})
	for _, c := range pf.Components {
		data.RestoreReferenceTypes(c, c.Component.Schema)
	}
	return resolveErr
}

// lintConfiguration validates a component's configuration against its
// embedded or registered schema, the same way the server validates it against
// the registered definition before a deploy.
func lintConfiguration(report *lintReport, path, label, schemaSource, schema string, configuration map[string]interface{}) {
	config, err := json.Marshal(configuration)
	if err != nil {
		report.add(lintSeverityError, "schema", path+"/configuration", "%s: configuration cannot be encoded as JSON: %s", label, err)
		return
	}
	err = jsonschema.ValidateBytes(context.Background(), []byte(schema), config)
	var invalid *jsonschema.ValidationError
	switch {
	case err == nil:
	case errors.As(err, &invalid):
		for _, problem := range invalid.Problems {
			report.add(lintSeverityError, "schema", path+"/configuration", "%s: %s", label, problem)
		}
	case errors.Is(err, jsonschema.ErrSchemaCreate):
		report.add(lintSeverityWarning, "schema", path+"/component/schema", "%s: the %s schema cannot be loaded, so the configuration was not checked: %s", label, schemaSource, err)
	default:
		report.add(lintSeverityError, "schema", path+"/configuration", "%s: %s", label, err)
	}
}

func lintSelectorItems(report *lintReport, componentIDs map[uuid.UUID]int, label, path string, items []relationship.SelectorItem) {
	for j, item := range items {
		if item.ID == nil || *item.ID == uuid.Nil {
			continue
		}
		if _, ok := componentIDs[*item.ID]; !ok {
			report.add(lintSeverityError, "dangling-relationship", fmt.Sprintf("%s/%d/id", path, j), "%s references component %s, which is not in the design", label, *item.ID)
		}
	}
}

func writeLintReport(w io.Writer, report lintReport, format string) error {
	if format == "json" {
		out, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return utils.ErrMarshal(err)
		}
		_, err = fmt.Fprintln(w, string(out))
		return err
	}

	var b strings.Builder
	if len(report.Findings) == 0 {
		fmt.Fprintf(&b, "%s: no issues found\n", report.File)
	} else {
		fmt.Fprintf(&b, "%s: %d error(s), %d warning(s)\n", report.File, report.Errors, report.Warnings)
		for _, f := range report.Findings {
			fmt.Fprintf(&b, "  %-7s %s: %s\n    at %s\n", f.Severity, f.Rule, f.Message, f.Path)
		}
	}
	if report.ComponentsWithoutSchema > 0 {
		fmt.Fprintf(&b, "%d component(s) have no schema, so their configuration was not checked.\n", report.ComponentsWithoutSchema)
	}
	_, err := io.WriteString(w, b.String())
	return err
}
