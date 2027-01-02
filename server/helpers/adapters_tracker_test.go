package helpers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/network"
	"github.com/meshery/meshery/server/models"
	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/strategicpatch"
	"k8s.io/client-go/kubernetes/scheme"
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
		{name: "bare port", location: "10000", want: "10000"},
		{name: "padded bare port", location: " 010000 ", want: "10000"},
		{name: "zero bare port", location: "0", wantErr: true},
		{name: "out-of-range bare port", location: "65536", wantErr: true},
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

func TestCanonicalizeAndNormalizeAdapterLocation(t *testing.T) {
	t.Run("preserves dns grpc resolver target", func(t *testing.T) {
		raw := "  dns://10.0.0.53:53/adapter.internal:10000  "
		got, err := CanonicalizeAdapterLocation(raw)
		if err != nil {
			t.Fatalf("CanonicalizeAdapterLocation(%q) unexpected error: %v", raw, err)
		}
		want := "dns://10.0.0.53:53/adapter.internal:10000"
		if got != want {
			t.Fatalf("CanonicalizeAdapterLocation(%q) = %q, want %q", raw, got, want)
		}
		if norm := NormalizeAdapterLocation(raw); norm != want {
			t.Fatalf("NormalizeAdapterLocation(%q) = %q, want %q", raw, norm, want)
		}
		if _, _, err := parseAdapterLocation(raw); err == nil {
			t.Fatalf("parseAdapterLocation(%q) expected error for non-HTTP(S) scheme", raw)
		}

		tracker := NewAdaptersTracker([]string{raw})
		assertAdaptersEqual(t, tracker.GetAdapters(context.Background()), []models.Adapter{
			{Location: want},
		})
	})

	t.Run("rejects invalid locations in CanonicalizeAdapterLocation", func(t *testing.T) {
		for _, raw := range []string{"", "   ", "meshery-istio", "meshery-istio:0", "meshery-istio:65536", "http://meshery-istio"} {
			if got, err := CanonicalizeAdapterLocation(raw); err == nil {
				t.Fatalf("CanonicalizeAdapterLocation(%q) expected error, got %q", raw, got)
			}
		}
	})
}

