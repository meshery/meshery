package helpers

import "testing"

func TestMeshForPod(t *testing.T) {
	tests := []struct {
		name string
		pod  string
		want string
	}{
		{"istiod", "istiod-6c8f7d5b9-abcde", "Istio"},
		{"istio gateway", "istio-ingressgateway-5f4b8c7d6-x2k8p", "Istio"},
		{"linkerd", "linkerd-destination-7d9c5b6f4-x2k8p", "Linkerd"},
		{"consul stateful set", "consul-server-0", "Consul"},
		{"release prefixed", "mesh-consul-connect-injector-6b5d", "Consul"},
		{"nsm manager", "nsmgr-xyz12", "Network Service Mesh"},
		{"nsm registry", "nsm-registry-k8s-abcde", "Network Service Mesh"},
		{"dot separated", "istiod.mesh-system", "Istio"},
		{"nsm inside another word", "transmission-7d9c5b6f4-x2k8p", ""},
		{"consul inside another word", "consultation-api-0", ""},
		{"istio inside another word", "feistiod-0", ""},
		{"unrelated", "nginx-5d8b9c7f6-qwert", ""},
		{"empty", "", ""},
		{"first listed mesh wins", "my-consul-linkerd-bridge-0", "Linkerd"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Repeated so a result that depended on map order would show up.
			for i := 0; i < 50; i++ {
				if got := meshForPod(tt.pod); got != tt.want {
					t.Fatalf("meshForPod(%q) = %q, want %q", tt.pod, got, tt.want)
				}
			}
		})
	}
}
