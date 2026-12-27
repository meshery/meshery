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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/google/uuid"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/pattern/core"
	patternutils "github.com/meshery/meshery/server/models/pattern/utils"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"
)

type diffDesignFlags struct {
	File         string `json:"file"          validate:"omitempty,filepath"`
	Against      string `json:"against"       validate:"omitempty"`
	Evaluated    bool   `json:"evaluated"`
	IgnoreLayout bool   `json:"ignore-layout"`
	IgnoreIDs    bool   `json:"ignore-ids"`
	OutputFormat string `json:"output-format" validate:"required,oneof=text json yaml"`
	ExitCode     bool   `json:"exit-code"`
}

var (
	diffFlags = &diffDesignFlags{}

	// errDiffFound signals that --exit-code is enabled and differences were detected.
	// The diff itself has already been printed, so RunE exits 1 without printing an error.
	errDiffFound = errors.New("differences found")

	// diffExit is replaced in tests so --exit-code can be verified without exiting go test.
	diffExit = os.Exit
)

var diffCmd = &cobra.Command{
	Use:   "diff [left-file] [right-file]",
	Short: "Semantically compare two designs",
	Long: `Compare two Meshery designs semantically in one of three modes:
  1. Local vs local (offline, no Meshery Server required):
     mesheryctl design diff <left-file> <right-file>
  2. Local vs saved design on Meshery Server (by ID or exact name):
     mesheryctl design diff -f <file> --against <design-id-or-name>
  3. Policy evaluation preview (pre- vs post-evaluation):
     mesheryctl design diff -f <file> --evaluated`,
	Example: `
// Compare two local design files offline
mesheryctl design diff v1.yaml v2.yaml

// Ignore UI layout coordinates and generated UUIDs
mesheryctl design diff v1.yaml v2.yaml --ignore-layout --ignore-ids

// Compare a local file against a saved design by name or ID
mesheryctl design diff -f design.yaml --against my-design
mesheryctl design diff -f design.yaml --against 12345678-abcd-4ef0-8123-123456789012

// Preview what Meshery's policy engine will change during evaluation
mesheryctl design diff -f design.yaml --evaluated

// Emit JSON and return exit code 1 when differences exist (for CI)
mesheryctl design diff v1.yaml v2.yaml --output-format json --exit-code
`,
	Args: cobra.MaximumNArgs(2),
	PreRunE: func(cmd *cobra.Command, args []string) error {
		// Normalize case before oneof validation (matches evaluate.go).
		diffFlags.OutputFormat = strings.ToLower(strings.TrimSpace(diffFlags.OutputFormat))
		if err := mesheryctlflags.ValidateCmdFlags(cmd, diffFlags); err != nil {
			return err
		}
		return validateDiffMode(args, diffFlags)
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		err := runDiff(cmd, args)
		if errors.Is(err, errDiffFound) {
			diffExit(1)
			return nil
		}
		return err
	},
}

func validateDiffMode(args []string, flags *diffDesignFlags) error {
	usage := "Usage:\n" +
		"  mesheryctl design diff <left-file> <right-file>\n" +
		"  mesheryctl design diff -f <file> --against <design-id-or-name>\n" +
		"  mesheryctl design diff -f <file> --evaluated"

	hasFile := strings.TrimSpace(flags.File) != ""
	hasAgainst := strings.TrimSpace(flags.Against) != ""
	hasEvaluated := flags.Evaluated

	if hasAgainst && hasEvaluated {
		return utils.ErrInvalidArgument(fmt.Errorf("--against and --evaluated cannot be used together\n\n%s", usage))
	}

	// Mode 2 or Mode 3: requires -f and no positional args.
	if hasAgainst || hasEvaluated {
		if !hasFile {
			return utils.ErrInvalidArgument(fmt.Errorf("-f/--file is required when using --against or --evaluated\n\n%s", usage))
		}
		if len(args) > 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("positional file arguments cannot be combined with --against or --evaluated\n\n%s", usage))
		}
		return nil
	}

	// Mode 1 (offline local vs local): requires exactly two positional args and no -f.
	if hasFile {
		return utils.ErrInvalidArgument(fmt.Errorf("-f/--file must be used with either --against or --evaluated\n\n%s", usage))
	}
	if len(args) != 2 {
		return utils.ErrInvalidArgument(fmt.Errorf("expected two design files for local diff, got %d\n\n%s", len(args), usage))
	}
	return nil
}

