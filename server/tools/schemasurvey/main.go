// Command schemasurvey reports which JSON Schema / OpenAPI features the
// component schemas under Meshery's models/ directory actually use.
//
// It reads every component definition (models/<model>/<version>/<defVersion>/components/*.json),
// takes component.schema (the string validateWorkload validates against), and
// walks it as a schema: keys under properties, patternProperties, definitions,
// $defs and dependentSchemas are treated as names, not keywords, so a property
// called "nullable" is not counted as the nullable keyword.
//
// Usage, from server/tools (its own Go module): go run ./schemasurvey -models ../../models [-json out.json]
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Keywords that exist in the OpenAPI 3.0 Schema Object but not in JSON Schema Draft-07.
var openAPIOnly = map[string]bool{
	"nullable": true, "discriminator": true, "xml": true, "externalDocs": true, "example": true,
}

// Keywords valid in JSON Schema (Draft-07 or later) but not allowed in the OpenAPI 3.0 Schema Object.
var jsonSchemaOnly = map[string]bool{
	"$schema": true, "$id": true, "$defs": true, "definitions": true, "const": true,
	"if": true, "then": true, "else": true, "dependencies": true, "dependentRequired": true,
	"dependentSchemas": true, "patternProperties": true, "propertyNames": true, "contains": true,
	"additionalItems": true, "examples": true, "contentMediaType": true, "contentEncoding": true,
	"unevaluatedProperties": true, "unevaluatedItems": true, "$comment": true, "$anchor": true,
	"$dynamicRef": true, "$dynamicAnchor": true, "$recursiveRef": true, "prefixItems": true,
	"minContains": true, "maxContains": true,
}

// Keys whose value is a map of name -> schema.
var schemaMaps = map[string]bool{
	"properties": true, "patternProperties": true, "definitions": true, "$defs": true, "dependentSchemas": true,
}

// Keys whose value is a single schema.
var schemaValues = map[string]bool{
	"additionalProperties": true, "items": true, "not": true, "if": true, "then": true, "else": true,
	"propertyNames": true, "contains": true, "additionalItems": true, "unevaluatedProperties": true,
	"unevaluatedItems": true,
}

// Keys whose value is an array of schemas.
var schemaArrays = map[string]bool{"allOf": true, "anyOf": true, "oneOf": true, "prefixItems": true}

type counter map[string]int

func (c counter) add(k string) { c[k]++ }

// Stats for the whole survey. Occ* count occurrences; Files* count component files containing the feature.
type Stats struct {
	ComponentFiles   int                        `json:"componentFiles"`
	Models           int                        `json:"models"`
	EmptySchema      int                        `json:"emptySchema"`
	EmptyAnnotation  int                        `json:"emptySchemaAnnotation"`
	InvalidSchema    int                        `json:"invalidSchemaJSON"`
	InvalidFiles     []string                   `json:"invalidFilesSample"`
	Validated        int                        `json:"schemasWalked"`
	SchemaDecl       counter                    `json:"schemaDeclarations"`
	OccOpenAPI       counter                    `json:"openapiOnlyOccurrences"`
	FilesOpenAPI     counter                    `json:"openapiOnlyFiles"`
	OccJSONSchema    counter                    `json:"jsonSchemaOnlyOccurrences"`
	FilesJSONSchema  counter                    `json:"jsonSchemaOnlyFiles"`
	OccExt           counter                    `json:"extensionOccurrences"`
	FilesExt         counter                    `json:"extensionFiles"`
	OccShape         counter                    `json:"shapeOccurrences"`
	FilesShape       counter                    `json:"shapeFiles"`
	Formats          counter                    `json:"formats"`
	RefTargets       counter                    `json:"refTargets"`
	TopLevelType     counter                    `json:"topLevelType"`
	ModelsWith       map[string]map[string]bool `json:"-"`
	ModelsWithCount  counter                    `json:"modelsWithFeature"`
	ExampleFile      map[string]string          `json:"exampleFile"`
	LargestSchemaB   int                        `json:"largestSchemaBytes"`
	LargestSchema    string                     `json:"largestSchemaFile"`
	TotalSchemaBytes int64                      `json:"totalSchemaBytes"`
}

func newStats() *Stats {
	return &Stats{
		SchemaDecl: counter{}, OccOpenAPI: counter{}, FilesOpenAPI: counter{},
		OccJSONSchema: counter{}, FilesJSONSchema: counter{}, OccExt: counter{}, FilesExt: counter{},
		OccShape: counter{}, FilesShape: counter{}, Formats: counter{}, RefTargets: counter{},
		TopLevelType: counter{}, ModelsWith: map[string]map[string]bool{}, ModelsWithCount: counter{},
		ExampleFile: map[string]string{},
	}
}

