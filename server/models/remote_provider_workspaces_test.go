package models

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	meshkiterrors "github.com/meshery/meshkit/errors"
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

type workspaceCollectionCall func(provider *RemoteProvider, req *http.Request, page string) ([]byte, error)

func newWorkspaceCollectionRequest(suffix string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "http://meshery.local/workspaces/workspace-id/"+suffix, nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "token"})
	return req
}

func workspaceCollectionTestCases() []struct {
	name          string
	suffix        string
	pageSizeKey   string
	totalCountKey string
	call          workspaceCollectionCall
} {
	return []struct {
		name          string
		suffix        string
		pageSizeKey   string
		totalCountKey string
		call          workspaceCollectionCall
	}{
		{
			name:          "environments",
			suffix:        "environments",
			pageSizeKey:   "page_size",
			totalCountKey: "total_count",
			call: func(p *RemoteProvider, req *http.Request, page string) ([]byte, error) {
				return p.GetEnvironmentsOfWorkspace(req, "workspace-id", page, "10", "", "", "")
			},
		},
		{
			name:          "designs",
			suffix:        "designs",
			pageSizeKey:   "page_size",
			totalCountKey: "total_count",
			call: func(p *RemoteProvider, req *http.Request, page string) ([]byte, error) {
				return p.GetDesignsOfWorkspace(req, "workspace-id", page, "10", "", "", "", nil)
			},
		},
		{
			name:          "views",
			suffix:        "views",
			pageSizeKey:   "pageSize",
			totalCountKey: "totalCount",
			call: func(p *RemoteProvider, req *http.Request, page string) ([]byte, error) {
				return p.GetViewsOfWorkspace(req, "workspace-id", page, "10", "", "", "")
			},
		},
		{
			name:          "teams",
			suffix:        "teams",
			pageSizeKey:   "pageSize",
			totalCountKey: "totalCount",
			call: func(p *RemoteProvider, req *http.Request, page string) ([]byte, error) {
				return p.GetTeamsOfWorkspace(req, "workspace-id", page, "10", "", "", "")
			},
		},
	}
}

func TestRemoteProviderWorkspaceCollections_ReturnEmptyPageForNoContent(t *testing.T) {
	for _, tc := range workspaceCollectionTestCases() {
		for _, pageParam := range []string{"", "0", "2"} {
			t.Run(tc.name+"/page="+pageParam, func(t *testing.T) {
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

				data, err := tc.call(provider, newWorkspaceCollectionRequest(tc.suffix), pageParam)
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}

				var raw map[string]json.RawMessage
				if err := json.Unmarshal(data, &raw); err != nil {
					t.Fatalf("expected valid JSON object, got %v (body %q)", err, string(data))
				}

				wantPage := "0"
				if pageParam == "2" {
					wantPage = "2"
				}
				expectedFields := map[string]string{
					"page":           wantPage,
					tc.pageSizeKey:   "0",
					tc.totalCountKey: "0",
					tc.name:          "[]",
				}
				if len(raw) != len(expectedFields) {
					t.Fatalf("unexpected field count %d in %s; want %d", len(raw), string(data), len(expectedFields))
				}
				for key, want := range expectedFields {
					got, ok := raw[key]
					if !ok {
						t.Fatalf("missing key %q in %s", key, string(data))
					}
					if string(got) != want {
						t.Fatalf("key %q = %s, want %s (body %s)", key, string(got), want, string(data))
					}
				}
			})
		}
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

			data, err := tc.call(provider, newWorkspaceCollectionRequest(tc.suffix), "2")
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

			data, err := tc.call(provider, newWorkspaceCollectionRequest(tc.suffix), "2")
			if err == nil {
				t.Fatalf("expected error for 503 response, got payload %q", string(data))
			}
			if data != nil {
				t.Fatalf("expected nil data on 503, got %q", string(data))
			}
		})
	}
}

func TestRemoteProviderWorkspaceCollections_ReturnPageNumberErrorForInvalidPageOnNoContent(t *testing.T) {
	for _, tc := range workspaceCollectionTestCases() {
		for _, pageParam := range []string{"abc", "-1"} {
			t.Run(tc.name+"/page="+pageParam, func(t *testing.T) {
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

				data, err := tc.call(provider, newWorkspaceCollectionRequest(tc.suffix), pageParam)
				if err == nil {
					t.Fatalf("expected error for invalid page %q, got payload %q", pageParam, string(data))
				}
				if got := meshkiterrors.GetCode(err); got != ErrPageNumberCode {
					t.Fatalf("expected error code %s, got %s (err=%v)", ErrPageNumberCode, got, err)
				}
				if data != nil {
					t.Fatalf("expected nil data for invalid page, got %q", string(data))
				}
			})
		}
	}
}