func runDiff(cmd *cobra.Command, args []string) error {
	var (
		leftSource, rightSource string
		leftDesign, rightDesign pattern.PatternFile
		err                     error
	)

	switch {
	case !diffFlags.Evaluated && strings.TrimSpace(diffFlags.Against) == "":
		// Mode 1: local vs local - fully offline, never loads meshconfig.
		leftSource, rightSource = args[0], args[1]
		leftDesign, err = readDesignFromFile(leftSource)
		if err != nil {
			return err
		}
		rightDesign, err = readDesignFromFile(rightSource)
		if err != nil {
			return err
		}

	case strings.TrimSpace(diffFlags.Against) != "":
		// Mode 2: local vs saved design on Meshery Server.
		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}
		baseURL := mctlCfg.GetBaseMesheryURL()

		leftSource = diffFlags.File
		leftDesign, err = readDesignFromFile(leftSource)
		if err != nil {
			return err
		}

		target := strings.TrimSpace(diffFlags.Against)
		rightDesign, rightSource, err = fetchDesignByIDOrName(baseURL, target)
		if err != nil {
			return err
		}

	case diffFlags.Evaluated:
		// Mode 3: pre- vs post-policy evaluation preview.
		leftSource = diffFlags.File
		leftDesign, err = readDesignFromFile(leftSource)
		if err != nil {
			return err
		}

		evalResp, err := sendEvaluationRequest(leftDesign)
		if err != nil {
			return err
		}
		rightDesign = evalResp.Design
		rightSource = leftSource + " (evaluated)"
	}

	result, err := diffDesigns(leftSource, leftDesign, rightSource, rightDesign, DiffOptions{
		IgnoreLayout: diffFlags.IgnoreLayout,
		IgnoreIDs:    diffFlags.IgnoreIDs,
	})
	if err != nil {
		return utils.ErrMarshal(err)
	}

	if err := writeDiffOutput(cmd.OutOrStdout(), result, diffFlags.OutputFormat); err != nil {
		return err
	}

	if diffFlags.ExitCode && result.HasChanges {
		return errDiffFound
	}
	return nil
}

