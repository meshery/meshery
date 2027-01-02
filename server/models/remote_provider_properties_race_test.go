package models

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/viper"
)

func TestRemoteProviderProviderPropertiesConcurrentAccess(t *testing.T) {
	provider := newTestRemoteProvider(t, "https://remote.example.com")

	properties := []ProviderProperties{
		{
			ProviderName:        "Provider One",
			ProviderType:        RemoteProviderType,
			PackageVersion:      "1.0.0",
			ProviderURL:         "https://one.example.com",
			ProviderDescription: []string{"first provider"},
			Capabilities: Capabilities{
				{Feature: SyncPrefs, Endpoint: "/one/preferences"},
			},
		},
		{
			ProviderName:        "Provider Two",
			ProviderType:        RemoteProviderType,
			PackageVersion:      "2.0.0",
			ProviderURL:         "https://two.example.com",
			ProviderDescription: []string{"second provider"},
			Capabilities: Capabilities{
				{Feature: SyncPrefs, Endpoint: "/two/preferences"},
			},
		},
	}

	provider.SetProviderProperties(properties[0])

	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 2000; i++ {
			provider.SetProviderProperties(properties[i%len(properties)])
		}
	}()

	for reader := 0; reader < 4; reader++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 2000; i++ {
				_ = provider.Name()
				_ = provider.GetProviderURL()
				_ = provider.GetProviderType()
				_ = provider.Description()
				_ = provider.PackageLocation()

				snapshot := provider.GetProviderProperties()
				_ = snapshot.ProviderName
				_ = snapshot.Capabilities.IsSupported(SyncPrefs)

				_ = provider.supportsFeature(SyncPrefs)
				_, _ = provider.endpointForFeature(SyncPrefs)

			}
		}()
	}

	wg.Wait()
}

func TestRemoteProviderProviderPropertiesDefensiveCopy(t *testing.T) {
	provider := newTestRemoteProvider(t, "https://remote.example.com")

	link, show, beta, external := true, true, false, true
	childLink := false

	input := ProviderProperties{
		ProviderName:        "Original",
		ProviderDescription: []string{"original description"},
		Capabilities:        Capabilities{{Feature: SyncPrefs, Endpoint: "/original"}},
		Redirects:           map[string]string{"login": "/original"},
		Extensions: Extensions{
			Navigator: NavigatorExtensions{
				{
					Title:  "Parent",
					Link:   &link,
					Show:   &show,
					IsBeta: &beta,
					Href:   Href{URI: "/parent", External: &external},
					Children: NavigatorExtensions{
						{Title: "Child", Link: &childLink},
					},
				},
			},
			Account: AccountExtensions{
				{
					Title: "Account parent",
					Children: AccountExtensions{
						{Title: "Account child"},
					},
				},
			},
			UserPrefs:    UserPrefsExtensions{{Component: "original"}},
			GraphQL:      GraphQLExtensions{{Component: "original"}},
			Collaborator: CollaboratorExtensions{{Component: "original"}},
		},
	}

	provider.SetProviderProperties(input)

	// Mutate the caller-owned input after the setter returns.
	input.ProviderDescription[0] = "mutated input"
	input.Capabilities[0].Endpoint = "/mutated"
	input.Redirects["login"] = "/mutated"
	input.Extensions.Navigator[0].Title = "Mutated parent"
	*input.Extensions.Navigator[0].Link = false
	*input.Extensions.Navigator[0].Href.External = false
	input.Extensions.Navigator[0].Children[0].Title = "Mutated child"
	input.Extensions.Account[0].Children[0].Title = "Mutated account child"
	input.Extensions.UserPrefs[0].Component = "mutated"
	input.Extensions.GraphQL[0].Component = "mutated"
	input.Extensions.Collaborator[0].Component = "mutated"

	got := provider.GetProviderProperties()
	if got.ProviderDescription[0] != "original description" {
		t.Fatalf("provider description changed through input: %q", got.ProviderDescription[0])
	}
	if got.Capabilities[0].Endpoint != "/original" {
		t.Fatalf("capability changed through input: %q", got.Capabilities[0].Endpoint)
	}
	if got.Redirects["login"] != "/original" {
		t.Fatalf("redirect changed through input: %q", got.Redirects["login"])
	}
	if got.Extensions.Navigator[0].Title != "Parent" || !*got.Extensions.Navigator[0].Link {
		t.Fatal("navigator parent or Link pointer changed through input")
	}
	if !*got.Extensions.Navigator[0].Href.External {
		t.Fatal("navigator Href.External changed through input")
	}
	if got.Extensions.Navigator[0].Children[0].Title != "Child" {
		t.Fatal("navigator child changed through input")
	}
	if got.Extensions.Account[0].Children[0].Title != "Account child" {
		t.Fatal("account child changed through input")
	}
	if got.Extensions.UserPrefs[0].Component != "original" ||
		got.Extensions.GraphQL[0].Component != "original" ||
		got.Extensions.Collaborator[0].Component != "original" {
		t.Fatal("extension slice changed through input")
	}

	// Mutate the returned snapshot and verify the provider remains unchanged.
	*got.Extensions.Navigator[0].Show = false
	*got.Extensions.Navigator[0].Children[0].Link = true
	got.Extensions.Account[0].Children[0].Title = "Mutated returned snapshot"
	got.ProviderDescription[0] = "mutated returned snapshot"
	got.Capabilities[0].Endpoint = "/mutated returned snapshot"
	got.Redirects["login"] = "/mutated returned snapshot"

	again := provider.GetProviderProperties()
	if again.ProviderDescription[0] != "original description" ||
		again.Capabilities[0].Endpoint != "/original" ||
		again.Redirects["login"] != "/original" {
		t.Fatal("provider properties changed through returned snapshot")
	}
	if !*again.Extensions.Navigator[0].Show ||
		*again.Extensions.Navigator[0].Children[0].Link {
		t.Fatal("navigator pointers changed through returned snapshot")
	}
	if again.Extensions.Account[0].Children[0].Title != "Account child" {
		t.Fatal("account child changed through returned snapshot")
	}
}

