package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	qri "github.com/qri-io/jsonschema"
)

func median(ds []time.Duration) time.Duration {
	sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
	return ds[len(ds)/2]
}

func timeN(n int, f func()) time.Duration {
	ds := make([]time.Duration, n)
	for i := range ds {
		start := time.Now()
		f()
		ds[i] = time.Since(start)
	}
	return median(ds)
}

// latency measures load, validate and load+validate for each file, valid and
// invalid instances, so compile caching can be judged.
func latency(files []string, runs int) error {
	if len(files) == 0 {
		return fmt.Errorf("latency: pass one or more component definition files as arguments")
	}
	fmt.Println("| Schema | Size | qri load+validate | kin load+validate | qri load | kin load | qri validate (valid) | kin validate (valid) | qri validate (invalid) | kin validate (invalid) |")
	fmt.Println("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|")
	for _, f := range files {
		if err := latencyRow(f, runs); err != nil {
			return err
		}
	}
	return nil
}

func latencyRow(f string, runs int) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%s: validator panicked: %v", f, r)
		}
	}()
	raw, err := os.ReadFile(f)
	if err != nil {
		return err
	}
	var cf componentFile
	if err := json.Unmarshal(raw, &cf); err != nil {
		return fmt.Errorf("%s: %w", f, err)
	}
	sb := []byte(cf.Component.Schema)
	var doc interface{}
	if err := json.Unmarshal(sb, &doc); err != nil {
		return fmt.Errorf("%s: schema is not valid JSON: %w", f, err)
	}

	var targets []target
	valid := gen(doc, nil, 0, &genCtx{full: true, maxDepth: 3, targets: &targets})
	invalid, hasInvalid := firstInvalid(valid, targets)
	vb, _ := json.Marshal(valid)
	ib, _ := json.Marshal(invalid)
	var vg, ig interface{}
	_ = json.Unmarshal(vb, &vg)
	_ = json.Unmarshal(ib, &ig)

	qs := &qri.Schema{}
	ks := &openapi3.Schema{}
	if err := json.Unmarshal(sb, qs); err != nil {
		return fmt.Errorf("%s: qri-io/jsonschema cannot load the schema: %w", f, err)
	}
	if err := json.Unmarshal(sb, ks); err != nil {
		return fmt.Errorf("%s: kin-openapi cannot load the schema: %w", f, err)
	}
	qLoad := timeN(runs, func() { _ = json.Unmarshal(sb, &qri.Schema{}) })
	kLoad := timeN(runs, func() { _ = json.Unmarshal(sb, &openapi3.Schema{}) })
	qValid := timeN(runs, func() { _, _ = qs.ValidateBytes(context.Background(), vb) })
	kValid := timeN(runs, func() { _ = ks.VisitJSON(vg, kinOptions...) })
	qInv, kInv := "n/a", "n/a"
	if hasInvalid {
		qInv = timeN(runs, func() { _, _ = qs.ValidateBytes(context.Background(), ib) }).Round(time.Microsecond).String()
		kInv = timeN(runs, func() { _ = ks.VisitJSON(ig, kinOptions...) }).Round(time.Microsecond).String()
	}

	// What validateWorkload does today: load the schema and validate once.
	qCold := timeN(runs, func() {
		s := &qri.Schema{}
		_ = json.Unmarshal(sb, s)
		_, _ = s.ValidateBytes(context.Background(), vb)
	})
	kCold := timeN(runs, func() {
		s := &openapi3.Schema{}
		_ = json.Unmarshal(sb, s)
		_ = s.VisitJSON(vg, kinOptions...)
	})

	name := f
	if i := strings.Index(f, "/models/"); i >= 0 {
		name = f[i+len("/models/"):]
	}
	fmt.Printf("| `%s` | %d KB | %s | %s | %s | %s | %s | %s | %s | %s |\n", name, len(sb)/1024,
		qCold.Round(time.Microsecond), kCold.Round(time.Microsecond),
		qLoad.Round(time.Microsecond), kLoad.Round(time.Microsecond),
		qValid.Round(time.Microsecond), kValid.Round(time.Microsecond),
		qInv, kInv)
	return nil
}

// firstInvalid returns valid with the first applicable invalid mutation, and
// false if there is none.
func firstInvalid(valid interface{}, targets []target) (interface{}, bool) {
	for _, t := range targets {
		for _, m := range mutationsFor(t) {
			if m.expectValid || m.remove {
				continue
			}
			if inst, ok := apply(valid, m); ok {
				return inst, true
			}
		}
	}
	return nil, false
}
