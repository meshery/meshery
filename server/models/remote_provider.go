package models

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/meshery/schemas/models/core"

	"github.com/gofrs/uuid"
	servercore "github.com/meshery/meshery/server/core"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/encoding"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	userv1beta2 "github.com/meshery/schemas/models/v1beta2/user"
	"github.com/meshery/schemas/models/v1beta3/environment"
	perfprofile "github.com/meshery/schemas/models/v1beta3/performance_profile"
	workspace "github.com/meshery/schemas/models/v1beta3/workspace"
	"github.com/spf13/viper"
	"k8s.io/client-go/util/homedir"
)

const (
	PROVIDER_CAPABILITIES_FILEPATH_ENV = "PROVIDER_CAPABILITIES_FILEPATH"
	SKIP_DOWNLOAD_EXTENSIONS_ENV       = "SKIP_DOWNLOAD_EXTENSIONS"
)

// maxShareRequestBodySize is a provisional server-side safeguard for #26699,
// not a confirmed remote-provider payload limit. No published provider cap
// was verified; raising this limit requires provider-side validation.
const maxShareRequestBodySize = 4 << 20

const shareRequestTimeout = 30 * time.Second

// statusOf reports the HTTP status carried by resp, or 0 when there is no
// response to read one from.
//
// DoRequest returns (nil, err) for every transport-level failure and for a
// failed token refresh, so the `if err != nil` branch of each call site holds a
// nil response. Reading resp.StatusCode there - which ten call sites did -
// panics precisely when the remote provider is unreachable, i.e. exactly when
// the error path is meant to report a clean failure. 0 is the honest value:
// the request never produced a status, and httputil.WithProviderStatus ignores
// anything outside 400-599, so no fabricated status is propagated either.
func statusOf(resp *http.Response) int {
	if resp == nil {
		return 0
	}
	return resp.StatusCode
}

func parseAbsoluteHTTPURL(rawURL string) (*url.URL, error) {
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}

	if !parsedURL.IsAbs() ||
		(!strings.EqualFold(parsedURL.Scheme, "http") && !strings.EqualFold(parsedURL.Scheme, "https")) ||
		parsedURL.Hostname() == "" {
		return nil, errors.New("URL must be an absolute HTTP(S) URL with a hostname")
	}

	return parsedURL, nil
}

func shouldPropagateProviderVersion(version string) bool {
	normalized := strings.TrimSpace(version)
	if normalized == "" {
		return false
	}
	if strings.EqualFold(normalized, "not set") || strings.EqualFold(normalized, "not_set") || normalized == "edge-latest" {
		return false
	}
	return true
}

// RemoteProvider - represents a local provider
type RemoteProvider struct {
	ProviderProperties
	*SessionPreferencePersister
	*EventsPersister
	*UserCapabilitiesPersister

	SaaSTokenName     string
	RemoteProviderURL string

	SessionName   string
	RefCookieName string

	TokenStore               map[string]string
	TokenStoreMut            sync.Mutex
	refreshCalls             map[[32]byte]*tokenRefreshCall
	refreshTombstoneDuration time.Duration // Optional retention override for tests.
	logoutTimeout            time.Duration // Optional override of providerLogoutTimeout for tests.
	refreshHTTPClient        *http.Client
	requestHTTPClient        *http.Client  // Optional HTTP client override for tests.
	introspectTimeout        time.Duration // Optional introspection timeout override for tests.
	Keys                     []map[string]string
	keysMu                   sync.RWMutex

	// mostRecentToken caches the last valid user token observed during the
	// session so it can be reused at server shutdown to authenticate the
	// deregistration call (DeleteMesheryConnection) and the subsequent token
	// revocation. The anonymous global token is rejected by the remote
	// provider for these privileged operations.
	mostRecentToken       string
	mostRecentTokenMut    sync.RWMutex
	saveConnectionTimeout time.Duration

	// postLoginWG tracks TokenHandler's fire-and-forget goroutines
	// (connection save, capabilities pre-warm) so tests can wait for them
	// instead of racing their viper/config reads against test cleanup.
	postLoginWG sync.WaitGroup

	// propertiesMu guards reads and full-struct writes to the embedded
	// ProviderProperties. It protects snapshots and scalar getters, as well as
	// capability checks and endpoint lookups, from concurrent initialization
	// and refreshes (including refreshes triggered by SSE subscribers).
	propertiesMu sync.RWMutex

	LoginCookieDuration time.Duration

	// provider and token cookie expiry bound
	CookieDuration time.Duration

	syncStopChan        chan struct{}
	syncChan            chan *userSession
	pendingSyncSessions []*userSession
	syncMu              sync.Mutex
	syncActive          bool
	syncCtx             context.Context
	syncCancel          context.CancelFunc
	syncDone            chan struct{}
	syncStopping        bool
	syncRestartPending  bool

	// correlatesConditions records whether the remote provider was last seen
	// applying condition correlation: the answer to the most recent create
	// that carried a correlationKey said what it did (Event-Disposition) or
	// did not. It starts false, as unknown.
	correlatesConditions atomic.Bool

	ProviderVersion    string
	SmiResultPersister *SMIResultsPersister
	GenericPersister   *database.Handler
	KubeClient         *mesherykube.Client
	Log                logger.Handler

	MeshsyncDefaultDeploymentMode connections.MeshsyncDeploymentMode
}

const defaultRemoteProviderHTTPTimeout = 30 * time.Second

var defaultRemoteProviderHTTPClient = &http.Client{
	Timeout: defaultRemoteProviderHTTPTimeout,
}

func (l *RemoteProvider) anonymousLoginHTTPClient() *http.Client {
	if l != nil && l.requestHTTPClient != nil {
		return l.requestHTTPClient
	}
	return defaultRemoteProviderHTTPClient
}

// AnonymousFlowResponse is the remote provider's reply to the anonymous-user
// mint. It is a CONSUMED contract - the provider produces it, Meshery Server
// only decodes it - so it is the schemas construct itself, never a local
// re-declaration. A local copy is how the field silently became `owner` while
// the provider kept sending `userId`.
type AnonymousFlowResponse = userv1beta2.AnonymousFlowResponse

type userSession struct {
	token   string
	session *Preference
}

// UserPref - is just use to separate out the user info from preference
type UserPref struct {
	User
	Preferences *Preference `json:"preferences,omitempty"`
}

const (
	remoteUploadURL   = "/upload"
	remoteDownloadURL = "/download"
	refURLCookie      = "meshery_ref"
)

// Initialize stamps the minimum addressable metadata onto the
// RemoteProvider so it can be inserted into the registration map and
// rendered in /api/providers immediately, WITHOUT issuing the (potentially
// slow) capabilities HTTP probe. The probe runs concurrently in
// VerifyAvailability via ProviderTracker, so a single unreachable remote
// can no longer freeze server startup or the provider chooser.
//
// The fallback ProviderName is set to the URL host so the chooser has a
// recognizable label to show while the probe is in flight or if it
// permanently fails. A successful VerifyAvailability later replaces the
// fallback with the canonical providerName returned by /capabilities.
func (l *RemoteProvider) Initialize() {
	props := ProviderProperties{
		ProviderType: RemoteProviderType,
		ProviderURL:  l.RemoteProviderURL,
	}
	if u, err := url.Parse(l.RemoteProviderURL); err == nil && u.Host != "" {
		props.ProviderName = u.Host
	}

	l.propertiesMu.Lock()
	l.ProviderProperties = cloneProviderProperties(props)
	l.propertiesMu.Unlock()
}

// VerifyAvailability is the non-blocking-friendly availability probe.
// It performs the unauthenticated /capabilities request (with version
// fallback) and, on success, atomically replaces the cached
// ProviderProperties so subsequent reads see the canonical
// providerName/capabilities. On failure it returns the underlying error so
// ProviderTracker can broadcast ProviderStatusOffline; the cached fallback
// fields stamped by Initialize remain in place.
//
// The context bounds the total probe runtime; ProviderTracker passes one
// per probe so a stalled remote cannot extend a refresh indefinitely.
func (l *RemoteProvider) VerifyAvailability(ctx context.Context) (ProviderProperties, error) {
	props, err := l.loadCapabilitiesWithContext(ctx, "")
	if err != nil {
		return ProviderProperties{}, err
	}
	l.setProviderPropertiesAndReconcile(props)
	return cloneProviderProperties(props), nil
}

func (l *RemoteProvider) SetProviderProperties(providerProperties ProviderProperties) {
	clonedProperties := cloneProviderProperties(providerProperties)

	l.propertiesMu.Lock()
	defer l.propertiesMu.Unlock()
	l.ProviderProperties = clonedProperties
}

func cloneSlice[T any](source []T) []T {
	if source == nil {
		return nil
	}
	clone := make([]T, len(source))
	copy(clone, source)
	return clone
}

// cloneProviderProperties creates an independent copy of provider properties.
// RemoteProvider protects its stored value with propertiesMu, while these
// copies prevent callers from mutating shared slices, maps, or pointers
// outside that lock.
func cloneProviderProperties(properties ProviderProperties) ProviderProperties {
	clone := properties

	clone.ProviderDescription = cloneSlice(properties.ProviderDescription)
	clone.Capabilities = cloneSlice(properties.Capabilities)

	if properties.Redirects != nil {
		clone.Redirects = make(map[string]string, len(properties.Redirects))
		for key, value := range properties.Redirects {
			clone.Redirects[key] = value
		}
	}

	clone.Extensions.Navigator = cloneNavigatorExtensions(properties.Extensions.Navigator)
	clone.Extensions.UserPrefs = cloneSlice(properties.Extensions.UserPrefs)
	clone.Extensions.GraphQL = cloneSlice(properties.Extensions.GraphQL)
	clone.Extensions.Account = cloneAccountExtensions(properties.Extensions.Account)
	clone.Extensions.Collaborator = cloneSlice(properties.Extensions.Collaborator)

	return clone
}

func cloneBool(value *bool) *bool {
	if value == nil {
		return nil
	}
	clone := *value
	return &clone
}

func cloneNavigatorExtensions(extensions NavigatorExtensions) NavigatorExtensions {
	if extensions == nil {
		return nil
	}

	clone := make(NavigatorExtensions, len(extensions))
	for i, extension := range extensions {
		clone[i] = extension
		clone[i].Link = cloneBool(extension.Link)
		clone[i].Show = cloneBool(extension.Show)
		clone[i].IsBeta = cloneBool(extension.IsBeta)
		clone[i].Href.External = cloneBool(extension.Href.External)
		clone[i].Children = cloneNavigatorExtensions(extension.Children)
	}
	return clone
}

func cloneAccountExtensions(extensions AccountExtensions) AccountExtensions {
	if extensions == nil {
		return nil
	}

	clone := make(AccountExtensions, len(extensions))
	for i, extension := range extensions {
		clone[i] = extension
		clone[i].Link = cloneBool(extension.Link)
		clone[i].Show = cloneBool(extension.Show)
		clone[i].Href.External = cloneBool(extension.Href.External)
		clone[i].Children = cloneAccountExtensions(extension.Children)
	}
	return clone
}

func (l *RemoteProvider) loadCapabilitiesFromLocalFile(filePath string) (ProviderProperties, error) {

	l.Log.Info("Loading provider capabilities from local file: ", filePath)

	file, err := os.Open(filePath)
	if err != nil {
		return ProviderProperties{}, fmt.Errorf("failed to open capabilities file: %v", err)
	}
	defer func() {
		err := file.Close()
		if err != nil {
			l.Log.Error(ErrCloseIoReader(err))
		}
	}()

	providerProperties := ProviderProperties{
		ProviderURL: l.RemoteProviderURL,
	}

	decoder := json.NewDecoder(file)
	if err := decoder.Decode(&providerProperties); err != nil {
		err = ErrUnmarshal(err, "provider properties")
		l.Log.Error(err)
		return ProviderProperties{}, err
	}
	providerProperties.ProviderURL = l.RemoteProviderURL
	return providerProperties, nil
}

// loadCapabilities loads the capabilities of the remote provider using a
// background context. Callers that need to bound runtime (e.g. the tracker's
// availability probe) should call loadCapabilitiesWithContext directly.
//
// When "token" is empty, the request is unauthenticated (boot-time
// discovery); the version-scoped /<version>/capabilities path is tried
// first and falls back to the unversioned /capabilities path so legacy
// remotes that do not serve a versioned manifest still report capabilities.
// When "token" is non-empty, only the version-scoped path is attempted,
// matching the existing authenticated capability fetch contract.
func (l *RemoteProvider) loadCapabilities(token string) (ProviderProperties, error) {
	return l.loadCapabilitiesWithContext(context.Background(), token)
}

// loadCapabilitiesWithContext is the context-aware form of loadCapabilities.
// Bounded callers pass a context with a deadline so a stalled remote cannot
// hold a tracker refresh open indefinitely.
func (l *RemoteProvider) loadCapabilitiesWithContext(ctx context.Context, token string) (ProviderProperties, error) {
	if viper.GetString(PROVIDER_CAPABILITIES_FILEPATH_ENV) != "" {
		return l.loadCapabilitiesFromLocalFile(viper.GetString(PROVIDER_CAPABILITIES_FILEPATH_ENV))
	}

	// First attempt: capabilities scoped to the running Meshery Server
	// version. This is what a multi-tenant remote uses to return a
	// capability set tuned to this server's build.
	props, err := l.fetchCapabilities(ctx, token, true)
	if err == nil {
		return props, nil
	}

	// Token-authenticated requests do not fall back: the authenticated
	// capability fetch (GetProviderCapabilities) is called after login
	// against a remote that is already known to be reachable, and an
	// authenticated 4xx is a real authorization error rather than a
	// signal to retry against a different path.
	if token != "" {
		return props, err
	}

	// Unauthenticated boot-time discovery: fall back to the unversioned
	// /capabilities path so remotes that do not version their manifest
	// (older deployments, third-party providers) still report
	// availability. The fallback is bounded by the same per-attempt
	// timeout, so total runtime is at most ~2x the versioned attempt.
	l.Log.Debugf("versioned capabilities lookup failed for %s: %v; falling back to unversioned /capabilities", l.RemoteProviderURL, err)
	return l.fetchCapabilities(ctx, "", false)
}

// fetchCapabilities performs a single capability lookup against the remote.
// When versioned is true, the request goes to /<BUILD>/capabilities;
// otherwise it goes to the unversioned /capabilities. The unauthenticated
// path applies a 3-attempt retry with a 3-second per-request timeout (and
// a 1-second backoff between attempts); the authenticated path uses
// l.DoRequest's default client and timeout, matching prior behavior.
func (l *RemoteProvider) fetchCapabilities(ctx context.Context, token string, versioned bool) (ProviderProperties, error) {
	providerProperties := ProviderProperties{
		ProviderURL: l.RemoteProviderURL,
	}

	osName := viper.GetString("OS")
	playground := viper.GetString("PLAYGROUND")

	var finalURL string
	if versioned {
		version := viper.GetString("BUILD")
		finalURL = fmt.Sprintf("%s/%s/capabilities?os=%s&playground=%s", l.RemoteProviderURL, version, osName, playground)
	} else {
		finalURL = fmt.Sprintf("%s/capabilities?os=%s&playground=%s", l.RemoteProviderURL, osName, playground)
	}
	finalURL = strings.TrimSuffix(finalURL, "\n")
	remoteProviderURL, err := url.Parse(finalURL)
	if err != nil {
		l.Log.Error(ErrUrlParse(err))
		return providerProperties, err
	}

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, remoteProviderURL.String(), nil)

	var resp *http.Response
	if token == "" {
		c := &http.Client{Timeout: 3 * time.Second}
		const maxRetries = 3
		for i := 0; i < maxRetries; i++ {
			resp, err = c.Do(req)
			if err == nil && resp != nil {
				break
			}
			// A failed attempt can still return a response (for example when
			// the redirect policy fails). Release it before the next attempt
			// overwrites resp. http.Client normally closes it already, so this
			// is a harmless second close.
			if resp != nil {
				SafeClose(resp.Body, l.Log)
			}
			l.Log.Debugf("Attempt %d/%d: failed to fetch capabilities from %s: %v", i+1, maxRetries, finalURL, err)
			if i < maxRetries-1 {
				select {
				case <-ctx.Done():
					return providerProperties, ctx.Err()
				case <-time.After(1 * time.Second):
				}
			}
		}
	} else {
		resp, err = l.DoRequest(req, token)
	}
	return l.readCapabilitiesResponse(resp, err, providerProperties)
}

// readCapabilitiesResponse turns the result of a capabilities request into
// provider properties. It owns resp.Body and closes it on every path that has
// a response, including non-200 statuses and an error returned together with
// a response.
func (l *RemoteProvider) readCapabilitiesResponse(resp *http.Response, err error, providerProperties ProviderProperties) (ProviderProperties, error) {
	if err != nil && resp == nil {
		l.Log.Warn(ErrUnreachableRemoteProvider(err))
		return providerProperties, ErrUnreachableRemoteProvider(err)
	}
	defer func() {
		if cerr := resp.Body.Close(); cerr != nil {
			l.Log.Error(ErrCloseIoReader(cerr))
		}
	}()
	if err != nil || resp.StatusCode != http.StatusOK {
		if err == nil {
			err = withRemoteResponseMetadata(ErrStatusCode(resp.StatusCode), resp)
		}
		err = httputil.PreserveProviderResponseMetadata(ErrFetch(err, "Capabilities", resp.StatusCode), err)
		l.Log.Warn(err)
		return providerProperties, err
	}

	decoder := json.NewDecoder(resp.Body)
	if derr := decoder.Decode(&providerProperties); derr != nil {
		err = ErrUnmarshal(derr, "provider properties")
		l.Log.Error(err)
		return providerProperties, err
	}
	return providerProperties, nil
}

// writeCapabilitiesError answers a failed capabilities load with the remote
// provider's status and, for a 429, its Retry-After. A failure with no provider
// status answers 500.
func writeCapabilitiesError(w http.ResponseWriter, err error) {
	status := httputil.StatusForProviderError(err, http.StatusInternalServerError)
	if status == http.StatusTooManyRequests {
		retryAfter, ok := httputil.ProviderRetryAfterSeconds(err)
		if !ok {
			retryAfter = "1"
		}
		w.Header().Set("Retry-After", retryAfter)
	}
	httputil.WriteMeshkitError(w, ErrRemoteProviderCapabilities(err), status)
}

// DownloadProviderExtensionPackage will download the remote provider extensions
// package
func (l *ProviderProperties) DownloadProviderExtensionPackage(log logger.Handler) {
	// Skip download if the SKIP_DOWNLOAD_EXTENSIONS flag is set
	if viper.GetBool(SKIP_DOWNLOAD_EXTENSIONS_ENV) {
		log.Info("[DownloadProviderExtensionPackage]: Skipping extension download due to SKIP_DOWNLOAD_EXTENSIONS flag")
		return
	}

	// Location for the package to be stored
	loc := l.PackageLocation()

	log.Infof("Package location %s", loc)

	// Skip download if the file is already present
	if _, err := os.Stat(loc); err == nil {
		log.Debug(fmt.Sprintf("[Initialize]: Package found at %s skipping download", loc))
		return
	}

	log.Info(fmt.Sprintf("[Initialize]: Package not found at %s proceeding to download", loc))
	// logrus the provider package
	if err := TarXZF(l.PackageURL, loc, log); err != nil {
		log.Error(ErrDownloadPackage(err, "provider package"))
	}
}

// PackageLocation returns the location of where the package for the current
// provider is located
func (l *ProviderProperties) PackageLocation() string {
	return filepath.Join(homedir.HomeDir(), ".meshery", "provider", l.ProviderName, l.PackageVersion)
}

// DownloadProviderExtensionPackage downloads an extension package from one
// consistent provider-properties snapshot.
func (l *RemoteProvider) DownloadProviderExtensionPackage(log logger.Handler) {
	properties := l.GetProviderProperties()
	properties.DownloadProviderExtensionPackage(log)
}

// PackageLocation returns the location of the package for the current provider.
func (l *RemoteProvider) PackageLocation() string {
	l.propertiesMu.RLock()
	defer l.propertiesMu.RUnlock()
	return l.ProviderProperties.PackageLocation()
}

// Name - Returns Provider's friendly name
func (l *RemoteProvider) Name() string {
	l.propertiesMu.RLock()
	defer l.propertiesMu.RUnlock()
	return l.ProviderName
}

func (l *RemoteProvider) GetProviderURL() string {
	l.propertiesMu.RLock()
	defer l.propertiesMu.RUnlock()
	return l.ProviderURL
}

// Description - returns a short description of the provider for display in the Provider UI.
func (l *RemoteProvider) Description() []string {
	l.propertiesMu.RLock()
	defer l.propertiesMu.RUnlock()
	return cloneSlice(l.ProviderDescription)
}

// GetProviderType - Returns ProviderType
func (l *RemoteProvider) GetProviderType() ProviderType {
	l.propertiesMu.RLock()
	defer l.propertiesMu.RUnlock()
	return l.ProviderType
}

// GetProviderProperties returns the cached provider properties. It never
// issues a network call: refresh is the responsibility of ProviderTracker,
// which probes remotes concurrently and publishes results via SSE. This
// keeps /api/providers and every other reader (login flow, anonymous user
// intercept, /api/provider/capabilities cache hit) bounded and non-blocking
// even when a configured remote is unreachable.
func (l *RemoteProvider) GetProviderProperties() ProviderProperties {
	l.propertiesMu.RLock()
	defer l.propertiesMu.RUnlock()
	return cloneProviderProperties(l.ProviderProperties)
}

// supportsFeature checks the current capability set while holding the
// provider-properties read lock.
func (l *RemoteProvider) supportsFeature(feature Feature) bool {
	l.propertiesMu.RLock()
	defer l.propertiesMu.RUnlock()
	return l.Capabilities.IsSupported(feature)
}

// endpointForFeature returns the endpoint from the current capability set
// while holding the provider-properties read lock.
func (l *RemoteProvider) endpointForFeature(feature Feature) (string, bool) {
	l.propertiesMu.RLock()
	defer l.propertiesMu.RUnlock()
	return l.Capabilities.GetEndpointForFeature(feature)
}

// SyncPreferences starts the remote preference synchronization worker when
// the provider advertises the SyncPrefs capability.
func (l *RemoteProvider) SyncPreferences() {
	l.syncMu.Lock()
	if !l.supportsFeature(SyncPrefs) {
		l.syncMu.Unlock()
		return
	}

	if l.syncActive {
		// A capability update can request a restart while the previous
		// worker is still shutting down. Preserve that request.
		if l.syncStopping {
			l.syncRestartPending = true
		}
		l.syncMu.Unlock()
		return
	}

	l.startSyncPreferencesLocked()
	l.syncMu.Unlock()
}

// startSyncPreferencesLocked starts a worker. The caller must hold syncMu.
func (l *RemoteProvider) startSyncPreferencesLocked() {
	ctx, cancel := context.WithCancel(context.Background())
	stopChan := make(chan struct{})
	syncChan := make(chan *userSession, 100)
	done := make(chan struct{})

	l.syncCtx = ctx
	l.syncCancel = cancel
	l.syncStopChan = stopChan
	l.syncChan = syncChan
	l.syncDone = done
	l.syncActive = true
	l.syncStopping = false

	go func() {
		var inFlight *userSession

		defer func() {
			if ctx.Err() != nil {
				// Preserve the interrupted request first, then the channel's
				// buffered entries, then anything already waiting in the FIFO.
				l.syncMu.Lock()
				pending := make([]*userSession, 0,
					len(l.pendingSyncSessions)+len(syncChan)+1)

				if inFlight != nil {
					pending = append(pending, inFlight)
				}

				for {
					select {
					case queued := <-syncChan:
						if queued != nil {
							pending = append(pending, queued)
						}
					default:
						pending = append(pending, l.pendingSyncSessions...)
						l.pendingSyncSessions = pending
						l.syncMu.Unlock()
						close(done)
						return
					}
				}
			}

			close(done)
		}()

		for {
			// Refill the worker channel without blocking while holding syncMu.
			l.syncMu.Lock()
			for len(l.pendingSyncSessions) > 0 && len(syncChan) < cap(syncChan) {
				syncChan <- l.pendingSyncSessions[0]
				l.pendingSyncSessions = l.pendingSyncSessions[1:]
			}
			l.syncMu.Unlock()

			select {
			case <-ctx.Done():
				return
			case uSess := <-syncChan:
				if uSess == nil {
					continue
				}

				inFlight = uSess
				if ctx.Err() != nil {
					return
				}

				acknowledged := l.executePrefSync(ctx, uSess.token, uSess.session)
				if acknowledged {
					// The remote provider accepted this preference. Clear it
					// before checking cancellation so shutdown cannot replay it.
					inFlight = nil
				}
				if ctx.Err() != nil {
					return
				}

				// Preserve existing behavior for ordinary remote failures.
				// Only cancellation before acknowledgement replays the item.
				inFlight = nil
			}
		}
	}()
}

// setProviderPropertiesAndReconcile publishes a capability snapshot and
// reconciles the preference worker as one serialized lifecycle operation.
// The caller never waits for worker shutdown while holding syncMu.
func (l *RemoteProvider) setProviderPropertiesAndReconcile(props ProviderProperties) {
	keepsSyncPrefs := props.Capabilities.IsSupported(SyncPrefs)

	l.syncMu.Lock()
	// Cancel before publishing a snapshot that removes SyncPrefs. A worker
	// that has dequeued an item but has not yet checked the capability will
	// then observe cancellation and replay its in-flight item during shutdown.
	var done chan struct{}
	if !keepsSyncPrefs {
		done = l.stopSyncPreferencesLocked()
	}

	l.SetProviderProperties(props)

	if keepsSyncPrefs {
		if l.syncActive {
			if l.syncStopping {
				l.syncRestartPending = true
			}
		} else {
			l.startSyncPreferencesLocked()
		}
		l.syncMu.Unlock()
		return
	}

	l.syncMu.Unlock()
	l.waitForSyncPreferencesStop(done)
}

