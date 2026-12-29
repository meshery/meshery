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
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/ghodss/yaml"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	encoding "github.com/meshery/meshkit/encoding"
	"github.com/meshery/meshkit/models/patterns"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	yamlv3 "gopkg.in/yaml.v3"
)

type cmdDesignDeployFlags struct {
	File           string `json:"file" validate:"omitempty,file"`
	SourceType     string `json:"source-type"`
	SkipSave       bool   `json:"skip-save" validate:"boolean"`
	SkipValidation bool   `json:"skip-validation" validate:"boolean"`
}

var (
	designDeployFlags cmdDesignDeployFlags
	designDeployOpts  designDeployOptions
)

var linkDocDesignDeploy = map[string]string{
	"link":    "![pattern-onboard-usage](../../../images/app-onboard.png)",
	"caption": "Usage of mesheryctl design deploy",
}

var deployDesignCmd = &cobra.Command{
	Use:   "deploy",
	Short: "Deploy design",
	Long: `Command will trigger deploy of design.

The --source-type (-s) flag is deprecated and accepted only for backward compatibility:
its value is ignored and the source type is detected automatically. It will be removed in
a future release.

Find more information at: https://docs.meshery.io/reference/mesheryctl/design/deploy`,
	Example: `
// Deploy design by providing file path
mesheryctl design deploy -f [filepath]

// Deploy a saved design by name
mesheryctl design deploy [design-name]

// Deploy a design and wait up to 2 minutes per resource for resources to become ready
mesheryctl design deploy -f [filepath] --wait --wait-timeout 2m

// Preview a deployment using a server-side dry run
mesheryctl design deploy -f [filepath] --dry-run
	`,
	Annotations: linkDocDesignDeploy,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		return mesheryctlflags.GetFlagValidator().Validate(&designDeployFlags)
	},
	Args: func(cmd *cobra.Command, args []string) error {
		designDeployFlags.File = strings.TrimSpace(designDeployFlags.File)
		hasFile := designDeployFlags.File != ""
		hasDesignName := strings.TrimSpace(strings.Join(args, " ")) != ""

		if len(args) > 0 && !hasDesignName {
			return utils.ErrInvalidArgument(fmt.Errorf("design name cannot be empty"))
		}
		if !hasDesignName && !hasFile {
			return ErrDeployDesign()
		}
		if len(args) > 0 && hasFile {
			return utils.ErrInvalidArgument(fmt.Errorf("cannot specify both a design name and the --file flag"))
		}
		return designDeployOpts.validate(cmd)
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		var err error
		var patternFile *pattern.PatternFile

		// By default, the CLI relies on the server to validate component configuration.
		deployURLPath := "api/pattern/deploy"
		if !designDeployFlags.SkipValidation {
			deployURLPath += "?verify=true"
		}
		deployURLPath = designDeployOpts.applyQueryParams(deployURLPath)
		patternURLPath := "api/pattern"

		// pattern name has been passed
		if len(args) > 0 {
			// Merge args to get pattern-name
			patternName := strings.TrimSpace(strings.Join(args, " "))

			// search and fetch patterns with pattern-name
			utils.Log.Debug("Fetching designs")

			fetchPage := func(page uint) (*models.PatternsAPIResponse, error) {
				queryParams := url.Values{}
				queryParams.Set("populate", "pattern_file")
				queryParams.Set("search", patternName)
				if page > 0 {
					queryParams.Set("page", strconv.FormatUint(uint64(page), 10))
				}
				urlPath := fmt.Sprintf("%s?%s", patternURLPath, queryParams.Encode())
				return api.Fetch[models.PatternsAPIResponse](urlPath)
			}

			allPatterns, err := fetchAllPatternPages(fetchPage)
			if err != nil {
				return err
			}

			index := 0
			matches := exactNameMatches(allPatterns, patternName)
			if len(matches) == 0 {
				return ErrDesignNotFound(patternName)
			} else if len(matches) == 1 {
				patternFile, err = parsePatternForDeploy(matches[0].PatternFile)
				if err != nil {
					return ErrParseDesignFile(err)
				}
			} else {
				// Multiple patterns with same name
				index, err = multiplepatternsConfirmation(matches)
				if err != nil {
					return utils.ErrInvalidArgument(fmt.Errorf("no design selected: %w", err))
				}
				patternFile, err = parsePatternForDeploy(matches[index].PatternFile)
				if err != nil {
					return ErrParseDesignFile(err)
				}
			}
		} else if designDeployFlags.SkipSave || designDeployOpts.DryRun {
			if designDeployOpts.DryRun {
				rawContent, err := os.ReadFile(designDeployFlags.File)
				if err != nil {
					return utils.ErrFileRead(err)
				}
				if err := validateDryRunDesignContent(designDeployFlags.File, rawContent); err != nil {
					return err
				}
				patternFile, err = patterns.GetPatternFormat(string(rawContent))
				if err != nil {
					return err
				}
			} else {
				patternFile, err = readPatternFromFile(designDeployFlags.File)
				if err != nil {
					return err
				}
			}
		} else {
			mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
			if err != nil {
				return err
			}
			patternImportURL := fmt.Sprintf("%s/%s/import", mctlCfg.GetBaseMesheryURL(), patternURLPath)
			pattern, err := importPattern(designDeployFlags.File, patternImportURL)
			if err != nil {
				return err
			}

			patternFile, err = parsePatternForDeploy(pattern.PatternFile)
			if err != nil {
				return ErrParseDesignFile(err)
			}
		}

		patternFileByt, err := marshalPatternYAML(patternFile)
		if err != nil {
			return utils.ErrMarshal(err)
		}

		payload := models.MesheryPatternFileDeployPayload{
			PatternFile: string(patternFileByt),
		}

		payloadBytes, err := json.Marshal(payload)
		if err != nil {
			return utils.ErrMarshal(err)
		}

		res, err := api.Add(deployURLPath, bytes.NewBuffer(payloadBytes), nil)
		if err != nil {
			return designDeployRequestError(err, designDeployFlags.SkipValidation)
		}

		defer func() { _ = res.Body.Close() }()

		body, err := io.ReadAll(res.Body)
		if err != nil {
			return utils.ErrReadFromBody(err)
		}

		if res.StatusCode == 200 {
			if designDeployOpts.Wait {
				if err := checkWaitResponse("deploy", body); err != nil {
					return err
				}
			}
			if designDeployOpts.DryRun {
				utils.Log.Info("design deploy dry-run completed")
			} else {
				utils.Log.Info("design deployed")
			}
		}
		utils.Log.Info(string(body))
		return nil

	},
}

