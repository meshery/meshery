package utils

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"
)

func TestCheckNamespaceDeletedWithClient(t *testing.T) {
	t.Run("reports done once the namespace is gone from the given cluster", func(t *testing.T) {
		kube := k8sfake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "default"}})

		deleted, err := CheckNamespaceDeletedWithClient(kube, MesheryNamespace)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !deleted {
			t.Fatal("expected the namespace to be reported deleted")
		}
	})

	t.Run("asks only the given client", func(t *testing.T) {
		kube := k8sfake.NewSimpleClientset()
		listed := 0
		kube.PrependReactor("list", "namespaces", func(k8stesting.Action) (bool, runtime.Object, error) {
			listed++
			return false, nil, nil
		})

		if _, err := CheckNamespaceDeletedWithClient(kube, MesheryNamespace); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if listed == 0 {
			t.Fatal("the wait must list namespaces through the client it was given")
		}
	})

	t.Run("returns the list error", func(t *testing.T) {
		kube := k8sfake.NewSimpleClientset()
		kube.PrependReactor("list", "namespaces", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, errors.New("connection refused")
		})

		deleted, err := CheckNamespaceDeletedWithClient(kube, MesheryNamespace)
		if err == nil {
			t.Fatal("expected the list error to be returned")
		}
		if deleted {
			t.Fatal("a failed wait must not report the namespace deleted")
		}
	})
}

func TestPollForNamespaceDeletedWithClientHonorsTimeoutContext(t *testing.T) {
	requestStarted := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestStarted <- struct{}{}
		select {
		case <-r.Context().Done():
		case <-time.After(time.Second):
		}
	}))
	t.Cleanup(server.Close)

	kube, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatalf("create Kubernetes client: %v", err)
	}

	startedAt := time.Now()
	err = pollForNamespaceDeletedWithClient(kube, MesheryNamespace, 50*time.Millisecond)
	if err == nil {
		t.Fatal("expected the polling timeout to be returned")
	}
	if elapsed := time.Since(startedAt); elapsed > 500*time.Millisecond {
		t.Fatalf("namespace poll did not stop at its timeout; elapsed %v", elapsed)
	}

	select {
	case <-requestStarted:
	default:
		t.Fatal("namespace poll did not issue a namespace list request")
	}
}
