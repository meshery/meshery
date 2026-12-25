package ai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTTPClientDoJSONRejectsOversizedOrTrailingJSON(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{
			name: "response exceeds limit after valid JSON",
			body: `{"ok":true}` + strings.Repeat(" ", MaxResponseBodyBytes),
		},
		{
			name: "multiple JSON values",
			body: `{"ok":true}{"extra":true}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, tt.body)
			}))
			defer srv.Close()

			client := NewHTTPClient("test", srv.URL, "", 0, 0, srv.Client())
			var out struct {
				OK bool `json:"ok"`
			}
			err := client.DoJSON(t.Context(), http.MethodGet, "/", false, nil, &out)
			if err == nil {
				t.Fatal("expected oversized or trailing JSON response to be rejected")
			}
		})
	}
}
