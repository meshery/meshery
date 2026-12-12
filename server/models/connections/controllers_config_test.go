package connections

import (
	"testing"

	"github.com/meshery/schemas/models/core"
	controllersconfig "github.com/meshery/schemas/models/v1alpha1/controllers_config"
)

func boolPtr(v bool) *bool    { return &v }
func intPtr(v int) *int       { return &v }
func strPtr(v string) *string { return &v }
func modePtr(v controllersconfig.MesheryOperatorConfigDeploymentMode) *controllersconfig.MesheryOperatorConfigDeploymentMode {
	return &v
}

func TestResolveControllersConfigPrecedence(t *testing.T) {
	serverDefault := &controllersconfig.MesheryControllersConfig{
		Operator: &controllersconfig.MesheryOperatorConfig{
			DeploymentMode: modePtr(controllersconfig.Operator),
		},
		Meshsync: &controllersconfig.MeshSyncConfig{
			Replicas:      intPtr(3),
			RedactSecrets: boolPtr(true),
			Version:       strPtr("v1.0.2"),
		},
		Broker: &controllersconfig.MesheryBrokerConfig{
			Replicas: intPtr(3),
		},
	}
	override := &controllersconfig.MesheryControllersConfig{
		Meshsync: &controllersconfig.MeshSyncConfig{
			Replicas: intPtr(5),
		},
	}

	merged, effective := ResolveControllersConfig(override, serverDefault)

	// Override wins for the field it sets.
	if merged.Meshsync == nil || merged.Meshsync.Replicas == nil || *merged.Meshsync.Replicas != 5 {
		t.Fatalf("expected merged meshsync.replicas=5 (override), got %+v", merged.Meshsync)
	}
	// Server default fills fields the override leaves unset.
	if merged.Meshsync.RedactSecrets == nil || !*merged.Meshsync.RedactSecrets {
		t.Fatalf("expected merged meshsync.redactSecrets=true (server default), got %+v", merged.Meshsync.RedactSecrets)
	}
	if merged.Meshsync.Version == nil || *merged.Meshsync.Version != "v1.0.2" {
		t.Fatalf("expected merged meshsync.version=v1.0.2 (server default), got %+v", merged.Meshsync.Version)
	}
	if merged.Operator == nil || merged.Operator.DeploymentMode == nil || *merged.Operator.DeploymentMode != controllersconfig.Operator {
		t.Fatalf("expected merged operator.deploymentMode=operator (server default), got %+v", merged.Operator)
	}
	// Fields no layer set stay unset in merged (nothing to propagate).
	if merged.Meshsync.BrokerContentDedup != nil {
		t.Fatalf("expected merged meshsync.brokerContentDedup unset, got %v", *merged.Meshsync.BrokerContentDedup)
	}
	// The effective view fills built-in defaults for unset fields.
	if effective.Meshsync.BrokerContentDedup == nil || *effective.Meshsync.BrokerContentDedup {
		t.Fatalf("expected effective meshsync.brokerContentDedup=false (built-in), got %+v", effective.Meshsync.BrokerContentDedup)
	}
	if effective.Broker == nil || effective.Broker.Service == nil || effective.Broker.Service.Type == nil || *effective.Broker.Service.Type != controllersconfig.ClusterIP {
		t.Fatalf("expected effective broker.service.type=ClusterIP (built-in), got %+v", effective.Broker)
	}
	if effective.Broker.Replicas == nil || *effective.Broker.Replicas != 3 {
		t.Fatalf("expected effective broker.replicas=3 (server default), got %+v", effective.Broker.Replicas)
	}
	if effective.SchemaVersion != ControllersConfigSchemaVersion {
		t.Fatalf("expected schemaVersion stamped, got %q", effective.SchemaVersion)
	}
}

func TestResolveControllersConfigNilLayers(t *testing.T) {
	merged, effective := ResolveControllersConfig(nil, nil)
	if merged != nil && (merged.Operator != nil || merged.Meshsync != nil || merged.Broker != nil) {
		t.Fatalf("expected empty merged config for nil layers, got %+v", merged)
	}
	if effective == nil || effective.Meshsync == nil || effective.Meshsync.Replicas == nil || *effective.Meshsync.Replicas != 1 {
		t.Fatalf("expected effective built-in meshsync.replicas=1, got %+v", effective)
	}
	if effective.Operator == nil || effective.Operator.DeploymentMode == nil || string(*effective.Operator.DeploymentMode) != string(MeshsyncDeploymentModeDefault) {
		t.Fatalf("expected effective built-in deploymentMode=%s, got %+v", MeshsyncDeploymentModeDefault, effective.Operator)
	}
}