// fileFeatures collects the features seen in one schema.
type fileFeatures struct {
	openapi, jsonschema, ext, shape counter
}

func walk(node interface{}, ff *fileFeatures, st *Stats) {
	m, ok := node.(map[string]interface{})
	if !ok {
		return // boolean schemas (true/false) carry no keywords
	}
	for k, v := range m {
		switch {
		case openAPIOnly[k]:
			ff.openapi.add(k)
		case jsonSchemaOnly[k]:
			ff.jsonschema.add(k)
		case strings.HasPrefix(k, "x-"):
			ff.ext.add(k)
		}
		switch k {
		case "type":
			if _, isArr := v.([]interface{}); isArr {
				ff.shape.add("type as array (e.g. [\"string\",\"null\"])")
			}
		case "items":
			if _, isArr := v.([]interface{}); isArr {
				ff.shape.add("items as array (tuple validation)")
			}
		case "exclusiveMinimum", "exclusiveMaximum":
			if _, isBool := v.(bool); isBool {
				ff.shape.add(k + " as boolean (OpenAPI 3.0 / Draft-04 style)")
			} else {
				ff.shape.add(k + " as number (Draft-06+ style)")
			}
		case "additionalProperties":
			if b, isBool := v.(bool); isBool && !b {
				ff.shape.add("additionalProperties: false")
			}
		case "format":
			if s, isStr := v.(string); isStr {
				st.Formats.add(s)
			}
		case "$ref":
			if s, isStr := v.(string); isStr {
				switch {
				case strings.HasPrefix(s, "#/definitions/"):
					st.RefTargets.add("#/definitions/…")
				case strings.HasPrefix(s, "#/$defs/"):
					st.RefTargets.add("#/$defs/…")
				case strings.HasPrefix(s, "#/components/"):
					st.RefTargets.add("#/components/…")
				case strings.HasPrefix(s, "#"):
					st.RefTargets.add("other local (" + s + ")")
				default:
					st.RefTargets.add("external")
				}
			}
			ff.shape.add("$ref")
		}

		if schemaMaps[k] {
			if mm, ok := v.(map[string]interface{}); ok {
				for _, sub := range mm {
					walk(sub, ff, st)
				}
			}
		}
		if schemaValues[k] {
			walk(v, ff, st)
		}
		if schemaArrays[k] {
			if arr, ok := v.([]interface{}); ok {
				for _, sub := range arr {
					walk(sub, ff, st)
				}
			}
		}
		if k == "items" {
			if arr, ok := v.([]interface{}); ok {
				for _, sub := range arr {
					walk(sub, ff, st)
				}
			}
		}
		if k == "dependencies" {
			if mm, ok := v.(map[string]interface{}); ok {
				for _, sub := range mm {
					walk(sub, ff, st) // arrays (property deps) are skipped by walk
				}
			}
		}
	}
}

type componentFile struct {
	Metadata struct {
		IsAnnotation bool `json:"isAnnotation"`
	} `json:"metadata"`
	Component struct {
		Schema string `json:"schema"`
	} `json:"component"`
}

func record(occ, files counter, features counter, st *Stats, model, rel, prefix string) {
	for k, n := range features {
		occ[k] += n
		files.add(k)
		key := prefix + k
		if st.ModelsWith[key] == nil {
			st.ModelsWith[key] = map[string]bool{}
		}
		st.ModelsWith[key][model] = true
		if _, ok := st.ExampleFile[key]; !ok {
			st.ExampleFile[key] = rel
		}
	}
}