func TestFindAdapterContainerIDWithInspect(t *testing.T) {
	customAliasContainer := container.Summary{
		ID:    "alias-only-1",
		Names: []string{"/custom-container"},
		Image: "custom/image:latest",
		Ports: []container.Port{{PublicPort: 10000, Type: "tcp"}},
	}
	unrelatedTCP := container.Summary{
		ID:    "unrelated-tcp",
		Names: []string{"/web-proxy"},
		Image: "nginx:latest",
		Ports: []container.Port{{PublicPort: 10000, Type: "tcp"}},
	}
	udpCandidate := container.Summary{
		ID:    "udp-only",
		Names: []string{"/custom-udp"},
		Image: "custom/image:latest",
		Ports: []container.Port{{PublicPort: 10000, Type: "udp"}},
	}
	wrongPortCandidate := container.Summary{
		ID:    "wrong-port",
		Names: []string{"/custom-wrong-port"},
		Image: "custom/image:latest",
		Ports: []container.Port{{PublicPort: 10001, Type: "tcp"}},
	}

	t.Run("matches via ContainerInspect network aliases when ContainerList omits aliases", func(t *testing.T) {
		var inspected []string
		gotID, err := findAdapterContainerIDWithInspect(
			context.Background(),
			[]container.Summary{udpCandidate, wrongPortCandidate, unrelatedTCP, customAliasContainer},
			models.Adapter{Name: "meshery-istio", Location: "meshery-istio:10000"},
			"10000",
			func(_ context.Context, id string) (container.InspectResponse, error) {
				inspected = append(inspected, id)
				if id == "alias-only-1" {
					return container.InspectResponse{
						NetworkSettings: &container.NetworkSettings{
							Networks: map[string]*network.EndpointSettings{
								"meshery_default": {Aliases: []string{"meshery-istio"}},
							},
						},
					}, nil
				}
				return container.InspectResponse{
					NetworkSettings: &container.NetworkSettings{
						Networks: map[string]*network.EndpointSettings{
							"bridge": {Aliases: []string{"web-proxy"}},
						},
					},
				}, nil
			},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if gotID != "alias-only-1" {
			t.Fatalf("got ID %q, want %q", gotID, "alias-only-1")
		}
		// Only TCP port 10000 candidates should be inspected.
		if len(inspected) != 2 || inspected[0] != "unrelated-tcp" || inspected[1] != "alias-only-1" {
			t.Fatalf("inspected IDs = %v, want [unrelated-tcp alias-only-1]", inspected)
		}
	})

	t.Run("rejects unrelated container without alias and skips non-TCP or wrong-port", func(t *testing.T) {
		var inspected []string
		_, err := findAdapterContainerIDWithInspect(
			context.Background(),
			[]container.Summary{udpCandidate, wrongPortCandidate, unrelatedTCP},
			models.Adapter{Name: "meshery-istio", Location: "meshery-istio:10000"},
			"10000",
			func(_ context.Context, id string) (container.InspectResponse, error) {
				inspected = append(inspected, id)
				return container.InspectResponse{
					NetworkSettings: &container.NetworkSettings{
						Networks: map[string]*network.EndpointSettings{
							"bridge": {Aliases: []string{"other"}},
						},
					},
				}, nil
			},
		)
		if err == nil {
			t.Fatal("expected error when no container matches adapter identity")
		}
		if len(inspected) != 1 || inspected[0] != "unrelated-tcp" {
			t.Fatalf("inspected IDs = %v, want [unrelated-tcp]", inspected)
		}
	})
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

func TestAdaptersTrackerBarePort(t *testing.T) {
	ctx := context.Background()
	tracker := NewAdaptersTracker([]string{" 010000 ", "10000"})
	assertAdaptersEqual(t, tracker.GetAdapters(ctx), []models.Adapter{{Location: "10000"}})
	tracker.RemoveAdapter(ctx, models.Istio)
	assertAdaptersEqual(t, tracker.GetAdapters(ctx), nil)

	tracker = NewAdaptersTracker([]string{"010000", "other:10000"})
	tracker.AddAdapter(ctx, models.Istio)
	assertAdaptersEqual(t, tracker.GetAdapters(ctx), []models.Adapter{
		{Name: models.Istio.Name, Location: "meshery-istio:10000"}, {Location: "other:10000"},
	})
	tracker.RemoveAdapter(ctx, models.Adapter{Name: models.Istio.Name, Location: " 010000 "})
	assertAdaptersEqual(t, tracker.GetAdapters(ctx), []models.Adapter{{Location: "other:10000"}})

	alias := models.Adapter{Name: models.Istio.Name, Location: "meshery-istio:10000"}
	other := models.Adapter{Name: models.Istio.Name, Location: "other:10000"}
	tracker = NewAdaptersTracker([]string{"010000"})
	tracker.AddAdapter(ctx, other)
	assertAdaptersEqual(t, tracker.GetAdapters(ctx), []models.Adapter{{Location: "10000"}, other})
	tracker.RemoveAdapter(ctx, other)
	assertAdaptersEqual(t, tracker.GetAdapters(ctx), []models.Adapter{{Location: "10000"}})
	tracker.AddAdapter(ctx, alias)
	assertAdaptersEqual(t, tracker.GetAdapters(ctx), []models.Adapter{alias})

	tracker = NewAdaptersTracker([]string{"010000", "meshery-istio:010000", "other:10000"})
	tracker.RemoveAdapter(ctx, alias)
	assertAdaptersEqual(t, tracker.GetAdapters(ctx), []models.Adapter{{Location: "other:10000"}})

	for _, invalid := range []string{"00000", "065536", "+10000"} {
		if got := NormalizeAdapterLocation(invalid); got != invalid {
			t.Errorf("invalid port %q normalized to %q", invalid, got)
		}
	}
}

func TestDeployAdapterDockerNetworks(t *testing.T) {
	alias := models.Adapter{Name: models.Istio.Name, Location: "meshery-istio:10000"}
	for _, tc := range []struct {
		name        string
		adapter     models.Adapter
		networks    string
		startStatus int
		wantSuccess bool
	}{
		{"empty", alias, "{}", 0, false},
		{"unmatched", alias, `{"unrelated":{}}`, 0, false},
		{"start fails", alias, `{"mesh":{}}`, http.StatusInternalServerError, false},
		{"started", alias, `{"mesh":{}}`, http.StatusNoContent, true},
		{"bare port started", models.Istio, `{"mesh":{}}`, http.StatusNoContent, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var started atomic.Bool
			daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var writeErr error
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.URL.Path == "/_ping":
					w.Header().Set("API-Version", "1.47")
				case strings.HasSuffix(r.URL.Path, "/containers/json"):
					_, writeErr = fmt.Fprintf(w, `[{"Image":"meshery/meshery:stable","NetworkSettings":{"Networks":%s}}]`, tc.networks)
				case strings.HasSuffix(r.URL.Path, "/images/create"):
					_, writeErr = fmt.Fprint(w, "{}")
				case strings.HasSuffix(r.URL.Path, "/networks"):
					_, writeErr = fmt.Fprint(w, `[{"Name":"mesh","Id":"network-id"}]`)
				case strings.HasSuffix(r.URL.Path, "/containers/create"):
					if tc.startStatus == 0 {
						t.Error("container created without a matching network")
					}
					w.WriteHeader(http.StatusCreated)
					_, writeErr = fmt.Fprint(w, `{"Id":"adapter-id"}`)
				case strings.HasSuffix(r.URL.Path, "/networks/network-id/connect"):
					_, writeErr = fmt.Fprint(w, "{}")
				case strings.HasSuffix(r.URL.Path, "/containers/adapter-id/start") && tc.startStatus != 0:
					started.Store(true)
					w.WriteHeader(tc.startStatus)
				case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/containers/adapter-id"):
					// a failed start removes the container it created
					w.WriteHeader(http.StatusNoContent)
				default:
					t.Errorf("unexpected Docker request %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
				if writeErr != nil {
					t.Errorf("writing Docker response for %s: %v", r.URL.Path, writeErr)
				}
			}))
			defer daemon.Close()
			t.Setenv("DOCKER_HOST", "tcp://"+daemon.Listener.Addr().String())
			t.Setenv("DOCKER_TLS_VERIFY", "")
			t.Setenv("DOCKER_CERT_PATH", "")
			t.Setenv("DOCKER_API_VERSION", "1.47")
			ctx := context.Background()
			tracker := NewAdaptersTracker([]string{"010000", "other:10000"})
			err := tracker.deployAdapter(ctx, tc.adapter, "docker")
			if (err == nil) != tc.wantSuccess {
				t.Fatalf("deploy error = %v, want success = %t", err, tc.wantSuccess)
			}
			if started.Load() != (tc.startStatus != 0) {
				t.Fatal("unexpected Docker start behavior")
			}
			want := []models.Adapter{{Location: "10000"}, {Location: "other:10000"}}
			if tc.wantSuccess {
				want[0] = models.Adapter{Name: models.Istio.Name, Location: "meshery-istio:10000"}
			}
			assertAdaptersEqual(t, tracker.GetAdapters(ctx), want)
		})
	}
}

