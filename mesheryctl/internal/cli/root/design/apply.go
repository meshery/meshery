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
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/pattern/core"
	schemasCore "github.com/meshery/schemas/models/core"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var (
	skipSave       bool // skip saving a design
	skipValidation bool // skip server-side validation of the design
	designFile     string
)

var linkDocPatternApply = map[string]string{
	"link":    "![pattern-apply-usage](../../../images/patternApply.png)",
	"caption": "Usage of mesheryctl design apply",
}

var applyCmd = &cobra.Command{
	Use:   "apply",
	Short: "Apply design file",
	Long: `Apply design will trigger deploy of the design file.
	Find more information at: https://docs.meshery.io/reference/mesheryctl/design/apply`,
	Example: `
// apply a design file
mesheryctl design apply -f [file | URL]

// deploy a saved design
mesheryctl design apply [design-name]
	`,
	Annotations: linkDocPatternApply,
	Args: func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("file") && strings.TrimSpace(file) == "" {
			return utils.ErrInvalidArgument(fmt.Errorf("file path cannot be empty"))
		}
		hasDesignName := strings.TrimSpace(strings.Join(args, " ")) != ""
		hasFile := strings.TrimSpace(file) != ""

		if !hasDesignName && !hasFile {
			return utils.ErrInvalidArgument(fmt.Errorf("please provide a design name or specify a file using --file"))
		}
		if len(args) > 0 && hasFile {
			return utils.ErrInvalidArgument(fmt.Errorf("cannot specify both a design name and the --file flag"))
		}
		return nil
	},
	RunE: runApply(func(suffix string) applySpinner {
		return utils.CreateDefaultSpinner(suffix, "")
	}),
}

type applySpinner interface {
	Start()
	Stop()
}

func runApply(newSpinner func(string) applySpinner) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		var req *http.Request
		var deployPatternID schemasCore.Uuid
		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}

		// By default, the CLI relies on the server to validate component configuration.
		deployURL := mctlCfg.GetBaseMesheryURL() + "/api/pattern/deploy"
		if !skipValidation {
			deployURL += "?verify=true"
		}
		patternURL := mctlCfg.GetBaseMesheryURL() + "/api/pattern"

		// pattern name has been passed
		if len(args) > 0 {
			// Merge args to get pattern-name
			patternName := strings.TrimSpace(strings.Join(args, " "))

			// search and fetch patterns with pattern-name
			utils.Log.Debug("Fetching designs")

			fetchPage := func(page uint) (*models.PatternsAPIResponse, error) {
				pageParams := url.Values{}
				pageParams.Set("populate", "pattern_file")
				pageParams.Set("search", patternName)
				if page > 0 {
					pageParams.Set("page", strconv.FormatUint(uint64(page), 10))
				}
				pageURL := patternURL + "?" + pageParams.Encode()
				pageReq, err := utils.NewRequest("GET", pageURL, nil)
				if err != nil {
					return nil, err
				}
				resp, err := utils.MakeRequest(pageReq)
				if err != nil {
					return nil, err
				}
				defer func() { _ = resp.Body.Close() }()
				body, err := io.ReadAll(resp.Body)
				if err != nil {
					return nil, utils.ErrReadFromBody(err)
				}
				// Decode into a value, not a pointer: a null response body
				// leaves a value as an empty list, where a pointer would be nil.
				var response models.PatternsAPIResponse
				if err := json.Unmarshal(body, &response); err != nil {
					return nil, utils.ErrInvalidAPIResponse(err)
				}
				return &response, nil
			}

			allPatterns, err := fetchAllPatternPages(fetchPage)
			if err != nil {
				return err
			}

			matches := exactNameMatches(allPatterns, patternName)
			if len(matches) == 0 {
				return ErrDesignNotFound(patternName)
			}
			selectedIndex := 0
			if len(matches) > 1 {
				// Multiple patterns with same name
				chosenIndex, err := multiplePatternsConfirmation(matches)
				if err != nil {
					return utils.ErrInvalidArgument(fmt.Errorf("no design selected: %w", err))
				}
				selectedIndex = chosenIndex
			}
			designFile = matches[selectedIndex].PatternFile
			if matches[selectedIndex].ID == nil || matches[selectedIndex].ID.IsNil() ||
				strings.TrimSpace(designFile) == "" {
				return ErrDesignInvalidApiResponse("saved design returned no design ID or design file")
			}
			deployPatternID = *matches[selectedIndex].ID
		} else {
			var content []byte
			if utils.IsValidUrl(file) {
				content, err = fetchDesignFile(file)
				if err != nil {
					return err
				}
			} else {
				content, err = readDesignFile(file)
				if err != nil {
					return err
				}
			}

			// if --skip-save is not passed we save the pattern first
			if !skipSave {
				fileName := designFileName(file)
				imported, err := importDesignFile(patternURL+"/import", fileName, fileName, content)
				if err != nil {
					return err
				}
				if imported == nil || imported.ID == nil || imported.ID.IsNil() ||
					strings.TrimSpace(imported.PatternFile) == "" {
					return ErrDesignInvalidApiResponse("design import returned no saved design ID or design file")
				}

				// Deploy the copy the server created, not the original input file.
				deployPatternID = *imported.ID
				designFile = imported.PatternFile
			} else {
				// setup pattern file
				designFile = string(content)
			}
		}

		payload := models.MesheryPatternFileDeployPayload{
			PatternFile: designFile,
			PatternID:   deployPatternID,
		}

		payloadBytes, err := json.Marshal(payload)
		if err != nil {
			return utils.ErrMarshal(err)
		}

		req, err = utils.NewRequest("POST", deployURL, bytes.NewBuffer(payloadBytes))
		if err != nil {
			return err
		}

		pf, err := core.NewPatternFile([]byte(designFile))
		if err != nil {
			return ErrParseDesignFile(err)
		}

		s := newSpinner("Applying design " + pf.Name)
		body, statusCode, err := requestDesignDeployment(req, s)
		if err != nil {
			return designDeployRequestError(err, skipValidation)
		}

		if statusCode == http.StatusOK {
			utils.Log.Info("design applied")
		}
		utils.Log.Info(string(body))
		return nil
	}
}

func requestDesignDeployment(req *http.Request, spinner applySpinner) ([]byte, int, error) {
	spinner.Start()
	defer spinner.Stop()

	res, err := utils.MakeRequest(req)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = res.Body.Close() }()

	body, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, 0, utils.ErrReadFromBody(err)
	}
	return body, res.StatusCode, nil
}

func multiplePatternsConfirmation(profiles []models.MesheryPattern) (int, error) {
	reader := bufio.NewReader(os.Stdin)

	for index, a := range profiles {
		fmt.Printf("Index: %v\n", index)
		fmt.Printf("Name: %v\n", a.Name)
		fmt.Printf("ID: %s\n", utils.FormatUUID(a.ID, "N/A"))
		fmt.Printf("DesignFile:\n")
		fmt.Printf("%s\n", a.PatternFile)
		fmt.Println("---------------------")
	}

	return readDesignIndex(reader, "Enter the index of profile: ", len(profiles))
}

func init() {
	applyCmd.Flags().StringVarP(&file, "file", "f", "", "Path to design file")
	applyCmd.Flags().BoolVarP(&skipSave, "skip-save", "", false, "Skip saving a design")
	applyCmd.Flags().BoolVarP(&skipValidation, "skip-validation", "", false, "Skip server-side validation of the design before deploying")
}
