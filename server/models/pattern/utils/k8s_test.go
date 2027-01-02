package utils

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/meshery/meshkit/logger"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"
)

type recordedK8sCall struct {
	verb        string
	resource    string
	deadline    time.Time
	hasDeadline bool
	errAtCall   error
}

type recordingDynamicClient struct {
	dynamic.Interface
	calls []recordedK8sCall
}

func (r *recordingDynamicClient) Resource(resource schema.GroupVersionResource) dynamic.NamespaceableResourceInterface {
	return &recordingNamespaceableResource{
		NamespaceableResourceInterface: r.Interface.Resource(resource),
		parent:                         r,
		resource:                       resource.Resource,
	}
}

type recordingNamespaceableResource struct {
	dynamic.NamespaceableResourceInterface
	parent   *recordingDynamicClient
	resource string
}

func (r *recordingNamespaceableResource) Namespace(ns string) dynamic.ResourceInterface {
	return &recordingResource{
		ResourceInterface: r.NamespaceableResourceInterface.Namespace(ns),
		parent:            r.parent,
		resource:          r.resource,
	}
}

func (r *recordingNamespaceableResource) Create(ctx context.Context, obj *unstructured.Unstructured, opts metav1.CreateOptions, subresources ...string) (*unstructured.Unstructured, error) {
	r.parent.record("create", r.resource, ctx)
	return r.NamespaceableResourceInterface.Create(ctx, obj, opts, subresources...)
}

func (r *recordingNamespaceableResource) Delete(ctx context.Context, name string, opts metav1.DeleteOptions, subresources ...string) error {
	r.parent.record("delete", r.resource, ctx)
	return r.NamespaceableResourceInterface.Delete(ctx, name, opts, subresources...)
}

func (r *recordingNamespaceableResource) Get(ctx context.Context, name string, opts metav1.GetOptions, subresources ...string) (*unstructured.Unstructured, error) {
	r.parent.record("get", r.resource, ctx)
	return r.NamespaceableResourceInterface.Get(ctx, name, opts, subresources...)
}

func (r *recordingNamespaceableResource) Patch(ctx context.Context, name string, pt types.PatchType, data []byte, opts metav1.PatchOptions, subresources ...string) (*unstructured.Unstructured, error) {
	r.parent.record("patch", r.resource, ctx)
	return r.NamespaceableResourceInterface.Patch(ctx, name, pt, data, opts, subresources...)
}

type recordingResource struct {
	dynamic.ResourceInterface
	parent   *recordingDynamicClient
	resource string
}

func (r *recordingResource) Create(ctx context.Context, obj *unstructured.Unstructured, opts metav1.CreateOptions, subresources ...string) (*unstructured.Unstructured, error) {
	r.parent.record("create", r.resource, ctx)
	return r.ResourceInterface.Create(ctx, obj, opts, subresources...)
}

func (r *recordingResource) Delete(ctx context.Context, name string, opts metav1.DeleteOptions, subresources ...string) error {
	r.parent.record("delete", r.resource, ctx)
	return r.ResourceInterface.Delete(ctx, name, opts, subresources...)
}

func (r *recordingResource) Get(ctx context.Context, name string, opts metav1.GetOptions, subresources ...string) (*unstructured.Unstructured, error) {
	r.parent.record("get", r.resource, ctx)
	return r.ResourceInterface.Get(ctx, name, opts, subresources...)
}

func (r *recordingResource) Patch(ctx context.Context, name string, pt types.PatchType, data []byte, opts metav1.PatchOptions, subresources ...string) (*unstructured.Unstructured, error) {
	r.parent.record("patch", r.resource, ctx)
	return r.ResourceInterface.Patch(ctx, name, pt, data, opts, subresources...)
}

func (r *recordingDynamicClient) record(verb, resource string, ctx context.Context) {
	deadline, hasDeadline := ctx.Deadline()
	r.calls = append(r.calls, recordedK8sCall{
		verb:        verb,
		resource:    resource,
		deadline:    deadline,
		hasDeadline: hasDeadline,
		errAtCall:   ctx.Err(),
	})
}

func newRecordingFakeClient(objects ...runtime.Object) (*fake.FakeDynamicClient, *recordingDynamicClient) {
	scheme := runtime.NewScheme()
	fakeClient := fake.NewSimpleDynamicClient(scheme, objects...)
	fakeClient.PrependReactor("patch", "namespaces", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, &unstructured.Unstructured{}, nil
	})
	return fakeClient, &recordingDynamicClient{Interface: fakeClient}
}

func assertApproxDefaultDeadline(t *testing.T, call recordedK8sCall) {
	t.Helper()
	if !call.hasDeadline {
		t.Fatalf("expected deadline on %s %s, got none", call.verb, call.resource)
	}
	remaining := time.Until(call.deadline)
	if remaining < 25*time.Second || remaining > 31*time.Second {
		t.Fatalf("expected ~30s deadline on %s %s, got remaining %v", call.verb, call.resource, remaining)
	}
}