// fakeDockerDaemon answers the Docker API calls made by deployAdapter and
// records which containers were created, connected, started and removed.
type fakeDockerDaemon struct {
	t          *testing.T
	containers string
	networks   string
	startCode  int

	mu        sync.Mutex
	created   []string
	connected []string
	started   []string
	removed   []string
}

func (d *fakeDockerDaemon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var writeErr error
	w.Header().Set("Content-Type", "application/json")
	p := r.URL.Path
	switch {
	case p == "/_ping":
		w.Header().Set("API-Version", "1.47")
	case strings.HasSuffix(p, "/containers/json"):
		_, writeErr = fmt.Fprint(w, d.containers)
	case strings.HasSuffix(p, "/images/create"):
		_, writeErr = fmt.Fprint(w, "{}")
	case strings.HasSuffix(p, "/networks") && r.Method == http.MethodGet:
		_, writeErr = fmt.Fprint(w, d.networks)
	case strings.HasSuffix(p, "/containers/create"):
		var body struct {
			HostConfig struct {
				NetworkMode string
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			d.t.Errorf("decoding create body: %v", err)
		}
		id := fmt.Sprintf("adapter-%d", len(d.created))
		d.created = append(d.created, body.HostConfig.NetworkMode)
		w.WriteHeader(http.StatusCreated)
		_, writeErr = fmt.Fprintf(w, `{"Id":%q}`, id)
	case strings.HasSuffix(p, "/connect"):
		var body struct{ Container string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			d.t.Errorf("decoding connect body: %v", err)
		}
		netID := strings.TrimSuffix(p[strings.Index(p, "/networks/")+len("/networks/"):], "/connect")
		d.connected = append(d.connected, body.Container+"@"+netID)
	case strings.HasSuffix(p, "/start"):
		d.started = append(d.started, path.Base(path.Dir(p)))
		w.WriteHeader(d.startCode)
	case r.Method == http.MethodDelete && strings.Contains(p, "/containers/"):
		d.removed = append(d.removed, path.Base(p))
		w.WriteHeader(http.StatusNoContent)
	default:
		d.t.Errorf("unexpected Docker request %s %s", r.Method, p)
		http.NotFound(w, r)
	}
	if writeErr != nil {
		d.t.Errorf("writing Docker response for %s: %v", p, writeErr)
	}
}

func TestDeployAdapterDockerMultipleNetworks(t *testing.T) {
	const twoNetworks = `[{"Name":"bridge","Id":"bridge-id"},{"Name":"mesh","Id":"mesh-id"}]`
	for _, tc := range []struct {
		name          string
		containers    string
		startCode     int
		wantSuccess   bool
		wantCreated   []string
		wantConnected []string
		wantStarted   []string
		wantRemoved   []string
	}{
		{
			name:          "one container on every meshery network",
			containers:    `[{"Image":"meshery/meshery:stable-latest","State":"running","NetworkSettings":{"Networks":{"mesh":{},"bridge":{}}}}]`,
			startCode:     http.StatusNoContent,
			wantSuccess:   true,
			wantCreated:   []string{"bridge"},
			wantConnected: []string{"adapter-0@mesh-id"},
			wantStarted:   []string{"adapter-0"},
		},
		{
			name:          "failed start removes the container",
			containers:    `[{"Image":"meshery/meshery:stable-latest","State":"running","NetworkSettings":{"Networks":{"mesh":{},"bridge":{}}}}]`,
			startCode:     http.StatusInternalServerError,
			wantCreated:   []string{"bridge"},
			wantConnected: []string{"adapter-0@mesh-id"},
			wantStarted:   []string{"adapter-0"},
			wantRemoved:   []string{"adapter-0"},
		},
		{
			name: "adapter and stopped containers are not taken for the server",
			containers: `[{"Image":"meshery/meshery:stable-latest","State":"running","NetworkSettings":{"Networks":{"mesh":{}}}},` +
				`{"Image":"meshery/meshery:edge-latest","State":"exited","NetworkSettings":{"Networks":{"bridge":{}}}},` +
				`{"Image":"meshery/meshery-istio:stable-latest","State":"running","NetworkSettings":{"Networks":{"bridge":{}}}}]`,
			startCode:   http.StatusNoContent,
			wantSuccess: true,
			wantCreated: []string{"mesh"},
			wantStarted: []string{"adapter-0"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &fakeDockerDaemon{t: t, containers: tc.containers, networks: twoNetworks, startCode: tc.startCode}
			daemon := httptest.NewServer(d)
			defer daemon.Close()
			t.Setenv("DOCKER_HOST", "tcp://"+daemon.Listener.Addr().String())
			t.Setenv("DOCKER_TLS_VERIFY", "")
			t.Setenv("DOCKER_CERT_PATH", "")
			t.Setenv("DOCKER_API_VERSION", "1.47")

			tracker := NewAdaptersTracker(nil)
			adapter := models.Adapter{Name: models.Istio.Name, Location: "meshery-istio:10000"}
			err := tracker.deployAdapter(context.Background(), adapter, "docker")
			if (err == nil) != tc.wantSuccess {
				t.Fatalf("deploy error = %v, want success = %t", err, tc.wantSuccess)
			}

			d.mu.Lock()
			defer d.mu.Unlock()
			for _, c := range []struct {
				what      string
				got, want []string
			}{
				{"created on networks", d.created, tc.wantCreated},
				{"connected", d.connected, tc.wantConnected},
				{"started", d.started, tc.wantStarted},
				{"removed", d.removed, tc.wantRemoved},
			} {
				if !slices.Equal(c.got, c.want) {
					t.Errorf("%s = %q, want %q", c.what, c.got, c.want)
				}
			}
		})
	}
}

const (
	installedChart = "v1.0.1"
	newerChart     = "v1.0.2"
	serverPath     = "/apis/apps/v1/namespaces/meshery/deployments/meshery"
	istioPath      = "/apis/apps/v1/namespaces/meshery/deployments/meshery-istio"
	consulPath     = "/apis/apps/v1/namespaces/meshery/deployments/meshery-consul"
	linkerdPath    = "/apis/apps/v1/namespaces/meshery/deployments/meshery-linkerd"
)

// fakeCluster is an in-memory Kubernetes API.
type fakeCluster struct {
	t        *testing.T
	mu       sync.Mutex
	objects  map[string]map[string]any
	deleted  []string
	failPath string // creating this object fails
	client   *meshkitkube.Client
	ctx      context.Context
}

func (f *fakeCluster) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	reply := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		f.check(json.NewEncoder(w).Encode(v))
	}
	status := func(code int, reason metav1.StatusReason) {
		reply(code, metav1.Status{TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}, Status: "Failure", Code: int32(code), Reason: reason, Message: string(reason)})
	}
	if r.URL.Path == "/openapi/v2" {
		return // An empty body is a valid protobuf schema.
	}
	if doc, ok := discovery[r.URL.Path]; ok {
		reply(http.StatusOK, doc)
		return
	}

	body, err := io.ReadAll(r.Body)
	f.check(err)
	key := r.URL.Path
	existing, found := f.objects[key]
	switch r.Method {
	case http.MethodGet:
		if path.Base(key) == "secrets" {
			reply(http.StatusOK, map[string]any{"kind": "SecretList", "apiVersion": "v1", "items": f.list(key, r.URL.Query().Get("labelSelector"))})
		} else if found {
			reply(http.StatusOK, existing)
		} else {
			status(http.StatusNotFound, metav1.StatusReasonNotFound)
		}
	case http.MethodPost, http.MethodPut:
		obj := f.decode(body)
		if r.Method == http.MethodPost {
			key = path.Join(key, obj["metadata"].(map[string]any)["name"].(string))
			if _, exists := f.objects[key]; exists {
				status(http.StatusConflict, metav1.StatusReasonAlreadyExists)
				return
			}
		}
		if key == f.failPath {
			status(http.StatusForbidden, metav1.StatusReasonForbidden)
			return
		}
		f.objects[key] = obj
		reply(http.StatusOK, obj)
	case http.MethodPatch:
		f.objects[key] = f.patch(existing, body)
		reply(http.StatusOK, f.objects[key])
	case http.MethodDelete:
		if !found {
			status(http.StatusNotFound, metav1.StatusReasonNotFound)
			return
		}
		delete(f.objects, key)
		f.deleted = append(f.deleted, key)
		reply(http.StatusOK, metav1.Status{TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}, Status: "Success"})
	}
}

