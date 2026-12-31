package models

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	meshkiterrors "github.com/meshery/meshkit/errors"
)

// Check the JSON itself. Decoding a page into a Go struct would hide missing
// zero values and null lists.
func TestRemoteProviderEnvironmentCollections(t *testing.T) {
	const id = "environment-id"
	for collection, path := range map[string]string{
		"environments": "/environments",
		"connections":  "/environments/" + id + "/connections",
	} {
		t.Run(collection, func(t *testing.T) {
			success := `{"page":2, "pageSize":1, "totalCount":1, "` + collection + `":[{"name":"demo"}]}`
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != path || r.URL.Query().Get("pagesize") != "10" {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				switch r.URL.Query().Get("search") {
				case "present":
					_, _ = io.WriteString(w, success)
				case "unavailable":
					w.WriteHeader(http.StatusServiceUnavailable)
				default:
					w.WriteHeader(http.StatusNoContent)
				}
			}))
			defer server.Close()

			provider := newTestRemoteProvider(t, server.URL)
			provider.Capabilities = Capabilities{{Feature: PersistEnvironments, Endpoint: "/environments"}}
			get := func(page, search string) ([]byte, error) {
				if collection == "environments" {
					return provider.GetEnvironments("token", page, "10", search, "", "", "org-id")
				}
				req := httptest.NewRequest(http.MethodGet, "http://meshery.local"+path, nil)
				req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "token"})
				return provider.GetConnectionsOfEnvironment(req, id, page, "10", search, "", "")
			}

			for _, tc := range []struct{ name, page, want string }{
				{"requestedPage", "2", "2"},
				{"defaultPage", "", "0"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					data, err := get(tc.page, "")
					if err != nil {
						t.Fatal(err)
					}
					var page map[string]json.RawMessage
					if err := json.Unmarshal(data, &page); err != nil {
						t.Fatalf("expected JSON page, got %q: %v", data, err)
					}
					for key, want := range map[string]string{
						"page": tc.want, "pageSize": "0", "totalCount": "0", collection: "[]",
					} {
						if string(page[key]) != want {
							t.Errorf("expected %s to be %s, got %s", key, want, data)
						}
					}
				})
			}

			for _, tc := range []struct{ name, page string }{
				{"invalidPage", "invalid"},
				{"negativePage", "-2"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					data, err := get(tc.page, "")
					if data != nil || err == nil || meshkiterrors.GetCode(err) != ErrPageNumberCode {
						t.Fatalf("expected a page number error and nil data, got %q, %v", data, err)
					}
				})
			}
			t.Run("preservesOK", func(t *testing.T) {
				if data, err := get("2", "present"); err != nil || string(data) != success {
					t.Fatalf("expected unchanged JSON, got %q, %v", data, err)
				}
			})
			t.Run("serviceUnavailable", func(t *testing.T) {
				if data, err := get("2", "unavailable"); err == nil || data != nil {
					t.Fatalf("expected a provider error and nil data, got %q, %v", data, err)
				}
			})
		})
	}
}
