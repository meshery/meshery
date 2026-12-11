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
// Usage, from server/tools (its own Go module):
//
//	go run ./schemaparity -phase parity -models ../../models -out parity.json
//	go run ./schemaparity -phase latency ../../models/kubedb-crds/2026.11.15/v1.0.0/components/Milvus.json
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

// walkStats counts the component definition files a walk could not use.
type walkStats struct {
	// Unparseable files are not valid JSON, or not shaped like a component
	// definition. Measuring load failures is the point of these tools, so they
	// are reported rather than dropped.
	Unparseable      int      `json:"unparseable"`
	UnparseableFiles []string `json:"unparseableFilesSample,omitempty"`
	// EmptySchema files have no component.schema (mostly annotations, which
	// validateWorkload skips).
	EmptySchema int `json:"emptySchema"`
}

func (w walkStats) print() {
	fmt.Printf("\nComponent definitions skipped: %d with an empty schema, %d that could not be parsed", w.EmptySchema, w.Unparseable)
	if len(w.UnparseableFiles) > 0 {
		fmt.Printf(" (e.g. `%s`)", strings.Join(w.UnparseableFiles, "`, `"))
	}
	fmt.Println()
}

// walkComponents calls fn for every component definition under modelsDir that
// has a non-empty schema. rel is the path relative to modelsDir, with slashes.
// Files it cannot use are counted in the returned walkStats.
func walkComponents(modelsDir string, fn func(rel string, cf componentFile)) (walkStats, error) {
	var ws walkStats
	err := filepath.WalkDir(modelsDir, func(path string, d fs.DirEntry, err error) error {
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
		rel, err := filepath.Rel(modelsDir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		var cf componentFile
		if err := json.Unmarshal(raw, &cf); err != nil {
			ws.Unparseable++
			if len(ws.UnparseableFiles) < 5 {
				ws.UnparseableFiles = append(ws.UnparseableFiles, rel)
			}
			return nil
		}
		if strings.TrimSpace(cf.Component.Schema) == "" {
			ws.EmptySchema++
			return nil
		}
		fn(rel, cf)
		return nil
	})
	return ws, err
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
	ws, err := walkComponents(modelsDir, func(rel string, cf componentFile) {
		sb := []byte(cf.Component.Schema)
		rows = append(rows, loadRow{File: rel, Kind: cf.Component.Kind, Qri: loadQri(sb), Kin: loadKin(sb)})
	})
	if err != nil {
		return err
	}

	fmt.Printf("## Load phase: %d component schemas\n\n", len(rows))
	fmt.Println("| Validator | Load failures | Panics | `{}` accepted | Total load time |")
	fmt.Println("|---|---:|---:|---:|---:|")
	type failures struct {
		name   string
		groups map[string][]string
	}
	var all []failures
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
		all = append(all, failures{v.name, groups})
	}
	ws.print()
	for _, f := range all {
		printGroups(f.name, f.groups)
	}
	return writeJSON(outPath, struct {
		Skipped walkStats `json:"skipped"`
		Rows    []loadRow `json:"rows"`
	}{ws, rows})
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
	modelsDir := flag.String("models", "../../models", "path to the models/ directory")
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
