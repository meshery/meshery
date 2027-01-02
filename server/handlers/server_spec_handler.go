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

	// Compare the server build with the target build. The lookup is cached and
	// refreshed in the background so a slow or unreachable GitHub does not stall
	// this endpoint, which clients use as a reachability ping.
	latestVersion, err := cachedLatestRelease(r.Context())
	if err != nil {
		h.log.Error(err)
	} else if latestVersion != "" {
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

const (
	latestReleaseTTL = 10 * time.Minute
	// latestReleaseRetry is how long a failed lookup is remembered while no
	// release is known, so an unreachable GitHub does not slow every request.
	latestReleaseRetry = 5 * time.Minute
	latestReleaseWait  = 2 * time.Second
)

var (
	latestReleaseLookup = utils.GetLatestReleaseTagsSorted

	latestReleaseMu    sync.Mutex
	latestReleaseCache latestReleaseState
)

type latestReleaseState struct {
	latest     string
	err        error
	at         time.Time
	refreshing bool
	done       chan struct{}
}

// cachedLatestRelease returns the newest known release. A cached value is
// served while a stale one is refreshed in the background; a cold cache waits
// at most latestReleaseWait for the single in-flight lookup.
func cachedLatestRelease(ctx context.Context) (string, error) {
	latestReleaseMu.Lock()
	state := &latestReleaseCache
	if state.latest != "" && time.Since(state.at) < latestReleaseTTL {
		latest := state.latest
		latestReleaseMu.Unlock()
		return latest, nil
	}
	if !state.refreshing && state.latest == "" && state.err != nil && time.Since(state.at) < latestReleaseRetry {
		err := state.err
		latestReleaseMu.Unlock()
		return "", err
	}
	if !state.refreshing {
		state.refreshing = true
		state.done = make(chan struct{})
		go refreshLatestRelease(state.done)
	}
	done := state.done
	cached := state.latest
	latestReleaseMu.Unlock()

	if cached != "" {
		return cached, nil
	}

	timer := time.NewTimer(latestReleaseWait)
	defer timer.Stop()
	select {
	case <-done:
		latestReleaseMu.Lock()
		latest, err := state.latest, state.err
		latestReleaseMu.Unlock()
		if latest != "" {
			return latest, nil
		}
		if err == nil {
			err = fmt.Errorf("no versions found")
		}
		return "", err
	case <-timer.C:
		return "", fmt.Errorf("latest release lookup is still in progress")
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func refreshLatestRelease(done chan struct{}) {
	defer close(done)

	latest, err := lookupLatestRelease()

	latestReleaseMu.Lock()
	// Keep the last known release when a refresh fails or returns no tags so
	// later callers still see latest/outdated instead of falling back to a cold cache.
	if latest != "" {
		latestReleaseCache.latest = latest
	}
	latestReleaseCache.err = err
	latestReleaseCache.at = time.Now()
	latestReleaseCache.refreshing = false
	latestReleaseMu.Unlock()
}

// lookupLatestRelease runs outside the request goroutine, where net/http would
// recover a panic, so it turns one into an error instead of ending the server.
func lookupLatestRelease() (latest string, err error) {
	defer func() {
		if r := recover(); r != nil {
			latest, err = "", ErrGetLatestVersion(fmt.Errorf("latest release lookup panicked: %v", r))
		}
	}()

	tags, err := latestReleaseLookup(constants.GetMesheryGitHubOrg(), constants.GetMesheryGitHubRepo())
	if err != nil {
		return "", err
	}
	if len(tags) == 0 {
		return "", ErrGetLatestVersion(fmt.Errorf("no versions found"))
	}
	return tags[len(tags)-1], nil
}