func TestCloneProviderPropertiesPreservesNilAndEmptySlices(t *testing.T) {
	properties := ProviderProperties{
		ProviderDescription: []string{},
		Capabilities:        Capabilities{},
		Extensions: Extensions{
			Navigator:    NavigatorExtensions{},
			UserPrefs:    UserPrefsExtensions{},
			GraphQL:      GraphQLExtensions{},
			Account:      AccountExtensions{},
			Collaborator: CollaboratorExtensions{},
		},
	}

	clone := cloneProviderProperties(properties)

	if clone.ProviderDescription == nil ||
		clone.Capabilities == nil ||
		clone.Extensions.Navigator == nil ||
		clone.Extensions.UserPrefs == nil ||
		clone.Extensions.GraphQL == nil ||
		clone.Extensions.Account == nil ||
		clone.Extensions.Collaborator == nil {
		t.Fatal("clone changed a non-nil empty slice to nil")
	}

	if cloneProviderProperties(ProviderProperties{}).ProviderDescription != nil {
		t.Fatal("clone changed a nil slice to non-nil")
	}
}

func TestRemoteProviderDescriptionPreservesNilAndEmptySlices(t *testing.T) {
	provider := newTestRemoteProvider(t, "https://remote.example.com")

	provider.SetProviderProperties(ProviderProperties{ProviderDescription: []string{}})
	description := provider.Description()
	if description == nil {
		t.Fatal("Description changed a non-nil empty slice to nil")
	}

	provider.SetProviderProperties(ProviderProperties{})
	if description = provider.Description(); description != nil {
		t.Fatal("Description changed a nil slice to non-nil")
	}
}

func makeProviderPackageArchive(name string) []byte {
	var archive bytes.Buffer
	gzipWriter := gzip.NewWriter(&archive)
	tarWriter := tar.NewWriter(gzipWriter)
	content := []byte(name)
	_ = tarWriter.WriteHeader(&tar.Header{
		Name: "extension.txt",
		Mode: 0600,
		Size: int64(len(content)),
	})
	_, _ = tarWriter.Write(content)
	_ = tarWriter.Close()
	_ = gzipWriter.Close()
	return archive.Bytes()
}

func setTestHome(t *testing.T, home string) {
	t.Helper()
	drive := filepath.VolumeName(home)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOMEDRIVE", drive)
	t.Setenv("HOMEPATH", strings.TrimPrefix(home, drive))
}

func TestRemoteProviderPackageSnapshotRemainsConsistent(t *testing.T) {
	homeDir := t.TempDir()
	setTestHome(t, homeDir)
	provider := newTestRemoteProvider(t, "https://remote.example.com")
	origSkip := viper.Get(SKIP_DOWNLOAD_EXTENSIONS_ENV)
	defer viper.Set(SKIP_DOWNLOAD_EXTENSIONS_ENV, origSkip)
	viper.Set(SKIP_DOWNLOAD_EXTENSIONS_ENV, false)

	var oneRequests atomic.Int64
	var twoRequests atomic.Int64
	requests := make(chan string, 128)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/one.tar.gz":
			oneRequests.Add(1)
		case "/two.tar.gz":
			twoRequests.Add(1)
		default:
			http.NotFound(w, r)
			return
		}
		requests <- r.URL.Path
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(makeProviderPackageArchive(r.URL.Path))
	}))
	defer server.Close()

	properties := []ProviderProperties{
		{
			ProviderName:   "Provider One",
			ProviderURL:    "https://one.example.com",
			PackageVersion: "1.0.0",
			PackageURL:     server.URL + "/one.tar.gz",
		},
		{
			ProviderName:   "Provider Two",
			ProviderURL:    "https://two.example.com",
			PackageVersion: "2.0.0",
			PackageURL:     server.URL + "/two.tar.gz",
		},
	}

	for i, expected := range properties {
		provider.SetProviderProperties(expected)
		snapshot := provider.GetProviderProperties()
		location := snapshot.PackageLocation()
		if err := os.RemoveAll(location); err != nil {
			t.Fatalf("remove provider %d package cache: %v", i, err)
		}
		provider.DownloadProviderExtensionPackage(provider.Log)
		content, err := os.ReadFile(filepath.Join(location, "extension.txt"))
		if err != nil {
			t.Fatalf("provider %d package downloaded to the wrong snapshot location: %v", i, err)
		}
		expectedContent := "/one.tar.gz"
		if i == 1 {
			expectedContent = "/two.tar.gz"
		}
		if string(content) != expectedContent {
			t.Fatalf("provider %d package content=%q, want %q", i, content, expectedContent)
		}
	}

	provider.SetProviderProperties(properties[0])
	packageRoot := filepath.Join(homeDir, ".meshery", "provider")
	if err := os.RemoveAll(packageRoot); err != nil {
		t.Fatalf("remove provider package cache before concurrent downloads: %v", err)
	}
	for {
		select {
		case <-requests:
		default:
			goto concurrentDownloads
		}
	}

