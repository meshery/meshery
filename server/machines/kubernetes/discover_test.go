package kubernetes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	mkkube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/schemas/models/core"
	k8sclient "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

type mockProviderForDiscoverTest struct {
	models.Provider
	savedContext models.K8sContext
}

func (m *mockProviderForDiscoverTest) SaveK8sContext(token string, k8sContext models.K8sContext, metadata map[string]any) (connections.Connection, error) {
	m.savedContext = k8sContext
	return connections.Connection{ID: core.Uuid(uuid.Must(uuid.NewV4()))}, nil
}

func TestDiscoverAction_PropagatesServerIDAndVersionToMachineCtx(t *testing.T) {
	clusterUID := "30e099e0-ef31-477a-9f2d-754ee9b1d41a"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/namespaces/kube-system" {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"metadata": map[string]string{"uid": clusterUID},
			})
			return
		}
		if r.URL.Path == "/version" {
			_ = json.NewEncoder(w).Encode(map[string]string{
				"major":      "1",
				"minor":      "30",
				"gitVersion": "v1.30.0",
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	clientset, err := k8sclient.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	mockProv := &mockProviderForDiscoverTest{}
	machineCtx := &MachineCtx{
		K8sContext: models.K8sContext{
			Name:   "test-ctx",
			Server: server.URL,
		},
		clientset: &mkkube.Client{KubeClient: clientset},
		log:       log,
	}

	ctx := context.WithValue(context.Background(), models.ProviderCtxKey, mockProv)
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")

	da := &DiscoverAction{}
	nextEvent, _, err := da.Execute(ctx, machineCtx, nil)
	if err != nil {
		t.Fatalf("unexpected DiscoverAction error: %v", err)
	}
	if nextEvent != machines.Register {
		t.Fatalf("expected next event %v, got %v", machines.Register, nextEvent)
	}

	// Verify that machineCtx.K8sContext has been updated in memory
	if machineCtx.K8sContext.KubernetesServerID == nil {
		t.Fatalf("expected machineCtx.K8sContext.KubernetesServerID to be populated, but it was nil")
	}
	if machineCtx.K8sContext.KubernetesServerID.String() != clusterUID {
		t.Fatalf("expected KubernetesServerID %s, got %s", clusterUID, machineCtx.K8sContext.KubernetesServerID.String())
	}
	if machineCtx.K8sContext.Version != "v1.30.0" {
		t.Fatalf("expected Version v1.30.0, got %s", machineCtx.K8sContext.Version)
	}

	// Verify K8sContextSnapshot also reflects the updated server ID
	snap := machineCtx.K8sContextSnapshot()
	if snap.KubernetesServerID == nil || snap.KubernetesServerID.String() != clusterUID {
		t.Fatalf("expected K8sContextSnapshot().KubernetesServerID to be %s, got %v", clusterUID, snap.KubernetesServerID)
	}

	t.Run("local probe only updates an existing connection", func(t *testing.T) {
		db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "meshery.db")})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.DBClose() })
		if err := db.AutoMigrate(connections.Connection{}, models.K8sContext{}); err != nil {
			t.Fatal(err)
		}
		provider := &models.DefaultLocalProvider{
			ConnectionPersister:        &models.ConnectionPersister{DB: &db},
			MesheryK8sContextPersister: &models.MesheryK8sContextPersister{DB: &db},
		}
		for name, metadata := range map[string]map[string]interface{}{
			"missing metadata":   nil,
			"matching server ID": {"kubernetesServerId": clusterUID, "reserved": "preserved"},
		} {
			t.Run(name, func(t *testing.T) {
				id := uuid.Must(uuid.NewV4())
				connection := connections.Connection{ID: id, Status: connections.NOTFOUND, Metadata: metadata}
				if err := db.Create(&connection).Error; err != nil {
					t.Fatal(err)
				}
				k8sContext := models.K8sContext{ID: uuid.Must(uuid.NewV4()).String(), ConnectionID: id.String(), Name: "test-ctx", Server: server.URL}
				if _, err := provider.MesheryK8sContextPersister.SaveMesheryK8sContext(k8sContext); err != nil {
					t.Fatal(err)
				}
				sm, err := New(id.String(), uuid.Nil, log)
				if err != nil {
					t.Fatal(err)
				}
				sm.Provider = provider
				sm.Context = &MachineCtx{K8sContext: k8sContext, clientset: &mkkube.Client{KubeClient: clientset}, log: log}
				sm.CurrentState = machines.NOTFOUND
				sm.States[machines.REGISTERED] = machines.State{Action: &NotFoundAction{}}
				event, err := sm.SendEvent(context.Background(), machines.Discovery, nil)
				if err != nil || event == nil || event.ResolvedAt != nil || event.ActedUpon != id {
					t.Fatalf("legacy connection: event = %+v, error = %v", event, err)
				}
				stored, err := provider.ConnectionPersister.GetConnection(id, "")
				if err != nil || stored.Kind != "kubernetes" || stored.Name != "test-ctx" || stored.ConnectionType != "platform" ||
					stored.SubType != "orchestrator" || stored.Status != connections.REGISTERED || stored.Metadata["kubernetesServerId"] != clusterUID {
					t.Fatalf("discovered connection = %+v, error = %v", stored, err)
				}
				if metadata != nil && stored.Metadata["reserved"] != "preserved" {
					t.Fatalf("discovery clobbered existing metadata: %+v", stored.Metadata)
				}
				if _, err := provider.DeleteConnection(nil, id); err != nil {
					t.Fatal(err)
				}
				sm.ResetState()
				if event, err := sm.SendEvent(context.Background(), machines.Discovery, nil); err != nil || event != nil {
					t.Errorf("deleted connection: event = %+v, error = %v", event, err)
				}
				for _, record := range []any{&connections.Connection{}, &models.K8sContext{}} {
					var count int64
					if err := db.Model(record).Count(&count).Error; err != nil || count != 0 {
						t.Fatalf("after probing the deleted connection, %T count = %d, error = %v", record, count, err)
					}
				}
			})
		}
	})
}

