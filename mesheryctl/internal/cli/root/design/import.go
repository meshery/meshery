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
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	pattern "github.com/meshery/schemas/models/v1beta3/design"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	utilnet "k8s.io/apimachinery/pkg/util/net"
)

var name string
var sourceType string

var importCmd = &cobra.Command{
	Use:   "import",
	Short: "Import a Meshery design",
	Long: `
		Import Helm Charts, Kubernetes Manifest, Docker Compose or Meshery designs by passing
		remote URL or local file system path to the file.
		When the server returns the saved design, component and relationship counts are printed to stderr.

		The --source-type (-s) flag is deprecated and accepted only for backward compatibility:
		its value is ignored and the source type is detected automatically. It will be removed in
		a future release.

		YAML files and Meshery Design JSON files are accepted. Helm charts are
		accepted as TGZ archives, and Meshery Design OCI images as TAR archives.
		A gzip-compressed design archive (.tar.gz) is not supported; export it as
		a plain TAR with 'mesheryctl design export --type oci'. ZIP archives are
		supported for Kustomize packages.

		The legacy 'mesheryctl app import' command is no longer available. Use this command to
		import a Docker Compose application as a design.

		If you are providing remote URL, it should be a direct URL to a downloadable file.
		For example, if the file is stored on GitHub, the URL should be 'https://raw.githubusercontent.com/path-to-file'.
	`,
	Example: `
// Import design manifest
mesheryctl design import -f [file/URL] -n [name]

// Import a Docker Compose application
mesheryctl design import -f docker-compose.yaml -n my-app

// Import a Kubernetes manifest
mesheryctl design import -f deployment.yaml -n my-app

mesheryctl design import -f design.tar
mesheryctl design import -f design.yml -n design-name
	`,
	Args: func(cmd *cobra.Command, args []string) error {
		const errMsg = "Usage: mesheryctl design import -f [file/URL] -n [name]\n"
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("design import does not accept positional arguments\n\n%s", errMsg))
		}
		name = strings.TrimSpace(name)
		if cmd.Flags().Changed("name") && name == "" {
			return utils.ErrInvalidArgument(fmt.Errorf("flag --name must not be blank"))
		}
		file = strings.TrimSpace(file)
		if file == "" {
			utils.Log.Debug("File path not provided\n" + errMsg)
			return ErrDesignFileNotProvided()
		}

		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		var err error
		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}

		patternURL := mctlCfg.GetBaseMesheryURL() + "/api/pattern/import"

		pattern, err := importPattern(file, patternURL)
		if err != nil {
			return err
		}

		utils.Log.Infof("The design file '%s' has been imported. Design ID: %s", pattern.Name, utils.TruncateID(utils.FormatUUID(pattern.ID, "N/A")))
		if summary := designSummary(pattern.PatternFile); summary != "" {
			cmd.PrintErrln(summary)
		}

		return nil
	},
}

// marshalDesignImportBody builds the `POST /api/pattern/import` request body
// through the schemas-generated union type rather than a hand-written
// map[string]interface{}. The wire field names - notably camelCase `fileName` -
// then come from the generated struct tags, so they cannot drift from the
// contract: sending the legacy snake_case `file_name` leaves the server's oneOf
// unmatched and the request is rejected with "Invalid design import request"
// (meshery-server-1422), the bug this endpoint regressed with before.
//
// `variant` selects the oneOf arm via the generated
// FromMesheryPatternImport{File,URL}Payload builders.
func marshalDesignImportBody(variant func(*pattern.MesheryPatternImportRequestBody) error) ([]byte, error) {
	var body pattern.MesheryPatternImportRequestBody
	if err := variant(&body); err != nil {
		return nil, utils.ErrMarshal(err)
	}

	jsonValues, err := json.Marshal(body)
	if err != nil {
		return nil, utils.ErrMarshal(err)
	}
	return jsonValues, nil
}

// importPattern saves a design from a local file or a URL through
// `POST /api/pattern/import`, named after the --name flag or else the file.
func importPattern(file string, patternURL string) (*models.MesheryPattern, error) {
	// If design name is not provided
	// use file name as default
	var patternName string
	fileName := filepath.Base(file)
	parsedURL, err := parseDesignImportURL(file)
	if err != nil {
		return nil, err
	}
	if parsedURL != nil {
		fileName = path.Base(parsedURL.Path)
		if name == "" && (fileName == "." || fileName == "/") {
			return nil, utils.ErrParsingUrl(fmt.Errorf("URL %q has no file name in its path; pass --name to set the design name", file))
		}
	}
	if name == "" {
		patternName = fileName
	} else {
		patternName = name
	}

	// Check if the design is a file or a URL and build the matching oneOf arm.
	if parsedURL == nil {
		content, err := os.ReadFile(file)
		if err != nil {
			return nil, utils.ErrFileRead(err)
		}
		if err := ensureDesignContent(content); err != nil {
			return nil, err
		}

		return importDesignFile(patternURL, patternName, fileName, content)
	}

	jsonValues, err := marshalDesignImportBody(func(body *pattern.MesheryPatternImportRequestBody) error {
		return body.FromMesheryPatternImportURLPayload(pattern.MesheryPatternImportURLPayload{
			Name: &patternName,
			Url:  file,
		})
	})
	if err != nil {
		return nil, err
	}

	imported, err := postDesignImport(patternURL, jsonValues)
	if err != nil {
		return nil, err
	}
	utils.Log.Debug("Fetched the design from the remote host")
	return imported, nil
}