// GetProviderCapabilities returns all of the provider properties
func (l *RemoteProvider) GetProviderCapabilities(w http.ResponseWriter, req *http.Request, userID string) {
	if req == nil {
		err := ErrGetToken(fmt.Errorf("missing request context"))
		if l.Log != nil {
			l.Log.Error(err)
		}
		httputil.WriteMeshkitError(w, err, http.StatusUnauthorized)
		return
	}
	tokenString, ok := req.Context().Value(TokenCtxKey).(string)
	tokenString = strings.TrimSpace(tokenString)
	if !ok || tokenString == "" {
		err := ErrGetToken(fmt.Errorf("missing or invalid authentication token in request context"))
		if l.Log != nil {
			l.Log.Error(err)
		}
		httputil.WriteMeshkitError(w, err, http.StatusUnauthorized)
		return
	}

	providerProperties, err := l.loadCapabilities(tokenString)

	if err != nil {
		l.Log.Error(fmt.Errorf("[RemoteProvider.GetProviderCapabilities] failed to load capabilities from remote provider: %v", err))
		writeCapabilitiesError(w, err)
		return
	}

	providerProperties.ProviderURL = l.RemoteProviderURL
	if err := l.WriteCapabilitiesForUser(userID, &providerProperties); err != nil {
		l.Log.Error(ErrDBPut(errors.Join(err, fmt.Errorf("failed to write capabilities for the user %s to the server store", userID))))
	}

	// Encode into a buffer first so that headers are not committed before we
	// know whether encoding succeeded; this prevents a second JSON object from
	// being appended to an already-started 200 response on encode failure.
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(providerProperties); err != nil {
		httputil.WriteMeshkitError(w, ErrEncoding(err, "Provider Capability"), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := buf.WriteTo(w); err != nil {
		l.Log.Error(ErrEncoding(err, "Provider Capability"))
	}
}

// stopSyncPreferencesLocked initiates worker shutdown. The caller must hold
// syncMu. A stop request supersedes any previously pending restart.
func (l *RemoteProvider) stopSyncPreferencesLocked() chan struct{} {
	if !l.syncActive {
		return nil
	}

	l.syncRestartPending = false
	if !l.syncStopping {
		l.syncStopping = true

		if l.syncStopChan != nil {
			close(l.syncStopChan)
			l.syncStopChan = nil
		}
		if l.syncCancel != nil {
			l.syncCancel()
		}
	}

	return l.syncDone
}

// waitForSyncPreferencesStop waits for worker exit and finalizes its state.
// It must be called without holding syncMu.
func (l *RemoteProvider) waitForSyncPreferencesStop(done chan struct{}) {
	if done != nil {
		<-done
	}

	l.syncMu.Lock()
	if l.syncDone == done && l.syncStopping {
		shouldRestart := l.syncRestartPending &&
			l.supportsFeature(SyncPrefs)

		l.syncActive = false
		l.syncCtx = nil
		l.syncCancel = nil
		l.syncDone = nil
		l.syncChan = nil
		l.syncStopChan = nil
		l.syncStopping = false
		l.syncRestartPending = false

		if shouldRestart {
			l.startSyncPreferencesLocked()
		}
	}
	l.syncMu.Unlock()
}

// StopSyncPreferences cancels the worker and waits for its in-flight request
// to finish before allowing another worker to start.
func (l *RemoteProvider) StopSyncPreferences() {
	l.syncMu.Lock()
	done := l.stopSyncPreferencesLocked()
	l.syncMu.Unlock()

	l.waitForSyncPreferencesStop(done)
}

func (l *RemoteProvider) executePrefSync(ctx context.Context, tokenString string, sess *Preference) bool {
	ep, exists := l.endpointForFeature(SyncPrefs)
	if !exists {
		l.Log.Warn(ErrInvalidCapability("SyncPrefs", l.Name()))
		return false
	}

	bd, err := json.Marshal(sess)
	if err != nil {
		l.Log.Error(ErrMarshal(err, "preference data"))
		return false
	}

	remoteProviderURL, err := url.Parse(l.RemoteProviderURL + ep)
	if err != nil {
		l.Log.Error(ErrUnreachableRemoteProvider(err))
		return false
	}
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPut,
		remoteProviderURL.String(),
		bytes.NewReader(bd),
	)
	if err != nil {
		l.Log.Error(err)
		return false
	}

	// tokenString, err := l.GetToken(req)
	// if err != nil {
	// 	logrus.Errorf("unable to get results: %v", err)
	// 	return nil, err
	// }
	resp, err := l.DoRequest(req, tokenString)
	if resp != nil {
		defer func() {
			_ = resp.Body.Close()
		}()
	}
	if err != nil {
		if resp == nil {
			l.Log.Error(ErrUnreachableRemoteProvider(err))
			return false
		}
		l.Log.Error(ErrPost(err, "user preference data", 0))
		return false
	}
	if resp.StatusCode != http.StatusCreated {
		err = withRemoteResponseMetadata(ErrPost(fmt.Errorf("status code: %d. ", resp.StatusCode), "user preference data", resp.StatusCode), resp)
		l.Log.Error(err)
		return false
	}
	return true
}

const redactedProviderURLPlaceholder = "<redacted-url>"

func safeProviderOrigin(u *url.URL) string {
	if u == nil {
		return redactedProviderURLPlaceholder
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Hostname() == "" {
		return redactedProviderURLPlaceholder
	}
	return scheme + "://" + u.Host
}

func redactedProviderOrigin(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return redactedProviderURLPlaceholder
	}
	return safeProviderOrigin(parsed)
}

type redactedURLReplacement struct {
	old string
	new string
}

func collectRedactedURLs(err error, replacements *[]redactedURLReplacement) {
	if err == nil {
		return
	}
	if urlErr, ok := err.(*url.Error); ok && urlErr != nil {
		orig := urlErr.URL
		redacted := redactedProviderOrigin(orig)
		if redacted != orig {
			urlErr.URL = redacted
			if orig != "" {
				*replacements = append(*replacements,
					redactedURLReplacement{old: strconv.Quote(orig), new: strconv.Quote(redacted)},
					redactedURLReplacement{old: orig, new: redacted},
				)
			}
		}
	}
	switch x := err.(type) {
	case interface{ Unwrap() error }:
		collectRedactedURLs(x.Unwrap(), replacements)
	case interface{ Unwrap() []error }:
		for _, inner := range x.Unwrap() {
			collectRedactedURLs(inner, replacements)
		}
	}
}

func redactURLErrors(err error) error {
	if err == nil {
		return nil
	}
	var replacements []redactedURLReplacement
	collectRedactedURLs(err, &replacements)
	if len(replacements) == 0 {
		return err
	}
	slices.SortStableFunc(replacements, func(a, b redactedURLReplacement) int {
		return len(b.old) - len(a.old)
	})
	args := make([]string, 0, len(replacements)*2)
	for _, replacement := range replacements {
		args = append(args, replacement.old, replacement.new)
	}
	return errors.New(strings.NewReplacer(args...).Replace(err.Error()))
}

func isLoopbackProviderHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// resolveProviderURL parses the configured provider URL and rejects values
// that cannot address a remote endpoint. url.Parse accepts empty and relative
// strings, which would otherwise only fail later in client.Do and be
// misreported as an unreachable provider.
func resolveProviderURL(raw string) (*url.URL, error) {
	providerURL, err := url.Parse(raw)
	if err != nil {
		return nil, ErrUrlParse(errors.New("provider URL cannot be parsed"))
	}
	providerURL.Scheme = strings.ToLower(providerURL.Scheme)
	if providerURL.Scheme != "http" && providerURL.Scheme != "https" {
		return nil, ErrUrlParse(errors.New("provider URL must use http or https"))
	}
	if providerURL.Hostname() == "" {
		return nil, ErrUrlParse(errors.New("provider URL must include a host"))
	}
	return providerURL, nil
}

func (l *RemoteProvider) InterceptLoginAndInitiateAnonymousUserSession(req *http.Request, res http.ResponseWriter) {
	providerProperties := l.GetProviderProperties()
	errorUI := "/error"
	providerURL, err := resolveProviderURL(providerProperties.ProviderURL)
	if err != nil {
		l.Log.Error(err)
		http.Redirect(res, req, errorUI, http.StatusFound)
		return
	}
	if providerURL.Scheme == "http" && !isLoopbackProviderHost(providerURL.Hostname()) {
		l.Log.Warnf("anonymous login provider %q uses plaintext HTTP; the X-API-Key header is sent unencrypted. Use HTTPS for non-local providers.", safeProviderOrigin(providerURL))
	}
	ep, exists := providerProperties.Capabilities.GetEndpointForFeature(PersistAnonymousUser)

	if !exists {
		err := ErrInvalidCapability("PersistAnonymousUser", providerProperties.ProviderName)
		l.Log.Error(err)
		http.Redirect(res, req, errorUI, http.StatusFound)
		return
	}

	serverURL, ok := req.Context().Value(MesheryServerURL).(string)
	if !ok || serverURL == "" {
		l.Log.Error(fmt.Errorf("unable to initiate anonymous session: missing or invalid Meshery server URL"))
		http.Redirect(res, req, errorUI, http.StatusFound)
		return
	}
	if _, err := parseAbsoluteHTTPURL(serverURL); err != nil {
		l.Log.Error(ErrUrlParse(err))
		http.Redirect(res, req, errorUI, http.StatusFound)
		return
	}

	credential := make(map[string]interface{}, 0)
	connectionPayload := connections.BuildMesheryConnectionPayload(serverURL, credential)

	anonnymouseUserEp := providerURL.JoinPath(ep)

	buf, _ := encoding.Marshal(connectionPayload)
	data := bytes.NewReader(buf)

	client := l.anonymousLoginHTTPClient()
	newReq, err := http.NewRequest("POST", anonnymouseUserEp.String(), data)
	if err != nil {
		err = ErrDoRequest(redactURLErrors(err), http.MethodPost, safeProviderOrigin(anonnymouseUserEp))
		l.Log.Error(err)
		http.Redirect(res, req, errorUI, http.StatusFound)
		return
	}

	newReq.Header.Set("X-API-Key", GlobalTokenForAnonymousResults)

	resp, err := client.Do(newReq)
	if err != nil {
		err = ErrUnreachableRemoteProvider(redactURLErrors(err))
		l.Log.Error(err)
		http.Redirect(res, req, errorUI, http.StatusFound)
		return
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			l.Log.Error(err)
		}
	}()

	flowResponse := AnonymousFlowResponse{}
	err = json.NewDecoder(resp.Body).Decode(&flowResponse)
	if err != nil {
		err = ErrUnmarshal(err, "user flow response")
		l.Log.Error(err)
		http.Redirect(res, req, errorUI, http.StatusFound)
		return
	}

	// A nil user id means the provider's reply carried none. Writing
	// capabilities under the zero UUID would collapse every anonymous session
	// onto a single row rather than fail, so refuse it outright - before the
	// JWT cookie is set, so a refused session leaves no half-authenticated
	// browser state behind.
	if flowResponse.UserID.IsNil() {
		err = ErrAnonymousUserIDMissing()
		l.Log.Error(err)
		http.Redirect(res, req, errorUI, http.StatusFound)

		return
	}

	l.SetJWTCookie(res, req, flowResponse.AccessToken)

	err = l.WriteCapabilitiesForUser(flowResponse.UserID.String(), &providerProperties)
	if err != nil {
		err = ErrDBPut(fmt.Errorf("failed to write capabilities for the user %s: %w", flowResponse.UserID.String(), err))
		l.Log.Error(err)
		http.Redirect(res, req, errorUI, http.StatusFound)

		return
	}

	redirectURL := GetRedirectURLForNavigatorExtension(&providerProperties, l.Log)

	l.Log.Infof("Redirecting after intercept base redirect url: %s , interceptedRequestURI %s ", redirectURL, req.URL.String())

	// if request was directly intercepted from the extension page ( /extension ) , then the ref might not be present
	// so we can directly redirect back to intercepted page
	if strings.HasPrefix(req.URL.Path, "/extension") {
		// redirect to the intercepted page with all original query params
		l.Log.Infof("Redirecting to intercepted page with query params %s", req.URL.RawQuery)
		http.Redirect(res, req, req.URL.String(), http.StatusFound)
		return
	}
	// Respect the referrer , and the query params
	// The 'ref' query parameter is a base64 encoded URL of the original page the user was on.
	// It is used to redirect the user back to that page after a successful login.
	// if the ref points to some page other than under /extension then skip ref
	refUrl, err := servercore.GetRefURLFromRequest(req)
	l.Log.Infof("Referrer URL: %s , %v", refUrl, err)
	// safePostLoginTarget is the same gate TokenHandler and the local provider
	// use. The "/extension" prefix alone passes a raw string that http.Redirect
	// then normalizes: "/extension/../../api/user/token" cleans onto the token
	// endpoint, which re-enters TokenHandler with no token and wipes the session
	// just minted here.
	if strings.HasPrefix(refUrl, "/extension") {
		if target, ok := safePostLoginTarget(refUrl, postLoginHost(req)); ok {
			l.Log.Infof("Redirecting to referrer %s", target)
			http.Redirect(res, req, target, http.StatusFound)
			return
		}
		l.Log.Infof("Referrer %s is not a safe post-login destination, falling back", refUrl)
	}

	if redirectURL == "/" {
		l.Log.Info("No navigator extension found, redirecting to /error")
		redirectURL = errorUI
	}
	l.Log.Infof("No source refs resolved , Redirecting to base extension page  %s", redirectURL)
	http.Redirect(res, req, redirectURL, http.StatusFound)
}

// clearRefCookie removes the post-login ref cookie, so that neither an
// abandoned login attempt nor a redeemed one can supply the destination of the
// next one.
func (l *RemoteProvider) clearRefCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     l.RefCookieName,
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
}

// persistRefCookie records this login attempt's post-login destination, and
// deletes whatever a previous attempt left behind when this one carries none.
// An empty value is never written: it would still parse as a present cookie on
// the way back in and outrank the ?ref= the provider echoes back.
func (l *RemoteProvider) persistRefCookie(w http.ResponseWriter, ref string) {
	if ref == "" {
		l.clearRefCookie(w)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     l.RefCookieName,
		Value:    ref,
		Expires:  time.Now().Add(l.LoginCookieDuration),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode, // sent on top-level cross-site GET back from the provider
	})
}

// InitiateLogin - initiates login flow and returns a true to indicate the handler to "return" or false to continue
//
// Every Remote Provider must offer this function
func (l *RemoteProvider) InitiateLogin(w http.ResponseWriter, r *http.Request, _ bool) {
	l.Log.Info(fmt.Sprintf("[AUTH_FLOW] step=InitiateLogin action=start path=%s", r.URL.Path))

	_, supportsAnonymousUserSessions := l.GetProviderProperties().Capabilities.GetEndpointForFeature(PersistAnonymousUser)
	baseCallbackURL, ok := r.Context().Value(MesheryServerCallbackURL).(string)
	if !ok || baseCallbackURL == "" {
		l.Log.Error(fmt.Errorf("unable to initiate login: missing or invalid Meshery server callback URL"))
		httputil.WriteJSONError(w, "unable to initiate login", http.StatusInternalServerError)
		return
	}
	parsedCallbackURL, err := parseAbsoluteHTTPURL(baseCallbackURL)
	if err != nil {
		l.Log.Error(ErrUrlParse(err))
		httputil.WriteJSONError(w, "unable to initiate login", http.StatusInternalServerError)
		return
	}

	// Support for deep-link and redirection to land user on their originally requested page post authentication instead of dropping user on the root (home) page.
	refURLqueryParam := r.URL.Query().Get("ref")

	mesheryVersion := viper.GetString("BUILD")

	ck, err := r.Cookie(TokenCookieName)
	if err != nil || ck.Value == "" {
		// The anonymous exit resolves its destination from this request's own
		// ref and never returns through TokenHandler, so a cookie here would
		// only outlive the attempt that set it and outrank the ?ref= a later
		// Sign In carries - which is how mode=design got dropped. Clear it.
		// It also issues no login state: there is no TokenHandler callback
		// to bind.
		if supportsAnonymousUserSessions {
			l.clearRefCookie(w)
			// A stale HttpOnly login-state cookie from a cancelled regular
			// login cannot be replaced by the anonymous Sign In link's
			// document.cookie write, so the link's nonce would never match
			// the cookie and an echoing provider's callback would 403.
			// Clear it server-side; the JS write can then land.
			clearLoginStateCookie(w)
			l.InterceptLoginAndInitiateAnonymousUserSession(r, w)
			return
		}

		// Bind this login attempt to the browser that started it: mint a
		// one-shot state nonce, carry it in the callback URL the provider
		// redirects back to, and store the same value in a cookie below.
		// TokenHandler only redeems a callback from a browser holding it.
		state, err := newLoginState()
		if err != nil {
			l.Log.Error(fmt.Errorf("failed to generate login state: %v", err))
			httputil.WriteJSONError(w, "unable to initiate login", http.StatusInternalServerError)
			return
		}
		q := parsedCallbackURL.Query()
		q.Set(LoginStateQueryParam, state)
		parsedCallbackURL.RawQuery = q.Encode()
		stateCallbackURL := parsedCallbackURL.String()
		queryParams := url.Values{
			"source": []string{base64.RawURLEncoding.EncodeToString([]byte(stateCallbackURL))},
		}
		if shouldPropagateProviderVersion(l.ProviderVersion) {
			queryParams.Set("provider_version", l.ProviderVersion)
		}
		if shouldPropagateProviderVersion(mesheryVersion) {
			queryParams.Set("meshery_version", mesheryVersion)
		}

		// Capture the originally-requested in-app path as the post-login
		// redirect target. Meshery owns this state in a cookie on its own
		// domain rather than round-tripping it through the remote provider's
		// auth chain, where intermediate hops (e.g. custom-domain bounces)
		// could drop or rewrite the value and land the user on a non-existent
		// route after authentication. TokenHandler reads the cookie back when
		// the provider redirects to /api/user/token, and clears it there. A
		// login that carries no ref deletes the cookie rather than leaving one:
		// an abandoned earlier attempt would otherwise outrank this login's own
		// fallback for the whole LoginCookieDuration.
		l.persistRefCookie(w, refURLqueryParam)
		setLoginStateCookie(w, r, state)

		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "Thu, 01 Jan 1970 00:00:00 GMT")
		l.Log.Info(fmt.Sprintf("[AUTH_FLOW] step=InitiateLogin action=redirect target=%s/login reason=no_token", l.RemoteProviderURL))
		http.Redirect(w, r, l.RemoteProviderURL+"/login?"+queryParams.Encode(), http.StatusFound)
		return
	}

	// TODO: go to ref cookie
	http.Redirect(w, r, "/", http.StatusFound)
}

// IsTransientProviderStatus reports whether a remote provider status means "try
// again later" (a 5xx, 408 Request Timeout or 429 Too Many Requests) rather than
// a refusal of the request.
func IsTransientProviderStatus(status int) bool {
	return status >= http.StatusInternalServerError || status == http.StatusRequestTimeout || status == http.StatusTooManyRequests
}

// GetUserDetails - returns the user details
func (l *RemoteProvider) GetUserDetails(req *http.Request) (*User, error) {
	ep, exists := l.endpointForFeature(UsersProfile)
	if !exists {
		l.Log.Warn(ErrOperationNotAvailable)
		return &User{}, ErrInvalidCapability("UserProfile", l.Name())
	}
	remoteProviderURL, err := url.Parse(l.RemoteProviderURL + ep)
	if err != nil {
		// The parser error can quote fragments of a password, so drop it.
		return nil, ErrUnreachableRemoteProvider(errors.New("provider URL cannot be parsed"))
	}
	cReq, err := http.NewRequestWithContext(req.Context(), http.MethodGet, remoteProviderURL.String(), nil)
	if err != nil {
		return nil, ErrUnreachableRemoteProvider(redactURLErrors(err))
	}
	token, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		if resp == nil {
			// A token refresh the provider refused (for example 401, or 400 for a
			// revoked refresh token) ends the session; only a failure to get an
			// answer at all, or a "try again later" status, means the provider is
			// unreachable.
			if status, ok := httputil.ProviderStatusCode(err); ok && status >= http.StatusBadRequest && !IsTransientProviderStatus(status) {
				return nil, ErrFetch(err, "User Data", status)
			}
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, ErrFetch(err, "User Data", http.StatusUnauthorized)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		// An error body such as {"error": "..."} decodes without complaint into a
		// user with no ID, which would pass for a signed-in user and make
		// SessionInjectorMiddleware keep a session the provider just refused.
		// A "try again later" status is the provider being busy or down, not the
		// session being bad, so it is reported as unreachable and the user is not
		// logged out.
		statusErr := fmt.Errorf("remote provider answered the user profile request with status %d", resp.StatusCode)
		if IsTransientProviderStatus(resp.StatusCode) {
			return nil, withRemoteResponseMetadata(ErrUnreachableRemoteProvider(statusErr), resp)
		}
		return nil, ErrFetch(statusErr, "User Data", resp.StatusCode)
	}
	bd, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "User Data"), resp)
	}

	up := &UserPref{
		Preferences: &Preference{
			AnonymousUsageStats:  true,
			AnonymousPerfResults: true,
		},
	}
	err = json.Unmarshal(bd, up)
	if err != nil {
		return nil, ErrUnmarshal(err, "User Pref")
	}

	// Guard up.Preferences: up is pre-initialized with a non-nil Preferences, so
	// an absent `preferences` field stays non-nil; but an explicit
	// `"preferences": null` from the remote provider overwrites it to nil.
	// Nothing to merge or persist in that case.
	if up.Preferences != nil {
		prefLocal, err := l.ReadFromPersister(up.ID.String())
		// Skip merging on non-unmarshal read errors so a nil prefLocal does
		// not overwrite newer local preferences. Still let ErrUnmarshalCode
		// through so a corrupt local row can be replaced by the remote copy.
		if err != nil && meshkiterrors.GetCode(err) != ErrUnmarshalCode {
			l.Log.Warn(err)
		} else if merged, ok := mergeRemoteUserPreferences(prefLocal, up.Preferences); ok {
			_ = l.writePreservingUpdatedAt(up.ID.String(), merged)
		}
	}

	// Uncomment when Debug verbosity is figured out project wide. | @leecalcote
	// l.Log.Debug("retrieved user: %v", up.User)
	return &up.User, nil
}

// mergeRemoteUserPreferences decides what GetUserDetails persists locally
// from the remote provider's copy of the user's preferences, and reports
// whether anything should be written.
//
// A newer remote copy (or no local copy) replaces the local one. Otherwise
// the local copy is at least as recent: Meshery-owned fields (adapters,
// extensions, usage stats, dashboard, organization/workspace, and load-test
// preferences) stay local, and only RemoteProviderPreferences, which the
// remote provider owns (theme, badges, getting-started state) and may change
// without advancing UpdatedAt, is taken from the remote copy when it
// differs. Replacing the whole local copy in that case would overwrite newer
// local changes, such as an adapter recorded while its remote sync is still
// queued, with the stale remote copy.
//
// In both cases the caller must persist without advancing UpdatedAt: neither a
// field-only refresh nor adopting a remote copy is a local edit, and stamping
// time.Now() would make the persisted state appear newer than it is so a later
// remote copy with an intermediate timestamp would be rejected as stale.
func mergeRemoteUserPreferences(local, remote *Preference) (*Preference, bool) {
	if remote == nil {
		return nil, false
	}
	if local == nil || remote.UpdatedAt.After(local.UpdatedAt) {
		return remote, true
	}
	if reflect.DeepEqual(remote.RemoteProviderPreferences, local.RemoteProviderPreferences) {
		return nil, false
	}
	local.RemoteProviderPreferences = remote.RemoteProviderPreferences
	return local, true
}

func (l *RemoteProvider) GetUserByID(req *http.Request, userID string) ([]byte, error) {
	systemID := viper.GetString("INSTANCE_ID")
	if userID == systemID {
		// Designs/events created by Meshery itself (not a logged-in user)
		// carry the instance's UUID as user_id. The remote provider has no
		// record for it; surface a typed sentinel so the handler can decide
		// the response shape instead of every caller racing to 404.
		return nil, ErrUserIsSystemInstance
	}
	ep, hasCapability := l.endpointForFeature(UsersProfile)
	if !hasCapability {
		err := ErrInvalidCapability("UsersProfile", l.Name())
		l.Log.Warn(err)
		return []byte{}, err
	}

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s/%s", l.RemoteProviderURL, ep, userID))
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)
	token, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "User Profile", resp.StatusCode), resp)
	}

	defer func() {
		_ = resp.Body.Close()
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("User profile retrieved from remote provider.")
		return bdr, nil
	}
	err = withRemoteResponseMetadata(ErrFetch(fmt.Errorf("error retrieving user with ID: %s", userID), "User Profile", resp.StatusCode), resp)
	l.Log.Error(err)
	return nil, err
}

func (l *RemoteProvider) GetUsers(token, page, pageSize, search, order, filter string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(UsersIdentity)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("UsersIdentity", l.Name())
	}

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	q := remoteProviderURL.Query()
	if page != "" {
		q.Set("page", page)
	}
	if pageSize != "" {
		q.Set("pagesize", pageSize)
	}
	if search != "" {
		q.Set("search", search)
	}
	if order != "" {
		q.Set("order", order)
	}
	if filter != "" {
		q.Set("filter", filter)
	}
	remoteProviderURL.RawQuery = q.Encode()

	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, ErrFetch(err, "Users Data", http.StatusUnauthorized)
	}

	defer func() {
		_ = resp.Body.Close()
	}()

	bd, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Users Data"), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("user data retrieved from remote provider")
		return bd, nil
	}
	err = withRemoteResponseMetadata(ErrFetch(err, "Users Data", resp.StatusCode), resp)
	l.Log.Error(err)
	return nil, err
}

// GetUsersKeys returns keys from a user via /api/identity/users/keys
func (l *RemoteProvider) GetUsersKeys(token, page, pageSize, search, order, filter string, orgID string) ([]byte, error) {
	providerProperties := l.GetProviderProperties()
	if !providerProperties.Capabilities.IsSupported(UsersKeys) {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("UsersKeys", providerProperties.ProviderName)
	}

	ep, hasCapability := providerProperties.Capabilities.GetEndpointForFeature(PersistOrganizations)
	if !hasCapability {
		err := ErrInvalidCapability("PersistOrganizations", providerProperties.ProviderName)
		l.Log.Warn(err)
		return []byte{}, err
	}
	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep + "/" + orgID + "/users/keys")
	q := remoteProviderURL.Query()
	if page != "" {
		q.Set("page", page)
	}
	if pageSize != "" {
		q.Set("pagesize", pageSize)
	}
	if search != "" {
		q.Set("search", search)
	}
	if order != "" {
		q.Set("order", order)
	}
	if filter != "" {
		q.Set("filter", filter)
	}
	remoteProviderURL.RawQuery = q.Encode()
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)
	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, ErrFetch(fmt.Errorf("unable to fetch keys for the org id %s", orgID), "Users keys", http.StatusUnauthorized)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bd, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Users Keys"), resp)
	}
	if resp.StatusCode == http.StatusOK {
		l.Log.Info("user keys retrieved from remote provider")
		return bd, nil
	}
	err = withRemoteResponseMetadata(ErrFetch(fmt.Errorf("unable to fetch keys for the org id %s", orgID), "Users Keys", resp.StatusCode), resp)
	l.Log.Error(err)
	return nil, err
}

// GetSession - validates the current request, attempts for a refresh of token, and then return its validity
//
// It is assumed that each remote provider will support this feature
func (l *RemoteProvider) GetSession(req *http.Request) error {
	ts, err := l.GetToken(req)
	if err != nil || ts == "" {
		l.Log.Info("session not found")
		return ErrEmptySession
	}

	// Step 1: Verify JWT signature and claims locally
	jwtClaims, verifyErr := l.VerifyToken(ts)
	if verifyErr != nil {
		// Local verification failed — try introspection as fallback
		if introspectErr := l.introspectToken(req.Context(), ts); introspectErr == nil {
			return nil
		}
		l.Log.Info("Token verification and introspection failed, attempting refresh")
		// Both failed — attempt token refresh as last resort
		newts, refreshErr := l.refreshToken(req.Context(), ts)
		if refreshErr != nil {
			l.Log.Error(ErrTokenRefresh(refreshErr))
			return ErrTokenRefresh(refreshErr)
		}
		if _, verifyErr2 := l.VerifyToken(newts); verifyErr2 != nil {
			l.Log.Error(ErrTokenVerify(verifyErr2))
			return ErrTokenVerify(verifyErr2)
		}
		return nil
	}

	if jwtClaims == nil {
		l.Log.Error(ErrNilJWKs)
		return ErrNilJWKs
	}

	// Step 2: If JWT has an expiry claim, introspect to confirm it's not revoked.
	// Tokens without exp are infinite JWTs — skip introspection for those.
	if (*jwtClaims)["exp"] != nil {
		if introspectErr := l.introspectToken(req.Context(), ts); introspectErr != nil {
			l.Log.Info("Token introspection failed, attempting refresh")
			// Introspection failed — attempt token refresh before giving up
			newts, refreshErr := l.refreshToken(req.Context(), ts)
			if refreshErr != nil {
				l.Log.Error(ErrTokenRefresh(refreshErr))
				return ErrTokenRefresh(refreshErr)
			}
			if introspectErr2 := l.introspectToken(req.Context(), newts); introspectErr2 != nil {
				return introspectErr2
			}
		}
	}

	return nil
}

// GetProviderToken - returns provider token
func (l *RemoteProvider) GetProviderToken(req *http.Request) (string, error) {
	tokenVal, err := l.GetToken(req)
	if err != nil {
		return "", err
	}
	return tokenVal, nil
}

// providerLogoutTimeout bounds the provider calls Logout makes: /logout, then /revoke.
const providerLogoutTimeout = 30 * time.Second

// Logout - logout from provider backend
//
// It is assumed that every remote provider will support this feature
func (l *RemoteProvider) Logout(w http.ResponseWriter, req *http.Request) error {
	// construct remote provider logout url
	remoteProviderURL, err := url.Parse(fmt.Sprintf("%s%s", l.RemoteProviderURL, "/logout"))
	if err != nil {
		err = ErrLogout(err)
		l.Log.Error(err)
		return err
	}
	l.Log.Debug("constructed url: ", remoteProviderURL.String())

	// The provider's logout is a GET with no payload, as LogoutHandler (GET
	// only) sends it. req is not always a logout request: SessionInjectorMiddleware
	// logs out on the request the provider just refused, for example a
	// kubeconfig upload, so none of its method or body is passed on.
	// The calls to the provider (/logout, then /revoke) share one deadline, so
	// a provider that never answers cannot hold that request open; it also
	// covers reading the answer below.
	timeout := l.logoutTimeout
	if timeout <= 0 {
		timeout = providerLogoutTimeout
	}
	ctx, cancel := context.WithTimeout(req.Context(), timeout)
	defer cancel()
	cReq, err := http.NewRequestWithContext(ctx, http.MethodGet, remoteProviderURL.String(), nil)
	if err != nil {
		err = ErrLogout(err)
		l.Log.Error(err)
		return err
	}
	tokenString, err := l.GetToken(req)
	if err != nil {
		err = ErrLogout(err)
		l.Log.Error(err)
		return err
	}

	// gets session cookie from the request headers
	sessionCookie, err := req.Cookie("session_cookie")
	if err != nil {
		err = ErrGetSessionCookie(err)
		l.Log.Error(err)
		return err
	}

	// adds session cookie to the new request headers
	// necessary to run logout flow on the remote provider
	cReq.AddCookie(&http.Cookie{
		Name:  "session_cookie",
		Value: sessionCookie.Value,
	})

	// adds return_to cookie to the new request headers
	// necessary to inform remote provider to return back to Meshery UI
	cReq.AddCookie(&http.Cookie{Name: "return_to", Value: "provider_ui"})

	// make request to remote provider with contructed URL and updated headers (like session_cookie, return_to cookies)
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		err = ErrUnreachableRemoteProvider(err)
		l.Log.Error(err)
		return err
	}

	defer func() {
		_ = resp.Body.Close()
	}()
	bd, err := io.ReadAll(resp.Body)
	if err != nil {
		l.Log.Error(ErrLogout(err))
		return err
	}
	l.Log.Info("response retrieved from remote provider")
	// if request succeeds then redirect to Provider UI
	// And empties the token and session cookies
	if resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusOK {
		// gets the token from the request headers
		ck, err := req.Cookie(TokenCookieName)
		if err == nil {
			err = l.revokeToken(ctx, ck.Value)
		}
		if err != nil {
			l.Log.Error(ErrLogout(fmt.Errorf("token cannot be revoked:%v", err)))
		}
		l.UnSetJWTCookie(w)

		l.UnSetProviderSessionCookie(w)
		return nil
	}
	l.Log.Error(ErrLogout(fmt.Errorf("error performing logout: %s", bd)))
	return errors.New(string(bd))
}