var discovery = func() map[string]any {
	resource := func(name, kind string, namespaced bool) metav1.APIResource {
		return metav1.APIResource{Name: name, Kind: kind, Namespaced: namespaced, Verbs: metav1.Verbs{"get", "list", "create", "patch", "delete"}}
	}
	group := func(name string) metav1.APIGroup {
		v := metav1.GroupVersionForDiscovery{GroupVersion: name + "/v1", Version: "v1"}
		return metav1.APIGroup{Name: name, Versions: []metav1.GroupVersionForDiscovery{v}, PreferredVersion: v}
	}
	list := func(groupVersion string, resources ...metav1.APIResource) metav1.APIResourceList {
		return metav1.APIResourceList{TypeMeta: metav1.TypeMeta{Kind: "APIResourceList"}, GroupVersion: groupVersion, APIResources: resources}
	}
	return map[string]any{
		"/version":      map[string]string{"major": "1", "minor": "33", "gitVersion": "v1.33.0"},
		"/api":          metav1.APIVersions{TypeMeta: metav1.TypeMeta{Kind: "APIVersions"}, Versions: []string{"v1"}},
		"/apis":         metav1.APIGroupList{TypeMeta: metav1.TypeMeta{Kind: "APIGroupList"}, Groups: []metav1.APIGroup{group("apps"), group("rbac.authorization.k8s.io")}},
		"/api/v1":       list("v1", resource("services", "Service", true), resource("serviceaccounts", "ServiceAccount", true), resource("namespaces", "Namespace", false)),
		"/apis/apps/v1": list("apps/v1", resource("deployments", "Deployment", true)),
		"/apis/rbac.authorization.k8s.io/v1": list("rbac.authorization.k8s.io/v1",
			resource("clusterroles", "ClusterRole", false), resource("clusterrolebindings", "ClusterRoleBinding", false)),
	}
}()

