package helm

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshkit/errors"
)

const sampleIndexYAML = `apiVersion: v1
entries:
  zeta:
    - name: zeta
      version: 1.0.0
  alpha:
    - name: alpha
      version: 0.2.0
`

func TestCheckHealth_VerifiesRepoAndAuth(t *testing.T) {
	basicHeader := "Basic " + base64.StdEncoding.EncodeToString([]byte("helm:secret"))

	cases := []struct {
		name       string
		credSecret map[string]interface{}
		wantAuth   string
	}{
		{name: "anonymous", credSecret: nil, wantAuth: ""},
		{name: "bearer token", credSecret: map[string]interface{}{"secret": "repo-token"}, wantAuth: "Bearer repo-token"},
		{name: "basic auth", credSecret: map[string]interface{}{"secret": map[string]interface{}{"secret": "helm:secret"}}, wantAuth: basicHeader},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotAuth string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/charts/index.yaml" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				gotAuth = r.Header.Get("Authorization")
				if gotAuth != tc.wantAuth {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				_, _ = w.Write([]byte(sampleIndexYAML))
			}))
			defer srv.Close()

			meta := map[string]interface{}{"url": srv.URL + "/charts"}
			if err := CheckHealth(context.Background(), meta, tc.credSecret); err != nil {
				t.Fatalf("CheckHealth failed: %v", err)
			}
			if gotAuth != tc.wantAuth {
				t.Fatalf("Authorization = %q, want %q", gotAuth, tc.wantAuth)
			}
			wantCharts := []string{"alpha", "zeta"}
			if got := meta["charts"]; !reflect.DeepEqual(got, wantCharts) {
				t.Fatalf("charts = %v, want %v", got, wantCharts)
			}
		})
	}
}

func TestCheckHealth_RejectsFailures(t *testing.T) {
	unauthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer unauthSrv.Close()

	badYAMLSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("not: [valid: yaml"))
	}))
	defer badYAMLSrv.Close()

	noEntriesSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("apiVersion: v1\n"))
	}))
	defer noEntriesSrv.Close()

	cases := []struct {
		name string
		url  string
	}{
		{name: "empty url", url: ""},
		{name: "non-http scheme", url: "file:///etc/passwd"},
		{name: "unauthorized", url: unauthSrv.URL},
		{name: "invalid yaml", url: badYAMLSrv.URL},
		{name: "missing entries", url: noEntriesSrv.URL},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckHealth(context.Background(), map[string]interface{}{"url": tc.url}, nil)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if got := errors.GetCode(err); got != machines.ErrConnectionHealthCheckCode {
				t.Fatalf("error code = %q, want %q", got, machines.ErrConnectionHealthCheckCode)
			}
		})
	}
}

func TestFetchRepoCharts_RejectsOversizedIndex(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("entries:\n  alpha:\n    - name: alpha\n#" + strings.Repeat("x", helmIndexMaxBytes)))
	}))
	defer srv.Close()

	if _, err := FetchRepoCharts(context.Background(), srv.URL, ""); err == nil {
		t.Fatal("expected oversized index error, got nil")
	}
}
