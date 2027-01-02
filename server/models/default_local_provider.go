package models

import (
	"bytes"
	"context"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/meshery/schemas/models/core"
	"k8s.io/client-go/util/homedir"

	"github.com/gofrs/uuid"
	serverutils "github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/database"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/meshkit/utils"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/meshkit/utils/walker"
	"github.com/meshery/schemas/models/v1beta2/organization"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
	"github.com/meshery/schemas/models/v1beta3/environment"
	perfprofile "github.com/meshery/schemas/models/v1beta3/performance_profile"
	workspace "github.com/meshery/schemas/models/v1beta3/workspace"
	"github.com/pkg/errors"
	"github.com/spf13/viper"
	"gopkg.in/yaml.v2"
	"gorm.io/gorm"
)

// ProviderPackageArchiveFetcher downloads and extracts a provider package archive.
type ProviderPackageArchiveFetcher func(srcURL, destination string, log logger.Handler) error

// DefaultLocalProvider - represents a local provider
type DefaultLocalProvider struct {
	*MapPreferencePersister
	*UserCapabilitiesPersister
	*EventsPersister
	ProviderProperties
	ProviderBaseURL                 string
	ResultPersister                 *MesheryResultsPersister
	SmiResultPersister              *SMIResultsPersister
	TestProfilesPersister           *TestProfilesPersister
	PerformanceProfilesPersister    *PerformanceProfilePersister
	MesheryPatternPersister         *MesheryPatternPersister
	MesheryPatternResourcePersister *PatternResourcePersister
	MesheryApplicationPersister     *MesheryApplicationPersister
	MesheryFilterPersister          *MesheryFilterPersister
	MesheryK8sContextPersister      *MesheryK8sContextPersister
	OrganizationPersister           *OrganizationPersister
	KeyPersister                    *KeyPersister
	ConnectionPersister             *ConnectionPersister
	EnvironmentPersister            *EnvironmentPersister
	WorkspacePersister              *WorkspacePersister
	GenericPersister                *database.Handler
	KubeClient                      *mesherykube.Client
	Log                             logger.Handler

	MeshsyncDefaultDeploymentMode connections.MeshsyncDeploymentMode

	// mu guards concurrent access to Extensions: InstallExtension and
	// RemoveExtension take the write lock to mutate it, while readers such as
	// GetProviderCapabilities/GetProviderProperties take the read lock.
	mu sync.RWMutex
	// downloadMu serializes provider package downloads so concurrent installs
	// don't race on the shared on-disk package location.
	downloadMu            sync.Mutex
	packageArchiveFetcher ProviderPackageArchiveFetcher
	// extensionMutationMu keeps an extension mutation and its persistence in
	// the same order as other extension mutations.
	extensionMutationMu sync.Mutex
	// restoreMu serializes restoring the stored extensions, so a retry can never
	// replace changes made after an earlier restore succeeded.
	restoreMu sync.Mutex
	// extensionsRestored is true once the stored extensions were loaded, or
	// there was nothing to load. Guarded by restoreMu.
	extensionsRestored bool
	httpClientOverride *http.Client
}

const defaultLocalProviderHTTPTimeout = 30 * time.Second

var defaultLocalProviderHTTPClient = &http.Client{
	Timeout: defaultLocalProviderHTTPTimeout,
}

func (l *DefaultLocalProvider) httpClient() *http.Client {
	if l != nil && l.httpClientOverride != nil {
		return l.httpClientOverride
	}
	return defaultLocalProviderHTTPClient
}

// LocalProviderName is the canonical name of the built-in local provider.
// LocalProviderLegacyAlias is the prior name ("None"). It is still accepted on
// inbound cookies/headers/env so existing sessions and ~/.meshery/config.yaml
// entries continue to work after the rename. Normalization happens in
// NormalizeProviderName (see models/providers.go).
const (
	LocalProviderName        = "Local"
	LocalProviderLegacyAlias = "None"
)

type PreparedExtensionInstall struct {
	extType   string
	navigator *NavigatorExtension
	account   *AccountExtension
}

func (l *DefaultLocalProvider) PrepareExtensionInstall(extType string, packageUrl string, extensionMetadata map[string]interface{}) (*PreparedExtensionInstall, error) {
	if extensionMetadata == nil {
		return nil, fmt.Errorf("InstallExtension called with nil extensionMetadata")
	}
	if err := l.RestoreExtensions(); err != nil {
		return nil, err
	}

	extType = strings.ToLower(strings.TrimSpace(extType))

	// marshal incoming map to JSON then unmarshal into the concrete struct
	metaBytes, err := json.Marshal(extensionMetadata)
	if err != nil {
		return nil, ErrMarshal(err, "extension metadata")
	}

	prepared := &PreparedExtensionInstall{extType: extType}
	// Only the navigator and account extension points carry a Title, which is
	// the identity used to upsert (on install) and locate (on remove) an
	// extension. The other extension types have no stable identity here and
	// therefore cannot be removed, so they are rejected to keep InstallExtension
	// and RemoveExtension symmetric and to avoid accumulating duplicates.
	switch extType {
	case "navigator":
		var parsed NavigatorExtension
		if err := json.Unmarshal(metaBytes, &parsed); err != nil {
			return nil, ErrUnmarshal(err, "navigator extension metadata")
		}

		// ensure Title is present (fallback to map value if needed)
		if parsed.Title == "" {
			if t, ok := extensionMetadata["title"].(string); ok {
				parsed.Title = t
			}
		}
		if strings.TrimSpace(parsed.Title) == "" {
			return nil, fmt.Errorf("InstallExtension: navigator extension title is required")
		}

		if err := l.DownloadProviderExtensionPackageFromURL(packageUrl, l.Log); err != nil {
			return nil, err
		}
		prepared.navigator = &parsed

	case "account":
		var parsed AccountExtension
		if err := json.Unmarshal(metaBytes, &parsed); err != nil {
			return nil, ErrUnmarshal(err, "account extension metadata")
		}

		if parsed.Title == "" {
			if t, ok := extensionMetadata["title"].(string); ok {
				parsed.Title = t
			}
		}
		if strings.TrimSpace(parsed.Title) == "" {
			return nil, fmt.Errorf("InstallExtension: account extension title is required")
		}
		prepared.account = &parsed

	default:
		return nil, fmt.Errorf("InstallExtension: unsupported extension type %q (supported types: navigator, account)", extType)
	}
	return prepared, nil
}

