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
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/ghodss/yaml"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models/pattern/core"
	patternutils "github.com/meshery/meshery/server/models/pattern/utils"
	encoding "github.com/meshery/meshkit/encoding"
	meshkitutils "github.com/meshery/meshkit/utils"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type evaluateDesignFlag struct {
	File         string `json:"file"          validate:"omitempty,filepath"`
	OutputFile   string `json:"output"        validate:"required"`
	OutputFormat string `json:"output-format" validate:"required,oneof=json yaml"`
	Explain      bool   `json:"explain"       validate:"boolean"`
}

var evaluateFlags = &evaluateDesignFlag{}

var evaluateCmd = &cobra.Command{
	Use:   "evaluate [ID]",
	Short: "Evaluate a design",
	Long: `Evaluate a design by running relationship evaluation policies.
The evaluated design is saved to the specified output file while an overview
of evaluation actions is printed to the terminal. Use --explain to also print
why relationships were removed or not matched.`,
	Example: `
// Evaluate a design from a file and save the result
mesheryctl design evaluate -f design.yaml -o evaluated-design.yaml

// Evaluate a design by ID
mesheryctl design evaluate 12345678-abcd-efgh-ijkl-123456789012 -o result.yaml

// Evaluate and save as JSON
mesheryctl design evaluate -f design.yaml --output-format json -o evaluated-design.json

// Show why relationships were removed or not matched
mesheryctl design evaluate -f design.yaml -o evaluated-design.yaml --explain
	`,
	Args: cobra.MaximumNArgs(1),
	PreRunE: func(cmd *cobra.Command, args []string) error {
		// The output format is case-insensitive, as in the rest of the CLI;
		// the oneof tag below is not, so normalize the value first.
		evaluateFlags.OutputFormat = strings.ToLower(strings.TrimSpace(evaluateFlags.OutputFormat))
		if err := mesheryctlflags.ValidateCmdFlags(cmd, evaluateFlags); err != nil {
			return err
		}

		// Require exactly one of -f or positional ID
		if evaluateFlags.File == "" && len(args) == 0 {
			return ErrEvaluateDesign()
		}
		if evaluateFlags.File != "" && len(args) > 0 {
			return ErrEvaluateDesign()
		}

		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}

		baseURL := mctlCfg.GetBaseMesheryURL()

		var designPayload pattern.PatternFile

		if evaluateFlags.File != "" {
			designPayload, err = readDesignFromFile(evaluateFlags.File)
			if err != nil {
				return err
			}
		} else {
			designPayload, err = fetchDesignByID(baseURL, args[0])
			if err != nil {
				return err
			}
		}

		evalResponse, err := sendEvaluationRequestWithContext(cmd.Context(), designPayload, evaluateFlags.Explain)
		if err != nil {
			return err
		}

		if err := saveEvaluatedDesign(evalResponse.Design, evaluateFlags.OutputFile, evaluateFlags.OutputFormat); err != nil {
			return err
		}

		printActionsOverview(evalResponse)
		if evaluateFlags.Explain {
			printRelationshipReasons(evalResponse.Trace.PolicyActions)
		}

		return nil
	},
}

func readDesignFromFile(filePath string) (pattern.PatternFile, error) {
	content, err := os.ReadFile(filePath)
	if err != nil {
		return pattern.PatternFile{}, utils.ErrFileRead(err)
	}
	if err := ensureSingleDesignContent(content); err != nil {
		return pattern.PatternFile{}, err
	}

	pf, err := core.NewPatternFile(content)
	if err != nil {
		return pattern.PatternFile{}, ErrParseDesignFile(err)
	}
	// core.NewPatternFile returns a v1beta3/design.PatternFile, but the
	// evaluation engine (EvaluationRequest/EvaluationResponse) is a documented
	// v1beta1/pattern carve-out, so bridge it back to v1beta1.
	bridged, err := patternutils.PatternV1beta3ToV1beta1(&pf)
	if err != nil {
		return pattern.PatternFile{}, ErrParseDesignFile(err)
	}
	if bridged == nil {
		return pattern.PatternFile{}, ErrParseDesignFile(errors.New("bridged pattern file is nil"))
	}
	return *bridged, nil
}

// defaultEvaluateTimeout bounds the end-to-end design evaluation HTTP request
// (waiting for response headers and reading the response body).
const defaultEvaluateTimeout = 60 * time.Second

func sendEvaluationRequestWithContext(parentCtx context.Context, designPayload pattern.PatternFile, explain bool) (*pattern.EvaluationResponse, error) {
	return postEvaluationRequestWithContext(parentCtx, designPayload, explain, true, defaultEvaluateTimeout)
}

