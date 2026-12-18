package kubernetes

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/meshery/meshery/server/console"
	"github.com/meshery/meshkit/errors"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8sclient "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"
)

func pod(name, namespace string, phase corev1.PodPhase, containers ...string) *corev1.Pod {
	spec := corev1.PodSpec{}
	for _, c := range containers {
		spec.Containers = append(spec.Containers, corev1.Container{Name: c})
	}
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec:       spec,
		Status:     corev1.PodStatus{Phase: phase},
	}
}

func TestCapabilitiesRunningPod(t *testing.T) {
	d := &driver{clientset: fake.NewSimpleClientset(pod("web", "default", corev1.PodRunning, "app", "sidecar"))}

	caps, err := d.Capabilities(context.Background(), console.TargetRef{
		Resource: "pod", Namespace: "default", Name: "web",
	})
	if err != nil {
		t.Fatalf("Capabilities: %v", err)
	}
	if !caps.Terminal {
		t.Error("Terminal = false for a running pod, want true")
	}
	if !caps.Logs {
		t.Error("Logs = false, want true")
	}
	if caps.DefaultContainer != "app" {
		t.Errorf("DefaultContainer = %q, want the first container %q", caps.DefaultContainer, "app")
	}
	if len(caps.Containers) != 2 {
		t.Errorf("Containers = %v, want both containers", caps.Containers)
	}
}

// TestCapabilitiesNonRunningPod: logs remain available (a crashed pod's logs are
// exactly what a user comes for) but there is no process to exec into.
func TestCapabilitiesNonRunningPod(t *testing.T) {
	for _, phase := range []corev1.PodPhase{corev1.PodPending, corev1.PodFailed, corev1.PodSucceeded} {
		t.Run(string(phase), func(t *testing.T) {
			d := &driver{clientset: fake.NewSimpleClientset(pod("web", "default", phase, "app"))}

			caps, err := d.Capabilities(context.Background(), console.TargetRef{
				Resource: "pod", Namespace: "default", Name: "web",
			})
			if err != nil {
				t.Fatalf("Capabilities: %v", err)
			}
			if caps.Terminal {
				t.Errorf("Terminal = true for a %s pod, want false", phase)
			}
			if !caps.Logs {
				t.Errorf("Logs = false for a %s pod, want true", phase)
			}
			if caps.Reason == "" {
				t.Error("Reason is empty; an unsupported kind must explain itself")
			}
		})
	}
}

func TestCapabilitiesIncludesInitAndEphemeralContainers(t *testing.T) {
	p := pod("web", "default", corev1.PodRunning, "app")
	p.Spec.InitContainers = []corev1.Container{{Name: "init-db"}}
	p.Spec.EphemeralContainers = []corev1.EphemeralContainer{{
		EphemeralContainerCommon: corev1.EphemeralContainerCommon{Name: "debugger"},
	}}
	d := &driver{clientset: fake.NewSimpleClientset(p)}

	caps, err := d.Capabilities(context.Background(), console.TargetRef{
		Resource: "pod", Namespace: "default", Name: "web",
	})
	if err != nil {
		t.Fatalf("Capabilities: %v", err)
	}

	want := map[string]bool{"app": true, "init-db": true, "debugger": true}
	if len(caps.Containers) != len(want) {
		t.Fatalf("Containers = %v, want %v", caps.Containers, want)
	}
	for _, name := range caps.Containers {
		if !want[name] {
			t.Errorf("unexpected container %q", name)
		}
	}
}

func TestCapabilitiesHonoursDefaultContainerAnnotation(t *testing.T) {
	p := pod("web", "default", corev1.PodRunning, "app", "sidecar")
	p.Annotations = map[string]string{defaultContainerAnnotation: "sidecar"}
	d := &driver{clientset: fake.NewSimpleClientset(p)}

	caps, err := d.Capabilities(context.Background(), console.TargetRef{
		Resource: "pod", Namespace: "default", Name: "web",
	})
	if err != nil {
		t.Fatalf("Capabilities: %v", err)
	}
	if caps.DefaultContainer != "sidecar" {
		t.Errorf("DefaultContainer = %q, want the annotated %q", caps.DefaultContainer, "sidecar")
	}
}

