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
	p := pod("web", "default", corev1.PodRunning, "app", "sidecar")
	p.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "app", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}
	d := &driver{clientset: fake.NewSimpleClientset(p)}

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

func TestCapabilitiesRunningPodWithoutContainerStatuses(t *testing.T) {
	d := &driver{clientset: fake.NewSimpleClientset(pod("web", "default", corev1.PodRunning, "app"))}

	caps, err := d.Capabilities(context.Background(), console.TargetRef{
		Resource: "pod", Namespace: "default", Name: "web",
	})
	if err != nil {
		t.Fatalf("Capabilities: %v", err)
	}
	if caps.Terminal {
		t.Error("Terminal = true without a running container status, want false")
	}
	if !caps.Logs || len(caps.Containers) != 1 {
		t.Errorf("Logs=%v Containers=%v, want logs available and app preserved", caps.Logs, caps.Containers)
	}
}

func TestCapabilitiesPendingPodWithRunningInitContainer(t *testing.T) {
	p := pod("web", "default", corev1.PodPending, "app")
	p.Spec.InitContainers = []corev1.Container{{Name: "setup"}}
	p.Status.InitContainerStatuses = []corev1.ContainerStatus{{
		Name: "setup", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
	}}
	d := &driver{clientset: fake.NewSimpleClientset(p)}

	caps, err := d.Capabilities(context.Background(), console.TargetRef{
		Resource: "pod", Namespace: "default", Name: "web",
	})
	if err != nil {
		t.Fatalf("Capabilities: %v", err)
	}
	if !caps.Terminal || caps.DefaultContainer != "setup" {
		t.Errorf("Terminal=%v DefaultContainer=%q, want true and running init container setup", caps.Terminal, caps.DefaultContainer)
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
		got, err := resolveContainer(console.TargetRef{}, caps, corev1.PodRunning)
		if err != nil || got != "app" {
			t.Errorf("resolveContainer = (%q, %v), want (\"app\", nil)", got, err)
		}
	})

	t.Run("honours an explicit container", func(t *testing.T) {
		got, err := resolveContainer(console.TargetRef{Container: "sidecar"}, caps, corev1.PodRunning)
		if err != nil || got != "sidecar" {
			t.Errorf("resolveContainer = (%q, %v), want (\"sidecar\", nil)", got, err)
		}
	})

	t.Run("rejects an unknown container", func(t *testing.T) {
		_, err := resolveContainer(console.TargetRef{Container: "nope"}, caps, corev1.PodRunning)
		if err == nil {
			t.Fatal("resolveContainer accepted a container the pod does not have")
		}
		if code := errors.GetCode(err); code != console.ErrInvalidTargetCode {
			t.Errorf("error code = %q, want %q", code, console.ErrInvalidTargetCode)
		}
	})

	t.Run("rejects a pod with no containers", func(t *testing.T) {
		_, err := resolveContainer(console.TargetRef{}, console.Capabilities{}, corev1.PodRunning)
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
	running.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "meshsync", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}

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

func TestCapabilitiesSelectsWorkloadPodWithRunningContainer(t *testing.T) {
	selector := map[string]string{"app": "web"}
	newRunningPhase := labelledPod("new-running-phase", "default", corev1.PodRunning, selector, "app")
	newRunningPhase.CreationTimestamp = metav1.NewTime(time.Date(2024, 1, 1, 1, 0, 0, 0, time.UTC))
	pendingInit := labelledPod("pending-init", "default", corev1.PodPending, selector, "app")
	pendingInit.Spec.InitContainers = []corev1.Container{{Name: "setup"}}
	pendingInit.CreationTimestamp = metav1.NewTime(time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC))
	pendingInit.Status.InitContainerStatuses = []corev1.ContainerStatus{{
		Name: "setup", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
	}}
	d := &driver{clientset: fake.NewSimpleClientset(
		deployment("web", "default", selector), newRunningPhase, pendingInit,
	)}

	caps, err := d.Capabilities(context.Background(), console.TargetRef{
		Resource: "deployment", Namespace: "default", Name: "web",
	})
	if err != nil {
		t.Fatalf("Capabilities: %v", err)
	}
	if !caps.Terminal || caps.DefaultContainer != "setup" {
		t.Errorf("Terminal=%v DefaultContainer=%q, want true and running init container setup", caps.Terminal, caps.DefaultContainer)
	}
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
	pods[0].Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "app", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}
	pods[0].CreationTimestamp = at(0)
	pods[1].CreationTimestamp = at(time.Hour)

	if got := selectPod(pods); got.Name != "old-running" {
		t.Errorf("selectPod = %q, want the only running pod", got.Name)
	}

	pods[1].Status.Phase = corev1.PodRunning
	pods[1].Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "app", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}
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

