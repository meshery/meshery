package security

import (
	"strings"
	"testing"

	"github.com/meshery/schemas/models/v1beta2/component"
	design "github.com/meshery/schemas/models/v1beta3/design"
)

func TestAnalyze_PodPrivilegeRules(t *testing.T) {
	id := "00000000-0000-4000-8000-000000000501"
	cases := []struct {
		name        string
		comp        *component.ComponentDefinition
		wantFound   bool
		wantContain []string
	}{
		{
			name: "clean deployment is not flagged",
			comp: makeComp(id, "Deployment", "web", map[string]interface{}{
				"metadata": map[string]interface{}{"name": "web", "namespace": "prod"},
				"spec": map[string]interface{}{
					"template": map[string]interface{}{
						"spec": map[string]interface{}{
							"hostNetwork": false,
							"containers": []interface{}{map[string]interface{}{
								"name":            "app",
								"securityContext": map[string]interface{}{"privileged": false},
							}},
						},
					},
				},
			}, false),
		},
		{
			name: "non-boolean privileged value is ignored",
			comp: makeComp(id, "Pod", "web", map[string]interface{}{
				"metadata": map[string]interface{}{"name": "web", "namespace": "prod"},
				"spec": map[string]interface{}{
					"hostPID": "true",
					"containers": []interface{}{map[string]interface{}{
						"name":            "app",
						"securityContext": map[string]interface{}{"privileged": "true"},
					}},
				},
			}, false),
		},
		{
			name: "privileged container in Pod",
			comp: makeComp(id, "Pod", "debug", map[string]interface{}{
				"metadata": map[string]interface{}{"name": "debug", "namespace": "ops"},
				"spec": map[string]interface{}{
					"containers": []interface{}{map[string]interface{}{
						"name":            "shell",
						"securityContext": map[string]interface{}{"privileged": true},
					}},
				},
			}, false),
			wantFound:   true,
			wantContain: []string{"privileged container shell"},
		},
		{
			name: "host flags and init/ephemeral privileged containers combine into one finding",
			comp: makeComp(id, "Deployment", "agent", map[string]interface{}{
				"metadata": map[string]interface{}{"name": "agent", "namespace": "kube-system"},
				"spec": map[string]interface{}{
					"template": map[string]interface{}{
						"spec": map[string]interface{}{
							"hostNetwork": true,
							"hostPID":     true,
							"hostIPC":     true,
							"initContainers": []interface{}{map[string]interface{}{
								"name":            "init-net",
								"securityContext": map[string]interface{}{"privileged": true},
							}},
							"ephemeralContainers": []interface{}{map[string]interface{}{
								"securityContext": map[string]interface{}{"privileged": true},
							}},
						},
					},
				},
			}, false),
			wantFound:   true,
			wantContain: []string{"hostNetwork", "hostPID", "hostIPC", "privileged container init-net", "privileged container ephemeralContainers[0]"},
		},
		{
			name: "CronJob nested pod spec is checked",
			comp: makeComp(id, "CronJob", "backup", map[string]interface{}{
				"metadata": map[string]interface{}{"name": "backup", "namespace": "prod"},
				"spec": map[string]interface{}{
					"jobTemplate": map[string]interface{}{
						"spec": map[string]interface{}{
							"template": map[string]interface{}{
								"spec": map[string]interface{}{
									"hostPID": true,
								},
							},
						},
					},
				},
			}, false),
			wantFound:   true,
			wantContain: []string{"hostPID"},
		},
		{
			name: "non-workload ConfigMap is ignored",
			comp: makeComp(id, "ConfigMap", "cfg", map[string]interface{}{
				"metadata": map[string]interface{}{"name": "cfg", "namespace": "prod"},
				"spec":     map[string]interface{}{"hostNetwork": true},
			}, false),
		},
		{
			name: "annotation pod is skipped",
			comp: makeComp(id, "Pod", "note", map[string]interface{}{
				"metadata": map[string]interface{}{"name": "note", "namespace": "prod"},
				"spec":     map[string]interface{}{"hostNetwork": true},
			}, true),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			report := Analyze(design.PatternFile{Components: []*component.ComponentDefinition{tc.comp}})
			var got []Finding
			for _, f := range report.Findings {
				if f.RuleID == RulePodPrivileged {
					got = append(got, f)
				}
			}
			if !tc.wantFound {
				if len(got) != 0 {
					t.Fatalf("got %d findings, want 0: %+v", len(got), got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("got %d findings, want 1: %+v", len(got), got)
			}
			f := got[0]
			if f.Severity != SeverityHigh || f.TargetID != id || f.BlastRadius != 1 {
				t.Fatalf("unexpected finding fields: %+v", f)
			}
			if len(f.ComponentIDs) != 1 || f.ComponentIDs[0] != id {
				t.Fatalf("ComponentIDs = %v, want [%s]", f.ComponentIDs, id)
			}
			for _, sub := range tc.wantContain {
				if !strings.Contains(f.Message, sub) {
					t.Errorf("message %q missing %q", f.Message, sub)
				}
			}
		})
	}
}
