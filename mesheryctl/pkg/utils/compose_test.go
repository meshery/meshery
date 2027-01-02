package utils

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/docker/compose/v2/pkg/api"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/network"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

func Test_convertToComposeSummaries(t *testing.T) {
	tests := []struct {
		name                  string
		inputContainerSummary []container.Summary
		wantContainerSummary  []api.ContainerSummary
	}{
		{
			name: "compose container with labels health exitcode ports mounts networks",
			inputContainerSummary: []container.Summary{
				{
					ID:      "0123456789abcdef0123456789abcdef",
					Names:   []string{"/meshery", "/meshery_alias"},
					Image:   "meshery/meshery:stable",
					Command: "meshery-server",
					Created: 1700000000,
					Ports: []container.Port{
						{IP: "0.0.0.0", PrivatePort: 9443, PublicPort: 9443, Type: "tcp"},
						{IP: "0.0.0.0", PrivatePort: 9081, PublicPort: 9081, Type: "tcp"},
					},
					SizeRw:     100,
					SizeRootFs: 200,
					Labels: map[string]string{
						api.ProjectLabel: "meshery",
						api.ServiceLabel: "meshery",
					},
					State:  container.StateRunning,
					Status: "Up 10 seconds",
					NetworkSettings: &container.NetworkSettingsSummary{
						Networks: map[string]*network.EndpointSettings{
							"bridge": {},
						},
					},
					Mounts: []container.MountPoint{
						{Name: "meshery-data", Driver: "local"},
						{Source: "/tmp/meshery", Driver: "bind"},
					},
				},
			},
			wantContainerSummary: []api.ContainerSummary{
				{
					Name:    "meshery",
					Image:   "meshery/meshery:stable",
					Command: "meshery-server",
					Service: "meshery",
					Created: 1700000000,
					State:   "running",
					Publishers: api.PortPublishers{
						{URL: "0.0.0.0", TargetPort: 9081, PublishedPort: 9081, Protocol: "tcp"},
						{URL: "0.0.0.0", TargetPort: 9443, PublishedPort: 9443, Protocol: "tcp"},
					},
				},
			},
		},
		{
			name: "non compose container has empty project and service",
			inputContainerSummary: []container.Summary{
				{
					ID:      "abcdef1234567890abcdef1234567890",
					Names:   []string{"/standalone-nginx"},
					Image:   "nginx:latest",
					Command: "nginx -g 'daemon off;'",
					Created: 1700001000,
					Labels:  map[string]string{},
					State:   container.StateRunning,
					Status:  "Up 2 minutes",
				},
			},
			wantContainerSummary: []api.ContainerSummary{
				{
					Name:    "standalone-nginx",
					Image:   "nginx:latest",
					Command: "nginx -g 'daemon off;'",
					Created: 1700001000,
					State:   "running",
				},
			},
		},
		{
			name: "inspect provides exited exitcode",
			inputContainerSummary: []container.Summary{
				{
					ID:      "oa7jFYpO239rZS6La05mrQpPHLlxAXUf",
					Names:   []string{"/job-runner"},
					Image:   "busybox",
					Command: "sh -c 'exit 137'",
					Created: 1700002000,
					Labels:  map[string]string{},
					State:   container.StateExited,
					Status:  "Exited (137) 1 minute ago",
				},
			},
			wantContainerSummary: []api.ContainerSummary{
				{
					Name:    "job-runner",
					Image:   "busybox",
					Command: "sh -c 'exit 137'",
					Created: 1700002000,
					State:   "exited",
				},
			},
		},
		{
			name: "names empty long id falls back to first 12 chars",
			inputContainerSummary: []container.Summary{
				{
					ID:      "11112222333344445555666677778888",
					Image:   "redis:7",
					Command: "redis-server",
					Labels:  map[string]string{},
					State:   container.StateRunning,
				},
			},
			wantContainerSummary: []api.ContainerSummary{
				{
					Name:    "111122223333",
					Image:   "redis:7",
					Command: "redis-server",
					State:   "running",
				},
			},
		},
		{
			name: "names empty short id falls back to full id",
			inputContainerSummary: []container.Summary{
				{
					ID:      "shortid7",
					Image:   "alpine",
					Command: "sleep 10",
					Labels:  map[string]string{},
					State:   container.StateRunning,
				},
			},
			wantContainerSummary: []api.ContainerSummary{
				{
					Name:    "shortid7",
					Image:   "alpine",
					Command: "sleep 10",
					State:   "running",
				},
			},
		},
		{
			name: "inspect state nil keeps health empty and exitcode zero",
			inputContainerSummary: []container.Summary{
				{
					ID:      "86myXcLitwGNarOO15jqbyAejTM04UP7",
					Names:   []string{"/state-nil"},
					Image:   "alpine",
					Command: "sleep 5",
					Labels:  map[string]string{},
					State:   container.StateRunning,
					Status:  "Up 5 seconds",
				},
			},
			wantContainerSummary: []api.ContainerSummary{
				{
					Name:    "state-nil",
					Image:   "alpine",
					Command: "sleep 5",
					State:   "running",
				},
			},
		},
		{
			name:                  "empty input returns empty output",
			inputContainerSummary: []container.Summary{},
			wantContainerSummary:  []api.ContainerSummary{},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			gotContainerSummary := convertToComposeSummaries(test.inputContainerSummary)
			if diff := cmp.Diff(gotContainerSummary, test.wantContainerSummary, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("ToComposeSummaries() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func Test_canonicalContainerName(t *testing.T) {
	tests := []struct {
		name  string
		input container.Summary
		want  string
	}{
		{
			name: "Canonical name found among multiple names",
			input: container.Summary{
				Names: []string{"/project/linked_container", "/meshery", "/alias"},
				ID:    "0123456789abcdef",
			},
			want: "meshery",
		},
		{
			name: "No canonical name found, fallback to first name",
			input: container.Summary{
				Names: []string{"/complex/path/name", "/another/path"},
			},
			want: "complex/path/name",
		},
		{
			name: "Empty names slice, long ID (12-char fallback)",
			input: container.Summary{
				Names: []string{},
				ID:    "0123456789abcdefgh",
			},
			want: "0123456789ab",
		},
		{
			name: "Empty names slice, short ID (full ID fallback)",
			input: container.Summary{
				Names: nil,
				ID:    "abc-123",
			},
			want: "abc-123",
		},
		{
			name: "Name without leading slash (fallback logic)",
			input: container.Summary{
				Names: []string{"standalone-name"},
			},
			want: "standalone-name",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := canonicalContainerName(tc.input)
			if got != tc.want {
				t.Errorf("canonicalContainerName() = %v, want %v", got, tc.want)
			}
		})
	}
}

func Test_windowsVolumes(t *testing.T) {
	tests := []struct {
		name    string
		home    string
		volumes []string
		want    []string
	}{
		{
			name:    "built-in meshery service",
			home:    `C:\Users\me`,
			volumes: Services["meshery"].Volumes,
			want:    []string{`C:\Users\me/.kube:/home/appuser/.kube:ro`, "/var/run/docker.sock:/var/run/docker.sock", "meshery-config:/home/appuser/.meshery/config"},
		},
		{
			name:    "volumes without HOME are kept",
			home:    `C:\Users\me`,
			volumes: []string{"/var/run/docker.sock:/var/run/docker.sock"},
			want:    []string{"/var/run/docker.sock:/var/run/docker.sock"},
		},
		{
			name: "only a volume with HOME on both sides is left out",
			home: `C:\Users\me`,
			volumes: []string{
				"$HOME/.minikube:$HOME/.minikube:ro",
				"minikube-data:$HOME/.minikube",
				"/data/minikube:$HOME/.minikube",
			},
			want: []string{"minikube-data:$HOME/.minikube", "/data/minikube:$HOME/.minikube"},
		},
		{
			name:    "unknown home changes nothing",
			home:    "",
			volumes: []string{"$HOME/.kube:/home/appuser/.kube:ro"},
			want:    []string{"$HOME/.kube:/home/appuser/.kube:ro"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			before := slices.Clone(tc.volumes)
			got := windowsVolumes(tc.home, tc.volumes)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("windowsVolumes() mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(before, tc.volumes); diff != "" {
				t.Errorf("windowsVolumes() changed its input (-before +after):\n%s", diff)
			}
		})
	}
}

// The paths must survive compose, which splits a volume at its colons and
// replaces variables.
func Test_windowsVolumes_readByCompose(t *testing.T) {
	for _, home := range []string{`C:\Users\me`, `C:\Users\First Last`, `C:\Users\ca$h`} {
		t.Run(filepath.Base(home), func(t *testing.T) {
			volume := windowsVolumes(home, []string{"$HOME/.kube:/home/appuser/.kube:ro"})[0]
			file := filepath.Join(t.TempDir(), "meshery.yaml")
			content := "services:\n  meshery:\n    image: meshery\n    volumes:\n      - '" + volume + "'\n"
			if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}

			project, err := LoadProject(context.Background(), file)
			if err != nil {
				t.Fatal(err)
			}
			volumes := project.Services["meshery"].Volumes
			if len(volumes) != 1 {
				t.Fatalf("got %d volumes, want 1", len(volumes))
			}
			got := volumes[0]
			if got.Type != "bind" || got.Source != home+"/.kube" || got.Target != "/home/appuser/.kube" || !got.ReadOnly {
				t.Errorf("got %s mount %q -> %q (read-only %t)", got.Type, got.Source, got.Target, got.ReadOnly)
			}
		})
	}
}