// A stale annotation naming a container that no longer exists must not select
// a container the pod does not have.
func TestCapabilitiesIgnoresStaleDefaultContainerAnnotation(t *testing.T) {
	p := pod("web", "default", corev1.PodRunning, "app")
	p.Annotations = map[string]string{defaultContainerAnnotation: "removed"}
	d := &driver{clientset: fake.NewSimpleClientset(p)}

	caps, err := d.Capabilities(context.Background(), console.TargetRef{
		Resource: "pod", Namespace: "default", Name: "web",
	})
	if err != nil {
		t.Fatalf("Capabilities: %v", err)
	}
	if caps.DefaultContainer != "app" {
		t.Errorf("DefaultContainer = %q, want a fallback to %q", caps.DefaultContainer, "app")
	}
}

func TestCapabilitiesNonPodResource(t *testing.T) {
	d := &driver{clientset: fake.NewSimpleClientset()}

	caps, err := d.Capabilities(context.Background(), console.TargetRef{
		Resource: "configmap", Namespace: "default", Name: "settings",
	})
	if err != nil {
		t.Fatalf("Capabilities on a non-pod resource returned an error: %v", err)
	}
	if caps.Terminal || caps.Logs {
		t.Errorf("caps = %+v, want no supported console kinds", caps)
	}
	if caps.Reason == "" {
		t.Error("Reason is empty; the UI needs something to show")
	}
}

func TestCapabilitiesMissingPod(t *testing.T) {
	d := &driver{clientset: fake.NewSimpleClientset()}

	_, err := d.Capabilities(context.Background(), console.TargetRef{
		Resource: "pod", Namespace: "default", Name: "ghost",
	})
	if err == nil {
		t.Fatal("Capabilities for a missing pod succeeded")
	}
	if code := errors.GetCode(err); code != console.ErrTargetNotFoundCode {
		t.Errorf("error code = %q, want %q", code, console.ErrTargetNotFoundCode)
	}
}

func TestCapabilitiesRequiresNamespaceAndName(t *testing.T) {
	d := &driver{clientset: fake.NewSimpleClientset()}

	for _, target := range []console.TargetRef{
		{Resource: "pod", Name: "web"},
		{Resource: "pod", Namespace: "default"},
	} {
		_, err := d.Capabilities(context.Background(), target)
		if err == nil {
			t.Fatalf("Capabilities(%+v) succeeded, want an invalid-target error", target)
		}
		if code := errors.GetCode(err); code != console.ErrInvalidTargetCode {
			t.Errorf("error code = %q, want %q", code, console.ErrInvalidTargetCode)
		}
	}
}

func TestResolveContainer(t *testing.T) {
	caps := console.Capabilities{Containers: []string{"app", "sidecar"}, DefaultContainer: "app"}

	t.Run("defaults when unspecified", func(t *testing.T) {
		got, err := resolveContainer(console.TargetRef{}, caps)
		if err != nil || got != "app" {
			t.Errorf("resolveContainer = (%q, %v), want (\"app\", nil)", got, err)
		}
	})

	t.Run("honours an explicit container", func(t *testing.T) {
		got, err := resolveContainer(console.TargetRef{Container: "sidecar"}, caps)
		if err != nil || got != "sidecar" {
			t.Errorf("resolveContainer = (%q, %v), want (\"sidecar\", nil)", got, err)
		}
	})

	t.Run("rejects an unknown container", func(t *testing.T) {
		_, err := resolveContainer(console.TargetRef{Container: "nope"}, caps)
		if err == nil {
			t.Fatal("resolveContainer accepted a container the pod does not have")
		}
		if code := errors.GetCode(err); code != console.ErrInvalidTargetCode {
			t.Errorf("error code = %q, want %q", code, console.ErrInvalidTargetCode)
		}
	})

	t.Run("rejects a pod with no containers", func(t *testing.T) {
		_, err := resolveContainer(console.TargetRef{}, console.Capabilities{})
		if err == nil {
			t.Fatal("resolveContainer succeeded against a pod with no containers")
		}
	})
}

// labelledPod is a pod stamped with the labels an owner workload selects on.
func labelledPod(name, namespace string, phase corev1.PodPhase, labels map[string]string, containers ...string) *corev1.Pod {
	p := pod(name, namespace, phase, containers...)
	p.Labels = labels
	return p
}

func deployment(name, namespace string, selector map[string]string) *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec:       appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: selector}},
	}
}

