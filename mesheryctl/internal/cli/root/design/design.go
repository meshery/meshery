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
	serverutils "github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/models/pattern/core"
	patternutils "github.com/meshery/meshery/server/models/pattern/utils"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/spf13/cobra"
)

// githubDownloadTimeout bounds the download of a design file from GitHub.
const githubDownloadTimeout = 30 * time.Second

// maxRemoteDesignFileSize caps remote design downloads at 10 MiB to prevent
// unbounded memory allocation on oversized responses before YAML/JSON parsing.
const maxRemoteDesignFileSize int64 = 10 * 1024 * 1024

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

	availableSubcommands = []*cobra.Command{applyCmd, deleteCmd, viewCmd, listCmd, importCmd, deployDesignCmd, exportCmd, designUndeployCmd, evaluateCmd, cloneCmd}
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

	if _, err := serverutils.ValidateSafeURL(rawURL); err != nil {
		return nil, ErrInvalidDesignFile(err)
	}

	return fetchDesignURL(newDesignHTTPClient(), rawURL, maxRemoteDesignFileSize)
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
// it is fetched directly.
func fetchDesignFile(fileURL string) ([]byte, error) {
	u, err := url.Parse(fileURL)
	if err != nil {
		return nil, utils.ErrFailRequest(err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, ErrInvalidDesignFile(fmt.Errorf("unsupported URL scheme %q: only http and https are supported", u.Scheme))
	}
	if _, err := serverutils.ValidateSafeURL(fileURL); err != nil {
		return nil, ErrInvalidDesignFile(err)
	}

	if isGithubURL(fileURL) && !isGithubReleaseAssetURL(fileURL) {
		return fetchDesignFromGithub(fileURL)
	}

	return fetchDesignURL(newDesignHTTPClient(), fileURL, maxRemoteDesignFileSize)
}

// newDesignHTTPClient builds an HTTP client for remote design downloads. When
// http.DefaultTransport is the standard *http.Transport, it uses
// serverutils.NewSafeHTTPClient to block private/loopback/link-local IPs, DNS
// rebinding, proxy bypasses, and unsafe redirects. When tests install a mock
// RoundTripper (e.g. httpmock) on http.DefaultTransport, that transport is used
// while preserving the timeout and redirect safety check.
func newDesignHTTPClient() *http.Client {
	if _, ok := http.DefaultTransport.(*http.Transport); !ok {
		return &http.Client{
			Transport:     http.DefaultTransport,
			Timeout:       githubDownloadTimeout,
			CheckRedirect: serverutils.SafeCheckRedirect,
		}
	}
	return serverutils.NewSafeHTTPClient(githubDownloadTimeout)
}

func fetchDesignURL(client *http.Client, targetURL string, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = maxRemoteDesignFileSize
	}

	resp, err := client.Get(targetURL)
	if err != nil {
		return nil, utils.ErrFailRequest(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, utils.ErrResponseStatus(resp.StatusCode)
	}

	if resp.ContentLength > maxBytes {
		return nil, ErrInvalidDesignFile(fmt.Errorf("design file size %d bytes exceeds maximum allowed size of %d bytes", resp.ContentLength, maxBytes))
	}

	content, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, utils.ErrReadFromBody(err)
	}
	if int64(len(content)) > maxBytes {
		return nil, ErrInvalidDesignFile(fmt.Errorf("design file exceeds maximum allowed size of %d bytes", maxBytes))
	}
	return content, nil
}
