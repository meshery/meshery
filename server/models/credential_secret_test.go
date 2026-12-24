package models

import (
	"reflect"
	"testing"
)

// The shapes below are the ones read-only production inspection found on
// layer5io/meshery-cloud issue #5918: ~36.9k Kubernetes credentials shaped
// {auth, cluster}, ~154 shaped {secret: "<string>"}, and 8 double-nested
// {credentialName, secret: {...}} rows written by Meshery UI's credential form.
// The canonical shape is what meshery/schemas declares and what Cloud is moving
// to. All four have to keep resolving.

func TestCredentialPayload(t *testing.T) {
	tests := []struct {
		name   string
		secret map[string]interface{}
		want   map[string]interface{}
	}{
		{
			name:   "canonical prometheus payload is the secret map itself",
			secret: map[string]interface{}{"prometheusURL": "https://prom.example"},
			want:   map[string]interface{}{"prometheusURL": "https://prom.example"},
		},
		{
			name: "canonical kubernetes payload is the secret map itself",
			secret: map[string]interface{}{
				"clusterName":      "cluster-a",
				"clusterServerURL": "https://k8s.example",
				"auth":             map[string]interface{}{"clusterToken": "tok"},
			},
			want: map[string]interface{}{
				"clusterName":      "cluster-a",
				"clusterServerURL": "https://k8s.example",
				"auth":             map[string]interface{}{"clusterToken": "tok"},
			},
		},
		{
			name: "stored kubernetes shape is the secret map itself",
			secret: map[string]interface{}{
				"auth":    map[string]interface{}{"clusterToken": "tok"},
				"cluster": map[string]interface{}{"server": "https://k8s.example"},
			},
			want: map[string]interface{}{
				"auth":    map[string]interface{}{"clusterToken": "tok"},
				"cluster": map[string]interface{}{"server": "https://k8s.example"},
			},
		},
		{
			name: "legacy double-nested payload is unwrapped",
			secret: map[string]interface{}{
				"credentialName": "kube-cred",
				"secret": map[string]interface{}{
					"auth":    map[string]interface{}{"clusterToken": "tok"},
					"cluster": map[string]interface{}{"server": "https://k8s.example"},
				},
			},
			want: map[string]interface{}{
				"auth":    map[string]interface{}{"clusterToken": "tok"},
				"cluster": map[string]interface{}{"server": "https://k8s.example"},
			},
		},
		{
			name: "legacy double-nested payload keyed by name is unwrapped",
			secret: map[string]interface{}{
				"name":   "kube-cred",
				"secret": map[string]interface{}{"auth": map[string]interface{}{"clusterToken": "tok"}},
			},
			want: map[string]interface{}{"auth": map[string]interface{}{"clusterToken": "tok"}},
		},
		{
			name:   "legacy string shape carries no object payload",
			secret: map[string]interface{}{"secret": "super-secret"},
			want:   nil,
		},
		{
			name: "a payload carrying its own secret field is not unwrapped",
			secret: map[string]interface{}{
				"grafanaURL": "https://grafana.example",
				"secret":     map[string]interface{}{"nested": "value"},
			},
			want: map[string]interface{}{
				"grafanaURL": "https://grafana.example",
				"secret":     map[string]interface{}{"nested": "value"},
			},
		},
		{
			name:   "nil secret",
			secret: nil,
			want:   nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CredentialPayload(tt.secret)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("CredentialPayload() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestCredentialAuthSecret(t *testing.T) {
	tests := []struct {
		name   string
		secret map[string]interface{}
		want   string
	}{
		{
			name:   "legacy string shape",
			secret: map[string]interface{}{"secret": "super-secret"},
			want:   "super-secret",
		},
		{
			name:   "legacy string shape alongside a credential name",
			secret: map[string]interface{}{"credentialName": "prom-token", "secret": "super-secret"},
			want:   "super-secret",
		},
		{
			name: "canonical grafana payload",
			secret: map[string]interface{}{
				"grafanaURL":    "https://grafana.example",
				"grafanaAPIKey": "canonical-key",
			},
			want: "canonical-key",
		},
		{
			name: "legacy double-nested grafana payload",
			secret: map[string]interface{}{
				"credentialName": "grafana-cred",
				"secret": map[string]interface{}{
					"grafanaURL":    "https://grafana.example",
					"grafanaAPIKey": "nested-key",
				},
			},
			want: "nested-key",
		},
		{
			name:   "canonical prometheus payload is anonymous",
			secret: map[string]interface{}{"prometheusURL": "https://prom.example"},
			want:   "",
		},
		{
			name: "kubernetes payload carries no string auth material",
			secret: map[string]interface{}{
				"auth":    map[string]interface{}{"clusterToken": "tok"},
				"cluster": map[string]interface{}{"server": "https://k8s.example"},
			},
			want: "",
		},
		{
			name: "canonical field wins over a sibling legacy secret string",
			secret: map[string]interface{}{
				"grafanaAPIKey": "canonical-key",
				"secret":        "legacy-key",
			},
			want: "canonical-key",
		},
		{
			name:   "nil secret",
			secret: nil,
			want:   "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CredentialAuthSecret(tt.secret); got != tt.want {
				t.Fatalf("CredentialAuthSecret() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMergeCredentialSecrets(t *testing.T) {
	t.Run("explicit canonical Grafana clear removes legacy secret fallback", func(t *testing.T) {
		tests := []struct {
			name     string
			existing map[string]interface{}
			incoming map[string]interface{}
		}{
			{
				name: "empty canonical key drops stored legacy secret",
				existing: map[string]interface{}{
					"grafanaURL": "https://grafana.example.com",
					"secret":     "old-token",
				},
				incoming: map[string]interface{}{
					"grafanaAPIKey": "",
				},
			},
			{
				name: "null canonical key drops stored legacy secret",
				existing: map[string]interface{}{
					"grafanaURL": "https://grafana.example.com",
					"secret":     "old-token",
				},
				incoming: map[string]interface{}{
					"grafanaAPIKey": nil,
				},
			},
			{
				name: "empty canonical key drops incoming legacy secret alongside existing canonical key",
				existing: map[string]interface{}{
					"grafanaURL":    "https://grafana.example.com",
					"grafanaAPIKey": "old-key",
				},
				incoming: map[string]interface{}{
					"grafanaAPIKey": "",
					"secret":        "old-token",
				},
			},
			{
				name: "empty canonical key drops stored and incoming legacy secret",
				existing: map[string]interface{}{
					"grafanaURL": "https://grafana.example.com",
					"secret":     "old-token",
				},
				incoming: map[string]interface{}{
					"grafanaAPIKey": "",
					"secret":        "old-token",
				},
			},
			{
				name: "null canonical key drops stored and incoming legacy secret",
				existing: map[string]interface{}{
					"grafanaURL": "https://grafana.example.com",
					"secret":     "old-token",
				},
				incoming: map[string]interface{}{
					"grafanaAPIKey": nil,
					"secret":        "old-token",
				},
			},
			{
				name: "empty legacy wrapper clears canonical key and drops stored legacy secret",
				existing: map[string]interface{}{
					"grafanaAPIKey": "old-key",
					"secret":        "old-token",
				},
				incoming: map[string]interface{}{
					"secret": "",
				},
			},
			{
				name: "mixed empty legacy secret clears canonical key and drops stored legacy secret",
				existing: map[string]interface{}{
					"grafanaAPIKey": "old-key",
					"secret":        "old-token",
				},
				incoming: map[string]interface{}{
					"grafanaURL": "https://grafana.example.com",
					"secret":     "",
				},
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got, _ := mergeCredentialSecretsForType("grafana", tt.existing, tt.incoming)
				if auth := CredentialAuthSecret(got); auth != "" {
					t.Fatalf("CredentialAuthSecret() = %q, want empty after canonical clear; result: %#v", auth, got)
				}
				if _, exists := got["secret"]; exists {
					t.Fatalf("merged credential retained legacy secret fallback: %#v", got)
				}
			})
		}
	})
	t.Run("explicit canonical Grafana key overrides legacy secret and wrapper fields", func(t *testing.T) {
		tests := []struct {
			name     string
			existing map[string]interface{}
			incoming map[string]interface{}
			want     map[string]interface{}
		}{
			{
				name: "canonical replacement removes stored legacy secret",
				existing: map[string]interface{}{
					"grafanaURL": "https://grafana.example.com",
					"secret":     "old-token",
				},
				incoming: map[string]interface{}{
					"grafanaAPIKey": "new-key",
				},
				want: map[string]interface{}{
					"grafanaURL":    "https://grafana.example.com",
					"grafanaAPIKey": "new-key",
				},
			},
			{
				name: "canonical replacement ignores incoming legacy wrapper fields",
				existing: map[string]interface{}{
					"grafanaURL": "https://grafana.example.com",
					"secret":     "old-token",
				},
				incoming: map[string]interface{}{
					"grafanaAPIKey":  "new-key",
					"secret":         "stale-token",
					"credentialName": "legacy-grafana",
					"name":           "legacy-grafana",
				},
				want: map[string]interface{}{
					"grafanaURL":    "https://grafana.example.com",
					"grafanaAPIKey": "new-key",
				},
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got, _ := mergeCredentialSecretsForType("grafana", tt.existing, tt.incoming)
				if !reflect.DeepEqual(got, tt.want) {
					t.Fatalf("mergeCredentialSecretsForType() = %#v, want %#v", got, tt.want)
				}
			})
		}
	})
	t.Run("does not persist legacy wrapper metadata during mixed Grafana replacement", func(t *testing.T) {
		existing := map[string]interface{}{
			"credentialName": "legacy-grafana",
			"secret":         "old-token",
		}
		incoming := map[string]interface{}{
			"credentialName": "legacy-grafana",
			"name":           "legacy-grafana",
			"secret":         "new-token",
			"grafanaURL":     "https://grafana.example.com",
		}

		got, _ := mergeCredentialSecretsForType("grafana", existing, incoming)
		for _, key := range []string{"credentialName", "name"} {
			if _, exists := got[key]; exists {
				t.Errorf("merged credential retained legacy wrapper metadata %q: %#v", key, got)
			}
		}
		if auth := CredentialAuthSecret(got); auth != "new-token" {
			t.Errorf("CredentialAuthSecret() = %q, want %q; result: %#v", auth, "new-token", got)
		}
	})
	t.Run("clears migrated Grafana auth when incoming legacy secret is null", func(t *testing.T) {
		existing := map[string]interface{}{
			"credentialName": "legacy-grafana",
			"secret":         "old-token",
		}
		incoming := map[string]interface{}{
			"secret": nil,
		}

		got, _ := mergeCredentialSecretsForType("grafana", existing, incoming)
		if auth := CredentialAuthSecret(got); auth != "" {
			t.Fatalf("CredentialAuthSecret() = %q, want empty after null clear; result: %#v", auth, got)
		}
	})
	t.Run("preserves omitted top-level and nested secret keys and updates provided ones", func(t *testing.T) {
		existing := map[string]interface{}{
			"clusterName":      "prod",
			"clusterServerURL": "https://old.example",
			"auth": map[string]interface{}{
				"clusterUserName":                 "admin",
				"clusterToken":                    "stored-token",
				"clusterClientCertificateData":    "stored-cert",
				"clusterCertificateAuthorityData": "stored-ca",
			},
		}
		incoming := map[string]interface{}{
			"clusterServerURL": "https://new.example",
			"auth": map[string]interface{}{
				"clusterUserName": "new-admin",
			},
		}

		got := MergeCredentialSecrets(existing, incoming)
		want := map[string]interface{}{
			"clusterName":      "prod",
			"clusterServerURL": "https://new.example",
			"auth": map[string]interface{}{
				"clusterUserName":                 "new-admin",
				"clusterToken":                    "stored-token",
				"clusterClientCertificateData":    "stored-cert",
				"clusterCertificateAuthorityData": "stored-ca",
			},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("MergeCredentialSecrets() = %#v, want %#v", got, want)
		}
		// Must not mutate caller's existing map.
		if existing["clusterServerURL"] != "https://old.example" {
			t.Fatalf("existing map mutated: %#v", existing)
		}
	})

	t.Run("overwrites secret value when explicitly provided and handles nil maps", func(t *testing.T) {
		got := MergeCredentialSecrets(
			map[string]interface{}{"grafanaURL": "https://g", "grafanaAPIKey": "old"},
			map[string]interface{}{"grafanaAPIKey": "new"},
		)
		want := map[string]interface{}{"grafanaURL": "https://g", "grafanaAPIKey": "new"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %#v, want %#v", got, want)
		}
		if MergeCredentialSecrets(nil, nil) != nil {
			t.Fatalf("expected nil when both maps are nil")
		}
	})

	t.Run("normalizes legacy-wrapped stored secret before merging canonical root updates", func(t *testing.T) {
		existing := map[string]interface{}{
			"credentialName": "legacy-grafana",
			"secret": map[string]interface{}{
				"grafanaURL":    "https://old.grafana.example",
				"grafanaAPIKey": "stored-api-key",
			},
		}
		incoming := map[string]interface{}{
			"grafanaURL": "https://new.grafana.example",
		}

		got := MergeCredentialSecrets(existing, incoming)
		want := map[string]interface{}{
			"grafanaURL":    "https://new.grafana.example",
			"grafanaAPIKey": "stored-api-key",
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("MergeCredentialSecrets() = %#v, want %#v", got, want)
		}
		if auth := CredentialAuthSecret(got); auth != "stored-api-key" {
			t.Fatalf("CredentialAuthSecret() = %q, want %q", auth, "stored-api-key")
		}
	})

	t.Run("rotates canonical auth key when incoming uses legacy string shape", func(t *testing.T) {
		existing := map[string]interface{}{
			"grafanaURL":    "https://grafana.example",
			"grafanaAPIKey": "old-api-key",
		}
		incoming := map[string]interface{}{
			"secret": "rotated-api-key",
		}

		got := MergeCredentialSecrets(existing, incoming)
		want := map[string]interface{}{
			"grafanaURL":    "https://grafana.example",
			"grafanaAPIKey": "rotated-api-key",
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("MergeCredentialSecrets() = %#v, want %#v", got, want)
		}
		if auth := CredentialAuthSecret(got); auth != "rotated-api-key" {
			t.Fatalf("CredentialAuthSecret() = %q, want %q", auth, "rotated-api-key")
		}
	})

	t.Run("migrates grafana legacy string wrapper when canonical auth is supplied", func(t *testing.T) {
		existing := map[string]interface{}{
			"credentialName": "legacy-grafana",
			"secret":         "old-tok",
		}
		incoming := map[string]interface{}{
			"grafanaAPIKey": "new-tok",
		}

		got, _ := mergeCredentialSecretsForType("grafana", existing, incoming)
		want := map[string]interface{}{
			"grafanaAPIKey": "new-tok",
		}

		if !reflect.DeepEqual(got, want) {
			t.Fatalf("mergeCredentialSecretsForType() = %#v, want %#v", got, want)
		}
	})

	t.Run("migrates grafana legacy string wrapper when canonical auth is omitted", func(t *testing.T) {
		existing := map[string]interface{}{
			"credentialName": "legacy-grafana",
			"secret":         "old-tok",
		}
		incoming := map[string]interface{}{
			"grafanaURL": "https://grafana.example",
		}

		got, _ := mergeCredentialSecretsForType("Grafana", existing, incoming)
		want := map[string]interface{}{
			"grafanaURL":    "https://grafana.example",
			"grafanaAPIKey": "old-tok",
		}

		if !reflect.DeepEqual(got, want) {
			t.Fatalf("mergeCredentialSecretsForType() = %#v, want %#v", got, want)
		}
	})

	t.Run("strips empty grafana legacy string wrapper to empty map", func(t *testing.T) {
		existing := map[string]interface{}{
			"credentialName": "legacy-grafana",
			"secret":         "",
		}

		got, _ := mergeCredentialSecretsForType("grafana", existing, map[string]interface{}{})
		want := map[string]interface{}{}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("mergeCredentialSecretsForType() = %#v, want %#v", got, want)
		}
	})

	t.Run("leaves non-grafana and untyped legacy string wrappers intact", func(t *testing.T) {
		existing := map[string]interface{}{
			"credentialName": "prom-cred",
			"secret":         "user:pass",
		}
		incoming := map[string]interface{}{
			"prometheusURL": "https://prom.example",
		}
		want := map[string]interface{}{
			"credentialName": "prom-cred",
			"secret":         "user:pass",
			"prometheusURL":  "https://prom.example",
		}

		if got, _ := mergeCredentialSecretsForType("prometheus", existing, incoming); !reflect.DeepEqual(got, want) {
			t.Fatalf("mergeCredentialSecretsForType(prometheus) = %#v, want %#v", got, want)
		}
		if got := MergeCredentialSecrets(existing, incoming); !reflect.DeepEqual(got, want) {
			t.Fatalf("MergeCredentialSecrets() = %#v, want %#v", got, want)
		}
		if auth := CredentialAuthSecret(want); auth != "user:pass" {
			t.Fatalf("CredentialAuthSecret() = %q, want %q", auth, "user:pass")
		}
	})

	t.Run("does not migrate nested secret string in grafana credential", func(t *testing.T) {
		existing := map[string]interface{}{
			"auth": map[string]interface{}{
				"secret": "nested-tok",
			},
		}
		incoming := map[string]interface{}{
			"auth": map[string]interface{}{
				"label": "primary",
			},
		}

		got, _ := mergeCredentialSecretsForType("grafana", existing, incoming)
		want := map[string]interface{}{
			"auth": map[string]interface{}{
				"secret": "nested-tok",
				"label":  "primary",
			},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("mergeCredentialSecretsForType() = %#v, want %#v", got, want)
		}
	})

	t.Run("reports legacy string migration only when a non-empty wrapper is migrated", func(t *testing.T) {
		tests := []struct {
			name           string
			credentialType string
			existing       map[string]interface{}
			incoming       map[string]interface{}
			wantMigrated   bool
			want           map[string]interface{}
		}{
			{
				name:           "grafana non-empty legacy string with canonical update",
				credentialType: "grafana",
				existing:       map[string]interface{}{"credentialName": "legacy-grafana", "secret": "old-tok"},
				incoming:       map[string]interface{}{"grafanaURL": "https://grafana.example"},
				wantMigrated:   true,
				want:           map[string]interface{}{"grafanaAPIKey": "old-tok", "grafanaURL": "https://grafana.example"},
			},
			{
				name:           "grafana non-empty legacy string rotated by legacy incoming string",
				credentialType: "grafana",
				existing:       map[string]interface{}{"credentialName": "legacy-grafana", "secret": "old-tok"},
				incoming:       map[string]interface{}{"secret": "new-tok"},
				wantMigrated:   true,
				want:           map[string]interface{}{"grafanaAPIKey": "new-tok"},
			},
			{
				name:           "grafana empty legacy string is cleared without migration log",
				credentialType: "grafana",
				existing:       map[string]interface{}{"credentialName": "legacy-grafana", "secret": ""},
				incoming:       map[string]interface{}{},
				wantMigrated:   false,
				want:           map[string]interface{}{},
			},
			{
				name:           "prometheus legacy string is not migrated",
				credentialType: "prometheus",
				existing:       map[string]interface{}{"credentialName": "legacy-prom", "secret": "user:pass"},
				incoming:       map[string]interface{}{},
				wantMigrated:   false,
				want:           map[string]interface{}{"credentialName": "legacy-prom", "secret": "user:pass"},
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got, migrated := mergeCredentialSecretsForType(tt.credentialType, tt.existing, tt.incoming)
				if migrated != tt.wantMigrated {
					t.Fatalf("migrated = %v, want %v", migrated, tt.wantMigrated)
				}
				if !reflect.DeepEqual(got, tt.want) {
					t.Fatalf("got = %#v, want %#v", got, tt.want)
				}
			})
		}
	})

	t.Run("canonicalizes Grafana legacy replacement without existing canonical key", func(t *testing.T) {
		tests := []struct {
			name     string
			existing map[string]interface{}
			incoming map[string]interface{}
			want     map[string]interface{}
		}{
			{
				name: "URL-only credential receives non-empty legacy replacement",
				existing: map[string]interface{}{
					"grafanaURL": "https://grafana.example.com",
				},
				incoming: map[string]interface{}{
					"secret":         "new-token",
					"credentialName": "legacy-grafana",
					"name":           "legacy-grafana",
				},
				want: map[string]interface{}{
					"grafanaURL":    "https://grafana.example.com",
					"grafanaAPIKey": "new-token",
				},
			},
			{
				name: "URL-only credential receives empty legacy replacement",
				existing: map[string]interface{}{
					"grafanaURL": "https://grafana.example.com",
				},
				incoming: map[string]interface{}{
					"secret": "",
				},
				want: map[string]interface{}{
					"grafanaURL": "https://grafana.example.com",
				},
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got, _ := mergeCredentialSecretsForType("grafana", tt.existing, tt.incoming)
				if !reflect.DeepEqual(got, tt.want) {
					t.Fatalf("mergeCredentialSecretsForType() = %#v, want %#v", got, tt.want)
				}
			})
		}
	})
	t.Run("mixed legacy replacement updates canonical Grafana auth", func(t *testing.T) {
		existing := map[string]interface{}{
			"credentialName": "legacy-grafana",
			"secret":         "old-token",
		}
		incoming := map[string]interface{}{
			"grafanaURL": "https://g.example",
			"secret":     "new-token",
		}

		got, _ := mergeCredentialSecretsForType("grafana", existing, incoming)
		want := map[string]interface{}{
			"grafanaURL":    "https://g.example",
			"grafanaAPIKey": "new-token",
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("mergeCredentialSecretsForType() = %#v, want %#v", got, want)
		}
		if _, exists := got["secret"]; exists {
			t.Fatalf("legacy secret key remains after replacement: %#v", got)
		}
		if auth := CredentialAuthSecret(got); auth != "new-token" {
			t.Fatalf("CredentialAuthSecret() = %q, want %q", auth, "new-token")
		}
	})

	t.Run("replacement canonicalizes empty legacy Grafana auth", func(t *testing.T) {
		existing := map[string]interface{}{
			"credentialName": "legacy-grafana",
			"secret":         "",
		}
		tests := []struct {
			name     string
			incoming map[string]interface{}
			want     map[string]interface{}
			wantAuth string
		}{
			{
				name:     "bare legacy string replacement",
				incoming: map[string]interface{}{"secret": "new-token"},
				want:     map[string]interface{}{"grafanaAPIKey": "new-token"},
				wantAuth: "new-token",
			},
			{
				name:     "wrapped credentialName replacement",
				incoming: map[string]interface{}{"credentialName": "legacy-grafana", "secret": "new-token"},
				want:     map[string]interface{}{"grafanaAPIKey": "new-token"},
				wantAuth: "new-token",
			},
			{
				name:     "wrapped name replacement",
				incoming: map[string]interface{}{"name": "legacy-grafana", "secret": "new-token"},
				want:     map[string]interface{}{"grafanaAPIKey": "new-token"},
				wantAuth: "new-token",
			},
			{
				name:     "mixed canonical and legacy string replacement",
				incoming: map[string]interface{}{"grafanaURL": "https://g.example", "secret": "new-token"},
				want:     map[string]interface{}{"grafanaURL": "https://g.example", "grafanaAPIKey": "new-token"},
				wantAuth: "new-token",
			},
			{
				name:     "bare empty secret clears wrapper",
				incoming: map[string]interface{}{"secret": ""},
				want:     map[string]interface{}{},
				wantAuth: "",
			},
			{
				name:     "wrapped credentialName empty secret clears wrapper",
				incoming: map[string]interface{}{"credentialName": "legacy-grafana", "secret": ""},
				want:     map[string]interface{}{},
				wantAuth: "",
			},
			{
				name:     "wrapped name empty secret clears wrapper",
				incoming: map[string]interface{}{"name": "legacy-grafana", "secret": ""},
				want:     map[string]interface{}{},
				wantAuth: "",
			},
			{
				name:     "mixed canonical and empty secret drops secret without blank key",
				incoming: map[string]interface{}{"grafanaURL": "https://g.example", "secret": ""},
				want:     map[string]interface{}{"grafanaURL": "https://g.example"},
				wantAuth: "",
			},
			{
				name:     "bare null secret clears wrapper",
				incoming: map[string]interface{}{"secret": nil},
				want:     map[string]interface{}{},
				wantAuth: "",
			},
			{
				name:     "wrapped credentialName null secret clears wrapper",
				incoming: map[string]interface{}{"credentialName": "legacy-grafana", "secret": nil},
				want:     map[string]interface{}{},
				wantAuth: "",
			},
			{
				name:     "wrapped name null secret clears wrapper",
				incoming: map[string]interface{}{"name": "legacy-grafana", "secret": nil},
				want:     map[string]interface{}{},
				wantAuth: "",
			},
			{
				name:     "mixed canonical and null secret drops secret without blank key",
				incoming: map[string]interface{}{"grafanaURL": "https://g.example", "secret": nil},
				want:     map[string]interface{}{"grafanaURL": "https://g.example"},
				wantAuth: "",
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got, migrated := mergeCredentialSecretsForType("grafana", existing, tt.incoming)
				if migrated {
					t.Fatalf("migrated = true, want false")
				}
				if !reflect.DeepEqual(got, tt.want) {
					t.Fatalf("mergeCredentialSecretsForType() = %#v, want %#v", got, tt.want)
				}
				if auth := CredentialAuthSecret(got); auth != tt.wantAuth {
					t.Fatalf("CredentialAuthSecret() = %q, want %q", auth, tt.wantAuth)
				}
			})
		}
	})

}
