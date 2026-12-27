// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package design

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/manifoldco/promptui"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	encoding "github.com/meshery/meshkit/encoding"
	meshkitutils "github.com/meshery/meshkit/utils"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

var (
	designType string
	outputDir  string
)

type UserProfile struct {
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

var exportCmd = &cobra.Command{
	Use:   "export [design-name | ID]",
	Short: "Export a design from Meshery",
	Long: `The 'export' command allows you to export a specific design from your Meshery server.
You can specify the design by its name or ID and optionally define the type of design.
A design name or ID is required; an empty or blank name is rejected.
The command also supports specifying an output directory where the exported design will be saved.
By default, the exported design will be saved in the current directory. The different types of design
type allowed are oci, original, and current. The default design type is current.`,
	Example: `
// Export a design with a specific ID
mesheryctl design export [design-name | ID]

// Export a design with a specific ID and type
mesheryctl design export [design-name | ID] --type [design-type]

// Export a design and save it to a specific directory
mesheryctl design export [design-name | ID] --output ./designs

// Export a design with a specific type and save it to a directory
mesheryctl design export [design-name | ID] --type [design-type] --output ./exports
	`,
	Args: func(_ *cobra.Command, args []string) error {
		if strings.TrimSpace(strings.Join(args, " ")) == "" {
			return utils.ErrInvalidArgument(fmt.Errorf("design name or ID is required\nUsage: mesheryctl design export [design-name | ID]"))
		}
		return nil
	},

	RunE: func(cmd *cobra.Command, args []string) error {
		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}

		designType, _ := cmd.Flags().GetString("type")
		if designType == "" {
			designType = "current"
		}
		switch designType {
		case "current", "original", "oci":
		default:
			return utils.ErrInvalidArgument(fmt.Errorf("invalid --type %q: use one of current, original or oci", designType))
		}

		patternNameOrID := strings.TrimSpace(strings.Join(args, " "))
		design, isID, err := utils.ValidId(mctlCfg.GetBaseMesheryURL(), patternNameOrID, "pattern")
		if err != nil {
			return err
		}

		baseUrl := mctlCfg.GetBaseMesheryURL()
		if !isID {
			if design, err = fetchPatternIDByName(baseUrl, design); err != nil {
				return err
			}
		}

		if err := exportDesign(baseUrl, design, designType); err != nil {
			return err
		}

		return nil
	},
}

// designNameSearchPageSize is the page size used when a design name is looked
// up. The server's search matches substrings, so the lookup needs enough
// results to see the design that carries the whole name.
const designNameSearchPageSize = 10000

// fetchPatternIDByName returns the ID of the design named patternName, and asks
// the user to choose when several designs share the name.
func fetchPatternIDByName(baseUrl, patternName string) (string, error) {
	patternUrl := fmt.Sprintf("%s/api/pattern?search=%s&pagesize=%d", baseUrl, url.QueryEscape(patternName), designNameSearchPageSize)
	req, err := utils.NewRequest(http.MethodGet, patternUrl, nil)
	if err != nil {
		return "", err
	}

	resp, err := utils.MakeRequest(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("failed to fetch design %q by name: %w", patternName, utils.ErrResponseStatus(resp.StatusCode))
	}
	buf, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", utils.ErrReadFromBody(err)
	}
	var response models.PatternsAPIResponse
	if err := encoding.Unmarshal(buf, &response); err != nil {
		return "", err
	}

	// A truncated page can hide the exact match on a later page, so the name is
	// only resolved from a complete result set.
	if response.TotalCount > uint(len(response.Patterns)) {
		return "", errDesignNameLookupTruncated(patternName)
	}

	exact, folded := patternsNamed(response.Patterns, patternName)
	matches := exact
	if len(matches) == 0 {
		matches = folded
	}

	switch len(matches) {
	case 0:
		return "", ErrDesignNotFound(patternName)
	case 1:
		return utils.FormatUUID(matches[0].ID, ""), nil
	default:
		selectedPattern, err := selectPatternPrompt(matches, baseUrl)
		if err != nil {
			return "", err
		}
		return utils.FormatUUID(selectedPattern.ID, ""), nil
	}
}