// fetchDesignByIDOrName fetches a saved design directly when target is a UUID,
// otherwise pages through /api/pattern?search=<target> to find an exact name match.
func fetchDesignByIDOrName(baseURL, target string) (pattern.PatternFile, string, error) {
	if _, err := uuid.Parse(target); err == nil {
		pf, err := fetchDesignByID(baseURL, target)
		if err != nil {
			return pattern.PatternFile{}, "", err
		}
		return pf, "server:" + target, nil
	}

	patternURL := baseURL + "/api/pattern"
	fetchPage := func(page uint) (*models.PatternsAPIResponse, error) {
		params := url.Values{}
		params.Set("populate", "pattern_file")
		params.Set("search", target)
		if page > 0 {
			params.Set("page", strconv.FormatUint(uint64(page), 10))
		}
		req, err := utils.NewRequest("GET", patternURL+"?"+params.Encode(), nil)
		if err != nil {
			return nil, err
		}
		resp, err := utils.MakeRequest(req)
		if err != nil {
			return nil, err
		}
		defer func() { _ = resp.Body.Close() }()

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, utils.ErrReadFromBody(err)
		}

		var response models.PatternsAPIResponse
		if err := json.Unmarshal(body, &response); err != nil {
			return nil, utils.ErrInvalidAPIResponse(err)
		}
		return &response, nil
	}

	allPatterns, err := fetchAllPatternPages(fetchPage)
	if err != nil {
		return pattern.PatternFile{}, "", err
	}

	matches := exactNameMatches(allPatterns, target)
	if len(matches) == 0 {
		return pattern.PatternFile{}, "", ErrDesignNotFound(target)
	}

	selected := matches[0]
	if len(matches) > 1 {
		if diffFlags.OutputFormat == "json" || diffFlags.OutputFormat == "yaml" {
			ids := make([]string, 0, len(matches))
			for _, m := range matches {
				ids = append(ids, utils.FormatUUID(m.ID, "unknown"))
			}
			return pattern.PatternFile{}, "", utils.ErrInvalidArgument(fmt.Errorf(
				"multiple designs found with name %q (IDs: %s); pass a design ID to --against when using --output-format %s",
				target, strings.Join(ids, ", "), diffFlags.OutputFormat,
			))
		}
		idx, err := multiplePatternsConfirmation(matches)
		if err != nil {
			return pattern.PatternFile{}, "", utils.ErrInvalidArgument(fmt.Errorf("no design selected: %w", err))
		}
		selected = matches[idx]
	}

	pf, err := parsePatternString(selected.PatternFile)
	if err != nil {
		return pattern.PatternFile{}, "", err
	}
	return pf, "server:" + selected.Name, nil
}

func parsePatternString(raw string) (pattern.PatternFile, error) {
	pf, err := core.NewPatternFile([]byte(raw))
	if err != nil {
		return pattern.PatternFile{}, ErrParseDesignFile(err)
	}
	bridged, err := patternutils.PatternV1beta3ToV1beta1(&pf)
	if err != nil {
		return pattern.PatternFile{}, ErrParseDesignFile(err)
	}
	if bridged == nil {
		return pattern.PatternFile{}, ErrParseDesignFile(errors.New("bridged pattern file is nil"))
	}
	return *bridged, nil
}

func writeDiffOutput(w io.Writer, d *DesignDiff, format string) error {
	switch format {
	case "json":
		b, err := json.MarshalIndent(d, "", "  ")
		if err != nil {
			return utils.ErrMarshal(err)
		}
		_, err = fmt.Fprintln(w, string(b))
		return err
	case "yaml":
		b, err := yaml.Marshal(d)
		if err != nil {
			return utils.ErrMarshal(err)
		}
		_, err = w.Write(b)
		return err
	default:
		return writeDiffText(w, d)
	}
}

func init() {
	diffCmd.Flags().SetNormalizeFunc(func(f *pflag.FlagSet, name string) pflag.NormalizedName {
		return pflag.NormalizedName(strings.ToLower(name))
	})

	diffCmd.Flags().StringVarP(&diffFlags.File, "file", "f", "", "Path to local design file (used with --against or --evaluated)")
	diffCmd.Flags().StringVar(&diffFlags.Against, "against", "", "Saved design ID or name on Meshery Server to compare against")
	diffCmd.Flags().BoolVar(&diffFlags.Evaluated, "evaluated", false, "Compare the local design against its policy-evaluated result")
	diffCmd.Flags().BoolVar(&diffFlags.IgnoreLayout, "ignore-layout", false, "Ignore UI layout fields such as styles.position, x, y, and whiteboardData")
	diffCmd.Flags().BoolVar(&diffFlags.IgnoreIDs, "ignore-ids", false, "Ignore generated UUIDs on designs, components, relationships, and models")
	diffCmd.Flags().StringVar(&diffFlags.OutputFormat, "output-format", "text", "Output format [text|json|yaml]")
	diffCmd.Flags().BoolVar(&diffFlags.ExitCode, "exit-code", false, "Exit with status 1 if differences are found (command errors also exit 1; inspect output or hasChanges in JSON/YAML to distinguish)")
}