func main() {
	modelsDir := flag.String("models", "../../models", "path to meshery/models")
	jsonOut := flag.String("json", "", "optional path to write the raw counts as JSON")
	flag.Parse()

	st := newStats()
	models := map[string]bool{}

	err := filepath.WalkDir(*modelsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || filepath.Ext(path) != ".json" || filepath.Base(filepath.Dir(path)) != "components" {
			return nil
		}
		rel, _ := filepath.Rel(*modelsDir, path)
		model := strings.SplitN(filepath.ToSlash(rel), "/", 2)[0]
		models[model] = true

		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var cf componentFile
		if err := json.Unmarshal(raw, &cf); err != nil {
			st.InvalidSchema++
			if len(st.InvalidFiles) < 10 {
				st.InvalidFiles = append(st.InvalidFiles, rel+" (definition)")
			}
			return nil
		}
		st.ComponentFiles++
		if strings.TrimSpace(cf.Component.Schema) == "" {
			st.EmptySchema++
			if cf.Metadata.IsAnnotation {
				st.EmptyAnnotation++
			}
			return nil
		}
		st.TotalSchemaBytes += int64(len(cf.Component.Schema))
		if len(cf.Component.Schema) > st.LargestSchemaB {
			st.LargestSchemaB = len(cf.Component.Schema)
			st.LargestSchema = rel
		}

		var schema interface{}
		if err := json.Unmarshal([]byte(cf.Component.Schema), &schema); err != nil {
			st.InvalidSchema++
			if len(st.InvalidFiles) < 10 {
				st.InvalidFiles = append(st.InvalidFiles, rel)
			}
			return nil
		}
		st.Validated++

		if top, ok := schema.(map[string]interface{}); ok {
			if s, ok := top["$schema"].(string); ok {
				st.SchemaDecl.add(s)
			} else {
				st.SchemaDecl.add("(none)")
			}
			switch t := top["type"].(type) {
			case string:
				st.TopLevelType.add(t)
			case nil:
				st.TopLevelType.add("(none)")
			default:
				st.TopLevelType.add(fmt.Sprintf("%v", t))
			}
		}

		ff := &fileFeatures{counter{}, counter{}, counter{}, counter{}}
		walk(schema, ff, st)
		record(st.OccOpenAPI, st.FilesOpenAPI, ff.openapi, st, model, rel, "openapi:")
		record(st.OccJSONSchema, st.FilesJSONSchema, ff.jsonschema, st, model, rel, "jsonschema:")
		record(st.OccExt, st.FilesExt, ff.ext, st, model, rel, "ext:")
		record(st.OccShape, st.FilesShape, ff.shape, st, model, rel, "shape:")
		return nil
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "walk:", err)
		os.Exit(1)
	}
	st.Models = len(models)
	for k, ms := range st.ModelsWith {
		st.ModelsWithCount[k] = len(ms)
	}

	printReport(st)
	if *jsonOut != "" {
		b, _ := json.MarshalIndent(st, "", "  ")
		if err := os.WriteFile(*jsonOut, b, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "write json:", err)
			os.Exit(1)
		}
	}
}

func sortedKeys(c counter) []string {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if c[keys[i]] != c[keys[j]] {
			return c[keys[i]] > c[keys[j]]
		}
		return keys[i] < keys[j]
	})
	return keys
}

func table(title string, occ, files counter, st *Stats, prefix string, limit int) {
	fmt.Printf("\n### %s\n\n", title)
	if len(occ) == 0 {
		fmt.Println("None found.")
		return
	}
	fmt.Println("| Keyword | Occurrences | Component files | Models | Example |")
	fmt.Println("|---|---:|---:|---:|---|")
	for i, k := range sortedKeys(occ) {
		if limit > 0 && i >= limit {
			fmt.Printf("| … %d more | | | | |\n", len(occ)-limit)
			break
		}
		fmt.Printf("| `%s` | %d | %d | %d | `%s` |\n", k, occ[k], files[k], st.ModelsWithCount[prefix+k], st.ExampleFile[prefix+k])
	}
}

func simple(title string, c counter, limit int) {
	fmt.Printf("\n### %s\n\n| Value | Count |\n|---|---:|\n", title)
	for i, k := range sortedKeys(c) {
		if limit > 0 && i >= limit {
			fmt.Printf("| … %d more | |\n", len(c)-limit)
			break
		}
		fmt.Printf("| `%s` | %d |\n", k, c[k])
	}
}

func printReport(st *Stats) {
	fmt.Println("## Component schema survey")
	fmt.Println()
	fmt.Printf("- Component definitions: **%d** across **%d** models\n", st.ComponentFiles, st.Models)
	fmt.Printf("- Empty `component.schema`: %d (%d of them annotations, which validateWorkload skips)\n", st.EmptySchema, st.EmptyAnnotation)
	fmt.Printf("- Schemas that are not valid JSON: %d\n", st.InvalidSchema)
	for _, f := range st.InvalidFiles {
		fmt.Printf("  - `%s`\n", f)
	}
	fmt.Printf("- Schemas walked: %d (%.1f MB total, largest %d KB: `%s`)\n",
		st.Validated, float64(st.TotalSchemaBytes)/1e6, st.LargestSchemaB/1024, st.LargestSchema)

	simple("`$schema` declarations (top level)", st.SchemaDecl, 0)
	table("OpenAPI 3.0-only keywords (not in Draft-07)", st.OccOpenAPI, st.FilesOpenAPI, st, "openapi:", 0)
	table("JSON Schema-only keywords (not allowed in an OpenAPI 3.0 Schema Object)", st.OccJSONSchema, st.FilesJSONSchema, st, "jsonschema:", 0)
	table("Constructs where the two dialects differ", st.OccShape, st.FilesShape, st, "shape:", 0)
	simple("`$ref` targets", st.RefTargets, 0)
	table("Extensions (`x-*`)", st.OccExt, st.FilesExt, st, "ext:", 15)
	simple("`format` values", st.Formats, 20)
	simple("Top-level `type`", st.TopLevelType, 0)
}