// HandleUnAuthenticated redirects to alert user of expired session.
// Includes redirect loop detection — if the user has been redirected more than
// MaxAuthRetries times within a short window, an error page is served instead
// of continuing the redirect chain.
func (l *RemoteProvider) HandleUnAuthenticated(w http.ResponseWriter, req *http.Request) {
	retries := GetAuthRetryCount(req)
	l.Log.Info(fmt.Sprintf("[AUTH_FLOW] step=HandleUnAuthenticated action=start path=%s retry=%d/%d", req.URL.Path, retries, MaxAuthRetries))
	if retries >= MaxAuthRetries {
		l.Log.Error(fmt.Errorf("[AUTH_FLOW] step=HandleUnAuthenticated action=loop_detected retry=%d, breaking the redirect loop", retries))
		// Clear auth session cookies (JWT + provider session) to give the user a clean slate.
		// The provider selection cookie (meshery-provider) is intentionally preserved
		// so the user doesn't have to re-select their provider.
		l.UnSetJWTCookie(w)
		l.UnSetProviderSessionCookie(w)
		ClearAuthRetryCookie(w)
		httputil.WriteMeshkitError(
			w,
			ErrRemoteProviderAuthExhausted(fmt.Errorf("please clear your browser cookies for this site and try again")),
			http.StatusUnauthorized,
		)
		return
	}
	SetAuthRetryCookie(w, retries+1)

	_, err := req.Cookie("meshery-provider")
	if err == nil {
		// remove the cookie from the browser and redirect to inform about expired session.
		l.UnSetJWTCookie(w)
		http.Redirect(w, req, "/auth/login?"+req.URL.RawQuery, http.StatusFound)
		return
	}
	http.Redirect(w, req, "/provider", http.StatusFound)
}

func (l *RemoteProvider) SaveK8sContext(token string, k8sContext K8sContext, additionalMetadata map[string]any) (connections.Connection, error) {
	if k8sContext.ConnectionID != "" {
		connectionID := uuid.FromStringOrNil(k8sContext.ConnectionID)
		if connectionID != uuid.Nil {
			conn, status, _ := l.GetConnectionByID(token, connectionID)
			if status >= http.StatusOK && status < http.StatusMultipleChoices && conn != nil && conn.Kind == "kubernetes" {
				return connections.Connection{}, ErrContextAlreadyPersisted
			}
		}
	}

	// An unreachable context has no server ID assigned; persist it anyway as a
	// discovered connection rather than dereferencing a nil pointer.
	var k8sServerID uuid.UUID
	if k8sContext.KubernetesServerID != nil {
		k8sServerID = *k8sContext.KubernetesServerID
	}

	var mesheryInstanceID string
	if k8sContext.MesheryInstanceID != nil {
		mesheryInstanceID = k8sContext.MesheryInstanceID.String()
	}

	_metadata := map[string]string{
		"id":                 k8sContext.ID,
		"server":             k8sContext.Server,
		"mesheryInstanceId":  mesheryInstanceID,
		"deploymentType":     k8sContext.DeploymentType,
		"version":            k8sContext.Version,
		"name":               k8sContext.Name,
		"kubernetesServerId": k8sServerID.String(),
	}
	metadata := make(map[string]interface{}, len(_metadata)+len(additionalMetadata))
	for k, v := range _metadata {
		metadata[k] = v
	}

	maps.Copy(metadata, additionalMetadata)

	// if undefined -> set to default
	if connections.MeshsyncDeploymentModeFromMetadata(metadata) == connections.MeshsyncDeploymentModeUndefined {
		connections.MaterializeMeshsyncDeploymentMode(
			metadata,
			l.MeshsyncDefaultDeploymentMode,
		)
	}

	cred := map[string]interface{}{
		"auth":    k8sContext.Auth,
		"cluster": k8sContext.Cluster,
	}

	conn := &connections.ConnectionPayload{
		Kind:    "kubernetes",
		Type:    "platform",
		SubType: "orchestrator",
		Name:    k8sContext.Name,
		// Eventually the status would depend on other factors like, whether user administratively processed it or not
		// Is clsuter reachable and other reasons.
		Status:           connections.DISCOVERED,
		MetaData:         metadata,
		CredentialSecret: cred,
	}

	connection, err := l.SaveConnection(conn, token, true)
	if err != nil {
		l.Log.Error(ErrPersistConnection(err))
		return connections.Connection{}, err
	}
	if connection == nil {
		// SaveConnection returns (nil, nil) when a 2xx page's first entry is
		// null. An empty page is already an error. Guard the dereference
		// below so a malformed response is a structured error, not a panic.
		err := ErrPersistConnection(fmt.Errorf("remote provider returned a nil connection for kubernetes context %q", conn.Name))
		l.Log.Error(err)
		return connections.Connection{}, err
	}

	l.Log.Infof("persisted kubernetes context %q to remote provider as connection %s", connection.Name, connection.ID)

	return *connection, nil
}

func (l *RemoteProvider) GetK8sContexts(token, page, pageSize, search, order string, withStatus string, withCredentials bool) ([]byte, error) {
	MesheryInstanceID, ok := viper.Get("INSTANCE_ID").(*core.Uuid)
	if !ok || MesheryInstanceID == nil {
		return nil, ErrMesheryInstanceID
	}
	mi := MesheryInstanceID.String()
	l.Log.Info("attempting to fetch kubernetes contexts from cloud for Meshery instance: ", mi)
	ep, hasCapability := l.endpointForFeature(PersistConnection)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistConnection", l.Name())
	}
	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s?kind=kubernetes", l.RemoteProviderURL, ep))
	q := remoteProviderURL.Query()
	if page != "" {
		q.Set("page", page)
	}
	if pageSize != "" {
		q.Set("pagesize", pageSize)
	}
	if search != "" {
		q.Set("search", search)
	}
	if order != "" {
		q.Set("order", order)
	}
	if withStatus != "" {
		q.Set("status", withStatus)
	}
	q.Set("withCredentials", strconv.FormatBool(withCredentials))
	q.Set("mesheryInstanceId", mi)
	remoteProviderURL.RawQuery = q.Encode()
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		err = withRemoteResponseMetadata(ErrFetch(err, "Kubernetes Contexts", resp.StatusCode), resp)
		l.Log.Error(err)
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK {
		// Remote provider now returns `connections.ConnectionPage` for kubernetes connections.
		var cp connections.ConnectionPage
		if err := json.Unmarshal(bdr, &cp); err == nil && cp.Connections != nil {
			contexts := make([]*K8sContext, 0, len(cp.Connections))
			for _, c := range cp.Connections {
				ctx, err := K8sContextFromConnectionWithCredentials(Provider(l), token, c, withCredentials)
				if err != nil {
					// One unsafe credential must not take the whole listing
					// down; it simply cannot be used to build a client.
					if c != nil && meshkiterrors.GetCode(err) == ErrUnsafeKubeCredentialCode {
						l.Log.Warn(fmt.Errorf("skipping Kubernetes connection %q: %w", c.Name, err))
						continue
					}
					if c == nil {
						return nil, fmt.Errorf("failed to convert remote Kubernetes connection: %w", err)
					}
					return nil, fmt.Errorf(
						"failed to convert remote Kubernetes connection %q: %w",
						c.Name,
						err,
					)
				}
				contexts = append(contexts, &ctx)
			}

			page := MesheryK8sContextPage{
				Page:       uint64(cp.Page),
				PageSize:   uint64(cp.PageSize),
				TotalCount: cp.TotalCount,
				Contexts:   contexts,
			}
			out, _ := json.Marshal(page)
			l.Log.Info("kubernetes contexts retrieved from remote provider")
			return out, nil
		}

		l.Log.Info("kubernetes contexts retrieved from remote provider")
		return bdr, nil
	}
	err = withRemoteResponseMetadata(ErrFetch(fmt.Errorf("unable to fetch kubernetes contexts"), "Kubernetes Contexts", resp.StatusCode), resp)
	l.Log.Error(err)
	return nil, err
}

func (l *RemoteProvider) LoadAllK8sContext(token string) ([]*K8sContext, error) {
	page := 0
	pageSize := 25
	results := []*K8sContext{}

	for {
		res, err := l.GetK8sContexts(token, strconv.Itoa(page), strconv.Itoa(pageSize), "", "", string(connections.CONNECTED), true)
		if err != nil {
			return results, err
		}
		var k8scontext MesheryK8sContextPage
		err = json.Unmarshal(res, &k8scontext)
		if err != nil {
			return results, ErrMarshal(err, "kubernetes context")
		}
		results = append(results, k8scontext.Contexts...)

		if (page+1)*pageSize >= k8scontext.TotalCount {
			break
		}

		page++
	}

	return results, nil
}

func (l *RemoteProvider) GetK8sContext(token, connectionID string) (K8sContext, error) {
	l.Log.Info("attempting to fetch kubernetes context from cloud for connection id: ", connectionID)

	if !l.supportsFeature(PersistConnection) {
		l.Log.Error(ErrOperationNotAvailable)
		return K8sContext{}, ErrInvalidCapability("PersistConnection", l.Name())
	}

	connID := uuid.FromStringOrNil(connectionID)
	if connID == uuid.Nil {
		return K8sContext{}, httputil.WithProviderStatus(fmt.Errorf("invalid connection id: %s", connectionID), http.StatusBadRequest)
	}

	conn, status, err := l.GetConnectionByID(token, connID)
	if err != nil {
		return K8sContext{}, httputil.PreserveProviderResponseMetadata(ErrFetch(err, "Kubernetes Context", status), err)
	}
	if conn == nil {
		return K8sContext{}, ErrFetch(fmt.Errorf("connection not found"), "Kubernetes Context", status)
	}

	ctx, err := K8sContextFromConnection(Provider(l), token, conn)
	if err != nil {
		return K8sContext{}, err
	}
	l.Log.Info("Retrieved Kubernetes context from remote provider.")
	return ctx, nil
}

// FetchResults - fetches results for profile id from provider backend
func (l *RemoteProvider) FetchResults(tokenVal string, page, pageSize, search, order, profileID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistPerformanceProfiles)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("PersistPerformanceProfiles", l.Name())
	}

	l.Log.Info("attempting to fetch results from cloud")

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL)
	remoteProviderURL.Path = path.Join(ep, profileID, "results")
	q := remoteProviderURL.Query()
	if page != "" {
		q.Set("page", page)
	}
	if pageSize != "" {
		q.Set("pagesize", pageSize)
	}
	if search != "" {
		q.Set("search", search)
	}
	if order != "" {
		q.Set("order", order)
	}
	remoteProviderURL.RawQuery = q.Encode()
	l.Log.Debug("constructed results url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	// tokenString, err := l.GetToken(req)
	// if err != nil {
	// 	return nil, err
	// }
	resp, err := l.DoRequest(cReq, tokenVal)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Perf Results", resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Perf Result"), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("Retrieved results from remote provider")
		return bdr, nil
	}
	err = withRemoteResponseMetadata(ErrFetch(err, string(bdr), resp.StatusCode), resp)
	l.Log.Error(err)
	return nil, err
}

// FetchAllResults - fetches results from provider backend
func (l *RemoteProvider) FetchAllResults(tokenString string, page, pageSize, search, order, from, to string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistResults)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return []byte{}, ErrInvalidCapability("Persist Results", l.Name())
	}

	l.Log.Info("Fetching results from remote provider.")

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	q := remoteProviderURL.Query()
	if page != "" {
		q.Set("page", page)
	}
	if pageSize != "" {
		q.Set("pagesize", pageSize)
	}
	if search != "" {
		q.Set("search", search)
	}
	if order != "" {
		q.Set("order", order)
	}
	if from != "" {
		q.Set("from", from)
	}
	if to != "" {
		q.Set("to", to)
	}

	remoteProviderURL.RawQuery = q.Encode()
	l.Log.Debug("constructed results url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "All Perf results", resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "All Perf results"), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("Retrieved results from remote provider.")
		return bdr, nil
	}
	err = withRemoteResponseMetadata(ErrFetch(err, string(bdr), resp.StatusCode), resp)
	l.Log.Error(err)
	return nil, err
}

// FetchSmiResults - fetches results from provider backend
func (l *RemoteProvider) FetchSmiResults(req *http.Request, page, pageSize, search, order string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistSMIResults)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return []byte{}, ErrInvalidCapability("PersistSMIResults", l.Name())
	}

	l.Log.Info("attempting to fetch SMI conformance results from remote provider")

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	q := remoteProviderURL.Query()
	if page != "" {
		q.Set("page", page)
	}
	if pageSize != "" {
		q.Set("pagesize", pageSize)
	}
	if search != "" {
		q.Set("search", search)
	}
	if order != "" {
		q.Set("order", order)
	}
	remoteProviderURL.RawQuery = q.Encode()
	l.Log.Debug("constructed smi results url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)
	tokenString, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "SMI Result", resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "SMI Result"), resp)
	}
	if resp.StatusCode == http.StatusOK {
		l.Log.Info("results retrieved from remote provider")
		return bdr, nil
	}
	err = withRemoteResponseMetadata(ErrFetch(err, "SMI Result", resp.StatusCode), resp)
	l.Log.Error(err)
	return nil, err
}

// FetchSmiResult - fetches single result from provider backend with given id
func (l *RemoteProvider) FetchSmiResult(req *http.Request, page, pageSize, search, order string, resultID core.Uuid) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistSMIResults)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return []byte{}, ErrInvalidCapability("PersistSMIResults", l.Name())
	}

	l.Log.Info("attempting to fetch smi result from cloud for id: ", resultID)

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s/%s", l.RemoteProviderURL, ep, resultID.String()))
	q := remoteProviderURL.Query()
	if page != "" {
		q.Set("page", page)
	}
	if pageSize != "" {
		q.Set("pagesize", pageSize)
	}
	if search != "" {
		q.Set("search", search)
	}
	if order != "" {
		q.Set("order", order)
	}
	remoteProviderURL.RawQuery = q.Encode()
	l.Log.Debug("constructed smi result url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)
	tokenString, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "SMI Result", resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "SMI Result"), resp)
	}
	if resp.StatusCode == http.StatusOK {
		l.Log.Info("Retrieved result from remote provider")
		return bdr, nil
	}
	err = withRemoteResponseMetadata(ErrFetch(err, "SMI Result", resp.StatusCode), resp)
	l.Log.Error(err)
	return nil, err
}

// GetResult - fetches result from provider backend for the given result id
func (l *RemoteProvider) GetResult(tokenVal string, resultID core.Uuid) (*MesheryResult, error) {
	ep, hasCapability := l.endpointForFeature(PersistResult)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistResult", l.Name())
	}

	l.Log.Info("attempting to fetch result from cloud for id: ", resultID)

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s/%s", l.RemoteProviderURL, ep, resultID.String()))
	l.Log.Debug("constructed result url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	// tokenString, err := l.GetToken(req)
	// if err != nil {
	// 	return nil, err
	// }
	resp, err := l.DoRequest(cReq, tokenVal)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		err = withRemoteResponseMetadata(ErrFetch(err, "Perf Result "+resultID.String(), resp.StatusCode), resp)
		l.Log.Error(err)
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Perf Result "+resultID.String()), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("result retrieved from remote provider")
		res := &MesheryResult{}
		err = json.Unmarshal(bdr, res)
		if err != nil {
			err = ErrUnmarshal(err, "Perf Result "+resultID.String())
			l.Log.Error(err)
			return nil, err
		}
		return res, nil
	}
	err = withRemoteResponseMetadata(ErrFetch(err, string(bdr), resp.StatusCode), resp)
	l.Log.Error(err)
	return nil, err
}

// PublishResults - publishes results to the provider backend synchronously
func (l *RemoteProvider) PublishResults(req *http.Request, result *MesheryResult, profileID string) (string, error) {
	ep, hasCapability := l.endpointForFeature(PersistPerformanceProfiles)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return "", ErrInvalidCapability("PersistPerformanceProfiles", l.Name())
	}

	data, err := json.Marshal(result)
	if err != nil {
		return "", ErrMarshal(err, "meshery metrics for shipping")
	}

	l.Log.Debug(fmt.Sprintf("Result: %s, size: %d", data, len(data)))
	l.Log.Info("attempting to publish results to remote provider")
	bf := bytes.NewBuffer(data)

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL)
	remoteProviderURL.Path = path.Join(ep, profileID, "results")
	cReq, _ := http.NewRequest(http.MethodPost, remoteProviderURL.String(), bf)
	tokenString, err := l.GetToken(req)
	if err != nil {
		return "", err
	}
	l.Log.Info("request: ", cReq)
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return "", ErrUnreachableRemoteProvider(err)
		}
		err = withRemoteResponseMetadata(ErrPost(err, "Perf Results", resp.StatusCode), resp)
		l.Log.Error(err)
		return "", err
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		l.Log.Error(ErrDataRead(err, "response body"))
		return "", withRemoteResponseMetadata(ErrDataRead(err, "Perf Result"), resp)
	}
	if resp.StatusCode == http.StatusCreated {
		l.Log.Info("Published results to remote provider.")
		idMap := map[string]string{}
		if err = json.Unmarshal(bdr, &idMap); err != nil {
			return "", ErrUnmarshal(err, "Perf Result")
		}
		resultID, ok := idMap["id"]
		if ok {
			return resultID, nil
		}
		return "", nil
	}
	err = withRemoteResponseMetadata(ErrPost(err, string(bdr), resp.StatusCode), resp)
	l.Log.Error(err)
	return "", err
}

// PublishSmiResults publishes SMI results to the remote provider synchronously
// using the supplied request-scoped auth token.
func (l *RemoteProvider) PublishSmiResults(tokenVal string, result *SmiResult) (string, error) {
	ep, hasCapability := l.endpointForFeature(PersistSMIResults)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return "", ErrInvalidCapability("PersistSMIResults", l.Name())
	}

	tokenVal = strings.TrimSpace(tokenVal)
	if tokenVal == "" {
		return "", ErrGetToken(fmt.Errorf("provider token is required to publish SMI results"))
	}

	data, err := json.Marshal(result)
	if err != nil {
		return "", ErrMarshal(err, "meshery metrics for shipping")
	}

	l.Log.Debug(fmt.Sprintf("Result: %s, size: %d", data, len(data)))
	l.Log.Info("attempting to publish results to remote provider")
	bf := bytes.NewReader(data)

	remoteProviderURL, err := url.Parse(l.RemoteProviderURL + ep)
	if err != nil {
		return "", ErrUrlParse(err)
	}
	cReq, err := http.NewRequest(http.MethodPost, remoteProviderURL.String(), bf)
	if err != nil {
		return "", ErrDoRequest(err, http.MethodPost, remoteProviderURL.String())
	}
	resp, err := l.DoRequest(cReq, tokenVal)
	if err != nil {
		if resp == nil {
			return "", httputil.PreserveProviderResponseMetadata(ErrUnreachableRemoteProvider(err), err)
		}
		return "", withRemoteResponseMetadata(ErrPost(err, "SMI Result", resp.StatusCode), resp)
	}
	if resp == nil {
		return "", ErrUnreachableRemoteProvider(fmt.Errorf("remote provider returned an empty response"))
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", withRemoteResponseMetadata(ErrDataRead(err, "SMI Result"), resp)
	}
	if resp.StatusCode == http.StatusCreated {
		l.Log.Info("results published to remote provider")
		idMap := map[string]string{}
		if err = json.Unmarshal(bdr, &idMap); err != nil {
			return "", ErrUnmarshal(err, "idMap")
		}
		resultID, ok := idMap["id"]
		if ok {
			return resultID, nil
		}
		return "", nil
	}
	return "", withRemoteResponseMetadata(ErrPost(fmt.Errorf("unexpected status code %d", resp.StatusCode), string(bdr), resp.StatusCode), resp)
}

// PersistEvent persists a user-initiated event to the remote provider.
// When the token is empty or remote persistence fails, it falls back to local persistence.
//
// The event is sent with every field it carries, including the optional
// condition correlation (correlationKey, occurrenceCount, firstSeenAt,
// lastSeenAt, resolvedAt), source, type, specversion and trace context
// (traceId, parentId). The remote provider applies the createEvent
// correlation contract to them; the local fallback, EventsPersister, applies
// the same contract, so an event behaves alike on both paths. It returns the
// event as the remote provider (or the local fallback) stored it. The event is
// the server's own: one that names no source is sent with source
// EventSourceServer.
func (l *RemoteProvider) PersistEvent(event events.Event, token string) (PersistedEvent, error) {
	return l.persist(withServerSource(event), token)
}

// CorrelatesConditions reports whether the remote provider answered the most
// recent create carrying a correlationKey with an Event-Disposition, which a
// provider that predates condition correlation omits. Until such a create has
// been answered it is false.
func (l *RemoteProvider) CorrelatesConditions() bool {
	return l.correlatesConditions.Load()
}

// PersistClientEvent persists an event a client sent as PersistEvent does, but
// with its source as sent: one that names no source is recorded without one.
func (l *RemoteProvider) PersistClientEvent(event events.Event, token string) (PersistedEvent, error) {
	return l.persist(event, token)
}

func (l *RemoteProvider) persist(event events.Event, token string) (PersistedEvent, error) {
	// The remote path bypasses EventsPersister, so the event is prepared here
	// too; the local fallback re-prepares an already prepared event, which
	// changes nothing.
	event = PrepareEventForPersistence(event, l.Log)
	if strings.TrimSpace(token) == "" {
		return l.EventsPersister.persist(event)
	}
	persisted, err := l.persistEventRemote(event, token)
	if err != nil {
		l.Log.Warn(fmt.Errorf("remote event persistence failed, falling back to local DB: %w", err))
		return l.EventsPersister.persist(event)
	}
	return persisted, nil
}

// PersistSystemEvent persists a system-initiated event (MeshSync, registry seeding,
// auto-registration) to the local database. These events have no user request context.
func (l *RemoteProvider) PersistSystemEvent(event events.Event) (PersistedEvent, error) {
	return l.EventsPersister.PersistSystemEvent(event)
}

// persistEventRemote sends an event to the remote provider for persistence and
// returns the event as the remote provider stored it.
func (l *RemoteProvider) persistEventRemote(event events.Event, tokenString string) (PersistedEvent, error) {
	ep, hasCapability := l.endpointForFeature(PersistEvents)
	if !hasCapability {
		return PersistedEvent{}, ErrInvalidCapability("PersistEvents", l.Name())
	}

	data, err := json.Marshal(event)
	if err != nil {
		return PersistedEvent{}, ErrMarshal(err, "meshery event")
	}

	l.Log.Infof("attempting to publish event to remote provider, size: %d", len(data))
	bf := bytes.NewBuffer(data)
	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)

	// Some handlers wait for this save, so don't wait forever for an answer.
	ctx, cancel := l.connectionRequestContext()
	defer cancel()
	cReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, remoteProviderURL.String(), bf)

	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		return PersistedEvent{}, ErrUnreachableRemoteProvider(err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	// createEvent answers 201 when it records a new event and 200 when it
	// recorded nothing new: a replayed idempotencyKey, or an occurrence counted
	// on (or a resolution of) an open condition. Any 2xx means the remote
	// provider has the event, so none may fall back to the local database,
	// which would store a second copy.
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return PersistedEvent{}, ErrPost(fmt.Errorf("error persisting event with the remote provider"), "event", resp.StatusCode)
	}
	disposition := EventDisposition(resp.Header.Get(EventDispositionHeader))
	if event.CorrelationKey != nil && *event.CorrelationKey != "" {
		l.correlatesConditions.Store(disposition != "")
	}
	if disposition == "" && resp.StatusCode == http.StatusCreated {
		disposition = EventCreated
	}
	l.Log.Debugf("remote provider recorded event (%s: %s)", EventDispositionHeader, disposition)

	// The answer carries the event as stored, which for an incremented,
	// resolved or replayed create is an earlier event with its own ID.
	var stored *events.Event
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		l.Log.Warn(ErrDataRead(err, "remote provider event response"))
	} else if len(bytes.TrimSpace(body)) > 0 {
		var decoded events.Event
		if err := json.Unmarshal(body, &decoded); err != nil {
			l.Log.Warn(ErrUnmarshal(err, "remote provider event response"))
		} else if !decoded.ID.IsNil() {
			stored = &decoded
		}
	}
	if stored == nil {
		if recordedNothingNew(disposition) {
			// The create recorded nothing new, so the event as sent is not
			// what is stored: its ID names no row. Without the stored event
			// in the answer there is nothing to present; the caller reports
			// nothing new for it.
			l.Log.Warn(fmt.Errorf("remote provider answered %s: %s without the stored event", EventDispositionHeader, disposition))
			return PersistedEvent{Disposition: disposition}, nil
		}
		// A remote provider that answers a create with no event stored the
		// event as sent.
		stored = &event
	}
	return PersistedEvent{Event: stored, Disposition: disposition}, nil
}

// recordedNothingNew reports whether a create with disposition recorded no
// new event: it counted an occurrence on, or resolved, an open condition, or
// it was a replay. The stored event is then an earlier one, never the event
// sent.
func recordedNothingNew(disposition EventDisposition) bool {
	switch disposition {
	case EventIncremented, EventResolved, EventReplayed:
		return true
	default:
		return false
	}
}

func (l *RemoteProvider) GetEvents(token string, eventsFilter *events.EventsFilter, page int, userID core.Uuid, sysID core.Uuid) (*EventsResponse, error) {
	if !l.supportsFeature(PersistEvents) {
		l.Log.Error(ErrInvalidCapability("PersistEvents", l.Name()))
		return nil, ErrInvalidCapability("PersistEvents", l.Name())
	}

	l.Log.Info("attempting to fetch events from remote provider")

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + "/api/events/list")
	q := remoteProviderURL.Query()
	q.Set("page", strconv.Itoa(page))
	q.Set("pagesize", strconv.Itoa(eventsFilter.Limit))
	q.Set("search", eventsFilter.Search)
	q.Set("order", fmt.Sprintf("%s %s", eventsFilter.SortOn, eventsFilter.Order))
	filterBytes, _ := json.Marshal(eventsFilter)
	q.Set("filter", string(filterBytes))

	remoteProviderURL.RawQuery = q.Encode()
	l.Log.Debug("constructed events url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Events", resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Events"), resp)
	}

	if resp.StatusCode != http.StatusOK {
		err = withRemoteResponseMetadata(ErrFetch(fmt.Errorf("unable to fetch events"), fmt.Sprint(string(bdr)), resp.StatusCode), resp)
		l.Log.Error(err)
		return nil, err
	}

	eventsResponse := &EventsResponse{}

	type ProviderResp struct {
		Data                 []*events.Event         `json:"data"`
		Page                 int                     `json:"page"`
		TotalCount           int64                   `json:"totalCount"`
		PageSize             int                     `json:"pageSize"`
		ReadCount            int64                   `json:"readCount"`
		CountBySeverityLevel []*CountBySeverityLevel `json:"countBySeverityLevel"`
	}

	response := &ProviderResp{}

	if err := json.Unmarshal(bdr, &response); err != nil {
		return nil, ErrUnmarshal(err, "Events Response")
	}

	// A remote provider may send null (or omit) data and countBySeverityLevel
	// when there are no events. A nil slice encodes as JSON null, which breaks
	// the UI; normalize to empty slices, as the local provider does.
	eventsResponse.Events = response.Data
	if eventsResponse.Events == nil {
		eventsResponse.Events = []*events.Event{}
	}
	eventsResponse.Page = response.Page
	eventsResponse.TotalCount = response.TotalCount
	eventsResponse.PageSize = response.PageSize
	eventsResponse.CountBySeverityLevel = response.CountBySeverityLevel
	if eventsResponse.CountBySeverityLevel == nil {
		eventsResponse.CountBySeverityLevel = []*CountBySeverityLevel{}
	}
	eventsResponse.ReadCount = response.ReadCount

	return eventsResponse, nil

}

func (l *RemoteProvider) GetEventTypes(token string, userID core.Uuid, sysID core.Uuid) (EventTypesResponse, error) {

	eventTypes := EventTypesResponse{}

	_, hasCapability := l.endpointForFeature(PersistEvents)
	if !hasCapability {
		l.Log.Error(ErrInvalidCapability("PersistEvents", l.Name()))
		return eventTypes, ErrInvalidCapability("PersistEvents", l.Name())
	}

	l.Log.Info("attempting to fetch events types from remote provider")

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + "/api/events/types")
	q := remoteProviderURL.Query()

	remoteProviderURL.RawQuery = q.Encode()
	l.Log.Debug("constructed events url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		return eventTypes, httputil.PreserveProviderResponseMetadata(ErrFetch(err, "Events", statusOf(resp)), err)
	}

	defer func() {
		_ = resp.Body.Close()
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return eventTypes, withRemoteResponseMetadata(ErrDataRead(err, "Events"), resp)
	}

	if resp.StatusCode != http.StatusOK {
		err = withRemoteResponseMetadata(ErrFetch(fmt.Errorf("unable to fetch event types"), fmt.Sprint(string(bdr)), resp.StatusCode), resp)
		l.Log.Error(err)
		return eventTypes, err
	}

	type Response struct {
		Action   string `json:"action"`
		Category string `json:"category"`
	}

	eventTypesResponse := []Response{}

	err = json.Unmarshal(bdr, &eventTypesResponse)

	if err != nil {
		return eventTypes, ErrUnmarshal(err, "Events Response")
	}

	for _, eventType := range eventTypesResponse {
		eventTypes.Action = append(eventTypes.Action, eventType.Action)
		eventTypes.Category = append(eventTypes.Category, eventType.Category)
	}
	slices.Sort(eventTypes.Action)
	slices.Sort(eventTypes.Category)
	eventTypes.Action = slices.Compact(eventTypes.Action)
	eventTypes.Category = slices.Compact(eventTypes.Category)

	return eventTypes, nil

}

