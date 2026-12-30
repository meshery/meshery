package models

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/meshery/schemas/models/v1beta1/workspace"
)

func TestRemoteProviderGetWorkspaces_ReturnsEmptyPageForNoContent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/workspaces" {
			http.NotFound(w, r)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)
	provider.Capabilities = Capabilities{{Feature: PersistWorkspaces, Endpoint: "/workspaces"}}

	data, err := provider.GetWorkspaces("token", "2", "10", "", "", "", "")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	var page workspace.WorkspacePage
	if err := json.Unmarshal(data, &page); err != nil {
		t.Fatalf("expected valid JSON workspace page, got %v", err)
	}

	if page.Page != 2 {
		t.Fatalf("expected page 2, got %d", page.Page)
	}
	if page.PageSize != 0 {
		t.Fatalf("expected page size 0, got %d", page.PageSize)
	}
	if page.TotalCount != 0 {
		t.Fatalf("expected total count 0, got %d", page.TotalCount)
	}
	if len(page.Workspaces) != 0 {
		t.Fatalf("expected no workspaces, got %d", len(page.Workspaces))
	}
}

func TestRemoteProviderGetWorkspaces_PreservesJSONBodyForOK(t *testing.T) {
	expected := `{"page":1,"page_size":1,"total_count":1,"workspaces":[{"name":"demo"}]}`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/workspaces" {
			http.NotFound(w, r)
			return
		}

		_, _ = io.WriteString(w, expected)
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)
	provider.Capabilities = Capabilities{{Feature: PersistWorkspaces, Endpoint: "/workspaces"}}

	data, err := provider.GetWorkspaces("token", "1", "10", "", "", "", "")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if string(data) != expected {
		t.Fatalf("expected response body %s, got %s", expected, string(data))
	}
}

func TestRemoteProviderGetViewsOfWorkspace_ReturnsErrorWhenProviderUnreachable(t *testing.T) {
	provider := newTestRemoteProvider(t, "http://127.0.0.1:1")
	provider.Capabilities = Capabilities{{Feature: PersistWorkspaces, Endpoint: "/workspaces"}}

	req := httptest.NewRequest(http.MethodGet, "http://meshery.local/workspaces/workspace-id/views", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "token"})

	data, err := provider.GetViewsOfWorkspace(req, "workspace-id", "", "", "", "", "")
	if err == nil {
		t.Fatal("expected error when remote provider is unreachable")
	}
	if data != nil {
		t.Fatalf("expected nil data on unreachable provider, got %q", string(data))
	}
}

func TestRemoteProviderGetTeamsOfWorkspace_ReturnsErrorWhenProviderUnreachable(t *testing.T) {
	provider := newTestRemoteProvider(t, "http://127.0.0.1:1")
	provider.Capabilities = Capabilities{{Feature: PersistWorkspaces, Endpoint: "/workspaces"}}

	req := httptest.NewRequest(http.MethodGet, "http://meshery.local/workspaces/workspace-id/teams", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "token"})

	data, err := provider.GetTeamsOfWorkspace(req, "workspace-id", "", "", "", "", "")
	if err == nil {
		t.Fatal("expected error when remote provider is unreachable")
	}
	if data != nil {
		t.Fatalf("expected nil data on unreachable provider, got %q", string(data))
	}
}

type workspaceCollectionCall func(provider *RemoteProvider, req *http.Request) ([]byte, error)

func newWorkspaceCollectionRequest(suffix string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "http://meshery.local/workspaces/workspace-id/"+suffix, nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "token"})
	return req
}

func workspaceCollectionTestCases() []struct {
	name   string
	suffix string
	call   workspaceCollectionCall
} {
	return []struct {
		name   string
		suffix string
		call   workspaceCollectionCall
	}{
		{
			name:   "environments",
			suffix: "environments",
			call: func(p *RemoteProvider, req *http.Request) ([]byte, error) {
				return p.GetEnvironmentsOfWorkspace(req, "workspace-id", "2", "10", "", "", "")
			},
		},
		{
			name:   "designs",
			suffix: "designs",
			call: func(p *RemoteProvider, req *http.Request) ([]byte, error) {
				return p.GetDesignsOfWorkspace(req, "workspace-id", "2", "10", "", "", "", nil)
			},
		},
		{
			name:   "views",
			suffix: "views",
			call: func(p *RemoteProvider, req *http.Request) ([]byte, error) {
				return p.GetViewsOfWorkspace(req, "workspace-id", "2", "10", "", "", "")
			},
		},
		{
			name:   "teams",
			suffix: "teams",
			call: func(p *RemoteProvider, req *http.Request) ([]byte, error) {
				return p.GetTeamsOfWorkspace(req, "workspace-id", "2", "10", "", "", "")
			},
		},
	}
}

