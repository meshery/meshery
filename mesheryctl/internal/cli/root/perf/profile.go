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

package perf

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/manifoldco/promptui"
	termbox "github.com/nsf/termbox-go"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	core "github.com/meshery/schemas/models/core"
	perfprofile "github.com/meshery/schemas/models/v1beta3/performance_profile"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var (
	pageSize          = 25
	viewSingleProfile bool
)

var profileCmd = &cobra.Command{
	Use:   "profile [profile-name]",
	Short: "List performance profiles",
	Long: `List all the available performance profiles.
	Find more information at: https://docs.meshery.io/reference/mesheryctl/perf/profile`,
	Args: cobra.MinimumNArgs(0),
	Example: `
// List all performance profiles, a page at a time (25 per page by default)
mesheryctl perf profile

// List performance profiles matching a search term, a page at a time
mesheryctl perf profile test 2

// View single performance profile with detailed information
mesheryctl perf profile test --view
`,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		if pageNumber < 1 {
			return utils.ErrFlagsInvalid(fmt.Errorf("invalid value for --page '%d'", pageNumber))
		}
		if pageSize < 1 {
			return utils.ErrFlagsInvalid(fmt.Errorf("invalid value for --pagesize '%d'", pageSize))
		}
		// Check for valid output Format
		if outputFormatFlag != "" {
			return display.ValidateOutputFormat(outputFormatFlag)
		}
		return nil
	},

	RunE: func(cmd *cobra.Command, args []string) error {
		// used for searching performance profile
		var searchString string
		// setting up for error formatting
		cmdUsed = "profile"

		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return utils.ErrLoadConfig(err)
		}

		// The table is paged by display.ListAsyncPagination; the other outputs
		// need the profiles themselves, so they keep fetching directly.
		if outputFormatFlag == "" && !viewSingleProfile {
			return display.ListAsyncPagination(display.DisplayDataAsync{
				UrlPath:    "api/performance/profiles",
				DataType:   "performance profile",
				Header:     []string{"Name", "ID", "RESULTS", "Load-Generator", "Last-Run"},
				Page:       pageNumber,
				PageSize:   pageSize,
				IsPage:     cmd.Flags().Changed("page"),
				SearchTerm: strings.Join(args, " "),
			}, func(page *perfprofile.PerformanceProfilePage) ([][]string, int64) {
				return profilesToStringArrays(page.Profiles), int64(page.TotalCount)
			})
		}

		// Merge args to get profile-name
		searchString = strings.Join(args, " ")

		profiles, _, err := fetchPerformanceProfiles(mctlCfg.GetBaseMesheryURL(), searchString, pageSize, pageNumber-1)
		if err != nil {
			utils.Log.Error(err)
			return err
		}

		if len(profiles) == 0 {
			// Only the human-readable path short-circuits. With -o json/yaml an empty
			// list is still a valid document, so fall through to the formatter.
			if outputFormatFlag == "" {
				utils.Log.Info("No Performance Profiles to display")
				return nil
			}
			// A nil slice would serialise as null rather than [].
			profiles = []perfprofile.PerformanceProfile{}
		}

		// get profiles as string arrays for printing tabular format profiles
		data := profilesToStringArrays(profiles)

		// print in json/yaml format
		if outputFormatFlag != "" {
			outputFormatterFactory := display.OutputFormatterFactory[[]perfprofile.PerformanceProfile]{}
			outputFormatter, err := outputFormatterFactory.New(strings.ToLower(outputFormatFlag), profiles)
			if err != nil {
				return err
			}

			if err := outputFormatter.Display(); err != nil {
				return err
			}
		} else { // print single profile
			index := 0
			// if profiles more than one profile, ask for profile index
			if len(profiles) > 1 {
				index, err = userPrompt("profile", "Enter index of the profile", data)
				if err != nil {
					return ErrUserPrompt(err)
				}
			}

			a := profiles[index]

			fmt.Printf("Name: %v\n", a.Name)
			fmt.Printf("ID: %s\n", a.ID.String())
			fmt.Printf("Total Results: %d\n", a.TotalResults)
			fmt.Printf("Endpoints: %v\n", joinStrings(a.Endpoints))
			fmt.Printf("Load Generators: %v\n", joinStrings(a.LoadGenerators))
			fmt.Printf("Test run duration: %v\n", a.Duration)
			fmt.Printf("QPS: %d\n", a.QPS)
			fmt.Printf("Infrastructure: %v\n", a.ServiceMesh)
			if a.LastRun.Valid {
				fmt.Printf("Last Run: %v\n", a.LastRun.Time.Format("2006-01-02 15:04:05"))
			} else {
				fmt.Printf("Last Run: %v\n", "nil")
			}

			if addOpts, ok := a.Metadata["additional_options"]; ok {
				formatted, err := formatAdditionalOptions(addOpts)
				if err != nil {
					return err
				}
				if formatted != "" {
					fmt.Printf("Load generator options:\n%s\n", formatted)
				}
			}
		}

		return nil
	},
}