func (l *RemoteProvider) UpdateEventStatus(token string, eventID core.Uuid, status string) error {

	if !l.supportsFeature(PersistEvents) {
		l.Log.Error(ErrInvalidCapability("PersistEvents", l.Name()))
		return ErrInvalidCapability("PersistEvents", l.Name())
	}

	l.Log.Info("attempting to update event status in remote provider for event ID: ", eventID)
	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s/api/events/%s/status", l.RemoteProviderURL, eventID.String()))
	l.Log.Debug("constructed event status url: ", remoteProviderURL.String())
	payload := map[string]interface{}{
		"status": status,
	}

	data, err := json.Marshal(payload)

	if err != nil {
		return ErrMarshal(err, "update event status")
	}
	cReq, _ := http.NewRequest(http.MethodPut, remoteProviderURL.String(), bytes.NewBuffer(data))
	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		return ErrUnreachableRemoteProvider(err)
	}

	if resp.StatusCode != http.StatusOK {
		l.Log.Error(ErrPost(fmt.Errorf("error updating event status with the remote provider"), "event status", resp.StatusCode))
		return withRemoteResponseMetadata(ErrPost(fmt.Errorf("error updating event status with the remote provider"), "event status", resp.StatusCode), resp)
	}

	l.Log.Info("Event status updated successfully in remote provider.")
	return nil
}

func (l *RemoteProvider) BulkUpdateEventStatus(token string, eventIDs []*core.Uuid, status string) error {

	if !l.supportsFeature(PersistEvents) {
		l.Log.Error(ErrInvalidCapability("PersistEvents", l.Name()))
		return ErrInvalidCapability("PersistEvents", l.Name())
	}

	l.Log.Info("attempting to bulk update event status in remote provider for event IDs: ", eventIDs)
	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s/api/events/status", l.RemoteProviderURL))
	payload := map[string]interface{}{
		"ids":    eventIDs,
		"status": status,
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return ErrMarshal(err, "bulk update event status")
	}
	bf := bytes.NewBuffer(data)
	cReq, _ := http.NewRequest(http.MethodPut, remoteProviderURL.String(), bf)
	cReq.Header.Set("Content-Type", "application/json")
	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		return ErrUnreachableRemoteProvider(err)
	}

	if resp.StatusCode != http.StatusOK {
		l.Log.Error(ErrPost(fmt.Errorf("error bulk updating event status with the remote provider"), "event status", resp.StatusCode))
		return withRemoteResponseMetadata(ErrPost(fmt.Errorf("error bulk updating event status with the remote provider"), "event status", resp.StatusCode), resp)
	}

	l.Log.Info("Bulk event status updated successfully in remote provider.")
	return nil
}

func (l *RemoteProvider) MarkAllEventsRead(ctx context.Context, token string, _ core.Uuid) error {
	providerProperties := l.GetProviderProperties()
	if !providerProperties.Capabilities.IsSupported(PersistEvents) {
		err := ErrInvalidCapability("PersistEvents", providerProperties.ProviderName)
		l.Log.Error(err)
		return err
	}

	remoteProviderURL, err := url.JoinPath(l.RemoteProviderURL, "api/events/mark-all-read")
	if err != nil {
		return ErrPost(err, "mark all events read", 0)
	}

	cReq, err := http.NewRequestWithContext(ctx, http.MethodPost, remoteProviderURL, nil)
	if err != nil {
		return ErrPost(err, "mark all events read", 0)
	}

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		return httputil.PreserveProviderResponseMetadata(ErrUnreachableRemoteProvider(err), err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		providerErr := ErrPost(
			errors.New("error marking all events as read with the remote provider"),
			"mark all events read",
			resp.StatusCode,
		)
		if resp.StatusCode == http.StatusTooManyRequests {
			providerErr = httputil.WithProviderRetryAfter(providerErr, resp.Header.Get("Retry-After"))
		}
		return providerErr
	}

	return nil
}

func (l *RemoteProvider) DeleteEvent(token string, eventID core.Uuid) error {
	if !l.supportsFeature(PersistEvents) {
		l.Log.Error(ErrInvalidCapability("PersistEvents", l.Name()))
		return ErrInvalidCapability("PersistEvents", l.Name())
	}

	l.Log.Info("attempting to delete event in remote provider for event ID: ", eventID)
	remoteProviderURL, err := url.Parse(fmt.Sprintf("%s/api/events/%s", l.RemoteProviderURL, eventID.String()))
	if err != nil {
		l.Log.Error(ErrPost(err, "event status", http.StatusInternalServerError))
		return ErrPost(err, "event status", http.StatusInternalServerError)
	}
	l.Log.Debug("constructed event deletion url: ", remoteProviderURL.String())
	cReq, err := http.NewRequest(http.MethodDelete, remoteProviderURL.String(), nil)
	if err != nil {
		l.Log.Error(ErrPost(err, "event status", http.StatusInternalServerError))
		return ErrPost(err, "event status", http.StatusInternalServerError)
	}
	resp, err := l.DoRequest(cReq, token)
	if resp != nil && resp.Body != nil {
		defer func() {
			_ = resp.Body.Close()
		}()
	}
	if err != nil {
		return ErrUnreachableRemoteProvider(err)
	}

	if resp.StatusCode != http.StatusOK {
		l.Log.Error(ErrPost(fmt.Errorf("error deleting event with the remote provider"), "event status", resp.StatusCode))
		return withRemoteResponseMetadata(ErrPost(fmt.Errorf("error deleting event status with the remote provider"), "event status", resp.StatusCode), resp)
	}

	l.Log.Info("Event deleted in remote provider.")
	return nil
}

func (l *RemoteProvider) BulkDeleteEvent(token string, eventIDs []*core.Uuid) error {
	if !l.supportsFeature(PersistEvents) {
		l.Log.Error(ErrInvalidCapability("PersistEvents", l.Name()))
		return ErrInvalidCapability("PersistEvents", l.Name())
	}

	l.Log.Info("attempting to bulk delete events in remote provider for event IDs: ", eventIDs)
	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s/api/events", l.RemoteProviderURL))
	payload := map[string]interface{}{
		"ids": eventIDs,
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return ErrMarshal(err, "bulk delete events")
	}
	bf := bytes.NewBuffer(data)
	cReq, _ := http.NewRequest(http.MethodDelete, remoteProviderURL.String(), bf)
	cReq.Header.Set("Content-Type", "application/json")
	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		return ErrUnreachableRemoteProvider(err)
	}

	if resp.StatusCode != http.StatusOK {
		l.Log.Error(ErrPost(fmt.Errorf("error bulk delete events with the remote provider"), "event status", resp.StatusCode))
		return withRemoteResponseMetadata(ErrPost(fmt.Errorf("error bulk deleting events with the remote provider"), "event status", resp.StatusCode), resp)
	}

	l.Log.Info("Bulk events deleted successfully in remote provider.")
	return nil
}

// PublishMetrics - publishes metrics to the provider backend asynchronously
func (l *RemoteProvider) PublishMetrics(tokenString string, result *MesheryResult) error {
	ep, hasCapability := l.endpointForFeature(PersistMetrics)
	if !hasCapability {
		l.Log.Error(ErrInvalidCapability("PersistMetrics", l.Name()))
		return ErrInvalidCapability("PersistMetrics", l.Name())
	}

	data, err := json.Marshal(result)
	if err != nil {
		return ErrMarshal(err, "meshery metrics for shipping")
	}

	l.Log.Debugf("Result: %s, size: %d", data, len(data))
	l.Log.Info("attempting to publish metrics to remote provider")
	bf := bytes.NewBuffer(data)

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	cReq, _ := http.NewRequest(http.MethodPut, remoteProviderURL.String(), bf)

	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return ErrUnreachableRemoteProvider(err)
		}
		l.Log.Error(ErrPost(err, "metrics", resp.StatusCode))
		return withRemoteResponseMetadata(ErrPost(err, "metrics", resp.StatusCode), resp)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			l.Log.Warn(fmt.Errorf("error closing response body: %w", err))
		}
	}()
	if resp.StatusCode == http.StatusOK {
		l.Log.Info("metrics published to remote provider")
		return nil
	}
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return withRemoteResponseMetadata(ErrDataRead(err, "metrics Data"), resp)
	}
	l.Log.Error(ErrPost(err, string(bdr), resp.StatusCode))
	return withRemoteResponseMetadata(ErrPost(err, string(bdr), resp.StatusCode), resp)
}

func (l *RemoteProvider) SaveMesheryPatternResource(token string, resource *PatternResource) (*PatternResource, error) {
	ep, hasCapability := l.endpointForFeature(PersistMesheryPatternResources)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistMesheryDesignResources", l.Name())
	}

	data, err := json.Marshal(resource)
	if err != nil {
		return nil, ErrMarshal(err, "meshery design resource")
	}

	l.Log.Info("attempting to save design resource to remote provider")
	bf := bytes.NewBuffer(data)

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	cReq, err := http.NewRequest(http.MethodPost, remoteProviderURL.String(), bf)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		err = withRemoteResponseMetadata(ErrPost(err, "design", cReq.Response.StatusCode), cReq.Response)
		l.Log.Error(err)
		return nil, err
	}

	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode == http.StatusOK {
		var pr PatternResource
		if err := json.NewDecoder(resp.Body).Decode(&pr); err != nil {
			return nil, ErrUnmarshal(err, "Design Resource")
		}

		// l.Log.Info("design sent to remote provider: %+v", pr)
		return &pr, nil
	}

	return nil, withRemoteResponseMetadata(ErrPost(err, fmt.Sprint(resp.Body), resp.StatusCode), resp)
}

func (l *RemoteProvider) GetMesheryPatternResource(token, resourceID string) (*PatternResource, error) {
	ep, hasCapability := l.endpointForFeature(PersistMesheryPatternResources)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistMesheryPatternResources", l.Name())
	}

	l.Log.Info("attempting to fetch design resource from cloud for id: ", resourceID)

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s/%s", l.RemoteProviderURL, ep, resourceID))
	l.Log.Debug("constructed design url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Design resource", resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode == http.StatusOK {
		var pr PatternResource
		if err := json.NewDecoder(resp.Body).Decode(&pr); err != nil {
			return nil, ErrUnmarshal(err, "Design resource")
		}

		l.Log.Info("Retrieved design from remote provider.")
		return &pr, nil
	}

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Design resource"), resp)
	}
	err = withRemoteResponseMetadata(ErrFetch(err, string(bdr), resp.StatusCode), resp)
	l.Log.Error(err)
	return nil, err
}

func (l *RemoteProvider) GetMesheryPatternResources(
	token,
	page,
	pageSize,
	search,
	order,
	name,
	namespace,
	typ,
	oamType string,
) (*PatternResourcePage, error) {
	ep, hasCapability := l.endpointForFeature(PersistMesheryPatternResources)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, fmt.Errorf("%s is not supported by provider: %s", PersistMesheryPatternResources, l.Name())
	}

	l.Log.Debug("Fetching designs resource from remote provider.")

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	q := remoteProviderURL.Query()
	if page != "" {
		q.Set("page", page)
	}
	if pageSize != "" {
		q.Set("pagesize", pageSize)
	}
	if search != "" {
		q.Set("search", search)
	}
	if order != "" {
		q.Set("order", order)
	}
	if name != "" {
		q.Set("name", name)
	}
	if namespace != "" {
		q.Set("namespace", namespace)
	}
	if typ != "" {
		q.Set("type", typ)
	}
	if oamType != "" {
		q.Set("oamType", oamType)
	}

	remoteProviderURL.RawQuery = q.Encode()
	l.Log.Debug("constructed design resource url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		err = withRemoteResponseMetadata(ErrFetch(err, "design Page Resource", resp.StatusCode), resp)
		l.Log.Error(err)
		return nil, err
	}

	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode == http.StatusOK {
		var pr PatternResourcePage
		if err := json.NewDecoder(resp.Body).Decode(&pr); err != nil {
			l.Log.Error(ErrDataRead(err, "response body"))
			return nil, ErrUnmarshal(err, "design Page Resource")
		}

		l.Log.Debug("Retrieved design from remote provider")
		return &pr, nil
	}

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "design Page Resource"), resp)
	}
	err = withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to fetch design: %s", bdr), string(bdr), resp.StatusCode), resp)
	l.Log.Error(err)
	return nil, err
}

func (l *RemoteProvider) DeleteMesheryPatternResource(token, resourceID string) error {
	ep, hasCapability := l.endpointForFeature(PersistMesheryPatternResources)
	if !hasCapability {
		return ErrInvalidCapability("PersistMesheryPatternResources", l.Name())
	}

	l.Log.Info("Fetching design from remote provider for ID: ", resourceID)

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s/%s", l.RemoteProviderURL, ep, resourceID))
	l.Log.Debug("constructed design url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodDelete, remoteProviderURL.String(), nil)

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		if resp == nil {
			return ErrUnreachableRemoteProvider(err)
		}
		return withRemoteResponseMetadata(ErrDelete(err, "design: "+resourceID, resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("Deleted design from remote provider.")
		return nil
	}
	err = withRemoteResponseMetadata(ErrDelete(fmt.Errorf("error while deleting design"), "design: "+resourceID, resp.StatusCode), resp)
	l.Log.Error(err)
	return err
}

func (l *RemoteProvider) SaveMesheryPatternSourceContent(tokenString string, patternID string, sourceContent []byte) error {
	ep, _ := l.endpointForFeature(PersistMesheryPatterns)

	l.Log.Debug("Pattern Content size ", len(sourceContent))
	bf := bytes.NewBuffer(sourceContent)

	uploadURL := fmt.Sprintf("%s%s%s/%s", l.RemoteProviderURL, ep, remoteUploadURL, patternID)
	remoteProviderURL, _ := url.Parse(uploadURL)

	cReq, _ := http.NewRequest(http.MethodPost, remoteProviderURL.String(), bf)

	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return ErrUnreachableRemoteProvider(err)
		}
		return withRemoteResponseMetadata(ErrPost(err, "Pattern Source Content", resp.StatusCode), resp)
	}

	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("pattern source uploaded to remote provider")
		return nil
	}

	return withRemoteResponseMetadata(ErrPost(fmt.Errorf("failed to upload pattern source to remote provider"), "", resp.StatusCode), resp)
}

// SaveMesheryPattern saves given pattern with the provider
// normalizeVisibility canonicalizes a supplied visibility value. Known
// values are matched case-insensitively and returned in their canonical
// lowercase form, so a client sending "Private" gets a private object
// rather than an unrecognized value the provider might treat as public.
// Unknown values are returned untouched: visibility is extensible by
// remote providers, and rejecting a value this build does not know would
// break providers that offer additional levels.
func normalizeVisibility(visibility string) string {
	switch strings.ToLower(strings.TrimSpace(visibility)) {
	case Private, Public, Published:
		return strings.ToLower(strings.TrimSpace(visibility))
	default:
		return visibility
	}
}

// resolveSaveVisibility decides the visibility a remote save sends when
// the caller may not have supplied one. An explicitly supplied value is
// always honored. An omitted value must never reach the remote provider
// as "": Meshery Cloud stores an empty visibility as readable by every
// organization member, so a design or filter created "private" by a
// client that does not send the field (the designer sends only id, name
// and design file) was effectively public. This mirrors the local
// persisters, which default an empty visibility to Private on insert and
// preserve the stored value on update:
//
//   - a new object (no ID) defaults to Private;
//   - an existing object keeps its stored visibility, fetched from the
//     provider, so re-saving a public design from a client that omits
//     the field does not silently un-share it (and re-saving a private
//     one does not silently publish it);
//   - if the stored value cannot be read (the object does not exist yet
//     under a client-minted ID, or the lookup fails), the save defaults
//     to Private rather than failing: private is the safe direction, and
//     blocking the save would risk losing the user's work over a
//     visibility lookup.
func (l *RemoteProvider) resolveSaveVisibility(tokenString, endpoint string, id *core.Uuid, supplied string) string {
	if strings.TrimSpace(supplied) != "" {
		return normalizeVisibility(supplied)
	}
	if id == nil || *id == uuid.Nil {
		return Private
	}
	existing, err := l.fetchExistingVisibility(tokenString, endpoint, id.String())
	if err != nil {
		l.Log.Warn(fmt.Errorf("could not read existing visibility for %s/%s, defaulting save to private: %v", endpoint, id.String(), err))
		return Private
	}
	if strings.TrimSpace(existing) == "" {
		// Stored before visibility was recorded (or as a blank value);
		// backfill the safe default on this save instead of
		// perpetuating an empty/unrecognized visibility.
		return Private
	}
	return normalizeVisibility(existing)
}

// fetchExistingVisibility reads the stored visibility of one design or
// filter from the remote provider. The single-object GET returns the
// object itself; an array wrapping it is also accepted so a provider
// answering with the list shape does not break saves.
func (l *RemoteProvider) fetchExistingVisibility(tokenString, endpoint, id string) (string, error) {
	remoteProviderURL, err := url.Parse(fmt.Sprintf("%s%s/%s", l.RemoteProviderURL, endpoint, id))
	if err != nil {
		return "", ErrDoRequest(err, http.MethodGet, endpoint+"/"+id)
	}
	// Bound the lookup so a provider that accepts the connection and
	// stalls cannot hang the save; on expiry the caller falls back to
	// Private. 30s matches the other bounded remote-provider requests
	// in this file (see connectionRequestContext). The deadline stays
	// active through the body read below.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cReq, err := http.NewRequestWithContext(ctx, http.MethodGet, remoteProviderURL.String(), nil)
	if err != nil {
		return "", ErrDoRequest(err, http.MethodGet, endpoint+"/"+id)
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return "", ErrUnreachableRemoteProvider(err)
		}
		return "", withRemoteResponseMetadata(ErrFetch(err, "existing visibility for "+id, resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", withRemoteResponseMetadata(ErrDataRead(err, "existing visibility for "+id), resp)
	}
	if resp.StatusCode != http.StatusOK {
		return "", withRemoteResponseMetadata(ErrFetch(fmt.Errorf("could not fetch existing object %s", id), "existing visibility", resp.StatusCode), resp)
	}
	var single struct {
		Visibility string `json:"visibility"`
	}
	if err := json.Unmarshal(bdr, &single); err == nil {
		return single.Visibility, nil
	}
	var list []struct {
		Visibility string `json:"visibility"`
	}
	if err := json.Unmarshal(bdr, &list); err != nil {
		return "", ErrUnmarshal(err, "existing visibility for "+id)
	}
	if len(list) == 0 {
		return "", ErrResultNotFound(fmt.Errorf("existing object %s not found", id))
	}
	return list[0].Visibility, nil
}

func (l *RemoteProvider) SaveMesheryPattern(tokenString string, pattern *MesheryPattern) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistMesheryPatterns)
	if !hasCapability {
		return nil, fmt.Errorf("%s is not supported by provider: %s", PersistMesheryPatterns, l.Name())
	}
	if pattern == nil {
		return nil, fmt.Errorf("cannot save a nil design")
	}
	pattern.Visibility = l.resolveSaveVisibility(tokenString, ep, pattern.ID, pattern.Visibility)

	// Wrapper key is `patternData` (camelCase) to match the canonical
	// schema contract published in meshery/schemas and consumed by
	// meshery-cloud's MesheryPatternRequestBody, whose `PatternData`
	// field carries the tag `json:"patternData,omitempty"` (see
	// meshery-cloud commit 5d6f13e1b12, server/handlers/meshery_patterns.go:144).
	// PR #18855 regressed this to `pattern_data`, which encoding/json
	// does NOT match against a `patternData` tag (case-insensitive tag
	// fallback does not bridge the underscore) — so remote-provider
	// pattern creation silently dropped the payload until this revert.
	data, err := json.Marshal(map[string]interface{}{
		"patternData": pattern,
		"save":        true,
	})

	if err != nil {
		err = ErrMarshal(err, "meshery metrics for shipping")
		return nil, err
	}

	l.Log.Debug(fmt.Sprintf("design: %s, size: %d", pattern.Name, len(data)))
	l.Log.Info("attempting to save design to remote provider")
	bf := bytes.NewBuffer(data)

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	cReq, err := http.NewRequest(http.MethodPost, remoteProviderURL.String(), bf)

	if err != nil {
		err = ErrDoRequest(err, http.MethodPost, remoteProviderURL.String())
		l.Log.Error(err)
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		err = ErrDoRequest(err, http.MethodPost, remoteProviderURL.String())
		l.Log.Error(err)
		return nil, err
	}

	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info(fmt.Sprintf("design %s sent to remote provider", pattern.Name))
		return bdr, nil
	}

	switch resp.StatusCode {
	case http.StatusRequestEntityTooLarge:
		err = withRemoteResponseMetadata(ErrPost(fmt.Errorf("failed to send design %s to remote provider %s: Design file is too large to upload. Reduce the file size and try again", pattern.Name, l.Name()), "", resp.StatusCode), resp)
		return bdr, err
	case http.StatusUnauthorized:
		err = withRemoteResponseMetadata(ErrPost(fmt.Errorf("failed to send design %s to remote provider %s: Unauthorized access. Check your permissions", pattern.Name, l.Name()), "", resp.StatusCode), resp)
		return bdr, err
	case http.StatusBadRequest:
		err = withRemoteResponseMetadata(ErrPost(fmt.Errorf("failed to send design %s to remote provider %s: Bad request. The design might be corrupt", pattern.Name, l.Name()), "", resp.StatusCode), resp)
		return bdr, err
	default:
		err = withRemoteResponseMetadata(ErrPost(fmt.Errorf("failed to send design %s to remote provider %s. Check if the design is valid or undo recent changes", pattern.Name, l.Name()), "", resp.StatusCode), resp)
		return bdr, err
	}
}

// GetMesheryPatterns gives the patterns stored with the provider
func (l *RemoteProvider) GetMesheryPatterns(tokenString string, page, pageSize, search, order, updatedAfter string, visibility []string, includeMetrics string, populate []string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistMesheryPatterns)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return []byte{}, fmt.Errorf("%s is not supported by provider: %s", PersistMesheryPatterns, l.Name())
	}

	l.Log.Info("attempting to fetch designs from cloud")

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	q := remoteProviderURL.Query()
	if page != "" {
		q.Set("page", page)
	}
	if pageSize != "" {
		q.Set("pagesize", pageSize)
	}
	if search != "" {
		q.Set("search", search)
	}
	if order != "" {
		q.Set("order", order)
	}
	if updatedAfter != "" {
		q.Set("updated_after", updatedAfter)
	}

	q.Set("metrics", includeMetrics)

	if len(visibility) > 0 {
		for _, v := range visibility {
			l.Log.Debug("visibility: ", v)
			q.Add("visibility", v)
		}
	}
	if len(populate) > 0 {
		for _, p := range populate {
			q.Add("populate", p)
		}
	}
	remoteProviderURL.RawQuery = q.Encode()
	l.Log.Debug("constructed design url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		err = withRemoteResponseMetadata(ErrFetch(err, "designs", resp.StatusCode), resp)
		l.Log.Error(err)
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("designs retrieved from remote provider")
		return bdr, nil
	}
	err = withRemoteResponseMetadata(ErrFetch(fmt.Errorf("unable to fetch designs"), "designs", resp.StatusCode), resp)
	l.Log.Error(err)
	return nil, err
}

// GetCatalogMesheryPatterns gives the catalog patterns stored with the provider
func (l *RemoteProvider) GetCatalogMesheryPatterns(tokenString string, page, pageSize, search, order, includeMetrics string, populate, class, technology, patternType, orgID, workspaceID, userid []string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(MesheryPatternsCatalog)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return []byte{}, ErrInvalidCapability("MesheryPatternsCatalog", l.Name())
	}

	l.Log.Info("attempting to fetch catalog designs from cloud")

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	q := remoteProviderURL.Query()
	q.Set("metrics", includeMetrics)
	if page != "" {
		q.Set("page", page)
	}
	if pageSize != "" {
		q.Set("pagesize", pageSize)
	}
	if search != "" {
		q.Set("search", search)
	}
	if order != "" {
		q.Set("order", order)
	}
	if len(class) > 0 {
		for _, c := range class {
			q.Add("class", c)
		}
	}

	if len(technology) > 0 {
		for _, t := range technology {
			q.Add("technology", t)
		}
	}

	if len(patternType) > 0 {
		for _, pt := range patternType {
			q.Add("type", pt)
		}
	}

	if len(orgID) > 0 {
		for _, org := range orgID {
			q.Add("orgId", org)
		}
	}

	if len(userid) > 0 {
		for _, user := range userid {
			q.Add("userid", user)
		}
	}

	if len(workspaceID) > 0 {
		for _, workspace := range workspaceID {
			q.Add("workspaceid", workspace)
		}
	}

	if len(populate) > 0 {
		for _, p := range populate {
			q.Add("populate", p)
		}
	}

	remoteProviderURL.RawQuery = q.Encode()
	l.Log.Debug("constructed catalog design url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "design Page - Catalog", resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "design Page - Catalog"), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("catalog design retrieved from remote provider")
		return bdr, nil
	}
	err = withRemoteResponseMetadata(ErrFetch(fmt.Errorf("error while fetching catalog design: %s", bdr), "design page - Catalog", resp.StatusCode), resp)
	l.Log.Error(err)
	return nil, err
}

// GetMesheryPattern gets pattern for the given patternID
func (l *RemoteProvider) GetMesheryPattern(req *http.Request, patternID string, includeMetrics string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistMesheryPatterns)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistMesheryPatterns", l.Name())
	}

	l.Log.Info("attempting to fetch design from cloud for id: ", patternID)

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s/%s", l.RemoteProviderURL, ep, patternID))
	q := remoteProviderURL.Query()
	q.Set("metrics", includeMetrics)
	remoteProviderURL.RawQuery = q.Encode()

	l.Log.Debug("constructed design url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	tokenString, err := l.GetToken(req)
	if err != nil {
		err = ErrFetch(err, "design:", http.StatusUnauthorized)
		l.Log.Error(err)
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			// Keep the status and Retry-After DoRequest kept, such as a
			// failed token refresh's 429.
			return nil, httputil.PreserveProviderResponseMetadata(ErrUnreachableRemoteProvider(err), err)
		}
		err = withRemoteResponseMetadata(ErrFetch(err, "design:"+patternID, resp.StatusCode), resp)
		l.Log.Error(err)
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)

	if err != nil {
		l.Log.Error(ErrDataRead(err, "response body"))
		return bdr, withRemoteResponseMetadata(ErrDataRead(err, "design:"+patternID), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("design retrieved from remote provider")
		return bdr, nil
	}

	// Keep the backend's status on the error, so a design it reports missing
	// is answered 404, as the local provider answers it. A 429 also keeps the
	// backend's Retry-After, so the handler forwards its delay, not the default.
	withProviderMetadata := func(e error) error {
		e = httputil.WithProviderStatus(e, resp.StatusCode)
		if resp.StatusCode == http.StatusTooManyRequests {
			e = httputil.WithProviderRetryAfter(e, resp.Header.Get("Retry-After"))
		}
		return e
	}
	if string(bdr) != "null" && string(bdr) != "" {
		return bdr, withProviderMetadata(errors.New(string(bdr)))
	}

	err = withProviderMetadata(fmt.Errorf("failed to get the design with id %s: %s", patternID, bdr))
	l.Log.Error(err)
	return bdr, err
}

// DeleteMesheryPattern deletes a meshery pattern with the given id
func (l *RemoteProvider) DeleteMesheryPattern(req *http.Request, patternID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistMesheryPatterns)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, fmt.Errorf("%s is not supported by provider: %s", PersistMesheryPatterns, l.Name())
	}

	l.Log.Info("attempting to fetch design from cloud for id: ", patternID)

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s/%s", l.RemoteProviderURL, ep, patternID))
	l.Log.Debug("constructed design url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodDelete, remoteProviderURL.String(), nil)

	tokenString, err := l.GetToken(req)
	if err != nil {
		err = ErrDelete(err, "design:", http.StatusUnauthorized)
		l.Log.Error(err)
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		err = withRemoteResponseMetadata(ErrDelete(err, "design:"+patternID, resp.StatusCode), resp)
		l.Log.Error(err)
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("design retrieved from remote provider")
		return bdr, nil
	}
	err = withRemoteResponseMetadata(ErrDelete(fmt.Errorf("could not retrieve design from remote provider"), string(bdr), resp.StatusCode), resp)
	l.Log.Error(err)
	return nil, err
}

// CloneMesheryPattern clones a meshery pattern with the given id
func (l *RemoteProvider) CloneMesheryPattern(req *http.Request, patternID string, clonePatternRequest *MesheryClonePatternRequestBody) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(CloneMesheryPatterns)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, fmt.Errorf("%s is not supported by provider: %s", CloneMesheryPatterns, l.Name())
	}

	l.Log.Info("attempting to clone design from cloud for id: ", patternID)

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s/%s", l.RemoteProviderURL, ep, patternID))
	l.Log.Debug("constructed design url: ", remoteProviderURL.String())

	data, err := json.Marshal(clonePatternRequest)
	if err != nil {
		err = ErrMarshal(err, "design request to clone")
		l.Log.Error(err)
		return nil, err
	}

	bf := bytes.NewBuffer(data)

	cReq, _ := http.NewRequest(http.MethodPost, remoteProviderURL.String(), bf)

	tokenString, err := l.GetToken(req)
	if err != nil {
		err = ErrClone(err, "design")
		l.Log.Error(err)
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			// DoRequest answers every error with a nil response, so this is
			// the path a failed token refresh takes: keep its metadata.
			return nil, httputil.PreserveProviderResponseMetadata(ErrUnreachableRemoteProvider(err), err)
		}
		err = withRemoteResponseMetadata(ErrClone(err, "design"), resp)
		l.Log.Error(err)
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		// A truncated error body still has the backend's status and delay.
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("design cloned from remote provider")
		return bdr, nil
	}
	err = withRemoteResponseMetadata(ErrClone(fmt.Errorf("error while cloning design file with id %s: %s", patternID, bdr), "design"), resp)
	l.Log.Error(err)
	return nil, err
}

