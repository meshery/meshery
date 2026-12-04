package helpers

import (
	"context"
	"testing"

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

func TestExtractAdapterPort(t *testing.T) {
	tests := []struct {
		name     string
		location string
		wantPort string
		wantErr  bool
	}{
		{name: "host and port", location: "meshery-istio:10000", wantPort: "10000"},
		{name: "scheme host and port", location: "http://meshery-istio:10000", wantPort: "10000"},
		{name: "ipv6 host and port", location: "[::1]:10000", wantPort: "10000"},
		{name: "bare port", location: "10000", wantPort: "10000"},
		{name: "leading-zero bare port", location: "010000", wantPort: "10000"},
		{name: "leading-zero host and port", location: "meshery-istio:010000", wantPort: "10000"},
		{name: "padded host and port", location: "  meshery-istio:10001  ", wantPort: "10001"},
		{name: "empty location", location: "", wantErr: true},
		{name: "portless hostname", location: "meshery-istio", wantErr: true},
		{name: "scheme without port", location: "http://meshery-istio", wantErr: true},
		{name: "non-numeric port", location: "meshery-istio:abc", wantErr: true},
		{name: "out-of-range port", location: "meshery-istio:70000", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := extractAdapterPort(tc.location)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got port %q", tc.location, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tc.location, err)
			}
			if got != tc.wantPort {
				t.Fatalf("extractAdapterPort(%q) = %q, want %q", tc.location, got, tc.wantPort)
			}
		})
	}
}