func (f *fakeCluster) list(collection, selector string) []any {
	want, err := labels.Parse(selector)
	f.check(err)
	items := []any{}
	for key, obj := range f.objects {
		set := labels.Set{}
		if got, ok := obj["metadata"].(map[string]any)["labels"].(map[string]any); ok {
			for k, v := range got {
				set[k] = fmt.Sprint(v)
			}
		}
		if path.Dir(key) == collection && want.Matches(set) {
			items = append(items, obj)
		}
	}
	return items
}

func (f *fakeCluster) check(err error) {
	if err != nil {
		f.t.Errorf("fake cluster: %v", err)
	}
}

func (f *fakeCluster) decode(body []byte) map[string]any {
	typed, gvk, err := scheme.Codecs.UniversalDeserializer().Decode(body, nil, nil)
	f.check(err)
	typed.GetObjectKind().SetGroupVersionKind(*gvk)
	data, err := json.Marshal(typed)
	f.check(err)
	obj := map[string]any{}
	f.check(json.Unmarshal(data, &obj))
	return obj
}

func (f *fakeCluster) patch(existing map[string]any, body []byte) map[string]any {
	original, err := json.Marshal(existing)
	f.check(err)
	typed, _, err := scheme.Codecs.UniversalDeserializer().Decode(original, nil, nil)
	f.check(err)
	patched, err := strategicpatch.StrategicMergePatch(original, body, typed)
	f.check(err)
	return f.decode(patched)
}

