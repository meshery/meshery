package helpers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/meshery/meshkit/logger"
)

func TestFetchKubernetesNodesKubeProxyVersion(t *testing.T) {
	const nodeListJSON = `{
  "apiVersion": "v1",
  "kind": "NodeList",
  "items": [
    {
      "metadata": { "name": "node-with-proxy-version" },
      "status": {
            "allocatable": {"memory": "16384000Ki"},
        "addresses": [{ "type": "Hostname", "address": "node-with-proxy-version" }],
        "nodeInfo": {
          "kubeletVersion": "v1.31.2",
          "kubeProxyVersion": "v1.30.9"
        }
      }
    },
    {
      "metadata": { "name": "node-without-proxy-version" },
      "status": {
        "addresses": [{ "type": "Hostname", "address": "node-without-proxy-version" }],
        "nodeInfo": {
          "kubeletVersion": "v1.34.0"
        }
      }
    }
  ]
}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/nodes" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(nodeListJSON))
	}))
	defer srv.Close()

	kubeconfig := []byte(fmt.Sprintf(`apiVersion: v1
kind: Config
current-context: test
clusters:
- name: test
  cluster:
    server: %s
contexts:
- name: test
  context:
    cluster: test
    user: test
users:
- name: test
  user: {}
`, srv.URL))

	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("logger.New() failed: %v", err)
	}

	nodes, err := FetchKubernetesNodes(kubeconfig, "test", log)
	if err != nil {
		t.Fatalf("FetchKubernetesNodes() failed: %v", err)
	}

	want := []struct {
		hostName          string
		kubeletVersion    string
		kubeProxyVersion  string
		allocatableMemory string
	}{
		{
			hostName:          "node-with-proxy-version",
			kubeletVersion:    "v1.31.2",
			kubeProxyVersion:  "v1.30.9",
			allocatableMemory: "16384000Ki",
		},
		{
			hostName:         "node-without-proxy-version",
			kubeletVersion:   "v1.34.0",
			kubeProxyVersion: "",
		},
	}

	if len(nodes) != len(want) {
		t.Fatalf("FetchKubernetesNodes() returned %d nodes, want %d", len(nodes), len(want))
	}
	for i, w := range want {
		got := nodes[i]
		if got.HostName != w.hostName {
			t.Errorf("nodes[%d].HostName = %q, want %q", i, got.HostName, w.hostName)
		}
		if got.KubeletVersion != w.kubeletVersion {
			t.Errorf("nodes[%d].KubeletVersion = %q, want %q", i, got.KubeletVersion, w.kubeletVersion)
		}
		if got.AllocatableMemory != w.allocatableMemory {
			t.Errorf("nodes[%d].AllocatableMemory = %q, want %q", i, got.AllocatableMemory, w.allocatableMemory)
		}
		if got.KubeProxyVersion != w.kubeProxyVersion {
			t.Errorf("nodes[%d].KubeProxyVersion = %q, want %q", i, got.KubeProxyVersion, w.kubeProxyVersion)
		}
	}
}