func TestMergeControllersConfigWatchListAtomic(t *testing.T) {
	base := &controllersconfig.MesheryControllersConfig{
		Meshsync: &controllersconfig.MeshSyncConfig{
			WatchList: &controllersconfig.MeshSyncWatchList{
				Blacklist: []string{"secrets.v1."},
			},
		},
	}
	override := &controllersconfig.MesheryControllersConfig{
		Meshsync: &controllersconfig.MeshSyncConfig{
			WatchList: &controllersconfig.MeshSyncWatchList{
				Whitelist: []controllersconfig.MeshSyncWatchedResource{
					{Resource: "pods.v1.", Events: []controllersconfig.MeshSyncWatchedResourceEvents{controllersconfig.ADDED}},
				},
			},
		},
	}

	merged := MergeControllersConfig(override, base)
	wl := merged.Meshsync.WatchList
	if wl == nil || len(wl.Whitelist) != 1 || len(wl.Blacklist) != 0 {
		t.Fatalf("expected watchList replaced atomically by override (whitelist only), got %+v", wl)
	}
}

func TestControllersConfigMetadataRoundTrip(t *testing.T) {
	metadata := core.Map{}
	cfg := &controllersconfig.MesheryControllersConfig{
		Meshsync: &controllersconfig.MeshSyncConfig{
			RedactSecrets:    boolPtr(true),
			OutputNamespaces: []string{"default", "production"},
		},
	}
	if err := SetControllersConfigToMetadata(metadata, cfg); err != nil {
		t.Fatalf("SetControllersConfigToMetadata: %v", err)
	}
	if _, ok := metadata[ControllersConfigMetadataKey]; !ok {
		t.Fatalf("expected metadata key %q to be set", ControllersConfigMetadataKey)
	}

	restored, err := ControllersConfigFromMetadata(metadata)
	if err != nil {
		t.Fatalf("ControllersConfigFromMetadata: %v", err)
	}
	if restored == nil || restored.Meshsync == nil || restored.Meshsync.RedactSecrets == nil || !*restored.Meshsync.RedactSecrets {
		t.Fatalf("expected redactSecrets=true after round trip, got %+v", restored)
	}
	if len(restored.Meshsync.OutputNamespaces) != 2 || restored.Meshsync.OutputNamespaces[0] != "default" {
		t.Fatalf("expected outputNamespaces preserved, got %+v", restored.Meshsync.OutputNamespaces)
	}
	if restored.SchemaVersion != ControllersConfigSchemaVersion {
		t.Fatalf("expected schemaVersion stamped on stored override, got %q", restored.SchemaVersion)
	}

	// An empty document removes the override.
	if err := SetControllersConfigToMetadata(metadata, &controllersconfig.MesheryControllersConfig{}); err != nil {
		t.Fatalf("SetControllersConfigToMetadata (clear): %v", err)
	}
	if _, ok := metadata[ControllersConfigMetadataKey]; ok {
		t.Fatalf("expected metadata key removed for empty document")
	}
	restored, err = ControllersConfigFromMetadata(metadata)
	if err != nil || restored != nil {
		t.Fatalf("expected nil config after clear, got %+v err=%v", restored, err)
	}
}

func TestControllersConfigFromMetadataTolerance(t *testing.T) {
	// Nil metadata inherits.
	cfg, err := ControllersConfigFromMetadata(nil)
	if err != nil || cfg != nil {
		t.Fatalf("expected nil for nil metadata, got %+v err=%v", cfg, err)
	}
	// JSON-string-shaped values are tolerated.
	metadata := core.Map{ControllersConfigMetadataKey: `{"meshsync":{"debugLogging":true}}`}
	cfg, err = ControllersConfigFromMetadata(metadata)
	if err != nil {
		t.Fatalf("expected string value tolerated, got err=%v", err)
	}
	if cfg == nil || cfg.Meshsync == nil || cfg.Meshsync.DebugLogging == nil || !*cfg.Meshsync.DebugLogging {
		t.Fatalf("expected debugLogging=true from string metadata, got %+v", cfg)
	}
	// Garbage is an error, not a panic.
	metadata = core.Map{ControllersConfigMetadataKey: "{not json"}
	if _, err := ControllersConfigFromMetadata(metadata); err == nil {
		t.Fatalf("expected error for malformed metadata")
	}
}

