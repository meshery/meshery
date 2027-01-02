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

package filter

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var filterExportFlags struct {
	OutputFile string
	Force      bool
}

var exportCmd = &cobra.Command{
	Use:   "export [filter-name | ID]",
	Short: "Export a WebAssembly filter",
	Long: `Download the WebAssembly (WASM) binary of a filter stored in Meshery.
The filter can be given by name or ID, or by a unique prefix of either, as with
'mesheryctl filter delete'. The file is written to [filter-name].wasm in the
current directory unless --output-file is set; the directory of
--output-file must already exist. An existing file is not overwritten
unless --force is given.
Find more information at: https://docs.meshery.io/reference/mesheryctl/filter/export`,
	Example: `
// Export a filter by name to [filter-name].wasm in the current directory
mesheryctl filter export [filter-name]

// Export a filter by ID to a chosen path
mesheryctl filter export [filter-id] --output-file my-filter.wasm

// Replace a file that already exists
mesheryctl filter export [filter-name] -o my-filter.wasm --force
	`,
	Args: func(cmd *cobra.Command, args []string) error {
		usage := "Usage: mesheryctl filter export [filter-name | ID]\nRun 'mesheryctl filter export --help' to see detailed help message"
		switch len(args) {
		case 0:
			return utils.ErrInvalidArgument(fmt.Errorf("%s\n\n%s", errFilterNameOrIDNotProvided, usage))
		case 1:
			if strings.TrimSpace(args[0]) == "" {
				return utils.ErrInvalidArgument(fmt.Errorf("%s\n\n%s", errFilterNameOrIDNotProvided, usage))
			}
			if cmd.Flags().Changed("output-file") && strings.TrimSpace(filterExportFlags.OutputFile) == "" {
				return utils.ErrInvalidArgument(fmt.Errorf("--output-file cannot be blank\n\n%s", usage))
			}
			return nil
		default:
			return utils.ErrInvalidArgument(fmt.Errorf("expected exactly one positional argument, got %d\n\n%s", len(args), usage))
		}
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		subCmdUsed := cmd.Name()

		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}
		baseURL := mctlCfg.GetBaseMesheryURL()

		filterArg := strings.TrimSpace(args[0])

		filterID, isValidID, err := utils.ValidId(baseURL, filterArg, "filter")
		if err != nil {
			return utils.ErrInvalidNameOrID(err)
		}

		var filterName string
		if !isValidID {
			var isValidName bool
			filterName, filterID, isValidName, err = utils.ValidName(baseURL, filterArg, "filter")
			if err != nil {
				return utils.ErrInvalidNameOrID(err)
			}
			if !isValidName {
				return ErrFilterNotFound(filterArg, subCmdUsed)
			}
		} else if filterExportFlags.OutputFile == "" {
			// An ID does not carry the name the default file name is built
			// from; with --output-file the name is not needed.
			filter, err := api.Fetch[models.MesheryFilter]("api/filter/" + filterID)
			if err != nil {
				return ErrExportFilter(err, filterID, subCmdUsed)
			}
			filterName = filter.Name
		}

		// Name the filter the way it was typed, as filter delete does.
		label := filterID
		if !isValidID {
			label = filterArg
		}

		data, err := api.FetchData("api/filter/download/" + filterID)
		if err != nil {
			return ErrExportFilter(err, label, subCmdUsed)
		}
		if len(data) == 0 {
			return ErrEmptyFilterFile(label, subCmdUsed)
		}

		outputFile := filterExportFlags.OutputFile
		if outputFile == "" {
			outputFile = exportFileName(filterName, filterID)
		}

		// Without --force the file is created exclusively, so a file that
		// appears after the download is never truncated.
		flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
		if filterExportFlags.Force {
			flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
		}
		f, err := os.OpenFile(outputFile, flags, 0o644)
		if errors.Is(err, fs.ErrExist) {
			return ErrFilterFileExists(outputFile, subCmdUsed)
		}
		if err != nil {
			return utils.ErrCreateFile(outputFile, err)
		}
		_, err = f.Write(data)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			// Remove the partial file this run created, so a rerun without
			// --force is not refused. With --force the old file was already
			// truncated, so there is nothing to restore.
			if !filterExportFlags.Force {
				_ = os.Remove(outputFile)
			}
			return utils.ErrCreateFile(outputFile, err)
		}

		utils.Log.Infof("Filter %s exported to %s", displayFilterName(filterName, filterID), outputFile)
		return nil
	},
}

// exportFileName builds the default output file name from the filter name.
// Anything other than letters, digits, '.', '-' and '_' becomes '-', so a name
// cannot point the file at another directory. A name with nothing usable
// falls back to the filter ID, and so does one too long for a file name.
func exportFileName(name, id string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	base := strings.Trim(b.String(), ".-")
	if base == "" {
		base = id
	}
	if !strings.HasSuffix(strings.ToLower(base), ".wasm") {
		base += ".wasm"
	}
	// 255 bytes is the usual limit for one path component.
	if len(base) > 255 {
		return id + ".wasm"
	}
	return base
}

func displayFilterName(name, id string) string {
	if strings.TrimSpace(name) == "" {
		return id
	}
	return name
}

func init() {
	exportCmd.Flags().StringVarP(&filterExportFlags.OutputFile, "output-file", "o", "", "(optional) path of the file to write (default: [filter-name].wasm in the current directory)")
	exportCmd.Flags().BoolVarP(&filterExportFlags.Force, "force", "f", false, "(optional) overwrite the output file if it already exists")
}