func (f *fakeCluster) snapshot() map[string]map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return maps.Clone(f.objects)
}

func (f *fakeCluster) releases() *storage.Storage {
	return storage.Init(driver.NewSecrets(f.client.KubeClient.CoreV1().Secrets("meshery")))
}

func (f *fakeCluster) release() *release.Release {
	f.t.Helper()
	rel, err := f.releases().Deployed("meshery")
	if err != nil {
		f.t.Fatalf("reading the meshery release: %v", err)
	}
	return rel
}

// setReleaseValue edits the stored release because Helm won't install non-map adapter values.
func (f *fakeCluster) setReleaseValue(name string, value any) {
	f.t.Helper()
	rel := f.release()
	rel.Config[name] = value
	if err := f.releases().Update(rel); err != nil {
		f.t.Fatalf("updating the meshery release: %v", err)
	}
}

// newFakeCluster also serves two versions of the Meshery chart from a local repository.
func newFakeCluster(t *testing.T) *fakeCluster {
	t.Helper()
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "none"))
	// TestFetchKubernetesVersion leaves a mocked default transport behind.
	previousTransport := http.DefaultTransport
	http.DefaultTransport = &http.Transport{}
	t.Cleanup(func() { http.DefaultTransport = previousTransport })
	f := &fakeCluster{t: t, objects: map[string]map[string]any{}}
	api := httptest.NewServer(f)
	t.Cleanup(api.Close)

	archives := t.TempDir()
	index := "apiVersion: v1\nentries:\n  meshery:\n"
	for _, version := range []string{newerChart, installedChart} {
		ch, err := loader.LoadDir("../../install/kubernetes/helm/meshery")
		if err != nil {
			t.Fatal(err)
		}
		ch.Metadata.Version = version
		// Without Cilium, like a chart that predates it.
		ch.Metadata.Dependencies = slices.DeleteFunc(ch.Metadata.Dependencies, func(d *chart.Dependency) bool { return d.Name == "meshery-cilium" })
		ch.SetDependencies(slices.DeleteFunc(ch.Dependencies(), func(c *chart.Chart) bool { return c.Name() == "meshery-cilium" })...)
		for _, file := range ch.Raw {
			if file.Name == chartutil.ValuesfileName {
				file.Data = bytes.Replace(file.Data, []byte("\nmeshery-cilium:"), []byte("\nleft-out:"), 1)
			}
		}
		file, err := chartutil.Save(ch, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		// MeshKit caches charts by file name, so the name must be unique.
		name := fmt.Sprintf("meshery-%s-%s", filepath.Base(filepath.Dir(archives)), filepath.Base(file))
		if err := os.Rename(file, filepath.Join(archives, name)); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(filepath.Join(os.TempDir(), name)) })
		index += fmt.Sprintf("  - {name: meshery, version: %s, urls: [%s]}\n", version, name)
	}
	if err := os.WriteFile(filepath.Join(archives, "index.yaml"), []byte(index), 0o600); err != nil {
		t.Fatal(err)
	}
	charts := httptest.NewServer(http.FileServer(http.Dir(archives)))
	t.Cleanup(charts.Close)
	previous := chartRepository
	chartRepository = charts.URL
	t.Cleanup(func() { chartRepository = previous })

	k8sContext := &models.K8sContext{
		Name: "in-cluster", Server: api.URL,
		Cluster: map[string]any{"name": "fake", "cluster": map[string]any{"server": api.URL}},
		Auth:    map[string]any{"name": "fake", "user": map[string]any{"token": "fake"}},
	}
	f.ctx = context.WithValue(context.Background(), models.AllKubeClusterKey, []*models.K8sContext{k8sContext})
	client, err := k8sContext.GenerateKubeHandler()
	if err != nil {
		t.Fatal(err)
	}
	f.client = client
	return f
}

