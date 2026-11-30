// Command schemaparity compares how qri-io/jsonschema (the validator
// validateWorkload uses today) and kin-openapi handle the component schemas in
// Meshery's models/ directory. It backs the validator decision in
// https://github.com/meshery/meshery/issues/24633.
//
// Phases (-phase):
//
//	load      can each validator load every schema, and validate {}?
//	nullable  is null accepted by every "nullable: true" subschema?
//	parity    generate valid configs and single-field mutations per component,
//	          validate each with both, and report every disagreement
//	latency   load / validate timings for the component files given as args
//
// Usage, from the repository root:
//
//	go run ./server/tools/schemaparity -phase parity -models models -out parity.json
//	go run ./server/tools/schemaparity -phase latency models/kubedb-crds/2026.11.15/v1.0.0/components/Milvus.json
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	qri "github.com/qri-io/jsonschema"
)

type componentFile struct {
	Component struct {
		Kind   string `json:"kind"`
		Schema string `json:"schema"`
	} `json:"component"`
}

// walkComponents calls fn for every component definition under modelsDir that
// has a non-empty schema. rel is the path relative to modelsDir, with slashes.
func walkComponents(modelsDir string, fn func(rel string, cf componentFile)) error {
	return filepath.WalkDir(modelsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || filepath.Ext(path) != ".json" || filepath.Base(filepath.Dir(path)) != "components" {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var cf componentFile
		if json.Unmarshal(raw, &cf) != nil || strings.TrimSpace(cf.Component.Schema) == "" {
			return nil
		}
		rel, err := filepath.Rel(modelsDir, path)
		if err != nil {
			return err
		}
		fn(filepath.ToSlash(rel), cf)
		return nil
	})
}

// loadOutcome is what one validator did with one schema in the load phase.
type loadOutcome struct {
	LoadErr    string        `json:"loadErr,omitempty"`
	EmptyValid bool          `json:"emptyValid"`
	Panic      string        `json:"panic,omitempty"`
	Load       time.Duration `json:"loadNs"`
}

type loadRow struct {
	File string      `json:"file"`
	Kind string      `json:"kind"`
	Qri  loadOutcome `json:"qri"`
	Kin  loadOutcome `json:"kin"`
}

func loadQri(schema []byte) (o loadOutcome) {
	defer func() {
		if r := recover(); r != nil {
			o.Panic = fmt.Sprint(r)
		}
	}()
	start := time.Now()
	rs := &qri.Schema{}
	if err := json.Unmarshal(schema, rs); err != nil {
		o.LoadErr = err.Error()
		return
	}
	o.Load = time.Since(start)
	errs, err := rs.ValidateBytes(context.Background(), []byte(`{}`))
	o.EmptyValid = err == nil && len(errs) == 0
	return
}

func loadKin(schema []byte) (o loadOutcome) {
	defer func() {
		if r := recover(); r != nil {
			o.Panic = fmt.Sprint(r)
		}
	}()
	start := time.Now()
	s := &openapi3.Schema{}
	if err := json.Unmarshal(schema, s); err != nil {
		o.LoadErr = err.Error()
		return
	}
	o.Load = time.Since(start)
	o.EmptyValid = s.VisitJSON(map[string]interface{}{}, kinOptions...) == nil
	return
}

func runLoad(modelsDir, outPath string) error {
	var rows []loadRow
	err := walkComponents(modelsDir, func(rel string, cf componentFile) {
		sb := []byte(cf.Component.Schema)
		rows = append(rows, loadRow{File: rel, Kind: cf.Component.Kind, Qri: loadQri(sb), Kin: loadKin(sb)})
	})
	if err != nil {
		return err
	}

	fmt.Printf("## Load phase: %d component schemas\n\n", len(rows))
	fmt.Println("| Validator | Load failures | Panics | `{}` accepted | Total load time |")
	fmt.Println("|---|---:|---:|---:|---:|")
	for _, v := range []struct {
		name string
		get  func(loadRow) loadOutcome
	}{
		{"qri-io/jsonschema", func(r loadRow) loadOutcome { return r.Qri }},
		{"kin-openapi", func(r loadRow) loadOutcome { return r.Kin }},
	} {
		var lf, pn, ok int
		var total time.Duration
		groups := map[string][]string{}
		for _, r := range rows {
			o := v.get(r)
			total += o.Load
			switch {
			case o.Panic != "":
				pn++
				groups["panic: "+short(o.Panic, 140)] = append(groups["panic: "+short(o.Panic, 140)], r.File)
			case o.LoadErr != "":
				lf++
				sig := short(o.LoadErr, 140)
				groups[sig] = append(groups[sig], r.File)
			}
			if o.EmptyValid {
				ok++
			}
		}
		fmt.Printf("| %s | %d | %d | %d | %s |\n", v.name, lf, pn, ok, total.Round(time.Millisecond))
		defer printGroups(v.name, groups) // print after the table
	}
	return writeJSON(outPath, rows)
}

func printGroups(name string, groups map[string][]string) {
	if len(groups) == 0 {
		return
	}
	fmt.Printf("\n### %s load failures\n\n", name)
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return len(groups[keys[i]]) > len(groups[keys[j]]) })
	for _, k := range keys {
		fmt.Printf("- **%d** × `%s` (e.g. `%s`)\n", len(groups[k]), k, groups[k][0])
	}
}

func writeJSON(path string, v interface{}) error {
	if path == "" {
		return nil
	}
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

func main() {
	modelsDir := flag.String("models", "models", "path to the models/ directory")
	out := flag.String("out", "", "optional path for the raw results as JSON")
	phase := flag.String("phase", "parity", "load | nullable | parity | latency (component files as args)")
	runs := flag.Int("runs", 15, "latency: runs per measurement (the median is reported)")
	flag.Parse()

	var err error
	switch *phase {
	case "load":
		err = runLoad(*modelsDir, *out)
	case "nullable":
		err = nullableProbe(*modelsDir)
	case "parity":
		err = runParity(*modelsDir, *out)
	case "latency":
		err = latency(flag.Args(), *runs)
	default:
		err = fmt.Errorf("unknown phase %q", *phase)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "schemaparity:", err)
		os.Exit(1)
	}
}
