package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
)

func TestShouldLockUserPreferences(t *testing.T) {
	tests := []struct {
		name string
		req  *http.Request
		want bool
	}{
		{
			name: "nil request",
			req:  nil,
			want: false,
		},
		{
			name: "nil URL",
			req:  &http.Request{Method: http.MethodPost},
			want: false,
		},
		{
			name: "system sync GET",
			req:  httptest.NewRequest(http.MethodGet, "/api/system/sync", nil),
			want: true,
		},
		{
			name: "system sync POST",
			req:  httptest.NewRequest(http.MethodPost, "/api/system/sync", nil),
			want: true,
		},
		{
			name: "adapter manage POST",
			req:  httptest.NewRequest(http.MethodPost, "/api/system/adapter/manage", nil),
			want: true,
		},
		{
			name: "adapter manage DELETE",
			req:  httptest.NewRequest(http.MethodDelete, "/api/system/adapter/manage", nil),
			want: true,
		},
		{
			name: "user prefs GET",
			req:  httptest.NewRequest(http.MethodGet, "/api/user/prefs", nil),
			want: false,
		},
		{
			name: "user prefs HEAD",
			req:  httptest.NewRequest(http.MethodHead, "/api/user/prefs", nil),
			want: false,
		},
		{
			name: "user prefs OPTIONS",
			req:  httptest.NewRequest(http.MethodOptions, "/api/user/prefs", nil),
			want: false,
		},
		{
			name: "user prefs POST",
			req:  httptest.NewRequest(http.MethodPost, "/api/user/prefs", nil),
			want: true,
		},
		{
			name: "user prefs PUT",
			req:  httptest.NewRequest(http.MethodPut, "/api/user/prefs", nil),
			want: true,
		},
		{
			name: "user prefs PATCH",
			req:  httptest.NewRequest(http.MethodPatch, "/api/user/prefs", nil),
			want: true,
		},
		{
			name: "user prefs DELETE",
			req:  httptest.NewRequest(http.MethodDelete, "/api/user/prefs", nil),
			want: true,
		},
		{
			name: "unrelated path",
			req:  httptest.NewRequest(http.MethodPost, "/api/system/version", nil),
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldLockUserPreferences(tc.req); got != tc.want {
				t.Fatalf("shouldLockUserPreferences(%s) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

func TestAdapterPreferenceLockSetSerializesSameUser(t *testing.T) {
	var locks adapterPreferenceLockSet

	unlockFirst := locks.lock("user-1")
	secondAcquired := make(chan func(), 1)

	go func() {
		secondAcquired <- locks.lock("user-1")
	}()

	select {
	case unlockSecond := <-secondAcquired:
		unlockSecond()
		unlockFirst()
		t.Fatal("second lock for the same user acquired before the first was released")
	case <-time.After(25 * time.Millisecond):
	}

	unlockFirst()

	select {
	case unlockSecond := <-secondAcquired:
		unlockSecond()
	case <-time.After(time.Second):
		t.Fatal("second lock did not acquire after the first was released")
	}
}

func TestAdapterPreferenceLockSetDoesNotBlockDifferentUsers(t *testing.T) {
	var locks adapterPreferenceLockSet

	unlockFirst := locks.lock("user-1")
	defer unlockFirst()

	secondAcquired := make(chan func(), 1)
	go func() {
		secondAcquired <- locks.lock("user-2")
	}()

	select {
	case unlockSecond := <-secondAcquired:
		unlockSecond()
	case <-time.After(time.Second):
		t.Fatal("lock for a different user was blocked")
	}
}

type concurrentPrefsProvider struct {
	models.DefaultLocalProvider
	mu     sync.Mutex
	user   *models.User
	stored *models.Preference
	onRead func()
}

func clonePreference(p *models.Preference) *models.Preference {
	if p == nil {
		return models.NewDefaultPreference()
	}
	raw, err := json.Marshal(p)
	if err != nil {
		panic(err)
	}
	var cp models.Preference
	if err := json.Unmarshal(raw, &cp); err != nil {
		panic(err)
	}
	return &cp
}

func (p *concurrentPrefsProvider) GetUserDetails(_ *http.Request) (*models.User, error) {
	return p.user, nil
}

func (p *concurrentPrefsProvider) ReadFromPersister(_ string) (*models.Preference, error) {
	p.mu.Lock()
	onRead := p.onRead
	stored := clonePreference(p.stored)
	p.mu.Unlock()
	if onRead != nil {
		onRead()
	}
	return stored, nil
}

func (p *concurrentPrefsProvider) RecordPreferences(_ *http.Request, _ string, data *models.Preference) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stored = clonePreference(data)
	return nil
}

func (p *concurrentPrefsProvider) UpdateToken(_ http.ResponseWriter, _ *http.Request) string {
	return "test-token"
}

func TestSessionInjectorSerializesUserPrefsWriteAgainstAdapterManage(t *testing.T) {
	userID := uuid.Must(uuid.NewV4())
	prov := &concurrentPrefsProvider{
		user: &models.User{ID: userID},
		stored: &models.Preference{
			MeshAdapters: []*models.Adapter{
				{Location: "meshery-istio:10000", Name: "ISTIO"},
			},
			AnonymousUsageStats: true,
		},
	}

	h := &Handler{}

	adapterEntered := make(chan struct{})
	releaseAdapter := make(chan struct{})
	prefsReadAttempted := make(chan struct{}, 1)

	adapterHandler := h.SessionInjectorMiddleware(func(w http.ResponseWriter, req *http.Request, prefObj *models.Preference, user *models.User, provider models.Provider) {
		close(adapterEntered)
		<-releaseAdapter
		prefObj.MeshAdapters = append(prefObj.MeshAdapters, &models.Adapter{
			Location: "meshery-linkerd:10001",
			Name:     "LINKERD",
		})
		if err := provider.RecordPreferences(req, user.ID.String(), prefObj); err != nil {
			t.Errorf("adapter RecordPreferences failed: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	prefsHandler := h.SessionInjectorMiddleware(h.UserPrefsHandler)

	var wg sync.WaitGroup
	wg.Add(2)

	adapterRec := httptest.NewRecorder()
	go func() {
		defer wg.Done()
		req := httptest.NewRequest(http.MethodPost, "/api/system/adapter/manage", nil)
		req = req.WithContext(context.WithValue(req.Context(), models.ProviderCtxKey, models.Provider(prov)))
		adapterHandler.ServeHTTP(adapterRec, req)
	}()

	// Wait until the adapter manage request holds the per-user preference lock.
	<-adapterEntered

	prov.mu.Lock()
	prov.onRead = func() {
		select {
		case prefsReadAttempted <- struct{}{}:
		default:
		}
	}
	prov.mu.Unlock()

	prefsRec := httptest.NewRecorder()
	go func() {
		defer wg.Done()
		body := bytes.NewBufferString(`{"anonymousUsageStats":false}`)
		req := httptest.NewRequest(http.MethodPost, "/api/user/prefs", body)
		req = req.WithContext(context.WithValue(req.Context(), models.ProviderCtxKey, models.Provider(prov)))
		prefsHandler.ServeHTTP(prefsRec, req)
	}()

	// /api/user/prefs write must block before ReadFromPersister while adapter manage holds the lock.
	select {
	case <-prefsReadAttempted:
		close(releaseAdapter)
		t.Fatal("/api/user/prefs write read persisted preferences before adapter manage released the lock")
	case <-time.After(30 * time.Millisecond):
	}

	close(releaseAdapter)
	wg.Wait()

	if adapterRec.Code != http.StatusOK {
		t.Fatalf("adapter manage status = %d, want 200", adapterRec.Code)
	}
	if prefsRec.Code != http.StatusOK {
		t.Fatalf("user prefs POST status = %d, want 200; body: %s", prefsRec.Code, prefsRec.Body.String())
	}

	prov.mu.Lock()
	finalPrefs := clonePreference(prov.stored)
	prov.mu.Unlock()

	if finalPrefs.AnonymousUsageStats {
		t.Fatal("expected AnonymousUsageStats=false from /api/user/prefs write")
	}
	if len(finalPrefs.MeshAdapters) != 2 || finalPrefs.MeshAdapters[1].Location != "meshery-linkerd:10001" {
		t.Fatalf("expected both adapters preserved (no lost update), got %+v", finalPrefs.MeshAdapters)
	}
}

func TestSessionInjectorDoesNotBlockUserPrefsGet(t *testing.T) {
	userID := uuid.Must(uuid.NewV4())
	prov := &concurrentPrefsProvider{
		user: &models.User{ID: userID},
		stored: &models.Preference{
			AnonymousUsageStats: true,
		},
	}

	h := &Handler{}
	adapterEntered := make(chan struct{})
	releaseAdapter := make(chan struct{})

	adapterHandler := h.SessionInjectorMiddleware(func(w http.ResponseWriter, _ *http.Request, _ *models.Preference, _ *models.User, _ models.Provider) {
		close(adapterEntered)
		<-releaseAdapter
		w.WriteHeader(http.StatusOK)
	})
	prefsHandler := h.SessionInjectorMiddleware(h.UserPrefsHandler)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		req := httptest.NewRequest(http.MethodPost, "/api/system/adapter/manage", nil)
		req = req.WithContext(context.WithValue(req.Context(), models.ProviderCtxKey, models.Provider(prov)))
		adapterHandler.ServeHTTP(httptest.NewRecorder(), req)
	}()

	<-adapterEntered

	getDone := make(chan int, 1)
	go func() {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/user/prefs", nil)
		req = req.WithContext(context.WithValue(req.Context(), models.ProviderCtxKey, models.Provider(prov)))
		prefsHandler.ServeHTTP(rec, req)
		getDone <- rec.Code
	}()

	select {
	case code := <-getDone:
		if code != http.StatusOK {
			close(releaseAdapter)
			wg.Wait()
			t.Fatalf("GET /api/user/prefs status = %d, want 200", code)
		}
	case <-time.After(time.Second):
		close(releaseAdapter)
		wg.Wait()
		t.Fatal("GET /api/user/prefs blocked behind adapter preference lock")
	}

	close(releaseAdapter)
	wg.Wait()
}
