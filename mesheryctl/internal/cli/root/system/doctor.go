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

package system

import (
	"fmt"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/cobra"
)

func init() {
	// Register --platform so `mesheryctl system doctor --platform <docker|kubernetes>`
	// is accepted; NewHealthChecker reads utils.PlatformFlag to resolve the
	// effective platform for the run.
	doctorCmd.Flags().StringVarP(&utils.PlatformFlag, "platform", "p", "", "Platform to run diagnostics against (docker or kubernetes)")
}

// doctorCmd summarizes the active Meshery context and runs the full suite of
// platform-appropriate health checks in a single command, then prints a
// consolidated verdict. It lets users diagnose a broken Meshery setup without
// having to run each `mesheryctl system check` variant individually.
var doctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Diagnose the health of your Meshery setup",
	Long: `Doctor prints the active Meshery context (endpoint, platform, provider and
whether a token is configured) and then runs the full set of platform-appropriate
health checks - Docker or Kubernetes, component, version and operator checks - in a
single command, finishing with a consolidated verdict. It exits non-zero if any
check reports an issue. Unsupported platforms are rejected.`,
	Example: `
// Diagnose the current Meshery setup
mesheryctl system doctor`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\nUsage: mesheryctl system doctor\nRun 'mesheryctl system doctor --help' to see detailed help message"))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		hc, err := NewHealthChecker(&HealthCheckOptions{
			PrintLogs:  true,
			IsPreRunE:  false,
			Subcommand: cmd.Use,
		})
		if err != nil {
			if meshkiterrors.GetCode(err) == ErrUnsupportedPlatformCode {
				return err
			}
			hcErr := ErrHealthCheckFailed(err)
			utils.Log.Error(hcErr)
			return hcErr
		}

		// Use the context NewHealthChecker already resolved, so a --platform
		// override is honoured. GetCurrentContext would return a fresh copy of
		// the saved context and silently drop the override.
		currContext := hc.context
		currPlatform := currContext.GetPlatform()
		if currPlatform != platformDocker && currPlatform != platformKubernetes {
			platErr := ErrUnsupportedPlatform(currPlatform, utils.CfgFile)
			utils.Log.Error(platErr)
			return platErr
		}

		// Render the whole header from the one effective context (currContext),
		// which already honours --context and --platform, so the endpoint can never
		// describe a different context than the platform/provider/token beside it.
		utils.Log.Info(doctorContextSummary(hc.mctlCfg.GetCurrentContextName(), currContext))

		// Run the full suite of checks appropriate for the current platform,
		// mirroring a flagless `mesheryctl system check`.
		hc.Options.RunComponentChecks = true
		hc.Options.RunVersionChecks = true
		hc.Options.RunDockerChecks = currPlatform == platformDocker
		hc.Options.RunKubernetesChecks = currPlatform == platformKubernetes
		// Operator (and its MeshSync/Broker) checks only apply on Kubernetes.
		hc.Options.RunOperatorChecks = currPlatform == platformKubernetes

		// failure is the package-level counter the checks increment for every
		// issue they log (each check runs with PrintLogs enabled, so a logged
		// issue bumps failure and returns nil). A check instead returns a
		// non-nil error for a separate issue or an unexpected failure.
		// doctorVerdict adds these sources so both kinds count toward the exit.
		failure = 0
		var checkErrors []error
		runCheck := func(check func() error) {
			if err := check(); err != nil {
				checkErrors = append(checkErrors, err)
			}
		}

		if hc.Options.RunDockerChecks {
			runCheck(hc.runDockerHealthChecks)
		}
		if hc.Options.RunKubernetesChecks {
			runCheck(hc.runKubernetesHealthChecks)
		}
		if hc.Options.RunVersionChecks {
			runCheck(hc.runMesheryVersionHealthChecks)
		}
		if hc.Options.RunComponentChecks {
			runCheck(hc.runComponentsHealthChecks)
		}
		if hc.Options.RunOperatorChecks {
			runCheck(hc.runOperatorHealthChecks)
		}

		summary, verdictErr := doctorVerdict(failure, checkErrors)
		utils.Log.Info(summary)
		return verdictErr
	},
}

// doctorVerdict builds the consolidated summary line and the error that
// `system doctor` returns, from the number of issues the checks logged
// (failure) and the errors they returned.
//
// Logged-only issues increment failure and return nil. Separate errors that
// accompany logged output are returned in checkErrors, so the total counts both
// sources. The returned error is non-nil whenever any issue was found —
// including logged-only failures that carry no returned error — so the printed
// verdict and the process exit status can never disagree.
// doctorContextSummary renders the doctor header from a single resolved context
// so the context name, endpoint, platform, provider and token state all describe
// the same effective context (honouring --context and --platform) instead of
// mixing the saved and effective contexts.
func doctorContextSummary(name string, ctx *config.Context) string {
	var b strings.Builder
	b.WriteString("Meshery Doctor\n--------------")
	b.WriteString(fmt.Sprintf("\nContext  : %s", name))
	b.WriteString(fmt.Sprintf("\nPlatform : %s", ctx.GetPlatform()))
	b.WriteString(fmt.Sprintf("\nEndpoint : %s", ctx.GetEndpoint()))
	if ctx.Provider != "" {
		b.WriteString(fmt.Sprintf("\nProvider : %s", ctx.Provider))
	}
	if ctx.Token != "" {
		b.WriteString("\nToken    : configured")
	} else {
		b.WriteString("\nToken    : not set")
	}
	return b.String()
}

func doctorVerdict(failure int, checkErrors []error) (string, error) {
	issues := failure + len(checkErrors)
	if issues == 0 {
		return "\n--------------\n✓✓ All checks passed. Your Meshery setup looks healthy.", nil
	}
	// Surface the actionable detail of each returned error. Checks that already
	// logged their diagnostic prefix it with "!!", so those lines are skipped to
	// avoid repeating them; errors returned without being logged (for example a
	// missing authentication token) are printed so the verdict never points to
	// messages that are not there.
	var details []string
	seen := map[string]bool{}
	for _, e := range checkErrors {
		if e == nil {
			continue
		}
		for _, line := range strings.Split(strings.TrimSpace(e.Error()), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "!!") || seen[line] {
				continue
			}
			seen[line] = true
			details = append(details, "!! "+line)
		}
	}
	summary := "\n--------------"
	if len(details) > 0 {
		summary += "\n" + strings.Join(details, "\n")
	}
	summary += fmt.Sprintf("\n!! %d issue(s) found. Review the messages above and apply the suggested fixes.", issues)
	return summary, ErrHealthCheckFailed(fmt.Errorf("%d issue(s) found", issues))
}