// errDesignNameLookupTruncated reports a name lookup whose result set was too
// large to read in full, so the name cannot be resolved without guessing.
func errDesignNameLookupTruncated(patternName string) error {
	return utils.ErrInvalidArgument(fmt.Errorf("too many designs match %q to resolve the name; pass the design ID instead", patternName))
}

// patternsNamed splits the designs into those named exactly name and those that
// differ only in case. The server's search is a case-insensitive substring
// match, so a design whose name merely contains name is not a match: exporting
// it would export a different design.
func patternsNamed(patterns []models.MesheryPattern, name string) (exact, folded []models.MesheryPattern) {
	for _, pattern := range patterns {
		switch {
		case pattern.Name == name:
			exact = append(exact, pattern)
		case strings.EqualFold(pattern.Name, name):
			folded = append(folded, pattern)
		}
	}
	return exact, folded
}

func exportDesign(baseUrl, design, designType string) error {
	dataURL := fmt.Sprintf("%s/api/pattern/%s", baseUrl, design)
	pattern, err := fetchPatternData(dataURL)
	if err != nil {
		return err
	}

	url := fmt.Sprintf("%s/api/pattern/download/%s", baseUrl, design)
	switch designType {
	case "oci":
		url += "?oci=true"
	case "original":
		url += fmt.Sprintf("/%s", pattern.Type.String)
	}

	resp, err := makeRequest(http.MethodGet, url)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("failed to export design %q: %w", design, utils.ErrResponseStatus(resp.StatusCode))
	}

	buf := new(bytes.Buffer)
	if _, err = buf.ReadFrom(resp.Body); err != nil {
		return utils.ErrReadFromBody(err)
	}

	filename := generateFilename(pattern.Name, design, designType, pattern.Type.String)
	outputFilePath := filepath.Join(outputDir, filename)
	outputFilePath = getUniqueFilename(outputFilePath)

	if err = os.MkdirAll(filepath.Dir(outputFilePath), 0o755); err != nil {
		return models.ErrMakeDir(err, outputFilePath)
	}

	return writeToFile(outputFilePath, buf)
}

func fetchPatternData(dataURL string) (*models.MesheryPattern, error) {
	resp, err := makeRequest(http.MethodGet, dataURL)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to fetch design data: %w", utils.ErrResponseStatus(resp.StatusCode))
	}

	buf := new(bytes.Buffer)
	if _, err = buf.ReadFrom(resp.Body); err != nil {
		return nil, utils.ErrReadFromBody(err)
	}

	var pattern models.MesheryPattern
	if err = encoding.Unmarshal(buf.Bytes(), &pattern); err != nil {
		return nil, utils.ErrUnmarshal(err)
	}

	return &pattern, nil
}

func makeRequest(method, url string) (*http.Response, error) {
	req, err := utils.NewRequest(method, url, nil)
	if err != nil {
		return nil, err
	}
	return utils.MakeRequest(req)
}

// generateFilename names the exported file after what the server sends back:
// an OCI image tarball for "oci", the uploaded source for "original" (a
// packaged chart for Helm, YAML for Kubernetes manifests and Docker Compose),
// and a Meshery design YAML for "current".
func generateFilename(patternName, design, designType, sourceType string) string {
	lastPartOfID := strings.Split(design, "-")[len(strings.Split(design, "-"))-1]
	// The design name comes from the server and may contain path separators
	// or "..", so sanitize it to keep the file inside the output directory.
	filename := fmt.Sprintf("%s_%s", utils.SanitizeFileName(patternName), lastPartOfID)
	switch designType {
	case "oci":
		filename += ".tar"
	case "original":
		if models.DesignType(sourceType) == models.HelmChart {
			filename += ".tar.gz"
		} else {
			filename += ".yaml"
		}
	default:
		filename += ".yaml"
	}
	return filename
}

func writeToFile(outputFilePath string, buf *bytes.Buffer) error {
	err := meshkitutils.WriteToFile(outputFilePath, buf.String())
	if err != nil {
		return err
	}
	utils.Log.Info("Design exported to ", outputFilePath)
	return nil
}