func TestValidateControllersConfig(t *testing.T) {
	lb := controllersconfig.LoadBalancer
	clusterIP := controllersconfig.ClusterIP
	cases := []struct {
		name    string
		cfg     *controllersconfig.MesheryControllersConfig
		wantErr bool
	}{
		{"nil config", nil, false},
		{"valid replicas", &controllersconfig.MesheryControllersConfig{Meshsync: &controllersconfig.MeshSyncConfig{Replicas: intPtr(10)}}, false},
		{"meshsync replicas too high", &controllersconfig.MesheryControllersConfig{Meshsync: &controllersconfig.MeshSyncConfig{Replicas: intPtr(11)}}, true},
		{"meshsync replicas too low", &controllersconfig.MesheryControllersConfig{Meshsync: &controllersconfig.MeshSyncConfig{Replicas: intPtr(0)}}, true},
		{"broker replicas too high", &controllersconfig.MesheryControllersConfig{Broker: &controllersconfig.MesheryBrokerConfig{Replicas: intPtr(11)}}, true},
		{
			"whitelist and blacklist together",
			&controllersconfig.MesheryControllersConfig{Meshsync: &controllersconfig.MeshSyncConfig{WatchList: &controllersconfig.MeshSyncWatchList{
				Whitelist: []controllersconfig.MeshSyncWatchedResource{{Resource: "pods.v1."}},
				Blacklist: []string{"secrets.v1."},
			}}},
			true,
		},
		{
			"whitelist entry missing resource",
			&controllersconfig.MesheryControllersConfig{Meshsync: &controllersconfig.MeshSyncConfig{WatchList: &controllersconfig.MeshSyncWatchList{
				Whitelist: []controllersconfig.MeshSyncWatchedResource{{Resource: ""}},
			}}},
			true,
		},
		{
			"loadBalancerClass without LoadBalancer type",
			&controllersconfig.MesheryControllersConfig{Broker: &controllersconfig.MesheryBrokerConfig{Service: &controllersconfig.MesheryBrokerServiceConfig{
				Type:              &clusterIP,
				LoadBalancerClass: strPtr("metallb"),
			}}},
			true,
		},
		{
			"loadBalancerSourceRanges with LoadBalancer type",
			&controllersconfig.MesheryControllersConfig{Broker: &controllersconfig.MesheryBrokerConfig{Service: &controllersconfig.MesheryBrokerServiceConfig{
				Type:                     &lb,
				LoadBalancerSourceRanges: []string{"10.0.0.0/8"},
			}}},
			false,
		},
		{
			"invalid deployment mode",
			&controllersconfig.MesheryControllersConfig{Operator: &controllersconfig.MesheryOperatorConfig{DeploymentMode: modePtr("sidecar")}},
			true,
		},
		{
			"valid deployment mode",
			&controllersconfig.MesheryControllersConfig{Operator: &controllersconfig.MesheryOperatorConfig{DeploymentMode: modePtr(controllersconfig.Embedded)}},
			false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateControllersConfig(tc.cfg)
			if tc.wantErr && err == nil {
				t.Fatalf("expected validation error")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected validation error: %v", err)
			}
		})
	}
}

func TestDeploymentModeFromControllersConfig(t *testing.T) {
	if got := DeploymentModeFromControllersConfig(nil); got != MeshsyncDeploymentModeUndefined {
		t.Fatalf("expected undefined for nil config, got %s", got)
	}
	cfg := &controllersconfig.MesheryControllersConfig{Operator: &controllersconfig.MesheryOperatorConfig{DeploymentMode: modePtr(controllersconfig.Operator)}}
	if got := DeploymentModeFromControllersConfig(cfg); got != MeshsyncDeploymentModeOperator {
		t.Fatalf("expected operator mode, got %s", got)
	}
}