func (f *fakeCluster) install() {
	f.t.Helper()
	err := f.client.ApplyHelmChart(meshkitkube.ApplyHelmChartConfig{
		Namespace: "meshery", ReleaseName: "meshery", CreateNamespace: true,
		ChartLocation: meshkitkube.HelmChartLocation{Repository: chartRepository, Chart: "meshery", Version: installedChart},
		OverrideValues: map[string]any{
			"env":            map[string]any{"MESHERY_SERVER_CALLBACK_URL": "https://meshery.example.com"},
			"service":        map[string]any{"type": "ClusterIP"},
			"meshery-istio":  map[string]any{"enabled": true, "replicaCount": 2},
			"meshery-consul": map[string]any{"enabled": true},
		},
	})
	if err != nil {
		f.t.Fatalf("installing Meshery: %v", err)
	}
}

func TestKubernetesAdapterChangeTouchesOnlyThatAdapter(t *testing.T) {
	istio := models.Adapter{Name: "meshery-istio", Location: "meshery-istio:10000"}
	linkerd := models.Adapter{Name: "meshery-linkerd", Location: "meshery-linkerd:10001"}
	for _, tc := range []struct {
		name        string
		deploy      bool
		adapter     models.Adapter
		changed     string
		wantValues  map[string]any
		wantTracked []models.Adapter
	}{
		{
			name: "deploy", deploy: true, adapter: linkerd, changed: linkerdPath,
			wantValues: map[string]any{"enabled": true}, wantTracked: []models.Adapter{istio, linkerd},
		},
		{
			name: "undeploy", adapter: istio, changed: istioPath,
			wantValues: map[string]any{"enabled": false, "replicaCount": float64(2)}, wantTracked: []models.Adapter{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cluster := newFakeCluster(t)
			cluster.install()
			before, wantConfig := cluster.snapshot(), cluster.release().Config
			wantConfig[tc.adapter.Name] = tc.wantValues

			// Consul is deployed but not tracked.
			tracker := NewAdaptersTracker(nil)
			tracker.AddAdapter(cluster.ctx, istio)
			change := tracker.undeployAdapter
			if tc.deploy {
				change = tracker.deployAdapter
			}
			if err := change(cluster.ctx, tc.adapter, "kubernetes"); err != nil {
				t.Errorf("changing the adapter: %v", err)
			}

			after := cluster.snapshot()
			if _, running := after[tc.changed]; running != tc.deploy {
				t.Errorf("%s running = %t, want %t", tc.adapter.Name, running, tc.deploy)
			}
			for key, obj := range before {
				// Helm adds a release secret per revision.
				if strings.Contains(key, tc.adapter.Name) || strings.Contains(key, "/secrets/") {
					continue
				}
				if !reflect.DeepEqual(after[key], obj) {
					t.Errorf("%s is gone or different", key)
				}
			}
			for _, key := range cluster.deleted {
				if !strings.Contains(key, tc.adapter.Name) {
					t.Errorf("%s was deleted", key)
				}
			}
			if t.Failed() {
				return
			}
			rel := cluster.release()
			if !reflect.DeepEqual(rel.Config, wantConfig) {
				t.Errorf("release values = %v, want %v", rel.Config, wantConfig)
			}
			if got := rel.Chart.Metadata.Version; got != installedChart {
				t.Errorf("chart version = %s, want %s", got, installedChart)
			}
			assertAdaptersEqual(t, tracker.GetAdapters(cluster.ctx), tc.wantTracked)
		})
	}
}

func TestKubernetesAdapterChangeFailures(t *testing.T) {
	for _, tc := range []struct {
		name      string
		adapter   string
		noRelease bool
		context   string
		value     any
		failPath  string
		wantErr   string
	}{
		{name: "no release", adapter: "meshery-linkerd", noRelease: true, wantErr: `reading release "meshery" from Helm's Secrets storage`},
		{name: "no in-cluster context", adapter: "meshery-linkerd", context: "other", wantErr: "no in-cluster context found"},
		{name: "adapter values are not a map", adapter: "meshery-linkerd", value: true, wantErr: `values for "meshery-linkerd" are bool, not a map`},
		{name: "unknown adapter", adapter: "meshery-nginx", wantErr: `"meshery-nginx" is not an adapter`},
		{name: "adapter missing from the installed chart", adapter: "meshery-cilium", wantErr: `"meshery-cilium" is not an adapter`},
		{name: "chart value that is not an adapter", adapter: "ingress", wantErr: `"ingress" is not an adapter`},
		{name: "failed upgrade", adapter: "meshery-linkerd", failPath: linkerdPath, wantErr: "Forbidden"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cluster := newFakeCluster(t)
			if !tc.noRelease {
				cluster.install()
			}
			if tc.value != nil {
				cluster.setReleaseValue(tc.adapter, tc.value)
			}
			if tc.context != "" {
				cluster.ctx = context.WithValue(cluster.ctx, models.AllKubeClusterKey, []*models.K8sContext{{Name: tc.context}})
			}
			cluster.failPath = tc.failPath
			before := cluster.snapshot()
			adapter := models.Adapter{Name: tc.adapter, Location: tc.adapter + ":10001"}
			tracked := models.Adapter{Name: "meshery-istio", Location: "meshery-istio:10000"}
			tracker := NewAdaptersTracker(nil)
			tracker.AddAdapter(cluster.ctx, tracked)

			err := tracker.deployAdapter(cluster.ctx, adapter, "kubernetes")
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("deploy error = %v, want %q", err, tc.wantErr)
			}
			assertAdaptersEqual(t, tracker.GetAdapters(cluster.ctx), []models.Adapter{tracked})

			if tc.failPath == "" {
				tracker.AddAdapter(cluster.ctx, adapter)
				err = tracker.undeployAdapter(cluster.ctx, adapter, "kubernetes")
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("undeploy error = %v, want %q", err, tc.wantErr)
				}
				assertAdaptersEqual(t, tracker.GetAdapters(cluster.ctx), []models.Adapter{tracked, adapter})
				if !reflect.DeepEqual(cluster.snapshot(), before) {
					t.Error("the cluster was changed")
				}
			}
		})
	}
}

