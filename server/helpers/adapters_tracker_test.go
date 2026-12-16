package helpers

import (
	"context"
	"testing"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/network"
	"github.com/meshery/meshery/server/models"
)

func TestNewAdaptersTracker(t *testing.T) {
	tests := []struct {
		name        string
		adapterURLs []string
		want        []models.Adapter
	}{
		{
			name:        "empty adapter URL list",
			adapterURLs: nil,
			want:        []models.Adapter{},
		},
		{
			name:        "initializes adapters by location",
			adapterURLs: []string{"meshery-istio:10000", "meshery-linkerd:10001"},
			want: []models.Adapter{
				{Location: "meshery-istio:10000"},
				{Location: "meshery-linkerd:10001"},
			},
		},
		{
			name:        "Handle Duplicate Adapter URLs",
			adapterURLs: []string{"meshery-istio:10000", "meshery-istio:10000"},
			want: []models.Adapter{
				{Location: "meshery-istio:10000"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tracker := NewAdaptersTracker(tt.adapterURLs)

			assertAdaptersEqual(t, tracker.GetAdapters(context.Background()), tt.want)
		})
	}
}

func TestAdaptersTrackerLifecycle(t *testing.T) {
	ctx := context.Background()
	tracker := NewAdaptersTracker([]string{"meshery-istio:10000"})

	assertAdaptersEqual(t, tracker.GetAdapters(ctx), []models.Adapter{
		{Location: "meshery-istio:10000"},
	})

	tracker.AddAdapter(ctx, models.Adapter{
		Location:     "meshery-linkerd:10001",
		Name:         "meshery-linkerd",
		Version:      "v1.0.0",
		GitCommitSHA: "abc123",
	})
	assertAdaptersEqual(t, tracker.GetAdapters(ctx), []models.Adapter{
		{Location: "meshery-istio:10000"},
		{
			Location:     "meshery-linkerd:10001",
			Name:         "meshery-linkerd",
			Version:      "v1.0.0",
			GitCommitSHA: "abc123",
		},
	})

	tracker.AddAdapter(ctx, models.Adapter{
		Location:     "meshery-linkerd:10001",
		Name:         "meshery-linkerd",
		Version:      "v1.1.0",
		GitCommitSHA: "def456",
	})
	assertAdaptersEqual(t, tracker.GetAdapters(ctx), []models.Adapter{
		{Location: "meshery-istio:10000"},
		{
			Location:     "meshery-linkerd:10001",
			Name:         "meshery-linkerd",
			Version:      "v1.1.0",
			GitCommitSHA: "def456",
		},
	})

	tracker.RemoveAdapter(ctx, models.Adapter{Location: "meshery-istio:10000"})
	assertAdaptersEqual(t, tracker.GetAdapters(ctx), []models.Adapter{
		{
			Location:     "meshery-linkerd:10001",
			Name:         "meshery-linkerd",
			Version:      "v1.1.0",
			GitCommitSHA: "def456",
		},
	})

	tracker.RemoveAdapter(ctx, models.Adapter{Location: "meshery-linkerd:10001"})
	assertAdaptersEqual(t, tracker.GetAdapters(ctx), []models.Adapter{})

	tracker.RemoveAdapter(ctx, models.Adapter{Location: "non-existent:9999"})
	assertAdaptersEqual(t, tracker.GetAdapters(ctx), []models.Adapter{})
}

func TestAdaptersTrackerGetAdaptersReturnsSnapshot(t *testing.T) {
	ctx := context.Background()
	tracker := NewAdaptersTracker([]string{"meshery-istio:10000"})

	adapters := tracker.GetAdapters(ctx)
	if len(adapters) != 1 {
		t.Fatalf("expected one adapter, got %d", len(adapters))
	}

	adapters[0].Location = "mutated-location"

	assertAdaptersEqual(t, tracker.GetAdapters(ctx), []models.Adapter{
		{Location: "meshery-istio:10000"},
	})
}

func TestExtractAdapterPort(t *testing.T) {
	tests := []struct {
		name     string
		location string
		want     string
		wantErr  bool
	}{
		{
			name:     "host and port",
			location: "meshery-istio:10000",
			want:     "10000",
		},
		{
			name:     "ipv4 and port",
			location: "127.0.0.1:10001",
			want:     "10001",
		},
		{
			name:     "ipv6 and port",
			location: "[::1]:10002",
			want:     "10002",
		},
		{
			name:     "http url with host and port",
			location: "http://meshery-istio:10000",
			want:     "10000",
		},
		{
			name:     "https url with ipv6 and path",
			location: "https://[::1]:10443/status",
			want:     "10443",
		},
		{
			name:     "trims surrounding whitespace",
			location: "  meshery-istio:10000  ",
			want:     "10000",
		},
		{
			name:     "normalizes leading-zero port",
			location: "meshery-istio:010000",
			want:     "10000",
		},
		{
			name:     "empty location",
			location: "",
			wantErr:  true,
		},
		{
			name:     "whitespace only",
			location: "   ",
			wantErr:  true,
		},
		{
			name:     "missing port",
			location: "meshery-istio",
			wantErr:  true,
		},
		{
			name:     "empty port",
			location: "meshery-istio:",
			wantErr:  true,
		},
		{
			name:     "missing host",
			location: ":10000",
			wantErr:  true,
		},
		{
			name:     "non-numeric port",
			location: "meshery-istio:abc",
			wantErr:  true,
		},
		{
			name:     "port zero",
			location: "meshery-istio:0",
			wantErr:  true,
		},
		{
			name:     "port out of range",
			location: "meshery-istio:65536",
			wantErr:  true,
		},
		{
			name:     "url without port",
			location: "http://meshery-istio",
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := extractAdapterPort(tt.location)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("extractAdapterPort(%q) expected error, got port %q", tt.location, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("extractAdapterPort(%q) unexpected error: %v", tt.location, err)
			}
			if got != tt.want {
				t.Fatalf("extractAdapterPort(%q) = %q, want %q", tt.location, got, tt.want)
			}
		})
	}
}

