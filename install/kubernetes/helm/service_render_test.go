package helm

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"sigs.k8s.io/yaml"
)

func renderServiceReferenceChart(t *testing.T, serviceType string) map[string]string {
	t.Helper()

	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate test file")
	}

	chartDir := filepath.Join(filepath.Dir(thisFile), "meshery")

	chrt, err := loader.LoadDir(chartDir)
	if err != nil {
		t.Fatalf("load chart: %v", err)
	}

	values := map[string]any{
		"env": map[string]any{
			"PORT": "8181",
		},
		"service": map[string]any{
			"type":        serviceType,
			"port":        9090,
			"target_port": 8181,
		},
		"testCase": map[string]any{
			"enabled": true,
		},
	}

	renderValues, err := chartutil.ToRenderValues(
		chrt,
		values,
		chartutil.ReleaseOptions{
			Name:      "my-release",
			Namespace: "meshery",
		},
		nil,
	)
	if err != nil {
		t.Fatalf("build render values: %v", err)
	}

	rendered, err := engine.Render(chrt, renderValues)
	if err != nil {
		t.Fatalf("render chart: %v", err)
	}

	return rendered
}

func TestMesheryServiceReferencesMatchRenderedService(t *testing.T) {
	serviceTypes := []string{
		"ClusterIP",
		"NodePort",
		"LoadBalancer",
	}

	for _, serviceType := range serviceTypes {
		t.Run(serviceType, func(t *testing.T) {
			rendered := renderServiceReferenceChart(t, serviceType)

			// Read the actual rendered Service.
			serviceYAML, ok := rendered["meshery/templates/service.yaml"]
			if !ok {
				t.Fatal("rendered Service not found")
			}

			var service struct {
				Metadata struct {
					Name string `json:"name"`
				} `json:"metadata"`
				Spec struct {
					Ports []struct {
						Port int `json:"port"`
					} `json:"ports"`
				} `json:"spec"`
			}

			if err := yaml.Unmarshal([]byte(serviceYAML), &service); err != nil {
				t.Fatalf("parse Service YAML: %v", err)
			}

			if service.Metadata.Name == "" {
				t.Fatal("Service name is empty")
			}

			if len(service.Spec.Ports) == 0 {
				t.Fatal("Service has no ports")
			}

			serviceName := service.Metadata.Name
			servicePort := service.Spec.Ports[0].Port

			// Check the Helm test Pod destination.
			testYAML, ok := rendered["meshery/templates/tests/test-connection.yaml"]
			if !ok {
				t.Fatal("rendered connection test not found")
			}

			var testPod struct {
				Spec struct {
					Containers []struct {
						Args []string `json:"args"`
					} `json:"containers"`
				} `json:"spec"`
			}

			if err := yaml.Unmarshal([]byte(testYAML), &testPod); err != nil {
				t.Fatalf("parse test Pod YAML: %v", err)
			}

			if len(testPod.Spec.Containers) == 0 {
				t.Fatal("test Pod has no containers")
			}

			expectedDestination := fmt.Sprintf(
				"%s:%d",
				serviceName,
				servicePort,
			)

			found := false
			for _, arg := range testPod.Spec.Containers[0].Args {
				if arg == expectedDestination {
					found = true
					break
				}
			}

			if !found {
				t.Errorf(
					"test Pod does not target actual Service %q",
					expectedDestination,
				)
			}

			// Check the rendered NOTES.txt instructions.
			notes, ok := rendered["meshery/templates/NOTES.txt"]
			if !ok {
				t.Fatal("rendered NOTES.txt not found")
			}

			switch serviceType {
			case "ClusterIP":
				expected := "port-forward $POD_NAME 9081:8181"

				if !strings.Contains(notes, expected) {
					t.Errorf(
						"ClusterIP port-forward does not use target port 8181",
					)
				}

			case "NodePort":
				expected := "services " + serviceName

				if !strings.Contains(notes, expected) {
					t.Errorf(
						"NodePort instructions do not reference Service %q",
						serviceName,
					)
				}

			case "LoadBalancer":
				watchCommand := "svc -w " + serviceName
				ipCommand := "svc --namespace meshery " + serviceName

				if !strings.Contains(notes, watchCommand) {
					t.Errorf(
						"LoadBalancer watch command does not reference Service %q",
						serviceName,
					)
				}

				if !strings.Contains(notes, ipCommand) {
					t.Errorf(
						"LoadBalancer IP lookup does not reference Service %q",
						serviceName,
					)
				}
			}
		})
	}
}
