package core

import "testing"

// FuzzNewPatternFile checks that parsing arbitrary design YAML/JSON never
// panics. Returning an error for malformed input is acceptable.
func FuzzNewPatternFile(f *testing.F) {
	f.Add([]byte(""))
	f.Add([]byte("{}"))
	f.Add([]byte("name: my-design\nschemaVersion: designs.meshery.io/v1beta1\nversion: 0.0.1\ncomponents: []\n"))
	f.Add([]byte("components:\n  - displayName: web\n    configuration:\n      replicas: 2\n"))
	f.Add([]byte("components:\n  - null\n"))
	f.Add([]byte("components: [null]"))
	f.Add([]byte(`{"components":[{"displayName":"a","configuration":{"k":{"nested":[1,2,{"x":null}]}}}]}`))
	f.Add([]byte("\x00\xff\xfe"))

	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = NewPatternFile(data)
	})
}

// FuzzNewPatternFileFromCytoscapeJSJSON checks that converting arbitrary
// cytoscape JSON into a design never panics.
func FuzzNewPatternFileFromCytoscapeJSJSON(f *testing.F) {
	f.Add("", []byte(""))
	f.Add("", []byte("{}"))
	f.Add("my-design", []byte(`{"elements":{"nodes":[],"edges":[]}}`))
	f.Add("my-design", []byte(`{"elements":[]}`))
	f.Add("my-design", []byte(`{"elements":{"nodes":[{"data":{"id":"a"}}]}}`))
	f.Add("x", []byte("not json"))
	f.Add("x", []byte("null"))
	f.Add("my-design", []byte(`{"elements":[{"scratch":{"_data":{}}}]}`))
	f.Add("my-design", []byte(`{"elements":[{"scratch":{"_data":{"displayName":"a"}}}]}`))
	f.Add("my-design", []byte(`{"elements":[{"position":{"x":1,"y":2},"scratch":{"_data":{"displayName":"a"}}}]}`))

	f.Fuzz(func(t *testing.T, name string, data []byte) {
		pf, err := NewPatternFileFromCytoscapeJSJSON(name, data)
		if err != nil {
			return
		}
		for i, c := range pf.Components {
			if c == nil || c.DisplayName == "" {
				t.Fatalf("component %d is nil or has an empty display name on success", i)
			}
		}
	})
}
