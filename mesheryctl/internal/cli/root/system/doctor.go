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
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/cobra"
)

// doctorOutputFormat holds the --output-format flag: text (default), json or yaml.
var doctorOutputFormat string

// doctorStdout is where structured output is written; tests replace it.
var doctorStdout io.Writer = os.Stdout

func init() {
	// Register --platform so `mesheryctl system doctor --platform <docker|kubernetes>`
	// is accepted; NewHealthChecker reads utils.PlatformFlag to resolve the
	// effective platform for the run.
	doctorCmd.Flags().StringVarP(&utils.PlatformFlag, "platform", "p", "", "Platform to run diagnostics against (docker or kubernetes)")
	doctorCmd.Flags().StringVarP(&doctorOutputFormat, "output-format", "o", "text", "(optional) format to display in [text|json|yaml]")
}

// doctorResult is the machine-readable form of a doctor run. The auth token is
// never included, only whether one is configured.
type doctorResult struct {
	Context         string   `json:"context" yaml:"context"`
	Platform        string   `json:"platform" yaml:"platform"`
	Endpoint        string   `json:"endpoint" yaml:"endpoint"`
	Provider        string   `json:"provider,omitempty" yaml:"provider,omitempty"`
	TokenConfigured bool     `json:"tokenConfigured" yaml:"tokenConfigured"`
	Status          string   `json:"status" yaml:"status"`
	Issues          int      `json:"issues" yaml:"issues"`
	Messages        []string `json:"messages" yaml:"messages"`
}

// doctorCmd summarizes the active Meshery context and runs the full suite of
// platform-appropriate health checks in a single command, then prints a
// consolidated verdict. It lets users diagnose a broken Meshery setup without
// having to run each `mesheryctl system check` variant individually.
var doctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Diagnose the health of your Meshery setup",
	Long: `Doctor prints the active Meshery context (endpoint, platform, provider and
whether its token file exists) and then runs the full set of platform-appropriate
health checks - Docker or Kubernetes, component, version and operator checks - in a
single command, finishing with a consolidated verdict. It exits non-zero if any
check reports an issue. Unsupported platforms are rejected. Use --output-format
json or yaml to get the result in a machine-readable form; there,
tokenConfigured is true only when the token file exists.`,
	Example: `
// Diagnose the current Meshery setup
mesheryctl system doctor

// Get the result as JSON for use in scripts
mesheryctl system doctor --output-format json`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\nUsage: mesheryctl system doctor\nRun 'mesheryctl system doctor --help' to see detailed help message"))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		format := strings.ToLower(doctorOutputFormat)
		structured := format != "text"
		if structured {
			if err := display.ValidateOutputFormat(format); err != nil {
				return utils.ErrInvalidArgument(fmt.Errorf("invalid output format %q: choose text, json, or yaml", doctorOutputFormat))
			}
		}

		hc, err := NewHealthChecker(&HealthCheckOptions{
			PrintLogs:         true,
			IsPreRunE:         false,
			Subcommand:        cmd.Use,
			AggregateFailures: true,
			Context:           commandContext(cmd),
		})
		if err != nil {
			if meshkiterrors.GetCode(err) == ErrUnsupportedPlatformCode {
				return err
			}
			hcErr := ErrHealthCheckFailed(err)
			return hcErr
		}

		// Use the context NewHealthChecker already resolved, so a --platform
		// override is honoured. GetCurrentContext would return a fresh copy of
		// the saved context and silently drop the override.
		currContext := hc.context
		currPlatform := currContext.GetPlatform()
		if currPlatform != platformDocker && currPlatform != platformKubernetes {
			platErr := ErrUnsupportedPlatform(currPlatform, utils.CfgFile)
			return platErr
		}

		// In structured mode the checks keep logging exactly as in text mode (so
		// the issue count is identical), but the log output is captured instead
		// of reaching stdout, which must carry only the result document.
		tokenState := doctorTokenState(hc.mctlCfg, hc.mctlCfg.GetCurrentContextName())
		var logged bytes.Buffer
		if structured {
			utils.Log.UpdateLogOutput(&logged)
			defer utils.Log.UpdateLogOutput(os.Stderr)
		} else {
			// Render the whole header from the one effective context (currContext),
			// which already honours --context and --platform, so the endpoint can never
			// describe a different context than the platform/provider/token beside it.
			utils.Log.Info(doctorContextSummary(hc.mctlCfg.GetCurrentContextName(), currContext, tokenState))
		}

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

		if structured {
			result := buildDoctorResult(hc.mctlCfg.GetCurrentContextName(), currContext, tokenState, failure, checkErrors, logged.String())
			formatter, err := (&display.OutputFormatterFactory[doctorResult]{}).New(format, result)
			if err != nil {
				return err
			}
			if err := formatter.WithOutput(doctorStdout).Display(); err != nil {
				return err
			}
			// Same exit behaviour as text mode: non-zero when issues were found.
			_, verdictErr := doctorVerdict(failure, checkErrors)
			return verdictErr
		}

		summary, verdictErr := doctorVerdict(failure, checkErrors)
		utils.Log.Info(summary)
		return verdictErr
	},
}

