package core

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestMergeAllAPIResultsWithContext_Cancellation(t *testing.T) {
	started := make(chan struct{}, 1)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)

	client := newTestKubeClient(t, server.URL)
	index := openAPIIndex(t, "apis/cancel.example.com/v1")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	type result struct {
		results []apiResult
		err     error
	}

	done := make(chan result, 1)

	go func() {
		results, err := mergeAllAPIResultsWithContext(ctx, index, client)
		done <- result{results: results, err: err}
	}()

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("OpenAPI request did not start")
	}

	cancel()

	select {
	case got := <-done:
		if got.err == nil {
			t.Fatal("expected cancellation error, got nil")
		}
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got: %v", got.err)
		}
		if len(got.results) != 0 {
			t.Fatalf("expected no results after cancellation, got %d", len(got.results))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("OpenAPI request did not stop after context cancellation")
	}
}

func TestGetK8sMeshModelComponentsWithContext_CanceledBeforeRequest(t *testing.T) {
	server := newFakeAPIServer(t, map[string]http.HandlerFunc{
		"/version": respond(http.StatusOK, `{"major":"1","minor":"30","gitVersion":"v1.30.0"}`),
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := GetK8sMeshModelComponentsWithContext(ctx, kubeconfigFor(server.URL))
	if err == nil {
		t.Fatal("expected an error for an already-canceled context, got nil")
	}
}
