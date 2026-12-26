package models

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/broker"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta3/environment"
	perfprofile "github.com/meshery/schemas/models/v1beta3/performance_profile"
	workspace "github.com/meshery/schemas/models/v1beta3/workspace"
)

// ContextKey is a custom type for setting context key
type ContextKey string

// ExtensionInput - input for a plugin
type ExtensionInput struct {
	DBHandler       *database.Handler
	MeshSyncChannel chan struct{}
	Logger          logger.Handler
	BrokerConn      broker.Handler
}

// Router describes the HTTP handler and path used to serve a plugin's endpoint.
type Router struct {
	HTTPHandler http.Handler
	Path        string
}

// ExtensionOutput - output for a plugin
type ExtensionOutput struct {
	Router *Router
}

// ProviderType - for representing provider types
type ProviderType string

// ProviderProperties represents the structure of properties that a provider has
type ProviderProperties struct {
	ProviderType        ProviderType      `json:"providerType,omitempty"`
	PackageVersion      string            `json:"packageVersion,omitempty"`
	PackageURL          string            `json:"packageUrl,omitempty"`
	ProviderName        string            `json:"providerName,omitempty"`
	ProviderDescription []string          `json:"providerDescription,omitempty"`
	ProviderURL         string            `json:"providerUrl,omitempty"`
	Extensions          Extensions        `json:"extensions,omitempty"`
	Capabilities        Capabilities      `json:"capabilities,omitempty"`
	RestrictedAccess    RestrictedAccess  `json:"restrictedAccess,omitempty"`
	Redirects           map[string]string `json:"redirects,omitempty"`
}

type Adapters struct {
	Istio   bool `json:"istio,omitempty"`
	Citrix  bool `json:"citrix,omitempty"`
	Consul  bool `json:"consul,omitempty"`
	Cilium  bool `json:"cilium,omitempty"`
	AppMesh bool `json:"appMesh,omitempty"`
	Kuma    bool `json:"kuma,omitempty"`
	Linkerd bool `json:"linkerd,omitempty"`
	Nginx   bool `json:"nginx,omitempty"`
	NSM     bool `json:"nsm,omitempty"`
}

type Configuration struct {
	Designs      bool `json:"designs,omitempty"`
	Applications bool `json:"applications,omitempty"`
	Filters      bool `json:"filters,omitempty"`
}

type NavigatorComponents struct {
	Dashboard     bool          `json:"dashboard,omitempty"`
	Performance   bool          `json:"performance,omitempty"`
	Conformance   bool          `json:"conformance,omitempty"`
	Extensions    bool          `json:"extensions,omitempty"`
	Toggler       bool          `json:"toggler,omitempty"`
	Help          bool          `json:"help,omitempty"`
	Lifecycle     Adapters      `json:"lifecycle,omitempty"`
	Configuration Configuration `json:"configuration,omitempty"`
}

type HeaderComponents struct {
	ContextSwitcher bool `json:"contextSwitcher,omitempty"`
	Settings        bool `json:"settings,omitempty"`
	Notifications   bool `json:"notifications,omitempty"`
	Profile         bool `json:"profile,omitempty"` // todo: account can have other structs, if needed needs to expand
}

type MesheryUICapabilities struct {
	Navigator NavigatorComponents `json:"navigator,omitempty"`
	Header    HeaderComponents    `json:"header,omitempty"`
}

type RestrictedAccess struct {
	IsMesheryUIRestricted bool                  `json:"isMesheryUIRestricted"`
	AllowedComponents     MesheryUICapabilities `json:"allowedComponents,omitempty"`
}

// Extensions defines the UI extension points
type Extensions struct {
	Navigator    NavigatorExtensions    `json:"navigator,omitempty"`
	UserPrefs    UserPrefsExtensions    `json:"userPrefs,omitempty"`
	GraphQL      GraphQLExtensions      `json:"graphql,omitempty"`
	Account      AccountExtensions      `json:"account,omitempty"`
	Collaborator CollaboratorExtensions `json:"collaborator,omitempty"`
}

// NavigatorExtensions is a collection of NavigatorExtension
type NavigatorExtensions []NavigatorExtension

// UserPrefsExtensions is a collection of UserPrefsExtension
type UserPrefsExtensions []UserPrefsExtension

// GraphQLExtensions is a collection of GraphQLExtension endpoints
type GraphQLExtensions []GraphQLExtension

// AccountExtensions is a collection of AccountExtension
type AccountExtensions []AccountExtension

// CollaboratorExtensions is a collection of CollaboratorExtension
type CollaboratorExtensions []CollaboratorExtension

// GraphQLExtension describes the graphql server extension point in the backend
type GraphQLExtension struct {
	Component string `json:"component,omitempty"`
	Path      string `json:"path,omitempty"`
	Type      string `json:"type,omitempty"`
}

type DesignerComponents struct {
	Design      bool `json:"design,omitempty"`
	Application bool `json:"application,omitempty"`
	Filter      bool `json:"filter,omitempty"`
	Save        bool `json:"save,omitempty"`
	New         bool `json:"new,omitempty"`
	SaveAs      bool `json:"saveAs,omitempty"`
	Validate    bool `json:"validate,omitempty"`
	Deploy      bool `json:"deploy,omitempty"`
	Undeploy    bool `json:"unDeploy,omitempty"`
}

