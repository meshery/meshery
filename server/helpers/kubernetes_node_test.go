package helpers

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
)

func TestKubeProxyVersionOf(t *testing.T) {
	tests := []struct {
		name string
		info corev1.NodeSystemInfo
		want string
	}{
		{
			name: "kube-proxy version differs from the kubelet version",
			info: corev1.NodeSystemInfo{KubeletVersion: "v1.31.2", KubeProxyVersion: "v1.30.9"},
			want: "v1.30.9",
		},
		{
			name: "kubelet that reports no kube-proxy version",
			info: corev1.NodeSystemInfo{KubeletVersion: "v1.34.0"},
			want: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := kubeProxyVersionOf(tt.info); got != tt.want {
				t.Fatalf("kubeProxyVersionOf() = %q, want %q", got, tt.want)
			}
		})
	}
}