func TestAdaptersTrackerLocationCanonicalization(t *testing.T) {
	ctx := context.Background()
	tracker := NewAdaptersTracker([]string{"  meshery-istio:010000  ", "http://meshery-istio:10000"})

	assertAdaptersEqual(t, tracker.GetAdapters(ctx), []models.Adapter{
		{Location: "meshery-istio:10000"},
	})

	tracker.AddAdapter(ctx, models.Adapter{
		Name:     "meshery-linkerd",
		Location: " https://[::1]:010001/status ",
	})
	assertAdaptersEqual(t, tracker.GetAdapters(ctx), []models.Adapter{
		{Location: "meshery-istio:10000"},
		{Name: "meshery-linkerd", Location: "[::1]:10001"},
	})

	// Removing using a non-canonical equivalent removes the canonicalized entry.
	tracker.RemoveAdapter(ctx, models.Adapter{
		Location: "  [::1]:10001  ",
	})
	assertAdaptersEqual(t, tracker.GetAdapters(ctx), []models.Adapter{
		{Location: "meshery-istio:10000"},
	})
}

func TestFindAdapterContainerID(t *testing.T) {
	unrelatedWeb := container.Summary{
		ID:    "web-1",
		Names: []string{"/web-proxy"},
		Image: "nginx:latest",
		Ports: []container.Port{{PublicPort: 10000, Type: "tcp"}},
	}
	otherAdapter := container.Summary{
		ID:    "linkerd-1",
		Names: []string{"/meshery-linkerd-1700000000"},
		Image: "meshery/meshery-linkerd:stable-latest",
		Ports: []container.Port{{PublicPort: 10000, Type: "tcp"}},
	}
	canaryAdapter := container.Summary{
		ID:    "canary-1",
		Names: []string{"/meshery-istio-canary-1700000000"},
		Image: "meshery/meshery-istio-canary:stable-latest",
		Ports: []container.Port{{PublicPort: 10000, Type: "tcp"}},
	}
	udpOnlyAdapter := container.Summary{
		ID:    "istio-udp",
		Names: []string{"/meshery-istio-1700000000"},
		Image: "meshery/meshery-istio:stable-latest",
		Ports: []container.Port{{PublicPort: 10000, Type: "udp"}},
	}
	managedIstio := container.Summary{
		ID:    "istio-managed",
		Names: []string{"/meshery-istio-1700000001"},
		Image: "meshery/meshery-istio:stable-latest",
		Ports: []container.Port{{PublicPort: 10000, Type: "tcp"}},
		NetworkSettings: &container.NetworkSettingsSummary{
			Networks: map[string]*network.EndpointSettings{
				"meshery_default": {Aliases: []string{"meshery-istio"}},
			},
		},
	}
	manualByImage := container.Summary{
		ID:    "istio-manual-img",
		Names: []string{"/custom-istio-container"},
		Image: "ghcr.io/meshery/meshery-istio:v0.7.0",
		Ports: []container.Port{{PublicPort: 10000, Type: "tcp"}},
	}
	manualByAlias := container.Summary{
		ID:    "istio-manual-alias",
		Names: []string{"/custom-container"},
		Image: "custom/image:latest",
		Ports: []container.Port{{PublicPort: 10000, Type: "tcp"}},
		NetworkSettings: &container.NetworkSettingsSummary{
			Networks: map[string]*network.EndpointSettings{
				"meshery_default": {Aliases: []string{"meshery-istio"}},
			},
		},
	}
	signedSuffix := container.Summary{
		ID:    "istio-signed-suffix",
		Names: []string{"/meshery-istio--1700000000", "/meshery-istio-+1700000000"},
		Image: "custom/image:latest",
		Ports: []container.Port{{PublicPort: 10000, Type: "tcp"}},
	}

	tests := []struct {
		name       string
		containers []container.Summary
		adapter    models.Adapter
		port       string
		wantID     string
		wantErr    bool
	}{
		{
			name:       "matches managed adapter and ignores unrelated containers on same port",
			containers: []container.Summary{unrelatedWeb, otherAdapter, canaryAdapter, managedIstio},
			adapter:    models.Adapter{Name: "meshery-istio", Location: "meshery-istio:10000"},
			port:       "10000",
			wantID:     "istio-managed",
		},
		{
			name:       "preserves unrelated container when target adapter is absent",
			containers: []container.Summary{unrelatedWeb, otherAdapter, canaryAdapter},
			adapter:    models.Adapter{Name: "meshery-istio", Location: "meshery-istio:10000"},
			port:       "10000",
			wantErr:    true,
		},
		{
			name:       "requires tcp port binding",
			containers: []container.Summary{udpOnlyAdapter},
			adapter:    models.Adapter{Name: "meshery-istio", Location: "meshery-istio:10000"},
			port:       "10000",
			wantErr:    true,
		},
		{
			name:       "matches manually started adapter container by image",
			containers: []container.Summary{unrelatedWeb, manualByImage},
			adapter:    models.Adapter{Name: "meshery-istio", Location: "http://meshery-istio:10000"},
			port:       "10000",
			wantID:     "istio-manual-img",
		},
		{
			name:       "matches container by network alias alone",
			containers: []container.Summary{unrelatedWeb, manualByAlias},
			adapter:    models.Adapter{Name: "meshery-istio", Location: "meshery-istio:10000"},
			port:       "10000",
			wantID:     "istio-manual-alias",
		},
		{
			name:       "rejects signed container-name timestamp suffixes",
			containers: []container.Summary{signedSuffix},
			adapter:    models.Adapter{Name: "meshery-istio", Location: "meshery-istio:10000"},
			port:       "10000",
			wantErr:    true,
		},
		{
			name:       "rejects empty adapter name even when port matches",
			containers: []container.Summary{managedIstio},
			adapter:    models.Adapter{Name: "   ", Location: "meshery-istio:10000"},
			port:       "10000",
			wantErr:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotID, err := findAdapterContainerID(tt.containers, tt.adapter, tt.port)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("findAdapterContainerID() expected error, got ID %q", gotID)
				}
				return
			}
			if err != nil {
				t.Fatalf("findAdapterContainerID() unexpected error: %v", err)
			}
			if gotID != tt.wantID {
				t.Fatalf("findAdapterContainerID() = %q, want %q", gotID, tt.wantID)
			}
		})
	}
}

func assertAdaptersEqual(t *testing.T, got, want []models.Adapter) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("expected %d adapters, got %d: %#v", len(want), len(got), got)
	}

	gotByLocation := make(map[string]models.Adapter, len(got))
	for _, adapter := range got {
		gotByLocation[adapter.Location] = adapter
	}

	for _, wantAdapter := range want {
		gotAdapter, ok := gotByLocation[wantAdapter.Location]
		if !ok {
			t.Errorf("expected adapter at location %q, got %#v", wantAdapter.Location, got)
			continue
		}
		if gotAdapter.Name != wantAdapter.Name {
			t.Errorf("expected adapter %q name %q, got %q", wantAdapter.Location, wantAdapter.Name, gotAdapter.Name)
		}
		if gotAdapter.Version != wantAdapter.Version {
			t.Errorf("expected adapter %q version %q, got %q", wantAdapter.Location, wantAdapter.Version, gotAdapter.Version)
		}
		if gotAdapter.GitCommitSHA != wantAdapter.GitCommitSHA {
			t.Errorf("expected adapter %q git SHA %q, got %q", wantAdapter.Location, wantAdapter.GitCommitSHA, gotAdapter.GitCommitSHA)
		}
	}
}