// PublishCatalogPattern publishes a meshery pattern with the given id to catalog
func (l *RemoteProvider) PublishCatalogPattern(req *http.Request, publishPatternRequest *MesheryCatalogPatternRequestBody) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(MesheryPatternsCatalog)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, fmt.Errorf("%s is not supported by provider: %s", MesheryPatternsCatalog, l.Name())
	}

	l.Log.Info("attempting to publish design with id: ", publishPatternRequest.ID)

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s", l.RemoteProviderURL, ep))
	l.Log.Debug("constructed design url: ", remoteProviderURL.String())

	data, err := json.Marshal(publishPatternRequest)
	if err != nil {
		return nil, ErrMarshal(err, "design request to publish to catalog")
	}
	bf := bytes.NewBuffer(data)

	cReq, _ := http.NewRequest(http.MethodPost, remoteProviderURL.String(), bf)

	tokenString, err := l.GetToken(req)
	if err != nil {
		err = ErrPublish(err, "design")
		l.Log.Error(err)
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, httputil.PreserveProviderResponseMetadata(ErrUnreachableRemoteProvider(err), err)
		}
		err = ErrPublish(err, "design")
		l.Log.Error(err)
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("design published to catalog")
		return bdr, nil
	}
	err = withRemoteResponseMetadata(ErrPublish(fmt.Errorf("error while publishing design file to catalog with id %s: %s", publishPatternRequest.ID, bdr), "design"), resp)
	l.Log.Error(err)
	return nil, err
}

// UnPublishCatalogPattern unpublishes a meshery pattern with the given id to catalog
func (l *RemoteProvider) UnPublishCatalogPattern(req *http.Request, publishPatternRequest *MesheryCatalogPatternRequestBody) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(MesheryPatternsCatalog)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, fmt.Errorf("%s is not supported by provider: %s", MesheryPatternsCatalog, l.Name())
	}

	l.Log.Info("attempting to unpubish design with id: ", publishPatternRequest.ID)

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s", l.RemoteProviderURL, ep))
	l.Log.Debug("constructed design url: ", remoteProviderURL.String())

	data, err := json.Marshal(publishPatternRequest)
	if err != nil {
		return nil, ErrMarshal(err, "design request to unpublish from catalog")
	}
	bf := bytes.NewBuffer(data)

	cReq, _ := http.NewRequest(http.MethodDelete, remoteProviderURL.String(), bf)

	tokenString, err := l.GetToken(req)
	if err != nil {
		err = ErrPublish(err, "design")
		l.Log.Error(err)
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, httputil.PreserveProviderResponseMetadata(ErrUnreachableRemoteProvider(err), err)
		}
		err = ErrPublish(err, "design")
		l.Log.Error(err)
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("design unpublished from catalog")
		return bdr, nil
	}
	err = withRemoteResponseMetadata(ErrPublish(fmt.Errorf("error while unpublishing design file from catalog with id %s: %s", publishPatternRequest.ID, bdr), "design"), resp)
	l.Log.Error(err)
	return nil, err
}

// DeleteMesheryPatterns deletes meshery patterns with the given ids and names
func (l *RemoteProvider) DeleteMesheryPatterns(req *http.Request, patterns MesheryPatternDeleteRequestBody) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistMesheryPatterns)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, fmt.Errorf("%s is not supported by provider: %s", PersistMesheryPatterns, l.Name())
	}

	var reqBodyBuffer bytes.Buffer
	if err := json.NewEncoder(&reqBodyBuffer).Encode(patterns); err != nil {
		err = ErrEncoding(err, "pattern delete request")
		l.Log.Error(err)
	}

	// Create remote provider-url
	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s", l.RemoteProviderURL, ep))
	l.Log.Debug("constructed design url: ", remoteProviderURL.String())

	cReq, _ := http.NewRequest(http.MethodDelete, remoteProviderURL.String(), &reqBodyBuffer)

	tokenString, err := l.GetToken(req)
	if err != nil {
		err = ErrFetch(err, "designs", http.StatusUnauthorized)
		l.Log.Error(err)
		return nil, err
	}

	// make request
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		err = ErrDoRequest(err, http.MethodDelete, remoteProviderURL.String())
		l.Log.Error(err)
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("design retrieved from remote provider")
		return bdr, nil
	}
	err = withRemoteResponseMetadata(ErrFetch(fmt.Errorf("could not retrieve design from remote provider"), string(bdr), resp.StatusCode), resp)
	l.Log.Error(err)
	return nil, err
}

func (l *RemoteProvider) RemotePatternFile(req *http.Request, resourceURL, path string, save bool) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistMesheryPatterns)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistMesheryPatterns", l.Name())
	}

	data, err := json.Marshal(map[string]interface{}{
		"url":  resourceURL,
		"save": save,
		"path": path,
	})

	if err != nil {
		err = ErrMarshal(err, "meshery metrics for shipping")
		return nil, ErrMarshal(err, "meshery metrics for shipping")
	}

	l.Log.Debug(fmt.Sprintf("design: %s, size: %d", data, len(data)))
	l.Log.Info("attempting to save design to remote provider")
	bf := bytes.NewBuffer(data)

	remoteProviderURL, err := url.Parse(l.RemoteProviderURL + ep)
	if err != nil {
		return nil, ErrUrlParse(err)
	}
	cReq, err := http.NewRequest(http.MethodPost, remoteProviderURL.String(), bf)
	if err != nil {
		return nil, ErrDoRequest(err, http.MethodPost, remoteProviderURL.String())
	}

	tokenString, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		err = withRemoteResponseMetadata(ErrPost(err, "design File", resp.StatusCode), resp)
		l.Log.Error(err)
		return nil, err
	}

	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "design File"), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("design sent to remote provider: ", string(bdr))
		return bdr, nil
	}

	return bdr, withRemoteResponseMetadata(ErrPost(fmt.Errorf("could not send design to remote provider: %s", string(bdr)), string(bdr), resp.StatusCode), resp)
}

// SaveMesheryFilter saves given filter with the provider
func (l *RemoteProvider) SaveMesheryFilter(tokenString string, filter *MesheryFilter) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistMesheryFilters)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistMesheryFilters", l.Name())
	}
	if filter == nil {
		return nil, fmt.Errorf("cannot save a nil filter")
	}
	filter.Visibility = l.resolveSaveVisibility(tokenString, ep, filter.ID, filter.Visibility)

	data, err := json.Marshal(map[string]interface{}{
		"filterData": filter,
		"save":       true,
	})

	if err != nil {
		return nil, ErrMarshal(err, "Meshery Filters")
	}

	l.Log.Debug("size of filter: ", len(data))
	l.Log.Info("attempting to save filter to remote provider")
	bf := bytes.NewBuffer(data)

	remoteProviderURL, err := url.Parse(l.RemoteProviderURL + ep)
	if err != nil {
		return nil, ErrUrlParse(err)
	}
	cReq, err := http.NewRequest(http.MethodPost, remoteProviderURL.String(), bf)
	if err != nil {
		return nil, ErrDoRequest(err, http.MethodPost, remoteProviderURL.String())
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		err = withRemoteResponseMetadata(ErrPost(err, "Filters", resp.StatusCode), resp)
		l.Log.Error(err)
		return nil, err
	}

	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Filters"), resp)
	}

	if resp.StatusCode == http.StatusOK {
		// l.Log.Info("filter sent to remote provider: %s", string(bdr)) stop logging filter data
		return bdr, nil
	}

	return bdr, withRemoteResponseMetadata(ErrPost(fmt.Errorf("could not send filter to remote provider: %s", string(bdr)), string(bdr), resp.StatusCode), resp)
}

// GetMesheryFilters gives the filters stored with the provider
func (l *RemoteProvider) GetMesheryFilters(tokenString string, page, pageSize, search, order string, visibility []string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistMesheryFilters)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return []byte{}, ErrInvalidCapability("PersistMesheryFilters", l.Name())
	}

	l.Log.Info("attempting to fetch filters from cloud")

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	q := remoteProviderURL.Query()
	if page != "" {
		q.Set("page", page)
	}
	if pageSize != "" {
		q.Set("pagesize", pageSize)
	}
	if search != "" {
		q.Set("search", search)
	}
	if order != "" {
		q.Set("order", order)
	}

	if len(visibility) > 0 {
		for _, v := range visibility {
			q.Add("visibility", v)
		}
	}

	remoteProviderURL.RawQuery = q.Encode()
	l.Log.Debug("constructed filters url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Filter Page", resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Filter Page"), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("filters retrieved from remote provider")
		return bdr, nil
	}
	err = withRemoteResponseMetadata(ErrFetch(fmt.Errorf("error while fetching filters: %s", bdr), "Filters page", resp.StatusCode), resp)
	l.Log.Error(err)
	return nil, err
}

// GetCatalogMesheryFilters gives the catalog filters stored with the provider
func (l *RemoteProvider) GetCatalogMesheryFilters(tokenString string, page, pageSize, search, order string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(MesheryFiltersCatalog)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return []byte{}, ErrInvalidCapability("MesheryFiltersCatalog", l.Name())
	}

	l.Log.Info("attempting to fetch catalog filters from cloud")

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	q := remoteProviderURL.Query()
	if page != "" {
		q.Set("page", page)
	}
	if pageSize != "" {
		q.Set("pagesize", pageSize)
	}
	if search != "" {
		q.Set("search", search)
	}
	if order != "" {
		q.Set("order", order)
	}
	remoteProviderURL.RawQuery = q.Encode()
	l.Log.Debug("constructed catalog filters url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Filter Page - Catalog", resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Filter Page - Catalog"), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("catalog filters retrieved from remote provider")
		return bdr, nil
	}
	err = withRemoteResponseMetadata(ErrFetch(fmt.Errorf("error while fetching catalog filters: %s", bdr), "Filters page - Catalog", resp.StatusCode), resp)
	l.Log.Error(err)
	return nil, err
}

// GetMesheryFilterFile gets filter for the given filterID without the metadata
func (l *RemoteProvider) GetMesheryFilterFile(req *http.Request, filterID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistMesheryFilters)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistMesheryFilters", l.Name())
	}

	l.Log.Info("attempting to fetch filter from cloud for id: ", filterID)

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s/download/%s", l.RemoteProviderURL, ep, filterID))
	l.Log.Debug("constructed filter url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	tokenString, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		err = withRemoteResponseMetadata(ErrFetch(err, "Filter File: "+filterID, resp.StatusCode), resp)
		l.Log.Error(err)
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Filter File: "+filterID), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("filter retrieved from remote provider")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("could not retrieve filter from remote provider"), string(bdr), resp.StatusCode), resp)
}

// GetMesheryFilter gets filter for the given filterID
func (l *RemoteProvider) GetMesheryFilter(req *http.Request, filterID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistMesheryFilters)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistMesheryFilters", l.Name())
	}

	l.Log.Info("attempting to fetch filter from cloud for id: ", filterID)

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s/%s", l.RemoteProviderURL, ep, filterID))
	l.Log.Debug("constructed filter url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	tokenString, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Filter:"+filterID, resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Filter:"+filterID), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("filter retrieved from remote provider")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("could not retrieve filter from remote provider"), string(bdr), resp.StatusCode), resp)
}

// DeleteMesheryFilter deletes a meshery filter with the given id
func (l *RemoteProvider) DeleteMesheryFilter(req *http.Request, filterID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistMesheryFilters)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistMesheryFilters", l.Name())
	}

	l.Log.Info("attempting to fetch filter from cloud for id: ", filterID)

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s/%s", l.RemoteProviderURL, ep, filterID))
	l.Log.Debug("constructed filter url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodDelete, remoteProviderURL.String(), nil)

	tokenString, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		err = withRemoteResponseMetadata(ErrDelete(err, "Filter: "+filterID, resp.StatusCode), resp)
		l.Log.Error(err)
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Filter: "+filterID), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("filter retrieved from remote provider")
		return bdr, nil
	}
	err = withRemoteResponseMetadata(ErrDelete(fmt.Errorf("error while fetching filter: %s", bdr), string(bdr), resp.StatusCode), resp)
	l.Log.Error(err)
	return nil, err
}

// CloneMesheryFilter clones a meshery filter with the given id
func (l *RemoteProvider) CloneMesheryFilter(req *http.Request, filterID string, cloneFilterRequest *MesheryCloneFilterRequestBody) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(CloneMesheryFilters)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, fmt.Errorf("%s is not supported by provider: %s", CloneMesheryFilters, l.Name())
	}

	l.Log.Info("attempting to clone filter from cloud for id: ", filterID)

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s/%s", l.RemoteProviderURL, ep, filterID))
	l.Log.Debug("constructed filter url: ", remoteProviderURL.String())
	data, err := json.Marshal(cloneFilterRequest)
	if err != nil {
		err = ErrMarshal(err, "filter request to clone")
		l.Log.Error(err)
		return nil, err
	}

	bf := bytes.NewBuffer(data)

	cReq, _ := http.NewRequest(http.MethodPost, remoteProviderURL.String(), bf)

	tokenString, err := l.GetToken(req)
	if err != nil {
		err = ErrClone(err, "filter")
		l.Log.Error(err)
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, httputil.PreserveProviderResponseMetadata(ErrUnreachableRemoteProvider(err), err)
		}
		err = httputil.WithProviderStatus(ErrClone(err, "filter"), resp.StatusCode)
		l.Log.Error(err)
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("filter cloned from remote provider")
		return bdr, nil
	}
	err = withRemoteResponseMetadata(ErrClone(fmt.Errorf("error while cloning filter with id %s: %s", filterID, bdr), "filter"), resp)
	l.Log.Error(err)
	return nil, err
}

// PublishCatalogFilter publishes a meshery filter with the given id to catalog
func (l *RemoteProvider) PublishCatalogFilter(req *http.Request, publishFilterRequest *MesheryCatalogFilterRequestBody) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(MesheryFiltersCatalog)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, fmt.Errorf("%s is not supported by provider: %s", MesheryFiltersCatalog, l.Name())
	}

	l.Log.Info("attempting to publish filter with id: ", publishFilterRequest.ID)

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s", l.RemoteProviderURL, ep))
	l.Log.Debug("constructed filter url: ", remoteProviderURL.String())

	data, err := json.Marshal(publishFilterRequest)
	if err != nil {
		return nil, ErrMarshal(err, "filter request to publish to catalog")
	}
	bf := bytes.NewBuffer(data)

	cReq, _ := http.NewRequest(http.MethodPost, remoteProviderURL.String(), bf)

	tokenString, err := l.GetToken(req)
	if err != nil {
		err = ErrPublish(err, "filter")
		l.Log.Error(err)
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, httputil.PreserveProviderResponseMetadata(ErrUnreachableRemoteProvider(err), err)
		}
		err = ErrPublish(err, "filter")
		l.Log.Error(err)
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("filter published to catalog")
		return bdr, nil
	}
	err = withRemoteResponseMetadata(ErrPublish(fmt.Errorf("error while publishing filter file to catalog with id %s: %s", publishFilterRequest.ID, bdr), "filter"), resp)
	l.Log.Error(err)
	return nil, err
}

// UnPublishCatalogFilter unpublishes a meshery filter with the given id from catalog
func (l *RemoteProvider) UnPublishCatalogFilter(req *http.Request, publishFilterRequest *MesheryCatalogFilterRequestBody) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(MesheryFiltersCatalog)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, fmt.Errorf("%s is not supported by provider: %s", MesheryFiltersCatalog, l.Name())
	}

	l.Log.Info("attempting to unpubish filter with id: ", publishFilterRequest.ID)

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s", l.RemoteProviderURL, ep))
	l.Log.Debug("constructed filter url: ", remoteProviderURL.String())

	data, err := json.Marshal(publishFilterRequest)
	if err != nil {
		return nil, ErrMarshal(err, "filter request to unpublish from catalog")
	}
	bf := bytes.NewBuffer(data)

	cReq, _ := http.NewRequest(http.MethodDelete, remoteProviderURL.String(), bf)

	tokenString, err := l.GetToken(req)
	if err != nil {
		err = ErrUnpPublish(err, "filter")
		l.Log.Error(err)
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, httputil.PreserveProviderResponseMetadata(ErrUnreachableRemoteProvider(err), err)
		}
		err = ErrUnpPublish(err, "filter")
		l.Log.Error(err)
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("filter unpublished from catalog")
		return bdr, nil
	}
	err = withRemoteResponseMetadata(ErrUnpPublish(fmt.Errorf("error while unpublishing filter file from catalog with id %s: %s", publishFilterRequest.ID, bdr), "filter"), resp)
	l.Log.Error(err)
	return nil, err
}

func (l *RemoteProvider) RemoteFilterFile(req *http.Request, resourceURL, path string, save bool, resource string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistMesheryFilters)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistMesheryFilters", l.Name())
	}

	data, err := json.Marshal(map[string]interface{}{
		"url":  resourceURL,
		"save": save,
		"path": path,
		"filterData": MesheryFilter{
			FilterResource: resource,
		},
	})

	if err != nil {
		err = ErrMarshal(err, "meshery metrics for shipping")
		return nil, err
	}

	l.Log.Debug(fmt.Sprintf("Filter: %s, size: %d", data, len(data)))
	l.Log.Info("attempting to save filter to remote provider")
	bf := bytes.NewBuffer(data)

	remoteProviderURL, err := url.Parse(l.RemoteProviderURL + ep)
	if err != nil {
		return nil, ErrUrlParse(err)
	}
	cReq, err := http.NewRequest(http.MethodPost, remoteProviderURL.String(), bf)
	if err != nil {
		return nil, ErrDoRequest(err, http.MethodPost, remoteProviderURL.String())
	}

	tokenString, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrPost(err, "Filter File", resp.StatusCode), resp)
	}

	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Filter file"), resp)
	}

	if resp.StatusCode == http.StatusOK {
		// l.Log.Info("filter sent to remote provider: %s", string(bdr)) stop logging filter data
		return bdr, nil
	}

	return bdr, withRemoteResponseMetadata(ErrPost(fmt.Errorf("could not send filter to remote provider: %s", string(bdr)), string(bdr), resp.StatusCode), resp)
}

// GetApplicationSourceContent returns application source-content from provider
func (l *RemoteProvider) GetApplicationSourceContent(req *http.Request, applicationID string) ([]byte, error) {
	ep, _ := l.endpointForFeature(PersistMesheryApplications)
	downloadURL := fmt.Sprintf("%s%s%s/%s", l.RemoteProviderURL, ep, remoteDownloadURL, applicationID)
	remoteProviderURL, _ := url.Parse(downloadURL)
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	l.Log.Info("attempting to fetch application source content from cloud for id: ", applicationID)

	tokenString, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		err = withRemoteResponseMetadata(ErrFetch(err, "Application source content", resp.StatusCode), resp)
		l.Log.Error((err))
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		l.Log.Error(ErrDataRead(err, "response body"))
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Application"), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("applications retrieved from remote provider")
		return bdr, nil
	}
	err = withRemoteResponseMetadata(ErrFetch(fmt.Errorf("error while fetching applications: %s", bdr), string(bdr), resp.StatusCode), resp)
	l.Log.Error(err)
	return nil, err
}

// GetDesignSourceContent returns design source-content from provider
func (l *RemoteProvider) GetDesignSourceContent(token, designID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistMesheryPatterns)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistMesheryPatterns", l.Name())
	}

	downloadURL := fmt.Sprintf("%s%s%s/%s", l.RemoteProviderURL, ep, remoteDownloadURL, designID)
	remoteProviderURL, _ := url.Parse(downloadURL)
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	l.Log.Info("attempting to fetch design source content from cloud for id: ", designID)

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		err = withRemoteResponseMetadata(ErrFetch(err, "Design source content", resp.StatusCode), resp)
		l.Log.Error(err)
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		l.Log.Error(ErrDataRead(err, "response body"))
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Pattern"), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("design source content retrieved from remote provider")
		return bdr, nil
	}
	err = withRemoteResponseMetadata(ErrFetch(fmt.Errorf("error while fetching designs: %s", bdr), string(bdr), resp.StatusCode), resp)
	l.Log.Error(err)

	return nil, err
}

// GetMesheryApplications gives the applications stored with the provider
func (l *RemoteProvider) GetMesheryApplications(tokenString string, page, pageSize, search, order string, updaterAfter string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistMesheryApplications)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return []byte{}, ErrInvalidCapability("PersistMesheryApplications", l.Name())
	}

	l.Log.Info("attempting to fetch applications from cloud")

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	q := remoteProviderURL.Query()
	if page != "" {
		q.Set("page", page)
	}
	if pageSize != "" {
		q.Set("pagesize", pageSize)
	}
	if search != "" {
		q.Set("search", search)
	}
	if order != "" {
		q.Set("order", order)
	}
	if updaterAfter != "" {
		q.Set("updated_after", updaterAfter)
	}
	remoteProviderURL.RawQuery = q.Encode()
	l.Log.Debug("constructed applications url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		err = withRemoteResponseMetadata(ErrFetch(err, "Application", resp.StatusCode), resp)
		l.Log.Error(err)
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		l.Log.Error(ErrDataRead(err, "response body"))
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Application"), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("applications retrieved from remote provider")
		return bdr, nil
	}
	err = withRemoteResponseMetadata(ErrFetch(fmt.Errorf("error while fetching applications: %s", bdr), string(bdr), resp.StatusCode), resp)
	l.Log.Error(err)
	return nil, err
}

// GetMesheryApplication gets application for the given applicationID
func (l *RemoteProvider) GetMesheryApplication(req *http.Request, applicationID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistMesheryApplications)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistMesheryApplications", l.Name())
	}

	l.Log.Info("attempting to fetch application from cloud for id: ", applicationID)
	urls := fmt.Sprintf("%s%s/%s", l.RemoteProviderURL, ep, applicationID)
	remoteProviderURL, _ := url.Parse(urls)
	l.Log.Debug("constructed application url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	tokenString, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Application: "+applicationID, resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Application: "+applicationID), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("application retrieved from remote provider")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to retrieve application from remote provider"), string(bdr), resp.StatusCode), resp)
}

// DeleteMesheryApplication deletes a meshery application with the given id
func (l *RemoteProvider) DeleteMesheryApplication(req *http.Request, applicationID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistMesheryApplications)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistMesheryApplications", l.Name())
	}

	l.Log.Info("attempting to fetch application from cloud for id: ", applicationID)

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s/%s", l.RemoteProviderURL, ep, applicationID))
	l.Log.Debug("constructed application url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodDelete, remoteProviderURL.String(), nil)

	tokenString, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrDelete(err, "Application :"+applicationID, resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Application :"+applicationID), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("application retrieved from remote provider")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrDelete(fmt.Errorf("could not retrieve application from remote provider"), "Application :"+applicationID, resp.StatusCode), resp)
}

func (l *RemoteProvider) ShareDesign(req *http.Request) (int, error) {
	ep, hasCapability := l.endpointForFeature(ShareDesigns)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return http.StatusForbidden, ErrInvalidCapability("ShareDesigns", l.Name())
	}

	defer func() {
		_ = req.Body.Close()
	}()

	rawURL := fmt.Sprintf("%s%s", l.RemoteProviderURL, ep)
	remoteProviderURL, err := parseAbsoluteHTTPURL(rawURL)
	if err != nil {
		return http.StatusInternalServerError, ErrUrlParse(err)
	}

	bd, err := io.ReadAll(
		io.LimitReader(req.Body, maxShareRequestBodySize+1),
	)
	if err != nil {
		return http.StatusBadRequest, ErrDataRead(err, "Share Design Request Body")
	}

	if len(bd) > maxShareRequestBodySize {
		return http.StatusRequestEntityTooLarge,
			ErrShareDesign(fmt.Errorf("share design request body exceeds maximum allowed size of %d bytes", maxShareRequestBodySize))
	}

	bf := bytes.NewReader(bd)
	outboundCtx, cancel := context.WithTimeout(req.Context(), shareRequestTimeout)
	defer cancel()

	cReq, err := http.NewRequestWithContext(
		outboundCtx,
		http.MethodPost,
		remoteProviderURL.String(),
		bf,
	)
	if err != nil {
		return http.StatusInternalServerError,
			ErrDoRequest(err, http.MethodPost, remoteProviderURL.String())
	}

	tokenString, err := l.GetToken(req)
	if err != nil {
		return http.StatusInternalServerError, err
	}

	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return http.StatusInternalServerError, ErrUnreachableRemoteProvider(err)
		}
		return http.StatusInternalServerError, ErrShareDesign(err)
	}

	if resp == nil {
		return http.StatusInternalServerError,
			ErrShareDesign(fmt.Errorf("remote provider returned an empty response"))
	}

	if resp.Body != nil {
		defer func() {
			_ = resp.Body.Close()
		}()
	}

	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, ErrShareDesign(fmt.Errorf("unable to share design"))
	}

	return resp.StatusCode, nil
}

// SavePerformanceProfile saves a performance profile into the remote provider
func (l *RemoteProvider) SavePerformanceProfile(tokenString string, pp *PerformanceProfile) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistPerformanceProfiles)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistPerformanceProfiles", l.Name())
	}

	data, err := json.Marshal(pp)
	if err != nil {
		err = ErrMarshal(err, "meshery metrics for shipping")
		return nil, err
	}

	if logProfile, sanitizeErr := SanitizePerformanceProfileCertData(data); sanitizeErr == nil {
		l.Log.Debug(fmt.Sprintf("performance profile: %s, size: %d", logProfile, len(data)))
	} else {
		l.Log.Debug(fmt.Sprintf("performance profile size: %d", len(data)))
	}
	l.Log.Info("attempting to save performance profile to remote provider")
	bf := bytes.NewBuffer(data)

	remoteProviderURL, err := url.Parse(l.RemoteProviderURL + ep)
	if err != nil {
		return nil, ErrUrlParse(err)
	}
	cReq, err := http.NewRequest(http.MethodPost, remoteProviderURL.String(), bf)
	if err != nil {
		return nil, ErrDoRequest(err, http.MethodPost, remoteProviderURL.String())
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrPost(err, "Perf Profile", resp.StatusCode), resp)
	}

	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Perf Profile"), resp)
	}

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated {
		l.Log.Info("performance profile sent to remote provider")
		return bdr, nil
	}

	if sanitized, sanitizeErr := SanitizePerformanceProfileCertData(bdr); sanitizeErr == nil {
		return sanitized, withRemoteResponseMetadata(ErrPost(fmt.Errorf("failed to send performance profile to remote provider: %s", string(sanitized)), string(sanitized), resp.StatusCode), resp)
	}
	return nil, withRemoteResponseMetadata(ErrPost(fmt.Errorf("failed to send performance profile to remote provider"), "Perf Profile", resp.StatusCode), resp)
}

// GetPerformanceProfiles gives the performance profiles stored with the provider
func (l *RemoteProvider) GetPerformanceProfiles(tokenString string, page, pageSize, search, order string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistPerformanceProfiles)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return []byte{}, ErrInvalidCapability("PersistPerformanceProfiles", l.Name())
	}

	l.Log.Info("attempting to fetch performance profiles from cloud")

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	q := remoteProviderURL.Query()
	if page != "" {
		q.Set("page", page)
	}
	if pageSize != "" {
		q.Set("pagesize", pageSize)
	}
	if search != "" {
		q.Set("search", search)
	}
	if order != "" {
		q.Set("order", order)
	}
	remoteProviderURL.RawQuery = q.Encode()
	l.Log.Debug("constructed performance profiles url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Perf Profile Page", resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Perf Profile Page"), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("performance profiles retrieved from remote provider")
		return bdr, nil
	}
	if sanitized, sanitizeErr := SanitizePerformanceProfileCertData(bdr); sanitizeErr == nil {
		return nil, withRemoteResponseMetadata(ErrPost(fmt.Errorf("failed to retrieve performance profile from remote provider"), string(sanitized), resp.StatusCode), resp)
	}
	return nil, withRemoteResponseMetadata(ErrPost(fmt.Errorf("failed to retrieve performance profile from remote provider"), "Perf Profile Page", resp.StatusCode), resp)
}

// GetPerformanceProfile gets performance profile for the given the performanceProfileID
func (l *RemoteProvider) GetPerformanceProfile(req *http.Request, performanceProfileID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistPerformanceProfiles)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistPerformanceProfiles", l.Name())
	}

	l.Log.Info("attempting to fetch performance profile from cloud for id: ", performanceProfileID)

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s/%s", l.RemoteProviderURL, ep, performanceProfileID))
	l.Log.Debug("constructed performance profile url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	tokenString, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		err = withRemoteResponseMetadata(ErrFetch(err, "Perf Profile :"+performanceProfileID, resp.StatusCode), resp)
		l.Log.Error(err)
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Perf Profile :"+performanceProfileID), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("performance profile retrieved from remote provider")
		return bdr, nil
	}
	if sanitized, sanitizeErr := SanitizePerformanceProfileCertData(bdr); sanitizeErr == nil {
		return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to retrieve performance profile from remote provider"), string(sanitized), resp.StatusCode), resp)
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to retrieve performance profile from remote provider"), "Perf Profile :"+performanceProfileID, resp.StatusCode), resp)
}