concurrentDownloads:
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 5000; i++ {
			provider.SetProviderProperties(properties[i%len(properties)])
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			if err := os.RemoveAll(packageRoot); err != nil {
				t.Errorf("remove package cache before concurrent download: %v", err)
				return
			}

			provider.DownloadProviderExtensionPackage(provider.Log)

			select {
			case requestPath := <-requests:
				var expected ProviderProperties
				switch requestPath {
				case "/one.tar.gz":
					expected = properties[0]
				case "/two.tar.gz":
					expected = properties[1]
				default:
					t.Errorf("unexpected package request path %q", requestPath)
					return
				}
				location := filepath.Join(packageRoot, expected.ProviderName, expected.PackageVersion)
				content, err := os.ReadFile(filepath.Join(location, "extension.txt"))
				if err != nil {
					t.Errorf("download did not use operation snapshot name=%q version=%q: %v",
						expected.ProviderName, expected.PackageVersion, err)
					return
				}
				if string(content) != requestPath {
					t.Errorf("download mixed operation snapshot: name=%q version=%q url=%q content=%q",
						expected.ProviderName, expected.PackageVersion, requestPath, content)
				}
			case <-time.After(time.Second):
				t.Error("package download did not issue an HTTP request")
				return
			}
		}
	}()

	wg.Wait()

	for i, expected := range properties {
		provider.SetProviderProperties(expected)
		location := filepath.Join(packageRoot, expected.ProviderName, expected.PackageVersion)
		if err := os.RemoveAll(location); err != nil {
			t.Fatalf("remove provider %d package cache after concurrent downloads: %v", i, err)
		}
		provider.DownloadProviderExtensionPackage(provider.Log)
	}

	for i, expected := range properties {
		location := filepath.Join(packageRoot, expected.ProviderName, expected.PackageVersion)
		content, err := os.ReadFile(filepath.Join(location, "extension.txt"))
		if err != nil {
			t.Fatalf("provider %d package snapshot was not downloaded to %s: %v", i, location, err)
		}
		expectedContent := "/one.tar.gz"
		if i == 1 {
			expectedContent = "/two.tar.gz"
		}
		if string(content) != expectedContent {
			t.Fatalf("provider %d package destination=%s content=%q, want %q", i, location, content, expectedContent)
		}
	}

	if oneRequests.Load() == 0 || twoRequests.Load() == 0 {
		t.Fatalf("package download did not observe both provider package URLs: one=%d two=%d",
			oneRequests.Load(), twoRequests.Load())
	}
}

func TestRemoteProviderSyncPreferencesLifecycle(t *testing.T) {
	provider := newTestRemoteProvider(t, "https://remote.example.com")
	provider.SetProviderProperties(ProviderProperties{
		ProviderName: "Test Provider",
		ProviderType: RemoteProviderType,
		Capabilities: Capabilities{
			{Feature: SyncPrefs, Endpoint: "/preferences"},
		},
	})
	t.Cleanup(provider.StopSyncPreferences)

	provider.SyncPreferences()

	provider.syncMu.Lock()
	firstSyncChan := provider.syncChan
	firstStopChan := provider.syncStopChan
	active := provider.syncActive
	provider.syncMu.Unlock()

	if !active {
		t.Fatal("expected preference sync to be active")
	}
	if firstSyncChan == nil || firstStopChan == nil {
		t.Fatal("expected sync and stop channels to be initialized")
	}

	// Starting again must not replace the active worker's channels.
	provider.SyncPreferences()

	provider.syncMu.Lock()
	sameChannels := provider.syncChan == firstSyncChan &&
		provider.syncStopChan == firstStopChan &&
		provider.syncActive
	provider.syncMu.Unlock()

	if !sameChannels {
		t.Fatal("repeated SyncPreferences call replaced the active worker")
	}

	provider.StopSyncPreferences()

	provider.syncMu.Lock()
	stopped := !provider.syncActive &&
		provider.syncChan == nil &&
		provider.syncStopChan == nil
	provider.syncMu.Unlock()

	if !stopped {
		t.Fatal("expected sync state and channels to be cleared after stopping")
	}

	select {
	case <-firstStopChan:
	default:
		t.Fatal("expected the worker stop channel to be closed")
	}
}

func TestRemoteProviderStopSyncPreferencesCancelsInFlightRequest(t *testing.T) {
	requestStarted := make(chan struct{})
	allowHandlerExit := make(chan struct{})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(requestStarted)
		<-allowHandlerExit
	}))
	t.Cleanup(func() {
		close(allowHandlerExit)
		server.Close()
	})

	provider := newTestRemoteProvider(t, server.URL)
	provider.SetProviderProperties(ProviderProperties{
		ProviderName: "Cancellation Provider",
		ProviderType: RemoteProviderType,
		Capabilities: Capabilities{
			{Feature: SyncPrefs, Endpoint: "/preferences"},
		},
	})

	provider.SyncPreferences()

	provider.syncMu.Lock()
	syncChan := provider.syncChan
	workerContextDone := provider.syncCtx.Done()
	provider.syncMu.Unlock()

	if syncChan == nil {
		t.Fatal("expected sync queue to be initialized")
	}

	syncChan <- &userSession{
		token:   "test-token",
		session: NewDefaultPreference(),
	}

	select {
	case <-requestStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("preference request did not start")
	}

	stopReturned := make(chan struct{})
	go func() {
		provider.StopSyncPreferences()
		close(stopReturned)
	}()

	select {
	case <-workerContextDone:
	case <-time.After(3 * time.Second):
		t.Fatal("worker context was not canceled")
	}

	select {
	case <-stopReturned:
	case <-time.After(3 * time.Second):
		t.Fatal("StopSyncPreferences did not wait for the canceled request and worker to exit")
	}

	provider.syncMu.Lock()
	active := provider.syncActive
	provider.syncMu.Unlock()

	if active {
		t.Fatal("expected worker to be inactive after StopSyncPreferences returns")
	}
}