func TestRefreshK8sContext_SynchronizesMissingServerID(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	existingID := core.Uuid(uuid.Must(uuid.NewV4()))
	m := &MachineCtx{
		K8sContext: models.K8sContext{
			Name:   "cluster-1",
			Server: "https://k8s.example.com:6443",
		},
		clientset: &mkkube.Client{},
		log:       log,
	}

	newCtx := models.K8sContext{
		Name:               "cluster-1",
		Server:             "https://k8s.example.com:6443",
		KubernetesServerID: &existingID,
	}

	changed, err := m.RefreshK8sContext(newCtx, nil, log)
	if err != nil {
		t.Fatalf("unexpected RefreshK8sContext error: %v", err)
	}
	if !changed {
		t.Fatalf("expected changed to be true when populating missing server ID")
	}
	if m.K8sContext.KubernetesServerID == nil || *m.K8sContext.KubernetesServerID != existingID {
		t.Fatalf("expected KubernetesServerID to be %s, got %v", existingID, m.K8sContext.KubernetesServerID)
	}
}

func TestRefreshK8sContext_ReturnsErrorOnInvalidCredentials(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	m := &MachineCtx{
		K8sContext: models.K8sContext{
			Name:   "cluster-1",
			Server: "https://k8s.example.com:6443",
		},
		log: log,
	}

	badCtx := models.K8sContext{
		Name:   "cluster-1",
		Server: "https://k8s-new.example.com:6443",
	}

	changed, err := m.RefreshK8sContext(badCtx, events.NewEvent(), log)
	if err == nil {
		t.Fatalf("expected error on invalid credentials, got nil")
	}
	if changed {
		t.Fatalf("expected changed=false on error, got true")
	}
}

// TestDiscoverAction_NilProviderReturnsError verifies that DiscoverAction.Execute
// returns ErrDiscoverAction with a populated error event instead of panicking when
// the provider is missing or nil in the context.
func TestDiscoverAction_NilProviderReturnsError(t *testing.T) {
	clusterUID := "30e099e0-ef31-477a-9f2d-754ee9b1d41a"
	connectionID := uuid.Must(uuid.NewV4())

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/namespaces/kube-system" {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"metadata": map[string]string{"uid": clusterUID},
			})
			return
		}
		if r.URL.Path == "/version" {
			_ = json.NewEncoder(w).Encode(map[string]string{
				"major":      "1",
				"minor":      "30",
				"gitVersion": "v1.30.0",
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	clientset, err := k8sclient.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name  string
		build func() context.Context
	}{
		{
			name: "missing provider key in context",
			build: func() context.Context {
				return context.WithValue(context.Background(), models.TokenCtxKey, "test-token")
			},
		},
		{
			name: "explicit nil provider in context",
			build: func() context.Context {
				ctx := context.WithValue(context.Background(), models.TokenCtxKey, "test-token")
				return context.WithValue(ctx, models.ProviderCtxKey, nil)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			machineCtx := &MachineCtx{
				K8sContext: models.K8sContext{
					Name:         "test-ctx",
					Server:       server.URL,
					ConnectionID: connectionID.String(),
				},
				clientset: &mkkube.Client{KubeClient: clientset},
				log:       log,
			}

			da := &DiscoverAction{}
			nextEvent, ev, err := da.Execute(tc.build(), machineCtx, nil)
			if err == nil {
				t.Fatalf("expected error for nil provider, got nil")
			}
			if nextEvent != machines.NoOp {
				t.Fatalf("expected next event %v, got %v", machines.NoOp, nextEvent)
			}
			if gotCode := meshkiterrors.GetCode(err); gotCode != ErrDiscoverActionCode {
				t.Fatalf("expected error code %q, got %q (err=%v)", ErrDiscoverActionCode, gotCode, err)
			}
			if ev == nil {
				t.Fatalf("expected non-nil event on nil provider error")
			}
			if ev.ActedUpon != core.Uuid(connectionID) {
				t.Fatalf("expected event ActedUpon %s, got %s", connectionID, ev.ActedUpon)
			}
			if ev.Metadata == nil || ev.Metadata["error"] == nil {
				t.Fatalf("expected event metadata to include error, got %v", ev.Metadata)
			}
		})
	}
}
