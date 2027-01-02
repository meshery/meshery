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
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	meshkitutils "github.com/meshery/meshkit/utils"
)

// releasesBaseURL and releaseLookupTimeout are variables so tests can point the
// lookup at a local server and shorten the deadline.
var (
	releasesBaseURL      = "https://github.com"
	releaseLookupTimeout = 10 * time.Second
)

var releaseTagPattern = regexp.MustCompile(`/releases/tag/(.*?)"`)

// boundedReleaseLookup is the deadline-bound equivalent of meshkit's
// GetLatestReleaseTagsSorted for the version checks in `system check` and
// `system doctor`. A GitHub or proxy connection that stalls fails the lookup
// instead of hanging the diagnostic. Other callers of the meshkit helper are
// unaffected.
func boundedReleaseLookup(org, repo string) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), releaseLookupTimeout)
	defer cancel()
	return latestReleaseTagsWithContext(ctx, org, repo)
}

func latestReleaseTagsWithContext(ctx context.Context, org, repo string) ([]string, error) {
	url := releasesBaseURL + "/" + org + "/" + repo + "/releases"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("unable to get latest release tag: %w", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("unable to get latest release tag: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unable to get latest release tag: unexpected status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("unable to get latest release tag: %w", err)
	}

	matches := releaseTagPattern.FindAllString(string(body), -1)
	if len(matches) == 0 {
		return nil, fmt.Errorf("unable to get latest release tag: no release found in this repository")
	}
	versions := make([]string, 0, len(matches))
	for _, m := range matches {
		v := strings.ReplaceAll(m, "/releases/tag/", "")
		v = strings.ReplaceAll(v, "\"", "")
		versions = append(versions, v)
	}
	return meshkitutils.SortDottedStringsByDigits(versions), nil
}
