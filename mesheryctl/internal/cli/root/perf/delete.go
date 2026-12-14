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
	"fmt"
	"net/url"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	perfprofile "github.com/meshery/schemas/models/v1beta3/performance_profile"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var deleteCmd = &cobra.Command{
	Use:   "delete [profile-name]",
	Short: "Delete a performance profile",
	Long: `Delete a performance profile by name or UUID. Surrounding whitespace is trimmed
for name searches, but an exact match against the name as entered is preferred.
Unpadded UUIDs are looked up by ID. Padded UUIDs are checked as names first and
fall back to an ID lookup only when no matching name is found.
Find more information at: https://docs.meshery.io/reference/mesheryctl/perf/delete`,
	Example: `
// Delete a performance profile (asks for confirmation)
mesheryctl perf delete test-3

// Delete a performance profile without confirmation
mesheryctl perf delete test-3 --yes
`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return ErrNoProfileName()
		}
		if len(args) > 1 {
			return ErrorArgumentOverflow()
		}
		requestedName := args[0]
		profileName := strings.TrimSpace(requestedName)
		if profileName == "" {
			return ErrNoProfileName()
		}

		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return utils.ErrLoadConfig(err)
		}
		baseURL := mctlCfg.GetBaseMesheryURL()

		var profile perfprofile.PerformanceProfile
		if utils.IsUUID(profileName) && requestedName == profileName {
			p, err := fetchPerformanceProfile(baseURL, profileName)
			if err != nil {
				utils.Log.Error(err)
				return err
			}
			profile = *p
		} else {
			profiles, err := fetchAllPerformanceProfiles(baseURL, url.QueryEscape(profileName))
			if err != nil {
				utils.Log.Error(err)
				return err
			}

			// The search is a substring match, so prefer profiles named exactly as asked.
			// Stored names can keep surrounding spaces, so try the argument verbatim
			// before falling back to its trimmed form.
			matches := profiles[:0:0]
			matchedName := requestedName
			for _, p := range profiles {
				if p.Name == requestedName {
					matches = append(matches, p)
				}
			}
			if len(matches) == 0 && requestedName != profileName {
				matchedName = profileName
				for _, p := range profiles {
					if p.Name == profileName {
						matches = append(matches, p)
					}
				}
			}
			if len(matches) > 1 && utils.SilentFlag {
				return utils.ErrFlagsInvalid(fmt.Errorf("%d profiles are named '%s'; run without --yes to choose one", len(matches), matchedName))
			}

			found := false
			if len(matches) > 0 {
				index := 0
				if len(matches) > 1 {
					index, err = userPrompt("profile", "Enter index of the profile", profilesToStringArrays(matches))
					if err != nil {
						return ErrUserPrompt(err)
					}
				}
				profile = matches[index]
				found = true
			} else if requestedName != profileName && utils.IsUUID(profileName) {
				// A padded UUID argument keeps priority on a stored name with those
				// spaces, so select by ID only when no such name exists.
				p, err := fetchPerformanceProfile(baseURL, profileName)
				if err != nil {
					if meshkiterrors.GetCode(err) != ErrNoProfileFoundCode {
						utils.Log.Error(err)
						return err
					}
				} else {
					profile = *p
					found = true
				}
			}
			// --yes only authorizes the profile named, never a similarly named one.
			if !found {
				if utils.SilentFlag || len(profiles) == 0 {
					return ErrNoProfileFound()
				}
				index := 0
				if len(profiles) > 1 {
					index, err = userPrompt("profile", "Enter index of the profile", profilesToStringArrays(profiles))
					if err != nil {
						return ErrUserPrompt(err)
					}
				}
				profile = profiles[index]
			}
		}

		if !utils.SilentFlag {
			confirmed, err := utils.AskForConfirmation("Performance profile '" + profile.Name + "' (" + profile.ID.String() + ") will be deleted. Are you sure you want to continue")
			if err != nil {
				return err
			}
			if !confirmed {
				utils.Log.Info("Delete aborted.")
				return nil
			}
		}

		req, err := utils.NewRequest("DELETE", baseURL+"/api/performance/profiles/"+profile.ID.String(), nil)
		if err != nil {
			return err
		}
		resp, err := utils.MakeRequest(req)
		if err != nil {
			return err
		}
		defer utils.SafeClose(resp.Body)

		utils.Log.Infof("Performance profile '%s' (%s) deleted", profile.Name, profile.ID.String())
		return nil
	},
}