// Fetch performance profiles and their total count.
func fetchPerformanceProfiles(baseURL, searchString string, pageSize, pageNumber int) ([]perfprofile.PerformanceProfile, int, error) {
	// Decode into a value, not a pointer: a response body of null leaves a value
	// as an empty page, but would leave a pointer nil for the next line to crash on.
	var response perfprofile.PerformanceProfilePage

	endpoint := baseURL + "/api/performance/profiles"

	// update the url
	endpoint = fmt.Sprintf("%s?pagesize=%d&page=%d", endpoint, pageSize, pageNumber)
	if searchString != "" {
		endpoint = endpoint + "&search=" + url.QueryEscape(searchString)
	}

	// utils.Log.Debug(url)

	req, err := utils.NewRequest("GET", endpoint, nil)
	if err != nil {
		return nil, 0, err
	}

	resp, err := utils.MakeRequest(req)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, 0, utils.ErrReadResponseBody(err)
	}

	err = json.Unmarshal(body, &response)
	if err != nil {
		return nil, 0, ErrFailUnmarshal(err)
	}

	return response.Profiles, response.TotalCount, nil
}

// fetchPerformanceProfile fetches a single performance profile by its UUID.
func fetchPerformanceProfile(baseURL, profileID string) (*perfprofile.PerformanceProfile, error) {
	url := baseURL + "/api/performance/profiles/" + profileID

	req, err := utils.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}

	resp, err := utils.MakeRequest(req)
	if err != nil {
		if meshkiterrors.GetCode(err) == utils.ErrNotFoundCode {
			return nil, ErrNoProfileFound()
		}
		return nil, err
	}
	defer utils.SafeClose(resp.Body)

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, utils.ErrReadResponseBody(err)
	}

	var profile perfprofile.PerformanceProfile
	err = json.Unmarshal(body, &profile)
	if err != nil {
		return nil, ErrFailUnmarshal(err)
	}

	requestedUUID, err := uuid.FromString(profileID)
	if err != nil {
		return nil, utils.ErrInvalidUUID(err)
	}

	returnedUUID := uuid.UUID(profile.ID)
	if returnedUUID == uuid.Nil || returnedUUID != requestedUUID {
		return nil, utils.ErrInvalidUUID(fmt.Errorf("returned profile ID %q does not match requested UUID %q", profile.ID.String(), profileID))
	}

	return &profile, nil
}

// fetchAllPerformanceProfiles returns every profile matching searchString, across all pages.
func fetchAllPerformanceProfiles(baseURL, searchString string) ([]perfprofile.PerformanceProfile, error) {
	var profiles []perfprofile.PerformanceProfile
	seen := make(map[core.Uuid]struct{})
	expectedTotal := 0
	for page := 0; ; page++ {
		pageProfiles, total, err := fetchPerformanceProfiles(baseURL, searchString, pageSize, page)
		if err != nil {
			return nil, err
		}
		if page == 0 {
			expectedTotal = total
		}
		if total < 0 || total != expectedTotal || len(pageProfiles) > expectedTotal-len(profiles) {
			return nil, ErrProfileTraversal()
		}
		for _, profile := range pageProfiles {
			if _, exists := seen[profile.ID]; exists {
				return nil, ErrProfileTraversal()
			}
			seen[profile.ID] = struct{}{}
		}
		profiles = append(profiles, pageProfiles...)
		if len(profiles) == expectedTotal {
			return profiles, nil
		}
		if len(pageProfiles) == 0 {
			return nil, ErrProfileTraversal()
		}
	}
}

