package models

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/meshery/meshery/server/internal/sql"
	"github.com/meshery/meshkit/database"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestDefaultLocalProviderGetK8sContextsRedactsCredentials(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		if strings.Contains(err.Error(), "requires cgo") {
			t.Skip("skipping database test: sqlite requires cgo")
		}
		t.Fatalf("failed to open sqlite: %v", err)
	}
	dbHandler := &database.Handler{DB: db, Mutex: &sync.Mutex{}}
	require.NoError(t, dbHandler.AutoMigrate(&K8sContext{}))

	persister := &MesheryK8sContextPersister{DB: dbHandler}
	ctx := &K8sContext{
		ID:     "ctx-1",
		Name:   "kind-test",
		Server: "https://127.0.0.1:6443",
		Auth: sql.Map{
			"client-key-data":         "PRIVATE-KEY-MATERIAL",
			"client-certificate-data": "CLIENT-CERT-MATERIAL",
			"token":                   "BEARER-SECRET",
		},
		Cluster: sql.Map{
			"certificate-authority-data": "CA-CERT-MATERIAL",
		},
	}
	require.NoError(t, dbHandler.Create(ctx).Error)

	lp := &DefaultLocalProvider{
		MesheryK8sContextPersister: persister,
	}

	// withCredentials=false must redact Auth and Cluster while preserving metadata.
	rawRedacted, err := lp.GetK8sContexts("", "0", "10", "", "", "", false)
	require.NoError(t, err)
	require.NotContains(t, string(rawRedacted), "PRIVATE-KEY-MATERIAL")
	require.NotContains(t, string(rawRedacted), "CLIENT-CERT-MATERIAL")
	require.NotContains(t, string(rawRedacted), "BEARER-SECRET")
	require.NotContains(t, string(rawRedacted), "CA-CERT-MATERIAL")

	var redactedPage MesheryK8sContextPage
	require.NoError(t, json.Unmarshal(rawRedacted, &redactedPage))
	require.Len(t, redactedPage.Contexts, 1)
	require.Equal(t, "ctx-1", redactedPage.Contexts[0].ID)
	require.Equal(t, "kind-test", redactedPage.Contexts[0].Name)
	require.Equal(t, "https://127.0.0.1:6443", redactedPage.Contexts[0].Server)
	require.Equal(t, uint64(0), redactedPage.Page)
	require.Equal(t, uint64(10), redactedPage.PageSize)
	require.Equal(t, 1, redactedPage.TotalCount)
	require.Empty(t, redactedPage.Contexts[0].Auth)
	require.Empty(t, redactedPage.Contexts[0].Cluster)

	// withCredentials=true must preserve Auth and Cluster for internal server callers.
	rawFull, err := lp.GetK8sContexts("", "0", "10", "", "", "", true)
	require.NoError(t, err)
	var fullPage MesheryK8sContextPage
	require.NoError(t, json.Unmarshal(rawFull, &fullPage))
	require.Len(t, fullPage.Contexts, 1)
	require.Equal(t, "PRIVATE-KEY-MATERIAL", fullPage.Contexts[0].Auth["client-key-data"])
	require.Equal(t, "CA-CERT-MATERIAL", fullPage.Contexts[0].Cluster["certificate-authority-data"])
}

func TestRemoteProviderUpdateJWKsBoundsResponseBody(t *testing.T) {
	oversizedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"keys":[{"kid":"` + strings.Repeat("a", maxJWKSResponseBytes+1024) + `"}]}`))
	}))
	defer oversizedSrv.Close()

	rp := &RemoteProvider{
		RemoteProviderURL: oversizedSrv.URL,
		Log:               testKubeLogger(t),
	}
	err := rp.UpdateJWKs()
	require.Error(t, err, "oversized JWKS response must be rejected")

	validSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"keys":[{"kid":"k1","kty":"RSA"}]}`))
	}))
	defer validSrv.Close()

	rp.RemoteProviderURL = validSrv.URL
	require.NoError(t, rp.UpdateJWKs())
	require.Len(t, rp.Keys, 1)
	require.Equal(t, "k1", rp.Keys[0]["kid"])
}

func TestRemoteProviderUpdateJWKsExactLimitAndRetainsKeys(t *testing.T) {
	const prefix = `{"keys":[{"kid":"exact","kty":"RSA"}]}`
	exact := prefix + strings.Repeat(" ", maxJWKSResponseBytes-len(prefix))
	oversized := `{"keys":[{"kid":"replacement","kty":"RSA"}]}`
	oversized += strings.Repeat(" ", maxJWKSResponseBytes+1-len(oversized))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(exact))
	}))
	defer srv.Close()

	rp := &RemoteProvider{RemoteProviderURL: srv.URL, Log: testKubeLogger(t)}
	require.NoError(t, rp.UpdateJWKs())
	require.Len(t, rp.Keys, 1)
	require.Equal(t, "exact", rp.Keys[0]["kid"])
	previous := rp.Keys

	oversizedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(oversized))
	}))
	defer oversizedSrv.Close()

	rp.RemoteProviderURL = oversizedSrv.URL
	require.Error(t, rp.UpdateJWKs())
	require.Equal(t, previous, rp.Keys)
}