// parseDesignImportURL returns a parsed URL for supported remote sources and
// nil for local files. Existing paths and Windows drive-letter paths remain
// local even when url.Parse would interpret their prefixes as schemes.
func parseDesignImportURL(file string) (*url.URL, error) {
	if isWindowsDrivePath(file) {
		return nil, nil
	}
	// Only a "://" marks a remote source here. Everything else - including
	// colon file names like "2024:designs/design.yml" whose prefix url.Parse
	// would reject as an invalid scheme - keeps the local-file error path.
	if !strings.Contains(file, "://") {
		return nil, nil
	}
	if _, err := os.Stat(file); err == nil {
		return nil, nil
	}

	parsed, err := url.Parse(file)
	if err != nil {
		return nil, utils.ErrParsingUrl(err)
	}
	if parsed.Scheme == "" {
		return nil, nil
	}

	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, ErrInvalidDesignFile(fmt.Errorf("unsupported URL scheme %q: only http and https are supported", parsed.Scheme))
	}
	if parsed.Hostname() == "" {
		return nil, ErrInvalidDesignFile(fmt.Errorf("URL %q must include a host", file))
	}
	return parsed, nil
}

func isWindowsDrivePath(file string) bool {
	if len(file) < 2 || file[1] != ':' {
		return false
	}
	drive := file[0]
	if (drive < 'a' || drive > 'z') && (drive < 'A' || drive > 'Z') {
		return false
	}
	// A drive letter followed by "//" is a single-letter URL scheme such as
	// "x://example.com/design.yaml", not a Windows path.
	return !strings.HasPrefix(file[2:], "//")
}

// importDesignFile saves a design from its file content through
// `POST /api/pattern/import` and returns the saved design.
func importDesignFile(patternURL, patternName, fileName string, content []byte) (*models.MesheryPattern, error) {
	jsonValues, err := marshalDesignImportBody(func(body *pattern.MesheryPatternImportRequestBody) error {
		return body.FromMesheryPatternImportFilePayload(pattern.MesheryPatternImportFilePayload{
			Name:     &patternName,
			File:     content,
			FileName: fileName,
		})
	})
	if err != nil {
		return nil, err
	}

	imported, err := postDesignImport(patternURL, jsonValues)
	if err != nil {
		return nil, err
	}
	utils.Log.Debug("design file saved")
	return imported, nil
}

// postDesignImport POSTs an already-marshalled import body and returns the
// first design from the response collection. Both oneOf arms share it so the
// response handling cannot drift between them - the divergence that let the
// snake_case `file_name` bug survive in only one arm.
func postDesignImport(patternURL string, jsonValues []byte) (*models.MesheryPattern, error) {
	req, err := utils.NewRequest("POST", patternURL, bytes.NewBuffer(jsonValues))
	if err != nil {
		return nil, utils.ErrCreatingRequest(err)
	}

	resp, err := utils.MakeRequest(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		utils.Log.Debug("failed to read response body")
		return nil, utils.ErrReadResponseBody(err)
	}

	var response []*models.MesheryPattern
	if err := json.Unmarshal(body, &response); err != nil {
		utils.Log.Debug("failed to unmarshal JSON response")
		return nil, utils.ErrUnmarshal(err)
	}

	// The server returns the saved design(s) as a collection. Guard the index
	// so an empty (or null) collection surfaces as a structured error instead
	// of panicking with an out-of-range index.
	if len(response) == 0 || response[0] == nil {
		return nil, ErrDesignInvalidApiResponse("design import returned no design")
	}

	// The server saved the design but may have something to say about it, for
	// example that a Helm chart was only partly read.
	warnings, errs := utilnet.ParseWarningHeaders(resp.Header.Values("Warning"))
	for _, err := range errs {
		utils.Log.Debugf("ignoring a malformed Warning header: %v", err)
	}
	for _, warning := range warnings {
		utils.Log.Warnf("%s", warning.Text)
	}

	return response[0], nil
}

func init() {
	importCmd.Flags().StringVarP(&file, "file", "f", "", "Path/URL to design file")
	importCmd.Flags().StringVarP(&sourceType, "source-type", "s", "", "Deprecated and ignored; the source type is detected automatically")
	_ = importCmd.Flags().MarkDeprecated("source-type", "the source type is now detected automatically; this flag is ignored and will be removed in a future release")
	importCmd.Flags().StringVarP(&name, "name", "n", "", "Name for the design file")
}

func readPatternFromFile(filePath string) (*pattern.PatternFile, error) {
	fileContent, err := os.ReadFile(filePath)
	if err != nil {
		return nil, utils.ErrFileRead(err)
	}
	if err := ensureSingleDesignContent(fileContent); err != nil {
		return nil, err
	}

	patternFile, err := parsePatternForDeploy(string(fileContent))
	if err != nil {
		return nil, err
	}

	return patternFile, nil
}