func TestRemoteProviderStopSyncPreferencesIsIdempotent(t *testing.T) {
	provider := newTestRemoteProvider(t, "https://remote.example.com")

	// Stopping before activation must be safe.
	provider.StopSyncPreferences()

	provider.SetProviderProperties(ProviderProperties{
		ProviderName: "Test Provider",
		ProviderType: RemoteProviderType,
		Capabilities: Capabilities{
			{Feature: SyncPrefs, Endpoint: "/preferences"},
		},
	})

	provider.SyncPreferences()

	provider.syncMu.Lock()
	active := provider.syncActive
	provider.syncMu.Unlock()
	if !active {
		t.Fatal("expected preference sync to be active before stopping")
	}

	provider.StopSyncPreferences()

	// Repeated stops must remain safe.
	provider.StopSyncPreferences()
	provider.StopSyncPreferences()

	provider.syncMu.Lock()
	defer provider.syncMu.Unlock()

	if provider.syncActive || provider.syncChan != nil || provider.syncStopChan != nil {
		t.Fatal("expected provider sync to remain stopped")
	}
}

func TestRemoteProviderPackageLocationUsesRuntimeHome(t *testing.T) {
	provider := newTestRemoteProvider(t, "https://remote.example.com")
	provider.SetProviderProperties(ProviderProperties{
		ProviderName:   "Runtime Home Provider",
		PackageVersion: "1.2.3",
	})

	firstHome := t.TempDir()
	setTestHome(t, firstHome)
	wantFirst := filepath.Join(firstHome, ".meshery", "provider", "Runtime Home Provider", "1.2.3")
	if got := provider.PackageLocation(); got != wantFirst {
		t.Fatalf("first PackageLocation() = %q, want %q", got, wantFirst)
	}

	secondHome := t.TempDir()
	setTestHome(t, secondHome)
	wantSecond := filepath.Join(secondHome, ".meshery", "provider", "Runtime Home Provider", "1.2.3")
	if got := provider.PackageLocation(); got != wantSecond {
		t.Fatalf("second PackageLocation() = %q, want %q", got, wantSecond)
	}
}