type MeshMapComponentSet struct {
	Designer   DesignerComponents `json:"designer,omitempty"`
	Visualizer bool               `json:"visualizer,omitempty"` // todo: create a component set for visualizer
}

// NavigatorExtension describes the Navigator extension point in the UI
type NavigatorExtension struct {
	Title           string              `json:"title,omitempty"`
	OnClickCallback int                 `json:"onClickCallback,omitempty"`
	Href            Href                `json:"href,omitempty"`
	Component       string              `json:"component,omitempty"`
	Icon            string              `json:"icon,omitempty"`
	Link            *bool               `json:"link,omitempty"`
	Show            *bool               `json:"show,omitempty"`
	Children        NavigatorExtensions `json:"children,omitempty"`
	Type            string              `json:"type,omitempty"`
	AllowedTo       MeshMapComponentSet `json:"allowedTo,omitempty"`
	IsBeta          *bool               `json:"isBeta,omitempty"`
}

// AccountExtension describes the Account extension point in the UI
type AccountExtension struct {
	Title           string            `json:"title,omitempty"`
	OnClickCallback int               `json:"onClickCallback,omitempty"`
	Href            Href              `json:"href,omitempty"`
	Component       string            `json:"component,omitempty"`
	Link            *bool             `json:"link,omitempty"`
	Show            *bool             `json:"show,omitempty"`
	Children        AccountExtensions `json:"children,omitempty"`
	Type            string            `json:"type,omitempty"`
}

// UserPrefsExtension describes the user preference extension point in the UI
type UserPrefsExtension struct {
	Component string `json:"component,omitempty"`
	Type      string `json:"type,omitempty"`
}

// CollaboratorExtension is the struct for collaborators extension
type CollaboratorExtension struct {
	Component string `json:"component,omitempty"`
	Type      string `json:"type,omitempty"`
}

// Href describes a link along with its type
type Href struct {
	URI      string `json:"uri,omitempty"`
	External *bool  `json:"external,omitempty"`
}

// Capabilities is the collection of capability
type Capabilities []Capability

// Capability is a capability of Provider indicating whether a feature is present
type Capability struct {
	Feature  Feature `json:"feature,omitempty"`
	Endpoint string  `json:"endpoint,omitempty"`
}

// K8sContextPersistResponse - struct of response sent by provider when requested to persist k8s config
type K8sContextPersistResponse struct {
	K8sContext K8sContext `json:"k8sContext,omitempty"`
	Inserted   bool       `json:"inserted,omitempty"`
}

type ExtensionProxyResponse struct {
	Body       []byte `json:"body,omitempty"`
	StatusCode int    `json:"statusCode,omitempty"`
}

// Feature is a type to store the features of the provider
type Feature string

const (
	// SyncPrefs indicates the Preference Synchronization feature
	SyncPrefs Feature = "sync-prefs" // /user/preferences

	PersistResults Feature = "persist-results" // /results

	PersistResult Feature = "persist-result" // /result

	// PersistSMIResults Feature = "persist-smi-results" // /smi/results

	PersistSMIResults Feature = "persist-smi-results" // /smi/results

	PersistMetrics Feature = "persist-metrics" // /result/metrics

	PersistEvents    Feature = "persist-events"
	GetEvents        Feature = "get-events"     // /events
	GetEventsSummary Feature = "events-summary" // /events/summary

	PersistSMPTestProfile Feature = "persist-smp-test-profile" // /user/test-config

	PersistMesheryPatterns Feature = "persist-meshery-patterns" // /patterns

	PersistMesheryPatternResources Feature = "persist-meshery-pattern-resources" // /patterns/resources

	PersistMesheryFilters Feature = "persist-meshery-filters" // /filter

	PersistMesheryApplications Feature = "persist-meshery-applications" // /applications

	PersistPerformanceProfiles Feature = "persist-performance-profiles" // /user/performance/profile

	PersistSchedules Feature = "persist-schedules" // /user/schedules

	MesheryPatternsCatalog Feature = "meshery-patterns-catalog" // /patterns/catalog

	MesheryFiltersCatalog Feature = "meshery-filters-catalog" // /filters/catalog

	CloneMesheryPatterns Feature = "clone-meshery-patterns" // /patterns/clone

	CloneMesheryFilters Feature = "clone-meshery-filters" // /filters/clone

	ShareDesigns Feature = "share-designs"

	ShareFilters Feature = "share-filters"

	PersistConnection Feature = "persist-connection"

	PersistCredentials Feature = "persist-credentials"

	UsersProfile Feature = "users-profile"

	UsersIdentity Feature = "users-identity"

	UsersKeys Feature = "users-keys"

	PersistOrganizations Feature = "organizations"

	PersistEnvironments Feature = "environments"

	PersistWorkspaces Feature = "workspaces"

	PersistAnonymousUser Feature = "persist-anonymous-user"
)

// ProviderStatusKind reports the availability of a provider as observed by
// the server-side availability checker. It is emitted as the `status` field of
// ProviderStatusEvent on the /api/providers/stream SSE channel so the UI can
// distinguish "probe in flight" from "remote is unreachable".
type ProviderStatusKind string