// DeletePerformanceProfile deletes a performance profile with the given performanceProfileID
func (l *RemoteProvider) DeletePerformanceProfile(req *http.Request, performanceProfileID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistPerformanceProfiles)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistPerformanceProfiles", l.Name())
	}

	l.Log.Info("attempting to fetch performance profile from cloud for id: ", performanceProfileID)

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s/%s", l.RemoteProviderURL, ep, performanceProfileID))
	l.Log.Debug("constructed performance profile url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodDelete, remoteProviderURL.String(), nil)

	tokenString, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrDelete(err, "Perf Profile :"+performanceProfileID, resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Perf Profile :"+performanceProfileID), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("performance profile retrieved from remote provider")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrDelete(fmt.Errorf("failed to retrieve performance profile from remote provider"), "Perf Profile :"+performanceProfileID, resp.StatusCode), resp)
}

// SaveSchedule saves a SaveSchedule into the remote provider
func (l *RemoteProvider) SaveSchedule(tokenString string, s *Schedule) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistSchedules)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistSchedules", l.Name())
	}

	data, err := json.Marshal(s)
	if err != nil {
		return nil, ErrMarshal(err, "schedule for shipping")
	}

	l.Log.Debug(fmt.Sprintf("schedule: %s, size: %d", data, len(data)))
	l.Log.Info("attempting to save schedule to remote provider")
	bf := bytes.NewBuffer(data)

	remoteProviderURL, err := url.Parse(l.RemoteProviderURL + ep)
	if err != nil {
		return nil, ErrUrlParse(err)
	}
	cReq, err := http.NewRequest(http.MethodPost, remoteProviderURL.String(), bf)
	if err != nil {
		return nil, ErrDoRequest(err, http.MethodPost, remoteProviderURL.String())
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		err = withRemoteResponseMetadata(ErrPost(err, "Perf Schedule", resp.StatusCode), resp)
		l.Log.Error(err)
		return nil, err
	}

	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Perf Schedule"), resp)
	}

	if resp.StatusCode == http.StatusCreated {
		l.Log.Info("schedule sent to remote provider: ", string(bdr))
		return bdr, nil
	}

	return bdr, withRemoteResponseMetadata(ErrPost(fmt.Errorf("failed to send schedule to remote provider: %s", string(bdr)), string(bdr), resp.StatusCode), resp)
}

// GetSchedules gives the schedules stored with the provider
func (l *RemoteProvider) GetSchedules(req *http.Request, page, pageSize, order string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistSchedules)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return []byte{}, ErrInvalidCapability("PersistSchedules", l.Name())
	}

	l.Log.Info("attempting to fetch schedules from cloud")

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	q := remoteProviderURL.Query()
	if page != "" {
		q.Set("page", page)
	}
	if pageSize != "" {
		q.Set("pagesize", pageSize)
	}
	if order != "" {
		q.Set("order", order)
	}
	remoteProviderURL.RawQuery = q.Encode()
	l.Log.Debug("constructed schedules url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	tokenString, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Perf Schedule Page", resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Perf Schedule Page"), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("schedules retrieved from remote provider")
		return bdr, nil
	}
	err = withRemoteResponseMetadata(ErrFetch(fmt.Errorf("error while fetching schedules: %s", bdr), string(bdr), resp.StatusCode), resp)
	l.Log.Error(err)
	return nil, err
}

// GetSchedule gets schedule for the given the scheduleID
func (l *RemoteProvider) GetSchedule(req *http.Request, scheduleID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistSchedules)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistSchedules", l.Name())
	}

	l.Log.Info("attempting to fetch schedule from cloud for id: ", scheduleID)

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s/%s", l.RemoteProviderURL, ep, scheduleID))
	l.Log.Debug("constructed schedule url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	tokenString, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Perf Schedule :"+scheduleID, resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Perf Schedule :"+scheduleID), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("schedule retrieved from remote provider")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("could not retrieve schedule from remote provider"), string(bdr), resp.StatusCode), resp)
}

// DeleteSchedule deletes a schedule with the given scheduleID
func (l *RemoteProvider) DeleteSchedule(req *http.Request, scheduleID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistSchedules)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistSchedules", l.Name())
	}

	l.Log.Info("attempting to fetch schedule from cloud for id: ", scheduleID)

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s/%s", l.RemoteProviderURL, ep, scheduleID))
	l.Log.Debug("constructed schedule url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodDelete, remoteProviderURL.String(), nil)

	tokenString, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		err = withRemoteResponseMetadata(ErrDelete(err, "Perf Schedule :"+scheduleID, resp.StatusCode), resp)
		l.Log.Error(err)
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Perf Schedule :"+scheduleID), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("schedule retrieved from remote provider")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrDelete(fmt.Errorf("could not retrieve schedule from remote provider"), string(bdr), resp.StatusCode), resp)
}

// PreferenceSavedButRemoteSyncNotQueuedError indicates that preferences
// were persisted locally, but remote synchronization could not be queued.
type PreferenceSavedButRemoteSyncNotQueuedError struct {
	Err error
}

func (e *PreferenceSavedButRemoteSyncNotQueuedError) Error() string {
	return fmt.Sprintf("preference saved locally but remote synchronization was not queued: %v", e.Err)
}

func (e *PreferenceSavedButRemoteSyncNotQueuedError) Unwrap() error {
	return e.Err
}

// RecordPreferences persists preferences locally and queues remote
// synchronization without blocking on a full queue.
func (l *RemoteProvider) RecordPreferences(req *http.Request, userID string, data *Preference) error {
	if !l.supportsFeature(SyncPrefs) {
		l.Log.Error(ErrOperationNotAvailable)
		return ErrInvalidCapability("SyncPrefs", l.Name())
	}
	if data != nil {
		data.UpdatedAt = time.Now()
	}
	if err := l.WriteToPersister(userID, data); err != nil {
		return err
	}

	tokenVal, err := l.GetToken(req)
	if err != nil {
		return &PreferenceSavedButRemoteSyncNotQueuedError{Err: err}
	}

	session := &userSession{
		token:   tokenVal,
		session: data,
	}

	for {
		l.syncMu.Lock()

		if !l.supportsFeature(SyncPrefs) {
			l.syncMu.Unlock()
			return &PreferenceSavedButRemoteSyncNotQueuedError{Err: ErrInvalidCapability("SyncPrefs", l.Name())}
		}

		if !l.syncActive {
			l.startSyncPreferencesLocked()
		}

		if l.syncStopping {
			done := l.syncDone
			l.syncRestartPending = true
			l.syncMu.Unlock()

			if done == nil {
				return &PreferenceSavedButRemoteSyncNotQueuedError{Err: fmt.Errorf("remote synchronization worker is stopping without a completion signal")}
			}

			<-done
			l.waitForSyncPreferencesStop(done)
			continue
		}

		if l.syncChan == nil || l.syncCtx == nil || l.syncCtx.Err() != nil {
			l.syncMu.Unlock()
			return &PreferenceSavedButRemoteSyncNotQueuedError{Err: fmt.Errorf("remote synchronization worker is not accepting updates")}
		}

		if len(l.pendingSyncSessions)+len(l.syncChan) >= cap(l.syncChan) {
			l.syncMu.Unlock()
			return &PreferenceSavedButRemoteSyncNotQueuedError{Err: fmt.Errorf("remote synchronization queue is full")}
		}

		if len(l.pendingSyncSessions) > 0 {
			l.pendingSyncSessions = append(l.pendingSyncSessions, session)
			l.syncMu.Unlock()
			return nil
		}

		select {
		case l.syncChan <- session:
			l.syncMu.Unlock()
			return nil
		default:
			l.syncMu.Unlock()
			return &PreferenceSavedButRemoteSyncNotQueuedError{Err: fmt.Errorf("remote synchronization queue is full")}
		}
	}
}

// ValidateLoginToken verifies a token presented at a login callback the
// same way GetSession verifies a session token: local JWT signature and
// expiry verification first, remote introspection as the fallback for
// tokens that cannot be verified locally (opaque tokens, unreachable JWKS).
func (l *RemoteProvider) ValidateLoginToken(ctx context.Context, tokenString string) error {
	if _, err := l.VerifyToken(tokenString); err == nil {
		return nil
	}
	return l.introspectToken(ctx, tokenString)
}

// TokenHandler - specific to remote auth
// Refreshes the token, sets the cookie and redirects to the home page and fetches the  latest capabilities
func (l *RemoteProvider) TokenHandler(w http.ResponseWriter, r *http.Request, _ bool) {
	l.Log.Info("[AUTH_FLOW] step=TokenHandler action=start reason=received_token_from_provider")
	tokenString := r.URL.Query().Get(TokenCookieName)
	// gets the session cookie from remote provider
	sessionCookie := r.URL.Query().Get("session_cookie")

	// Nothing is written to the browser until the callback is proven to
	// belong to a login this browser started and the token validates: no
	// cookies at all on any rejection. Previously cookies were set first, so
	// a forged token planted a session and an empty token wiped the old one.
	if tokenString == "" {
		l.Log.Info("[AUTH_FLOW] step=TokenHandler action=reject reason=missing_token")
		httputil.WriteMeshkitError(w, ErrEmptySession, http.StatusBadRequest)
		return
	}
	if !validLoginState(r) {
		l.Log.Info("[AUTH_FLOW] step=TokenHandler action=reject reason=login_state_mismatch")
		httputil.WriteMeshkitError(w, ErrTokenVerify(fmt.Errorf("login callback does not carry the state issued for this browser's login attempt")), http.StatusForbidden)
		return
	}
	if err := l.ValidateLoginToken(r.Context(), tokenString); err != nil {
		l.Log.Info(fmt.Sprintf("[AUTH_FLOW] step=TokenHandler action=reject reason=invalid_token err=%v", err))
		httputil.WriteMeshkitError(w, ErrTokenVerify(err), http.StatusUnauthorized)
		return
	}

	// Get new capabilities
	// Doing this here is important so that the latest capabilities are always fetched when a user logs in
	providerProperties, err := l.loadCapabilities(tokenString)

	// error out if capabilities could not be fetched
	if err != nil {
		l.Log.Error(fmt.Errorf("[TokenHandler] error loading capabilities from remote provider: %v", err))
		writeCapabilitiesError(w, err)
		return
	}

	// Token validated and capabilities loaded: only now write cookies. The
	// login state is redeemed first so the nonce cannot authorize a second
	// callback.
	clearLoginStateCookie(w)
	l.SetJWTCookie(w, r, tokenString)
	l.SetProviderSessionCookie(w, r, sessionCookie)
	// Clear the auth retry counter on successful token receipt
	ClearAuthRetryCookie(w)

	// Cache this token so DeleteMesheryConnection / shutdown logout can
	// authenticate against the remote provider. Without this, shutdown
	// uses the anonymous global token and the remote provider returns 401.
	l.setMostRecentToken(tokenString)

	l.setProviderPropertiesAndReconcile(providerProperties)

	// Download the package when the provider exposes Navigator or GraphQL extensions.
	if len(providerProperties.Extensions.Navigator) > 0 || len(providerProperties.Extensions.GraphQL) > 0 {
		providerProperties.DownloadProviderExtensionPackage(l.Log)
	}

	// Proceed to redirect once the capabilities has loaded
	// and the package has been downloaded
	redirectURL := "/"
	isPlayGround, _ := strconv.ParseBool(viper.GetString("PLAYGROUND"))
	if isPlayGround {
		redirectURL = GetRedirectURLForNavigatorExtension(&providerProperties, l.Log)
	}

	// Post-login redirect target. A ref cookie set by InitiateLogin wins; when
	// it is absent or empty, selectPostLoginRefValue falls back to ?ref=. An
	// absolute ref on Meshery's own host is reduced to its path and query.
	// Refs on any other host are rejected.
	redirectURL = resolvePostLoginRedirect(selectPostLoginRefValue(r, l.RefCookieName), redirectURL, postLoginHost(r))
	// One-shot cookie: clear it now that we've resolved the destination so a
	// stale value can't override the next login flow.
	l.clearRefCookie(w)

	serverURL, hasServerURL := r.Context().Value(MesheryServerURL).(string)
	_, serverURLErr := parseAbsoluteHTTPURL(serverURL)
	if hasServerURL && serverURLErr == nil {
		l.postLoginWG.Add(1)
		go func() {
			defer l.postLoginWG.Done()
			credential := make(map[string]interface{}, 0)
			var temp *core.Uuid
			credential["token"] = temp

			connectionPayload := connections.BuildMesheryConnectionPayload(serverURL, credential)

			_, err := l.SaveConnection(connectionPayload, tokenString, true)
			if err != nil {
				l.Log.Error(ErrSaveConnection(err))
			}
		}()
	} else {
		l.Log.Error(fmt.Errorf("[TokenHandler] skipping connection persistence: missing or invalid Meshery server URL"))
	}

	// Pre-warm the per-user capabilities cache so that the first client hit
	// to /api/provider/capabilities after login doesn't pay for a full
	// round-trip to the remote provider. loadCapabilities above has already
	// fetched the data; here we just resolve the user and persist it under
	// the user-scoped key that ProviderCapabilityHandler reads. Running in a
	// goroutine because the redirect should not block on a secondary API call.
	l.postLoginWG.Add(1)
	go func() {
		defer l.postLoginWG.Done()
		synReq, err := http.NewRequest(http.MethodGet, "/", nil)
		if err != nil {
			return
		}
		synReq.AddCookie(&http.Cookie{Name: TokenCookieName, Value: tokenString})
		user, err := l.GetUserDetails(synReq)
		if err != nil || user == nil || user.ID == uuid.Nil {
			l.Log.Debugf("[TokenHandler] pre-warm capabilities: skip (user lookup failed: %v)", err)
			return
		}
		// Mirror GetProviderCapabilities: always persist ProviderURL as the
		// configured RemoteProviderURL so the cached per-user payload matches
		// what a subsequent /api/provider/capabilities call would write.
		providerPropertiesForUser := providerProperties
		providerPropertiesForUser.ProviderURL = l.RemoteProviderURL
		if err := l.WriteCapabilitiesForUser(user.ID.String(), &providerPropertiesForUser); err != nil {
			l.Log.Debugf("[TokenHandler] pre-warm capabilities: write failed for user %s: %v", user.ID.String(), err)
		}
	}()

	l.Log.Info(fmt.Sprintf("[AUTH_FLOW] step=TokenHandler action=redirect target=%s reason=auth_complete", redirectURL))
	http.Redirect(w, r, redirectURL, http.StatusFound)
}

// UpdateTokenWithError returns the current token, waiting for an already
// running refresh so an older credential is never injected into the request.
func (l *RemoteProvider) UpdateTokenWithError(w http.ResponseWriter, r *http.Request) (string, error) {
	tokenString, err := l.GetToken(r)
	if err != nil {
		return "", err
	}

	newToken, err := l.tokenForExport(r.Context(), tokenString)
	if err != nil {
		return "", httputil.PreserveProviderResponseMetadata(ErrTokenRefresh(err), err)
	}
	if newToken != tokenString {
		l.Log.Debug("set updated token: ", newToken)
		l.SetJWTCookie(w, r, newToken)
	}
	return newToken, nil
}

// UpdateToken preserves the Provider interface for existing implementations.
func (l *RemoteProvider) UpdateToken(w http.ResponseWriter, r *http.Request) string {
	token, err := l.UpdateTokenWithError(w, r)
	if err != nil {
		l.Log.Error(err)
		return ""
	}
	return token
}

// ExtractToken - Returns the auth token and the provider type
func (l *RemoteProvider) ExtractToken(w http.ResponseWriter, r *http.Request) {
	tokenString, err := l.GetToken(r)
	if err != nil {
		l.Log.Error(err)
		httputil.WriteMeshkitError(w, err, http.StatusUnauthorized)
		return
	}

	tokenString, err = l.tokenForExport(r.Context(), tokenString)
	if err != nil {
		err = httputil.PreserveProviderResponseMetadata(ErrTokenRefresh(err), err)
		l.Log.Error(err)
		status := httputil.StatusForProviderError(err, http.StatusBadGateway)
		if status == http.StatusTooManyRequests {
			retryAfter, ok := httputil.ProviderRetryAfterSeconds(err)
			if !ok {
				retryAfter = "1"
			}
			w.Header().Set("Retry-After", retryAfter)
		}
		httputil.WriteMeshkitError(w, err, status)
		return
	}

	resp := map[string]interface{}{
		"meshery-provider": l.Name(),
		TokenCookieName:    tokenString,
	}
	l.Log.Debug("token sent for meshery-provider ", l.Name())
	// Encode into a buffer first so that headers are not committed before we
	// know whether encoding succeeded; this prevents a second JSON object from
	// being appended to an already-started 200 response on encode failure.
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(resp); err != nil {
		errObj := ErrEncoding(err, "Auth Details")
		l.Log.Error(errObj)
		httputil.WriteMeshkitError(w, errObj, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := buf.WriteTo(w); err != nil {
		l.Log.Error(ErrEncoding(err, "Auth Details"))
	}
}

// SMPTestConfigStore - persist test profile details to provider
func (l *RemoteProvider) SMPTestConfigStore(req *http.Request, perfConfig *perfprofile.PerformanceTestConfig) (string, error) {
	ep, hasCapability := l.endpointForFeature(PersistSMPTestProfile)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return "", ErrInvalidCapability("PersistSMPTestProfile", l.Name())
	}

	data, err := json.Marshal(perfConfig)
	if err != nil {
		return "", ErrMarshal(err, "testConfig for shipping")
	}

	bf := bytes.NewBuffer(data)

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	cReq, _ := http.NewRequest(http.MethodPost, remoteProviderURL.String(), bf)
	tokenString, err := l.GetToken(req)
	if err != nil {
		return "", err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return "", ErrUnreachableRemoteProvider(err)
		}
		err = withRemoteResponseMetadata(ErrPost(err, "Perf Test Config", resp.StatusCode), resp)
		l.Log.Error(err)

		return "", err
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", withRemoteResponseMetadata(ErrDataRead(err, "response body"), resp)
	}
	if resp.StatusCode == http.StatusCreated {
		return string(bdr), nil
	}
	return "", withRemoteResponseMetadata(ErrPost(fmt.Errorf("could not send test profile details to remote provider: %d", resp.StatusCode), string(bdr), resp.StatusCode), resp)
}

// SMPTestConfigGet - retrieve a single test profile details
func (l *RemoteProvider) SMPTestConfigGet(req *http.Request, testUUID string) (*perfprofile.PerformanceTestConfig, error) {
	ep, hasCapability := l.endpointForFeature(PersistSMPTestProfile)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistSMPTestProfile", l.Name())
	}

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	q := remoteProviderURL.Query()
	q.Add("test_uuid", testUUID)
	remoteProviderURL.RawQuery = q.Encode()
	l.Log.Debug("Making request to : ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)
	tokenString, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Perf Test Config: "+testUUID, resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Perf Test Config :"+testUUID), resp)
	}
	l.Log.Debug(string(bdr))
	if resp.StatusCode == http.StatusOK {
		testConfig := perfprofile.PerformanceTestConfig{}
		err := json.Unmarshal(bdr, &testConfig)
		if err != nil {
			return nil, err
		}
		return &testConfig, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("could not retrieve test profile details: %d", resp.StatusCode), string(bdr), resp.StatusCode), resp)
}

// SMPTestConfigFetch - retrieve list of test profiles
func (l *RemoteProvider) SMPTestConfigFetch(req *http.Request, page, pageSize, search, order string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistSMPTestProfile)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return []byte{}, ErrInvalidCapability("PersistSMPTestProfile", l.Name())
	}

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	q := remoteProviderURL.Query()
	q.Add("page", page)
	q.Add("pagesize", pageSize)
	q.Add("search", search)
	q.Add("order", order)

	remoteProviderURL.RawQuery = q.Encode()
	l.Log.Debug("Making request to : ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)
	tokenString, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Perf Test Config Page", resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "response body"), resp)
	}
	if resp.StatusCode == http.StatusOK {
		return bdr, nil
	}

	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("could not retrieve list of test profiles: %d", resp.StatusCode), string(bdr), resp.StatusCode), resp)
}

// SMPTestConfigDelete - tombstone a given test profile
func (l *RemoteProvider) SMPTestConfigDelete(req *http.Request, testUUID string) error {
	ep, hasCapability := l.endpointForFeature(PersistSMPTestProfile)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return ErrInvalidCapability("PersistSMPTestProfile", l.Name())
	}

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	q := remoteProviderURL.Query()
	q.Add("test_uuid", testUUID)
	remoteProviderURL.RawQuery = q.Encode()
	cReq, _ := http.NewRequest(http.MethodDelete, remoteProviderURL.String(), nil)
	tokenString, err := l.GetToken(req)
	if err != nil {
		return err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return ErrUnreachableRemoteProvider(err)
		}
		return withRemoteResponseMetadata(ErrDelete(err, "Perf Test Config :"+testUUID, resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode == http.StatusOK {
		return nil
	}

	return withRemoteResponseMetadata(ErrDelete(fmt.Errorf("could not delete the test profile: %d", resp.StatusCode), "Perf Test Config :"+testUUID, resp.StatusCode), resp)
}

// ExtensionProxy - proxy requests to the remote provider which are specific to user_account extension
func (l *RemoteProvider) ExtensionProxy(req *http.Request) (*ExtensionProxyResponse, error) {
	l.Log.Info("attempting to request remote provider")
	// gets the requested path from user_account extension UI in Meshery UI
	// validates that the path begins with '/api/extensions' and extracts '/<remote-provider-endpoint>'.
	// The escaped path is used because req.URL.Path is already decoded: re-parsing it would turn
	// an encoded '?', '#', '/' or '%' inside a segment into URL syntax.
	p := req.URL.EscapedPath()
	const extensionsPrefix = "/api/extensions"
	if p != extensionsPrefix && !strings.HasPrefix(p, extensionsPrefix+"/") {
		return nil, ErrInvalidExtensionProxyPath(p)
	}
	// then attach the path and the query, as sent, to the remote provider URL
	remoteProviderURL, err := url.Parse(l.RemoteProviderURL + strings.TrimPrefix(p, extensionsPrefix))
	if err != nil {
		return nil, err
	}
	remoteProviderURL.RawQuery = req.URL.RawQuery
	l.Log.Debug("constructed url: ", remoteProviderURL.String())

	// make http.Request type variable with the constructed URL
	cReq, err := http.NewRequest(req.Method, remoteProviderURL.String(), req.Body)
	if err != nil {
		return nil, err
	}

	tokenString, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	// update the request headers with the headers from the original request
	// original headers includes cookies likes session_cookie necessary to run user management flows
	cReq.Header = req.Header

	// make request to remote provider with contructed URL and updated headers (like session cookie)
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, err
	}

	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	response := &ExtensionProxyResponse{
		Body:       bdr,
		StatusCode: resp.StatusCode,
	}

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		l.Log.Warn(ErrFetch(fmt.Errorf("remote provider returned status %d", resp.StatusCode), string(bdr), resp.StatusCode))
	} else {
		l.Log.Info("response retrieved from remote provider.")
	}
	return response, nil
}

func (l *RemoteProvider) SaveConnection(conn *connections.ConnectionPayload, token string, skipTokenCheck bool) (*connections.Connection, error) {
	ep, hasCapability := l.endpointForFeature(PersistConnection)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistConnection", l.Name())
	}

	_conn, err := json.Marshal(conn)
	if err != nil {
		return nil, err
	}
	bf := bytes.NewBuffer(_conn)

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	reqCtx, cancelReq := l.connectionRequestContext()
	defer cancelReq()
	cReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, remoteProviderURL.String(), bf)
	if err != nil {
		return nil, err
	}

	l.Log.Info(fmt.Sprintf("attempting to save %s connection %s to remote provider with status %s", conn.Name, conn.Kind, conn.Status))
	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Save Connection", resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Save Connection"), resp)
	}
	l.Log.Debugf("RemoteProvider::SaveConnection: bdr value is [%s]", string(bdr))

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated {
		// 200 and 201 may be a ConnectionPage (current Cloud) or a bare
		// Connection (v1beta3 registerConnection). Anything else on these
		// statuses is still a failure to save.
		decoded, decErr := decodeRemoteProviderConnection(bdr)
		if decErr != nil {
			if errors.Is(decErr, errRemoteProviderConnectionMissing) {
				return nil, withRemoteResponseMetadata(ErrPost(fmt.Errorf("failed to save the connection"), string(bdr), resp.StatusCode), resp)
			}
			return nil, ErrUnmarshal(decErr, "Connection \"%s\" of type \"%s\" with status \"%s\" from the remote provider")
		}
		if decoded != nil {
			l.Log.Debugf("RemoteProvider::SaveConnection: parsed connection %s (%s)", decoded.Name, decoded.ID)
		}
		return decoded, nil
	}

	return nil, withRemoteResponseMetadata(ErrPost(fmt.Errorf("failed to save the connection \"%s\" of type \"%s\" with status \"%s\"", conn.Name, conn.Kind, conn.Status), string(bdr), resp.StatusCode), resp)
}

func (l *RemoteProvider) GetConnections(req *http.Request, userID string, page, pageSize int, search, order string, filter string, status []string, kind []string, connType []string, name string) (*connections.ConnectionPage, error) {
	ep, hasCapability := l.endpointForFeature(PersistConnection)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistConnection", l.Name())
	}
	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s", l.RemoteProviderURL, ep))

	q := remoteProviderURL.Query()
	q.Add("page", strconv.Itoa(page))
	q.Add("pagesize", strconv.Itoa(pageSize))
	q.Add("search", search)
	q.Add("order", order)
	if filter != "" {
		q.Set("filter", filter)
	}
	if name != "" {
		q.Set("name", name)
	}

	if len(status) > 0 {
		for _, v := range status {
			q.Add("status", v)
		}
	}
	if len(kind) > 0 {
		for _, v := range kind {
			q.Add("kind", v)
		}
	}
	if len(connType) > 0 {
		for _, v := range connType {
			q.Add("type", v)
		}
	}

	remoteProviderURL.RawQuery = q.Encode()
	l.Log.Debug("Making request to : ", remoteProviderURL.String())
	cReq, err := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)
	if err != nil {
		return nil, ErrFetch(err, "Connections Page", http.StatusInternalServerError)
	}
	tokenString, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		return nil, httputil.PreserveProviderResponseMetadata(ErrFetch(err, "Connections Page", statusOf(resp)), err)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			l.Log.Error(err)
		}
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		if resp.StatusCode != http.StatusOK {
			return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("could not retrieve list of connections: %d: %w", resp.StatusCode, err), string(bdr), resp.StatusCode), resp)
		}
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Connections Page"), resp)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("could not retrieve list of connections: %d", resp.StatusCode), string(bdr), resp.StatusCode), resp)
	}

	var cp connections.ConnectionPage
	if err = json.Unmarshal(bdr, &cp); err != nil {
		return nil, err
	}

	return &cp, nil
}

func (l *RemoteProvider) connectionRequestContext() (context.Context, context.CancelFunc) {
	timeout := l.saveConnectionTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return context.WithTimeout(context.Background(), timeout)
}

func (l *RemoteProvider) GetConnectionByID(token string, connectionID core.Uuid) (*connections.Connection, int, error) {
	ep, hasCapability := l.endpointForFeature(PersistConnection)
	if !hasCapability {
		l.Log.Error(ErrInvalidCapability("PersistConnection", l.Name()))
		return nil, http.StatusForbidden, ErrInvalidCapability("PersistConnection", l.Name())
	}

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s/%s", l.RemoteProviderURL, ep, connectionID))
	l.Log.Debugf("fetching connection %s from remote provider at %s", connectionID, remoteProviderURL.String())

	reqCtx, cancelReq := l.connectionRequestContext()
	defer cancelReq()
	cReq, _ := http.NewRequestWithContext(reqCtx, http.MethodGet, remoteProviderURL.String(), nil)

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		l.Log.Error(err)
		statusCode := httputil.StatusForProviderError(err, http.StatusInternalServerError)
		return nil, statusCode, httputil.PreserveProviderResponseMetadata(ErrFetch(err, "connection", statusCode), err)
	}
	// Close the body on every path once DoRequest has handed us a response.
	// This defer previously lived inside the 200 branch, leaking the
	// connection whenever the provider returned a non-2xx status.
	defer func() {
		_ = resp.Body.Close()
	}()

	bdr, err := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusOK {
		if err != nil {
			l.Log.Errorf("unable to read response body for connection with id %s: %v, resp body: %s", connectionID, err, string(bdr))
			return nil, resp.StatusCode, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("unable to retrieve connection with id %s, err body %s", connectionID, string(bdr)), "connection", resp.StatusCode), resp)
		}
		var conn connections.Connection
		if err = json.Unmarshal(bdr, &conn); err != nil {
			l.Log.Error(ErrUnmarshal(err, "connection"))
			return nil, http.StatusInternalServerError, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("unable to retrieve connection with id %s", connectionID), "connection", resp.StatusCode), resp)
		}
		return &conn, resp.StatusCode, nil
	}

	if err != nil {
		l.Log.Errorf("unable to read response body for connection with id %s: %v", connectionID, err)
	} else {
		l.Log.Errorf("failed to retrieve connection with id %s: unexpected status %d, resp body: %s", connectionID, resp.StatusCode, string(bdr))
	}
	return nil, resp.StatusCode, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("unable to retrieve connection with id %s", connectionID), "connection", resp.StatusCode), resp)
}

// putConnection is the only place a connection is PUT by its id. It applies
// change on top of stored, the connection as the remote provider has it.
//
// The remote PUT replaces the whole connection, so a field missing from the body
// is stored empty: sending only what changed wipes the name, kind, type, subType,
// metadata and credential (issue #8716). Callers pass what changed, and stored is
// required so that the rest always goes with it.
func (l *RemoteProvider) putConnection(token string, change *connections.ConnectionPayload, stored *connections.Connection) (*connections.Connection, int, error) {
	ep, hasCapability := l.endpointForFeature(PersistConnection)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, http.StatusForbidden, ErrInvalidCapability("PersistConnection", l.Name())
	}
	if stored == nil {
		return nil, http.StatusNotFound, ErrResultNotFound(fmt.Errorf("no stored connection with id %s to update", change.ID))
	}
	connections.MergePayloadOntoExisting(change, stored)

	body, err := json.Marshal(change)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s/%s", l.RemoteProviderURL, ep, change.ID))
	l.Log.Debug("Making request to : ", remoteProviderURL.String())
	reqCtx, cancelReq := l.connectionRequestContext()
	defer cancelReq()
	cReq, _ := http.NewRequestWithContext(reqCtx, http.MethodPut, remoteProviderURL.String(), bytes.NewReader(body))

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		if resp == nil {
			return nil, http.StatusInternalServerError, ErrUnreachableRemoteProvider(err)
		}
		return nil, resp.StatusCode, ErrFetch(err, "Update Connection", resp.StatusCode)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			l.Log.Error(err)
		}
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, http.StatusInternalServerError, ErrDataRead(err, "Update Connection")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, ErrFetch(fmt.Errorf("failed to update the connection"), string(bdr), resp.StatusCode)
	}

	var conn connections.Connection
	if err = json.Unmarshal(bdr, &conn); err != nil {
		return nil, http.StatusInternalServerError, ErrUnmarshal(err, "connection")
	}
	return &conn, resp.StatusCode, nil
}

