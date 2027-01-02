package helm

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"text/template"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
)

func TestLoadBalancerNotesAddress(t *testing.T) {
	command := regexp.MustCompile(`kubectl get svc [^\n]* --template "([^"]+)"`)
	for _, name := range []string{"meshery", "meshery-cilium", "meshery-consul", "meshery-istio", "meshery-kuma", "meshery-linkerd", "meshery-nsm", "meshery-traefik-mesh"} {
		t.Run(name, func(t *testing.T) {
			dir := "meshery"
			if name != dir {
				dir = filepath.Join(dir, "charts", name)
			}
			chart, err := loader.LoadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			values, err := chartutil.ToRenderValues(chart, map[string]any{"service": map[string]any{"type": "LoadBalancer"}}, chartutil.ReleaseOptions{Name: "demo", Namespace: "demo"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			files, err := engine.Render(chart, values)
			if err != nil {
				t.Fatal(err)
			}
			match := command.FindStringSubmatch(files[name+"/templates/NOTES.txt"])
			if match == nil {
				t.Fatal("missing kubectl LoadBalancer address command in rendered notes")
			}
			address, err := template.New("kubectl").Parse(match[1])
			if err != nil {
				t.Fatal(err)
			}
			for _, tc := range []struct {
				desc    string
				ingress []map[string]any
				want    string
			}{
				{"IP", []map[string]any{{"ip": "192.0.2.10"}}, "192.0.2.10"},
				{"IP with metadata", []map[string]any{{"ip": "192.0.2.10", "ipMode": "VIP", "ports": []any{map[string]any{"port": 9081}}}}, "192.0.2.10"},
				{"hostname", []map[string]any{{"hostname": "lb.example.test"}}, "lb.example.test"},
				{"first ingress", []map[string]any{{"ip": "192.0.2.10", "hostname": "lb.example.test"}, {"ip": "192.0.2.11"}}, "192.0.2.10"},
				{"pending", nil, ""},
			} {
				t.Run(tc.desc, func(t *testing.T) {
					service := map[string]any{"status": map[string]any{"loadBalancer": map[string]any{"ingress": tc.ingress}}}
					var got strings.Builder
					if err := address.Execute(&got, service); err != nil {
						t.Fatal(err)
					}
					if got.String() != tc.want {
						t.Errorf("address = %q, want %q", got.String(), tc.want)
					}
				})
			}
		})
	}
}