const (
	// ProviderStatusChecking - availability probe is in flight; the UI should
	// render the entry but defer interaction until a terminal status arrives.
	ProviderStatusChecking ProviderStatusKind = "checking"
	// ProviderStatusOnline - the provider responded successfully to its
	// capability probe (or, for the local provider, is implicitly available).
	ProviderStatusOnline ProviderStatusKind = "online"
	// ProviderStatusOffline - the provider's capability probe failed after
	// the bounded retries; the entry should render in the offline section.
	ProviderStatusOffline ProviderStatusKind = "offline"
)

// ProviderStatusEvent is the per-provider availability snapshot broadcast by
// ProviderTracker. It carries the same ProviderProperties shape the legacy
// /api/providers endpoint returns so existing UI fields keep working, plus
// the registration Key and the new Status / Error markers required for the
// streaming chooser.
type ProviderStatusEvent struct {
	Key        string             `json:"key"`
	Status     ProviderStatusKind `json:"status"`
	Properties ProviderProperties `json:"properties"`
	Error      string             `json:"error,omitempty"`
}

const (
	// LocalProviderType - represents local providers
	LocalProviderType ProviderType = "local"

	// RemoteProviderType - represents cloud providers
	RemoteProviderType ProviderType = "remote"

	// ProviderCtxKey is the context key for persisting provider to context
	ProviderCtxKey ContextKey = "provider"

	// TokenCtxKey is the context key for persisting token to context
	TokenCtxKey ContextKey = "token"

	// UserCtxKey is the context key for persisting user to context
	UserCtxKey ContextKey = "user"

	// UserIDCtxKey is the context key for persisting userID to context
	UserIDCtxKey ContextKey = "user_id"

	// UserPrefsCtxKey is the context key for persisting user preferences to context
	PerfObjCtxKey ContextKey = "perf_obj"

	KubeClustersKey   ContextKey = "kubeclusters"
	AllKubeClusterKey ContextKey = "allkubeclusters"

	// MesheryControllerHandlersKey is retired. Nothing ever populated it, so the
	// one reader - the changeOperatorStatus resolver - always read a nil map and
	// called Deploy/Undeploy on a nil controller interface. Operator lifecycle
	// now goes through the connection's MesheryControllersHelper, which is what
	// holds the resolved Helm chart version; a context key that looks like a
	// handler source but is never filled is how that was missed. Do not
	// reintroduce it.
	MeshSyncDataHandlersKey ContextKey = "meshsyncdatahandlerskey"

	RegistryManagerKey ContextKey = "registrymanagerkey"

	HandlerKey               ContextKey = "handlerkey"
	SystemIDKey              ContextKey = "systemidKey"
	MesheryServerURL         ContextKey = "mesheryserverurl"
	MesheryServerCallbackURL ContextKey = "mesheryservercallbackurl"
)

// IsSupported returns true if the given feature is listed as one of
// the capabilities of the provider
func (caps Capabilities) IsSupported(feature Feature) bool {
	for _, cap := range caps {
		if feature == cap.Feature {
			return true
		}
	}

	return false
}

// GetEndpointForFeature returns the endpoint for the given feature
//
// Existence of a feature DOES NOT guarantee that the endpoint would be a not empty
// string as some of the features may not require an endpoint
func (caps Capabilities) GetEndpointForFeature(feature Feature) (string, bool) {
	for _, cap := range caps {
		if feature == cap.Feature {
			return cap.Endpoint, true
		}
	}

	return "", false
}

// NormalizeProviderName collapses casing variants of the built-in local
// provider to its canonical name. Both the canonical name ("Local") and the
// legacy alias ("None") are matched case-insensitively, so "local", "LOCAL",
// "none", "NONE", and stale "None" cookies all resolve to "Local". Any other
// input — including remote provider names like "Meshery" or "Digital Ocean", whose
// canonical casing originates from the remote /capabilities response — is
// returned unchanged. This is the single source of truth for the rename;
// call it once at the request edge (resolveProviderName) rather than
// scattering equivalent checks across handlers.
func NormalizeProviderName(name string) string {
	if strings.EqualFold(name, LocalProviderName) ||
		strings.EqualFold(name, LocalProviderLegacyAlias) {
		return LocalProviderName
	}
	return name
}

// NormalizeRemoteProviderURL canonicalizes a remote provider base URL by
// trimming surrounding whitespace and literal trailing slashes (preserving
// percent-encoded slashes such as %2F), lowercasing scheme and host, stripping
// default ports (:80 for http, :443 for https), and dropping query strings
// (including bare trailing '?') and fragments.
func NormalizeRemoteProviderURL(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if u, err := url.Parse(trimmed); err == nil && u.Scheme != "" && u.Host != "" {
		u.Scheme = strings.ToLower(u.Scheme)
		host := strings.ToLower(u.Hostname())
		port := u.Port()
		if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
			port = ""
		}
		if port != "" {
			u.Host = net.JoinHostPort(host, port)
		} else if strings.Contains(host, ":") {
			u.Host = "[" + host + "]"
		} else {
			u.Host = host
		}
		u.RawQuery = ""
		u.ForceQuery = false
		u.Fragment = ""
		escapedPath := strings.TrimRight(u.EscapedPath(), "/")
		if unescaped, err := url.PathUnescape(escapedPath); err == nil {
			u.Path = unescaped
			if escapedPath == unescaped {
				u.RawPath = ""
			} else {
				u.RawPath = escapedPath
			}
		} else {
			u.Path = strings.TrimRight(u.Path, "/")
		}
		return u.String()
	}
	return trimmed
}

