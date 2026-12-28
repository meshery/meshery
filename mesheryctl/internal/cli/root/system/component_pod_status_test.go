// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package system

import (
	"strings"
	"testing"

	v1core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func podFixture(name string, phase v1core.PodPhase, ready bool) v1core.Pod {
	status := v1core.ConditionFalse
	if ready {
		status = v1core.ConditionTrue
	}
	pod := v1core.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Status: v1core.PodStatus{
			Phase:      phase,
			Conditions: []v1core.PodCondition{{Type: v1core.PodReady, Status: status}},
		},
	}
	if strings.HasPrefix(name, "meshery-operator") {
		controller := true
		pod.OwnerReferences = []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "ReplicaSet", Controller: &controller}}
		pod.Spec.Containers = []v1core.Container{{Image: "meshery/meshery-operator"}}
	}
	return pod
}

func TestComponentPodStatus(t *testing.T) {
	tests := []struct {
		name                   string
		pods                   []v1core.Pod
		wantOp, wantBr, wantMs bool
		wantOpPresent          bool
	}{
		{
			name: "all running and ready",
			pods: []v1core.Pod{
				podFixture("meshery-operator-0", v1core.PodRunning, true),
				podFixture("meshery-nats-0", v1core.PodRunning, true),
				podFixture("meshery-meshsync-0", v1core.PodRunning, true),
			},
			wantOp: true, wantBr: true, wantMs: true,
		},
		{
			name:          "pending operator is not healthy",
			pods:          []v1core.Pod{podFixture("meshery-operator-0", v1core.PodPending, true)},
			wantOp:        false,
			wantOpPresent: true,
		},
		{
			name:   "failed broker is not healthy",
			pods:   []v1core.Pod{podFixture("meshery-nats-0", v1core.PodFailed, false)},
			wantBr: false,
		},
		{
			name:   "running but not ready is not healthy",
			pods:   []v1core.Pod{podFixture("meshery-meshsync-0", v1core.PodRunning, false)},
			wantMs: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ready := componentPodStatus(tt.pods)
			op, opPresent := ready["meshery-operator"]
			br, ms := ready["meshery-broker"], ready["meshery-meshsync"]
			if tt.wantOpPresent && !opPresent {
				t.Fatal("expected meshery-operator key to be present")
			}
			if op != tt.wantOp || br != tt.wantBr || ms != tt.wantMs {
				t.Fatalf("got op=%v br=%v ms=%v; want op=%v br=%v ms=%v", op, br, ms, tt.wantOp, tt.wantBr, tt.wantMs)
			}
		})
	}
}