// putConnectionStatus moves the stored connection to newStatus and changes
// nothing else. If it is already in newStatus there is no PUT: Discovery re-runs
// each time the UI loads (K8sFSMMiddleware), and writing the same row back every
// time would undo whatever the user saved between the read and the PUT, such as a
// new name.
func (l *RemoteProvider) putConnectionStatus(token string, connectionID core.Uuid, newStatus connections.ConnectionStatus, stored *connections.Connection) (*connections.Connection, int, error) {
	if stored != nil && stored.Status == newStatus {
		return stored, http.StatusOK, nil
	}
	updated, statusCode, err := l.putConnection(token, &connections.ConnectionPayload{ID: connectionID, Status: newStatus}, stored)
	if err != nil {
		return nil, statusCode, ErrUpdateConnectionStatus(err, statusCode)
	}
	return updated, statusCode, nil
}

// UpdateConnectionStatusByID updates a connection's status by its ID.
// Note: The HTTP route for this functionality has been removed, but the method
// is kept for internal use by state machines and other internal components.
func (l *RemoteProvider) UpdateConnectionStatusByID(token string, connectionID core.Uuid, connectionStatus connections.ConnectionStatus) (*connections.Connection, int, error) {
	stored, statusCode, err := l.GetConnectionByID(token, connectionID)
	if err != nil {
		return nil, statusCode, err
	}
	return l.putConnectionStatus(token, connectionID, connectionStatus, stored)
}

// UpdateConnectionStatusIf updates a connection's status to newStatus only
// when its stored status is one of fromStatuses, and reports whether the
// write applied. The remote provider has no conditional-update API, so
// this is best-effort: the stored status is read and compared
// immediately before the PUT, and a status change landing between the
// read and the PUT can still slip through. The reporting-path re-check
// does not cover that window: the PUT overwrites the intervening
// change, so the gate re-reads the status the PUT already wrote and
// passes. The gate only covers the window after the PUT, up to the
// report. Closing the read-to-PUT window needs a conditional-update API
// on the remote side, tracked as a follow-up to issue #23248; until
// then, callers must not rely on this alone for the remote path. The
// window applies to every field, since the PUT carries the whole row as
// it was read. A connection already in newStatus is not written at all,
// so the window is open only when the status actually changes.
func (l *RemoteProvider) UpdateConnectionStatusIf(token string, connectionID core.Uuid, fromStatuses []connections.ConnectionStatus, newStatus connections.ConnectionStatus) (bool, *connections.Connection, error) {
	current, _, err := l.GetConnectionByID(token, connectionID)
	if err != nil {
		return false, nil, err
	}
	if current == nil {
		return false, nil, nil
	}
	for _, fromStatus := range fromStatuses {
		if current.Status == fromStatus {
			updated, _, err := l.putConnectionStatus(token, connectionID, newStatus, current)
			if err != nil {
				return false, nil, err
			}
			return true, updated, nil
		}
	}
	return false, current, nil
}

// UpdateConnection - to update an existing connection
func (l *RemoteProvider) UpdateConnection(req *http.Request, connection *connections.Connection) (*connections.Connection, error) {
	ep, hasCapability := l.endpointForFeature(PersistConnection)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistConnection", l.Name())
	}
	_creds, err := json.Marshal(connection)
	if err != nil {
		return nil, err
	}
	bf := bytes.NewBuffer(_creds)
	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s/%s", l.RemoteProviderURL, ep, connection.Kind))
	cReq, _ := http.NewRequest(http.MethodPut, remoteProviderURL.String(), bf)
	tokenString, _ := l.GetToken(req)
	if err != nil {
		l.Log.Error(ErrGetToken(err))
		return nil, err
	}

	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		return nil, httputil.PreserveProviderResponseMetadata(ErrFetch(err, "Update Connection", statusOf(resp)), err)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			l.Log.Error(err)
		}
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Update Connection"), resp)
	}

	if resp.StatusCode == http.StatusOK {
		var conn connections.Connection
		if err = json.Unmarshal(bdr, &conn); err != nil {
			return nil, err
		}
		return &conn, nil
	}

	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to update the connection"), string(bdr), resp.StatusCode), resp)
}

// UpdateConnectionMetadataFieldIfConnected sets or removes one metadata field
// only when the stored connection is connected and still matches the caller's
// snapshot, and reports whether the write applied. The remote provider has no
// conditional-update API, so this is best-effort: the stored connection is
// read immediately before the PUT, the field is merged into that latest
// metadata so the endpoint and linked credential stay paired, and a
// configuration or status change landing between the read and the PUT can
// still slip through.
func (l *RemoteProvider) UpdateConnectionMetadataFieldIfConnected(token string, connectionID core.Uuid, expectedUpdatedAt time.Time, field string, value any) (bool, *connections.Connection, error) {
	if strings.TrimSpace(field) == "" {
		return false, nil, ErrDBPut(errors.New("connection metadata field must not be blank"))
	}
	stored, statusCode, err := l.GetConnectionByID(token, connectionID)
	if err != nil {
		if statusCode == http.StatusNotFound {
			return false, nil, nil
		}
		return false, nil, err
	}
	if stored == nil {
		return false, nil, nil
	}
	if stored.Status != connections.CONNECTED {
		return false, stored, nil
	}
	if !expectedUpdatedAt.IsZero() && !stored.UpdatedAt.Equal(expectedUpdatedAt) {
		return false, stored, nil
	}
	nextMetadata := core.Map{}
	for key, existing := range stored.Metadata {
		nextMetadata[key] = existing
	}
	if value == nil {
		delete(nextMetadata, field)
	} else {
		nextMetadata[field] = value
	}
	updated, _, err := l.putConnection(token, &connections.ConnectionPayload{ID: connectionID, MetaData: nextMetadata}, stored)
	if err != nil {
		return false, nil, err
	}
	return true, updated, nil
}

// UpdateConnectionById - to update an existing connection using the connection id
func (l *RemoteProvider) UpdateConnectionById(token string, connection *connections.ConnectionPayload, connId string) (*connections.Connection, error) {
	// Ensure the payload carries the URL id so the remote provider keys the
	// update on the intended connection even if the client omitted `id`
	// (avoids duplicate-row creation). Fail fast on an unparseable connId.
	if connection.ID == uuid.Nil {
		parsedID, err := uuid.FromString(connId)
		if err != nil {
			return nil, err
		}
		connection.ID = parsedID
	}
	// A partial payload (e.g. the UI's connect action sending only {status}, or an
	// FSM status transition sending only {kind, metadata, status}) must not
	// clobber the fields it omits on the remote row; putConnection backfills them
	// from the stored connection.
	stored, _, err := l.GetConnectionByID(token, connection.ID)
	if err != nil {
		return nil, err
	}
	updated, _, err := l.putConnection(token, connection, stored)
	return updated, err
}

// DeleteConnection - to delete a saved connection
func (l *RemoteProvider) DeleteConnection(req *http.Request, connectionID core.Uuid) (*connections.Connection, error) {
	ep, hasCapability := l.endpointForFeature(PersistConnection)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistConnection", l.Name())
	}

	l.Log.Info("attempting to delete connection from cloud for id: ", connectionID)

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s/%s", l.RemoteProviderURL, ep, connectionID))
	l.Log.Debug("constructed connection url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodDelete, remoteProviderURL.String(), nil)

	tokenString, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		err = httputil.PreserveProviderResponseMetadata(ErrDelete(err, "Connection: "+connectionID.String(), statusOf(resp)), err)
		l.Log.Error(err)
		return nil, err
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			l.Log.Error(err)
		}
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Connection: "+connectionID.String()), resp)
	}

	// deleteConnection is moving from 200 with a Connection body to 204 with
	// an empty body. Any 2xx is success. A JSON body may be a bare Connection
	// or a ConnectionPage (first entry). An empty body still has to return a
	// connection, because callers dereference the result.
	if resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
		l.Log.Info("connection deleted from remote provider")
		return connectionFromRemoteDelete(bdr, resp.StatusCode, connectionID)
	}
	err = withRemoteResponseMetadata(ErrDelete(fmt.Errorf("error while deleting connection: %s", bdr), string(bdr), resp.StatusCode), resp)
	l.Log.Error(err)
	return nil, err
}

func (l *RemoteProvider) DeleteMesheryConnection() error {
	ep, hasCapability := l.endpointForFeature(PersistConnection)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return ErrInvalidCapability("PersistConnection", l.Name())
	}

	mesheryServerID := viper.GetString("INSTANCE_ID")
	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s/meshery/%s", l.RemoteProviderURL, ep, mesheryServerID))
	cReq, _ := http.NewRequest(http.MethodDelete, remoteProviderURL.String(), nil)

	// Prefer the cached user token captured at login over the anonymous
	// global token; the remote provider rejects the latter (401) for
	// privileged delete operations. DoRequest sets Authorization, X-API-Key,
	// and SystemID headers, and transparently refreshes the token on 401.
	token := l.getMostRecentToken()
	if token == "" {
		token = GlobalTokenForAnonymousResults
	}
	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		if resp == nil {
			return ErrUnreachableRemoteProvider(err)
		}
		return withRemoteResponseMetadata(ErrDelete(err, "Meshery Connection", resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	// Same success range as DeleteConnection: 200 with a body and 204 No Content
	// both mean the meshery connection is gone. This endpoint does not return
	// the deleted row.
	if resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
		return nil
	}

	return withRemoteResponseMetadata(ErrDelete(fmt.Errorf("could not delete meshery connection"), " Meshery Connection", resp.StatusCode), resp)
}

// setMostRecentToken records the most recent valid user token. Used so that
// shutdown-time operations (deregistration, logout) can authenticate against
// the remote provider without an active HTTP request in scope.
func (l *RemoteProvider) setMostRecentToken(token string) {
	if strings.TrimSpace(token) == "" {
		return
	}
	l.mostRecentTokenMut.Lock()
	defer l.mostRecentTokenMut.Unlock()
	l.mostRecentToken = token
}

func (l *RemoteProvider) getMostRecentToken() string {
	l.mostRecentTokenMut.RLock()
	defer l.mostRecentTokenMut.RUnlock()
	return l.mostRecentToken
}

func (l *RemoteProvider) clearMostRecentToken() {
	l.mostRecentTokenMut.Lock()
	defer l.mostRecentTokenMut.Unlock()
	l.mostRecentToken = ""
}

// LogoutMesheryServer performs a server-side logout against the remote
// provider using the cached user token. Intended to be invoked at server
// shutdown, *after* DeleteMesheryConnection, so that the session that
// authorized the deregistration is then revoked. Unlike Logout, this does
// not require an http.Request/ResponseWriter pair.
func (l *RemoteProvider) LogoutMesheryServer() error {
	token := l.getMostRecentToken()
	if token == "" {
		// nothing to revoke — user never logged in during this run
		return nil
	}
	defer l.clearMostRecentToken()

	if err := l.revokeToken(context.Background(), token); err != nil {
		return ErrLogout(err)
	}
	return nil
}

// providerPackageStallTimeout aborts a provider UI package download that has
// received no data for this long. The download runs inside the login handler,
// so a package host that accepts the connection and then stalls must not be
// able to hold a user's login open. Measuring silence, not total time, keeps a
// slow but steady host working however large the package is.
var providerPackageStallTimeout = 30 * time.Second

// providerPackageDownloadTimeout is the hard upper bound on the whole download,
// however steadily it progresses. Both timeouts are variables so tests can
// shorten them.
var providerPackageDownloadTimeout = 10 * time.Minute

func providerPackageDownloadClient() *http.Client {
	return &http.Client{
		Timeout: providerPackageDownloadTimeout,
	}
}

// stalePartialInstallAge is how old a leftover staging directory must be before
// the next install sweeps it. A process killed mid-extraction leaves its
// ".<name>.partial-*" directory behind; the age keeps the sweep away from the
// staging directory of an install that is still running.
var stalePartialInstallAge = time.Hour

// maxProviderPackageExtractedBytes caps how much a provider UI package may
// expand to on disk, so a hostile or corrupt archive cannot fill the disk. It
// is a variable so tests can lower it.
var maxProviderPackageExtractedBytes int64 = 512 << 20

// TarXZF takes in a source url downloads the tar.gz file
// uncompresses and then save the file to the destination
//
// The download is bounded by providerPackageDownloadTimeout and
// providerPackageStallTimeout. It runs inside the login handler, so a host that
// accepts the connection and then stalls must not be able to hold a user's
// login open.
func TarXZF(srcURL, destination string, log logger.Handler) error {
	filename := filepath.Base(srcURL)

	// Check if filename ends with tar.gz or tgz extension
	if !strings.HasSuffix(filename, ".tar.gz") && !strings.HasSuffix(filename, ".tgz") {
		return fmt.Errorf("file is not of type tar.gz or tgz")
	}

	ctx, cancel := context.WithTimeout(context.Background(), providerPackageDownloadTimeout)
	defer cancel()

	// The stall timer starts with the request, so it also covers connecting and
	// waiting for response headers, and is pushed back each time data arrives.
	var stalled atomic.Bool
	stallTimer := time.AfterFunc(providerPackageStallTimeout, func() {
		stalled.Store(true)
		cancel()
	})
	defer stallTimer.Stop()

	// downloadError says why a download was cut short, which a bare
	// "context canceled" does not.
	downloadError := func(err error) error {
		switch {
		case stalled.Load():
			return fmt.Errorf("provider package download stalled: no data received for %s: %w", providerPackageStallTimeout, err)
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return fmt.Errorf("provider package download exceeded %s: %w", providerPackageDownloadTimeout, err)
		}
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srcURL, nil)
	if err != nil {
		return fmt.Errorf("invalid package url %v: %w", srcURL, err)
	}
	resp, err := providerPackageDownloadClient().Do(req)
	if err != nil {
		return downloadError(fmt.Errorf("could not reach %v: %w", srcURL, err))
	}
	defer func() {
		if err := resp.Body.Close(); err != nil && log != nil {
			log.Error(ErrCloseIoReader(err))
		}
	}()

	// The headers are in, so connecting is over. From here the timer runs only
	// while a body read is waiting (see stallGuardReader), not during the setup
	// TarXZ does before its first read.
	stallTimer.Stop()

	if resp.StatusCode != http.StatusOK {
		return ErrFetch(fmt.Errorf("failed GET request"), "TarTZF file :"+srcURL, resp.StatusCode)
	}

	if err := TarXZ(&stallGuardReader{r: resp.Body, timer: stallTimer, timeout: providerPackageStallTimeout}, destination); err != nil {
		return downloadError(err)
	}
	return nil
}

// stallGuardReader runs the stall timer only while a Read is waiting on the
// package host. The timer is armed when a Read starts and stopped when it
// returns, so the time the extractor spends handling data it already received
// (a slow disk, a busy machine) is never counted as the host going silent.
//
// If the timer fires just as a Read returns, the bytes that Read produced are
// still handed back; the cancellation it caused ends the download on the next
// Read. That is a genuine stall: the host was silent for the whole timeout.
type stallGuardReader struct {
	r       io.Reader
	timer   *time.Timer
	timeout time.Duration
}

func (s *stallGuardReader) Read(p []byte) (int, error) {
	s.timer.Reset(s.timeout)
	n, err := s.r.Read(p)
	s.timer.Stop()
	return n, err
}

// TarXZ takes in a gzip stream and untars and uncompresses it to
// the destination directory
//
// The archive is always extracted into a staging directory beside the
// destination and moved into place only once every entry has been written, never
// into the destination itself. The callers skip the download whenever the
// destination exists, so extracting in place would turn one truncated download
// into a permanently broken install. It also means an install that another
// login completed in the meantime is never touched: if the destination exists by
// the time this one is done, that install is kept and this one is discarded.
func TarXZ(gzipStream io.Reader, destination string) error {
	// A trailing separator would make filepath.Dir return the destination itself
	// and stage the archive inside it.
	destination = filepath.Clean(destination)

	parent := filepath.Dir(destination)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}
	sweepStalePartialInstalls(parent, filepath.Base(destination))
	staging, err := os.MkdirTemp(parent, "."+filepath.Base(destination)+".partial-*")
	if err != nil {
		return err
	}
	// MkdirTemp creates the directory 0700; the destination has always been 0755.
	if err := os.Chmod(staging, 0755); err != nil {
		_ = os.RemoveAll(staging)
		return err
	}

	if err := extractTarGz(gzipStream, staging); err != nil {
		_ = os.RemoveAll(staging)
		return err
	}

	// os.Rename refuses to replace an existing directory, even an empty one, so
	// look at what is already there. A destination with content is an install
	// that another login completed first: keep it untouched and drop this one.
	// An empty one, such as a directory made in advance, is replaced.
	if entries, err := os.ReadDir(destination); err == nil {
		if len(entries) > 0 {
			_ = os.RemoveAll(staging)
			return nil
		}
		if err := os.Remove(destination); err != nil {
			_ = os.RemoveAll(staging)
			return err
		}
	}

	if err := os.Rename(staging, destination); err != nil {
		_ = os.RemoveAll(staging)
		// Another install can land between the check above and the rename. If a
		// populated destination is there now, that install stands.
		if entries, readErr := os.ReadDir(destination); readErr == nil && len(entries) > 0 {
			return nil
		}
		return err
	}
	return nil
}

// sweepStalePartialInstalls removes the staging directories that an install of
// <base> left behind when the process died before it could clean up. Only
// directories older than stalePartialInstallAge are removed, so the staging
// directory of an install that is still running is left alone. It is best
// effort: a leftover is harmless, so errors are ignored.
func sweepStalePartialInstalls(parent, base string) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	prefix := "." + base + ".partial-"
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		info, err := entry.Info()
		if err != nil || time.Since(info.ModTime()) < stalePartialInstallAge {
			continue
		}
		_ = os.RemoveAll(filepath.Join(parent, entry.Name()))
	}
}

// extractTarGz untars a gzip stream into destination, creating it if needed.
func extractTarGz(gzipStream io.Reader, destination string) error {
	if err := os.MkdirAll(destination, 0755); err != nil {
		return err
	}

	uncompressedStream, err := gzip.NewReader(gzipStream)
	if err != nil {
		return err
	}
	// gzip.Reader owns the flate decompressor state, so release it on every
	// return path - a truncated archive or a rejected entry leaves the loop
	// early, and without this the reader is only reclaimed by the GC.
	defer func() {
		_ = uncompressedStream.Close()
	}()

	tarReader := tar.NewReader(uncompressedStream)
	var extracted int64

	for {
		header, err := tarReader.Next()

		if err == io.EOF {
			break
		}

		if err != nil {
			return err
		}

		// A PAX global header describes the archive as a whole (GitHub's
		// /archive tarballs and `git archive` begin with one, carrying the
		// commit id) and holds no file.
		//
		// Go's reader does not apply global records to later entries, but the
		// format says a global "path" or "size" applies to every entry after it.
		// Skipping such a record would extract the wrong layout, so only the
		// inert "comment" record is accepted.
		if header.Typeflag == tar.TypeXGlobalHeader {
			// Go drops every record of a global header when one of them cannot be
			// parsed (a non-numeric size, say) and reports no error, so the loop
			// below would see nothing to reject. A header that real tools write
			// always carries its comment, so an empty one is refused.
			if len(header.PAXRecords) == 0 {
				return fmt.Errorf("unsupported global pax header: no readable records")
			}
			for key := range header.PAXRecords {
				if key != "comment" {
					return fmt.Errorf("unsupported global pax header record %q", key)
				}
			}
			continue
		}

		// Clean the name first so "./", "./a" and "a/./b" are understood as the
		// paths they mean. An archive made with `tar -C dir .` starts with "./",
		// which is the destination itself and has nothing to extract.
		name := path.Clean(header.Name)
		if name == "." {
			// Only a directory can stand for the root. A link or file named "."
			// is rejected like any other entry type this extractor refuses.
			if header.Typeflag != tar.TypeDir {
				return fmt.Errorf("%s: illegal file path", header.Name)
			}
			continue
		}

		// Prevent Arbitrary file write during zip extraction ("zip slip")
		// This checks that the zip doesn't contain filenames like
		// `../../../tmp/some.sh`
		// see https://snyk.io/research/zip-slip-vulnerability for more
		err = validateExtractPath(name, destination)
		if err != nil {
			return err
		}
		target := filepath.Join(destination, filepath.FromSlash(name))

		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
		case tar.TypeReg:
			if header.Size < 0 {
				return fmt.Errorf("%s: invalid file size", header.Name)
			}
			// Compare against what is left of the allowance before adding: a
			// declared size near MaxInt64 would wrap the running total negative
			// and slip past a check made after the addition.
			if header.Size > maxProviderPackageExtractedBytes-extracted {
				return fmt.Errorf("provider package exceeds the maximum extracted size of %d bytes", maxProviderPackageExtractedBytes)
			}
			extracted += header.Size

			// When we encounter files that are in nested dirs this takes care of
			// creating parent dirs.
			if err := os.MkdirAll(filepath.Dir(target), 0750); err != nil {
				return err
			}

			outFile, err := os.Create(target)
			if err != nil {
				return err
			}
			if _, err := io.CopyN(outFile, tarReader, header.Size); err != nil {
				if closeErr := outFile.Close(); closeErr != nil {
					return fmt.Errorf("%w (close error: %v)", err, closeErr)
				}
				return err
			}
			if err := outFile.Close(); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unknown type: %s", string(header.Typeflag))
		}
	}
	return nil
}

func validateExtractPath(filePath string, destination string) error {
	destpath := filepath.Join(destination, filePath)
	if !strings.HasPrefix(destpath, filepath.Clean(destination)+string(os.PathSeparator)) {
		return fmt.Errorf("%s: illegal file path", filePath)
	}
	return nil
}

// GetGenericPersister - to return persister
func (l *RemoteProvider) GetGenericPersister() *database.Handler {
	return l.GenericPersister
}

// SetKubeClient - to set meshery kubernetes client
func (l *RemoteProvider) SetKubeClient(client *mesherykube.Client) {
	l.KubeClient = client
}

// GetKubeClient - to get meshery kubernetes client
func (l *RemoteProvider) GetKubeClient() *mesherykube.Client {
	return l.KubeClient
}

// SaveUserCredential - to save a credential for an integration
func (l *RemoteProvider) SaveUserCredential(token string, credential *Credential) (*Credential, error) {
	var createdCredential Credential
	ep, hasCapability := l.endpointForFeature(PersistCredentials)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistCredentials", l.Name())
	}

	_creds, err := json.Marshal(credential)
	if err != nil {
		return nil, err
	}
	bf := bytes.NewBuffer(_creds)
	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	reqCtx, cancelReq := l.connectionRequestContext()
	defer cancelReq()
	cReq, _ := http.NewRequestWithContext(reqCtx, http.MethodPost, remoteProviderURL.String(), bf)

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		return nil, httputil.PreserveProviderResponseMetadata(ErrFetch(err, "Save Credential", statusOf(resp)), err)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			l.Log.Error(err)
		}
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Save Credential"), resp)
	}

	if resp.StatusCode == http.StatusCreated {
		err := json.Unmarshal(bdr, &createdCredential)
		if err != nil {
			return nil, ErrUnmarshal(err, "created credential")
		}
		return &createdCredential, nil
	}

	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to save the credential"), string(bdr), resp.StatusCode), resp)
}

// GetUserCredentials - to get saved credentials
func (l *RemoteProvider) GetUserCredentials(req *http.Request, _ string, page, pageSize int, search, order string) (*CredentialsPage, error) {
	ep, hasCapability := l.endpointForFeature(PersistCredentials)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistCredentials", l.Name())
	}

	remoteProviderURL, err := url.Parse(l.RemoteProviderURL + ep)
	if err != nil {
		return nil, ErrUrlParse(err)
	}
	q := remoteProviderURL.Query()
	q.Add("page", strconv.Itoa(page))
	q.Add("pagesize", strconv.Itoa(pageSize))
	q.Add("search", search)
	q.Add("order", order)

	remoteProviderURL.RawQuery = q.Encode()
	l.Log.Debug("Making request to : ", remoteProviderURL.String())
	cReq, err := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)
	if err != nil {
		return nil, ErrFetch(err, "Credentials Page", http.StatusInternalServerError)
	}
	tokenString, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		return nil, httputil.PreserveProviderResponseMetadata(ErrFetch(err, "Credentials Page", statusOf(resp)), err)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			l.Log.Error(err)
		}
	}()

	bdr, err := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		if err != nil {
			return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("could not retrieve list of credentials: %d (body read error: %w)", resp.StatusCode, err), "", resp.StatusCode), resp)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("could not retrieve list of credentials: %d", resp.StatusCode), string(bdr), resp.StatusCode), resp)
	}
	if err != nil {
		return nil, ErrDataRead(err, "Credentials Page")
	}

	var cp CredentialsPage
	if err = json.Unmarshal(bdr, &cp); err != nil {
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Unmarshal Credentials Page", resp.StatusCode), resp)
	}
	return &cp, nil
}

func (l *RemoteProvider) GetCredentialByID(token string, credentialID core.Uuid) (*Credential, int, error) {
	ep, hasCapability := l.endpointForFeature(PersistCredentials)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, http.StatusForbidden, ErrInvalidCapability("PersistCredentials", l.Name())
	}

	remoteProviderURL, err := url.Parse(fmt.Sprintf("%s%s/%s", l.RemoteProviderURL, ep, credentialID))
	if err != nil {
		return nil, http.StatusInternalServerError, ErrUrlParse(err)
	}
	// Connect and auto-registration read the linked credential while they
	// hold the connection's machine, so a stalled provider must not hold it
	// forever. The deadline stays active until the body has been read.
	reqCtx, cancelReq := l.connectionRequestContext()
	defer cancelReq()
	cReq, err := http.NewRequestWithContext(reqCtx, http.MethodGet, remoteProviderURL.String(), nil)
	if err != nil {
		return nil, http.StatusInternalServerError, ErrFetch(err, "Credential", http.StatusInternalServerError)
	}

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		return nil, httputil.StatusForProviderError(err, http.StatusInternalServerError), httputil.PreserveProviderResponseMetadata(ErrFetch(err, "Credentials Page", statusOf(resp)), err)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			l.Log.Error(err)
		}
	}()

	bdr, err := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		if err != nil {
			return nil, resp.StatusCode, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("could not retrieve credential with id %s (body read error: %w)", credentialID, err), "", resp.StatusCode), resp)
		}
		return nil, resp.StatusCode, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("could not retrieve credential with id %s", credentialID), string(bdr), resp.StatusCode), resp)
	}
	if err != nil {
		return nil, http.StatusInternalServerError, ErrDataRead(err, "Credential")
	}

	var cp Credential
	if err = json.Unmarshal(bdr, &cp); err != nil {
		return nil, http.StatusInternalServerError, withRemoteResponseMetadata(ErrFetch(err, "Unmarshal Credentials Page", resp.StatusCode), resp)
	}
	return &cp, resp.StatusCode, nil
}

// UpdateUserCredential - to update an existing credential
func (l *RemoteProvider) UpdateUserCredential(req *http.Request, credential *Credential) (*Credential, error) {
	ep, hasCapability := l.endpointForFeature(PersistCredentials)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistCredentials", l.Name())
	}
	_creds, err := json.Marshal(credential)
	if err != nil {
		return nil, err
	}
	bf := bytes.NewBuffer(_creds)
	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	cReq, _ := http.NewRequest(http.MethodPut, remoteProviderURL.String(), bf)
	tokenString, _ := l.GetToken(req)
	if err != nil {
		l.Log.Error(ErrGetToken(err))
		return nil, err
	}

	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		return nil, httputil.PreserveProviderResponseMetadata(ErrFetch(err, "Update Credential", statusOf(resp)), err)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			l.Log.Error(err)
		}
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Update Credential"), resp)
	}

	if resp.StatusCode == http.StatusOK {
		var cred Credential
		if err = json.Unmarshal(bdr, &cred); err != nil {
			return nil, err
		}
		return &cred, nil
	}

	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to update the credential"), string(bdr), resp.StatusCode), resp)
}

// DeleteUserCredential - to delete a saved credential
func (l *RemoteProvider) DeleteUserCredential(req *http.Request, credentialID core.Uuid) (*Credential, error) {
	ep, hasCapability := l.endpointForFeature(PersistCredentials)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return nil, ErrInvalidCapability("PersistCredentials", l.Name())
	}

	l.Log.Info("attempting to delete credential from cloud for id: ", credentialID)

	remoteProviderURL, _ := url.Parse(fmt.Sprintf("%s%s", l.RemoteProviderURL, ep))
	q := remoteProviderURL.Query()
	q.Add("credentialId", credentialID.String())
	remoteProviderURL.RawQuery = q.Encode()
	l.Log.Debug("constructed credential url: ", remoteProviderURL.String())
	cReq, _ := http.NewRequest(http.MethodDelete, remoteProviderURL.String(), nil)

	tokenString, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		err = httputil.PreserveProviderResponseMetadata(ErrDelete(err, "Credential: "+credentialID.String(), statusOf(resp)), err)
		l.Log.Error(err)
		return nil, err
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			l.Log.Error(err)
		}
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Credential: "+credentialID.String()), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("credential deleted from remote provider")
		return nil, nil
	}
	err = withRemoteResponseMetadata(ErrDelete(fmt.Errorf("error while deleting credential: %s", bdr), string(bdr), resp.StatusCode), resp)
	l.Log.Error(err)
	return nil, err
}

