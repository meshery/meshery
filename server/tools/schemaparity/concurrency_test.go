package main

import (
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

// Mirrors TestValidateWorkloadConcurrent from #24533: two component schemas
// that disagree on the type of "replicas", validated from many goroutines at
// once. Each result must depend only on its own schema.
const (
	intReplicas = `{"type":"object","properties":{"replicas":{"type":"integer"}}}`
	strReplicas = `{"type":"object","properties":{"replicas":{"type":"string"}}}`
)

func kinValidate(t testing.TB, schema []byte, cfg map[string]interface{}) error {
	s := &openapi3.Schema{}
	if err := json.Unmarshal(schema, s); err != nil {
		t.Fatalf("load: %v", err)
	}
	return s.VisitJSON(cfg, kinOptions...)
}

func checkConcurrent(t *testing.T, validate func(schema []byte, cfg map[string]interface{}) error) {
	const workers, iterations = 8, 200
	cases := []struct {
		schema  []byte
		cfg     map[string]interface{}
		wantErr bool
	}{
		{[]byte(intReplicas), map[string]interface{}{"replicas": 3.0}, false},
		{[]byte(intReplicas), map[string]interface{}{"replicas": "3"}, true},
		{[]byte(strReplicas), map[string]interface{}{"replicas": "3"}, false},
		{[]byte(strReplicas), map[string]interface{}{"replicas": 3.0}, true},
	}
	var wg sync.WaitGroup
	errs := make(chan string, workers*iterations)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				c := cases[(w+i)%len(cases)]
				if err := validate(c.schema, c.cfg); (err != nil) != c.wantErr {
					errs <- fmt.Sprintf("worker %d iter %d: schema %s cfg %v: err=%v wantErr=%v", w, i, c.schema, c.cfg, err, c.wantErr)
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

// What a migrated validateWorkload would do: load the schema on every call.
func TestKinConcurrentTwoSchemasLoadPerCall(t *testing.T) {
	checkConcurrent(t, func(schema []byte, cfg map[string]interface{}) error {
		return kinValidate(t, schema, cfg)
	})
}

// With a compiled-schema cache: one *openapi3.Schema per component shared by
// all goroutines.
func TestKinConcurrentTwoSchemasShared(t *testing.T) {
	shared := map[string]*openapi3.Schema{}
	for _, s := range []string{intReplicas, strReplicas} {
		sch := &openapi3.Schema{}
		if err := json.Unmarshal([]byte(s), sch); err != nil {
			t.Fatal(err)
		}
		shared[s] = sch
	}
	checkConcurrent(t, func(schema []byte, cfg map[string]interface{}) error {
		return shared[string(schema)].VisitJSON(cfg, kinOptions...)
	})
}