// TestB2OperatorChartVersionFromControllersConfig pins the single reader of
// operator.version. "" means "no layer asked for a chart version", which the
// operator deployment config resolves to the version tracking this Meshery
// Server release.
func TestB2OperatorChartVersionFromControllersConfig(t *testing.T) {
	versionPtr := func(v string) *string { return &v }

	cases := []struct {
		name string
		cfg  *controllersconfig.MesheryControllersConfig
		want string
	}{
		{"nil config", nil, ""},
		{"no operator section", &controllersconfig.MesheryControllersConfig{}, ""},
		{"operator section without a version", &controllersconfig.MesheryControllersConfig{Operator: &controllersconfig.MesheryOperatorConfig{}}, ""},
		{"blank version is not an override", &controllersconfig.MesheryControllersConfig{Operator: &controllersconfig.MesheryOperatorConfig{Version: versionPtr("  ")}}, ""},
		{"explicit version", &controllersconfig.MesheryControllersConfig{Operator: &controllersconfig.MesheryOperatorConfig{Version: versionPtr("v0.7.9")}}, "v0.7.9"},
		{"surrounding whitespace trimmed", &controllersconfig.MesheryControllersConfig{Operator: &controllersconfig.MesheryOperatorConfig{Version: versionPtr(" v0.7.9\n")}}, "v0.7.9"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := OperatorChartVersionFromControllersConfig(tc.cfg); got != tc.want {
				t.Fatalf("OperatorChartVersionFromControllersConfig = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestResolveControllersConfigBrokerTypeOverrideDropsLoadBalancerFields(t *testing.T) {
	lb := controllersconfig.LoadBalancer
	clusterIP := controllersconfig.ClusterIP
	nodePort := controllersconfig.NodePort

	serverDefault := &controllersconfig.MesheryControllersConfig{
		Broker: &controllersconfig.MesheryBrokerConfig{
			Service: &controllersconfig.MesheryBrokerServiceConfig{
				Type:                     &lb,
				LoadBalancerClass:        strPtr("metallb"),
				LoadBalancerSourceRanges: []string{"10.0.0.0/8"},
				Annotations:              map[string]string{"service.beta.kubernetes.io/aws-load-balancer-internal": "true"},
				ExternalEndpointOverride: strPtr("broker.example.com"),
			},
		},
	}

	for _, targetType := range []controllersconfig.MesheryBrokerServiceConfigType{clusterIP, nodePort} {
		t.Run(string(targetType), func(t *testing.T) {
			overrideType := targetType
			override := &controllersconfig.MesheryControllersConfig{
				Broker: &controllersconfig.MesheryBrokerConfig{
					Service: &controllersconfig.MesheryBrokerServiceConfig{
						Type: &overrideType,
					},
				},
			}

			merged, effective := ResolveControllersConfig(override, serverDefault)
			if err := ValidateControllersConfig(merged); err != nil {
				t.Fatalf("expected merged config to be valid, got: %v", err)
			}
			if err := ValidateControllersConfig(effective); err != nil {
				t.Fatalf("expected effective config to be valid, got: %v", err)
			}

			for name, doc := range map[string]*controllersconfig.MesheryControllersConfig{
				"merged":    merged,
				"effective": effective,
			} {
				svc := doc.Broker.Service
				if svc.Type == nil || *svc.Type != targetType {
					t.Fatalf("%s: expected broker.service.type=%s, got %v", name, targetType, svc.Type)
				}
				if svc.LoadBalancerClass != nil {
					t.Fatalf("%s: expected loadBalancerClass dropped, got %q", name, *svc.LoadBalancerClass)
				}
				if len(svc.LoadBalancerSourceRanges) != 0 {
					t.Fatalf("%s: expected loadBalancerSourceRanges dropped, got %v", name, svc.LoadBalancerSourceRanges)
				}
				if svc.Annotations["service.beta.kubernetes.io/aws-load-balancer-internal"] != "true" {
					t.Fatalf("%s: expected annotations preserved, got %v", name, svc.Annotations)
				}
				if svc.ExternalEndpointOverride == nil || *svc.ExternalEndpointOverride != "broker.example.com" {
					t.Fatalf("%s: expected externalEndpointOverride preserved, got %v", name, svc.ExternalEndpointOverride)
				}
			}
		})
	}

	t.Run("non-type override preserves LoadBalancer fields", func(t *testing.T) {
		override := &controllersconfig.MesheryControllersConfig{
			Broker: &controllersconfig.MesheryBrokerConfig{
				Service: &controllersconfig.MesheryBrokerServiceConfig{
					Annotations: map[string]string{"custom": "val"},
				},
			},
		}
		merged, effective := ResolveControllersConfig(override, serverDefault)
		if err := ValidateControllersConfig(merged); err != nil {
			t.Fatalf("expected valid merged config, got: %v", err)
		}
		if merged.Broker.Service.LoadBalancerClass == nil || *merged.Broker.Service.LoadBalancerClass != "metallb" {
			t.Fatalf("expected loadBalancerClass preserved when override leaves type unset")
		}
		if len(effective.Broker.Service.LoadBalancerSourceRanges) != 1 {
			t.Fatalf("expected loadBalancerSourceRanges preserved in effective config")
		}
	})

	t.Run("invalid override LoadBalancerClass with non-LB type still fails validation", func(t *testing.T) {
		override := &controllersconfig.MesheryControllersConfig{
			Broker: &controllersconfig.MesheryBrokerConfig{
				Service: &controllersconfig.MesheryBrokerServiceConfig{
					Type:              &clusterIP,
					LoadBalancerClass: strPtr("override-lb"),
				},
			},
		}
		merged, _ := ResolveControllersConfig(override, serverDefault)
		if err := ValidateControllersConfig(merged); err == nil {
			t.Fatalf("expected validation error when override itself specifies conflicting loadBalancerClass")
		}
	})
}