func TestRemoteProviderGetUsersKeysUsesRemoteProviderURL(t *testing.T) {
	const orgID = "11111111-2222-3333-4444-555555555555"

	var hits atomic.Int64
	var observedPath atomic.Value
	var observedQuery atomic.Value

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		observedPath.Store(r.URL.Path)
		observedQuery.Store(r.URL.Query())
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"keys":[{"id":"key-1"}]}`))
	}))
	defer server.Close()

	cases := []struct {
		name        string
		propertyURL string
	}{
		{name: "empty ProviderProperties.ProviderURL", propertyURL: ""},
		{name: "non-routable ProviderProperties.ProviderURL", propertyURL: "http://127.0.0.1:1"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hits.Store(0)
			provider := newTestRemoteProvider(t, server.URL)
			provider.SetProviderProperties(ProviderProperties{
				ProviderName: "Keys Provider",
				ProviderType: RemoteProviderType,
				ProviderURL:  tc.propertyURL,
				Capabilities: Capabilities{
					{Feature: UsersKeys, Endpoint: "/api/identity/users/keys"},
					{Feature: PersistOrganizations, Endpoint: "/api/identity/orgs"},
				},
			})

			body, err := provider.GetUsersKeys("test-token", "2", "25", "api", "name asc", "active", orgID)
			if err != nil {
				t.Fatalf("GetUsersKeys returned unexpected error: %v", err)
			}
			if string(body) != `{"keys":[{"id":"key-1"}]}` {
				t.Fatalf("GetUsersKeys body = %q, want %q", string(body), `{"keys":[{"id":"key-1"}]}`)
			}
			if hits.Load() != 1 {
				t.Fatalf("expected 1 request to RemoteProviderURL, got %d", hits.Load())
			}
			if gotPath, _ := observedPath.Load().(string); gotPath != "/api/identity/orgs/"+orgID+"/users/keys" {
				t.Fatalf("observed path = %q, want %q", gotPath, "/api/identity/orgs/"+orgID+"/users/keys")
			}
			q, _ := observedQuery.Load().(url.Values)
			if q.Get("page") != "2" || q.Get("pagesize") != "25" || q.Get("search") != "api" || q.Get("order") != "name asc" || q.Get("filter") != "active" {
				t.Fatalf("unexpected query params: %v", q)
			}
		})
	}
}

func TestRemoteProviderRecordPreferencesConcurrentWithStopSyncPreferences(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)
	provider.SessionPreferencePersister = newTestSessionPreferencePersister(t)
	t.Cleanup(provider.StopSyncPreferences)

	syncProps := ProviderProperties{
		ProviderName: "Sync Provider",
		ProviderType: RemoteProviderType,
		Capabilities: Capabilities{
			{Feature: SyncPrefs, Endpoint: "/preferences"},
		},
	}
	noSyncProps := ProviderProperties{
		ProviderName: "Sync Provider",
		ProviderType: RemoteProviderType,
	}
	provider.SetProviderProperties(syncProps)

	req, err := http.NewRequest(http.MethodPost, "/api/user/prefs", nil)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	var wg sync.WaitGroup
	wg.Add(3)

	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			provider.SyncPreferences()
			provider.StopSyncPreferences()
		}
	}()

	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			if i%2 == 0 {
				provider.SetProviderProperties(syncProps)
			} else {
				provider.SetProviderProperties(noSyncProps)
			}
		}
	}()

	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			pref := NewDefaultPreference()
			err := provider.RecordPreferences(req, "user-1", pref)
			if err != nil && err.Error() == "" {
				t.Errorf("unexpected empty error")
				return
			}
		}
	}()

	wg.Wait()
}

func TestRemoteProviderGetUsersKeysRequiresPersistOrganizationsEndpoint(t *testing.T) {
	var hits atomic.Int64

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)
	provider.SetProviderProperties(ProviderProperties{
		ProviderName: "Keys Provider",
		ProviderType: RemoteProviderType,
		Capabilities: Capabilities{
			{Feature: UsersKeys, Endpoint: "/api/identity/users/keys"},
		},
	})

	_, err := provider.GetUsersKeys("test-token", "1", "10", "", "", "", "test-org")
	if err == nil {
		t.Fatal("expected missing PersistOrganizations endpoint to return an error")
	}
	if hits.Load() != 0 {
		t.Fatalf("expected no request when PersistOrganizations endpoint is missing; got %d", hits.Load())
	}
}

func TestRemoteProviderSyncPreferencesRestartsAfterConcurrentStop(t *testing.T) {
	provider := newTestRemoteProvider(t, "https://remote.example.com")
	provider.SetProviderProperties(ProviderProperties{
		ProviderName: "Restart Provider",
		ProviderType: RemoteProviderType,
		Capabilities: Capabilities{
			{Feature: SyncPrefs, Endpoint: "/preferences"},
		},
	})
	t.Cleanup(provider.StopSyncPreferences)

	oldCtx, oldCancel := context.WithCancel(context.Background())
	defer oldCancel()

	oldDone := make(chan struct{})
	oldStop := make(chan struct{})
	doneClosed := false
	defer func() {
		if !doneClosed {
			close(oldDone)
		}
	}()

	provider.syncMu.Lock()
	provider.syncActive = true
	provider.syncCtx = oldCtx
	provider.syncCancel = oldCancel
	provider.syncDone = oldDone
	provider.syncStopChan = oldStop
	provider.syncChan = make(chan *userSession, 100)
	provider.syncMu.Unlock()

	stopReturned := make(chan struct{})
	go func() {
		provider.StopSyncPreferences()
		close(stopReturned)
	}()

	select {
	case <-oldCtx.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("stop did not cancel the existing worker")
	}

	// Simulate a capability update restoring SyncPrefs while the old
	// worker is still shutting down. Publish and reconcile atomically.
	provider.setProviderPropertiesAndReconcile(provider.GetProviderProperties())

	provider.syncMu.Lock()
	pending := provider.syncRestartPending
	provider.syncMu.Unlock()
	if !pending {
		t.Fatal("expected restart request to be retained during shutdown")
	}

	close(oldDone)
	doneClosed = true

	select {
	case <-stopReturned:
	case <-time.After(3 * time.Second):
		t.Fatal("stop did not finish after the old worker exited")
	}

	provider.syncMu.Lock()
	restarted := provider.syncActive &&
		!provider.syncStopping &&
		provider.syncCtx != nil &&
		provider.syncCtx.Err() == nil &&
		provider.syncDone != nil &&
		provider.syncDone != oldDone
	provider.syncMu.Unlock()

	if !restarted {
		t.Fatal("expected a new preference worker after concurrent restart request")
	}
}

func TestRemoteProviderCapabilityRemovalSupersedesPendingPreferenceRestart(t *testing.T) {
	provider := newTestRemoteProvider(t, "https://remote.example.com")
	provider.SetProviderProperties(ProviderProperties{
		ProviderName: "Restart Provider",
		ProviderType: RemoteProviderType,
		Capabilities: Capabilities{
			{Feature: SyncPrefs, Endpoint: "/preferences"},
		},
	})
	t.Cleanup(provider.StopSyncPreferences)

	oldCtx, oldCancel := context.WithCancel(context.Background())
	defer oldCancel()

	oldDone := make(chan struct{})
	doneClosed := false
	defer func() {
		if !doneClosed {
			close(oldDone)
		}
	}()

	provider.syncMu.Lock()
	provider.syncActive = true
	provider.syncCtx = oldCtx
	provider.syncCancel = oldCancel
	provider.syncDone = oldDone
	provider.syncStopChan = make(chan struct{})
	provider.syncChan = make(chan *userSession, 100)
	provider.syncMu.Unlock()

	stopReturned := make(chan struct{})
	go func() {
		provider.StopSyncPreferences()
		close(stopReturned)
	}()

	select {
	case <-oldCtx.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("stop did not cancel the existing worker")
	}

	// Restore SyncPrefs while the old worker is stopping. This must queue
	// a restart until the old worker exits.
	restored := provider.GetProviderProperties()
	provider.setProviderPropertiesAndReconcile(restored)

	provider.syncMu.Lock()
	pending := provider.syncRestartPending
	provider.syncMu.Unlock()
	if !pending {
		t.Fatal("expected capability restoration to queue a restart")
	}

	// A newer capability snapshot removes SyncPrefs before the old worker
	// exits. This newer state must supersede the queued restart.
	removed := provider.GetProviderProperties()
	removed.Capabilities = nil

	removalReturned := make(chan struct{})
	go func() {
		provider.setProviderPropertiesAndReconcile(removed)
		close(removalReturned)
	}()

	// Wait until the new capability snapshot is published. Then acquiring
	// syncMu ensures its reconciliation has also completed.
	deadline := time.After(3 * time.Second)
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()

	for provider.supportsFeature(SyncPrefs) {
		select {
		case <-deadline:
			t.Fatal("capability removal was not published")
		case <-ticker.C:
		}
	}

	provider.syncMu.Lock()
	pending = provider.syncRestartPending
	stopping := provider.syncStopping
	provider.syncMu.Unlock()

	if pending {
		t.Fatal("capability removal must clear the pending restart")
	}
	if !stopping {
		t.Fatal("expected the old worker to remain in its stopping state")
	}

	// Let both stop callers finish. Neither may start a replacement worker.
	close(oldDone)
	doneClosed = true

	for label, ch := range map[string]<-chan struct{}{
		"explicit stop":             stopReturned,
		"capability reconciliation": removalReturned,
	} {
		select {
		case <-ch:
		case <-time.After(3 * time.Second):
			t.Fatalf("%s did not finish after the old worker exited", label)
		}
	}

	provider.syncMu.Lock()
	active := provider.syncActive
	restartPending := provider.syncRestartPending
	provider.syncMu.Unlock()

	if active {
		t.Fatal("expected no preference worker after the latest capability update removed SyncPrefs")
	}
	if restartPending {
		t.Fatal("expected no pending restart after capability removal")
	}
}

// Accepted preference updates must survive cancellation when SyncPrefs is
// removed and restored while an earlier request is in flight.
func TestRemoteProviderPreferenceQueueSurvivesCapabilityFlap(t *testing.T) {
	firstRequestStarted := make(chan struct{}, 1)
	delivered := make(chan string, 2)
	var firstAttempts atomic.Int64

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("failed to read preference request: %v", err)
			return
		}

		switch {
		case strings.Contains(string(body), "org-flap-first"):
			attempt := firstAttempts.Add(1)
			if attempt == 1 {
				firstRequestStarted <- struct{}{}
				<-r.Context().Done()
				return
			}
			delivered <- "first"
			w.WriteHeader(http.StatusCreated)

		case strings.Contains(string(body), "org-flap-second"):
			delivered <- "second"
			w.WriteHeader(http.StatusCreated)

		default:
			t.Errorf("unexpected preference request body: %s", body)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)

	provider := newTestRemoteProvider(t, server.URL)
	provider.SessionPreferencePersister = newTestSessionPreferencePersister(t)
	t.Cleanup(provider.StopSyncPreferences)

	syncProps := ProviderProperties{
		ProviderName: "Sync Provider",
		ProviderType: RemoteProviderType,
		Capabilities: Capabilities{
			{Feature: SyncPrefs, Endpoint: "/preferences"},
		},
	}
	noSyncProps := ProviderProperties{
		ProviderName: "Sync Provider",
		ProviderType: RemoteProviderType,
	}

	provider.SetProviderProperties(syncProps)

	req := httptest.NewRequest(http.MethodPost, "/api/user/prefs", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	first := NewDefaultPreference()
	first.SelectedOrganizationID = "org-flap-first"
	if err := provider.RecordPreferences(req, "user-flap-first", first); err != nil {
		t.Fatalf("failed to queue first preference: %v", err)
	}

	select {
	case <-firstRequestStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("first preference request did not start")
	}

	second := NewDefaultPreference()
	second.SelectedOrganizationID = "org-flap-second"
	if err := provider.RecordPreferences(req, "user-flap-second", second); err != nil {
		t.Fatalf("failed to queue second preference: %v", err)
	}

	provider.setProviderPropertiesAndReconcile(noSyncProps)
	provider.setProviderPropertiesAndReconcile(syncProps)

	for _, expected := range []string{"first", "second"} {
		select {
		case got := <-delivered:
			if got != expected {
				t.Fatalf("delivery order: got %q, want %q", got, expected)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for %q preference delivery", expected)
		}
	}

	if got := firstAttempts.Load(); got < 2 {
		t.Fatalf("first preference was not retried after cancellation; attempts=%d", got)
	}
}

// RecordPreferences starts an inactive worker and queues the persisted update.
type preferenceTestRoundTripper func(*http.Request) (*http.Response, error)

func (f preferenceTestRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type cancelOnClosePreferenceBody struct {
	io.Reader
	cancel context.CancelFunc
	closed chan struct{}
	once   sync.Once
}

func (b *cancelOnClosePreferenceBody) Close() error {
	b.once.Do(func() {
		b.cancel()
		close(b.closed)
	})
	return nil
}

// An acknowledged preference must not be replayed when cancellation happens
// while executePrefSync closes the successful response body.
func TestRemoteProviderPreferenceQueueDoesNotReplayAcknowledgedItemOnCancellation(t *testing.T) {
	firstAcknowledged := make(chan struct{})
	secondDelivered := make(chan struct{}, 1)
	var firstAttempts atomic.Int32
	var cancelWorker context.CancelFunc

	provider := newTestRemoteProvider(t, "https://remote.example.com")
	provider.requestHTTPClient = &http.Client{
		Transport: preferenceTestRoundTripper(func(req *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(req.Body)
			if err != nil {
				return nil, err
			}

			switch {
			case strings.Contains(string(body), "org-acknowledged"):
				firstAttempts.Add(1)
				return &http.Response{
					StatusCode: http.StatusCreated,
					Header:     make(http.Header),
					Body: &cancelOnClosePreferenceBody{
						Reader: strings.NewReader(""),
						cancel: cancelWorker,
						closed: firstAcknowledged,
					},
					Request: req,
				}, nil

			case strings.Contains(string(body), "org-unacknowledged"):
				secondDelivered <- struct{}{}
				return &http.Response{
					StatusCode: http.StatusCreated,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("")),
					Request:    req,
				}, nil

			default:
				return nil, fmt.Errorf("unexpected preference request body: %s", body)
			}
		}),
	}
	t.Cleanup(provider.StopSyncPreferences)

	provider.SetProviderProperties(ProviderProperties{
		ProviderName: "Sync Provider",
		ProviderType: RemoteProviderType,
		Capabilities: Capabilities{
			{Feature: SyncPrefs, Endpoint: "/preferences"},
		},
	})
	provider.SyncPreferences()

	provider.syncMu.Lock()
	cancelWorker = provider.syncCancel
	queue := provider.syncChan
	if cancelWorker == nil || queue == nil {
		provider.syncMu.Unlock()
		t.Fatal("preference worker was not initialized")
	}
	queue <- &userSession{
		token:   "test-token",
		session: &Preference{SelectedOrganizationID: "org-acknowledged"},
	}
	queue <- &userSession{
		token:   "test-token",
		session: &Preference{SelectedOrganizationID: "org-unacknowledged"},
	}
	provider.syncMu.Unlock()

	select {
	case <-firstAcknowledged:
	case <-time.After(3 * time.Second):
		t.Fatal("first preference was not acknowledged and canceled")
	}

	// Cancellation was triggered by closing the successful 201 response.
	// Wait for cleanup before restarting the worker.
	provider.StopSyncPreferences()
	provider.SyncPreferences()

	select {
	case <-secondDelivered:
	case <-time.After(3 * time.Second):
		t.Fatal("unacknowledged preference was not replayed after restart")
	}

	if got := firstAttempts.Load(); got != 1 {
		t.Fatalf("acknowledged preference attempts = %d, want 1", got)
	}
}

func TestRemoteProviderRecordPreferencesStartsInactiveWorker(t *testing.T) {
	received := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/preferences" {
			t.Errorf("unexpected remote request: %s %s", r.Method, r.URL.Path)
		}
		received <- struct{}{}
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(server.Close)

	provider := newTestRemoteProvider(t, server.URL)
	provider.SessionPreferencePersister = newTestSessionPreferencePersister(t)
	provider.SetProviderProperties(ProviderProperties{
		ProviderName: "Sync Provider",
		ProviderType: RemoteProviderType,
		Capabilities: Capabilities{
			{Feature: SyncPrefs, Endpoint: "/preferences"},
		},
	})
	t.Cleanup(provider.StopSyncPreferences)

	req := httptest.NewRequest(http.MethodPost, "/api/user/prefs", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	pref := NewDefaultPreference()
	pref.SelectedOrganizationID = "org-inactive-worker"

	if err := provider.RecordPreferences(req, "user-inactive", pref); err != nil {
		t.Fatalf("RecordPreferences returned error: %v", err)
	}

	select {
	case <-received:
	case <-time.After(3 * time.Second):
		t.Fatal("inactive worker did not send the queued preference")
	}

	persisted, err := provider.ReadFromPersister("user-inactive")
	if err != nil {
		t.Fatalf("failed to read locally persisted preference: %v", err)
	}
	if persisted.SelectedOrganizationID != pref.SelectedOrganizationID {
		t.Fatalf("persisted organization = %q, want %q",
			persisted.SelectedOrganizationID, pref.SelectedOrganizationID)
	}
}

// Capability removal must cancel a worker before publishing the snapshot that
// makes executePrefSync skip its dequeued item. The canceled worker then
// replays that item for a later capability restoration.
func TestRemoteProviderCapabilityRemovalCancelsBeforePublishingSnapshot(t *testing.T) {
	delivered := make(chan string, 4)
	var firstDeliveries atomic.Int32
	releaseHandler := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseHandler) }) }

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(err.Error()))
			return
		}
		var pref Preference
		if err := json.Unmarshal(body, &pref); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(err.Error()))
			return
		}
		if pref.SelectedOrganizationID == "replayed-first" {
			firstDeliveries.Add(1)
		}
		delivered <- pref.SelectedOrganizationID

		select {
		case <-r.Context().Done():
		case <-releaseHandler:
		}
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(server.Close)

	provider := newTestRemoteProvider(t, server.URL)
	t.Cleanup(provider.StopSyncPreferences)
	// Release the HTTP handler before StopSyncPreferences waits for the worker.
	t.Cleanup(release)

	syncProps := ProviderProperties{
		ProviderName: "Sync Provider",
		ProviderType: RemoteProviderType,
		Capabilities: Capabilities{{Feature: SyncPrefs, Endpoint: "/preferences"}},
	}
	noSyncProps := ProviderProperties{
		ProviderName: "Sync Provider",
		ProviderType: RemoteProviderType,
	}
	provider.SetProviderProperties(syncProps)
	provider.SyncPreferences()

	provider.propertiesMu.Lock()
	provider.syncMu.Lock()
	workerCtx := provider.syncCtx
	workerDone := provider.syncDone
	workerQueue := provider.syncChan
	if workerCtx == nil || workerDone == nil || workerQueue == nil {
		provider.syncMu.Unlock()
		provider.propertiesMu.Unlock()
		t.Fatal("preference worker was not initialized")
	}

	first := NewDefaultPreference()
	first.SelectedOrganizationID = "replayed-first"
	second := NewDefaultPreference()
	second.SelectedOrganizationID = "follow-up-second"
	workerQueue <- &userSession{token: "test-token", session: first}
	workerQueue <- &userSession{token: "test-token", session: second}
	provider.syncMu.Unlock()

	// The worker must dequeue the first item and pause on propertiesMu,
	// leaving the distinct follow-up item queued.
	drainDeadline := time.After(3 * time.Second)
	drainTicker := time.NewTicker(time.Millisecond)
	defer drainTicker.Stop()
	for len(workerQueue) != 1 {
		select {
		case <-drainDeadline:
			provider.propertiesMu.Unlock()
			t.Fatalf("worker queue length = %d, want 1 after first dequeue", len(workerQueue))
		case <-drainTicker.C:
		}
	}

	reconcileDone := make(chan struct{})
	go func() {
		provider.setProviderPropertiesAndReconcile(noSyncProps)
		close(reconcileDone)
	}()

	select {
	case <-workerCtx.Done():
	case <-time.After(3 * time.Second):
		provider.propertiesMu.Unlock()
		t.Fatal("capability removal did not cancel the worker before publishing")
	}
	provider.propertiesMu.Unlock()

	select {
	case <-reconcileDone:
	case <-time.After(3 * time.Second):
		release()
		t.Fatal("capability reconciliation did not finish")
	}

	provider.setProviderPropertiesAndReconcile(syncProps)
	release()

	// Delivery of the follow-up item is the barrier proving the replay queue
	// drained past the first item before checking its delivery count.
	seen := map[string]int{}
	deadline := time.After(3 * time.Second)
	for seen["replayed-first"] == 0 || seen["follow-up-second"] == 0 {
		select {
		case id := <-delivered:
			seen[id]++
		case <-deadline:
			t.Fatalf("timed out waiting for replay and follow-up deliveries; seen=%v", seen)
		}
	}
	if got := firstDeliveries.Load(); got != 1 {
		t.Fatalf("replayed first preference deliveries = %d, want exactly 1", got)
	}

	provider.syncMu.Lock()
	active := provider.syncActive
	newDone := provider.syncDone
	provider.syncMu.Unlock()
	if !active || newDone == nil || newDone == workerDone {
		t.Fatal("expected a replacement preference worker after capability restoration")
	}
}

func TestRemoteProviderRecordPreferencesReportsFullQueue(t *testing.T) {
	requestStarted := make(chan struct{}, 1)
	releaseRequest := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case requestStarted <- struct{}{}:
		default:
		}

		select {
		case <-r.Context().Done():
		case <-releaseRequest:
		}
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(server.Close)

	provider := newTestRemoteProvider(t, server.URL)
	provider.SessionPreferencePersister = newTestSessionPreferencePersister(t)
	provider.SetProviderProperties(ProviderProperties{
		ProviderName: "Sync Provider",
		ProviderType: RemoteProviderType,
		Capabilities: Capabilities{
			{Feature: SyncPrefs, Endpoint: "/preferences"},
		},
	})
	t.Cleanup(provider.StopSyncPreferences)
	t.Cleanup(func() {
		close(releaseRequest)
	})

	provider.SyncPreferences()

	// Occupy the worker with an in-flight request so it cannot drain the queue.
	provider.syncMu.Lock()
	provider.syncChan <- &userSession{
		token:   "test-token",
		session: NewDefaultPreference(),
	}
	provider.syncMu.Unlock()

	select {
	case <-requestStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not begin the blocking request")
	}

	// Fill the queue while the worker is blocked in the HTTP request.
	provider.syncMu.Lock()
	for i := 0; i < cap(provider.syncChan); i++ {
		provider.syncChan <- &userSession{
			token:   "test-token",
			session: NewDefaultPreference(),
		}
	}
	provider.syncMu.Unlock()

	req := httptest.NewRequest(http.MethodPost, "/api/user/prefs", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	pref := NewDefaultPreference()
	pref.SelectedOrganizationID = "org-full-queue"

	result := make(chan error, 1)
	go func() {
		result <- provider.RecordPreferences(req, "user-full-queue", pref)
	}()

	var err error
	select {
	case err = <-result:
	case <-time.After(3 * time.Second):
		t.Fatal("RecordPreferences blocked instead of reporting the full queue")
	}
	if err == nil {
		t.Fatal("expected an error when the remote synchronization queue is full")
	}
	if !strings.Contains(err.Error(), "queue is full") {
		t.Fatalf("error = %v, want queue-full error", err)
	}

	persisted, readErr := provider.ReadFromPersister("user-full-queue")
	if readErr != nil {
		t.Fatalf("failed to read locally persisted preference: %v", readErr)
	}
	if persisted.SelectedOrganizationID != pref.SelectedOrganizationID {
		t.Fatalf("local preference was not persisted: got %q, want %q",
			persisted.SelectedOrganizationID, pref.SelectedOrganizationID)
	}
}

// A preference update arriving during shutdown must wait for the old worker
// to exit and then enqueue on the replacement worker.
func TestRemoteProviderRecordPreferencesWaitsForStoppingWorker(t *testing.T) {
	received := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/preferences" {
			t.Errorf("unexpected remote request: %s %s", r.Method, r.URL.Path)
		}
		received <- struct{}{}
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(server.Close)

	provider := newTestRemoteProvider(t, server.URL)
	provider.SessionPreferencePersister = newTestSessionPreferencePersister(t)
	provider.SetProviderProperties(ProviderProperties{
		ProviderName: "Sync Provider",
		ProviderType: RemoteProviderType,
		Capabilities: Capabilities{
			{Feature: SyncPrefs, Endpoint: "/preferences"},
		},
	})
	t.Cleanup(provider.StopSyncPreferences)

	oldCtx, oldCancel := context.WithCancel(context.Background())
	oldCancel()

	oldDone := make(chan struct{})
	doneClosed := false
	defer func() {
		if !doneClosed {
			close(oldDone)
		}
	}()

	provider.syncMu.Lock()
	provider.syncActive = true
	provider.syncStopping = true
	provider.syncRestartPending = false
	provider.syncCtx = oldCtx
	provider.syncCancel = oldCancel
	provider.syncDone = oldDone
	provider.syncStopChan = make(chan struct{})
	provider.syncChan = make(chan *userSession, 100)
	provider.syncMu.Unlock()

	req := httptest.NewRequest(http.MethodPost, "/api/user/prefs", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	pref := NewDefaultPreference()
	pref.SelectedOrganizationID = "org-restarted-worker"

	result := make(chan error, 1)
	go func() {
		result <- provider.RecordPreferences(req, "user-restarted-worker", pref)
	}()

	// Wait until RecordPreferences has registered its restart request.
	deadline := time.Now().Add(3 * time.Second)
	for {
		provider.syncMu.Lock()
		pending := provider.syncRestartPending
		provider.syncMu.Unlock()

		if pending {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("RecordPreferences did not request a worker restart")
		}
		time.Sleep(time.Millisecond)
	}

	close(oldDone)
	doneClosed = true

	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("RecordPreferences failed after worker restart: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("RecordPreferences did not finish after the old worker exited")
	}

	select {
	case <-received:
	case <-time.After(3 * time.Second):
		t.Fatal("replacement worker did not send the queued preference")
	}

	persisted, err := provider.ReadFromPersister("user-restarted-worker")
	if err != nil {
		t.Fatalf("failed to read locally persisted preference: %v", err)
	}
	if persisted.SelectedOrganizationID != pref.SelectedOrganizationID {
		t.Fatalf("persisted organization = %q, want %q",
			persisted.SelectedOrganizationID, pref.SelectedOrganizationID)
	}
}
