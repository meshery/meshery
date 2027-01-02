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
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models/pattern/core"
	patternutils "github.com/meshery/meshery/server/models/pattern/utils"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/spf13/cobra"
)

// githubDownloadTimeout bounds the download of a design file from GitHub.
const githubDownloadTimeout = 30 * time.Second

var (
	availableSubcommands []*cobra.Command
	file                 string
)

// DesignCmd represents the root command for design commands
var DesignCmd = &cobra.Command{
	Use:   "design",
	Short: "Manage cloud native designs",
	Long: `Manage cloud and cloud native infrastructure using predefined designs.
Find more information at: https://docs.meshery.io/reference/mesheryctl/design`,
	Example: `
// Apply design file:
mesheryctl design apply --file [path to design file | URL of the file]

// Delete design file:
mesheryctl design delete --file [path to design file]

// View design file:
mesheryctl design view [design-name | ID]

// List all designs:
mesheryctl design list

// Import a design:
mesheryctl design import -f [file/URL] -n [name]

// Export a design:
mesheryctl design export [design-name | ID]

// Clone a design:
mesheryctl design clone [design-name | ID] --name [new-name]

// Check a design file without a Meshery Server:
mesheryctl design lint [path to design file]
`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return cmd.Help()
		}
		if ok := utils.IsValidSubcommand(availableSubcommands, args[0]); !ok {
			suggestions := make([]string, 0)
			for _, subcmd := range availableSubcommands {
				if strings.HasPrefix(subcmd.Name(), args[0]) {
					suggestions = append(suggestions, subcmd.Name())
				}
			}
			if len(suggestions) > 0 {
				return ErrInvalidCommand(args[0], suggestions)
			}
			return ErrInvalidCommand(args[0], []string{})
		}
		return nil
	},
}

func init() {
	DesignCmd.PersistentFlags().StringVarP(&utils.TokenFlag, "token", "t", "", "Path to token file default from current context")

	availableSubcommands = []*cobra.Command{applyCmd, deleteCmd, viewCmd, listCmd, importCmd, deployDesignCmd, exportCmd, designUndeployCmd, evaluateCmd, cloneCmd, lintCmd, analyzeDesignCmd, costCmd}
	DesignCmd.AddCommand(availableSubcommands...)
}

// fetchDesignByID fetches a design from the server by ID and parses it into a PatternFile.
func fetchDesignByID(baseUrl, designID string) (pattern.PatternFile, error) {
	dataURL := fmt.Sprintf("%s/api/pattern/%s", baseUrl, designID)
	patternData, err := fetchPatternData(dataURL)
	if err != nil {
		return pattern.PatternFile{}, err
	}

	pf, err := core.NewPatternFile([]byte(patternData.PatternFile))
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

// fetchDesignFromGithub downloads a design file from a github.com or
// raw.githubusercontent.com URL. The server has no endpoint that reads a design
// from a URL without saving it, so the file is fetched here. It uses a plain
// request, because utils.NewRequest would send the Meshery token to GitHub.
func fetchDesignFromGithub(fileURL string) ([]byte, error) {
	fileURL = githubRawLinkToRawURL(fileURL)
	repoURL, filePath, err := utils.ParseURLGithub(fileURL)
	if err != nil {
		return nil, utils.ErrParseGithubFile(err, fileURL)
	}

	var rawURL string
	if filePath != "" {
		rawURL = strings.Replace(repoURL, "https://github.com/", "https://raw.githubusercontent.com/", 1) + "/" + filePath
	} else {
		rawURL = fileURL
	}

	client := &http.Client{Timeout: githubDownloadTimeout}
	resp, err := client.Get(rawURL)
	if err != nil {
		return nil, utils.ErrFailRequest(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, utils.ErrResponseStatus(resp.StatusCode)
	}

	content, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, utils.ErrReadFromBody(err)
	}
	return content, nil
}

// githubRawLinkToRawURL rewrites a github.com/<owner>/<repo>/raw/<ref>/<path>
// link (the target of GitHub's "Raw" button) to
// raw.githubusercontent.com/<owner>/<repo>/<ref>/<path>. ParseURLGithub only
// strips the /blob/ marker, so a /raw/ link kept "raw" in the path and the
// download returned 404. Any other URL is returned unchanged.
func githubRawLinkToRawURL(fileURL string) string {
	u, err := url.Parse(fileURL)
	if err != nil || u.Hostname() != "github.com" {
		return fileURL
	}
	// segments: "", owner, repo, "raw", ref, path...
	// EscapedPath keeps percent-encoded characters such as %20 or %23 intact.
	segments := strings.Split(u.EscapedPath(), "/")
	if len(segments) < 6 || segments[3] != "raw" {
		return fileURL
	}
	rawURL := "https://raw.githubusercontent.com/" + strings.Join(segments[1:3], "/") + "/" + strings.Join(segments[4:], "/")
	if u.RawQuery != "" {
		rawURL += "?" + u.RawQuery
	}
	return rawURL
}

func isGithubURL(fileURL string) bool {
	u, err := url.Parse(fileURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "github.com" || host == "raw.githubusercontent.com"
}

func isGithubReleaseAssetURL(fileURL string) bool {
	u, err := url.Parse(fileURL)
	if err != nil {
		return false
	}
	if strings.ToLower(u.Hostname()) != "github.com" {
		return false
	}
	if port := u.Port(); port != "" && (port != "443" || strings.ToLower(u.Scheme) != "https") {
		return false
	}
	trimmedPath := strings.Trim(u.Path, "/")
	if trimmedPath == "" {
		return false
	}
	segments := strings.Split(trimmedPath, "/")
	if len(segments) < 6 || segments[0] == "" || segments[1] == "" || segments[2] != "releases" {
		return false
	}
	if segments[3] == "download" {
		return segments[4] != "" && segments[5] != ""
	}
	return segments[3] == "latest" && segments[4] == "download" && segments[5] != ""
}

// designFileName derives a clean file name from a file path or URL, stripping query parameters.
func designFileName(filePathOrURL string) string {
	if utils.IsValidUrl(filePathOrURL) {
		if u, err := url.Parse(filePathOrURL); err == nil && u.Path != "" {
			base := path.Base(u.Path)
			if base != "." && base != "/" && base != "" {
				return base
			}
		}
		return "design.yaml"
	}
	return filepath.Base(filePathOrURL)
}

// fetchDesignFile downloads a design file from a URL. If the URL points to GitHub,
// it is normalized and fetched via fetchDesignFromGithub. For other HTTP/HTTPS URLs,
// it is fetched directly. A file that holds no design is rejected, as for a
// local design file.
func fetchDesignFile(fileURL string) ([]byte, error) {
	content, err := fetchDesignFileContent(fileURL)
	if err != nil {
		return nil, err
	}
	if err := ensureSingleDesignContent(content); err != nil {
		return nil, err
	}
	return content, nil
}

func fetchDesignFileContent(fileURL string) ([]byte, error) {
	u, err := url.Parse(fileURL)
	if err != nil {
		return nil, utils.ErrFailRequest(err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, ErrInvalidDesignFile(fmt.Errorf("unsupported URL scheme %q: only http and https are supported", u.Scheme))
	}

	if isGithubURL(fileURL) && !isGithubReleaseAssetURL(fileURL) {
		return fetchDesignFromGithub(fileURL)
	}

	client := &http.Client{Timeout: githubDownloadTimeout}
	resp, err := client.Get(fileURL)
	if err != nil {
		return nil, utils.ErrFailRequest(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, utils.ErrResponseStatus(resp.StatusCode)
	}

	content, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, utils.ErrReadFromBody(err)
	}
	return content, nil
}