func (l *RemoteProvider) ShareFilter(req *http.Request) (int, error) {
	ep, hasCapability := l.endpointForFeature(ShareFilters)
	if !hasCapability {
		l.Log.Error(ErrOperationNotAvailable)
		return http.StatusForbidden, ErrInvalidCapability("ShareFilters", l.Name())
	}

	defer func() {
		_ = req.Body.Close()
	}()

	rawURL := fmt.Sprintf("%s%s", l.RemoteProviderURL, ep)
	remoteProviderURL, err := parseAbsoluteHTTPURL(rawURL)
	if err != nil {
		return http.StatusInternalServerError, ErrUrlParse(err)
	}

	bd, err := io.ReadAll(
		io.LimitReader(req.Body, maxShareRequestBodySize+1),
	)
	if err != nil {
		return http.StatusBadRequest, ErrDataRead(err, "Share Filter Request Body")
	}

	if len(bd) > maxShareRequestBodySize {
		return http.StatusRequestEntityTooLarge,
			ErrShareFilter(fmt.Errorf("share filter request body exceeds maximum allowed size of %d bytes", maxShareRequestBodySize))
	}

	bf := bytes.NewReader(bd)
	outboundCtx, cancel := context.WithTimeout(req.Context(), shareRequestTimeout)
	defer cancel()

	cReq, err := http.NewRequestWithContext(
		outboundCtx,
		http.MethodPost,
		remoteProviderURL.String(),
		bf,
	)
	if err != nil {
		return http.StatusInternalServerError,
			ErrDoRequest(err, http.MethodPost, remoteProviderURL.String())
	}

	tokenString, err := l.GetToken(req)
	if err != nil {
		return http.StatusInternalServerError, err
	}

	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return http.StatusInternalServerError, ErrUnreachableRemoteProvider(err)
		}
		return http.StatusInternalServerError, ErrShareFilter(err)
	}

	if resp == nil {
		return http.StatusInternalServerError,
			ErrShareFilter(fmt.Errorf("remote provider returned an empty response"))
	}

	if resp.Body != nil {
		defer func() {
			_ = resp.Body.Close()
		}()
	}

	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, ErrShareFilter(fmt.Errorf("unable to share filter"))
	}

	return resp.StatusCode, nil
}

func (l *RemoteProvider) GetEnvironments(token, page, pageSize, search, order, filter, orgID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistEnvironments)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("Environment", l.Name())
	}

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	q := remoteProviderURL.Query()
	if page != "" {
		q.Set("page", page)
	}
	if pageSize != "" {
		q.Set("pagesize", pageSize)
	}
	if search != "" {
		q.Set("search", search)
	}
	if order != "" {
		q.Set("order", order)
	}
	if filter != "" {
		q.Set("filter", filter)
	}
	if orgID != "" {
		q.Set("orgId", orgID)
	}
	remoteProviderURL.RawQuery = q.Encode()

	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, ErrFetch(err, "Users Data", http.StatusUnauthorized)
	}

	defer func() {
		_ = resp.Body.Close()
	}()

	bd, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Environments"), resp)
	}

	if resp.StatusCode == http.StatusNoContent {
		l.Log.Info("No environments returned from remote provider")
		return emptyCollectionPageResponse(page, "environments")
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("Environments data retrieved from remote provider")
		return bd, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to get environments"), "Environments", resp.StatusCode), resp)
}

// emptyCollectionPageResponse stands in for a 204 from the remote provider.
// EnvironmentPage omits page 0 and an empty list, so the fields are written out.
func emptyCollectionPageResponse(page, collection string) ([]byte, error) {
	pageNumber := 0
	if page != "" {
		parsedPage, err := strconv.Atoi(page)
		if err != nil {
			return nil, ErrPageNumber(err)
		}
		if parsedPage < 0 {
			return nil, ErrPageNumber(fmt.Errorf("page must not be negative: %d", parsedPage))
		}
		pageNumber = parsedPage
	}

	return json.Marshal(map[string]any{
		"page":       pageNumber,
		"pageSize":   0,
		"totalCount": 0,
		collection:   []any{},
	})
}

func (l *RemoteProvider) GetEnvironmentByID(req *http.Request, environmentID, orgID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistEnvironments)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("Environment", l.Name())
	}

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep + "/" + environmentID)
	q := remoteProviderURL.Query()
	if orgID != "" {
		q.Set("orgId", orgID)
	}
	remoteProviderURL.RawQuery = q.Encode()

	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)
	token, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Environment", resp.StatusCode), resp)
	}

	defer func() {
		_ = resp.Body.Close()
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("Environment retrieved from remote provider")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to get environment by ID"), "Environment", resp.StatusCode), resp)
}

func (l *RemoteProvider) SaveEnvironment(req *http.Request, env *environment.EnvironmentPayload, token string, skipTokenCheck bool) ([]byte, error) {

	ep, hasCapability := l.endpointForFeature(PersistEnvironments)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("Environment", l.Name())
	}

	_env, err := json.Marshal(env)
	if err != nil {
		return []byte{}, err
	}
	bf := bytes.NewBuffer(_env)

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	cReq, _ := http.NewRequest(http.MethodPost, remoteProviderURL.String(), bf)
	tokenString := token
	if !skipTokenCheck {
		tokenString, err = l.GetToken(req)
		if err != nil {
			l.Log.Error(ErrGetToken(err))
			return []byte{}, err
		}
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return []byte{}, ErrUnreachableRemoteProvider(err)
		}
		return []byte{}, withRemoteResponseMetadata(ErrFetch(err, "Save Environment", resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	respBf, err := io.ReadAll(resp.Body)
	if err != nil {
		return []byte{}, withRemoteResponseMetadata(ErrDataRead(err, "Save Environment"), resp)
	}

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated {
		return respBf, nil
	}

	return []byte{}, withRemoteResponseMetadata(ErrPost(fmt.Errorf("failed to save the environment"), "Environment", resp.StatusCode), resp)
}

func (l *RemoteProvider) DeleteEnvironment(req *http.Request, environmentID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistEnvironments)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("Environment", l.Name())
	}

	remoteProviderURL, err := url.Parse(l.RemoteProviderURL + ep + "/" + environmentID)
	if err != nil {
		return nil, ErrFetch(err, "Environment", http.StatusInternalServerError)
	}
	cReq, err := http.NewRequestWithContext(req.Context(), http.MethodDelete, remoteProviderURL.String(), nil)
	if err != nil {
		return nil, ErrFetch(err, "Environment", http.StatusInternalServerError)
	}
	token, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, token)
	if resp != nil && resp.Body != nil {
		defer func() {
			_ = resp.Body.Close()
		}()
	}
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Environment", resp.StatusCode), resp)
	}

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		l.Log.Info("Environment deleted from remote provider")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to delete environment"), "Environment", resp.StatusCode), resp)
}

func (l *RemoteProvider) UpdateEnvironment(req *http.Request, env *environment.EnvironmentPayload, environmentID string) (*environment.Environment, error) {
	ep, hasCapability := l.endpointForFeature(PersistEnvironments)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return &environment.Environment{}, ErrInvalidCapability("Environment", l.Name())
	}

	_env, err := json.Marshal(env)
	if err != nil {
		return nil, err
	}
	bf := bytes.NewBuffer(_env)

	remoteProviderURL, err := url.Parse(l.RemoteProviderURL + ep + "/" + environmentID)
	if err != nil {
		return nil, ErrFetch(err, "Environment", http.StatusInternalServerError)
	}
	cReq, err := http.NewRequestWithContext(req.Context(), http.MethodPut, remoteProviderURL.String(), bf)
	if err != nil {
		return nil, ErrFetch(err, "Environment", http.StatusInternalServerError)
	}
	token, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, token)
	if resp != nil && resp.Body != nil {
		defer func() {
			_ = resp.Body.Close()
		}()
	}
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Environment", resp.StatusCode), resp)
	}

	if resp == nil || resp.Body == nil {
		return nil, ErrDataRead(fmt.Errorf("empty response"), "Update Environment")
	}

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Update Environment"), resp)
	}

	if resp.StatusCode == http.StatusOK {
		var environment environment.Environment
		if err = json.Unmarshal(bdr, &environment); err != nil {
			return nil, err
		}
		return &environment, nil
	}

	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to update the environment"), "Environment", resp.StatusCode), resp)
}

func (l *RemoteProvider) AddConnectionToEnvironment(req *http.Request, environmentID string, connectionID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistEnvironments)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("Environment", l.Name())
	}

	remoteProviderURL, err := url.Parse(l.RemoteProviderURL + ep + "/" + url.PathEscape(environmentID) + "/connections/" + url.PathEscape(connectionID))
	if err != nil {
		return nil, ErrFetch(err, "Environment", http.StatusInternalServerError)
	}
	cReq, err := http.NewRequestWithContext(req.Context(), http.MethodPost, remoteProviderURL.String(), nil)
	if err != nil {
		return nil, ErrFetch(err, "Environment", http.StatusInternalServerError)
	}
	token, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, token)
	if resp != nil && resp.Body != nil {
		defer func() {
			_ = resp.Body.Close()
		}()
	}
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Environment", resp.StatusCode), resp)
	}

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		l.Log.Info("Connection added to environment")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to get environments"), "Environment", resp.StatusCode), resp)
}

func (l *RemoteProvider) RemoveConnectionFromEnvironment(req *http.Request, environmentID string, connectionID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistEnvironments)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("Environment", l.Name())
	}

	remoteProviderURL, err := url.Parse(l.RemoteProviderURL + ep + "/" + url.PathEscape(environmentID) + "/connections/" + url.PathEscape(connectionID))
	if err != nil {
		return nil, ErrFetch(err, "Environment", http.StatusInternalServerError)
	}
	cReq, err := http.NewRequestWithContext(req.Context(), http.MethodDelete, remoteProviderURL.String(), nil)
	if err != nil {
		return nil, ErrFetch(err, "Environment", http.StatusInternalServerError)
	}
	token, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, token)
	if resp != nil && resp.Body != nil {
		defer func() {
			_ = resp.Body.Close()
		}()
	}
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Environment", resp.StatusCode), resp)
	}

	if resp == nil || resp.Body == nil {
		return nil, ErrDataRead(fmt.Errorf("empty response"), "response body")
	}

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		l.Log.Info("Connection removed from environment")
		return bdr, nil
	}

	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to unassign connection from environment"), "Environment", resp.StatusCode), resp)
}

func (l *RemoteProvider) GetConnectionsOfEnvironment(req *http.Request, environmentID, page, pageSize, search, order, filter string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistEnvironments)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("Environment", l.Name())
	}

	remoteProviderURL, err := url.Parse(l.RemoteProviderURL + ep + "/" + url.PathEscape(environmentID) + "/connections")
	if err != nil {
		return nil, ErrFetch(err, "Environment", http.StatusInternalServerError)
	}

	q := remoteProviderURL.Query()
	if page != "" {
		q.Set("page", page)
	}
	if pageSize != "" {
		q.Set("pagesize", pageSize)
	}
	if search != "" {
		q.Set("search", search)
	}
	if order != "" {
		q.Set("order", order)
	}
	if filter != "" {
		q.Set("filter", filter)
	}
	remoteProviderURL.RawQuery = q.Encode()

	cReq, err := http.NewRequestWithContext(req.Context(), http.MethodGet, remoteProviderURL.String(), nil)
	if err != nil {
		return nil, ErrFetch(err, "Environment", http.StatusInternalServerError)
	}
	token, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, token)
	if resp != nil && resp.Body != nil {
		defer func() {
			_ = resp.Body.Close()
		}()
	}
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Environment", resp.StatusCode), resp)
	}

	if resp == nil || resp.Body == nil {
		return nil, ErrDataRead(fmt.Errorf("empty response"), "response body")
	}

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusNoContent {
		l.Log.Info("No connections returned for environment")
		return emptyCollectionPageResponse(page, "connections")
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("Connections retrieved from environment")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to get environments"), "Environment", resp.StatusCode), resp)
}

func (l *RemoteProvider) GetOrganizations(token, page, pageSize, search, order, filter string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistOrganizations)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("Organization", l.Name())
	}

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	q := remoteProviderURL.Query()
	if page != "" {
		q.Set("page", page)
	}
	if pageSize != "" {
		q.Set("pagesize", pageSize)
	}
	if search != "" {
		q.Set("search", search)
	}
	if order != "" {
		q.Set("order", order)
	}
	if filter != "" {
		q.Set("filter", filter)
	}
	remoteProviderURL.RawQuery = q.Encode()

	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, ErrFetch(err, "Organization", http.StatusUnauthorized)
	}

	defer func() {
		_ = resp.Body.Close()
	}()

	bd, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Organization"), resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("user data retrieved from remote provider")
		return bd, nil
	}

	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to get organizations"), "Organization", resp.StatusCode), resp)
}

func (l *RemoteProvider) GetWorkspaces(token, page, pageSize, search, order, filter, orgID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistWorkspaces)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("Workspace", l.Name())
	}

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	q := remoteProviderURL.Query()
	if page != "" {
		q.Set("page", page)
	}
	if pageSize != "" {
		q.Set("pagesize", pageSize)
	}
	if search != "" {
		q.Set("search", search)
	}
	if order != "" {
		q.Set("order", order)
	}
	if filter != "" {
		q.Set("filter", filter)
	}
	if orgID != "" {
		q.Set("orgId", orgID)
	}
	remoteProviderURL.RawQuery = q.Encode()

	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, ErrFetch(err, "Users Data", http.StatusUnauthorized)
	}

	defer func() {
		_ = resp.Body.Close()
	}()

	bd, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Workspaces"), resp)
	}

	if resp.StatusCode == http.StatusNoContent {
		l.Log.Info("No workspaces returned from remote provider")
		return emptyWorkspacePageResponse(page)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("Workspaces data retrieved from remote provider")
		return bd, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to get workspaces"), "Workspaces", resp.StatusCode), resp)
}

func emptyWorkspacePageResponse(page string) ([]byte, error) {
	pageNumber := 0
	if page != "" {
		parsedPage, err := strconv.Atoi(page)
		if err != nil {
			return nil, err
		}
		pageNumber = parsedPage
	}

	return json.Marshal(&workspace.WorkspacePage{
		Page:       pageNumber,
		PageSize:   0,
		TotalCount: 0,
		Workspaces: []workspace.AvailableWorkspace{},
	})
}

func (l *RemoteProvider) GetWorkspaceByID(req *http.Request, workspaceID, orgID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistWorkspaces)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("Workspace", l.Name())
	}

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep + "/" + workspaceID)
	q := remoteProviderURL.Query()
	if orgID != "" {
		q.Set("orgId", orgID)
	}
	remoteProviderURL.RawQuery = q.Encode()

	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)
	token, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Workspace", resp.StatusCode), resp)
	}

	defer func() {
		_ = resp.Body.Close()
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK {
		l.Log.Info("Workspace retrieved from remote provider")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to get workspace by ID"), "Workspace", resp.StatusCode), resp)
}

func (l *RemoteProvider) SaveWorkspace(req *http.Request, env *workspace.WorkspacePayload, token string, skipTokenCheck bool) ([]byte, error) {

	ep, hasCapability := l.endpointForFeature(PersistWorkspaces)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte(""), ErrInvalidCapability("Workspace", l.Name())
	}

	_env, err := json.Marshal(env)
	if err != nil {
		return []byte(""), err
	}
	bf := bytes.NewBuffer(_env)

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep)
	cReq, _ := http.NewRequest(http.MethodPost, remoteProviderURL.String(), bf)
	tokenString := token
	if !skipTokenCheck {
		tokenString, err = l.GetToken(req)
		if err != nil {
			l.Log.Error(ErrGetToken(err))
			return []byte(""), err
		}
	}
	resp, err := l.DoRequest(cReq, tokenString)
	if err != nil {
		if resp == nil {
			return []byte(""), ErrUnreachableRemoteProvider(err)
		}
		return []byte(""), withRemoteResponseMetadata(ErrFetch(err, "Save Workspace", resp.StatusCode), resp)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bfResp, err := io.ReadAll(resp.Body)
	if err != nil {
		return []byte(""), withRemoteResponseMetadata(ErrDataRead(err, "Save Workspace"), resp)
	}

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated {
		return bfResp, nil
	}

	return []byte(""), withRemoteResponseMetadata(ErrPost(fmt.Errorf("failed to save the workspace"), "Workspace", resp.StatusCode), resp)
}

func (l *RemoteProvider) DeleteWorkspace(req *http.Request, workspaceID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistWorkspaces)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("Workspace", l.Name())
	}

	remoteProviderURL, err := url.Parse(l.RemoteProviderURL + ep + "/" + workspaceID)
	if err != nil {
		return nil, ErrFetch(err, "Workspace", http.StatusInternalServerError)
	}
	cReq, err := http.NewRequestWithContext(req.Context(), http.MethodDelete, remoteProviderURL.String(), nil)
	if err != nil {
		return nil, ErrFetch(err, "Workspace", http.StatusInternalServerError)
	}
	token, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, token)
	if resp != nil && resp.Body != nil {
		defer func() {
			_ = resp.Body.Close()
		}()
	}
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Workspace", resp.StatusCode), resp)
	}

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		l.Log.Info("Workspace deleted from remote provider")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to delete workspace"), "Workspace", resp.StatusCode), resp)
}

func (l *RemoteProvider) UpdateWorkspace(req *http.Request, env *workspace.WorkspaceUpdatePayload, workspaceID string) (*workspace.Workspace, error) {
	ep, hasCapability := l.endpointForFeature(PersistWorkspaces)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return &workspace.Workspace{}, ErrInvalidCapability("Workspace", l.Name())
	}

	_env, err := json.Marshal(env)
	if err != nil {
		return nil, err
	}
	bf := bytes.NewBuffer(_env)

	remoteProviderURL, err := url.Parse(l.RemoteProviderURL + ep + "/" + workspaceID)
	if err != nil {
		return nil, ErrFetch(err, "Workspace", http.StatusInternalServerError)
	}
	cReq, err := http.NewRequestWithContext(req.Context(), http.MethodPut, remoteProviderURL.String(), bf)
	if err != nil {
		return nil, ErrFetch(err, "Workspace", http.StatusInternalServerError)
	}
	token, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, token)
	if resp != nil && resp.Body != nil {
		defer func() {
			_ = resp.Body.Close()
		}()
	}
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Workspace", resp.StatusCode), resp)
	}

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, withRemoteResponseMetadata(ErrDataRead(err, "Update Workspace"), resp)
	}

	if resp.StatusCode == http.StatusOK {
		var workspace workspace.Workspace
		if err = json.Unmarshal(bdr, &workspace); err != nil {
			return nil, err
		}
		return &workspace, nil
	}

	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to update the workspace"), "Workspace", resp.StatusCode), resp)
}

func (l *RemoteProvider) AddEnvironmentToWorkspace(req *http.Request, workspaceID string, environmentID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistWorkspaces)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("Workspace", l.Name())
	}

	remoteProviderURL, err := url.Parse(l.RemoteProviderURL + ep + "/" + workspaceID + "/environments/" + environmentID)
	if err != nil {
		return nil, ErrFetch(err, "Workspace", http.StatusInternalServerError)
	}
	cReq, err := http.NewRequestWithContext(req.Context(), http.MethodPost, remoteProviderURL.String(), nil)
	if err != nil {
		return nil, ErrFetch(err, "Workspace", http.StatusInternalServerError)
	}
	token, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, token)
	if resp != nil && resp.Body != nil {
		defer func() {
			_ = resp.Body.Close()
		}()
	}
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Workspace", resp.StatusCode), resp)
	}

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		l.Log.Info("Environment added to workspace")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to add environment to workspace"), "Workspace", resp.StatusCode), resp)
}

func (l *RemoteProvider) RemoveEnvironmentFromWorkspace(req *http.Request, workspaceID string, environmentID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistWorkspaces)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("Workspace", l.Name())
	}

	remoteProviderURL, err := url.Parse(l.RemoteProviderURL + ep + "/" + workspaceID + "/environments/" + environmentID)
	if err != nil {
		return nil, ErrFetch(err, "Workspace", http.StatusInternalServerError)
	}
	cReq, err := http.NewRequestWithContext(req.Context(), http.MethodDelete, remoteProviderURL.String(), nil)
	if err != nil {
		return nil, ErrFetch(err, "Workspace", http.StatusInternalServerError)
	}
	token, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, token)
	if resp != nil && resp.Body != nil {
		defer func() {
			_ = resp.Body.Close()
		}()
	}
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Workspace", resp.StatusCode), resp)
	}

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		l.Log.Info("Environment removed from workspace")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to unassign environment from workspace"), "Workspace", resp.StatusCode), resp)
}

func (l *RemoteProvider) GetEnvironmentsOfWorkspace(req *http.Request, workspaceID, page, pageSize, search, order, filter string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistWorkspaces)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("Workspace", l.Name())
	}

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep + "/" + workspaceID + "/environments")

	q := remoteProviderURL.Query()
	if page != "" {
		q.Set("page", page)
	}
	if pageSize != "" {
		q.Set("pagesize", pageSize)
	}
	if search != "" {
		q.Set("search", search)
	}
	if order != "" {
		q.Set("order", order)
	}
	if filter != "" {
		q.Set("filter", filter)
	}
	remoteProviderURL.RawQuery = q.Encode()

	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)
	token, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		return nil, httputil.PreserveProviderResponseMetadata(ErrFetch(err, "Workspace", statusOf(resp)), err)
	}

	defer func() {
		_ = resp.Body.Close()
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		l.Log.Info("Environments retrieved from workspace")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to get environments of workspace"), "Workspace", resp.StatusCode), resp)
}

func (l *RemoteProvider) AddDesignToWorkspace(req *http.Request, workspaceID string, designId string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistWorkspaces)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("Workspace", l.Name())
	}

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep + "/" + workspaceID + "/designs/" + designId)
	cReq, _ := http.NewRequest(http.MethodPost, remoteProviderURL.String(), nil)
	token, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}
	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		return nil, httputil.PreserveProviderResponseMetadata(ErrFetch(err, "Workspace", statusOf(resp)), err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		l.Log.Info("Design added to workspace")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to add design to workspace"), "Workspace", resp.StatusCode), resp)
}

func (l *RemoteProvider) GetDesignsOfWorkspace(req *http.Request, workspaceID, page, pageSize, search, order, filter string, visibility []string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistWorkspaces)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("Workspace", l.Name())
	}

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep + "/" + workspaceID + "/designs")

	q := remoteProviderURL.Query()
	if page != "" {
		q.Set("page", page)
	}
	if pageSize != "" {
		q.Set("pagesize", pageSize)
	}
	if search != "" {
		q.Set("search", search)
	}
	if order != "" {
		q.Set("order", order)
	}
	if filter != "" {
		q.Set("filter", filter)
	}
	if len(visibility) > 0 {
		for _, v := range visibility {
			q.Add("visibility", v)
		}
	}
	remoteProviderURL.RawQuery = q.Encode()

	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)
	token, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}
	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		return nil, httputil.PreserveProviderResponseMetadata(ErrFetch(err, "Workspace", statusOf(resp)), err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		l.Log.Info("Designs retrieved from workspace")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to get designs of workspace"), "Workspace", resp.StatusCode), resp)
}

func (l *RemoteProvider) RemoveDesignFromWorkspace(req *http.Request, workspaceID string, designID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistWorkspaces)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("Workspace", l.Name())
	}

	remoteProviderURL, err := url.Parse(l.RemoteProviderURL + ep + "/" + workspaceID + "/designs/" + designID)
	if err != nil {
		return nil, ErrFetch(err, "Workspace", http.StatusInternalServerError)
	}
	cReq, err := http.NewRequestWithContext(req.Context(), http.MethodDelete, remoteProviderURL.String(), nil)
	if err != nil {
		return nil, ErrFetch(err, "Workspace", http.StatusInternalServerError)
	}
	token, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, token)
	if resp != nil && resp.Body != nil {
		defer func() {
			_ = resp.Body.Close()
		}()
	}
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Workspace", resp.StatusCode), resp)
	}

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		l.Log.Info("Design removed from workspace")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to remove design from workspace"), "Workspace", resp.StatusCode), resp)
}

func (l *RemoteProvider) GetViewsOfWorkspace(req *http.Request, workspaceID, page, pageSize, search, order, filter string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistWorkspaces)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("Workspace", l.Name())
	}

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep + "/" + workspaceID + "/views")

	q := remoteProviderURL.Query()
	if page != "" {
		q.Set("page", page)
	}
	if pageSize != "" {
		q.Set("pagesize", pageSize)
	}
	if search != "" {
		q.Set("search", search)
	}
	if order != "" {
		q.Set("order", order)
	}
	if filter != "" {
		q.Set("filter", filter)
	}
	remoteProviderURL.RawQuery = q.Encode()

	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)
	token, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Workspace", resp.StatusCode), resp)
	}

	defer func() {
		_ = resp.Body.Close()
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		l.Log.Info("Views retrieved from workspace")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to get views of workspace"), "Workspace", resp.StatusCode), resp)
}

func (l *RemoteProvider) AddViewToWorkspace(req *http.Request, workspaceID string, viewID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistWorkspaces)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("Workspace", l.Name())
	}

	remoteProviderURL, err := url.Parse(l.RemoteProviderURL + ep + "/" + workspaceID + "/views/" + viewID)
	if err != nil {
		return nil, ErrFetch(err, "Workspace", http.StatusInternalServerError)
	}
	cReq, err := http.NewRequestWithContext(req.Context(), http.MethodPost, remoteProviderURL.String(), nil)
	if err != nil {
		return nil, ErrFetch(err, "Workspace", http.StatusInternalServerError)
	}
	token, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, token)
	if resp != nil && resp.Body != nil {
		defer func() {
			_ = resp.Body.Close()
		}()
	}
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Workspace", resp.StatusCode), resp)
	}

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		l.Log.Info("View added to workspace")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to add view to workspace"), "Workspace", resp.StatusCode), resp)
}

func (l *RemoteProvider) RemoveViewFromWorkspace(req *http.Request, workspaceID string, viewID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistWorkspaces)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("Workspace", l.Name())
	}

	remoteProviderURL, err := url.Parse(l.RemoteProviderURL + ep + "/" + workspaceID + "/views/" + viewID)
	if err != nil {
		return nil, ErrFetch(err, "Workspace", http.StatusInternalServerError)
	}
	cReq, err := http.NewRequestWithContext(req.Context(), http.MethodDelete, remoteProviderURL.String(), nil)
	if err != nil {
		return nil, ErrFetch(err, "Workspace", http.StatusInternalServerError)
	}
	token, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, token)
	if resp != nil && resp.Body != nil {
		defer func() {
			_ = resp.Body.Close()
		}()
	}
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Workspace", resp.StatusCode), resp)
	}

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		l.Log.Info("View removed from workspace")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to remove view from workspace"), "Workspace", resp.StatusCode), resp)
}

func (l *RemoteProvider) GetTeamsOfWorkspace(req *http.Request, workspaceID, page, pageSize, search, order, filter string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistWorkspaces)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("Workspace", l.Name())
	}

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep + "/" + workspaceID + "/teams")

	q := remoteProviderURL.Query()
	if page != "" {
		q.Set("page", page)
	}
	if pageSize != "" {
		q.Set("pagesize", pageSize)
	}
	if search != "" {
		q.Set("search", search)
	}
	if order != "" {
		q.Set("order", order)
	}
	if filter != "" {
		q.Set("filter", filter)
	}
	remoteProviderURL.RawQuery = q.Encode()

	cReq, _ := http.NewRequest(http.MethodGet, remoteProviderURL.String(), nil)
	token, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Workspace", resp.StatusCode), resp)
	}

	defer func() {
		_ = resp.Body.Close()
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		l.Log.Info("Teams retrieved from workspace")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to get teams of workspace"), "Workspace", resp.StatusCode), resp)
}

func (l *RemoteProvider) AddTeamToWorkspace(req *http.Request, workspaceID string, teamID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistWorkspaces)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("Workspace", l.Name())
	}

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep + "/" + workspaceID + "/teams/" + teamID)
	cReq, _ := http.NewRequest(http.MethodPost, remoteProviderURL.String(), nil)
	token, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Workspace", resp.StatusCode), resp)
	}

	defer func() {
		_ = resp.Body.Close()
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		l.Log.Info("Team added to workspace")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to add team to workspace"), "Workspace", resp.StatusCode), resp)
}

func (l *RemoteProvider) RemoveTeamFromWorkspace(req *http.Request, workspaceID string, teamID string) ([]byte, error) {
	ep, hasCapability := l.endpointForFeature(PersistWorkspaces)
	if !hasCapability {
		l.Log.Warn(ErrOperationNotAvailable)

		return []byte{}, ErrInvalidCapability("Workspace", l.Name())
	}

	remoteProviderURL, _ := url.Parse(l.RemoteProviderURL + ep + "/" + workspaceID + "/teams/" + teamID)
	cReq, _ := http.NewRequest(http.MethodDelete, remoteProviderURL.String(), nil)
	token, err := l.GetToken(req)
	if err != nil {
		return nil, err
	}

	resp, err := l.DoRequest(cReq, token)
	if err != nil {
		if resp == nil {
			return nil, ErrUnreachableRemoteProvider(err)
		}
		return nil, withRemoteResponseMetadata(ErrFetch(err, "Workspace", resp.StatusCode), resp)
	}

	defer func() {
		_ = resp.Body.Close()
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		readErr := ErrDataRead(err, "response body")
		l.Log.Error(readErr)
		return nil, withRemoteResponseMetadata(readErr, resp)
	}

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		l.Log.Info("Team removed from workspace")
		return bdr, nil
	}
	return nil, withRemoteResponseMetadata(ErrFetch(fmt.Errorf("failed to remove team from workspace"), "Workspace", resp.StatusCode), resp)
}