func TestWithDefaultK8sTimeout(t *testing.T) {
	//nolint:staticcheck // Intentionally testing nil context fallback behavior.
	ctx, cancel := withDefaultK8sTimeout(nil)
	defer cancel()
	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("expected deadline on nil parent context")
	}
	if remaining := time.Until(deadline); remaining < 25*time.Second || remaining > 31*time.Second {
		t.Fatalf("expected ~30s deadline on nil parent, got %v", remaining)
	}

	cancellableParent, cancelParent := context.WithCancel(context.Background())
	childFromCancel, childFromCancelStop := withDefaultK8sTimeout(cancellableParent)
	defer childFromCancelStop()
	if _, ok := childFromCancel.Deadline(); !ok {
		t.Fatal("expected deadline on cancellable parent without deadline")
	}
	cancelParent()
	if !errors.Is(childFromCancel.Err(), context.Canceled) {
		t.Fatalf("expected child context to cancel with parent, got %v", childFromCancel.Err())
	}

	customDeadline := time.Now().Add(5 * time.Second)
	parent, parentCancel := context.WithDeadline(context.Background(), customDeadline)
	defer parentCancel()

	child, childCancel := withDefaultK8sTimeout(parent)
	defer childCancel()
	got, ok := child.Deadline()
	if !ok || !got.Equal(customDeadline) {
		t.Fatalf("expected existing deadline %v, got %v (ok=%v)", customDeadline, got, ok)
	}
}

func TestCreateK8sResourceContextPropagation(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	resource := map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata": map[string]interface{}{
			"name":      "test-cm",
			"namespace": "default",
		},
	}

	t.Run("default 30s timeout", func(t *testing.T) {
		_, client := newRecordingFakeClient()
		if err := CreateK8sResource(context.Background(), client, "", "v1", "configmaps", resource, false, log); err != nil {
			t.Fatalf("CreateK8sResource failed: %v", err)
		}
		if len(client.calls) != 2 {
			t.Fatalf("expected 2 k8s calls (namespace patch + resource create), got %d", len(client.calls))
		}
		for _, call := range client.calls {
			assertApproxDefaultDeadline(t, call)
		}
	})

	t.Run("preserves custom deadline across get and patch", func(t *testing.T) {
		existing := &unstructured.Unstructured{
			Object: map[string]interface{}{
				"apiVersion": "v1",
				"kind":       "ConfigMap",
				"metadata": map[string]interface{}{
					"name":      "test-cm",
					"namespace": "default",
					"labels": map[string]interface{}{
						"controller": "meshery",
					},
				},
			},
		}
		fakeClient, client := newRecordingFakeClient(existing)
		fakeClient.PrependReactor("patch", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
			return true, existing, nil
		})

		customDeadline := time.Now().Add(7 * time.Second)
		ctx, cancel := context.WithDeadline(context.Background(), customDeadline)
		defer cancel()

		if err := CreateK8sResource(ctx, client, "", "v1", "configmaps", resource, false, log); err != nil {
			t.Fatalf("CreateK8sResource update failed: %v", err)
		}
		if len(client.calls) != 4 {
			t.Fatalf("expected 4 k8s calls (patch ns, create, get, patch), got %d", len(client.calls))
		}
		for _, call := range client.calls {
			if !call.hasDeadline || !call.deadline.Equal(customDeadline) {
				t.Fatalf("expected custom deadline %v on %s %s, got %v (ok=%v)", customDeadline, call.verb, call.resource, call.deadline, call.hasDeadline)
			}
		}
	})

	t.Run("preserves custom deadline across force delete and recreate", func(t *testing.T) {
		existing := &unstructured.Unstructured{
			Object: map[string]interface{}{
				"apiVersion": "v1",
				"kind":       "ConfigMap",
				"metadata": map[string]interface{}{
					"name":      "test-cm",
					"namespace": "default",
				},
			},
		}
		fakeClient, client := newRecordingFakeClient(existing)
		createAttempts := 0
		fakeClient.PrependReactor("create", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
			createAttempts++
			if createAttempts == 1 {
				return true, nil, apierrors.NewAlreadyExists(schema.GroupResource{Resource: "configmaps"}, "test-cm")
			}
			return true, existing, nil
		})

		customDeadline := time.Now().Add(9 * time.Second)
		ctx, cancel := context.WithDeadline(context.Background(), customDeadline)
		defer cancel()

		_ = CreateK8sResource(ctx, client, "", "v1", "configmaps", resource, true, log)
		if len(client.calls) != 5 {
			t.Fatalf("expected 5 k8s calls (patch ns, create, get, delete, create), got %d", len(client.calls))
		}
		for _, call := range client.calls {
			if !call.hasDeadline || !call.deadline.Equal(customDeadline) {
				t.Fatalf("expected custom deadline %v on %s %s, got %v (ok=%v)", customDeadline, call.verb, call.resource, call.deadline, call.hasDeadline)
			}
		}
	})

	t.Run("propagates cancelled context", func(t *testing.T) {
		_, client := newRecordingFakeClient()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_ = CreateK8sResource(ctx, client, "", "v1", "configmaps", resource, false, log)
		if len(client.calls) == 0 {
			t.Fatal("expected at least 1 k8s call")
		}
		for _, call := range client.calls {
			if !errors.Is(call.errAtCall, context.Canceled) {
				t.Fatalf("expected context.Canceled on %s %s, got %v", call.verb, call.resource, call.errAtCall)
			}
		}
	})
}

