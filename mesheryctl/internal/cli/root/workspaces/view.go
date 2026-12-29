package workspaces

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/viewoutput"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/v1beta3/workspace"
	"github.com/spf13/cobra"
)

type workspaceViewFlags struct {
	OutputFormat string `json:"output-format" validate:"required,oneof=json yaml"`
	Save         bool   `json:"save" validate:"boolean"`
	OrgID        string `json:"orgId" validate:"required,uuid"`
}

var workspaceViewFlagsProvided workspaceViewFlags

func formatWorkspaceLabel(rows []workspace.AvailableWorkspace) []string {
	labels := []string{}
	for _, w := range rows {
		labels = append(labels, fmt.Sprintf("%s (ID: %s)", w.Name, w.ID.String()))
	}
	return labels
}

func findExactWorkspaceNameMatches(name, orgID string) ([]workspace.AvailableWorkspace, error) {
	const pageSize = 10

	matches := []workspace.AvailableWorkspace{}
	seenWorkspaceIDs := make(map[uuid.UUID]struct{})
	for page := 0; ; page++ {
		query := url.Values{}
		query.Set("orgId", orgID)
		query.Set("page", fmt.Sprintf("%d", page))
		query.Set("pagesize", fmt.Sprintf("%d", pageSize))
		query.Set("search", name)

		data, err := api.Fetch[workspace.WorkspacePage](fmt.Sprintf("%s?%s", workspacesApiPath, query.Encode()))
		if err != nil {
			return nil, err
		}
		if data == nil || len(data.Workspaces) == 0 {
			break
		}

		for _, candidate := range data.Workspaces {
			if candidate.Name != name {
				continue
			}

			if _, exists := seenWorkspaceIDs[candidate.ID]; exists {
				continue
			}

			seenWorkspaceIDs[candidate.ID] = struct{}{}
			matches = append(matches, candidate)
		}

		if len(data.Workspaces) < pageSize {
			break
		}
	}

	return matches, nil
}