func matchesProviderAddress(candidate string, addresses ...string) bool {
	// Normalize away surrounding whitespace, trailing slashes, default ports,
	// and query/fragment suffixes so a configured "https://cloud.meshery.io/"
	// or "https://cloud.meshery.io:443" still matches a stored ProviderURL of
	// "https://cloud.meshery.io" (and vice versa).
	candidate = strings.TrimRight(strings.TrimSpace(candidate), "/")
	if candidate == "" {
		return false
	}
	normCandidate := NormalizeRemoteProviderURL(candidate)
	for _, address := range addresses {
		address = strings.TrimRight(strings.TrimSpace(address), "/")
		if address == "" {
			continue
		}
		if strings.EqualFold(candidate, address) {
			return true
		}
		normAddress := NormalizeRemoteProviderURL(address)
		if normCandidate != "" && strings.EqualFold(normCandidate, normAddress) {
			return true
		}
		if parsed, err := url.Parse(normAddress); err == nil && parsed.Host != "" && strings.EqualFold(candidate, parsed.Host) {
			return true
		}
		if parsed, err := url.Parse(address); err == nil && parsed.Host != "" && strings.EqualFold(candidate, parsed.Host) {
			return true
		}
	}
	return false
}

// UnregisteredEnforcedProviderRemedy is ErrUnregisteredEnforcedProvider's
// remedy, appended to the handler log lines that report a PROVIDER naming no
// registered provider. errorutil exports only text written as a string literal
// in the errors.New call, so the remedy lives there and is read back here; a
// test keeps it naming the variables the server reads.
var UnregisteredEnforcedProviderRemedy = errors.GetRemedy(ErrUnregisteredEnforcedProvider(""))

// RestrictToEnforcedProvider drops every registration except the given map
// key. Used at boot when PROVIDER is set so the Local Provider and any other
// remotes are not addressable. No-op when enforcedKey is empty or is not in
// the map (the caller is expected to fail closed in that case).
func RestrictToEnforcedProvider(provs map[string]Provider, enforcedKey string) {
	if enforcedKey == "" {
		return
	}
	if _, ok := provs[enforcedKey]; !ok {
		return
	}
	for key := range provs {
		if key != enforcedKey {
			delete(provs, key)
		}
	}
}

// ResolveProviderKey maps a caller-facing provider identifier to the
// registration-map key Meshery uses internally for routing. It accepts the
// canonical local name/legacy alias, an existing map key, a remote
// providerName published from /capabilities, or the remote URL/host.
//
// It reports no match for a providerName, or an advertised URL, that more than
// one registration shares: the value identifies none of them, and routing to
// whichever one map iteration reached first would send the user to a host
// chosen at random.
func ResolveProviderKey(provider string, supportedProviders map[string]Provider) (string, bool) {
	keys := matchProviderKeys(NormalizeProviderName(strings.TrimSpace(provider)), supportedProviders)
	if len(keys) != 1 {
		return "", false
	}
	return keys[0], true
}

// isNilProviderValue reports whether a provider interface contains a nil pointer.
func isNilProviderValue(provider Provider) bool {
	if provider == nil {
		return true
	}
	value := reflect.ValueOf(provider)
	return value.Kind() == reflect.Pointer && value.IsNil()
}

// matchProviderKeys returns, sorted, the registration keys provider names. After
// an exact map-key lookup, it tries four tiers and the first with any match
// decides: a case-sensitive path match against the normalized configured base
// URL (scheme and host lowercased; default ports, queries, fragments, and
// literal trailing slashes stripped), a case-insensitive map key or
// normalized/host match against the configured base URL, the URL a remote's
// capabilities advertise (or its host), then a published providerName. So a
// normalized configured URL with exact path case wins over a case-insensitive
// match, a configured address wins over another remote advertising it, and
// either wins over a name. A tier can match several registrations: remotes can
// advertise one URL or publish one name, and with
// PROVIDER_CAPABILITIES_FILEPATH set every remote loads the same file and so
// publishes its providerName. Callers treat more than one key as naming none of
// them.
func matchProviderKeys(provider string, supportedProviders map[string]Provider) []string {
	if provider == "" {
		return nil
	}
	if p, ok := supportedProviders[provider]; ok && !isNilProviderValue(p) {
		return []string{provider}
	}
	trimmedCandidate := NormalizeRemoteProviderURL(provider)
	var configuredExact, configured, advertised, named []string
	for key, p := range supportedProviders {
		if isNilProviderValue(p) {
			continue
		}
		props := p.GetProviderProperties()
		configuredURL, advertisedURL := remoteAddresses(p)
		trimmedConfigured := NormalizeRemoteProviderURL(configuredURL)
		switch {
		case trimmedCandidate != "" && trimmedConfigured == trimmedCandidate:
			configuredExact = append(configuredExact, key)
		case strings.EqualFold(provider, key) || matchesProviderAddress(provider, configuredURL):
			configured = append(configured, key)
		case matchesProviderAddress(provider, advertisedURL):
			advertised = append(advertised, key)
		case strings.EqualFold(provider, props.ProviderName) || strings.EqualFold(provider, p.Name()):
			named = append(named, key)
		}
	}
	return firstMatchTier(configuredExact, configured, advertised, named)
}