func TestSelectPodPrefersRunningContainerAcrossPodPhases(t *testing.T) {
	labels := map[string]string{"app": "app"}
	newRunningPhase := labelledPod("new-running-phase", "default", corev1.PodRunning, labels, "app")
	newRunningPhase.CreationTimestamp = metav1.NewTime(time.Date(2024, 1, 1, 1, 0, 0, 0, time.UTC))
	pendingWithRunningInit := labelledPod("pending-init", "default", corev1.PodPending, labels, "app")
	pendingWithRunningInit.Spec.InitContainers = []corev1.Container{{Name: "setup"}}
	pendingWithRunningInit.CreationTimestamp = metav1.NewTime(time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC))
	pendingWithRunningInit.Status.InitContainerStatuses = []corev1.ContainerStatus{{
		Name: "setup", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
	}}

	if got := selectPod([]corev1.Pod{*newRunningPhase, *pendingWithRunningInit}); got.Name != "pending-init" {
		t.Errorf("selectPod = %q, want pod with the running init container", got.Name)
	}
}

func TestSelectPodPrefersRunningRegularContainerOverInitOnly(t *testing.T) {
	labels := map[string]string{"app": "app"}
	serving := labelledPod("serving", "default", corev1.PodRunning, labels, "app")
	serving.CreationTimestamp = metav1.NewTime(time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC))
	serving.Status.ContainerStatuses = []corev1.ContainerStatus{{
		Name: "app", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
	}}
	initializing := labelledPod("initializing", "default", corev1.PodPending, labels, "app")
	initializing.CreationTimestamp = metav1.NewTime(time.Date(2024, 1, 1, 1, 0, 0, 0, time.UTC))
	initializing.Spec.InitContainers = []corev1.Container{{Name: "setup"}}
	initializing.Status.InitContainerStatuses = []corev1.ContainerStatus{{
		Name: "setup", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
	}}

	if got := selectPod([]corev1.Pod{*serving, *initializing}); got.Name != "serving" {
		t.Errorf("selectPod = %q, want the pod with a running regular container", got.Name)
	}
}

func runningLabelledPod(name, namespace string, labels map[string]string, container string) *corev1.Pod {
	p := labelledPod(name, namespace, corev1.PodRunning, labels, container)
	p.Status.ContainerStatuses = []corev1.ContainerStatus{{
		Name:  container,
		State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
	}}
	return p
}