// A console named after an owner workload must resolve to one of the pods that
// workload runs. Before this, a workload's name was passed straight to
// `pods/<name>`, so every deployment row failed with "pods not found".
func TestCapabilitiesResolvesOwnerWorkloads(t *testing.T) {
	selector := map[string]string{"app": "meshsync"}
	running := labelledPod("meshery-meshsync-7d9f", "meshery", corev1.PodRunning, selector, "meshsync")

	t.Run("deployment", func(t *testing.T) {
		d := &driver{clientset: fake.NewSimpleClientset(
			deployment("meshery-meshsync", "meshery", selector),
			running,
			// A pod from an unrelated workload in the same namespace must not be
			// picked up by the selector list.
			labelledPod("unrelated-abc", "meshery", corev1.PodRunning, map[string]string{"app": "other"}, "other"),
		)}

		caps, err := d.Capabilities(context.Background(), console.TargetRef{
			Resource: "Deployment", Namespace: "meshery", Name: "meshery-meshsync",
		})
		if err != nil {
			t.Fatalf("Capabilities for a deployment: %v", err)
		}
		if !caps.Terminal || !caps.Logs {
			t.Errorf("caps = %+v, want a running pod's console kinds", caps)
		}
		if len(caps.Containers) != 1 || caps.Containers[0] != "meshsync" {
			t.Errorf("Containers = %v, want the resolved pod's containers", caps.Containers)
		}
	})

	t.Run("statefulset", func(t *testing.T) {
		d := &driver{clientset: fake.NewSimpleClientset(
			&appsv1.StatefulSet{
				ObjectMeta: metav1.ObjectMeta{Name: "db", Namespace: "default"},
				Spec:       appsv1.StatefulSetSpec{Selector: &metav1.LabelSelector{MatchLabels: selector}},
			},
			labelledPod("db-0", "default", corev1.PodRunning, selector, "postgres"),
		)}

		caps, err := d.Capabilities(context.Background(), console.TargetRef{
			Resource: "statefulset", Namespace: "default", Name: "db",
		})
		if err != nil {
			t.Fatalf("Capabilities for a statefulset: %v", err)
		}
		if caps.DefaultContainer != "postgres" {
			t.Errorf("DefaultContainer = %q, want %q", caps.DefaultContainer, "postgres")
		}
	})

	t.Run("job", func(t *testing.T) {
		d := &driver{clientset: fake.NewSimpleClientset(
			&batchv1.Job{
				ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "default"},
				Spec:       batchv1.JobSpec{Selector: &metav1.LabelSelector{MatchLabels: selector}},
			},
			labelledPod("migration-x1", "default", corev1.PodFailed, selector, "migrate"),
		)}

		caps, err := d.Capabilities(context.Background(), console.TargetRef{
			Resource: "Job", Namespace: "default", Name: "migration",
		})
		if err != nil {
			t.Fatalf("Capabilities for a job: %v", err)
		}
		// A finished job has no process to exec into, but its logs are exactly
		// why a user opens the console.
		if caps.Terminal {
			t.Error("Terminal = true for a failed pod, want false")
		}
		if !caps.Logs {
			t.Error("Logs = false for a failed pod, want true")
		}
	})
}

// A workload that exists but runs no pods is an unsupported console with a
// reason, not a 404: the target the user clicked does exist.
func TestCapabilitiesWorkloadWithNoPods(t *testing.T) {
	d := &driver{clientset: fake.NewSimpleClientset(
		deployment("meshery-meshsync", "meshery", map[string]string{"app": "meshsync"}),
	)}

	caps, err := d.Capabilities(context.Background(), console.TargetRef{
		Resource: "deployment", Namespace: "meshery", Name: "meshery-meshsync",
	})
	if err != nil {
		t.Fatalf("Capabilities for a deployment with no pods: %v", err)
	}
	if caps.Terminal || caps.Logs {
		t.Errorf("caps = %+v, want no supported console kinds", caps)
	}
	if caps.Reason == "" {
		t.Error("Reason is empty; the UI needs something to show")
	}
}

