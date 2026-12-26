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

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models/pattern/core"
	patternutils "github.com/meshery/meshery/server/models/pattern/utils"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta3/connection"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v2"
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

const connectedClustersPath = "api/integrations/connections?kind=kubernetes&status=connected&pagesize=all"

// contextIDKeys are the connection metadata keys Meshery Server reads a
// Kubernetes context ID from for a kubernetes connection.
var contextIDKeys = []string{"id", "contextId", "context_id", "k8sContextId", "k8s_context_id"}

func contextIDFromConnection(conn *connection.Connection) string {
	for _, key := range contextIDKeys {
		if id, ok := conn.Metadata[key].(string); ok && id != "" {
			return id
		}
	}
	return ""
}

func confirmClusterRemoval(target string, content []byte) ([]string, error) {
	var design struct {
		Name string `yaml:"name"`
	}
	if err := yaml.Unmarshal(content, &design); err != nil || strings.TrimSpace(design.Name) == "" {
		if utils.IsValidUrl(target) {
			if parsed, err := url.Parse(target); err == nil {
				target = parsed.Path
			}
		}
		design.Name = filepath.Base(target)
	}
	return ConfirmClusterRemoval(fmt.Sprintf("Design '%s' will be undeployed", design.Name))
}

// ConfirmClusterRemoval lists the connected Kubernetes clusters, prompts before
// removal, and returns the IDs of exactly the clusters it listed so the caller
// can target those and not a cluster connected while the prompt waited.
func ConfirmClusterRemoval(action string) ([]string, error) {
	var names, ids []string
	requestPath := connectedClustersPath
	for page := 0; ; page++ {
		result, err := api.Fetch[connection.ConnectionPage](requestPath)
		if err != nil {
			return nil, err
		}
		for _, conn := range result.Connections {
			// Meshery Server matches each `contexts` value against K8sContext.ID,
			// which it records in the connection metadata.
			id := contextIDFromConnection(conn)
			if id == "" {
				return nil, fmt.Errorf("cluster %q: %w", conn.Name, ErrClusterContextIDNotFound())
			}
			names = append(names, conn.Name)
			ids = append(ids, id)
		}
		if len(names) >= result.TotalCount {
			break
		}
		if len(result.Connections) == 0 {
			return nil, ErrDesignInvalidApiResponse("Connected Kubernetes cluster listing ended before reaching its total count")
		}
		// The server accepts pagesize=all but caps each page at 100.
		requestPath = fmt.Sprintf("%s&page=%d", connectedClustersPath, page+1)
	}
	if len(ids) == 0 {
		return nil, ErrNoConnectedClusters()
	}
	if utils.SilentFlag {
		return ids, nil
	}

	confirmed, err := utils.AskForConfirmation(fmt.Sprintf(
		"%s from %d connected Kubernetes cluster(s): %s. Are you sure you want to continue",
		action, len(names), strings.Join(names, ", "),
	))
	if err != nil {
		return nil, ErrConfirmClusterRemoval(err)
	}
	if !confirmed {
		return nil, nil
	}
	return ids, nil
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
