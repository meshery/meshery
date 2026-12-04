package models

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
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

func TestRemoteProviderPackageSnapshotRemainsConsistent(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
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
	t.Setenv("HOME", firstHome)
	wantFirst := filepath.Join(firstHome, ".meshery", "provider", "Runtime Home Provider", "1.2.3")
	if got := provider.PackageLocation(); got != wantFirst {
		t.Fatalf("first PackageLocation() = %q, want %q", got, wantFirst)
	}

	secondHome := t.TempDir()
	t.Setenv("HOME", secondHome)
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
