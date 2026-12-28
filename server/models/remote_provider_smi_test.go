package models

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
	"github.com/spf13/viper"
)

func TestRemoteProviderPublishSmiResultsDoesNotUseGlobalOptToken(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	// Do not call t.Parallel() here: this test mutates process-global viper state.
	prev := viper.Get("opt-token")
	viper.SetDefault("opt-token", "leaked-global-token")
	t.Cleanup(func() { viper.SetDefault("opt-token", prev) })

	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	p := &RemoteProvider{
		Log:               log,
		RemoteProviderURL: srv.URL,
		ProviderProperties: ProviderProperties{
			ProviderName: "test-remote",
			Capabilities: Capabilities{
				{
					Feature:  PersistSMIResults,
					Endpoint: "/api/smi/results",
				},
			},
		},
	}

	_, err = p.PublishSmiResults("", &SmiResult{})
	if err == nil {
		t.Fatal("expected error when PublishSmiResults has no per-request token, got nil")
	}
	if got := errors.GetCode(err); got != ErrGetTokenCode {
		t.Fatalf("error code = %q, want %q (err=%v)", got, ErrGetTokenCode, err)
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("expected no outbound HTTP request using global opt-token, got %d", got)
	}
}
