package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/meshery/meshery/mesheryctl/pkg/constants"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/utils"
	system "github.com/meshery/schemas/models/v1beta1/system"
	"github.com/spf13/viper"
)

// ServerVersionHandler handles the version api request for the server
func (h *Handler) ServerVersionHandler(w http.ResponseWriter, r *http.Request) {
	build := viper.GetString("BUILD")
	commitSHA := viper.GetString("COMMITSHA")
	releaseChannel := viper.GetString("RELEASE_CHANNEL")

	version := &system.SystemVersion{}
	if build != "" {
		version.Build = &build
	}
	if commitSHA != "" {
		version.Commitsha = &commitSHA
	}
	if releaseChannel != "" {
		version.ReleaseChannel = &releaseChannel
	}

	// compare the server build with the latest release, without waiting on
	// GitHub for longer than latestReleaseWait
	latestVersion, err := serverLatestRelease.get(r.Context())
	if err != nil {
		h.log.Error(err)
	}
	if latestVersion != "" {
		isOutdated := isCoreVersionOutdated(build, latestVersion)
		version.Latest = &latestVersion
		version.Outdated = &isOutdated
	}

	w.Header().Set("Content-Type", "application/json")

	err = json.NewEncoder(w).Encode(version)
	if err != nil {
		h.log.Error(models.ErrEncoding(err, "server-version"))
		writeMeshkitError(w, models.ErrEncoding(err, "server-version"), http.StatusNotFound)
	}
}

const (
	// latestReleaseTTL is how long a successful latest-release lookup is reused.
	latestReleaseTTL = time.Hour
	// latestReleaseRetry is how long to wait before retrying a failed lookup.
	latestReleaseRetry = 5 * time.Minute
	// latestReleaseWait bounds how long a version request waits for a lookup
	// in flight. It stays below the shortest client budget (the UI's 8 s ping).
	latestReleaseWait = 3 * time.Second
)

var serverLatestRelease = &latestReleaseCache{lookup: utils.GetLatestReleaseTagsSorted}

// latestReleaseCache keeps the latest Meshery release tag so that
// /api/system/version, which clients use as a reachability check, does not
// fetch GitHub on every request. At most one lookup runs at a time; callers
// wait for it for at most latestReleaseWait and otherwise get the last known
// value, which is empty until a lookup has succeeded.
type latestReleaseCache struct {
	// lookup returns release tags sorted ascending; the last one is the latest.
	lookup func(org, repo string) ([]string, error)

	mu        sync.Mutex
	latest    string
	err       error
	nextCheck time.Time
	inFlight  chan struct{}
}

func (c *latestReleaseCache) get(ctx context.Context) (string, error) {
	c.mu.Lock()
	if time.Now().Before(c.nextCheck) {
		defer c.mu.Unlock()
		return c.latest, c.err
	}
	done := c.inFlight
	if done == nil {
		done = make(chan struct{})
		c.inFlight = done
		go c.refresh(done)
	}
	c.mu.Unlock()

	timer := time.NewTimer(latestReleaseWait)
	defer timer.Stop()
	finished := false
	select {
	case <-done:
		finished = true
	case <-timer.C:
	case <-ctx.Done():
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if !finished {
		// the lookup is still running, so an earlier error would be stale
		return c.latest, nil
	}
	return c.latest, c.err
}

func (c *latestReleaseCache) refresh(done chan struct{}) {
	tags, err := c.lookupLatest()

	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		// keep the last known release, retry sooner
		c.err = ErrGetLatestVersion(err)
		c.nextCheck = time.Now().Add(latestReleaseRetry)
	} else {
		c.latest = tags[len(tags)-1]
		c.err = nil
		c.nextCheck = time.Now().Add(latestReleaseTTL)
	}
	c.inFlight = nil
	close(done)
}

// lookupLatest runs the lookup outside the request goroutine, so a panic
// while parsing the releases page is turned into an error instead of
// terminating the server.
func (c *latestReleaseCache) lookupLatest() (tags []string, err error) {
	defer func() {
		if r := recover(); r != nil {
			tags, err = nil, fmt.Errorf("release lookup panicked: %v", r)
		}
	}()
	tags, err = c.lookup(constants.GetMesheryGitHubOrg(), constants.GetMesheryGitHubRepo())
	if err == nil && len(tags) == 0 {
		err = fmt.Errorf("no versions found")
	}
	return tags, err
}

// CheckLatestVersion takes in the current server version compares it with the target
// and returns the (isOutdated, latestVersion, error)
func CheckLatestVersion(serverVersion string) (*bool, string, error) {
	return CheckLatestVersionWith(serverVersion, utils.GetLatestReleaseTagsSorted)
}

// CheckLatestVersionWith is CheckLatestVersion with the release lookup supplied
// by the caller, so a diagnostic can bound the GitHub request with a deadline.
func CheckLatestVersionWith(serverVersion string, lookup func(org, repo string) ([]string, error)) (*bool, string, error) {
	// Inform user of the latest release version
	latestVersions, err := lookup(constants.GetMesheryGitHubOrg(), constants.GetMesheryGitHubRepo())
	isOutdated := false
	if err != nil {
		return nil, "", ErrGetLatestVersion(err)
	}
	if len(latestVersions) == 0 {
		return &isOutdated, "", fmt.Errorf("no versions found")
	}
	latestVersion := latestVersions[len(latestVersions)-1]
	// Compare current running Meshery server version to the latest available Meshery release on GitHub.
	isOutdated = isCoreVersionOutdated(serverVersion, latestVersion)
	return &isOutdated, latestVersion, nil
}

// isCoreVersionOutdated reports whether serverVersion's core vX.Y.Z is
// strictly older than latestVersion's. Prerelease or revision suffixes
// (for example the "-1" on a kanvas-channel build "v1.0.82-1") and build
// metadata are ignored, so a server at v1.0.82-1 is not outdated relative
// to GitHub release v1.0.82. A newer or equal core is not outdated. If
// either string is not a semver version, the result falls back to exact
// string inequality, which is the previous comparison.
func isCoreVersionOutdated(serverVersion, latestVersion string) bool {
	server, err := semver.NewVersion(serverVersion)
	if err != nil {
		return latestVersion != serverVersion
	}
	latest, err := semver.NewVersion(latestVersion)
	if err != nil {
		return latestVersion != serverVersion
	}
	serverCore := semver.New(server.Major(), server.Minor(), server.Patch(), "", "")
	latestCore := semver.New(latest.Major(), latest.Minor(), latest.Patch(), "", "")
	return serverCore.LessThan(latestCore)
}
