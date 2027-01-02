package connections

import (
	"testing"

	controllersconfig "github.com/meshery/schemas/models/v1alpha1/controllers_config"
)

// A per-connection override that switches the broker Service away from
// LoadBalancer must not inherit the server default's LoadBalancer-only fields.
// Each layer passes ValidateControllersConfig on its own, so the merged
// document - the one applied to the Broker custom resource, whose CRD rejects
// loadBalancerClass/loadBalancerSourceRanges on a non-LoadBalancer Service -
// has to satisfy the same rule.
func TestResolveControllersConfigDropsInheritedLoadBalancerFieldsWhenOverrideChangesServiceType(t *testing.T) {
	lb := controllersconfig.LoadBalancer
	clusterIP := controllersconfig.ClusterIP
	class := "metallb"

	serverDefault := &controllersconfig.MesheryControllersConfig{
		Broker: &controllersconfig.MesheryBrokerConfig{
			Service: &controllersconfig.MesheryBrokerServiceConfig{
				Type:                     &lb,
				LoadBalancerClass:        &class,
				LoadBalancerSourceRanges: []string{"10.0.0.0/8"},
			},
		},
	}

	for name, service := range map[string]*controllersconfig.MesheryBrokerServiceConfig{
		"fields unset":        {Type: &clusterIP},
		"empty source ranges": {Type: &clusterIP, LoadBalancerSourceRanges: []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			override := &controllersconfig.MesheryControllersConfig{
				Broker: &controllersconfig.MesheryBrokerConfig{Service: service},
			}

			// Both layers are individually valid: this is what the write handlers accept.
			if err := ValidateControllersConfig(serverDefault); err != nil {
				t.Fatalf("server default rejected: %v", err)
			}
			if err := ValidateControllersConfig(override); err != nil {
				t.Fatalf("override rejected: %v", err)
			}

			merged, effective := ResolveControllersConfig(override, serverDefault)

			for docName, doc := range map[string]*controllersconfig.MesheryControllersConfig{"merged": merged, "effective": effective} {
				svc := doc.Broker.Service
				if svc == nil || svc.Type == nil || *svc.Type != controllersconfig.ClusterIP {
					t.Fatalf("%s: expected the override's ClusterIP service type to win, got %+v", docName, svc)
				}
				if svc.LoadBalancerClass != nil {
					t.Errorf("%s: ClusterIP service inherited loadBalancerClass %q from the server default", docName, *svc.LoadBalancerClass)
				}
				if svc.LoadBalancerSourceRanges != nil {
					t.Errorf("%s: ClusterIP service inherited loadBalancerSourceRanges %v from the server default", docName, svc.LoadBalancerSourceRanges)
				}
				if err := ValidateControllersConfig(doc); err != nil {
					t.Errorf("%s: resolved document fails the server's own validation: %v", docName, err)
				}
			}
		})
	}
}