// firstMatchTier returns, sorted, the first of tiers that holds any key. Both
// the cached match and the boot probe rank their matches through it, so a
// PROVIDER resolves to the same remote before and after the capabilities load.
func firstMatchTier(tiers ...[]string) []string {
	for _, keys := range tiers {
		if len(keys) > 0 {
			sort.Strings(keys)
			return keys
		}
	}
	return nil
}

// ResolveProviderKeyWithProbe is the boot-time resolver for PROVIDER. Remotes
// are registered under a stable internal key (usually URL host) before their
// /capabilities probe lands, so a canonical remote name such as "Meshery" may
// need one bounded probe round to discover which key publishes it.
//
// It first tries the probe-less match and only fans out when nothing matches,
// so a key or URL returns immediately and never probes. When a probe is
// required, every registered remote is probed in parallel with a per-remote 15s
// timeout, and the result waits for every probe: a name is pinned only when
// exactly one remote that answers publishes it, which an early answer cannot
// show. A remote whose probe fails is left out of the match, so a listed remote
// that is down at startup neither stops the boot nor keeps another remote that
// publishes the name from being pinned; a URL never probes, so it is what ties
// sign-in to one remote. Nothing falls back to Local or to another provider:
// when no remote that answers publishes the name, the boot refuses. This adds
// at most ~15s of startup latency before the server starts serving - e.g. when
// a configured remote is unreachable in an air-gapped deployment. The boot
// caller (main) logs when this probe meaningfully delays startup.
//
// It returns ErrUnregisteredEnforcedProvider when no registration answers to
// provider and ErrAmbiguousEnforcedProvider when more than one does.
func ResolveProviderKeyWithProbe(ctx context.Context, provider string, supportedProviders map[string]Provider) (string, error) {
	provider = NormalizeProviderName(strings.TrimSpace(provider))
	keys := matchProviderKeys(provider, supportedProviders)
	if len(keys) == 0 {
		keys = probeProviderKeys(ctx, provider, supportedProviders)
	}
	switch len(keys) {
	case 0:
		return "", ErrUnregisteredEnforcedProvider(provider)
	case 1:
		return keys[0], nil
	default:
		urls := make([]string, 0, len(keys))
		for _, key := range keys {
			urls = append(urls, configuredProviderURL(supportedProviders[key]))
		}
		return "", ErrAmbiguousEnforcedProvider(provider, urls)
	}
}

// configuredProviderURL returns the base URL a remote was registered from. A
// remote's GetProviderURL follows the providerUrl its capabilities advertise,
// which several remotes can share, so it cannot tell them apart.
func configuredProviderURL(p Provider) string {
	if rp, ok := p.(*RemoteProvider); ok && rp != nil {
		return rp.RemoteProviderURL
	}
	return p.GetProviderURL()
}

// remoteAddresses returns the base URL a remote was registered from and the
// URL its capabilities advertise. Only a remote answers to an address. Local's
// GetProviderURL is the primary remote's URL, kept to build package and result
// paths, so matching it would make PROVIDER=https://cloud.meshery.io name both
// Local and that remote and stop the boot as ambiguous. Local stays selectable
// by its name.
func remoteAddresses(p Provider) (configured, advertised string) {
	rp, ok := p.(*RemoteProvider)
	if !ok || rp == nil {
		return "", ""
	}
	return rp.RemoteProviderURL, rp.GetProviderURL()
}

// probeProviderKeys probes every registered remote and returns, sorted, the
// keys whose capabilities publish provider as their URL or, when none does, as
// their name: the order matchProviderKeys applies once the capabilities are
// cached. A remote whose probe fails publishes nothing and matches nothing. Its
// caller probes only when no key or configured base URL matched.
func probeProviderKeys(ctx context.Context, provider string, supportedProviders map[string]Provider) []string {
	if provider == "" {
		return nil
	}

	type result struct {
		key   string
		props ProviderProperties
		err   error
	}

	results := make(chan result, len(supportedProviders))
	var wg sync.WaitGroup

	for key, p := range supportedProviders {
		// A non-nil interface can still wrap a typed nil pointer; guard
		// against it so the probe goroutine cannot panic on rp.VerifyAvailability.
		rp, ok := p.(*RemoteProvider)
		if !ok || rp == nil {
			continue
		}
		wg.Add(1)
		go func(key string, rp *RemoteProvider) {
			defer wg.Done()
			probeCtx, probeCancel := context.WithTimeout(ctx, 15*time.Second)
			defer probeCancel()
			props, err := rp.VerifyAvailability(probeCtx)
			results <- result{key: key, props: props, err: err}
		}(key, rp)
	}
	wg.Wait()
	close(results)

	var advertised, named []string
	for res := range results {
		if res.err != nil {
			continue
		}
		switch {
		case matchesProviderAddress(provider, res.props.ProviderURL):
			advertised = append(advertised, res.key)
		case strings.EqualFold(provider, res.props.ProviderName):
			named = append(named, res.key)
		}
	}
	return firstMatchTier(advertised, named)
}

func VerifyMesheryProvider(provider string, supportedProviders map[string]Provider) bool {
	_, ok := ResolveProviderKey(provider, supportedProviders)
	return ok
}

