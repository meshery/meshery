package model

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"k8s.io/client-go/rest"
)

func TestPollBroker_ReturnsErrorWhenAllLookupsFail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	client, err := newBrokerRESTClient(rest.Config{Host: srv.URL})
	if err != nil {
		t.Fatalf("newBrokerRESTClient failed: %v", err)
	}

	broker, err := pollBroker(client, 2, 0)
	if err == nil {
		t.Fatalf("expected error when all broker lookups fail, got broker=%+v", broker)
	}
	if broker != nil {
		t.Fatalf("expected nil broker on failure, got %+v", broker)
	}
}