func postEvaluationRequest(designPayload pattern.PatternFile, explain bool, showSpinner bool) (*pattern.EvaluationResponse, error) {
	return postEvaluationRequestWithContext(context.Background(), designPayload, explain, showSpinner, defaultEvaluateTimeout)
}

func postEvaluationRequestWithContext(parentCtx context.Context, designPayload pattern.PatternFile, explain bool, showSpinner bool, timeout time.Duration) (*pattern.EvaluationResponse, error) {
	if parentCtx == nil {
		parentCtx = context.Background()
	}

	if timeout <= 0 {
		timeout = defaultEvaluateTimeout
	}
	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	evalReq := pattern.EvaluationRequest{
		Design: designPayload,
	}
	if explain {
		evalReq.Options = &pattern.Options{EnableTrace: &explain}
	}

	payloadBytes, err := json.Marshal(evalReq)
	if err != nil {
		return nil, utils.ErrMarshal(err)
	}

	var resp *http.Response
	if showSpinner {
		s := utils.CreateDefaultSpinner("Evaluating design", "")
		s.Start()
		resp, err = api.AddWithContext(ctx, "api/registry/relationships/evaluate", bytes.NewBuffer(payloadBytes), nil)
		s.Stop()
	} else {
		resp, err = api.AddWithContext(ctx, "api/registry/relationships/evaluate", bytes.NewBuffer(payloadBytes), nil)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, utils.ErrReadFromBody(fmt.Errorf("design evaluation response timed out after %s: %w", timeout, context.DeadlineExceeded))
		}
		return nil, utils.ErrReadFromBody(err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, ErrEvaluateDesignResponse(fmt.Errorf("server returned status %d: %s", resp.StatusCode, string(body)))
	}

	var evalResponse pattern.EvaluationResponse
	if err := json.Unmarshal(body, &evalResponse); err != nil {
		return nil, utils.ErrUnmarshal(err)
	}

	return &evalResponse, nil
}

func saveEvaluatedDesign(design pattern.PatternFile, outputFile string, format string) error {
	content, err := encoding.Marshal(design)
	if err == nil && format != "json" {
		// Schema types keep open-ended keys (styles.x, metadata.whiteboardData, ...) in
		// AdditionalProperties, which only their MarshalJSON writes; yaml.v3 skips them.
		// encoding/json leaves U+007F-U+009F, U+FFFE and U+FFFF raw (only possible inside
		// strings); the YAML reader folds U+0085 to a space and rejects the rest, so escape them.
		var escaped bytes.Buffer
		for _, r := range string(content) {
			if (r >= 0x7f && r <= 0x9f) || r == 0xfffe || r == 0xffff {
				fmt.Fprintf(&escaped, `\u%04x`, r)
			} else {
				escaped.WriteRune(r)
			}
		}
		content, err = yaml.JSONToYAML(escaped.Bytes())
	}
	if err != nil {
		return utils.ErrMarshal(err)
	}

	if err := meshkitutils.WriteToFile(outputFile, string(content)); err != nil {
		return err
	}

	utils.Log.Infof("Evaluated design saved to %s", outputFile)
	return nil
}

func printActionsOverview(evalResponse *pattern.EvaluationResponse) {
	if len(evalResponse.Actions) == 0 {
		utils.Log.Info("Evaluation completed. No changes were needed, the design is already up to date.")
		return
	}

	if evalResponse.Timestamp != nil {
		utils.Log.Infof("Evaluation completed at %s", evalResponse.Timestamp.Format("2006-01-02 15:04:05 MST"))
	} else {
		utils.Log.Info("Evaluation completed")
	}
	utils.Log.Infof("Total actions: %d\n", len(evalResponse.Actions))

	// Group actions by operation type
	groups := groupActionsByOp(evalResponse.Actions)

	// Display order for action categories
	displayOrder := []struct {
		op    string
		label string
	}{
		{"add_component", "Components Added"},
		{"delete_component", "Components Removed"},
		{"update_component", "Components Updated"},
		{"update_component_configuration", "Component Configurations Updated"},
		{"remove_component_configuration", "Component Configurations Removed"},
		{"add_relationship", "Relationships Added"},
		{"delete_relationship", "Relationships Removed"},
		{"update_relationship", "Relationships Updated"},
	}

	for _, entry := range displayOrder {
		actions, ok := groups[entry.op]
		if !ok || len(actions) == 0 {
			continue
		}
		printActionGroup(entry.label, entry.op, actions)
	}

	// Print any unknown operation types not covered above
	known := map[string]bool{
		"add_component":                  true,
		"delete_component":               true,
		"update_component":               true,
		"update_component_configuration": true,
		"remove_component_configuration": true,
		"add_relationship":               true,
		"delete_relationship":            true,
		"update_relationship":            true,
	}
	for op, actions := range groups {
		if !known[op] {
			printActionGroup(op, op, actions)
		}
	}
}

