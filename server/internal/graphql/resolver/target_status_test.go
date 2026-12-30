package resolver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/models"
	meshkiterrors "github.com/meshery/meshkit/errors"
)

// statusesThatAreNotRequests are the Status values a status mutation cannot
// ask for. Before validation they all meant "uninstall".
func statusesThatAreNotRequests() []model.Status {
	var out []model.Status
	for _, s := range model.AllStatus {
		if s != model.StatusEnabled && s != model.StatusDisabled {
			out = append(out, s)
		}
	}
	return out
}

func TestChangeOperatorStatus_RejectsStatusesThatAreNotRequests(t *testing.T) {
	for _, status := range statusesThatAreNotRequests() {
		t.Run(status.String(), func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				w.WriteHeader(http.StatusNotFound)
			}))
			defer srv.Close()

			kctx := fakeK8sContext("ctx-a", "cluster-a", srv.URL)
			ctx := context.WithValue(context.Background(), models.AllKubeClusterKey, []*models.K8sContext{&kctx})

			r := &Resolver{}
			got, err := r.changeOperatorStatus(ctx, &stubTestProvider{}, status, "ctx-a")
			if code := meshkiterrors.GetCode(err); code != ErrUnsupportedTargetStatusCode {
				t.Fatalf("expected error code %s, got %q (%v)", ErrUnsupportedTargetStatusCode, code, err)
			}
			if got != model.StatusUnknown {
				t.Fatalf("expected StatusUnknown, got %v", got)
			}
			if n := hits.Load(); n != 0 {
				t.Fatalf("expected no request to the cluster, got %d", n)
			}
		})
	}
}

func TestChangeAdapterStatus_RejectsStatusesThatAreNotRequests(t *testing.T) {
	for _, status := range statusesThatAreNotRequests() {
		t.Run(status.String(), func(t *testing.T) {
			r := &Resolver{}
			got, err := r.changeAdapterStatus(context.Background(), &stubTestProvider{}, status, "meshery-istio", "localhost:10000")
			if code := meshkiterrors.GetCode(err); code != ErrUnsupportedTargetStatusCode {
				t.Fatalf("expected error code %s, got %q (%v)", ErrUnsupportedTargetStatusCode, code, err)
			}
			if got != model.StatusUnknown {
				t.Fatalf("expected StatusUnknown, got %v", got)
			}
		})
	}
}

func TestValidateTargetStatus_AcceptsEnabledAndDisabled(t *testing.T) {
	for _, status := range []model.Status{model.StatusEnabled, model.StatusDisabled} {
		if err := validateTargetStatus(status); err != nil {
			t.Fatalf("validateTargetStatus(%s) returned %v", status, err)
		}
	}
}
