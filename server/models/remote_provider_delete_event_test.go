package models

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/logger"
)

func TestRemoteProviderDeleteEvent_InvalidURLReturnsError(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	rp := &RemoteProvider{
		RemoteProviderURL:  "http://[::1]:namedport",
		ProviderProperties: ProviderProperties{Capabilities: Capabilities{{Feature: PersistEvents, Endpoint: "/api/events"}}},
		Log:                log,
	}

	if err := rp.DeleteEvent("test-token", uuid.Nil); err == nil {
		t.Fatal("expected error for malformed RemoteProviderURL, got nil")
	}
}

func TestRemoteProviderDeleteEvent_SuccessAndNonOK(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	statusCode := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			t.Errorf("expected DELETE request, got %s", r.Method)
		}
		w.WriteHeader(statusCode)
	}))
	defer srv.Close()

	rp := &RemoteProvider{
		RemoteProviderURL:  srv.URL,
		ProviderProperties: ProviderProperties{Capabilities: Capabilities{{Feature: PersistEvents, Endpoint: "/api/events"}}},
		Log:                log,
	}

	if err := rp.DeleteEvent("test-token", uuid.Nil); err != nil {
		t.Fatalf("expected nil error on 200 OK, got: %v", err)
	}

	statusCode = http.StatusInternalServerError
	if err := rp.DeleteEvent("test-token", uuid.Nil); err == nil {
		t.Fatal("expected error on 500 Internal Server Error, got nil")
	}
}