// printRelationshipReasons prints why relationships were removed or not
// matched, one line each, as worded by the server.
func printRelationshipReasons(reasons []string) {
	if len(reasons) == 0 {
		utils.Log.Info("The server reported no removed or unmatched relationships.")
		return
	}
	fmt.Printf("Relationship Reasons (%d)\n", len(reasons))
	fmt.Println(strings.Repeat("-", 40))
	for _, reason := range reasons {
		fmt.Printf("  %s\n", reason)
	}
	fmt.Println()
}

func groupActionsByOp(actions []pattern.Action) map[string][]pattern.Action {
	groups := make(map[string][]pattern.Action)
	for _, a := range actions {
		groups[a.Op] = append(groups[a.Op], a)
	}
	return groups
}

func printActionGroup(label, op string, actions []pattern.Action) {
	fmt.Printf("%s (%d)\n", label, len(actions))
	fmt.Println(strings.Repeat("-", 40))

	for _, action := range actions {
		switch op {
		case "add_component":
			printAddComponentAction(action)
		case "delete_component":
			printDeleteComponentAction(action)
		case "update_component", "update_component_configuration":
			printUpdateComponentAction(action)
		case "remove_component_configuration":
			printRemoveComponentConfigurationAction(action)
		case "add_relationship":
			printAddRelationshipAction(action)
		case "delete_relationship":
			printDeleteRelationshipAction(action)
		case "update_relationship":
			printUpdateRelationshipAction(action)
		default:
			printGenericAction(action)
		}
	}
	fmt.Println()
}

// printAddComponentAction prints an added component, leaving out a display
// name the server did not send.
func printAddComponentAction(action pattern.Action) {
	kind, displayName := extractComponentInfo(action.Value["item"])
	switch {
	case kind != "" && displayName != "":
		fmt.Printf("  + %s %q\n", kind, displayName)
	case kind != "":
		fmt.Printf("  + %s\n", kind)
	default:
		fmt.Printf("  + component (id: %s)\n", extractID(action.Value))
	}
}

// printDeleteComponentAction prints a removed component. The server sends the
// component as an object in value.component, or only value.id when the
// component is no longer in the design.
func printDeleteComponentAction(action pattern.Action) {
	kind, displayName := extractComponentInfo(action.Value["component"])
	id := extractID(action.Value)
	switch {
	case kind != "" && displayName != "":
		fmt.Printf("  - %s %q (id: %s)\n", kind, displayName, id)
	case kind != "":
		fmt.Printf("  - %s (id: %s)\n", kind, id)
	default:
		fmt.Printf("  - component (id: %s)\n", id)
	}
}

func printUpdateComponentAction(action pattern.Action) {
	id := extractID(action.Value)
	pathStr := formatActionPath(action.Value["path"])
	valStr := formatActionValue(action.Value["value"])
	if valStr != "" {
		fmt.Printf("  ~ component %s: %s -> %s\n", id, pathStr, valStr)
	} else {
		fmt.Printf("  ~ component %s: %s\n", id, pathStr)
	}
}

// printRemoveComponentConfigurationAction prints a setting removed from a
// component. The server sends only the component's id and the setting's path.
func printRemoveComponentConfigurationAction(action pattern.Action) {
	fmt.Printf("  - component %s: %s\n", extractID(action.Value), formatActionPath(action.Value["path"]))
}

func printAddRelationshipAction(action pattern.Action) {
	kind, subType, from, to := extractRelationshipInfo(action.Value["item"])
	if kind == "" {
		fmt.Printf("  + relationship (id: %s)\n", extractID(action.Value))
		return
	}
	fmt.Printf("  + %s relationship from %s to %s\n", relationshipType(kind, subType), from, to)
}

// relationshipType joins kind and subType, as in hierarchical-alias, or
// returns kind alone when the server sent no subType.
func relationshipType(kind, subType string) string {
	if subType == "" {
		return kind
	}
	return kind + "-" + subType
}

// printDeleteRelationshipAction prints a removed relationship. The server sends
// the relationship as an object in value.relationship.
func printDeleteRelationshipAction(action pattern.Action) {
	kind, subType, from, to := extractRelationshipInfo(action.Value["relationship"])
	id := extractID(action.Value)
	if kind == "" {
		fmt.Printf("  - relationship (id: %s)\n", id)
		return
	}
	fmt.Printf("  - %s relationship from %s to %s (id: %s)\n", relationshipType(kind, subType), from, to, id)
}