// marshalPatternYAML encodes patternFile as YAML while keeping schema
// AdditionalProperties (metadata.dependsOn, styles.*, ...), which yaml.v2/v3
// skip because they are tagged yaml:"-" (matches evaluate.go).
func marshalPatternYAML(pf *pattern.PatternFile) ([]byte, error) {
	content, err := encoding.Marshal(pf)
	if err != nil {
		return nil, err
	}
	var escaped bytes.Buffer
	for _, r := range string(content) {
		if (r >= 0x7f && r <= 0x9f) || r == 0xfffe || r == 0xffff {
			fmt.Fprintf(&escaped, `\u%04x`, r)
		} else {
			escaped.WriteRune(r)
		}
	}
	return yaml.JSONToYAML(escaped.Bytes())
}

// parsePatternForDeploy rewrites YAML tags on yaml.Node in place (without
// following aliases) so yaml.v3's own decoder handles merges, aliases, binary
// scalars, numbers, and duplicate keys while preserving exact timestamp text,
// distinct mapping key text, and schema string version fields such as 1.20.
func parsePatternForDeploy(raw string) (*pattern.PatternFile, error) {
	data := []byte(raw)
	if !json.Valid(data) {
		var root yamlv3.Node
		if err := yamlv3.Unmarshal(data, &root); err != nil {
			return patterns.GetPatternFormat(raw)
		}
		if root.Kind != 0 {
			rewriteYAMLTags(&root, nil)
			var decoded any
			if err := root.Decode(&decoded); err != nil {
				if strings.Contains(err.Error(), "already defined") {
					return nil, ErrParseDesignFile(fmt.Errorf("duplicate YAML key: %w", err))
				}
				return patterns.GetPatternFormat(raw)
			}
			jsonData, err := json.Marshal(decoded)
			if err != nil {
				return nil, ErrParseDesignFile(err)
			}
			data = jsonData
		}
	}

	pf, err := patterns.GetPatternFormat(string(data))
	if err != nil {
		return nil, err
	}

	// Preserve exact integer precision (e.g. > 2^53) in open-ended maps,
	// which encoding.Unmarshal decodes as float64.
	var doc struct {
		Components []struct {
			Configuration map[string]any `json:"configuration"`
			Metadata      map[string]any `json:"metadata"`
			Styles        map[string]any `json:"styles"`
		} `json:"components"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&doc); err == nil && len(doc.Components) == len(pf.Components) {
		for i := range pf.Components {
			if pf.Components[i] == nil {
				continue
			}
			if doc.Components[i].Configuration != nil {
				pf.Components[i].Configuration = doc.Components[i].Configuration
			}
			if doc.Components[i].Metadata != nil {
				pf.Components[i].Metadata.AdditionalProperties = mergeAdditionalProperties(doc.Components[i].Metadata, pf.Components[i].Metadata.AdditionalProperties)
			}
			if doc.Components[i].Styles != nil && pf.Components[i].Styles != nil {
				pf.Components[i].Styles.AdditionalProperties = mergeAdditionalProperties(doc.Components[i].Styles, pf.Components[i].Styles.AdditionalProperties)
			}
		}
	}

	return pf, nil
}

func mergeAdditionalProperties(raw, existing map[string]any) map[string]any {
	if len(existing) == 0 {
		return existing
	}
	for k := range existing {
		if v, ok := raw[k]; ok {
			existing[k] = v
		}
	}
	return existing
}

func rewriteYAMLTags(node *yamlv3.Node, path []string) {
	if node == nil {
		return
	}
	switch node.Kind {
	case yamlv3.DocumentNode:
		for _, child := range node.Content {
			rewriteYAMLTags(child, path)
		}
	case yamlv3.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			keyNode := node.Content[i]
			valNode := node.Content[i+1]
			if keyNode.Kind == yamlv3.ScalarNode && keyNode.ShortTag() != "!!merge" {
				keyNode.Tag = "!!str"
			}
			childPath := append(path, keyNode.Value)
			rewriteYAMLTags(valNode, childPath)
		}
	case yamlv3.SequenceNode:
		for _, item := range node.Content {
			rewriteYAMLTags(item, append(path, "[]"))
		}
	case yamlv3.ScalarNode:
		if node.ShortTag() == "!!timestamp" {
			node.Tag = "!!str"
			return
		}
		if isSchemaStringPath(path) && node.ShortTag() != "!!null" {
			node.Tag = "!!str"
		}
	}
}

func isSchemaStringPath(path []string) bool {
	switch len(path) {
	case 1:
		switch path[0] {
		case "name", "version", "schemaVersion":
			return true
		}
	case 3:
		if path[0] == "components" && path[1] == "[]" {
			switch path[2] {
			case "version", "displayName", "description", "format", "schemaVersion":
				return true
			}
		}
	case 4:
		if path[0] == "components" && path[1] == "[]" && path[2] == "component" {
			switch path[3] {
			case "version", "kind", "schema":
				return true
			}
		}
	}
	return false
}

func multiplepatternsConfirmation(profiles []models.MesheryPattern) (int, error) {
	reader := bufio.NewReader(os.Stdin)

	for index, a := range profiles {
		fmt.Printf("Index: %v\n", index)
		fmt.Printf("Name: %v\n", a.Name)
		fmt.Printf("ID: %s\n", utils.FormatUUID(a.ID, "N/A"))
		fmt.Printf("patternFile:\n")
		fmt.Println(a.PatternFile)
		fmt.Println("---------------------")
	}

	return readDesignIndex(reader, "Enter the index of design: ", len(profiles))
}

func init() {
	deployDesignCmd.Flags().StringVarP(&designDeployFlags.File, "file", "f", "", "Path to design file")
	deployDesignCmd.Flags().BoolVarP(&designDeployFlags.SkipSave, "skip-save", "", false, "Skip saving a design")
	deployDesignCmd.Flags().BoolVarP(&designDeployFlags.SkipValidation, "skip-validation", "", false, "Skip server-side validation of the design before deploying")
	deployDesignCmd.Flags().StringVarP(&designDeployFlags.SourceType, "source-type", "s", "", "Type of source file")
	designDeployOpts.registerFlags(deployDesignCmd)
	_ = deployDesignCmd.Flags().MarkDeprecated("source-type", "the source type is now detected automatically; this flag is ignored and will be removed in a future release")
}