func (l *DefaultLocalProvider) InstallPreparedExtension(prepared *PreparedExtensionInstall) error {
	if prepared == nil {
		return fmt.Errorf("InstallPreparedExtension called with nil prepared extension")
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	switch prepared.extType {
	case "navigator":
		if prepared.navigator == nil {
			return fmt.Errorf("InstallPreparedExtension called without navigator metadata")
		}
		l.Extensions.Navigator = upsertNavigatorExtension(l.Extensions.Navigator, *prepared.navigator)
	case "account":
		if prepared.account == nil {
			return fmt.Errorf("InstallPreparedExtension called without account metadata")
		}
		l.Extensions.Account = upsertAccountExtension(l.Extensions.Account, *prepared.account)
	default:
		return fmt.Errorf("InstallPreparedExtension called with unsupported extension type %q", prepared.extType)
	}
	return nil
}

func (l *DefaultLocalProvider) InstallExtension(extType string, packageUrl string, extensionMetadata map[string]interface{}) error {
	prepared, err := l.PrepareExtensionInstall(extType, packageUrl, extensionMetadata)
	if err != nil {
		return err
	}
	return l.InstallPreparedExtension(prepared)
}

// upsertNavigatorExtension replaces the navigator extension that has a matching
// (case-insensitive) title or appends it when none matches, so repeated
// installs of the same extension are idempotent rather than accumulating
// duplicate entries.
func upsertNavigatorExtension(existing NavigatorExtensions, ext NavigatorExtension) NavigatorExtensions {
	// Copy-on-write: build a new backing array instead of mutating in place, so a
	// reader holding a previously returned slice header always observes an
	// immutable snapshot even after the write lock is released.
	newExts := make(NavigatorExtensions, len(existing), len(existing)+1)
	copy(newExts, existing)
	for i, e := range newExts {
		if strings.EqualFold(strings.TrimSpace(e.Title), strings.TrimSpace(ext.Title)) {
			newExts[i] = ext
			return newExts
		}
	}
	return append(newExts, ext)
}

// upsertAccountExtension replaces the account extension that has a matching
// (case-insensitive) title or appends it when none matches.
func upsertAccountExtension(existing AccountExtensions, ext AccountExtension) AccountExtensions {
	// Copy-on-write (see upsertNavigatorExtension).
	newExts := make(AccountExtensions, len(existing), len(existing)+1)
	copy(newExts, existing)
	for i, e := range newExts {
		if strings.EqualFold(strings.TrimSpace(e.Title), strings.TrimSpace(ext.Title)) {
			newExts[i] = ext
			return newExts
		}
	}
	return append(newExts, ext)
}

func (l *DefaultLocalProvider) RemoveExtension(extType, title string) error {
	extType = strings.ToLower(strings.TrimSpace(extType))
	title = strings.TrimSpace(title)
	if title == "" {
		return fmt.Errorf("RemoveExtension called with empty title")
	}
	if err := l.RestoreExtensions(); err != nil {
		return err
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	switch extType {
	case "navigator":
		filtered := make(NavigatorExtensions, 0, len(l.Extensions.Navigator))
		removed := false
		for _, extension := range l.Extensions.Navigator {
			if strings.EqualFold(strings.TrimSpace(extension.Title), title) {
				removed = true
				continue
			}
			filtered = append(filtered, extension)
		}
		if !removed {
			return fmt.Errorf("RemoveExtension: navigator extension %q not found", title)
		}
		l.Extensions.Navigator = filtered
	case "account":
		filtered := make(AccountExtensions, 0, len(l.Extensions.Account))
		removed := false
		for _, extension := range l.Extensions.Account {
			if strings.EqualFold(strings.TrimSpace(extension.Title), title) {
				removed = true
				continue
			}
			filtered = append(filtered, extension)
		}
		if !removed {
			return fmt.Errorf("RemoveExtension: account extension %q not found", title)
		}
		l.Extensions.Account = filtered
	default:
		return fmt.Errorf("RemoveExtension: unsupported extension type %q (supported types: navigator, account)", extType)
	}

	return nil
}

// WithExtensionMutation serializes a local extension mutation with its
// persistence so concurrent updates cannot overwrite a newer stored snapshot.
func (l *DefaultLocalProvider) WithExtensionMutation(update func() error) error {
	l.extensionMutationMu.Lock()
	defer l.extensionMutationMu.Unlock()
	if err := l.RestoreExtensions(); err != nil {
		return err
	}

	l.mu.RLock()
	navigator := append(NavigatorExtensions(nil), l.Extensions.Navigator...)
	account := append(AccountExtensions(nil), l.Extensions.Account...)
	l.mu.RUnlock()

	if err := update(); err != nil {
		l.mu.Lock()
		l.Extensions.Navigator = navigator
		l.Extensions.Account = account
		l.mu.Unlock()
		return err
	}
	return nil
}

// Initialize will initialize the local provider
func (l *DefaultLocalProvider) Initialize() {
	l.ProviderName = LocalProviderName
	l.ProviderDescription = []string{
		"Built-in - no external services required",
		"On-disk persistence for designs, filters, and credentials",
		"Anonymous, single-user session (no login)",
		"Always free, always available",
	}
	l.ProviderType = LocalProviderType
	l.PackageVersion = viper.GetString("BUILD")
	l.PackageURL = ""
	l.ResetExtensions()

	l.Capabilities = Capabilities{
		{Feature: PersistMesheryPatterns},
		{Feature: PersistMesheryApplications},
		{Feature: PersistMesheryFilters},
		{Feature: PersistCredentials},
	}
}

// clearExtensionsUnderRestoreLock resets in-memory extension lists and marks
// the restore cache invalid. Callers must hold l.restoreMu because
// extensionsRestored is read under restoreMu in RestoreExtensions and updated
// here under l.mu.
func (l *DefaultLocalProvider) clearExtensionsUnderRestoreLock() {
	l.mu.Lock()
	l.Extensions = Extensions{
		Navigator: NavigatorExtensions{},
		Account:   AccountExtensions{},
	}
	l.extensionsRestored = false
	l.mu.Unlock()
}

// WithExtensionReset clears in-memory extension state and holds both
// extensionMutationMu and restoreMu across reset so concurrent extension
// restores or mutations cannot observe or re-persist pre-reset extensions
// while database tables are dropped and re-migrated.
//
// Because Go mutexes are not re-entrant and both locks remain held for the
// entire duration of reset, reset (and any helper it invokes, such as
// SeedDefaultOrganization) must never call RestoreExtensions,
// WithExtensionMutation, ResetExtensions, or Initialize, as doing so will
// deadlock.
func (l *DefaultLocalProvider) WithExtensionReset(reset func() error) error {
	if l == nil {
		if reset == nil {
			return nil
		}
		return reset()
	}
	l.extensionMutationMu.Lock()
	defer l.extensionMutationMu.Unlock()
	l.restoreMu.Lock()
	defer l.restoreMu.Unlock()
	l.clearExtensionsUnderRestoreLock()
	if reset == nil {
		return nil
	}
	return reset()
}

// LocalProviderForReset resolves the DefaultLocalProvider whose in-memory
// extension cache is backed by the system database being reset. When both
// Local and Remote providers are registered against the same system database,
// a reset initiated through a Remote session must still clear the registered
// DefaultLocalProvider. If providers contains no DefaultLocalProvider entry,
// it falls back to requestProvider when requestProvider itself is one.
func LocalProviderForReset(providers map[string]Provider, requestProvider Provider) *DefaultLocalProvider {
	for _, p := range providers {
		if lp, ok := p.(*DefaultLocalProvider); ok && lp != nil {
			return lp
		}
	}
	if lp, ok := requestProvider.(*DefaultLocalProvider); ok && lp != nil {
		return lp
	}
	return nil
}

// ResetExtensions clears the in-memory extension lists and invalidates the
// restore cache so the next extension read or mutation re-reads from the
// database instead of retaining stale extensions across a database reset.
func (l *DefaultLocalProvider) ResetExtensions() {
	_ = l.WithExtensionReset(nil)
}

// RestoreExtensions loads the extensions stored for the local user back into
// the provider. Initialize starts every process with an empty extension list,
// while the capabilities endpoint serves the stored copy. Without this the two
// disagree after a restart: an extension that is shown as installed cannot be
// removed, and the next install overwrites the stored copy without it.
//
// It returns an error if the stored copy exists but cannot be read. In that
// case InstallExtension and RemoveExtension retry it and refuse to run until it
// succeeds, so they never work from a list that is missing what is stored. Once
// it has succeeded, further calls do nothing.
func (l *DefaultLocalProvider) RestoreExtensions() error {
	l.restoreMu.Lock()
	defer l.restoreMu.Unlock()
	if l.extensionsRestored {
		return nil
	}

	// Without a database nothing is stored, so there is nothing to restore.
	if l.UserCapabilitiesPersister == nil || l.UserCapabilitiesPersister.DB == nil {
		l.extensionsRestored = true
		return nil
	}

	stored, err := l.ReadCapabilitiesForUser(LocalProviderUserID.String())
	if err != nil {
		if meshkiterrors.GetCode(err) != ErrResultNotFoundCode {
			return fmt.Errorf("restore stored extensions: %w", err)
		}
		// First run, or nothing was installed yet.
		l.extensionsRestored = true
		return nil
	}

	l.mu.Lock()
	l.Extensions.Navigator = append(NavigatorExtensions{}, stored.Extensions.Navigator...)
	l.Extensions.Account = append(AccountExtensions{}, stored.Extensions.Account...)
	l.mu.Unlock()
	l.extensionsRestored = true
	return nil
}

// Name - Returns Provider's friendly name
func (l *DefaultLocalProvider) Name() string {
	return l.ProviderName
}

func (l *DefaultLocalProvider) GetProviderURL() string {
	return l.ProviderBaseURL
}

// Description - returns a short description of the provider for display in the Provider UI
func (l *DefaultLocalProvider) Description() []string {
	return l.ProviderDescription
}

// GetProviderType - Returns ProviderType
func (l *DefaultLocalProvider) GetProviderType() ProviderType {
	return l.ProviderType
}

func (l *DefaultLocalProvider) DownloadProviderExtensionPackage() {
}

// SetProviderPackageArchiveFetcher sets an optional archive fetcher. When unset,
// provider packages are downloaded with TarXZF as usual.
func (l *DefaultLocalProvider) SetProviderPackageArchiveFetcher(fetcher ProviderPackageArchiveFetcher) {
	l.packageArchiveFetcher = fetcher
}

// DownloadProviderExtensionPackageFromURL will download the remote provider extensions
// package
func (l *DefaultLocalProvider) DownloadProviderExtensionPackageFromURL(packageUrl string, log logger.Handler) error {
	// Skip download if the SKIP_DOWNLOAD_EXTENSIONS flag is set
	if viper.GetBool(SKIP_DOWNLOAD_EXTENSIONS_ENV) {
		log.Info("[DownloadProviderExtensionPackage]: Skipping extension download due to SKIP_DOWNLOAD_EXTENSIONS flag")
		return nil
	}

	// Serialize the check-then-download so concurrent installs don't extract to
	// the same shared location simultaneously and corrupt the package.
	l.downloadMu.Lock()
	defer l.downloadMu.Unlock()

	// Location for the package to be stored
	loc := l.PackageLocation()

	log.Infof("Package location %s", loc)

	// Skip download if the file is already present
	if _, err := os.Stat(loc); err == nil {
		log.Debug(fmt.Sprintf("[Initialize]: Package found at %s skipping download", loc))
		return nil
	}

	if strings.TrimSpace(packageUrl) == "" {
		return fmt.Errorf("provider package URL is required to install local extension assets")
	}
	if !strings.HasPrefix(packageUrl, "https://github.com/meshery-extensions/") {
		return fmt.Errorf("untrusted provider package URL: %s", packageUrl)
	}

	log.Info(fmt.Sprintf("[Initialize]: Package not found at %s proceeding to download", loc))
	fetcher := l.packageArchiveFetcher
	if fetcher == nil {
		fetcher = TarXZF
	}
	if err := fetcher(packageUrl, loc, log); err != nil {
		return ErrDownloadPackage(err, "provider package")
	}

	return nil
}

func (l *DefaultLocalProvider) SetProviderProperties(providerProperties ProviderProperties) {
	l.ProviderProperties = providerProperties
}

// GetProviderProperties - Returns all the provider properties required
func (l *DefaultLocalProvider) GetProviderProperties() ProviderProperties {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.ProviderProperties
}

// PackageLocation returns the location of where the package for the current
// provider is located
func (l *DefaultLocalProvider) PackageLocation() string {
	return filepath.Join(homedir.HomeDir(), ".meshery", "provider", l.ProviderName, l.PackageVersion)
}

func (l *DefaultLocalProvider) SetJWTCookie(_ http.ResponseWriter, _ *http.Request, _ string) {
}

func (l *DefaultLocalProvider) UnSetJWTCookie(_ http.ResponseWriter) {
}

func (l *DefaultLocalProvider) GetProviderCapabilities(w http.ResponseWriter, _ *http.Request, _ string) {
	var buf bytes.Buffer
	// Read Extensions/ProviderProperties under the read lock so the encode does
	// not race with concurrent InstallExtension/RemoveExtension mutations.
	l.mu.RLock()
	err := json.NewEncoder(&buf).Encode(l.ProviderProperties)
	l.mu.RUnlock()
	if err != nil {
		errObj := ErrEncoding(err, "provider capabilities")
		l.Log.Error(errObj)
		httputil.WriteMeshkitError(w, errObj, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := buf.WriteTo(w); err != nil {
		l.Log.Error(ErrEncoding(err, "provider capabilities"))
	}
}

// InitiateLogin - initiates login flow and redirects to home for local provider.
// When called from AuthMiddleware (fromMiddleWare=true), it's a no-op since the
// local provider doesn't require authentication — the middleware will allow the
// request to proceed. When called from the /user/login route (fromMiddleWare=false),
// it redirects to / or to the deep-link target from the ref query param.
func (l *DefaultLocalProvider) InitiateLogin(w http.ResponseWriter, r *http.Request, fromMiddleWare bool) {
	if fromMiddleWare {
		return
	}
	redirectURL := resolvePostLoginRedirect(r.URL.Query().Get("ref"), "/", postLoginHost(r))
	http.Redirect(w, r, redirectURL, http.StatusFound)
}

func (l *DefaultLocalProvider) fetchUserDetails() *User {
	return LocalProviderUser()
}

// GetUserDetails - returns the user details
func (l *DefaultLocalProvider) GetUserDetails(_ *http.Request) (*User, error) {
	return l.fetchUserDetails(), nil
}

// GetUserByID resolves a user profile by id. The built-in provider is
// single-user, so the only id that resolves is its own system user's; every
// other id has no record here and is reported as not found by the handler.
// Resolving it is what lets an owner id stamped onto a locally persisted
// resource render as a real name instead of an unresolvable lookup.
func (l *DefaultLocalProvider) GetUserByID(_ *http.Request, userID string) ([]byte, error) {
	if userID != LocalProviderUserID.String() {
		return nil, nil
	}

	body, err := json.Marshal(l.fetchUserDetails())
	if err != nil {
		return nil, ErrMarshal(err, "user profile")
	}

	return body, nil
}

func (l *DefaultLocalProvider) GetUsers(_, _, _, _, _, _ string) ([]byte, error) {
	return []byte(""), ErrLocalProviderSupport
}

func (l *DefaultLocalProvider) GetEnvironments(_, page, pageSize, search, order, filter string, orgID string) ([]byte, error) {
	return l.EnvironmentPersister.GetEnvironments(orgID, search, order, page, pageSize, filter)
}

func (l *DefaultLocalProvider) GetEnvironmentByID(_ *http.Request, environmentID string, _ string) ([]byte, error) {
	id := uuid.FromStringOrNil(environmentID)
	return l.EnvironmentPersister.GetEnvironmentByID(id)
}

func (l *DefaultLocalProvider) DeleteEnvironment(_ *http.Request, environmentID string) ([]byte, error) {
	id := uuid.FromStringOrNil(environmentID)
	return l.EnvironmentPersister.DeleteEnvironmentByID(id)
}

func (l *DefaultLocalProvider) SaveEnvironment(_ *http.Request, environmentPayload *environment.EnvironmentPayload, _ string, _ bool) ([]byte, error) {
	orgId := core.Uuid(environmentPayload.OrgID)
	environment := &environment.Environment{
		CreatedAt:      time.Now(),
		Description:    environmentPayload.Description,
		Metadata:       environmentPayload.Metadata,
		Name:           environmentPayload.Name,
		OrganizationID: orgId,
		Owner:          &uuid.Nil, // "Meshery"
		Purpose:        environment.EnvironmentPurposeUser,
		UpdatedAt:      time.Now(),
	}
	return l.EnvironmentPersister.SaveEnvironment(environment)
}

func (l *DefaultLocalProvider) UpdateEnvironment(_ *http.Request, environmentPayload *environment.EnvironmentPayload, environmentID string) (*environment.Environment, error) {
	id, err := uuid.FromString(environmentID)
	if err != nil {
		return nil, ErrInvalidUUID(err)
	}
	existingEnv, err := l.EnvironmentPersister.GetEnvironment(core.Uuid(id))
	if err != nil {
		return nil, err
	}
	orgId := core.Uuid(environmentPayload.OrgID)
	if orgId == uuid.Nil {
		orgId = existingEnv.OrganizationID
	}
	name := environmentPayload.Name
	if name == "" {
		name = existingEnv.Name
	}
	description := environmentPayload.Description
	if description == "" {
		description = existingEnv.Description
	}
	metadata := environmentPayload.Metadata
	if len(metadata) == 0 {
		metadata = existingEnv.Metadata
	}
	env := &environment.Environment{
		ID:             id,
		CreatedAt:      existingEnv.CreatedAt,
		Description:    description,
		Metadata:       metadata,
		Name:           name,
		OrganizationID: orgId,
		Owner:          existingEnv.Owner,
		Purpose:        existingEnv.Purpose,
		UpdatedAt:      time.Now(),
	}
	return l.EnvironmentPersister.UpdateEnvironmentByID(env)
}

func (l *DefaultLocalProvider) AddConnectionToEnvironment(_ *http.Request, environmentID string, connectionID string) ([]byte, error) {
	envId, err := uuid.FromString(environmentID)
	if err != nil {
		return nil, ErrInvalidUUID(fmt.Errorf("invalid environment ID: %w", err))
	}
	conId, err := uuid.FromString(connectionID)
	if err != nil {
		return nil, ErrInvalidUUID(fmt.Errorf("invalid connection ID: %w", err))
	}
	return l.EnvironmentPersister.AddConnectionToEnvironment(envId, conId)
}

func (l *DefaultLocalProvider) RemoveConnectionFromEnvironment(_ *http.Request, environmentID string, connectionID string) ([]byte, error) {
	envId, err := uuid.FromString(environmentID)
	if err != nil {
		return nil, ErrInvalidUUID(fmt.Errorf("invalid environment ID: %w", err))
	}
	conId, err := uuid.FromString(connectionID)
	if err != nil {
		return nil, ErrInvalidUUID(fmt.Errorf("invalid connection ID: %w", err))
	}
	return l.EnvironmentPersister.DeleteConnectionFromEnvironment(envId, conId)
}

func (l *DefaultLocalProvider) GetConnectionsOfEnvironment(_ *http.Request, environmentID, page, pageSize, search, order, filter string) ([]byte, error) {
	envId, err := uuid.FromString(environmentID)
	if err != nil {
		return nil, ErrInvalidUUID(err)
	}
	return l.EnvironmentPersister.GetEnvironmentConnections(envId, search, order, page, pageSize, filter)
}

// GetSession - returns the session
func (l *DefaultLocalProvider) GetSession(_ *http.Request) error {
	return nil
}

// GetProviderToken - returns provider token
func (l *DefaultLocalProvider) GetProviderToken(_ *http.Request) (string, error) {
	return "", nil
}

// Logout - logout from provider backend
func (l *DefaultLocalProvider) Logout(_ http.ResponseWriter, _ *http.Request) error {
	return nil
}

// HandleUnAuthenticated - logout from provider backend
func (l *DefaultLocalProvider) HandleUnAuthenticated(w http.ResponseWriter, req *http.Request) {
	http.Redirect(w, req, "/user/login", http.StatusFound)
}

func (l *DefaultLocalProvider) SaveK8sContext(token string, k8sContext K8sContext, additionalMetadata map[string]any) (connections.Connection, error) {
	return l.saveK8sContext(token, k8sContext, additionalMetadata, true)
}

// SaveK8sContextUnlessDeleted is SaveK8sContext for automatic discovery: a
// context the user deleted stays deleted when background discovery finds it
// again. Only an explicit re-import (SaveK8sContext) recreates it.
func (l *DefaultLocalProvider) SaveK8sContextUnlessDeleted(token string, k8sContext K8sContext, additionalMetadata map[string]any) (connections.Connection, error) {
	return l.saveK8sContext(token, k8sContext, additionalMetadata, false)
}

// SaveK8sContextUnlessDeleted saves a discovered context through the
// provider's guarded save when it has one, so automatic discovery never
// resurrects a deleted connection. Providers without the guarded save get a
// deletion-record check before the ordinary save. skipped reports that the
// context is a deletion record and was left deleted.
func SaveK8sContextUnlessDeleted(provider Provider, token string, k8sContext K8sContext, additionalMetadata map[string]any) (conn connections.Connection, skipped bool, err error) {
	if p, ok := provider.(interface {
		SaveK8sContextUnlessDeleted(string, K8sContext, map[string]any) (connections.Connection, error)
	}); ok {
		conn, err = p.SaveK8sContextUnlessDeleted(token, k8sContext, additionalMetadata)
		return conn, err != nil && meshkiterrors.GetCode(err) == ErrResultNotFoundCode, err
	}
	if p, ok := provider.(interface {
		GetConnectionByIDIncludingDeleted(string, core.Uuid) (*connections.Connection, int, error)
	}); ok {
		if id, idErr := K8sContextGenerateID(k8sContext); idErr == nil {
			if stored, _, getErr := p.GetConnectionByIDIncludingDeleted(token, uuid.FromStringOrNil(id)); getErr == nil &&
				stored != nil && (stored.Status == connections.DELETED || stored.DeletedAt.Valid) {
				return connections.Connection{}, true, nil
			}
		}
	}
	conn, err = provider.SaveK8sContext(token, k8sContext, additionalMetadata)
	return conn, false, err
}

func (l *DefaultLocalProvider) saveK8sContext(_ string, k8sContext K8sContext, additionalMetadata map[string]any, resurrectDeleted bool) (connections.Connection, error) {

	// KubernetesServerID is only populated when the cluster is reachable (it is
	// derived from the kube-system namespace UID). Unreachable contexts are still
	// saved as DISCOVERED connections, so guard against a nil pointer here and
	// leave the server ID empty rather than panicking.
	var k8sServerID string
	if k8sContext.KubernetesServerID != nil {
		k8sServerID = k8sContext.KubernetesServerID.String()
	}

	var connID core.Uuid
	id, err := K8sContextGenerateID(k8sContext)
	if err == nil {
		connID = uuid.FromStringOrNil(id)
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
		"kubernetesServerId": k8sServerID,
	}
	metadata := make(map[string]interface{}, len(_metadata)+len(additionalMetadata))
	for k, v := range _metadata {
		metadata[k] = v
	}

	maps.Copy(metadata, additionalMetadata)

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
		ID:      connID,
		Kind:    "kubernetes",
		Name:    k8sContext.Name,
		Type:    "platform",
		SubType: "orchestrator",
		// Eventually the status would depend on other factors like, whether user administratively processed it or not
		// Is clsuter reachable and other reasons.
		Status:           connections.DISCOVERED,
		MetaData:         metadata,
		CredentialSecret: cred,
	}
	connectionCreated, err := l.saveConnection(conn, resurrectDeleted)
	if err != nil {
		if meshkiterrors.GetCode(err) == ErrResultNotFoundCode {
			// Guarded discovery save refused a deletion record; keep the
			// code so callers can tell "left deleted" from a real failure.
			return connections.Connection{}, err
		}
		return connections.Connection{}, fmt.Errorf("error in saving k8s context %v", err)
	}
	if connectionCreated == nil {
		return connections.Connection{}, ErrPersistConnection(fmt.Errorf("error in saving k8s context: nil connection returned"))
	}

	k8sContext.ConnectionID = connID.String()

	if l.MesheryK8sContextPersister != nil {
		_, _ = l.MesheryK8sContextPersister.SaveMesheryK8sContext(k8sContext)
	}
	return *connectionCreated, nil
}

func (l *DefaultLocalProvider) GetK8sContexts(_, page, pageSize, search, order string, withStatus string, withCredentials bool) ([]byte, error) {
	if page == "" {
		page = "0"
	}
	if pageSize == "" {
		pageSize = "10"
	}

	pg, err := strconv.ParseUint(page, 10, 32)
	if err != nil {
		return nil, ErrPageNumber(err)
	}

	pgs, err := strconv.ParseUint(pageSize, 10, 32)
	if err != nil {
		return nil, ErrPageSize(err)
	}

	return l.MesheryK8sContextPersister.GetMesheryK8sContextsWithStatus(search, order, pg, pgs, withStatus)
}

// GetK8sContext returns the Kubernetes context associated with the given ID or ConnectionID.
// It searches for an exact ID match first before falling back to a dash-normalized form.
// Returns ErrDBConnection if MesheryK8sContextPersister is uninitialized.
func (l *DefaultLocalProvider) GetK8sContext(_, id string) (K8sContext, error) {
	if l.MesheryK8sContextPersister == nil {
		return K8sContext{}, ErrDBConnection
	}
	// Try the exact ID (or ConnectionID fallback in persister) first.
	k8sCtx, err := l.MesheryK8sContextPersister.GetMesheryK8sContext(id)
	if err == nil {
		return k8sCtx, nil
	}
	// Fall back to the legacy dash-normalized UUID form if different from the exact ID.
	idStrWithoutDashes := strings.ReplaceAll(id, "-", "")
	if idStrWithoutDashes != id {
		if k8sCtxNorm, errNorm := l.MesheryK8sContextPersister.GetMesheryK8sContext(idStrWithoutDashes); errNorm == nil {
			return k8sCtxNorm, nil
		}
	}
	return K8sContext{}, err
}

const loadAllK8sContextPageSize = 25

func (l *DefaultLocalProvider) LoadAllK8sContext(token string) ([]*K8sContext, error) {
	page := 0
	pageSize := loadAllK8sContextPageSize
	results := []*K8sContext{}

	for {
		res, err := l.GetK8sContexts(token, strconv.Itoa(page), strconv.Itoa(pageSize), "", "", string(connections.CONNECTED), true)
		if err != nil {
			return results, err
		}

		var k8scontext MesheryK8sContextPage
		err = json.Unmarshal(res, &k8scontext)
		if err != nil {
			obj := "k8s context"
			return nil, ErrUnmarshal(err, obj)
		}
		results = append(results, k8scontext.Contexts...)

		if len(k8scontext.Contexts) == 0 {
			// Stop on an empty page rather than issuing further empty fetches
			// if rows were removed/disconnected between pages, and log if
			// TotalCount still indicated remaining items.
			if (page+1)*pageSize < k8scontext.TotalCount && l.Log != nil {
				l.Log.Warnf("LoadAllK8sContext stopped early on empty page %d (loaded %d of %d)", page, len(results), k8scontext.TotalCount)
			}
			break
		}
		if (page+1)*pageSize >= k8scontext.TotalCount {
			break
		}

		page++
	}

	return results, nil
}

// FetchResults - fetches results from provider backend
func (l *DefaultLocalProvider) FetchResults(_, page, pageSize, _, _, profileID string) ([]byte, error) {
	if page == "" {
		page = "0"
	}
	if pageSize == "" {
		pageSize = "10"
	}
	pg, err := strconv.ParseUint(page, 10, 32)
	if err != nil {
		return nil, ErrPageNumber(err)
	}
	pgs, err := strconv.ParseUint(pageSize, 10, 32)
	if err != nil {
		return nil, ErrPageSize(err)
	}
	return l.ResultPersister.GetResults(pg, pgs, profileID, l.Log)
}

// FetchAllResults - fetches results from provider backend
func (l *DefaultLocalProvider) FetchAllResults(_, page, pageSize, _, _, from, to string) ([]byte, error) {
	if page == "" {
		page = "0"
	}
	if pageSize == "" {
		pageSize = "10"
	}
	pg, err := strconv.ParseUint(page, 10, 32)
	if err != nil {
		return nil, ErrPageNumber(err)
	}
	pgs, err := strconv.ParseUint(pageSize, 10, 32)
	if err != nil {
		return nil, ErrPageSize(err)
	}

	return l.ResultPersister.GetAllResults(pg, pgs, from, to, l.Log)
}

// GetResult - fetches result from provider backend for the given result id
func (l *DefaultLocalProvider) GetResult(_ string, resultID core.Uuid) (*MesheryResult, error) {
	// key := uuid.FromStringOrNil(resultID)
	if resultID == uuid.Nil {
		return nil, ErrResultID
	}
	return l.ResultPersister.GetResult(resultID, l.Log)
}

// PublishResults - publishes results to the provider backend synchronously
func (l *DefaultLocalProvider) PublishResults(req *http.Request, result *MesheryResult, profileID string) (string, error) {
	profileUUID, err := uuid.FromString(profileID)
	if err != nil {
		return "", ErrPerfID(err)
	}

	result.PerformanceProfile = &profileUUID
	data, err := json.Marshal(result)
	if err != nil {
		return "", ErrMarshal(err, "meshery result for shipping")
	}
	user, _ := l.GetUserDetails(req)
	pref, err := l.ReadFromPersister(user.ID.String())
	if err != nil {
		l.Log.Warn(err)
	}

	// The preference only controls sending the result. It is always saved locally.
	// Without a readable preference there is no consent to share, so nothing is sent.
	var resultID string
	if pref != nil && pref.AnonymousPerfResults {
		l.Log.Debug(fmt.Sprintf("Result: %s, size: %d", data, len(data)))
		resultID, _ = l.shipResults(req, data)
	}

	key := uuid.FromStringOrNil(resultID)
	l.Log.Debug(fmt.Sprintf("key: %s, is nil: %t", key.String(), (key == uuid.Nil)))
	if key == uuid.Nil {
		key = uuid.Must(uuid.NewV4())
		result.ID = key
		data, err = json.Marshal(result)
		if err != nil {
			return "", ErrMarshal(err, "Meshery Result for Persisting")
		}
	}
	if err := l.ResultPersister.WriteResult(key, data); err != nil {
		return "", err
	}

	return key.String(), nil
}

// FetchSmiResults - fetches results from provider backend
func (l *DefaultLocalProvider) FetchSmiResults(_ *http.Request, page, pageSize, _, _ string) ([]byte, error) {
	pg, err := strconv.ParseUint(page, 10, 32)
	if err != nil {
		return nil, ErrPageNumber(err)
	}
	pgs, err := strconv.ParseUint(pageSize, 10, 32)
	if err != nil {
		return nil, ErrPageSize(err)
	}
	return l.SmiResultPersister.GetResults(pg, pgs)
}

// FetchSmiResult - fetches results from provider backend
func (l *DefaultLocalProvider) FetchSmiResult(_ *http.Request, _, _, _, _ string, resultID core.Uuid) ([]byte, error) {
	return l.SmiResultPersister.GetResult(resultID)
}

// PublishSmiResults - publishes results to the provider backend synchronously
func (l *DefaultLocalProvider) PublishSmiResults(_ string, result *SmiResult) (string, error) {
	key := uuid.Must(uuid.NewV4())
	result.ID = key
	data, err := json.Marshal(result)
	if err != nil {
		return "", ErrMarshal(err, "Meshery Results for Persisting")
	}

	if err := l.SmiResultPersister.WriteResult(key, data); err != nil {
		return "", err
	}

	return key.String(), nil
}

func providerShippingURL(baseURL, endpoint string) (*url.URL, error) {
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return nil, err
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("provider base URL has unsupported scheme %q", parsed.Scheme)
	}
	if parsed.Hostname() == "" {
		return nil, fmt.Errorf("provider base URL has no host")
	}
	if strings.HasSuffix(parsed.Host, ":") {
		return nil, fmt.Errorf("provider base URL has an empty port")
	}
	if port := parsed.Port(); port != "" {
		portNumber, err := strconv.Atoi(port)
		if err != nil || portNumber < 1 || portNumber > 65535 {
			return nil, fmt.Errorf("provider base URL has invalid port %q", port)
		}
	}
	if parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || strings.Contains(baseURL, "#") {
		return nil, fmt.Errorf("provider base URL must not contain a query or fragment")
	}

	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/" + strings.TrimLeft(endpoint, "/")
	parsed.RawPath = ""
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed, nil
}

func (l *DefaultLocalProvider) shipResults(_ *http.Request, data []byte) (string, error) {
	bf := bytes.NewBuffer(data)
	remoteProviderURL, err := providerShippingURL(l.ProviderBaseURL, "api/performance/results")
	if err != nil {
		l.Log.Warn(ErrUrlParse(err))
		return "", ErrUrlParse(err)
	}
	cReq, err := http.NewRequest(http.MethodPost, remoteProviderURL.String(), bf)
	if err != nil {
		l.Log.Warn(ErrDoRequest(err, http.MethodPost, remoteProviderURL.String()))
		return "", ErrDoRequest(err, http.MethodPost, remoteProviderURL.String())
	}
	cReq.Header.Set("X-API-Key", GlobalTokenForAnonymousResults)
	c := l.httpClient()
	resp, err := c.Do(cReq)
	if err != nil {
		l.Log.Warn(ErrDoRequest(err, cReq.Method, remoteProviderURL.String()))
		return "", ErrDoRequest(err, cReq.Method, remoteProviderURL.String())
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	bdr, err := io.ReadAll(resp.Body)
	if err != nil {
		l.Log.Warn(ErrDataRead(err, "body"))
		return "", nil
	}
	if resp.StatusCode == http.StatusCreated {
		// logrus.Infof("results successfully published to reomote provider")
		idMap := map[string]string{}
		if err = json.Unmarshal(bdr, &idMap); err != nil {
			l.Log.Warn(ErrUnmarshal(err, "body"))
			return "", nil
		}
		resultID, ok := idMap["id"]
		if ok {
			return resultID, nil
		}
		return "", nil
	}
	return "", nil
}

func (l *DefaultLocalProvider) PublishEventToProvider(_ string, _ events.Event) error {
	return nil
}

// PublishMetrics - publishes metrics to the provider backend asynchronously
func (l *DefaultLocalProvider) PublishMetrics(_ string, result *MesheryResult) error {
	const maxPublishMetricsErrorBodyBytes = 1024

	data, err := json.Marshal(result)
	if err != nil {
		return ErrMarshal(err, "Meshery Metrics for shipping")
	}

	l.Log.Debug(fmt.Sprintf("Result: %s, size: %d", data, len(data)))
	bf := bytes.NewBuffer(data)

	remoteProviderURL, err := providerShippingURL(l.ProviderBaseURL, "result/metrics")
	if err != nil {
		l.Log.Warn(ErrUrlParse(err))
		return ErrUrlParse(err)
	}
	cReq, err := http.NewRequest(http.MethodPut, remoteProviderURL.String(), bf)
	if err != nil {
		l.Log.Warn(ErrDoRequest(err, http.MethodPut, remoteProviderURL.String()))
		return ErrDoRequest(err, http.MethodPut, remoteProviderURL.String())
	}
	cReq.Header.Set("X-API-Key", GlobalTokenForAnonymousResults)
	c := l.httpClient()
	resp, err := c.Do(cReq)
	if err != nil {
		l.Log.Warn(ErrDoRequest(err, cReq.Method, remoteProviderURL.String()))
		return ErrDoRequest(err, cReq.Method, remoteProviderURL.String())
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
	bdr, err := io.ReadAll(io.LimitReader(resp.Body, maxPublishMetricsErrorBodyBytes+1))
	if err != nil {
		l.Log.Warn(ErrDataRead(err, "body"))
		return nil
	}
	truncated := len(bdr) > maxPublishMetricsErrorBodyBytes
	if truncated {
		bdr = bdr[:maxPublishMetricsErrorBodyBytes]
		for i := len(bdr) - 1; i >= 0 && len(bdr)-i < utf8.UTFMax; i-- {
			if utf8.RuneStart(bdr[i]) {
				if !utf8.FullRune(bdr[i:]) {
					bdr = bdr[:i]
				}
				break
			}
		}
	}
	obj := "metrics"
	if body := strings.TrimSpace(string(bdr)); body != "" {
		if truncated {
			obj = fmt.Sprintf("metrics: %s... (truncated)", body)
		} else {
			obj = fmt.Sprintf("metrics: %s", body)
		}
	}
	l.Log.Warn(ErrPost(
		fmt.Errorf("unexpected HTTP status %d %s from %s %s", resp.StatusCode, http.StatusText(resp.StatusCode), cReq.Method, remoteProviderURL.String()),
		obj,
		resp.StatusCode,
	))
	return nil
}

// RecordPreferences - records the user preference
func (l *DefaultLocalProvider) RecordPreferences(_ *http.Request, userID string, data *Preference) error {
	return l.WriteToPersister(userID, data)
}

// UpdateToken - specific to remote auth
func (l *DefaultLocalProvider) UpdateToken(http.ResponseWriter, *http.Request) string {
	return ""
}

// TokenHandler - specific to remote auth
func (l *DefaultLocalProvider) TokenHandler(_ http.ResponseWriter, _ *http.Request, _ bool) {
}

// ExtractToken - Returns the auth token and the provider type
func (l *DefaultLocalProvider) ExtractToken(w http.ResponseWriter, _ *http.Request) {
	resp := map[string]interface{}{
		"meshery-provider": l.Name(),
		TokenCookieName:    "",
	}
	l.Log.Debug(fmt.Sprintf("token sent for meshery-provider %v", l.Name()))
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(resp); err != nil {
		errObj := ErrEncoding(err, "token")
		l.Log.Error(errObj)
		httputil.WriteMeshkitError(w, errObj, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := buf.WriteTo(w); err != nil {
		l.Log.Error(ErrEncoding(err, "token"))
	}
}

// SMPTestConfigStore Stores the given PerformanceTestConfig into local datastore
func (l *DefaultLocalProvider) SMPTestConfigStore(_ *http.Request, perfConfig *perfprofile.PerformanceTestConfig) (string, error) {
	uid, err := uuid.NewV4()
	if err != nil {
		return "", ErrGenerateUUID(err)
	}
	perfConfig.ID = uid.String()
	data, err := json.Marshal(perfConfig)
	if err != nil {
		return "", ErrMarshal(err, "test config for persisting")
	}
	return uid.String(), l.TestProfilesPersister.WriteTestConfig(uid, data)
}

// SMPTestConfigGet gets the given PerformanceTestConfig from the local datastore
func (l *DefaultLocalProvider) SMPTestConfigGet(_ *http.Request, testUUID string) (*perfprofile.PerformanceTestConfig, error) {
	uid, err := uuid.FromString(testUUID)
	if err != nil {
		return nil, ErrGenerateUUID(err)
	}
	return l.TestProfilesPersister.GetTestConfig(uid)
}

// SMPTestConfigFetch gets all the PerformanceTestConfigs from the local datastore
func (l *DefaultLocalProvider) SMPTestConfigFetch(_ *http.Request, page, pageSize, _, _ string) ([]byte, error) {
	pg, err := strconv.ParseUint(page, 10, 32)
	if err != nil {
		return nil, ErrPageNumber(err)
	}
	pgs, err := strconv.ParseUint(pageSize, 10, 32)
	if err != nil {
		return nil, ErrPageSize(err)
	}
	return l.TestProfilesPersister.GetTestConfigs(pg, pgs)
}

// SMPTestConfigDelete deletes the given PerformanceTestConfig from the local datastore
func (l *DefaultLocalProvider) SMPTestConfigDelete(_ *http.Request, testUUID string) error {
	uid, err := uuid.FromString(testUUID)
	if err != nil {
		return ErrGenerateUUID(err)
	}
	return l.TestProfilesPersister.DeleteTestConfig(uid)
}

// SaveMesheryPatternSourceContent nothing needs to be done as pattern is saved with source content for local provider
func (l *DefaultLocalProvider) SaveMesheryPatternSourceContent(_, _ string, _ []byte) error {
	return nil
}

func (l *DefaultLocalProvider) SaveMesheryPatternResource(_ string, resource *PatternResource) (*PatternResource, error) {
	return l.MesheryPatternResourcePersister.SavePatternResource(resource)
}

func (l *DefaultLocalProvider) GetMesheryPatternResource(_, resourceID string) (*PatternResource, error) {
	id := uuid.FromStringOrNil(resourceID)
	return l.MesheryPatternResourcePersister.GetPatternResource(id)
}

func (l *DefaultLocalProvider) GetMesheryPatternResources(
	_,
	page,
	pageSize,
	search,
	order,
	name,
	namespace,
	typ,
	oamType string,
) (*PatternResourcePage, error) {
	if page == "" {
		page = "0"
	}
	if pageSize == "" {
		pageSize = "10"
	}

	pg, err := strconv.ParseUint(page, 10, 32)
	if err != nil {
		return nil, ErrPageNumber(err)
	}

	pgs, err := strconv.ParseUint(pageSize, 10, 32)
	if err != nil {
		return nil, ErrPageSize(err)
	}

	return l.MesheryPatternResourcePersister.GetPatternResources(
		search, order, name, namespace, typ, oamType, pg, pgs,
	)
}

func (l *DefaultLocalProvider) DeleteMesheryPatternResource(_, resourceID string) error {
	id := uuid.FromStringOrNil(resourceID)
	return l.MesheryPatternResourcePersister.DeletePatternResource(id)
}

// SaveMesheryPattern saves given pattern with the provider.
//
// Published is reserved for catalog designs, which SeedContent writes through
// MesheryPatternPersister.ReplaceSeededPatterns directly. User saves that set
// Published are rejected here so a catalog refresh cannot delete a user design.
// Normalize first: a client can send "Published" or padded variants, and the
// exact-value check on the raw string would be bypassable.
func (l *DefaultLocalProvider) SaveMesheryPattern(_ string, pattern *MesheryPattern) ([]byte, error) {
	if pattern == nil {
		err := ErrNilPattern()
		return marshalSaveError(err), err
	}
	pattern.Visibility = normalizeVisibility(pattern.Visibility)
	if pattern.Visibility == Published {
		err := ErrPublishedVisibility()
		return marshalSaveError(err), err
	}
	return l.MesheryPatternPersister.SaveMesheryPattern(pattern)
}

// SaveConvertedMesheryPattern persists a design file rewritten by an internal
// format conversion, such as a view/download or clone of a legacy design. It
// allows Published catalog designs to be upgraded in place and is deliberately
// not part of the Provider interface, so user save paths keep using
// SaveMesheryPattern and its Published guard. Visibility is persisted exactly
// as supplied: normalizing a stored legacy value such as "Published" would make
// the row match the catalog deletion predicate on the next refresh.
func (l *DefaultLocalProvider) SaveConvertedMesheryPattern(pattern *MesheryPattern) ([]byte, error) {
	return l.MesheryPatternPersister.SaveConvertedMesheryPattern(pattern)
}

// GetMesheryPatterns gives the patterns stored with the provider
func (l *DefaultLocalProvider) GetMesheryPatterns(_, page, pageSize, search, order, updatedAfter string, visibility []string, _ string, populate []string) ([]byte, error) {
	if page == "" {
		page = "0"
	}
	if pageSize == "" {
		pageSize = "10"
	}

	pg, err := strconv.ParseUint(page, 10, 32)
	if err != nil {
		return nil, ErrPageNumber(err)
	}

	pgs, err := strconv.ParseUint(pageSize, 10, 32)
	if err != nil {
		return nil, ErrPageSize(err)
	}
	return l.MesheryPatternPersister.GetMesheryPatterns(search, order, pg, pgs, updatedAfter, visibility)
}

// GetCatalogMesheryPatterns gives the catalog patterns stored with the provider
func (l *DefaultLocalProvider) GetCatalogMesheryPatterns(_, page, pageSize, search, order, _ string, populate, class, technology, patternType, orgID, workspaceID, userid []string) ([]byte, error) {
	return l.MesheryPatternPersister.GetMesheryCatalogPatterns(page, pageSize, search, order, class, technology, patternType)
}

// PublishCatalogPattern publishes pattern to catalog
// Not supported by local provider
func (l *DefaultLocalProvider) PublishCatalogPattern(_ *http.Request, _ *MesheryCatalogPatternRequestBody) ([]byte, error) {
	return []byte(""), ErrLocalProviderSupport
}

func (l *DefaultLocalProvider) UnPublishCatalogPattern(_ *http.Request, _ *MesheryCatalogPatternRequestBody) ([]byte, error) {
	return []byte(""), ErrLocalProviderSupport
}

// GetMesheryPattern gets pattern for the given patternID
func (l *DefaultLocalProvider) GetMesheryPattern(_ *http.Request, patternID, _ string) ([]byte, error) {
	id := uuid.FromStringOrNil(patternID)
	return l.MesheryPatternPersister.GetMesheryPattern(id)
}

// DeleteMesheryPattern deletes a meshery pattern with the given id
func (l *DefaultLocalProvider) DeleteMesheryPattern(_ *http.Request, patternID string) ([]byte, error) {
	id := uuid.FromStringOrNil(patternID)
	return l.MesheryPatternPersister.DeleteMesheryPattern(id)
}

// DeleteMesheryPatterns deletes the meshery patterns specified in the given request body
func (l *DefaultLocalProvider) DeleteMesheryPatterns(_ *http.Request, patterns MesheryPatternDeleteRequestBody) ([]byte, error) {
	return l.MesheryPatternPersister.DeleteMesheryPatterns(patterns)
}

// CloneMesheryPattern clones a meshery pattern with the given id
func (l *DefaultLocalProvider) CloneMesheryPattern(_ *http.Request, patternID string, clonePatternRequest *MesheryClonePatternRequestBody) ([]byte, error) {
	return l.MesheryPatternPersister.CloneMesheryPattern(patternID, clonePatternRequest)
}

// GetDesignSourceContent returns design source-content from provider
func (l *DefaultLocalProvider) GetDesignSourceContent(_, designID string) ([]byte, error) {
	id := uuid.FromStringOrNil(designID)
	return l.MesheryPatternPersister.GetMesheryPatternSource(id)
}

// RemotePatternFile takes in the
func (l *DefaultLocalProvider) RemotePatternFile(_ *http.Request, resourceURL, path string, save bool) ([]byte, error) {
	parsedURL, err := url.Parse(resourceURL)
	if err != nil {
		return nil, err
	}

	// Check if hostname is github
	if parsedURL.Host == "github.com" {
		parsedPath := strings.Split(parsedURL.Path, "/")
		if len(parsedPath) < 3 {
			return nil, fmt.Errorf("malformed URL: url should be of type github.com/<owner>/<repo>/[branch]")
		}
		if len(parsedPath) >= 4 && (parsedPath[3] == "tree" || parsedPath[3] == "blob") {
			parsedPath = append(parsedPath[0:3], parsedPath[4:]...)
		}

		owner := parsedPath[1]
		repo := parsedPath[2]
		// Left empty when the link names no branch: the walker then clones the default branch of the repo.
		branch := ""

		if len(parsedPath) >= 4 && parsedPath[3] != "" {
			branch = parsedPath[3]
		}
		if path == "" && len(parsedPath) > 4 {
			path = strings.Join(parsedPath[4:], "/")
		}

		pfs, err := githubRepoPatternScan(owner, repo, path, branch)
		if err != nil {
			return nil, err
		}

		if save {
			return l.MesheryPatternPersister.SaveMesheryPatterns(pfs)
		}

		return json.Marshal(pfs)
	}

	// Fallback to generic HTTP import
	pfs, err := genericHTTPPatternFile(resourceURL, l.Log)
	if err != nil {
		return nil, err
	}
	if save {
		return l.MesheryPatternPersister.SaveMesheryPatterns(pfs)
	}

	return json.Marshal(pfs)
}

// SaveMesheryFilter saves given filter with the provider
func (l *DefaultLocalProvider) SaveMesheryFilter(_ string, filter *MesheryFilter) ([]byte, error) {
	return l.MesheryFilterPersister.SaveMesheryFilter(filter)
}

// GetMesheryFilters gives the filters stored with the provider
func (l *DefaultLocalProvider) GetMesheryFilters(_, page, pageSize, search, order string, visibility []string) ([]byte, error) {
	if page == "" {
		page = "0"
	}
	if pageSize == "" {
		pageSize = "10"
	}

	pg, err := strconv.ParseUint(page, 10, 32)
	if err != nil {
		return nil, ErrPageNumber(err)
	}

	pgs, err := strconv.ParseUint(pageSize, 10, 32)
	if err != nil {
		return nil, ErrPageSize(err)
	}

	return l.MesheryFilterPersister.GetMesheryFilters(search, order, pg, pgs, visibility)
}

// GetCatalogMesheryFilters gives the catalog filters stored with the provider
func (l *DefaultLocalProvider) GetCatalogMesheryFilters(_ string, page, pageSize, search, order string) ([]byte, error) {
	return l.MesheryFilterPersister.GetMesheryCatalogFilters(page, pageSize, search, order)
}

// PublishCatalogFilter publishes filter to catalog
// Not supported by local provider
func (l *DefaultLocalProvider) PublishCatalogFilter(_ *http.Request, _ *MesheryCatalogFilterRequestBody) ([]byte, error) {
	return []byte(""), nil
}

func (l *DefaultLocalProvider) UnPublishCatalogFilter(_ *http.Request, _ *MesheryCatalogFilterRequestBody) ([]byte, error) {
	return []byte(""), ErrLocalProviderSupport
}

// GetMesheryFilterFile gets filter for the given filterID without the metadata
func (l *DefaultLocalProvider) GetMesheryFilterFile(_ *http.Request, filterID string) ([]byte, error) {
	id := uuid.FromStringOrNil(filterID)
	return l.MesheryFilterPersister.GetMesheryFilterFile(id)
}

// GetMesheryFilter gets filter for the given filterID
func (l *DefaultLocalProvider) GetMesheryFilter(_ *http.Request, filterID string) ([]byte, error) {
	id := uuid.FromStringOrNil(filterID)
	return l.MesheryFilterPersister.GetMesheryFilter(id)
}

// DeleteMesheryFilter deletes a meshery filter with the given id
func (l *DefaultLocalProvider) DeleteMesheryFilter(_ *http.Request, filterID string) ([]byte, error) {
	id := uuid.FromStringOrNil(filterID)
	return l.MesheryFilterPersister.DeleteMesheryFilter(id)
}

// CloneMesheryFilter clones a meshery filter with the given id
func (l *DefaultLocalProvider) CloneMesheryFilter(_ *http.Request, filterID string, cloneFilterRequest *MesheryCloneFilterRequestBody) ([]byte, error) {
	return l.MesheryFilterPersister.CloneMesheryFilter(filterID, cloneFilterRequest)
}

// RemoteFilterFile takes in the
func (l *DefaultLocalProvider) RemoteFilterFile(_ *http.Request, resourceURL, path string, save bool, resource string) ([]byte, error) {
	parsedURL, err := url.Parse(resourceURL)
	if err != nil {
		return nil, err
	}

	// Check if hostname is github
	if parsedURL.Host == "github.com" {
		parsedPath := strings.Split(parsedURL.Path, "/")
		if len(parsedPath) < 3 {
			return nil, fmt.Errorf("malformed URL: url should be of type github.com/<owner>/<repo>/[branch]")
		}
		if len(parsedPath) >= 4 && (parsedPath[3] == "tree" || parsedPath[3] == "blob") {
			parsedPath = append(parsedPath[0:3], parsedPath[4:]...)
		}

		owner := parsedPath[1]
		repo := parsedPath[2]
		// Left empty when the link names no branch: the walker then clones the default branch of the repo.
		branch := ""

		if len(parsedPath) >= 4 && parsedPath[3] != "" {
			branch = parsedPath[3]
		}
		if path == "" && len(parsedPath) > 4 {
			path = strings.Join(parsedPath[4:], "/")
		}
		ffs, err := githubRepoFilterScan(owner, repo, path, branch)
		if err != nil {
			return nil, err
		}

		if save {
			return l.MesheryFilterPersister.SaveMesheryFilters(ffs)
		}

		return json.Marshal(ffs)
	}

	// Fallback to generic HTTP import
	ffs, err := genericHTTPFilterFile(resourceURL, l.Log)
	if err != nil {
		return nil, err
	}
	if save {
		return l.MesheryFilterPersister.SaveMesheryFilters(ffs)
	}

	return json.Marshal(ffs)
}

// GetApplicationSourceContent returns application source-content from provider
func (l *DefaultLocalProvider) GetApplicationSourceContent(_ *http.Request, applicationID string) ([]byte, error) {
	id := uuid.FromStringOrNil(applicationID)
	return l.MesheryApplicationPersister.GetMesheryApplicationSource(id)
}

// GetMesheryApplications gives the applications stored with the provider
func (l *DefaultLocalProvider) GetMesheryApplications(_, page, pageSize, search, order string, updatedAfter string) ([]byte, error) {
	if page == "" {
		page = "0"
	}
	if pageSize == "" {
		pageSize = "10"
	}

	pg, err := strconv.ParseUint(page, 10, 32)
	if err != nil {
		return nil, ErrPageNumber(err)
	}

	pgs, err := strconv.ParseUint(pageSize, 10, 32)
	if err != nil {
		return nil, ErrPageSize(err)
	}

	return l.MesheryApplicationPersister.GetMesheryApplications(search, order, pg, pgs, updatedAfter)
}

// GetMesheryApplication gets application for the given applicationID
func (l *DefaultLocalProvider) GetMesheryApplication(_ *http.Request, applicationID string) ([]byte, error) {
	id := uuid.FromStringOrNil(applicationID)
	return l.MesheryApplicationPersister.GetMesheryApplication(id)
}

// DeleteMesheryApplication deletes a meshery application with the given id
func (l *DefaultLocalProvider) DeleteMesheryApplication(_ *http.Request, applicationID string) ([]byte, error) {
	id := uuid.FromStringOrNil(applicationID)
	return l.MesheryApplicationPersister.DeleteMesheryApplication(id)
}

func (l *DefaultLocalProvider) ShareDesign(_ *http.Request) (int, error) {
	return http.StatusForbidden, ErrLocalProviderSupport
}

func (l *DefaultLocalProvider) ShareFilter(_ *http.Request) (int, error) {
	return http.StatusForbidden, ErrLocalProviderSupport
}

// SavePerformanceProfile saves given performance profile with the provider
func (l *DefaultLocalProvider) SavePerformanceProfile(_ string, performanceProfile *PerformanceProfile) ([]byte, error) {
	if performanceProfile == nil {
		return nil, fmt.Errorf("performance profile is nil")
	}

	if performanceProfile.ID == (core.Uuid{}) {
		uid, err := uuid.NewV4()
		if err != nil {
			return nil, ErrGenerateUUID(err)
		}
		performanceProfile.ID = uid
	}

	if performanceProfile.Metadata == nil {
		performanceProfile.Metadata = core.Map{}
	}

	if err := l.PerformanceProfilesPersister.SavePerformanceProfile(performanceProfile.ID, performanceProfile); err != nil {
		return nil, err
	}

	// Respond with the stored profile: an edit does not carry createdAt.
	stored, err := l.PerformanceProfilesPersister.GetPerformanceProfile(performanceProfile.ID)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(stored)
	if err != nil {
		return nil, ErrMarshal(err, "Perf Profile for persisting")
	}
	return data, nil
}

// GetPerformanceProfiles gives the performance profiles stored with the provider
func (l *DefaultLocalProvider) GetPerformanceProfiles(_, page, pageSize, search, order string) ([]byte, error) {
	if page == "" {
		page = "0"
	}
	if pageSize == "" {
		pageSize = "10"
	}

	pg, err := strconv.ParseUint(page, 10, 32)
	if err != nil {
		return nil, ErrPageNumber(err)
	}

	pgs, err := strconv.ParseUint(pageSize, 10, 32)
	if err != nil {
		return nil, ErrPageSize(err)
	}

	return l.PerformanceProfilesPersister.GetPerformanceProfiles("", search, order, pg, pgs)
}

// GetPerformanceProfile gets performance profile for the given performance profileID
func (l *DefaultLocalProvider) GetPerformanceProfile(_ *http.Request, performanceProfileID string) ([]byte, error) {
	uid, err := uuid.FromString(performanceProfileID)
	if err != nil {
		return nil, ErrPerfID(err)
	}

	profile, err := l.PerformanceProfilesPersister.GetPerformanceProfile(uid)
	if err != nil {
		return nil, err
	}

	profileJSON, err := json.Marshal(profile)
	if err != nil {
		return nil, ErrMarshal(err, "Perf Profile")
	}

	return profileJSON, nil
}

// DeletePerformanceProfile deletes a meshery performance profile with the given id
func (l *DefaultLocalProvider) DeletePerformanceProfile(_ *http.Request, performanceProfileID string) ([]byte, error) {
	uid, err := uuid.FromString(performanceProfileID)
	if err != nil {
		return nil, ErrPerfID(err)
	}

	return l.PerformanceProfilesPersister.DeletePerformanceProfile(uid)
}

// SaveSchedule saves a schedule
func (l *DefaultLocalProvider) SaveSchedule(_ string, _ *Schedule) ([]byte, error) {
	return []byte{}, ErrLocalProviderSupport
}

// GetSchedules gets the schedules stored by the current user
func (l *DefaultLocalProvider) GetSchedules(_ *http.Request, _, _, _ string) ([]byte, error) {
	return []byte{}, ErrLocalProviderSupport
}

// GetSchedule gets a schedule with the given id
func (l *DefaultLocalProvider) GetSchedule(_ *http.Request, _ string) ([]byte, error) {
	return []byte{}, ErrLocalProviderSupport
}

// DeleteSchedule deletes a schedule with the given id
func (l *DefaultLocalProvider) DeleteSchedule(_ *http.Request, _ string) ([]byte, error) {
	return []byte{}, ErrLocalProviderSupport
}

func (l *DefaultLocalProvider) ExtensionProxy(_ *http.Request) (*ExtensionProxyResponse, error) {
	return nil, ErrLocalProviderSupport
}

func (l *DefaultLocalProvider) SaveConnection(conn *connections.ConnectionPayload, _ string, _ bool) (*connections.Connection, error) {
	return l.saveConnection(conn, true)
}

// SaveConnectionUnlessDeleted is the background-writer save: it refuses to
// recreate a connection the user deleted (see
// ConnectionPersister.SaveConnectionUnlessDeleted).
func (l *DefaultLocalProvider) SaveConnectionUnlessDeleted(conn *connections.ConnectionPayload, _ string) (*connections.Connection, error) {
	return l.saveConnection(conn, false)
}

func (l *DefaultLocalProvider) saveConnection(conn *connections.ConnectionPayload, resurrectDeleted bool) (*connections.Connection, error) {
	id := uuid.Nil
	if conn.ID != uuid.Nil {
		id = conn.ID
	}
	connection := &connections.Connection{
		ID:             id,
		Name:           conn.Name,
		CredentialID:   connectionCredentialID(conn.CredentialID),
		ConnectionType: conn.Type,
		SubType:        conn.SubType,
		Kind:           conn.Kind,
		Metadata:       conn.MetaData,
		Status:         conn.Status,
		Owner:          &uuid.Nil,
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	}
	var connectionCreated *connections.Connection
	var err error
	if resurrectDeleted {
		connectionCreated, err = l.ConnectionPersister.SaveConnection(connection)
	} else {
		connectionCreated, err = l.ConnectionPersister.SaveConnectionUnlessDeleted(connection)
	}
	if err != nil {
		return nil, err
	}
	return connectionCreated, nil
}

func connectionCredentialID(credentialID *core.Uuid) *core.Uuid {
	if credentialID != nil {
		return credentialID
	}
	return new(core.Uuid) // compatibility
}

func (l *DefaultLocalProvider) GetConnections(_ *http.Request, userID string, page, pageSize int, search, order string, filter string, status []string, kind []string, connType []string, name string) (*connections.ConnectionPage, error) {
	connectionsPage, err := l.ConnectionPersister.GetConnections(search, order, page, pageSize, filter, status, kind, connType, name)
	if err != nil {
		return nil, err
	}
	return connectionsPage, nil
}

func (l *DefaultLocalProvider) GetConnectionByID(token string, connectionID core.Uuid) (*connections.Connection, int, error) {
	connection, err := l.ConnectionPersister.GetConnection(connectionID, "")
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, http.StatusNotFound, err
		}
		return nil, http.StatusInternalServerError, err
	}
	return connection, http.StatusOK, err
}

// GetConnectionByIDIncludingDeleted returns the stored connection even when
// it is a deletion record. Only auto-registration uses it, to leave a
// deleted connection deleted on rediscovery; every operational lookup goes
// through GetConnectionByID, where a deleted connection is not found.
func (l *DefaultLocalProvider) GetConnectionByIDIncludingDeleted(token string, connectionID core.Uuid) (*connections.Connection, int, error) {
	connection, err := l.ConnectionPersister.GetConnectionIncludingDeleted(connectionID, "")
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, http.StatusNotFound, err
		}
		return nil, http.StatusInternalServerError, err
	}
	return connection, http.StatusOK, err
}

func (l *DefaultLocalProvider) UpdateConnection(_ *http.Request, connection *connections.Connection) (*connections.Connection, error) {
	return l.ConnectionPersister.UpdateConnectionByID(connection)
}

func (l *DefaultLocalProvider) UpdateConnectionStatusByID(token string, connectionID core.Uuid, connectionStatus connections.ConnectionStatus) (*connections.Connection, int, error) {
	updatedConnection, err := l.ConnectionPersister.UpdateConnectionStatusByID(connectionID, connectionStatus)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	return updatedConnection, http.StatusOK, nil
}

// UpdateConnectionStatusIf updates a connection's status to newStatus only
// when its stored status is one of fromStatuses, and reports whether the
// write applied. The check and the write are a single UPDATE ... WHERE
// status IN (...) statement in the local store, so no concurrent status
// change can slip between them (issue #23248).
func (l *DefaultLocalProvider) UpdateConnectionStatusIf(token string, connectionID core.Uuid, fromStatuses []connections.ConnectionStatus, newStatus connections.ConnectionStatus) (bool, *connections.Connection, error) {
	applied, updatedConnection, err := l.ConnectionPersister.UpdateConnectionStatusIf(connectionID, fromStatuses, newStatus)
	if err != nil {
		return false, nil, err
	}
	return applied, updatedConnection, nil
}

// UpdateConnectionMetadataFieldIfConnected sets or removes one metadata field
// only while the connection is still connected and matches the caller's
// snapshot, preserving the latest stored endpoint and credential, and reports
// whether the write applied.
func (l *DefaultLocalProvider) UpdateConnectionMetadataFieldIfConnected(token string, connectionID core.Uuid, expectedUpdatedAt time.Time, field string, value any) (bool, *connections.Connection, error) {
	return l.ConnectionPersister.UpdateConnectionMetadataFieldIfConnected(connectionID, expectedUpdatedAt, field, value)
}

// UpdateConnectionById updates an existing connection identified by connId (or
// conn.ID when connId is not set), backfilling any fields omitted by the
// partial payload and preserving the connection's original creation time and
// owner.
func (l *DefaultLocalProvider) UpdateConnectionById(token string, conn *connections.ConnectionPayload, connId string) (*connections.Connection, error) {
	if l == nil || l.ConnectionPersister == nil {
		return nil, ErrDBConnection
	}
	if conn == nil {
		return nil, ErrDBPut(stderrors.New("connection payload cannot be nil"))
	}
	// A payload that omits `id` (e.g. an RTK mutation that only forwards
	// status+metadata) needs the URL id to target the existing row. Fail fast on
	// an unparseable connId rather than attempting an update without an ID.
	id := conn.ID
	if id == uuid.Nil {
		parsedID, err := uuid.FromString(connId)
		if err != nil {
			return nil, err
		}
		id = parsedID
	}
	if id == uuid.Nil {
		return nil, ErrResultNotFound(gorm.ErrRecordNotFound)
	}
	conn.ID = id
	// A partial payload (e.g. the UI's connect action sending only {status}, or an
	// FSM status transition sending only {kind, metadata, status}) must not
	// clobber the columns it omits — UpdateConnection writes every column.
	// Backfill omitted fields and immutable row metadata from the persisted row.
	existing, gerr := l.ConnectionPersister.GetConnectionIncludingDeleted(id, "")
	if gerr != nil {
		if stderrors.Is(gerr, gorm.ErrRecordNotFound) {
			return nil, ErrResultNotFound(gerr)
		}
		return nil, ErrDBRead(gerr)
	}
	if existing != nil && existing.DeletedAt.Valid {
		return nil, ErrResultNotFound(gorm.ErrRecordNotFound)
	}
	createdAt := time.Now()
	var owner *core.Uuid
	if existing != nil {
		connections.MergePayloadOntoExisting(conn, existing)
		if !existing.CreatedAt.IsZero() {
			createdAt = existing.CreatedAt
		}
		owner = existing.Owner
	}
	connection := connections.Connection{
		ID:             id,
		Name:           conn.Name,
		ConnectionType: conn.Type,
		SubType:        conn.SubType,
		Kind:           conn.Kind,
		Metadata:       conn.MetaData,
		Status:         conn.Status,
		Owner:          owner,
		CreatedAt:      createdAt,
		UpdatedAt:      time.Now(),
		CredentialID:   conn.CredentialID,
	}
	return l.UpdateConnection(nil, &connection)
}

func (l *DefaultLocalProvider) DeleteConnection(_ *http.Request, connectionID core.Uuid) (*connections.Connection, error) {
	return l.ConnectionPersister.DeleteConnectionById(connectionID)
}

func (l *DefaultLocalProvider) DeleteMesheryConnection() error {
	mesheryConnectionID := uuid.FromStringOrNil(viper.GetString("INSTANCE_ID"))
	_, err := l.DeleteConnection(nil, mesheryConnectionID)
	return err
}

// LogoutMesheryServer is a no-op for the local provider: there is no
// remote session to revoke.
func (l *DefaultLocalProvider) LogoutMesheryServer() error {
	return nil
}

// GetGenericPersister - to return persister
func (l *DefaultLocalProvider) GetGenericPersister() *database.Handler {
	return l.GenericPersister
}

// SetKubeClient - to set meshery kubernetes client
func (l *DefaultLocalProvider) SetKubeClient(client *mesherykube.Client) {
	l.KubeClient = client
}

// GetKubeClient - to get meshery kubernetes client
func (l *DefaultLocalProvider) GetKubeClient() *mesherykube.Client {
	return l.KubeClient
}

// SeedContent seeds the built-in default organization and imports catalog
// patterns for the Local provider. SeedDefaultOrganization runs first so
// catalog errors or early returns cannot leave the provider without an
// organization.
func (l *DefaultLocalProvider) SeedContent(log logger.Handler) {
	if err := l.SeedDefaultOrganization(); err != nil {
		log.Error(err)
	}

	seedContents := []string{"Pattern"}

	// Use the relative directory for patterns
	catalogDir := filepath.Join("..", "..", "docs", "data", "catalog")

	for _, seedContent := range seedContents {
		switch seedContent {
		case "Pattern":
			files, err := walker.WalkLocalDirectory(catalogDir)
			if err != nil {
				log.Error(err)
				return
			}

			seeded := make([]*MesheryPattern, 0, len(files))
			for _, file := range files {
				if file.Name != "design.yml" && file.Name != "design.yaml" {
					continue
				}

				patternName, err := GetPatternName(file.Content)
				if err != nil {
					log.Error(ErrGettingSeededComponents(err, seedContent+"s"))
					return
				}

				id, err := uuid.NewV4()
				if err != nil {
					log.Error(ErrGettingSeededComponents(err, seedContent+"s"))
					return
				}

				seeded = append(seeded, &MesheryPattern{
					PatternFile: file.Content,
					Name:        patternName,
					ID:          &id,
					Visibility:  Published,
					Location: map[string]interface{}{
						"host":   "",
						"path":   "",
						"type":   "local",
						"branch": "",
					},
				})
			}

			if len(seeded) == 0 {
				log.Error(ErrGettingSeededComponents(
					fmt.Errorf("no catalog designs found under %s", catalogDir), seedContent+"s"))
				return
			}

			if err := l.MesheryPatternPersister.ReplaceSeededPatterns(seeded); err != nil {
				log.Error(ErrGettingSeededComponents(err, seedContent+"s"))
			}
		}
	}
}

// SeedDefaultOrganization creates the built-in "My Org" organization when none
// exists. The count guard makes it idempotent, so it is safe to call from any
// path that may run against an already-populated database.
func (l *DefaultLocalProvider) SeedDefaultOrganization() error {
	count, err := l.OrganizationPersister.GetOrganizationsCount()
	if err != nil {
		return ErrGettingSeededComponents(err, "organization")
	}
	if count != 0 {
		return nil
	}

	org := &organization.Organization{
		ID:          uuid.Must(uuid.NewV4()),
		Name:        "My Org",
		Country:     "",
		Region:      "",
		Description: "This is default organization",
		Owner:       uuid.Nil,
	}
	if _, err := l.OrganizationPersister.SaveOrganization(org); err != nil {
		return ErrSavingSeededComponents(err, "organization")
	}
	return nil
}

func (l *DefaultLocalProvider) Cleanup() error {
	if err := l.MesheryK8sContextPersister.DB.Migrator().DropTable(&K8sContext{}); err != nil {
		return err
	}
	if err := l.MesheryK8sContextPersister.DB.Migrator().DropTable(&connections.Connection{}); err != nil {
		return err
	}
	if err := l.MesheryK8sContextPersister.DB.Migrator().DropTable(&MesheryPattern{}); err != nil {
		return err
	}
	if err := l.MesheryK8sContextPersister.DB.Migrator().DropTable(&MesheryApplication{}); err != nil {
		return err
	}

	if err := l.KeyPersister.DB.Migrator().DropTable(&Key{}); err != nil {
		return err
	}

	return l.MesheryK8sContextPersister.DB.Migrator().DropTable(&MesheryFilter{})
}

func (l *DefaultLocalProvider) SaveUserCredential(token string, credential *Credential) (*Credential, error) {
	// The Credential schema has no primary-key default, so a credential created
	// without an explicit ID would be persisted with the nil UUID
	// (00000000-0000-0000-0000-000000000000). The first such insert succeeds and
	// every subsequent one fails with "UNIQUE constraint failed: credentials.id".
	// Mint a fresh UUID whenever one is not already supplied.
	if credential.ID.IsNil() {
		newID, err := uuid.NewV4()
		if err != nil {
			return nil, fmt.Errorf("error saving user credentials: unable to generate credential id: %w", err)
		}
		credential.ID = newID
	}
	toSave := *credential
	if len(toSave.Secret) > 0 {
		encSecret, err := serverutils.EncryptMapAtRest(toSave.Secret)
		if err != nil {
			return nil, fmt.Errorf("error encrypting user credentials: %w", err)
		}
		toSave.Secret = encSecret
	}
	result := l.GetGenericPersister().Table("credentials").Create(&toSave)
	if result.Error != nil {
		return nil, fmt.Errorf("error saving user credentials: %v", result.Error)
	}
	toSave.Secret = credential.Secret
	return &toSave, nil
}

func (l *DefaultLocalProvider) GetCredentialByID(token string, credentialID core.Uuid) (*Credential, int, error) {
	credential := &Credential{}
	result := l.GetGenericPersister().Model(&Credential{}).Where("id = ? AND deleted_at is NULL", credentialID).First(credential)
	if result.Error != nil {
		if result.Error == gorm.ErrRecordNotFound {
			return nil, http.StatusNotFound, fmt.Errorf("credential with id %s not found", credentialID)
		}
		return nil, http.StatusInternalServerError, fmt.Errorf("error retrieving credential with id %s: %v", credentialID, result.Error)
	}
	if credential.Secret != nil {
		decSecret, err := serverutils.DecryptMapAtRest(credential.Secret)
		if err != nil {
			// Clear the encrypted/corrupted secret while returning the credential
			// metadata so callers can enforce ownership checks before surfacing 500.
			credential.Secret = nil
			return credential, http.StatusInternalServerError, fmt.Errorf("error decrypting credential with id %s: %w", credentialID, err)
		}
		credential.Secret = decSecret
	}
	return credential, http.StatusOK, nil
}

func (l *DefaultLocalProvider) GetUserCredentials(_ *http.Request, userID string, page, pageSize int, search, order string) (*CredentialsPage, error) {
	result := l.GetGenericPersister().Model(&Credential{}).Select("*").Where("user_id=? and deleted_at is NULL", userID)
	if result.Error != nil {
		return nil, result.Error
	}
	if search != "" {
		like := "%" + strings.ToLower(search) + "%"
		result = result.Where("(lower(name) like ?)", like)
	}

	order = SanitizeOrderInput(order, []string{"created_at", "updated_at", "name"})
	result = result.Order(order)

	var count int64
	if err := result.Count(&count).Error; err != nil {
		return nil, fmt.Errorf("error retrieving count of credentials for user id: %s - %v", userID, err)
	}

	var credentialsList []Credential
	if count > 0 {
		if err := result.Offset(page * pageSize).Limit(pageSize).Find(&credentialsList).Error; err != nil {
			if err != gorm.ErrRecordNotFound {
				return nil, fmt.Errorf("error retrieving credentials for user id: %s - %v", userID, err)
			}
		}
		for i := range credentialsList {
			if credentialsList[i].Secret != nil {
				decSecret, err := serverutils.DecryptMapAtRest(credentialsList[i].Secret)
				if err != nil {
					return nil, fmt.Errorf("error decrypting credential with id %s: %w", credentialsList[i].ID, err)
				}
				credentialsList[i].Secret = decSecret
			}
		}
	}

	credentialsPage := &CredentialsPage{
		Credentials: credentialsList,
		Page:        page,
		PageSize:    pageSize,
		TotalCount:  int(count),
	}

	if result.Error != nil {
		return nil, fmt.Errorf("error getting user credentials: %v", result.Error)
	}
	return credentialsPage, nil
}

func (l *DefaultLocalProvider) UpdateUserCredential(_ *http.Request, credential *Credential) (*Credential, error) {
	updatedCredential := &Credential{}
	migratedLegacyStringSecret := false
	err := l.GetGenericPersister().Transaction(func(tx *gorm.DB) error {
		live := tx.Model(&Credential{}).Where("user_id = ? AND id = ? AND deleted_at is NULL", credential.UserId, credential.ID).Session(&gorm.Session{})
		// Updates on a missing or deleted row matches nothing and is not an
		// error, so look the credential up first.
		if err := live.First(updatedCredential).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrResultNotFound(fmt.Errorf("credential with id %s not found", credential.ID))
			}
			return fmt.Errorf("error getting user credential: %v", err)
		}
		toUpdate := *credential
		typeChanged := toUpdate.Type != "" && !strings.EqualFold(toUpdate.Type, updatedCredential.Type)
		if !typeChanged {
			if updatedCredential.Secret != nil {
				decSecret, err := serverutils.DecryptMapAtRest(updatedCredential.Secret)
				if err != nil {
					return fmt.Errorf("error decrypting credential with id %s: %w", credential.ID, err)
				}
				updatedCredential.Secret = decSecret
			}
			toUpdate.Secret, migratedLegacyStringSecret = mergeCredentialSecretsForType(updatedCredential.Type, updatedCredential.Secret, credential.Secret)
		} else if toUpdate.Secret == nil {
			toUpdate.Secret = core.Map{}
		}
		clearSecret := len(toUpdate.Secret) == 0 && (typeChanged || len(updatedCredential.Secret) > 0)
		if len(toUpdate.Secret) > 0 {
			encSecret, err := serverutils.EncryptMapAtRest(toUpdate.Secret)
			if err != nil {
				return fmt.Errorf("error encrypting user credentials: %w", err)
			}
			toUpdate.Secret = encSecret
		}
		if err := live.Updates(&toUpdate).Error; err != nil {
			return fmt.Errorf("error updating user credential: %v", err)
		}
		// GORM's struct Updates ignores an empty map, so clear stale secret keys explicitly.
		if clearSecret {
			if err := live.Update("secret", core.Map{}).Error; err != nil {
				return fmt.Errorf("error clearing credential secret: %v", err)
			}
		}
		if err := live.First(updatedCredential).Error; err != nil {
			return fmt.Errorf("error getting updated user credential: %v", err)
		}
		if updatedCredential.Secret != nil {
			decSecret, err := serverutils.DecryptMapAtRest(updatedCredential.Secret)
			if err != nil {
				return fmt.Errorf("error decrypting updated credential with id %s: %w", credential.ID, err)
			}
			updatedCredential.Secret = decSecret
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if migratedLegacyStringSecret && l.Log != nil {
		l.Log.Info("Migrated legacy string credential secret to canonical auth field")
	}
	return updatedCredential, nil
}

func (l *DefaultLocalProvider) DeleteUserCredential(req *http.Request, credentialID core.Uuid) (*Credential, error) {
	// Fail-closed: require an authenticated user in the request context. An unscoped delete is never permitted.
	if req == nil {
		return nil, ErrResultNotFound(fmt.Errorf("credential with id %s not found", credentialID))
	}
	user, ok := req.Context().Value(UserCtxKey).(*User)
	if !ok || user == nil || user.ID == uuid.Nil {
		return nil, ErrResultNotFound(fmt.Errorf("credential with id %s not found", credentialID))
	}

	delCredential := &Credential{}
	// Only a live credential matching both credentialID and the caller's user_id can be deleted.
	result := l.GetGenericPersister().Model(&Credential{}).
		Where("id = ? AND user_id = ? AND deleted_at is NULL", credentialID, user.ID).
		Update("deleted_at", time.Now())
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, ErrResultNotFound(fmt.Errorf("credential with id %s not found", credentialID))
	}
	if err := l.GetGenericPersister().Where("id = ?", credentialID).First(delCredential).Error; err != nil {
		return nil, err
	}
	return delCredential, nil
}

// GetOrganizations returns the list of organizations
func (l *DefaultLocalProvider) GetOrganizations(_, page, pageSize, search, order, updatedAfter string) ([]byte, error) {
	if page == "" {
		page = "0"
	}
	if pageSize == "" {
		pageSize = "10"
	}

	pg, err := strconv.ParseUint(page, 10, 32)
	if err != nil {
		return nil, ErrPageNumber(err)
	}

	// "all" lists every organization unpaginated, as the workspace and
	// environment listings already do. mesheryctl organization --count sends it.
	all := pageSize == "all"
	var pgs uint64
	if !all {
		pgs, err = strconv.ParseUint(pageSize, 10, 32)
		if err != nil {
			return nil, ErrPageSize(err)
		}
	}

	return l.OrganizationPersister.GetOrganizations(search, order, pg, pgs, all, updatedAfter)
}

// GetUsersKeys returns the list of keys for one organization. The local
// provider serves a single-user deployment, so there is no per-caller
// membership to enforce here; but the organization scope is still
// required at this layer, matching the handler contract: an empty or
// nil-UUID identifier is rejected instead of returning the whole
// catalogue unscoped, and a named organization that does not exist is
// reported as a 404 so callers cannot mistake a mistyped or foreign
// organization identifier for a valid one.
func (l *DefaultLocalProvider) GetUsersKeys(_, _, _, search, order, updatedAfter string, orgID string) ([]byte, error) {
	orgUUID, err := uuid.FromString(orgID)
	if err != nil || orgUUID == uuid.Nil {
		if orgID == "" {
			return nil, ErrInvalidUUID(errors.New("organization ID is required"))
		}
		if err != nil {
			return nil, ErrInvalidUUID(err)
		}
		return nil, ErrInvalidUUID(fmt.Errorf("invalid organization ID %q: must not be the nil UUID", orgID))
	}
	if _, err := l.OrganizationPersister.GetOrganzation(orgUUID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrResultNotFound(fmt.Errorf("organization with ID %s not found", orgID))
		}
		return nil, err
	}

	keys, err := l.KeyPersister.GetUsersKeys(search, order, updatedAfter)
	if err != nil {
		return nil, err
	}
	return keys, nil
}

// GetUsersKey returns the key for the given keyID
func (l *DefaultLocalProvider) GetUsersKey(_ *http.Request, keyID string) ([]byte, error) {
	id := uuid.FromStringOrNil(keyID)
	return l.KeyPersister.GetUsersKey(id)
}

// SaveUsersKey saves the given keys with the provider
func (l *DefaultLocalProvider) SaveUsersKey(_ string, keys []Key) ([]Key, error) {
	return l.KeyPersister.SaveUsersKeys(keys)
}

func (l *DefaultLocalProvider) GetWorkspaces(_, page, pageSize, search, order, filter string, orgID string) ([]byte, error) {
	return l.WorkspacePersister.GetWorkspaces(orgID, search, order, page, pageSize, filter)
}

func (l *DefaultLocalProvider) GetWorkspaceByID(_ *http.Request, workspaceID string, _ string) ([]byte, error) {
	id := uuid.FromStringOrNil(workspaceID)
	return l.WorkspacePersister.GetWorkspaceByID(id)
}

func (l *DefaultLocalProvider) DeleteWorkspace(_ *http.Request, workspaceID string) ([]byte, error) {
	id := uuid.FromStringOrNil(workspaceID)
	return l.WorkspacePersister.DeleteWorkspaceByID(id)
}

func (l *DefaultLocalProvider) SaveWorkspace(_ *http.Request, workspacePayload *workspace.WorkspacePayload, _ string, _ bool) ([]byte, error) {
	orgID := core.Uuid(workspacePayload.OrganizationID)
	ws := &workspace.Workspace{
		CreatedAt:      time.Now(),
		Description:    workspacePayload.Description,
		Metadata:       workspacePayload.Metadata,
		Name:           workspacePayload.Name,
		OrganizationID: orgID,
		UpdatedAt:      time.Now(),
	}
	return l.WorkspacePersister.SaveWorkspace(ws)
}

func (l *DefaultLocalProvider) UpdateWorkspace(_ *http.Request, workspacePayload *workspace.WorkspaceUpdatePayload, workspaceID string) (*workspace.Workspace, error) {
	id, err := uuid.FromString(workspaceID)
	if err != nil {
		return nil, err
	}
	return l.WorkspacePersister.UpdateWorkspace(id, workspacePayload)
}

func (l *DefaultLocalProvider) AddEnvironmentToWorkspace(_ *http.Request, workspaceID string, environmentID string) ([]byte, error) {
	workspaceId, err := uuid.FromString(workspaceID)
	if err != nil {
		return nil, ErrInvalidUUID(fmt.Errorf("invalid workspace ID: %w", err))
	}
	envId, err := uuid.FromString(environmentID)
	if err != nil {
		return nil, ErrInvalidUUID(fmt.Errorf("invalid environment ID: %w", err))
	}
	return l.WorkspacePersister.AddEnvironmentToWorkspace(workspaceId, envId)
}

func (l *DefaultLocalProvider) RemoveEnvironmentFromWorkspace(_ *http.Request, workspaceID string, environmentID string) ([]byte, error) {
	workspaceId, err := uuid.FromString(workspaceID)
	if err != nil {
		return nil, ErrInvalidUUID(fmt.Errorf("invalid workspace ID: %w", err))
	}
	envId, err := uuid.FromString(environmentID)
	if err != nil {
		return nil, ErrInvalidUUID(fmt.Errorf("invalid environment ID: %w", err))
	}
	return l.WorkspacePersister.DeleteEnvironmentFromWorkspace(workspaceId, envId)
}

func (l *DefaultLocalProvider) GetEnvironmentsOfWorkspace(_ *http.Request, workspaceID, page, pageSize, search, order, filter string) ([]byte, error) {
	workspaceId, err := uuid.FromString(workspaceID)
	if err != nil {
		return nil, ErrInvalidUUID(err)
	}
	return l.WorkspacePersister.GetWorkspaceEnvironments(workspaceId, search, order, page, pageSize, filter)
}

func (l *DefaultLocalProvider) AddDesignToWorkspace(_ *http.Request, workspaceID string, designID string) ([]byte, error) {
	workspaceId, err := uuid.FromString(workspaceID)
	if err != nil {
		return nil, ErrInvalidUUID(fmt.Errorf("invalid workspace ID: %w", err))
	}
	designId, err := uuid.FromString(designID)
	if err != nil {
		return nil, ErrInvalidUUID(fmt.Errorf("invalid design ID: %w", err))
	}
	return l.WorkspacePersister.AddDesignToWorkspace(workspaceId, designId)
}

func (l *DefaultLocalProvider) GetDesignsOfWorkspace(_ *http.Request, workspaceID, page, pageSize, search, order, filter string, visibility []string) ([]byte, error) {
	workspaceId, err := uuid.FromString(workspaceID)
	if err != nil {
		return nil, ErrInvalidUUID(err)
	}
	return l.WorkspacePersister.GetWorkspaceDesigns(workspaceId, search, order, page, pageSize, filter, visibility)
}

func (l *DefaultLocalProvider) RemoveDesignFromWorkspace(_ *http.Request, workspaceID string, designID string) ([]byte, error) {
	wsID, err := uuid.FromString(workspaceID)
	if err != nil {
		return nil, err
	}
	dID, err := uuid.FromString(designID)
	if err != nil {
		return nil, err
	}
	return l.WorkspacePersister.DeleteDesignFromWorkspace(wsID, dID)
}

func (l *DefaultLocalProvider) GetViewsOfWorkspace(_ *http.Request, workspaceID, page, pageSize, search, order, filter string) ([]byte, error) {
	wsID, err := uuid.FromString(workspaceID)
	if err != nil {
		return nil, err
	}
	return l.WorkspacePersister.GetWorkspaceViews(wsID, search, order, page, pageSize, filter)
}

func (l *DefaultLocalProvider) AddViewToWorkspace(_ *http.Request, workspaceID string, viewID string) ([]byte, error) {
	wsID, err := uuid.FromString(workspaceID)
	if err != nil {
		return nil, err
	}
	vID, err := uuid.FromString(viewID)
	if err != nil {
		return nil, err
	}
	return l.WorkspacePersister.AddViewToWorkspace(wsID, vID)
}

func (l *DefaultLocalProvider) RemoveViewFromWorkspace(_ *http.Request, workspaceID string, viewID string) ([]byte, error) {
	wsID, err := uuid.FromString(workspaceID)
	if err != nil {
		return nil, err
	}
	vID, err := uuid.FromString(viewID)
	if err != nil {
		return nil, err
	}
	return l.WorkspacePersister.DeleteViewFromWorkspace(wsID, vID)
}

func (l *DefaultLocalProvider) GetTeamsOfWorkspace(_ *http.Request, workspaceID, page, pageSize, search, order, filter string) ([]byte, error) {
	wsID, err := uuid.FromString(workspaceID)
	if err != nil {
		return nil, err
	}
	return l.WorkspacePersister.GetWorkspaceTeams(wsID, search, order, page, pageSize, filter)
}

func (l *DefaultLocalProvider) AddTeamToWorkspace(_ *http.Request, workspaceID string, teamID string) ([]byte, error) {
	wsID, err := uuid.FromString(workspaceID)
	if err != nil {
		return nil, err
	}
	tID, err := uuid.FromString(teamID)
	if err != nil {
		return nil, err
	}
	return l.WorkspacePersister.AddTeamToWorkspace(wsID, tID)
}

func (l *DefaultLocalProvider) RemoveTeamFromWorkspace(_ *http.Request, workspaceID string, teamID string) ([]byte, error) {
	wsID, err := uuid.FromString(workspaceID)
	if err != nil {
		return nil, err
	}
	tID, err := uuid.FromString(teamID)
	if err != nil {
		return nil, err
	}
	return l.WorkspacePersister.DeleteTeamFromWorkspace(wsID, tID)
}

// GetOrganization returns the organization for the given organizationID
func (l *DefaultLocalProvider) GetOrganization(_ *http.Request, organizationId string) ([]byte, error) {
	id := uuid.FromStringOrNil(organizationId)
	return l.OrganizationPersister.GetOrganzation(id)
}

// SaveOrganization saves given organization with the provider
func (l *DefaultLocalProvider) SaveOrganization(_ string, organization *organization.Organization) ([]byte, error) {
	return l.OrganizationPersister.SaveOrganization(organization)
}

// githubBaseURL is where GitHub repos are cloned from. Only tests change it, to point it at a local server, so a test
// that can reach the GitHub imports must not call t.Parallel().
var githubBaseURL = "https://github.com"

// githubRepoPatternScan & githubRepoFilterScan takes in github repo owner, repo name, path from where the file/files are needed
// to be imported
//
// If the path name is like dir1/dir2 then only the given path will be scanned for the file
// but if the path name is like dir1/dir2/** then it will recursively scan all of the directories
// inside the path. If path is empty then only the root is scanned for patterns/ filters
func githubRepoPatternScan(
	owner,
	repo,
	path,
	branch string,
) ([]MesheryPattern, error) {
	var mu sync.Mutex
	ghWalker := walker.NewGit()
	result := make([]MesheryPattern, 0)
	err := ghWalker.BaseURL(githubBaseURL).
		Owner(owner).
		Repo(repo).
		Branch(branch).
		Root(path).
		Timeout(remoteFileFetchTimeout).
		MaxFileSize(maxRemoteFileSize).
		RegisterFileInterceptor(func(f walker.File) error {
			ext := filepath.Ext(f.Name)
			if ext == ".yml" || ext == ".yaml" {
				name, err := GetPatternName(string(f.Content))
				if err != nil {
					return err
				}

				pf := MesheryPattern{
					Name:        name,
					PatternFile: f.Content,
					Location: map[string]interface{}{
						"type":   "github",
						"host":   fmt.Sprintf("github.com/%s/%s", owner, repo),
						"path":   f.Path,
						"branch": branch,
					},
				}

				mu.Lock()
				result = append(result, pf)
				mu.Unlock()
			}

			return nil
		}).Walk()
	return result, err
}

func githubRepoFilterScan(
	owner,
	repo,
	path,
	branch string,
) ([]MesheryFilter, error) {
	var mu sync.Mutex
	ghWalker := walker.NewGit()
	result := make([]MesheryFilter, 0)

	err := ghWalker.
		BaseURL(githubBaseURL).
		Owner(owner).
		Repo(repo).
		Branch(branch).
		Root(path).
		Timeout(remoteFileFetchTimeout).
		MaxFileSize(maxRemoteFileSize).
		RegisterFileInterceptor(func(f walker.File) error {
			ext := filepath.Ext(f.Name)
			if ext == ".yml" || ext == ".yaml" {
				name, err := GetFilterName(string(f.Content))
				if err != nil {
					return err
				}

				ff := MesheryFilter{
					Name:       name,
					FilterFile: []byte(f.Content),
					Location: map[string]interface{}{
						"type":   "github",
						"host":   fmt.Sprintf("github.com/%s/%s", owner, repo),
						"path":   f.Path,
						"branch": branch,
					},
				}

				mu.Lock()
				result = append(result, ff)
				mu.Unlock()
			}

			return nil
		}).
		Walk()

	return result, err
}

func genericHTTPPatternFile(fileURL string, _ logger.Handler) ([]MesheryPattern, error) {
	body, err := fetchRemoteFile(fileURL)
	if err != nil {
		return nil, err
	}

	var patternFile pattern.PatternFile
	err = yaml.Unmarshal(body, &patternFile)
	if err != nil {
		err = errors.Wrapf(err, "error decoding design file")
		return nil, utils.ErrDecodeYaml(err)
	}

	pf := MesheryPattern{
		Name:        patternFile.Name,
		PatternFile: string(body),
		Location: map[string]interface{}{
			"type":   "http",
			"host":   fileURL,
			"path":   "",
			"branch": "",
		},
	}

	return []MesheryPattern{pf}, nil
}

func genericHTTPFilterFile(fileURL string, _ logger.Handler) ([]MesheryFilter, error) {
	body, err := fetchRemoteFile(fileURL)
	if err != nil {
		return nil, err
	}

	name, err := filterNameForURLImport(fileURL, body)
	if err != nil {
		return nil, err
	}

	ff := MesheryFilter{
		Name:       name,
		FilterFile: body,
		Location: map[string]interface{}{
			"type":   "http",
			"host":   fileURL,
			"path":   "",
			"branch": "",
		},
	}

	return []MesheryFilter{ff}, nil
}

// Events

// eventSortColumns are the columns of meshkit's events table a caller may sort
// on. SanitizeOrderInput passes an allow-listed name straight into ORDER BY, so
// every entry must be a real column: one the table lacks fails the whole query.
var eventSortColumns = []string{"created_at", "updated_at", "severity", "category", "action", "status"}

// defaultEventSort orders events newest first when the caller names a sort
// column outside eventSortColumns, matching what the UI requests. Note the
// HTTP layer defaults a missing sort to updated_at, so over HTTP this
// fallback fires only for unknown columns.
const defaultEventSort = "created_at desc"

func (l *DefaultLocalProvider) GetEvents(token string, eventsFilter *events.EventsFilter, page int, userID core.Uuid, sysID core.Uuid) (*EventsResponse, error) {
	e := l.EventsPersister
	eventsDB := []*events.Event{}
	finder := e.DB.Model(&events.Event{}).Where("owner = ? OR owner = ?", userID, sysID)

	if len(eventsFilter.Category) != 0 {
		finder = finder.Where("category IN ?", eventsFilter.Category)
	}

	if len(eventsFilter.Action) != 0 {
		finder = finder.Where("action IN ?", eventsFilter.Action)
	}

	if len(eventsFilter.Severity) != 0 {
		finder = finder.Where("severity IN ?", eventsFilter.Severity)
	}

	if eventsFilter.Search != "" {
		finder = finder.Where("description LIKE ?", "%"+eventsFilter.Search+"%")
	}

	if eventsFilter.Status != "" {
		finder = finder.Where("status = ?", eventsFilter.Status)
	}

	if len(eventsFilter.ActedUpon) != 0 {
		finder = finder.Where("acted_upon in ?", eventsFilter.ActedUpon)
	}

	sortOn := SanitizeOrderInput(fmt.Sprintf("%s %s", eventsFilter.SortOn, eventsFilter.Order), eventSortColumns)
	if sortOn == "" {
		sortOn = defaultEventSort
	}
	finder = finder.Order(sortOn)

	var count int64
	finder.Count(&count)
	if eventsFilter.Offset != 0 {
		finder = finder.Offset(eventsFilter.Offset)
	}

	if eventsFilter.Limit != 0 {
		finder = finder.Limit(eventsFilter.Limit)
	}

	err := finder.Scan(&eventsDB).Error
	if err != nil {
		return nil, err
	}

	countBySeverity, err := e.getCountBySeverity(userID, eventsFilter.Status)
	if err != nil {
		return nil, err
	}

	var readCount int64
	if err := e.DB.Model(&events.Event{}).
		Where("status = ? AND (owner = ? OR owner = ?)", events.Read, userID, sysID).
		Count(&readCount).Error; err != nil {
		return nil, err
	}

	return &EventsResponse{
		Events:               eventsDB,
		Page:                 page,
		PageSize:             eventsFilter.Limit,
		TotalCount:           count,
		ReadCount:            readCount,
		CountBySeverityLevel: countBySeverity,
	}, nil
}

func (l *DefaultLocalProvider) GetEventTypes(token string, userID core.Uuid, sysID core.Uuid) (EventTypesResponse, error) {
	e := l.EventsPersister

	eventTypes := EventTypesResponse{}

	var categories, actions []string
	err := e.DB.Table("events").Distinct("category").Where("owner = ? OR owner = ?", userID, sysID).Find(&categories).Error
	if err != nil {
		return eventTypes, err
	}

	// Actions come from the same events as the categories, the ones GetEvents
	// lists: the user's own and the Meshery instance's.
	err = e.DB.Table("events").Distinct("action").Where("owner = ? OR owner = ?", userID, sysID).Find(&actions).Error
	if err != nil {
		return eventTypes, err
	}

	eventTypes.Action = actions
	eventTypes.Category = categories
	return eventTypes, err
}

func (l *DefaultLocalProvider) UpdateEventStatus(token string, eventID core.Uuid, status string) error {
	e := l.EventsPersister
	result := e.DB.Model(&events.Event{ID: eventID, Status: events.EventStatus(status)}).Update("status", status)
	if result.Error != nil {
		return result.Error
	}
	// An UPDATE that matches no rows is not a database error, so a missing event
	// has to be detected from the affected row count.
	if result.RowsAffected == 0 {
		return ErrResultNotFound(fmt.Errorf("event with id %s not found", eventID))
	}

	return nil

}

func (l *DefaultLocalProvider) BulkUpdateEventStatus(token string, eventIDs []*core.Uuid, status string) error {

	err := l.EventsPersister.DB.Model(&events.Event{Status: events.EventStatus(status)}).Where("id IN ?", eventIDs).Update("status", status).Error
	if err != nil {
		return err
	}
	return nil

}

func (l *DefaultLocalProvider) MarkAllEventsRead(ctx context.Context, _ string, userID core.Uuid) error {
	if l.EventsPersister == nil || l.EventsPersister.DB == nil {
		return ErrDBConnection
	}
	return l.EventsPersister.DB.WithContext(ctx).
		Model(&events.Event{Status: events.Read}).
		Where("owner = ? AND status = ?", userID, events.Unread).
		Update("status", events.Read).
		Error
}

func (l *DefaultLocalProvider) DeleteEvent(token string, eventID core.Uuid) error {
	err := l.EventsPersister.DB.Delete(&events.Event{ID: eventID}).Error
	if err != nil {
		return err
	}
	return nil
}

func (l *DefaultLocalProvider) BulkDeleteEvent(token string, eventIDs []*core.Uuid) error {
	err := l.EventsPersister.DB.Where("id IN ?", eventIDs).Delete(&events.Event{}).Error
	if err != nil {
		return err
	}
	return nil
}