func TestSelectPodPrefersNonTerminatingReplica(t *testing.T) {
	labels := map[string]string{"app": "api"}
	at := func(offset time.Duration) metav1.Time {
		return metav1.NewTime(time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC).Add(offset))
	}
	deletingAt := at(2 * time.Hour)
	zeroTime := metav1.Time{}

	t.Run("prefers older live running pod over newer terminating running pod", func(t *testing.T) {
		live := *runningLabelledPod("api-live", "default", labels, "api")
		live.CreationTimestamp = at(0)

		terminating := *runningLabelledPod("api-terminating", "default", labels, "api")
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
		older := *runningLabelledPod("api-older", "default", labels, "api")
		older.CreationTimestamp = at(0)

		newer := *runningLabelledPod("api-newer", "default", labels, "api")
		newer.CreationTimestamp = at(time.Hour)
		newer.DeletionTimestamp = &zeroTime

		if got := selectPod([]corev1.Pod{older, newer}); got.Name != "api-newer" {
			t.Errorf("selectPod = %q, want %q", got.Name, "api-newer")
		}
	})

	t.Run("breaks ties by creation time when all running pods are terminating", func(t *testing.T) {
		older := *runningLabelledPod("api-old-term", "default", labels, "api")
		older.CreationTimestamp = at(0)
		older.DeletionTimestamp = &deletingAt

		newer := *runningLabelledPod("api-new-term", "default", labels, "api")
		newer.CreationTimestamp = at(time.Hour)
		newer.DeletionTimestamp = &deletingAt

		if got := selectPod([]corev1.Pod{older, newer}); got.Name != "api-new-term" {
			t.Errorf("selectPod = %q, want %q", got.Name, "api-new-term")
		}
	})

	t.Run("still prefers terminating running pod over pending pod", func(t *testing.T) {
		terminatingRunning := *runningLabelledPod("api-term-running", "default", labels, "api")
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

	t.Run("prefers non-terminating init-running pod over newer terminating init-running pod", func(t *testing.T) {
		initPod := func(name string, created time.Duration) corev1.Pod {
			p := *labelledPod(name, "default", corev1.PodPending, labels, "api")
			p.CreationTimestamp = at(created)
			p.Spec.InitContainers = []corev1.Container{{Name: "setup"}}
			p.Status.InitContainerStatuses = []corev1.ContainerStatus{{
				Name:  "setup",
				State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
			}}
			return p
		}
		liveInit := initPod("api-live-init", 0)
		termInit := initPod("api-term-init", time.Hour)
		termInit.DeletionTimestamp = &deletingAt

		if got := selectPod([]corev1.Pod{termInit, liveInit}); got.Name != "api-live-init" {
			t.Errorf("selectPod = %q, want %q", got.Name, "api-live-init")
		}
	})
}

func TestCapabilitiesPrefersLiveRunningReplica(t *testing.T) {
	const ns = "default"
	labels := map[string]string{"app": "api"}
	now := time.Now()

	live := runningLabelledPod("api-serving", ns, labels, "live-container")
	live.CreationTimestamp = metav1.NewTime(now.Add(-time.Hour))

	exiting := runningLabelledPod("api-scaling-down", ns, labels, "draining-container")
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
	live := runningLabelledPod("api-serving", ns, labels, "app")
	live.CreationTimestamp = metav1.NewTime(now.Add(-time.Hour))

	exiting := runningLabelledPod("api-scaling-down", ns, labels, "app")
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

func TestContainerStateHandling(t *testing.T) {
	running := corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
	terminated := corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 0}}
	waiting := corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}

	t.Run("completed init container stays in logs list but is rejected for terminal", func(t *testing.T) {
		p := pod("demo", "default", corev1.PodRunning, "app")
		p.Spec.InitContainers = []corev1.Container{{Name: "setup"}}
		p.Status.InitContainerStatuses = []corev1.ContainerStatus{{Name: "setup", State: terminated}}
		p.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "app", State: running}}
		d := &driver{clientset: fake.NewSimpleClientset(p)}

		caps, err := d.Capabilities(context.Background(), console.TargetRef{Resource: "pod", Namespace: "default", Name: "demo"})
		if err != nil {
			t.Fatalf("Capabilities: %v", err)
		}
		if !caps.Terminal || !caps.Logs {
			t.Fatalf("got Terminal=%v Logs=%v, want true/true", caps.Terminal, caps.Logs)
		}
		if caps.DefaultContainer != "app" {
			t.Errorf("DefaultContainer = %q, want %q", caps.DefaultContainer, "app")
		}
		if len(caps.Containers) != 2 {
			t.Errorf("Containers = %v, want both app and setup preserved for logs", caps.Containers)
		}

		err = d.OpenTerminal(context.Background(), console.TargetRef{
			Resource: "pod", Namespace: "default", Name: "demo", Container: "setup",
		}, console.TerminalOptions{}, console.TerminalIO{})
		if err == nil {
			t.Fatal("OpenTerminal succeeded for terminated init container, want error")
		}
		if errors.GetCode(err) != console.ErrUnsupportedConsoleCode {
			t.Errorf("code = %q, want %q (err=%v)", errors.GetCode(err), console.ErrUnsupportedConsoleCode, err)
		}
		if !strings.Contains(err.Error(), "terminated") {
			t.Errorf("error = %q, want mention of terminated state", err.Error())
		}
	})

	t.Run("first regular container terminated selects second running container", func(t *testing.T) {
		p := pod("multi", "default", corev1.PodRunning, "first", "second")
		p.Status.ContainerStatuses = []corev1.ContainerStatus{
			{Name: "first", State: terminated},
			{Name: "second", State: running},
		}
		d := &driver{clientset: fake.NewSimpleClientset(p)}

		caps, err := d.Capabilities(context.Background(), console.TargetRef{Resource: "pod", Namespace: "default", Name: "multi"})
		if err != nil {
			t.Fatalf("Capabilities: %v", err)
		}
		if !caps.Terminal {
			t.Error("Terminal = false, want true while second is running")
		}
		if caps.DefaultContainer != "second" {
			t.Errorf("DefaultContainer = %q, want %q", caps.DefaultContainer, "second")
		}

		err = d.OpenTerminal(context.Background(), console.TargetRef{
			Resource: "pod", Namespace: "default", Name: "multi", Container: "first",
		}, console.TerminalOptions{}, console.TerminalIO{})
		if err == nil || errors.GetCode(err) != console.ErrUnsupportedConsoleCode {
			t.Fatalf("OpenTerminal(first) = %v, want ErrUnsupportedConsoleCode", err)
		}
	})

	t.Run("annotation pointing to terminated init container falls back to running app", func(t *testing.T) {
		p := pod("annotated", "default", corev1.PodRunning, "app")
		p.Annotations = map[string]string{defaultContainerAnnotation: "setup"}
		p.Spec.InitContainers = []corev1.Container{{Name: "setup"}}
		p.Status.InitContainerStatuses = []corev1.ContainerStatus{{Name: "setup", State: terminated}}
		p.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "app", State: running}}
		d := &driver{clientset: fake.NewSimpleClientset(p)}

		caps, err := d.Capabilities(context.Background(), console.TargetRef{Resource: "pod", Namespace: "default", Name: "annotated"})
		if err != nil {
			t.Fatalf("Capabilities: %v", err)
		}
		if caps.DefaultContainer != "app" {
			t.Errorf("DefaultContainer = %q, want running %q", caps.DefaultContainer, "app")
		}
	})

	t.Run("running pod with all containers terminated disables terminal but keeps logs", func(t *testing.T) {
		p := pod("all-done", "default", corev1.PodRunning, "app")
		p.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "app", State: terminated}}
		d := &driver{clientset: fake.NewSimpleClientset(p)}

		caps, err := d.Capabilities(context.Background(), console.TargetRef{Resource: "pod", Namespace: "default", Name: "all-done"})
		if err != nil {
			t.Fatalf("Capabilities: %v", err)
		}
		if caps.Terminal {
			t.Error("Terminal = true with no running containers, want false")
		}
		if !caps.Logs {
			t.Error("Logs = false, want true")
		}
		if caps.Reason == "" {
			t.Error("Reason is empty, want explanation")
		}
		if caps.DefaultContainer != "app" {
			t.Errorf("DefaultContainer = %q, want %q for logs", caps.DefaultContainer, "app")
		}
		if !strings.Contains(caps.Reason, "no running containers") {
			t.Errorf("Reason = %q, want explanation for missing running containers", caps.Reason)
		}
		if !strings.Contains(caps.Reason, string(corev1.PodRunning)) {
			t.Errorf("Reason = %q, want pod phase %q", caps.Reason, corev1.PodRunning)
		}
		if !strings.Contains(caps.Reason, "terminated") {
			t.Errorf("Reason = %q, want the selected container's terminated state", caps.Reason)
		}
	})

	t.Run("running sidecar init and ephemeral containers remain eligible", func(t *testing.T) {
		p := pod("debug", "default", corev1.PodRunning, "app")
		p.Spec.InitContainers = []corev1.Container{{Name: "sidecar"}}
		p.Spec.EphemeralContainers = []corev1.EphemeralContainer{{
			EphemeralContainerCommon: corev1.EphemeralContainerCommon{Name: "debugger"},
		}}
		p.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "app", State: terminated}}
		p.Status.InitContainerStatuses = []corev1.ContainerStatus{{Name: "sidecar", State: running}}
		p.Status.EphemeralContainerStatuses = []corev1.ContainerStatus{{Name: "debugger", State: running}}
		d := &driver{clientset: fake.NewSimpleClientset(p)}

		caps, err := d.Capabilities(context.Background(), console.TargetRef{Resource: "pod", Namespace: "default", Name: "debug"})
		if err != nil {
			t.Fatalf("Capabilities: %v", err)
		}
		if !caps.Terminal {
			t.Error("Terminal = false, want true when sidecar/ephemeral container is running")
		}
		if caps.DefaultContainer != "sidecar" {
			t.Errorf("DefaultContainer = %q, want running %q", caps.DefaultContainer, "sidecar")
		}
	})

	t.Run("waiting and not-started containers are rejected for terminal", func(t *testing.T) {
		p := pod("partial", "default", corev1.PodRunning, "ready", "starting", "unreported")
		p.Status.ContainerStatuses = []corev1.ContainerStatus{
			{Name: "ready", State: running},
			{Name: "starting", State: waiting},
		}
		d := &driver{clientset: fake.NewSimpleClientset(p)}

		for name, wantSubstr := range map[string]string{
			"starting":   "CrashLoopBackOff",
			"unreported": "not started",
		} {
			err := d.OpenTerminal(context.Background(), console.TargetRef{
				Resource: "pod", Namespace: "default", Name: "partial", Container: name,
			}, console.TerminalOptions{}, console.TerminalIO{})
			if err == nil || errors.GetCode(err) != console.ErrUnsupportedConsoleCode {
				t.Fatalf("OpenTerminal(%s) = %v, want ErrUnsupportedConsoleCode", name, err)
			}
			if !strings.Contains(err.Error(), wantSubstr) {
				t.Errorf("OpenTerminal(%s) error = %q, want substring %q", name, err.Error(), wantSubstr)
			}
		}
	})

	t.Run("non-running reasons are returned when no container runs", func(t *testing.T) {
		p := pod("not-running", "default", corev1.PodPending, "waiting", "terminated", "unreported")
		p.Status.ContainerStatuses = []corev1.ContainerStatus{
			{Name: "waiting", State: waiting},
			{Name: "terminated", State: terminated},
		}
		d := &driver{clientset: fake.NewSimpleClientset(p)}
		caps, err := d.Capabilities(context.Background(), console.TargetRef{
			Resource: "pod", Namespace: "default", Name: "not-running",
		})
		if err != nil {
			t.Fatalf("Capabilities: %v", err)
		}
		if !strings.Contains(caps.Reason, string(corev1.PodPending)) || !strings.Contains(caps.Reason, "CrashLoopBackOff") {
			t.Errorf("Capabilities reason = %q, want pod phase and waiting reason", caps.Reason)
		}

		selectedCaps, err := d.Capabilities(context.Background(), console.TargetRef{
			Resource: "pod", Namespace: "default", Name: "not-running", Container: "terminated",
		})
		if err != nil {
			t.Fatalf("Capabilities for selected container: %v", err)
		}
		if !strings.Contains(selectedCaps.Reason, "terminated") || strings.Contains(selectedCaps.Reason, "CrashLoopBackOff") {
			t.Errorf("Capabilities reason = %q, want the selected terminated container's state", selectedCaps.Reason)
		}
		if selectedCaps.Terminal {
			t.Error("Terminal = true for an explicitly selected terminated container, want false")
		}

		_, err = d.Capabilities(context.Background(), console.TargetRef{
			Resource: "pod", Namespace: "default", Name: "not-running", Container: "missing",
		})
		if err == nil || errors.GetCode(err) != console.ErrInvalidTargetCode {
			t.Errorf("Capabilities for unknown container = %v, want ErrInvalidTarget", err)
		} else if !strings.Contains(err.Error(), "Pending phase") || !strings.Contains(err.Error(), "no container named 'missing'") {
			t.Errorf("Capabilities error = %q, want pod phase and requested container name", err)
		}

		for name, wantSubstr := range map[string]string{
			"waiting":    "CrashLoopBackOff",
			"terminated": "terminated",
			"unreported": "not started",
		} {
			err := d.OpenTerminal(context.Background(), console.TargetRef{
				Resource: "pod", Namespace: "default", Name: "not-running", Container: name,
			}, console.TerminalOptions{}, console.TerminalIO{})
			if err == nil || errors.GetCode(err) != console.ErrUnsupportedConsoleCode {
				t.Fatalf("OpenTerminal(%s) = %v, want ErrUnsupportedConsoleCode", name, err)
			}
			if !strings.Contains(err.Error(), wantSubstr) {
				t.Errorf("OpenTerminal(%s) error = %q, want substring %q", name, err.Error(), wantSubstr)
			}
			if !strings.Contains(err.Error(), string(corev1.PodPending)) {
				t.Errorf("OpenTerminal(%s) error = %q, want pod phase %q", name, err.Error(), corev1.PodPending)
			}
		}
	})

	t.Run("terminal capability follows an explicitly selected container", func(t *testing.T) {
		p := pod("partial", "default", corev1.PodRunning, "ready", "starting")
		p.Status.ContainerStatuses = []corev1.ContainerStatus{
			{Name: "ready", State: running},
			{Name: "starting", State: waiting},
		}
		d := &driver{clientset: fake.NewSimpleClientset(p)}

		caps, err := d.Capabilities(context.Background(), console.TargetRef{
			Resource: "pod", Namespace: "default", Name: "partial", Container: "starting",
		})
		if err != nil {
			t.Fatalf("Capabilities: %v", err)
		}
		if caps.Terminal {
			t.Error("Terminal = true for a selected waiting container, want false")
		}
		if !caps.Logs || !strings.Contains(caps.Reason, string(corev1.PodRunning)) || !strings.Contains(caps.Reason, "CrashLoopBackOff") {
			t.Errorf("Capabilities = %+v, want logs, pod phase, and selected container waiting reason", caps)
		}
		if strings.Contains(caps.Reason, "no running containers") {
			t.Errorf("Capabilities reason = %q, but another container is running", caps.Reason)
		}
	})
}
