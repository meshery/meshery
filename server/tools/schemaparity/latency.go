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
	if runs < 1 {
		return fmt.Errorf("latency: -runs must be at least 1")
	}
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

	qs := &qri.Schema{}
	ks := &openapi3.Schema{}
	if err := json.Unmarshal(sb, qs); err != nil {
		return fmt.Errorf("%s: qri-io/jsonschema cannot load the schema: %w", f, err)
	}
	if err := json.Unmarshal(sb, ks); err != nil {
		return fmt.Errorf("%s: kin-openapi cannot load the schema: %w", f, err)
	}

	// Pick the instances with separate validator instances, so the checks
	// don't warm the instances being timed.
	check, err := newVerdicts(sb)
	if err != nil {
		return fmt.Errorf("%s: %w", f, err)
	}
	var targets []target
	valid := gen(doc, nil, 0, &genCtx{full: true, maxDepth: 3, targets: &targets})
	validNote := check.bothAccept(valid)
	invalid, hasInvalid := firstInvalid(valid, targets, check)
	vb, _ := json.Marshal(valid)
	ib, _ := json.Marshal(invalid)
	var vg, ig interface{}
	_ = json.Unmarshal(vb, &vg)
	_ = json.Unmarshal(ib, &ig)

	qLoad := timeN(runs, func() { _ = json.Unmarshal(sb, &qri.Schema{}) })
	kLoad := timeN(runs, func() { _ = json.Unmarshal(sb, &openapi3.Schema{}) })

	// Valid-path timings, including what validateWorkload does today (load
	// the schema and validate once), are only shown when both validators
	// accept the generated instance.
	na := func(reason string) string { return "n/a (" + reason + ")" }
	qCold, kCold, qValid, kValid := na(validNote), na(validNote), na(validNote), na(validNote)
	if validNote == "" {
		qCold = timeN(runs, func() {
			s := &qri.Schema{}
			_ = json.Unmarshal(sb, s)
			_, _ = s.ValidateBytes(context.Background(), vb)
		}).Round(time.Microsecond).String()
		kCold = timeN(runs, func() {
			s := &openapi3.Schema{}
			_ = json.Unmarshal(sb, s)
			_ = s.VisitJSON(vg, kinOptions...)
		}).Round(time.Microsecond).String()
		qValid = timeN(runs, func() { _, _ = qs.ValidateBytes(context.Background(), vb) }).Round(time.Microsecond).String()
		kValid = timeN(runs, func() { _ = ks.VisitJSON(vg, kinOptions...) }).Round(time.Microsecond).String()
	}
	qInv, kInv := na("no mutation both reject"), na("no mutation both reject")
	if hasInvalid {
		qInv = timeN(runs, func() { _, _ = qs.ValidateBytes(context.Background(), ib) }).Round(time.Microsecond).String()
		kInv = timeN(runs, func() { _ = ks.VisitJSON(ig, kinOptions...) }).Round(time.Microsecond).String()
	}

	name := f
	if i := strings.Index(f, "/models/"); i >= 0 {
		name = f[i+len("/models/"):]
	}
	fmt.Printf("| `%s` | %d KB | %s | %s | %s | %s | %s | %s | %s | %s |\n", name, len(sb)/1024,
		qCold, kCold,
		qLoad.Round(time.Microsecond), kLoad.Round(time.Microsecond),
		qValid, kValid, qInv, kInv)
	return nil
}

// verdicts validates instances with its own qri and kin schema instances.
type verdicts struct {
	qs *qri.Schema
	ks *openapi3.Schema
}

func newVerdicts(schema []byte) (*verdicts, error) {
	v := &verdicts{qs: &qri.Schema{}, ks: &openapi3.Schema{}}
	if err := json.Unmarshal(schema, v.qs); err != nil {
		return nil, fmt.Errorf("qri-io/jsonschema cannot load the schema: %w", err)
	}
	if err := json.Unmarshal(schema, v.ks); err != nil {
		return nil, fmt.Errorf("kin-openapi cannot load the schema: %w", err)
	}
	return v, nil
}

// rejects reports whether each validator rejects inst.
func (v *verdicts) rejects(inst interface{}) (qri, kin bool) {
	b, _ := json.Marshal(inst)
	var generic interface{}
	_ = json.Unmarshal(b, &generic)
	errs, err := v.qs.ValidateBytes(context.Background(), b)
	return err != nil || len(errs) > 0, v.ks.VisitJSON(generic, kinOptions...) != nil
}

// bothAccept returns "" when both validators accept inst, or the reason why not.
func (v *verdicts) bothAccept(inst interface{}) string {
	q, k := v.rejects(inst)
	switch {
	case q && k:
		return "generated instance rejected by both"
	case q:
		return "generated instance rejected by qri"
	case k:
		return "generated instance rejected by kin"
	}
	return ""
}

// firstInvalid returns valid with the first mutation (including removal of a
// required field) that both validators reject, and false if there is none.
func firstInvalid(valid interface{}, targets []target, check *verdicts) (interface{}, bool) {
	for _, t := range targets {
		for _, m := range mutationsFor(t) {
			if m.expectValid || m.skip != "" {
				continue
			}
			inst, ok := apply(valid, m)
			if !ok {
				continue
			}
			if q, k := check.rejects(inst); q && k {
				return inst, true
			}
		}
	}
	return nil, false
}