var viewWorkspaceCmd = &cobra.Command{
	Use:   "view [workspace-name|workspace-id]",
	Short: "View a workspace",
	Long: `View a workspace by its ID or name. UUID-shaped names are searched as names if an ID lookup returns not found.
Find more information at: https://docs.meshery.io/reference/mesheryctl/workspace/view`,
	Example: `
// View details of a specific workspace by ID
mesheryctl workspace view [workspace-id] --orgId [orgId]

// View details of a specific workspace by name
mesheryctl workspace view [workspace-name] --orgId [orgId]

// View details of a specific workspace in JSON format
mesheryctl workspace view [workspace-id] --orgId [orgId] --output-format json

// View details of a specific workspace and save it to a file
mesheryctl workspace view [workspace-id] --orgId [orgId] --output-format json --save
	`,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		workspaceViewFlagsProvided.OrgID = strings.TrimSpace(workspaceViewFlagsProvided.OrgID)

		// The output format is case-insensitive, as in the rest of the CLI;
		// the oneof tag below is not, so normalize the value first.
		workspaceViewFlagsProvided.OutputFormat = strings.ToLower(strings.TrimSpace(workspaceViewFlagsProvided.OutputFormat))

		return mesheryctlflags.ValidateCmdFlags(cmd, &workspaceViewFlagsProvided)
	},
	Args: func(cmd *cobra.Command, args []string) error {
		const errMsg = "Usage: mesheryctl workspace view [workspace-name|workspace-id]\nRun 'mesheryctl workspace view --help' to see detailed help message"
		if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
			return utils.ErrInvalidArgument(fmt.Errorf("please provide exactly one workspace name or ID\n\n%v", errMsg))
		}

		return nil
	},

	RunE: func(cmd *cobra.Command, args []string) error {
		workspaceNameOrID := strings.TrimSpace(args[0])
		var selectedWorkspace workspace.AvailableWorkspace

		var urlPath string

		viewUrlValue := url.Values{}
		viewUrlValue.Add("orgId", workspaceViewFlagsProvided.OrgID)

		isUUID := utils.IsUUID(workspaceNameOrID)
		shouldSearchByName := !isUUID

		if isUUID {
			query := url.Values{}
			query.Set("orgId", workspaceViewFlagsProvided.OrgID)

			urlPath = fmt.Sprintf("%s/%s?%s", workspacesApiPath, url.PathEscape(workspaceNameOrID), query.Encode())

			fetchedWorkspace, err := api.Fetch[workspace.AvailableWorkspace](urlPath)

			if err != nil {
				if errors.GetCode(err) == utils.ErrNotFoundCode {
					shouldSearchByName = true
				} else {
					return err
				}
			}

			if err == nil {
				if fetchedWorkspace == nil {
					fmt.Println("No workspace(s) found for the given name or ID:", workspaceNameOrID)
					return nil
				}

				selectedWorkspace = *fetchedWorkspace
			}
		}

		if shouldSearchByName {
			selectedAvailableWorkspace := new(workspace.AvailableWorkspace)

			if isUUID {
				matches, err := findExactWorkspaceNameMatches(workspaceNameOrID, workspaceViewFlagsProvided.OrgID)
				if err != nil {
					return err
				}

				switch len(matches) {
				case 0:
					return utils.ErrNotFound(
						fmt.Errorf("no workspace found for the given name or ID: %s", workspaceNameOrID),
					)
				case 1:
					*selectedAvailableWorkspace = matches[0]
				default:
					if !utils.IsInteractiveTerminal() {
						return display.ErrAmbiguousSelection(int64(len(matches)))
					}
					selected, _, err := display.SelectFromPagedResults(
						matches,
						formatWorkspaceLabel,
						len(matches),
						0,
						int64(len(matches)),
					)
					if err != nil {
						return err
					}
					*selectedAvailableWorkspace = selected
				}
			} else {
				urlPath = fmt.Sprintf("%s?%s", workspacesApiPath, viewUrlValue.Encode())
				displayData := display.DisplayDataAsync{
					UrlPath:        urlPath,
					SearchTerm:     workspaceNameOrID,
					ErrNotFoundMsg: fmt.Sprintf("no workspace found for the given name or ID: %s", workspaceNameOrID),
				}

				err := display.PromptAsyncPagination(
					displayData,
					formatWorkspaceLabel,
					func(data *workspace.WorkspacePage) ([]workspace.AvailableWorkspace, int64) {
						if data == nil {
							return nil, 0
						}
						return data.Workspaces, int64(data.TotalCount)
					},
					selectedAvailableWorkspace,
				)
				if err != nil {
					return err
				}
			}

			if selectedAvailableWorkspace.ID == uuid.Nil {
				fmt.Println("No workspace(s) found for the given name or ID:", workspaceNameOrID)
				return nil
			}

			query := url.Values{}
			query.Set("orgId", workspaceViewFlagsProvided.OrgID)

			urlPath = fmt.Sprintf("%s/%s?%s", workspacesApiPath, url.PathEscape(selectedAvailableWorkspace.ID.String()), query.Encode())

			fetchedWorkspace, err := api.Fetch[workspace.AvailableWorkspace](urlPath)
			if err != nil {
				return err
			}

			if fetchedWorkspace == nil {
				fmt.Println("No workspace(s) found for the given name or ID:", workspaceNameOrID)
				return nil
			}

			selectedWorkspace = *fetchedWorkspace
		}

		savePath := ""

		if workspaceViewFlagsProvided.Save {
			fileName := filepath.Join(
				utils.MesheryFolder,
				formatWorkspaceSaveFileName(
					selectedWorkspace.Name,
					selectedWorkspace.ID.String(),
					workspaceViewFlagsProvided.OutputFormat,
				),
			)

			savePath = fileName
		}

		return viewoutput.HandleViewOutput(
			workspaceViewFlagsProvided.OutputFormat,
			selectedWorkspace,
			cmd.OutOrStdout(),
			savePath,
		)
	},
}

func init() {
	viewWorkspaceCmd.Flags().StringVarP(&workspaceViewFlagsProvided.OutputFormat, "output-format", "o", "yaml", "(optional) format to display in [json|yaml]")
	viewWorkspaceCmd.Flags().BoolVarP(&workspaceViewFlagsProvided.Save, "save", "s", false, "(optional) save output as a JSON/YAML file")
	viewWorkspaceCmd.Flags().StringVarP(&workspaceViewFlagsProvided.OrgID, "orgId", "", "", "(required) organization ID")
}

// formatWorkspaceSaveFileName includes the short ID so two different
// same-named workspaces save to different files instead of overwriting
// each other. An empty name falls back to the full ID, and a zero ID
// falls back to "unknown".
func formatWorkspaceSaveFileName(name string, id string, outputFormat string) string {
	rawID := utils.SanitizeFileName(id)
	isZeroID := rawID == "" || rawID == "00000000-0000-0000-0000-000000000000"
	shortID := utils.TruncateID(rawID)
	if isZeroID {
		shortID = "unknown"
	}
	sanitizedName := utils.SanitizeFileName(name)
	if sanitizedName == "" {
		if isZeroID {
			return fmt.Sprintf("workspace_unknown.%s", outputFormat)
		}
		return fmt.Sprintf("workspace_%s.%s", rawID, outputFormat)
	}
	return fmt.Sprintf("workspace_%s_%s.%s", sanitizedName, shortID, outputFormat)
}