// A deployment that was deleted since the UI listed it is a missing target, not
// an unsupported one.
func TestCapabilitiesMissingWorkload(t *testing.T) {
	d := &driver{clientset: fake.NewSimpleClientset()}

	_, err := d.Capabilities(context.Background(), console.TargetRef{
		Resource: "deployment", Namespace: "meshery", Name: "ghost",
	})
	if err == nil {
		t.Fatal("Capabilities for a missing deployment succeeded")
	}
	if code := errors.GetCode(err); code != console.ErrTargetNotFoundCode {
		t.Errorf("error code = %q, want %q", code, console.ErrTargetNotFoundCode)
	}
}

// A refused credential is a permissions problem the user fixes with RBAC, not a
// reachability one, so it gets its own code rather than the generic failure.
func TestCapabilitiesForbidden(t *testing.T) {
	for name, apiErr := range map[string]error{
		"forbidden":    apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "web", nil),
		"unauthorized": apierrors.NewUnauthorized("token expired"),
	} {
		t.Run(name, func(t *testing.T) {
			clientset := fake.NewSimpleClientset()
			clientset.PrependReactor("get", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
				return true, nil, apiErr
			})
			d := &driver{clientset: clientset}

			_, err := d.Capabilities(context.Background(), console.TargetRef{
				Resource: "pod", Namespace: "default", Name: "web",
			})
			if code := errors.GetCode(err); code != console.ErrConsoleForbiddenCode {
				t.Errorf("error code = %q, want %q", code, console.ErrConsoleForbiddenCode)
			}
		})
	}
}

// Any other API failure while inspecting the target is reported as such, not
// as a failure to open a console of some kind.
func TestCapabilitiesAPIFailure(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	clientset.PrependReactor("get", "deployments", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewServiceUnavailable("apiserver is restarting")
	})
	d := &driver{clientset: clientset}

	_, err := d.Capabilities(context.Background(), console.TargetRef{
		Resource: "deployment", Namespace: "default", Name: "web",
	})
	if code := errors.GetCode(err); code != console.ErrResolveTargetCode {
		t.Errorf("error code = %q, want %q", code, console.ErrResolveTargetCode)
	}
}

// A workload with no selector names no pods. Listing every pod in the namespace
// would attach the console to somebody else's workload, so the console is
// refused instead.
func TestWorkloadWithoutSelectorNamesNoPods(t *testing.T) {
	d := &driver{clientset: fake.NewSimpleClientset(
		deployment("bare", "default", nil),
		labelledPod("someone-else", "default", corev1.PodRunning, map[string]string{"app": "other"}, "app"),
	)}

	caps, err := d.Capabilities(context.Background(), console.TargetRef{
		Resource: "deployment", Namespace: "default", Name: "bare",
	})
	if err != nil {
		t.Fatalf("Capabilities: %v", err)
	}
	if caps.Logs || caps.Terminal {
		t.Errorf("caps = %+v, want a deployment with no pods to admit nothing", caps)
	}
	if len(caps.Containers) != 0 {
		t.Errorf("Containers = %v, want none", caps.Containers)
	}
}

func TestSelectPod(t *testing.T) {
	labels := map[string]string{"app": "app"}
	at := func(offset time.Duration) metav1.Time {
		return metav1.NewTime(time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC).Add(offset))
	}

	pods := []corev1.Pod{
		*labelledPod("old-running", "default", corev1.PodRunning, labels, "app"),
		*labelledPod("new-pending", "default", corev1.PodPending, labels, "app"),
	}
	pods[0].CreationTimestamp = at(0)
	pods[1].CreationTimestamp = at(time.Hour)

	if got := selectPod(pods); got.Name != "old-running" {
		t.Errorf("selectPod = %q, want the only running pod", got.Name)
	}

	pods[1].Status.Phase = corev1.PodRunning
	if got := selectPod(pods); got.Name != "new-pending" {
		t.Errorf("selectPod = %q, want the most recently created running pod", got.Name)
	}

	// Equal creation times must resolve reproducibly, not by the order the API
	// server happened to return the pods in.
	pods[1].CreationTimestamp = at(0)
	pods[1].Name = "aaa-running"
	if got := selectPod(pods); got.Name != "aaa-running" {
		t.Errorf("selectPod = %q, want the name tie-break to decide", got.Name)
	}
}