func TestRemoteProviderWorkspaceCollections_ReturnEmptyPageForNoContent(t *testing.T) {
	for _, tc := range workspaceCollectionTestCases() {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/workspaces/workspace-id/"+tc.suffix {
					http.NotFound(w, r)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer server.Close()

			provider := newTestRemoteProvider(t, server.URL)
			provider.Capabilities = Capabilities{{Feature: PersistWorkspaces, Endpoint: "/workspaces"}}

			data, err := tc.call(provider, newWorkspaceCollectionRequest(tc.suffix))
			if err != nil {
				t.Fatalf("expected no error, got %v", err)
			}

			var page struct {
				Page         int               `json:"page"`
				PageSize     int               `json:"pageSize"`
				TotalCount   int               `json:"totalCount"`
				Environments []json.RawMessage `json:"environments"`
				Designs      []json.RawMessage `json:"designs"`
				Views        []json.RawMessage `json:"views"`
				Teams        []json.RawMessage `json:"teams"`
			}
			if err := json.Unmarshal(data, &page); err != nil {
				t.Fatalf("expected valid JSON page, got %v (body %q)", err, string(data))
			}
			if page.Page != 2 {
				t.Fatalf("page = %d, want 2", page.Page)
			}
			if page.PageSize != 0 {
				t.Fatalf("pageSize = %d, want 0", page.PageSize)
			}
			if page.TotalCount != 0 {
				t.Fatalf("totalCount = %d, want 0", page.TotalCount)
			}
			lists := map[string]int{
				"environments": len(page.Environments),
				"designs":      len(page.Designs),
				"views":        len(page.Views),
				"teams":        len(page.Teams),
			}
			if got := lists[tc.name]; got != 0 {
				t.Fatalf("%s list has %d entries, want 0", tc.name, got)
			}
		})
	}
}

func TestRemoteProviderWorkspaceCollections_PreserveJSONBodyForOK(t *testing.T) {
	for _, tc := range workspaceCollectionTestCases() {
		t.Run(tc.name, func(t *testing.T) {
			expected := `{"page":2,"totalCount":1,"` + tc.name + `":[{"name":"demo"}]}`
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/workspaces/workspace-id/"+tc.suffix {
					http.NotFound(w, r)
					return
				}
				_, _ = io.WriteString(w, expected)
			}))
			defer server.Close()

			provider := newTestRemoteProvider(t, server.URL)
			provider.Capabilities = Capabilities{{Feature: PersistWorkspaces, Endpoint: "/workspaces"}}

			data, err := tc.call(provider, newWorkspaceCollectionRequest(tc.suffix))
			if err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
			if string(data) != expected {
				t.Fatalf("expected response body %s, got %s", expected, string(data))
			}
		})
	}
}

func TestRemoteProviderWorkspaceCollections_ReturnErrorForServiceUnavailable(t *testing.T) {
	for _, tc := range workspaceCollectionTestCases() {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/workspaces/workspace-id/"+tc.suffix {
					http.NotFound(w, r)
					return
				}
				w.WriteHeader(http.StatusServiceUnavailable)
			}))
			defer server.Close()

			provider := newTestRemoteProvider(t, server.URL)
			provider.Capabilities = Capabilities{{Feature: PersistWorkspaces, Endpoint: "/workspaces"}}

			data, err := tc.call(provider, newWorkspaceCollectionRequest(tc.suffix))
			if err == nil {
				t.Fatalf("expected error for 503 response, got payload %q", string(data))
			}
			if data != nil {
				t.Fatalf("expected nil data on 503, got %q", string(data))
			}
		})
	}
}