// SystemEventPersister persists a system-initiated event - one raised outside
// any user request, such as the registrant summaries and registration failures
// emitted while models are seeded at boot.
//
// It exists so that boot-time code does not have to reach into
// HandlerConfig.Providers for a sink. Providers are a request-routing table:
// which one a request is served by depends on the meshery-provider cookie, and
// since PROVIDER enforcement (RestrictToEnforcedProvider) the table may hold a
// single remote and no Local entry at all. System events are not
// request-scoped, so binding them to that table was always a category error -
// it is what made a pinned deployment panic while seeding models
// (meshery/meshery#21584).
//
// Every Provider satisfies this interface, and so does *EventsPersister; all of
// them write to the same local `events` table, so nothing about where these
// events land changes with the provider a deployment is pinned to.
type SystemEventPersister interface {
	// PersistSystemEvent persists a system-initiated event to the local database
	// and returns it as stored, which is the event to broadcast (see
	// PersistAndPublishSystemEvent).
	PersistSystemEvent(event events.Event) (PersistedEvent, error)
}

// GenericPersisterGetter allows consumers to access only database persistence
// without coupling to the entire Provider lifecycle or methods.
type GenericPersisterGetter interface {
	GetGenericPersister() *database.Handler
}

// Provider - interface for providers
type Provider interface {
	PreferencePersister
	CapabilitiesPersister
	GenericPersisterGetter
	// MesheryEvents

	// Initialize will initialize a provider instance
	// by loading its capabilities and other metadata in the memory
	Initialize()

	Name() string
	GetProviderURL() string

	// Returns ProviderType
	GetProviderType() ProviderType

	PackageLocation() string

	GetProviderCapabilities(http.ResponseWriter, *http.Request, string)

	SetProviderProperties(providerProperties ProviderProperties)
	GetProviderProperties() ProviderProperties
	// InitiateLogin - does the needed check, returns a true to indicate "return" or false to continue
	InitiateLogin(http.ResponseWriter, *http.Request, bool)
	TokenHandler(http.ResponseWriter, *http.Request, bool)
	ExtractToken(http.ResponseWriter, *http.Request)
	GetSession(req *http.Request) error
	GetUserDetails(*http.Request) (*User, error)
	GetUserByID(req *http.Request, userID string) ([]byte, error)
	GetUsers(token, page, pageSize, search, order, filter string) ([]byte, error)
	GetUsersKeys(token, page, pageSize, search, order, filter string, orgID string) ([]byte, error)
	GetProviderToken(req *http.Request) (string, error)
	UpdateToken(http.ResponseWriter, *http.Request) string
	SetJWTCookie(w http.ResponseWriter, r *http.Request, token string)
	UnSetJWTCookie(w http.ResponseWriter)
	Logout(http.ResponseWriter, *http.Request) error
	HandleUnAuthenticated(w http.ResponseWriter, req *http.Request)
	FetchResults(tokenVal string, page, pageSize, search, order, profileID string) ([]byte, error)
	FetchAllResults(tokenVal string, page, pageSize, search, order, from, to string) ([]byte, error)
	PublishResults(req *http.Request, result *MesheryResult, profileID string) (string, error)
	FetchSmiResults(req *http.Request, page, pageSize, search, order string) ([]byte, error)
	FetchSmiResult(req *http.Request, page, pageSize, search, order string, resultID core.Uuid) ([]byte, error)
	PublishSmiResults(result *SmiResult) (string, error)
	PublishMetrics(tokenVal string, data *MesheryResult) error
	GetResult(tokenVal string, resultID core.Uuid) (*MesheryResult, error)
	RecordPreferences(req *http.Request, userID string, data *Preference) error

	// PersistEvent persists a user-initiated event to the remote provider using the given auth token.
	// It returns the event as stored and what persisting it did: for an occurrence counted on, or a
	// resolution of, an open condition, the stored event is the condition's, with its own ID, and is
	// the one to broadcast or return.
	// The event is the server's own: one that names no source is recorded with source meshery-server.
	PersistEvent(event events.Event, token string) (PersistedEvent, error)

	// PersistClientEvent persists an event a client sent (POST /api/events) as PersistEvent does,
	// but with its source as sent: one that names no source is recorded without one.
	PersistClientEvent(event events.Event, token string) (PersistedEvent, error)

	// CorrelatesConditions reports whether the provider is known to apply the createEvent
	// condition correlation contract to the events PersistEvent sends it, counting a create that
	// carries an open condition's correlationKey as an occurrence instead of recording a new event.
	// A Recurrence is persisted only while it does: a provider that ignores correlationKey would
	// store every repeat as a new event.
	CorrelatesConditions() bool

	// PersistSystemEvent persists a system-initiated event (e.g. MeshSync updates, registry seeding,
	// auto-registration) that occurs outside of a user request context and has no auth token.
	// These events are persisted to the local database. Like PersistEvent, it returns the event as
	// stored, which is the one to broadcast.
	PersistSystemEvent(event events.Event) (PersistedEvent, error)

	SaveK8sContext(token string, k8sContext K8sContext, metadata map[string]any) (connections.Connection, error)
	GetK8sContexts(token, page, pageSize, search, order string, withStatus string, withCredentials bool) ([]byte, error)
	GetK8sContext(token, connectionID string) (K8sContext, error)
	LoadAllK8sContext(token string) ([]*K8sContext, error)

	SMPTestConfigStore(req *http.Request, perfConfig *perfprofile.PerformanceTestConfig) (string, error)
	SMPTestConfigGet(req *http.Request, testUUID string) (*perfprofile.PerformanceTestConfig, error)
	SMPTestConfigFetch(req *http.Request, page, pageSize, search, order string) ([]byte, error)
	SMPTestConfigDelete(req *http.Request, testUUID string) error

	SetKubeClient(client *mesherykube.Client)
	GetKubeClient() *mesherykube.Client

	SaveMesheryPattern(tokenString string, pattern *MesheryPattern) ([]byte, error)
	GetMesheryPatterns(tokenString, page, pageSize, search, order string, updatedAfter string, visbility []string, includeMetrics string, populate []string) ([]byte, error)
	GetCatalogMesheryPatterns(tokenString string, page, pageSize, search, order string, includeMetrics string, populate, class, technology, patternType, orgID, workspaceID, userid []string) ([]byte, error)
	PublishCatalogPattern(req *http.Request, publishPatternRequest *MesheryCatalogPatternRequestBody) ([]byte, error)
	UnPublishCatalogPattern(req *http.Request, publishPatternRequest *MesheryCatalogPatternRequestBody) ([]byte, error)
	DeleteMesheryPattern(req *http.Request, patternID string) ([]byte, error)
	DeleteMesheryPatterns(req *http.Request, patterns MesheryPatternDeleteRequestBody) ([]byte, error)
	CloneMesheryPattern(req *http.Request, patternID string, clonePatternRequest *MesheryClonePatternRequestBody) ([]byte, error)
	GetMesheryPattern(req *http.Request, patternID string, includeMetrics string) ([]byte, error)
	RemotePatternFile(req *http.Request, resourceURL, path string, save bool) ([]byte, error)
	SaveMesheryPatternResource(token string, resource *PatternResource) (*PatternResource, error)
	GetMesheryPatternResource(token, resourceID string) (*PatternResource, error)
	GetMesheryPatternResources(token, page, pageSize, search, order, name, namespace, typ, oamType string) (*PatternResourcePage, error)
	DeleteMesheryPatternResource(token, resourceID string) error
	SaveMesheryPatternSourceContent(token string, applicationID string, sourceContent []byte) error
	GetDesignSourceContent(token, patternID string) ([]byte, error)

	SaveMesheryFilter(tokenString string, filter *MesheryFilter) ([]byte, error)
	GetMesheryFilters(tokenString, page, pageSize, search, order string, visibility []string) ([]byte, error)
	GetCatalogMesheryFilters(tokenString string, page, pageSize, search, order string) ([]byte, error)
	PublishCatalogFilter(req *http.Request, publishFilterRequest *MesheryCatalogFilterRequestBody) ([]byte, error)
	UnPublishCatalogFilter(req *http.Request, publishFilterRequest *MesheryCatalogFilterRequestBody) ([]byte, error)
	DeleteMesheryFilter(req *http.Request, filterID string) ([]byte, error)
	CloneMesheryFilter(req *http.Request, filterID string, cloneFilterRequest *MesheryCloneFilterRequestBody) ([]byte, error)
	GetMesheryFilter(req *http.Request, filterID string) ([]byte, error)
	GetMesheryFilterFile(req *http.Request, filterID string) ([]byte, error)
	RemoteFilterFile(req *http.Request, resourceURL, path string, save bool, resource string) ([]byte, error)

	GetApplicationSourceContent(req *http.Request, applicationID string) ([]byte, error)
	GetMesheryApplications(tokenString, page, pageSize, search, order string, updatedAfter string) ([]byte, error)
	DeleteMesheryApplication(req *http.Request, applicationID string) ([]byte, error)
	GetMesheryApplication(req *http.Request, applicationID string) ([]byte, error)
	ShareDesign(req *http.Request) (int, error)
	ShareFilter(req *http.Request) (int, error)

	SavePerformanceProfile(tokenString string, performanceProfile *PerformanceProfile) ([]byte, error)
	GetPerformanceProfiles(tokenString string, page, pageSize, search, order string) ([]byte, error)
	GetPerformanceProfile(req *http.Request, performanceProfileID string) ([]byte, error)
	DeletePerformanceProfile(req *http.Request, performanceProfileID string) ([]byte, error)

	SaveSchedule(tokenString string, s *Schedule) ([]byte, error)
	GetSchedules(req *http.Request, page, pageSize, order string) ([]byte, error)
	GetSchedule(req *http.Request, scheduleID string) ([]byte, error)
	DeleteSchedule(req *http.Request, scheduleID string) ([]byte, error)

	ExtensionProxy(req *http.Request) (*ExtensionProxyResponse, error)

	SaveConnection(conn *connections.ConnectionPayload, token string, skipTokenCheck bool) (*connections.Connection, error)
	GetConnections(req *http.Request, userID string, page, pageSize int, search, order string, filter string, status []string, kind []string, connType []string, name string) (*connections.ConnectionPage, error)
	GetConnectionByID(token string, connectionID core.Uuid) (*connections.Connection, int, error)
	UpdateConnection(req *http.Request, conn *connections.Connection) (*connections.Connection, error)
	UpdateConnectionById(token string, conn *connections.ConnectionPayload, connId string) (*connections.Connection, error)
	UpdateConnectionStatusByID(token string, connectionID core.Uuid, connectionStatus connections.ConnectionStatus) (*connections.Connection, int, error)

	// UpdateConnectionStatusIf updates a connection's status to newStatus
	// only when its stored status is one of fromStatuses, and reports
	// whether the write applied. The check and the write are one atomic
	// step in the store, so no status change can slip between them: a
	// background Discovery uses it to refuse to move a connection the
	// user has since disconnected, deleted or ignored back to connected
	// (issue #23248). A local provider evaluates the condition in a
	// single UPDATE ... WHERE status IN (...) statement; a remote
	// provider has no conditional-update API and evaluates it
	// best-effort by reading the stored status immediately before the
	// write, so callers must not rely on it alone for the remote path.
	UpdateConnectionStatusIf(token string, connectionID core.Uuid, fromStatuses []connections.ConnectionStatus, newStatus connections.ConnectionStatus) (bool, *connections.Connection, error)

	DeleteConnection(req *http.Request, connID core.Uuid) (*connections.Connection, error)
	DeleteMesheryConnection() error
	// LogoutMesheryServer revokes the server-cached user session against the
	// provider. Called at shutdown after DeleteMesheryConnection so that
	// logout occurs post-deregistration.
	LogoutMesheryServer() error

	SaveUserCredential(token string, credential *Credential) (*Credential, error)
	GetUserCredentials(req *http.Request, userID string, page, pageSize int, search, order string) (*CredentialsPage, error)
	GetCredentialByID(token string, credentialID core.Uuid) (*Credential, int, error)
	UpdateUserCredential(req *http.Request, credential *Credential) (*Credential, error)
	DeleteUserCredential(req *http.Request, credentialID core.Uuid) (*Credential, error)

	// DeleteCredentialIfUnused deletes the user's credential when no
	// connection references it. A provider that cannot tell whether one does
	// keeps the credential. It is a cleanup after the caller's own work has
	// succeeded, so a failure is logged and not returned.
	DeleteCredentialIfUnused(userID, credentialID core.Uuid)

	GetEnvironments(token, page, pageSize, search, order, filter, orgID string) ([]byte, error)
	GetEnvironmentByID(req *http.Request, environmentID, orgID string) ([]byte, error)
	SaveEnvironment(req *http.Request, env *environment.EnvironmentPayload, token string, skipTokenCheck bool) ([]byte, error)
	DeleteEnvironment(req *http.Request, environmentID string) ([]byte, error)
	UpdateEnvironment(req *http.Request, env *environment.EnvironmentPayload, environmentID string) (*environment.Environment, error)
	AddConnectionToEnvironment(req *http.Request, environmentID string, connectionID string) ([]byte, error)
	RemoveConnectionFromEnvironment(req *http.Request, environmentID string, connectionID string) ([]byte, error)
	GetConnectionsOfEnvironment(req *http.Request, environmentID, page, pagesize, search, order, filter string) ([]byte, error)

	GetOrganizations(token, page, pageSize, search, order, filter string) ([]byte, error)

	GetWorkspaces(token, page, pagesize, search, order, filter, orgID string) ([]byte, error)
	GetWorkspaceByID(req *http.Request, workspaceID, orgID string) ([]byte, error)
	SaveWorkspace(req *http.Request, workspace *workspace.WorkspacePayload, token string, skipTokenCheck bool) ([]byte, error)
	DeleteWorkspace(req *http.Request, workspaceID string) ([]byte, error)
	UpdateWorkspace(req *http.Request, workspace *workspace.WorkspaceUpdatePayload, workspaceID string) (*workspace.Workspace, error)
	GetEnvironmentsOfWorkspace(req *http.Request, workspaceID, page, pagesize, search, order, filter string) ([]byte, error)
	AddEnvironmentToWorkspace(req *http.Request, workspaceID string, environmentID string) ([]byte, error)
	RemoveEnvironmentFromWorkspace(req *http.Request, workspaceID string, environmentID string) ([]byte, error)
	GetDesignsOfWorkspace(req *http.Request, workspaceID, page, pagesize, search, order, filter string, visibility []string) ([]byte, error)
	AddDesignToWorkspace(req *http.Request, workspaceID string, designID string) ([]byte, error)
	RemoveDesignFromWorkspace(req *http.Request, workspaceID string, designID string) ([]byte, error)
	GetViewsOfWorkspace(req *http.Request, workspaceID, page, pagesize, search, order, filter string) ([]byte, error)
	AddViewToWorkspace(req *http.Request, workspaceID string, viewID string) ([]byte, error)
	RemoveViewFromWorkspace(req *http.Request, workspaceID string, viewID string) ([]byte, error)
	GetTeamsOfWorkspace(req *http.Request, workspaceID, page, pagesize, search, order, filter string) ([]byte, error)
	AddTeamToWorkspace(req *http.Request, workspaceID string, teamID string) ([]byte, error)
	RemoveTeamFromWorkspace(req *http.Request, workspaceID string, teamID string) ([]byte, error)

	// events
	GetEvents(token string, eventsFilter *events.EventsFilter, page int, userID core.Uuid, sysID core.Uuid) (*EventsResponse, error)
	GetEventTypes(token string, userID core.Uuid, sysID core.Uuid) (EventTypesResponse, error)
	UpdateEventStatus(token string, eventID core.Uuid, status string) error
	BulkUpdateEventStatus(token string, eventIDs []*core.Uuid, status string) error
	MarkAllEventsRead(ctx context.Context, token string, userID core.Uuid) error
	DeleteEvent(token string, eventID core.Uuid) error
	BulkDeleteEvent(token string, eventIDs []*core.Uuid) error
}