func TestSelectPodPrefersNonTerminatingReplica(t *testing.T) {
	labels := map[string]string{"app": "api"}
	at := func(offset time.Duration) metav1.Time {
		return metav1.NewTime(time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC).Add(offset))
	}
	deletingAt := at(2 * time.Hour)
	zeroTime := metav1.Time{}

	t.Run("prefers older live running pod over newer terminating running pod", func(t *testing.T) {
		live := *labelledPod("api-live", "default", corev1.PodRunning, labels, "api")
		live.CreationTimestamp = at(0)

		terminating := *labelledPod("api-terminating", "default", corev1.PodRunning, labels, "api")
		terminating.CreationTimestamp = at(time.Hour)
		terminating.DeletionTimestamp = &deletingAt

		for name, order := range map[string][]corev1.Pod{
			"live first":        {live, terminating},
			"terminating first": {terminating, live},
		} {
			t.Run(name, func(t *testing.T) {
				if got := selectPod(order); got.Name != "api-live" {
					t.Errorf("selectPod = %q, want %q", got.Name, "api-live")
				}
			})
		}
	})

	t.Run("treats zero DeletionTimestamp as non-terminating", func(t *testing.T) {
		older := *labelledPod("api-older", "default", corev1.PodRunning, labels, "api")
		older.CreationTimestamp = at(0)

		newer := *labelledPod("api-newer", "default", corev1.PodRunning, labels, "api")
		newer.CreationTimestamp = at(time.Hour)
		newer.DeletionTimestamp = &zeroTime

		if got := selectPod([]corev1.Pod{older, newer}); got.Name != "api-newer" {
			t.Errorf("selectPod = %q, want %q", got.Name, "api-newer")
		}
	})

	t.Run("breaks ties by creation time when all running pods are terminating", func(t *testing.T) {
		older := *labelledPod("api-old-term", "default", corev1.PodRunning, labels, "api")
		older.CreationTimestamp = at(0)
		older.DeletionTimestamp = &deletingAt

		newer := *labelledPod("api-new-term", "default", corev1.PodRunning, labels, "api")
		newer.CreationTimestamp = at(time.Hour)
		newer.DeletionTimestamp = &deletingAt

		if got := selectPod([]corev1.Pod{older, newer}); got.Name != "api-new-term" {
			t.Errorf("selectPod = %q, want %q", got.Name, "api-new-term")
		}
	})

	t.Run("still prefers terminating running pod over pending pod", func(t *testing.T) {
		terminatingRunning := *labelledPod("api-term-running", "default", corev1.PodRunning, labels, "api")
		terminatingRunning.CreationTimestamp = at(0)
		terminatingRunning.DeletionTimestamp = &deletingAt

		livePending := *labelledPod("api-live-pending", "default", corev1.PodPending, labels, "api")
		livePending.CreationTimestamp = at(time.Hour)

		if got := selectPod([]corev1.Pod{livePending, terminatingRunning}); got.Name != "api-term-running" {
			t.Errorf("selectPod = %q, want %q", got.Name, "api-term-running")
		}
	})

	t.Run("prefers non-terminating pod when no pods are running", func(t *testing.T) {
		livePending := *labelledPod("api-live-pending", "default", corev1.PodPending, labels, "api")
		livePending.CreationTimestamp = at(0)

		terminatingPending := *labelledPod("api-term-pending", "default", corev1.PodPending, labels, "api")
		terminatingPending.CreationTimestamp = at(time.Hour)
		terminatingPending.DeletionTimestamp = &deletingAt

		if got := selectPod([]corev1.Pod{terminatingPending, livePending}); got.Name != "api-live-pending" {
			t.Errorf("selectPod = %q, want %q", got.Name, "api-live-pending")
		}
	})
}

func TestCapabilitiesPrefersLiveRunningReplica(t *testing.T) {
	const ns = "default"
	labels := map[string]string{"app": "api"}
	now := time.Now()

	live := labelledPod("api-serving", ns, corev1.PodRunning, labels, "live-container")
	live.CreationTimestamp = metav1.NewTime(now.Add(-time.Hour))

	exiting := labelledPod("api-scaling-down", ns, corev1.PodRunning, labels, "draining-container")
	exiting.CreationTimestamp = metav1.NewTime(now.Add(-time.Minute))
	deletion := metav1.NewTime(now.Add(30 * time.Second))
	exiting.DeletionTimestamp = &deletion

	d := &driver{clientset: fake.NewSimpleClientset(
		deployment("api", ns, labels),
		live,
		exiting,
	)}

	caps, err := d.Capabilities(context.Background(), console.TargetRef{
		Resource: ResourceDeployment, Namespace: ns, Name: "api",
	})
	if err != nil {
		t.Fatalf("Capabilities: %v", err)
	}
	if !caps.Terminal || !caps.Logs {
		t.Errorf("caps = %+v, want terminal and logs enabled", caps)
	}
	if caps.DefaultContainer != "live-container" {
		t.Errorf("DefaultContainer = %q, want %q from live replica", caps.DefaultContainer, "live-container")
	}
}

