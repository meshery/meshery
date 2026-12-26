package helpers

import (
	"errors"
	"strings"
	"testing"
)

func TestErrGetNamespaceDeploymentsMessage(t *testing.T) {
	tests := []struct {
		name      string
		namespace string
		want      string
	}{
		{
			name:      "default namespace",
			namespace: "default",
			want:      "Unable to get deployments in the default namespace",
		},
		{
			name:      "custom namespace",
			namespace: "meshery-system",
			want:      "Unable to get deployments in the meshery-system namespace",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ErrGetNamespaceDeployments(errors.New("request failed"), tt.namespace)
			if got := err.Error(); !strings.Contains(got, tt.want) {
				t.Fatalf("error message = %q, want it to contain %q", got, tt.want)
			}
		})
	}
}

func TestErrDetectServiceWithNameMessage(t *testing.T) {
	err := ErrDetectServiceWithName(errors.New("request failed"))
	const want = "Requested resource might not be reachable from Meshery server"

	if got := err.Error(); !strings.Contains(got, want) {
		t.Fatalf("error message = %q, want it to contain %q", got, want)
	}
}

func TestDockerAdapterErrorMessages(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "deploy",
			err:  ErrDeployingAdapterInDocker(errors.New("docker daemon unavailable")),
			want: "Unable to deploy adapter in Docker environment",
		},
		{
			name: "undeploy",
			err:  ErrUnDeployingAdapterInDocker(errors.New("docker daemon unavailable")),
			want: "Unable to undeploy Meshery Adapter in Docker environment",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.err.Error()
			if !strings.Contains(got, tt.want) ||
				strings.Contains(got, "Kubernetes") ||
				strings.Contains(got, "k8s") {
				t.Fatalf("error message = %q, want it to contain %q and exclude Kubernetes-specific wording", got, tt.want)
			}
		})
	}
}