func centerAlign(text string, width int) string {
	if len(text) >= width {
		return text
	}
	leftPadding := (width - len(text)) / 2
	rightPadding := width - len(text) - leftPadding
	return strings.Repeat(" ", leftPadding) + text + strings.Repeat(" ", rightPadding)
}

func getOwnerName(ownerID string, baseURL string) (string, error) {
	url := fmt.Sprintf("%s/api/user/profile/%s", baseURL, ownerID)
	resp, err := makeRequest(http.MethodGet, url)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("failed to fetch owner profile for %q: %w", ownerID, utils.ErrResponseStatus(resp.StatusCode))
	}

	var userProfile models.User
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", utils.ErrReadFromBody(err)
	}

	if err := encoding.Unmarshal([]byte(body), &userProfile); err != nil {
		return "", err
	}

	return fmt.Sprintf("%s %s", userProfile.FirstName, userProfile.LastName), nil
}

func selectPatternPrompt(patterns []models.MesheryPattern, baseURL string) (models.MesheryPattern, error) {
	columns := []string{"Design Name", "Created At", "Updated At", "Type", "Owner", "Pattern ID"}
	widths := []int{20, 20, 20, 20, 20, 10}

	headingParts := make([]string, len(columns))
	for i, col := range columns {
		headingParts[i] = centerAlign(col, widths[i])
	}
	heading := strings.Join(headingParts, " ")

	patternInfos := make([]string, len(patterns)+1)
	patternInfos[0] = heading
	for i, pattern := range patterns {
		createdAt := utils.FormatTime(pattern.CreatedAt, "2006-01-02 15:04:05", "N/A")
		updatedAt := utils.FormatTime(pattern.UpdatedAt, "2006-01-02 15:04:05", "N/A")
		owner := "N/A"
		if pattern.UserID != nil {
			ownerName, err := getOwnerName(pattern.UserID.String(), baseURL)
			if err == nil {
				owner = ownerName
			}
		}
		id := utils.FormatUUID(pattern.ID, "N/A")
		lastFourID := id
		if len(id) > 4 {
			lastFourID = id[len(id)-4:]
		}

		rowParts := []string{
			centerAlign(pattern.Name, widths[0]),
			centerAlign(createdAt, widths[1]),
			centerAlign(updatedAt, widths[2]),
			centerAlign(pattern.Type.String, widths[3]),
			centerAlign(owner, widths[4]),
			centerAlign(lastFourID, widths[5]),
		}
		patternInfos[i+1] = strings.Join(rowParts, " ")
	}

	prompt := promptui.Select{
		Label: "Select a design",
		Items: patternInfos,
		Templates: &promptui.SelectTemplates{
			Label:    "{{ . }}",
			Active:   "{{ if eq . \"" + heading + "\" }}{{ . | bold }}{{ else }}{{ . | cyan }}{{ end }}",
			Inactive: "{{ if eq . \"" + heading + "\" }}{{ . | bold }}{{ else }}{{ . }}{{ end }}",
			Selected: "{{ if eq . \"" + heading + "\" }}{{ . | bold }}{{ else }}{{ . | green }}{{ end }}",
		},
		StartInSearchMode: false,
	}

	for {
		i, _, err := prompt.Run()
		if err != nil {
			return models.MesheryPattern{}, utils.ErrPromptCancelled()
		}
		if i == 0 {
			continue // skip header row, re-prompt
		}
		return patterns[i-1], nil
	}
}

func getUniqueFilename(filename string) string {
	base, ext := filepath.Split(strings.TrimSuffix(filename, filepath.Ext(filename)))
	for i := 1; ; i++ {
		if _, err := os.Stat(filename); os.IsNotExist(err) {
			break
		}
		filename = fmt.Sprintf("%s(%d)%s", base, i, ext)
	}
	return filename
}

func init() {
	exportCmd.Flags().SetNormalizeFunc(func(f *pflag.FlagSet, name string) pflag.NormalizedName {
		return pflag.NormalizedName(strings.ToLower(name))
	})

	exportCmd.Flags().StringVarP(&designType, "type", "", "", "Type of export: current (Meshery design YAML), original (the source the design was imported from) or oci (OCI image tarball)")
	exportCmd.Flags().StringVarP(&outputDir, "output", "o", "", "Specify the output directory to save the design")
}
