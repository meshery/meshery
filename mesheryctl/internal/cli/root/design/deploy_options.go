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
	"fmt"
	"net/url"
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

func (o *designDeployOptions) registerFlags(cmd *cobra.Command) {
	cmd.Flags().BoolVar(&o.Wait, "wait", false, "Wait for design resources to reach the desired state")
	cmd.Flags().StringVar(&o.WaitTimeout, "wait-timeout", "", "Maximum time to wait when --wait is set (Go duration, e.g. 90s, 2m; max 30m)")
	cmd.Flags().BoolVar(&o.DryRun, "dry-run", false, "Perform a server-side dry run without applying changes")
}

func (o *designDeployOptions) anySet() bool {
	return o.Wait || strings.TrimSpace(o.WaitTimeout) != "" || o.DryRun
}

func (o *designDeployOptions) validate() error {
	trimmedWaitTimeout := strings.TrimSpace(o.WaitTimeout)

	if o.Wait && o.DryRun {
		return utils.ErrInvalidArgument(fmt.Errorf("--dry-run and --wait cannot be used together"))
	}

	if trimmedWaitTimeout != "" && !o.Wait {
		return utils.ErrInvalidArgument(fmt.Errorf("--wait-timeout requires --wait"))
	}

	if trimmedWaitTimeout != "" {
		parsedTimeout, err := time.ParseDuration(trimmedWaitTimeout)
		if err != nil || parsedTimeout <= 0 || parsedTimeout > maxDeployWaitTimeout {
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
