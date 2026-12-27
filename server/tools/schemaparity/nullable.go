package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	qri "github.com/qri-io/jsonschema"
)

// collectNullable returns every subschema with "nullable": true. enum, default
// and example values are data, not schemas, so they are not searched.
func collectNullable(n interface{}, out *[]map[string]interface{}) {
	switch v := n.(type) {
	case map[string]interface{}:
		if b, ok := v["nullable"].(bool); ok && b {
			*out = append(*out, v)
		}
		for k, c := range v {
			if k == "enum" || k == "default" || k == "example" {
				continue
			}
			collectNullable(c, out)
		}
	case []interface{}:
		for _, c := range v {
			collectNullable(c, out)
		}
	}
}

// nullableProbe validates null against each nullable subschema on its own.
func nullableProbe(modelsDir string) error {
	type tally struct{ accept, reject, loadErr int }
	qt, kt := &tally{}, &tally{}
	nodes, files := 0, 0
	var example string

	ws, err := walkComponents(modelsDir, func(rel string, cf componentFile) {
		if !strings.Contains(cf.Component.Schema, "nullable") {
			return
		}
		var doc interface{}
		if json.Unmarshal([]byte(cf.Component.Schema), &doc) != nil {
			return
		}
		var found []map[string]interface{}
		collectNullable(doc, &found)
		if len(found) == 0 {
			return
		}
		files++
		for _, node := range found {
			nodes++
			b, _ := json.Marshal(node)

			rs := &qri.Schema{}
			if err := json.Unmarshal(b, rs); err != nil {
				qt.loadErr++
			} else if errs, err := rs.ValidateBytes(context.Background(), []byte("null")); err != nil || len(errs) > 0 {
				qt.reject++
				if example == "" {
					example = fmt.Sprintf("%s: %s", rel, short(string(b), 200))
				}
			} else {
				qt.accept++
			}

			ks := &openapi3.Schema{}
			if err := json.Unmarshal(b, ks); err != nil {
				kt.loadErr++
			} else if err := ks.VisitJSON(nil, kinOptions...); err != nil {
				kt.reject++
			} else {
				kt.accept++
			}
		}
	})
	if err != nil {
		return err
	}

	fmt.Printf("## nullable probe: %d `nullable: true` subschemas in %d component schemas\n\n", nodes, files)
	fmt.Println("| Validator | accepts null | rejects null | could not load |")
	fmt.Println("|---|---:|---:|---:|")
	fmt.Printf("| qri-io/jsonschema | %d | %d | %d |\n", qt.accept, qt.reject, qt.loadErr)
	fmt.Printf("| kin-openapi | %d | %d | %d |\n", kt.accept, kt.reject, kt.loadErr)
	if example != "" {
		fmt.Printf("\nExample qri rejection: `%s`\n", example)
	}
	ws.print()
	return nil
}