// Regression test for meshery#25869: a workload log console must request logs
// from a live running replica rather than a newer replica marked for deletion,
// while targeting the terminating pod directly by name continues to reach it.
func TestStreamLogsPrefersLiveRunningReplica(t *testing.T) {
	const ns = "default"
	labels := map[string]string{"app": "api"}
	now := time.Now()

	workload := deployment("api", ns, labels)
	live := labelledPod("api-serving", ns, corev1.PodRunning, labels, "app")
	live.CreationTimestamp = metav1.NewTime(now.Add(-time.Hour))

	exiting := labelledPod("api-scaling-down", ns, corev1.PodRunning, labels, "app")
	exiting.CreationTimestamp = metav1.NewTime(now.Add(-time.Minute))
	deletion := metav1.NewTime(now.Add(30 * time.Second))
	exiting.DeletionTimestamp = &deletion

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/apis/apps/v1/namespaces/default/deployments/api":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(workload)
		case "/api/v1/namespaces/default/pods":
			if got := r.URL.Query().Get("labelSelector"); got != "app=api" {
				t.Errorf("pod selector = %q, want app=api", got)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(corev1.PodList{Items: []corev1.Pod{*live, *exiting}})
		case "/api/v1/namespaces/default/pods/api-scaling-down":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(exiting)
		case "/api/v1/namespaces/default/pods/api-serving/log", "/api/v1/namespaces/default/pods/api-scaling-down/log":
			_, _ = io.WriteString(w, r.URL.Path)
		default:
			t.Errorf("unexpected Kubernetes request %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer api.Close()

	client, err := k8sclient.NewForConfig(&rest.Config{Host: api.URL})
	if err != nil {
		t.Fatal(err)
	}
	d := &driver{clientset: client}

	t.Run("deployment attaches to live replica", func(t *testing.T) {
		stream, err := d.StreamLogs(context.Background(), console.TargetRef{
			Resource: ResourceDeployment, Namespace: ns, Name: "api",
		}, console.LogOptions{})
		if err != nil {
			t.Fatalf("StreamLogs: %v", err)
		}
		defer func() {
			if err := stream.Close(); err != nil {
				t.Errorf("stream.Close: %v", err)
			}
		}()

		body, err := io.ReadAll(stream)
		if err != nil {
			t.Fatalf("reading log stream: %v", err)
		}
		if want := "/api/v1/namespaces/default/pods/api-serving/log"; string(body) != want {
			t.Errorf("log request path = %q, want %q", string(body), want)
		}
	})

	t.Run("direct pod target still reaches terminating pod", func(t *testing.T) {
		stream, err := d.StreamLogs(context.Background(), console.TargetRef{
			Resource: ResourcePod, Namespace: ns, Name: "api-scaling-down",
		}, console.LogOptions{})
		if err != nil {
			t.Fatalf("StreamLogs direct pod: %v", err)
		}
		defer func() {
			if err := stream.Close(); err != nil {
				t.Errorf("stream.Close: %v", err)
			}
		}()

		body, err := io.ReadAll(stream)
		if err != nil {
			t.Fatalf("reading log stream: %v", err)
		}
		if want := "/api/v1/namespaces/default/pods/api-scaling-down/log"; string(body) != want {
			t.Errorf("log request path = %q, want %q", string(body), want)
		}
	})
}

func TestPodForResolvesWorkloadToPod(t *testing.T) {
	selector := map[string]string{"app": "meshsync"}
	d := &driver{clientset: fake.NewSimpleClientset(
		deployment("meshery-meshsync", "meshery", selector),
		labelledPod("meshery-meshsync-7d9f", "meshery", corev1.PodRunning, selector, "meshsync"),
	)}

	pod, err := d.podFor(context.Background(), "deployment", console.TargetRef{
		Resource: "Deployment", Namespace: "meshery", Name: "meshery-meshsync",
	})
	if err != nil {
		t.Fatalf("podFor: %v", err)
	}
	if pod == nil || pod.Name != "meshery-meshsync-7d9f" {
		t.Errorf("podFor = %v, want the pod the deployment selects", pod)
	}
}

// A workload with no pods must be refused rather than silently tailing the logs
// of an unrelated pod in the same namespace.
func TestStreamLogsRefusesWorkloadWithNoPods(t *testing.T) {
	d := &driver{clientset: fake.NewSimpleClientset(
		deployment("meshery-meshsync", "meshery", map[string]string{"app": "meshsync"}),
		labelledPod("someone-else", "meshery", corev1.PodRunning, map[string]string{"app": "other"}, "other"),
	)}

	_, err := d.StreamLogs(context.Background(), console.TargetRef{
		Resource: "deployment", Namespace: "meshery", Name: "meshery-meshsync",
	}, console.LogOptions{})
	if err == nil {
		t.Fatal("StreamLogs opened a console against a deployment with no pods")
	}
	if code := errors.GetCode(err); code != console.ErrUnsupportedConsoleCode {
		t.Errorf("error code = %q, want %q", code, console.ErrUnsupportedConsoleCode)
	}
}

// The driver registers itself on import, which is what lets the HTTP layer stay
// free of Kubernetes.
func TestDriverRegistersItself(t *testing.T) {
	for _, kind := range console.Default.Kinds() {
		if kind == ConnectionKind {
			return
		}
	}
	t.Errorf("Default registry kinds = %v, want it to include %q", console.Default.Kinds(), ConnectionKind)
}

// The default shell must actually fall back: `exec bash || exec sh` does not,
// because a failed exec terminates the shell. The script runs under a real
// /bin/sh with its shell paths pointed at stand-ins that report which one ran.
func TestDefaultShellCommandFallsBack(t *testing.T) {
	if _, err := os.Stat(defaultShellCommand[0]); err != nil {
		t.Skipf("%s unavailable: %v", defaultShellCommand[0], err)
	}
	cases := []struct {
		name     string
		withBash bool
		want     string
	}{
		{name: "bash present", withBash: true, want: "bash xterm-256color"},
		{name: "bash absent", withBash: false, want: "sh xterm-256color"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			bash := filepath.Join(dir, "bash")
			sh := filepath.Join(dir, "sh")
			stub := func(path, name string) {
				body := "#!/bin/sh\necho " + name + " \"$TERM\"\n"
				if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			stub(sh, "sh")
			if tc.withBash {
				stub(bash, "bash")
			}
			script := strings.NewReplacer("/bin/bash", bash, "/bin/sh", sh).Replace(defaultShellCommand[2])
			args := append(append([]string{}, defaultShellCommand[1:len(defaultShellCommand)-1]...), script)
			cmd := exec.Command(defaultShellCommand[0], args...)
			cmd.Env = []string{"PATH=/usr/bin:/bin"}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("running default shell command: %v, output %q", err, out)
			}
			if got := strings.TrimSpace(string(out)); got != tc.want {
				t.Errorf("output = %q, want %q", got, tc.want)
			}
		})
	}
}

// A minimal image has no shell. The runtime's error, relayed verbatim by the
// API server, must be told apart from a cluster or credential failure so the
// user is pointed at the logs console rather than at RBAC.
func TestIsCommandNotFound(t *testing.T) {
	cases := map[string]struct {
		msg  string
		want bool
	}{
		// Verbatim from `kubectl exec` against a distroless container on
		// containerd with runc.
		"runc missing shell":     {`Internal error occurred: error executing command in container: failed to exec in container: failed to start exec "65ca": OCI runtime exec failed: exec failed: unable to start container process: exec: "/bin/sh": stat /bin/sh: no such file or directory: unknown`, true},
		"path lookup":            {`OCI runtime exec failed: exec failed: container_linux.go:380: starting container process caused: exec: "bash": executable file not found in $PATH: unknown`, true},
		"transport failure":      {`error dialing backend: dial tcp 10.0.0.1:10250: connect: connection refused`, false},
		"unrelated missing file": {`open /var/run/secrets/token: no such file or directory`, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := isCommandNotFound(stderrors.New(tc.msg)); got != tc.want {
				t.Errorf("isCommandNotFound(%q) = %v, want %v", tc.msg, got, tc.want)
			}
		})
	}
}
