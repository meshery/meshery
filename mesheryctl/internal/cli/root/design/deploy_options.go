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
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/cobra"
)

// maxDeployWaitTimeout mirrors maxWaitTimeout in server/handlers/design_engine_handler.go.
const maxDeployWaitTimeout = 30 * time.Minute

type designDeployOptions struct {
	Wait        bool
	WaitTimeout string
	DryRun      bool
}

type deploymentSummaryEntry struct {
	CompName       string          `json:"CompName"`
	Success        bool            `json:"Success"`
	Message        string          `json:"Message"`
	Error          json.RawMessage `json:"Error"`
	IsPrerequisite bool            `json:"IsPrerequisite"`
}

type deploymentContextResult struct {
	Summary []deploymentSummaryEntry `json:"Summary"`
}

func (o *designDeployOptions) registerFlags(cmd *cobra.Command) {
	cmd.Flags().BoolVar(&o.Wait, "wait", false, "Wait for design resources to reach the desired state")
	cmd.Flags().StringVar(&o.WaitTimeout, "wait-timeout", "", "Maximum time to wait per resource when --wait is set (Go duration, e.g. 90s, 2m; max 30m)")
	cmd.Flags().BoolVar(&o.DryRun, "dry-run", false, "Perform a server-side dry run without applying changes")
}

func (o *designDeployOptions) waitTimeoutSupplied(cmd *cobra.Command) bool {
	if cmd != nil && cmd.Flags().Changed("wait-timeout") {
		return true
	}
	return o.WaitTimeout != ""
}

func (o *designDeployOptions) anySet(cmd *cobra.Command) bool {
	return o.Wait || o.waitTimeoutSupplied(cmd) || o.DryRun
}

func (o *designDeployOptions) validate(cmd *cobra.Command) error {
	timeoutSet := o.waitTimeoutSupplied(cmd)
	trimmedWaitTimeout := strings.TrimSpace(o.WaitTimeout)

	if o.Wait && o.DryRun {
		return utils.ErrInvalidArgument(fmt.Errorf("--dry-run and --wait cannot be used together"))
	}

	if timeoutSet && !o.Wait {
		return utils.ErrInvalidArgument(fmt.Errorf("--wait-timeout requires --wait"))
	}

	if timeoutSet {
		if trimmedWaitTimeout == "" {
			return utils.ErrInvalidArgument(fmt.Errorf("--wait-timeout cannot be empty"))
		}
		parsedTimeout, err := time.ParseDuration(trimmedWaitTimeout)
		if err != nil {
			return utils.ErrInvalidArgument(fmt.Errorf("--wait-timeout %q is not a valid duration: %w", trimmedWaitTimeout, err))
		}
		if parsedTimeout <= 0 || parsedTimeout > maxDeployWaitTimeout {
			return utils.ErrInvalidArgument(fmt.Errorf("--wait-timeout must be a positive duration no greater than %s", maxDeployWaitTimeout))
		}
	}

	return nil
}

func (o *designDeployOptions) applyQueryParams(baseURL string) string {
	params := url.Values{}
	if o.DryRun {
		params.Set("dryRun", "true")
	}
	if o.Wait {
		params.Set("wait", "true")
		if trimmedWaitTimeout := strings.TrimSpace(o.WaitTimeout); trimmedWaitTimeout != "" {
			params.Set("waitTimeout", trimmedWaitTimeout)
		}
	}
	if len(params) == 0 {
		return baseURL
	}
	return baseURL + "?" + params.Encode()
}

// checkWaitResponse inspects the HTTP 200 JSON payload returned by
// /api/pattern/deploy when --wait is enabled. The server may return 200 with
// per-component wait failures (while skipping fail-forward prerequisites,
// matching server/models/pattern/stages/provision.go).
func checkWaitResponse(action string, body []byte) error {
	var results map[string]json.RawMessage
	if err := json.Unmarshal(body, &results); err != nil {
		return utils.ErrUnmarshal(fmt.Errorf("wait response is not a JSON object: %w", err))
	}
	if results == nil {
		return utils.ErrUnmarshal(fmt.Errorf("wait response is not a JSON object"))
	}

	keys := make([]string, 0, len(results))
	for k := range results {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var failures []string
	for _, key := range keys {
		var perContexts []deploymentContextResult
		if err := json.Unmarshal(results[key], &perContexts); err != nil {
			continue
		}
		for _, ctxResult := range perContexts {
			for _, outcome := range ctxResult.Summary {
				if outcome.IsPrerequisite || outcome.Success {
					continue
				}
				label := strings.TrimSpace(outcome.CompName)
				if label == "" {
					label = key
				}
				detail := strings.TrimSpace(outcome.Message)
				errText := strings.TrimSpace(string(outcome.Error))
				if errText != "" && errText != "null" && errText != "{}" {
					if detail != "" {
						detail += ": " + errText
					} else {
						detail = errText
					}
				}
				if detail != "" {
					failures = append(failures, fmt.Sprintf("%s (%s)", label, detail))
				} else {
					failures = append(failures, label)
				}
			}
		}
	}

	if len(failures) == 0 {
		return nil
	}
	return utils.ErrFailReqStatus(http.StatusOK, fmt.Sprintf("%s wait failed for component(s): %s", action, strings.Join(failures, "; ")))
}
