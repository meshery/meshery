package models

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshery/server/models/httputil"
)

// A provider that throttles a connection create or update answers 429 with a
// Retry-After delay. Both write paths must keep that delay on the error, so the
// handler can pass it on instead of falling back to its 1-second default.
func TestRemoteProviderConnectionWritesKeepRetryAfter(t *testing.T) {
	const token = "test-user-jwt"
	connID := uuid.Must(uuid.NewV4())

	cases := []struct {
		name       string
		retryAfter string // header the provider sends, "" for none
		want       string // delay carried by the error, "" for none
	}{
		{"provider delay", "30", "30"},
		{"no delay", "", ""},
		{"invalid delay", "soon", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// The update looks the connection up before it sends the PUT.
				if r.Method == http.MethodGet {
					w.Header().Set("Content-Type", "application/json")
					_, _ = fmt.Fprintf(w, `{"id":%q,"name":"conn","kind":"prometheus"}`, connID.String())
					return
				}
				if tc.retryAfter != "" {
					w.Header().Set("Retry-After", tc.retryAfter)
				}
				w.WriteHeader(http.StatusTooManyRequests)
			}))
			defer server.Close()

			provider := newTestRemoteProvider(t, server.URL)
			provider.Capabilities = Capabilities{{Feature: PersistConnection, Endpoint: "/api/integrations/connections"}}

			_, saveErr := provider.SaveConnection(&connections.ConnectionPayload{Name: "conn", Kind: "prometheus"}, token, false)
			_, updateErr := provider.UpdateConnectionById(token, &connections.ConnectionPayload{Name: "conn", Kind: "prometheus"}, connID.String())

			for name, err := range map[string]error{"SaveConnection": saveErr, "UpdateConnectionById": updateErr} {
				if err == nil {
					t.Fatalf("%s returned nil, want an HTTP 429 error", name)
				}
				if got := httputil.StatusForProviderError(err, 0); got != http.StatusTooManyRequests {
					t.Errorf("%s: provider status = %d, want 429", name, got)
				}
				if got, _ := httputil.ProviderRetryAfterSeconds(err); got != tc.want {
					t.Errorf("%s: provider Retry-After = %q, want %q", name, got, tc.want)
				}
			}
		})
	}
}