func printUpdateRelationshipAction(action pattern.Action) {
	id := extractID(action.Value)
	pathStr := formatActionPath(action.Value["path"])
	valStr := formatActionValue(action.Value["value"])
	if valStr != "" {
		fmt.Printf("  ~ relationship %s: %s -> %s\n", id, pathStr, valStr)
	} else {
		fmt.Printf("  ~ relationship %s: %s\n", id, pathStr)
	}
}

func printGenericAction(action pattern.Action) {
	id := extractID(action.Value)
	if id != "" {
		fmt.Printf("  ? %s (id: %s)\n", action.Op, id)
	} else {
		fmt.Printf("  ? %s\n", action.Op)
	}
}

// extractID returns the "id" string from an action's Value map.
func extractID(value map[string]interface{}) string {
	return extractStringField(value, "id")
}

// extractStringField returns a named string field from the value map.
func extractStringField(value map[string]interface{}, key string) string {
	s, _ := value[key].(string)
	return s
}

// extractComponentInfo pulls kind and displayName from a component object, such as an
// add_component action's "item" or a delete_component action's "component" field.
func extractComponentInfo(item interface{}) (kind, displayName string) {
	m, ok := item.(map[string]interface{})
	if !ok {
		return "", ""
	}
	if comp, ok := m["component"].(map[string]interface{}); ok {
		kind = extractStringField(comp, "kind")
	}
	displayName, _ = m["displayName"].(string)
	if displayName == "" {
		displayName, _ = m["display_name"].(string)
	}
	return kind, displayName
}

// extractRelationshipInfo pulls kind, subType, from, and to from a relationship object, such as an
// add_relationship action's "item" or a delete_relationship action's "relationship" field.
func extractRelationshipInfo(item interface{}) (kind, subType, from, to string) {
	m, ok := item.(map[string]interface{})
	if !ok {
		return "", "", "unknown", "unknown"
	}
	kind, _ = m["kind"].(string)
	subType, _ = m["subType"].(string)
	if subType == "" {
		subType, _ = m["sub_type"].(string)
	}
	from = "unknown"
	to = "unknown"

	selectors, ok := m["selectors"].([]interface{})
	if !ok || len(selectors) == 0 {
		return kind, subType, from, to
	}
	selector, ok := selectors[0].(map[string]interface{})
	if !ok {
		return kind, subType, from, to
	}
	allow, ok := selector["allow"].(map[string]interface{})
	if !ok {
		return kind, subType, from, to
	}

	if fromArr, ok := allow["from"].([]interface{}); ok && len(fromArr) > 0 {
		if fromItem, ok := fromArr[0].(map[string]interface{}); ok {
			if k, ok := fromItem["kind"].(string); ok {
				from = k
			}
		}
	}
	if toArr, ok := allow["to"].([]interface{}); ok && len(toArr) > 0 {
		if toItem, ok := toArr[0].(map[string]interface{}); ok {
			if k, ok := toItem["kind"].(string); ok {
				to = k
			}
		}
	}
	return kind, subType, from, to
}

// formatActionPath converts an action path (string or []interface{}) to a dot-separated string.
func formatActionPath(raw interface{}) string {
	switch v := raw.(type) {
	case string:
		return v
	case []interface{}:
		parts := make([]string, 0, len(v))
		for _, p := range v {
			parts = append(parts, fmt.Sprintf("%v", p))
		}
		return strings.Join(parts, ".")
	default:
		return fmt.Sprintf("%v", raw)
	}
}

// formatActionValue returns a quoted string representation of a value for display.
func formatActionValue(raw interface{}) string {
	if raw == nil {
		return ""
	}
	switch v := raw.(type) {
	case string:
		return fmt.Sprintf("%q", v)
	default:
		return fmt.Sprintf("%v", v)
	}
}

func init() {
	evaluateCmd.Flags().SetNormalizeFunc(func(f *pflag.FlagSet, name string) pflag.NormalizedName {
		return pflag.NormalizedName(strings.ToLower(name))
	})

	evaluateCmd.Flags().StringVarP(&evaluateFlags.File, "file", "f", "", "Path to design file")
	evaluateCmd.Flags().StringVarP(&evaluateFlags.OutputFile, "output", "o", "", "Path to save the evaluated design")
	evaluateCmd.Flags().StringVar(&evaluateFlags.OutputFormat, "output-format", "yaml", "Output format for the evaluated design [json|yaml]")
	evaluateCmd.Flags().BoolVar(&evaluateFlags.Explain, "explain", false, "Print why relationships were removed or not matched")
}