// buildDoctorResult assembles the structured result. The issue count matches
// doctorVerdict (logged failures plus returned errors). Messages come from the
// "!!" lines the checks logged plus the detail lines of returned errors, with
// cross-source duplicates removed. The token is never included, only tokenConfigured.
func buildDoctorResult(name string, ctx *config.Context, tokenState string, failures int, checkErrors []error, logged string) doctorResult {
	issues := failures + len(checkErrors)
	status := "ok"
	if issues > 0 {
		status = "issues_found"
	}

	messages := []string{}
	clean := func(line string) string {
		return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "!!"))
	}

	// Logged failures are kept as-is, including repeats: two checks that log
	// the identical line are two issues and must be two messages.
	loggedSet := map[string]bool{}
	for _, line := range strings.Split(logged, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "!!") {
			continue
		}
		if m := clean(line); m != "" {
			loggedSet[m] = true
			messages = append(messages, m)
		}
	}
	// A returned error line is dropped only when the same failure was already
	// logged (the cross-source duplicate).
	for _, e := range checkErrors {
		if e == nil {
			continue
		}
		for _, line := range strings.Split(e.Error(), "\n") {
			if m := clean(line); m != "" && !loggedSet[m] {
				messages = append(messages, m)
			}
		}
	}

	return doctorResult{
		Context:         name,
		Platform:        ctx.GetPlatform(),
		Endpoint:        ctx.GetEndpoint(),
		Provider:        ctx.Provider,
		TokenConfigured: tokenState == doctorTokenConfigured,
		Status:          status,
		Issues:          issues,
		Messages:        messages,
	}
}

// doctorContextSummary renders the doctor header from a single resolved context
// so the context name, endpoint, platform, provider and token state all describe
// the same effective context (honouring --context and --platform) instead of
// mixing the saved and effective contexts.
func doctorContextSummary(name string, ctx *config.Context, tokenState string) string {
	var b strings.Builder
	b.WriteString("Meshery Doctor\n--------------")
	fmt.Fprintf(&b, "\nContext  : %s", name)
	fmt.Fprintf(&b, "\nPlatform : %s", ctx.GetPlatform())
	fmt.Fprintf(&b, "\nEndpoint : %s", ctx.GetEndpoint())
	if ctx.Provider != "" {
		fmt.Fprintf(&b, "\nProvider : %s", ctx.Provider)
	}
	fmt.Fprintf(&b, "\nToken    : %s", tokenState)
	return b.String()
}

const doctorTokenConfigured = "configured"

// doctorTokenState describes the token of the named context without reading
// it or writing the meshconfig: "not set" when the context names no token, a
// "not found" message when its file does not exist, the reason when the path
// cannot be checked or is not a regular file, and otherwise "configured". The
// token is resolved as requests resolve it (utils.EnsureContextToken), so one
// missing from the meshconfig means auth.json.
func doctorTokenState(mctlCfg *config.MesheryCtlConfig, contextName string) string {
	token, err := mctlCfg.GetTokenForContext(contextName)
	if token.Name == "" {
		return "not set"
	}
	if err != nil {
		token.Location = utils.AuthConfigFile
	}
	// GetTokenLocation does not fail; it only builds the path.
	location, _ := utils.GetTokenLocation(token)
	info, err := os.Stat(location)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Sprintf("%s not found at %s", token.Name, location)
	case err != nil:
		return fmt.Sprintf("%s cannot be checked at %s: %v", token.Name, location, err)
	case !info.Mode().IsRegular():
		return fmt.Sprintf("%s at %s is not a regular file", token.Name, location)
	}
	return doctorTokenConfigured
}

// doctorVerdict counts logged failures and returned errors separately so that
// even a check that logs an issue and returns nil affects the exit status.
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
	// The count is rendered once, through the returned error, so the root
	// command does not repeat it and it is not mislabelled as an
	// initialization failure.
	return summary, fmt.Errorf("doctor found %d issue(s); review the messages above and apply the suggested fixes", issues)
}