// TestCreateK8sResource_ForceRecreateReturnsSuccess verifies that force recreate
// returns nil (success) instead of falling through to the error handler.
// Regression test for issue #27481.
func TestCreateK8sResource_ForceRecreateReturnsSuccess(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	resource := map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata": map[string]interface{}{
			"name":      "test-cm",
			"namespace": "default",
		},
	}

	// Existing resource without meshery label
	existing := &unstructured.Unstructured{
		Object: map[string]interface{}{
			"apiVersion": "v1",
			"kind":       "ConfigMap",
			"metadata": map[string]interface{}{
				"name":      "test-cm",
				"namespace": "default",
				// No "controller: meshery" label
			},
		},
	}

	fakeClient, _ := newRecordingFakeClient(existing)
	createAttempts := 0
	fakeClient.PrependReactor("create", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
		createAttempts++
		if createAttempts == 1 {
			// First create fails because resource already exists
			return true, nil, apierrors.NewAlreadyExists(schema.GroupResource{Resource: "configmaps"}, "test-cm")
		}
		// Second create (after force delete) succeeds
		return true, existing, nil
	})

	// Call with force=true - should succeed without error
	err = CreateK8sResource(context.Background(), fakeClient, "", "v1", "configmaps", resource, true, log)
	if err != nil {
		t.Fatalf("CreateK8sResource with force=true should return nil after successful recreate, got error: %v", err)
	}

	if createAttempts != 2 {
		t.Fatalf("expected 2 create attempts (initial + recreate), got %d", createAttempts)
	}
}

func TestDeleteK8sResourceContextPropagation(t *testing.T) {
	t.Run("default 30s timeout", func(t *testing.T) {
		_, client := newRecordingFakeClient()
		_ = DeleteK8sResource(context.Background(), client, "", "v1", "configmaps", "default", "test-cm")
		if len(client.calls) != 1 {
			t.Fatalf("expected 1 delete call, got %d", len(client.calls))
		}
		assertApproxDefaultDeadline(t, client.calls[0])
	})

	t.Run("preserves custom deadline and cancellation", func(t *testing.T) {
		_, client := newRecordingFakeClient()
		customDeadline := time.Now().Add(6 * time.Second)
		ctx, cancel := context.WithDeadline(context.Background(), customDeadline)
		cancel()

		_ = DeleteK8sResource(ctx, client, "", "v1", "configmaps", "default", "test-cm")
		if len(client.calls) != 1 {
			t.Fatalf("expected 1 delete call, got %d", len(client.calls))
		}
		call := client.calls[0]
		if !call.hasDeadline || !call.deadline.Equal(customDeadline) {
			t.Fatalf("expected custom deadline %v, got %v (ok=%v)", customDeadline, call.deadline, call.hasDeadline)
		}
		if !errors.Is(call.errAtCall, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", call.errAtCall)
		}
	})
}

func TestCreateNamespaceContextPropagation(t *testing.T) {
	t.Run("default 30s timeout", func(t *testing.T) {
		_, client := newRecordingFakeClient()
		if err := CreateNamespace(context.Background(), client, "test-ns"); err != nil {
			t.Fatalf("CreateNamespace failed: %v", err)
		}
		if len(client.calls) != 1 {
			t.Fatalf("expected 1 patch call, got %d", len(client.calls))
		}
		assertApproxDefaultDeadline(t, client.calls[0])
	})

	t.Run("preserves custom deadline and cancellation", func(t *testing.T) {
		_, client := newRecordingFakeClient()
		customDeadline := time.Now().Add(8 * time.Second)
		ctx, cancel := context.WithDeadline(context.Background(), customDeadline)
		cancel()

		if err := CreateNamespace(ctx, client, "test-ns"); err != nil {
			t.Fatalf("CreateNamespace failed: %v", err)
		}
		if len(client.calls) != 1 {
			t.Fatalf("expected 1 patch call, got %d", len(client.calls))
		}
		call := client.calls[0]
		if !call.hasDeadline || !call.deadline.Equal(customDeadline) {
			t.Fatalf("expected custom deadline %v, got %v (ok=%v)", customDeadline, call.deadline, call.hasDeadline)
		}
		if !errors.Is(call.errAtCall, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", call.errAtCall)
		}
	})
}