func TestKubernetesAdapterNullValues(t *testing.T) {
	cluster := newFakeCluster(t)
	cluster.install()
	cluster.setReleaseValue("meshery-linkerd", nil)
	linkerd := models.Adapter{Name: "meshery-linkerd", Location: "meshery-linkerd:10001"}
	if err := NewAdaptersTracker(nil).deployAdapter(cluster.ctx, linkerd, "kubernetes"); err != nil {
		t.Fatal(err)
	}
	if got, want := cluster.release().Config["meshery-linkerd"], (map[string]any{"enabled": true}); !reflect.DeepEqual(got, want) {
		t.Errorf("linkerd values = %v, want %v", got, want)
	}
}

func TestKubernetesAdapterChangesAtTheSameTime(t *testing.T) {
	cluster := newFakeCluster(t)
	cluster.install()
	tracker := NewAdaptersTracker(nil)
	var wg sync.WaitGroup
	wg.Go(func() {
		if err := tracker.deployAdapter(cluster.ctx, models.Adapter{Name: "meshery-linkerd", Location: "10001"}, "kubernetes"); err != nil {
			t.Errorf("deploying linkerd: %v", err)
		}
	})
	wg.Go(func() {
		if err := tracker.undeployAdapter(cluster.ctx, models.Adapter{Name: "meshery-istio", Location: "10000"}, "kubernetes"); err != nil {
			t.Errorf("undeploying istio: %v", err)
		}
	})
	wg.Wait()

	objects := cluster.snapshot()
	for key, want := range map[string]bool{linkerdPath: true, istioPath: false, consulPath: true, serverPath: true} {
		if _, running := objects[key]; running != want {
			t.Errorf("%s running = %t, want %t", key, running, want)
		}
	}
}

func TestKubernetesAdapterTrackerMatchesRelease(t *testing.T) {
	cluster := newFakeCluster(t)
	cluster.install()
	linkerd := models.Adapter{Name: "meshery-linkerd", Location: "meshery-linkerd:10001"}
	tracker := NewAdaptersTracker(nil)
	running := func() bool {
		_, ok := cluster.snapshot()[linkerdPath]
		return ok
	}
	becomes := func(want bool, within time.Duration) bool {
		for deadline := time.Now().Add(within); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
			if running() == want {
				return true
			}
		}
		return false
	}
	var wg sync.WaitGroup
	start := func(change func(context.Context, models.Adapter, string) error) {
		wg.Go(func() {
			if err := change(cluster.ctx, linkerd, "kubernetes"); err != nil {
				t.Errorf("changing linkerd: %v", err)
			}
		})
	}

	// Holding adaptersLock pauses deploy between its upgrade and its tracker update.
	tracker.adaptersLock.Lock()
	start(tracker.deployAdapter)
	deployed := becomes(true, 10*time.Second)
	start(tracker.undeployAdapter)
	undeployedEarly := becomes(false, time.Second)
	tracker.adaptersLock.Unlock()
	wg.Wait()

	if !deployed {
		t.Fatal("linkerd was not deployed")
	}
	if undeployedEarly {
		t.Error("undeploy changed the release before deploy had updated the tracker")
	}
	if tracked := len(tracker.GetAdapters(cluster.ctx)) == 1; tracked != running() {
		t.Errorf("linkerd tracked = %t, running = %t", tracked, running())
	}
}