// filterExactProfiles returns the subset of profiles whose Name matches targetName case-insensitively.
// This prevents substring or unfiltered Local-provider search responses from selecting an unrelated profile.
func filterExactProfiles(profiles []perfprofile.PerformanceProfile, targetName string) []perfprofile.PerformanceProfile {
	var matches []perfprofile.PerformanceProfile
	for _, p := range profiles {
		if strings.EqualFold(p.Name, targetName) {
			matches = append(matches, p)
		}
	}
	return matches
}

// add profiles as string arrays to print in a tabular format
func profilesToStringArrays(profiles []perfprofile.PerformanceProfile) [][]string {
	var data [][]string

	for _, profile := range profiles {
		loadGenerator := joinStrings(profile.LoadGenerators)
		// adding profile to data for list output
		if profile.LastRun.Valid {
			data = append(data, []string{profile.Name, profile.ID.String(), fmt.Sprintf("%d", profile.TotalResults), loadGenerator, profile.LastRun.Time.Format("2006-01-02 15:04:05")})
		} else {
			data = append(data, []string{profile.Name, profile.ID.String(), fmt.Sprintf("%d", profile.TotalResults), loadGenerator, ""})
		}
	}

	return data
}

func firstString[S ~[]string](values S) string {
	if len(values) == 0 {
		return ""
	}

	return values[0]
}

// joinStrings prints every value in API order. Nil, empty, and blank-only
// slices return an empty string so the view line stays blank.
func joinStrings(values []string) string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			continue
		}
		parts = append(parts, value)
	}
	return strings.Join(parts, ", ")
}

func userPrompt(key string, label string, data [][]string) (int, error) {
	err := termbox.Init()
	if err != nil {
		return -1, err
	}
	for i, a := range data {
		data[i] = append([]string{strconv.Itoa(i)}, a...)
	}

	if key == "result" {
		utils.PrintToTable([]string{"Index", "Name", "Mesh", "QPS", "Duration", "P50", "P99.9", "Start-Time"}, data, nil)
	} else {
		utils.PrintToTable([]string{"Index", "Name", "ID", "RESULTS", "Load-Generator", "Last-Run"}, data, nil)
	}

	fmt.Printf("\n")
	validate := func(input string) error {
		index, err := strconv.Atoi(input)
		if err != nil {
			return err
		}
		if index < 0 || index >= len(data) {
			return errors.New("Invalid index")
		}
		return nil
	}

	prompt := promptui.Prompt{
		Label:    label,
		Validate: validate,
	}

	result, err := prompt.Run()
	if err != nil {
		termbox.Close()
		return -1, fmt.Errorf("prompt failed %v", err)
	}

	termbox.Close()

	index, err := strconv.Atoi(result)
	if err != nil {
		return -1, errors.Wrap(err, "Failed to convert result from prompt")
	}
	return index, nil
}

func init() {
	profileCmd.Flags().BoolVarP(&viewSingleProfile, "view", "", false, "(optional) View single performance profile with more info")
	profileCmd.Flags().IntVarP(&pageNumber, "page", "p", 1, "(optional) List next set of performance profiles with --page (default = 1)")
	profileCmd.Flags().IntVarP(&pageSize, "pagesize", "s", 25, "(optional) Number of performance profiles to be displayed per page (default = 25)")
	profileCmd.Flags().IntVar(&pageSize, "page-size", 25, "(optional) Number of performance profiles to be displayed per page")
	_ = profileCmd.Flags().MarkHidden("page-size")
}

// formatAdditionalOptions safely formats additional options metadata as an indented JSON string or plain text,
// avoiding panics when additional_options is deserialized as a non-string type (e.g. map or slice).
func formatAdditionalOptions(addOpts interface{}) (string, error) {
	if addOpts == nil {
		return "", nil
	}

	var raw []byte
	switch v := addOpts.(type) {
	case string:
		raw = []byte(v)
	case []byte:
		raw = v
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return "", ErrFailMarshal(err)
		}
		raw = b
	}

	if len(raw) == 0 {
		return "", nil
	}

	var out bytes.Buffer
	if err := json.Indent(&out, raw, "", "  "); err == nil {
		return out.String(), nil
	}
	return string(raw), nil
}
