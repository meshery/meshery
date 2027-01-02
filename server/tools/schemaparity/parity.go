package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	qri "github.com/qri-io/jsonschema"
)

const maxMutationsPerSchema = 60

type verdictTally struct {
	Total, BothAccept, BothReject, QriOnlyReject, KinOnlyReject int
	Examples                                                    []disagreement
}

type disagreement struct {
	File   string `json:"file"`
	Path   string `json:"path"`
	Value  string `json:"value"`
	QriErr string `json:"qriErr,omitempty"`
	KinErr string `json:"kinErr,omitempty"`
}

type parityReport struct {
	Schemas, SkippedLoad, Panicked int
	// UnresolvedRef schemas contain a $ref that kin-openapi cannot resolve
	// without a loader. They are set aside so "found unresolved ref" is not
	// counted as a rejection of the instance.
	UnresolvedRef         int
	UnresolvedRefExamples []string
	// SkippedMutations are mutations not applied, by kind (for example a
	// maxLength too large to build a longer string for).
	SkippedMutations               map[string]int
	Walk                           walkStats
	Kinds                          map[string]*verdictTally
	QriValidate, KinValidate       time.Duration
	QriValidations, KinValidations int
}

func (r *parityReport) tally(kind string) *verdictTally {
	t, ok := r.Kinds[kind]
	if !ok {
		t = &verdictTally{}
		r.Kinds[kind] = t
	}
	return t
}

func pathString(p []interface{}) string {
	var sb strings.Builder
	for _, s := range p {
		switch v := s.(type) {
		case string:
			sb.WriteString("." + v)
		case int:
			fmt.Fprintf(&sb, "[%d]", v)
		}
	}
	if sb.Len() == 0 {
		return "."
	}
	return sb.String()
}

func short(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func runParity(modelsDir, outPath string) error {
	rep := &parityReport{Kinds: map[string]*verdictTally{}, SkippedMutations: map[string]int{}}

	record := func(kind, file string, path []interface{}, value interface{}, qriErr, kinErr error) {
		t := rep.tally(kind)
		t.Total++
		switch {
		case qriErr == nil && kinErr == nil:
			t.BothAccept++
			return
		case qriErr != nil && kinErr != nil:
			t.BothReject++
			return
		case qriErr != nil:
			t.QriOnlyReject++
		default:
			t.KinOnlyReject++
		}
		if len(t.Examples) < 5 {
			vb, _ := json.Marshal(value)
			d := disagreement{File: file, Path: pathString(path), Value: short(string(vb), 80)}
			if qriErr != nil {
				d.QriErr = short(qriErr.Error(), 200)
			}
			if kinErr != nil {
				d.KinErr = short(kinErr.Error(), 200)
			}
			t.Examples = append(t.Examples, d)
		}
	}

	ws, err := walkComponents(modelsDir, func(rel string, cf componentFile) {
		var commit []func()
		defer func() {
			if r := recover(); r != nil {
				rep.Panicked++
				return
			}
			for _, f := range commit {
				f()
			}
		}()
		schemaBytes := []byte(cf.Component.Schema)

		qs := &qri.Schema{}
		ks := &openapi3.Schema{}
		if json.Unmarshal(schemaBytes, qs) != nil || json.Unmarshal(schemaBytes, ks) != nil {
			rep.SkippedLoad++
			return
		}
		if refs := unresolvedRefs(ks); len(refs) > 0 {
			rep.UnresolvedRef++
			if len(rep.UnresolvedRefExamples) < 5 {
				rep.UnresolvedRefExamples = append(rep.UnresolvedRefExamples, fmt.Sprintf("%s (%s)", rel, refs[0]))
			}
			return
		}
		var doc interface{}
		if json.Unmarshal(schemaBytes, &doc) != nil {
			return
		}
		commit = append(commit, func() { rep.Schemas++ })

		validate := func(v interface{}) (qriErr, kinErr error) {
			b, _ := json.Marshal(v)
			var generic interface{}
			_ = json.Unmarshal(b, &generic)

			start := time.Now()
			errs, err := qs.ValidateBytes(context.Background(), b)
			qd := time.Since(start)
			commit = append(commit, func() { rep.QriValidate += qd; rep.QriValidations++ })
			if err != nil {
				qriErr = err
			} else if len(errs) > 0 {
				qriErr = fmt.Errorf("%v", errs)
			}

			start = time.Now()
			kinErr = ks.VisitJSON(generic, kinOptions...)
			kd := time.Since(start)
			commit = append(commit, func() { rep.KinValidate += kd; rep.KinValidations++ })
			return
		}

		minimal := gen(doc, nil, 0, &genCtx{})
		q, k := validate(minimal)
		commit = append(commit, func() { record("generated valid (required fields only)", rel, nil, minimal, q, k) })

		var targets []target
		full := gen(doc, nil, 0, &genCtx{full: true, maxDepth: 3, targets: &targets})
		qf, kf := validate(full)
		commit = append(commit, func() { record("generated valid (all properties, depth ≤ 3)", rel, nil, full, qf, kf) })
		// Mutations only make sense on an instance both validators accept.
		if qf != nil || kf != nil {
			return
		}

		var muts []mutation
		for _, t := range targets {
			muts = append(muts, mutationsFor(t)...)
		}
		// spread the sample across the schema rather than taking the first N
		if len(muts) > maxMutationsPerSchema {
			step := float64(len(muts)) / maxMutationsPerSchema
			sampled := make([]mutation, 0, maxMutationsPerSchema)
			for i := 0; i < maxMutationsPerSchema; i++ {
				sampled = append(sampled, muts[int(float64(i)*step)])
			}
			muts = sampled
		}
		for _, m := range muts {
			if m.skip != "" {
				kind := m.kind + ": " + m.skip
				commit = append(commit, func() { rep.SkippedMutations[kind]++ })
				continue
			}
			inst, ok := apply(full, m)
			if !ok {
				continue
			}
			q, k := validate(inst)
			commit = append(commit, func() { record(m.kind, rel, m.path, m.value, q, k) })
		}
	})
	if err != nil {
		return err
	}
	rep.Walk = ws

	printParity(rep)
	return writeJSON(outPath, rep)
}

func printParity(rep *parityReport) {
	fmt.Printf("## Parity: %d schemas both validators load (%d skipped: a validator could not load them; %d skipped: a validator panicked; %d skipped: unresolved $ref)\n", rep.Schemas, rep.SkippedLoad, rep.Panicked, rep.UnresolvedRef)
	rep.Walk.print()
	for _, e := range rep.UnresolvedRefExamples {
		fmt.Printf("- unresolved $ref: `%s`\n", e)
	}
	if len(rep.SkippedMutations) > 0 {
		keys := make([]string, 0, len(rep.SkippedMutations))
		for k := range rep.SkippedMutations {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Printf("- mutations not applied, %s: %d\n", k, rep.SkippedMutations[k])
		}
	}
	fmt.Println()
	fmt.Println("| Case | Instances | Both accept | Both reject | Only qri rejects | Only kin rejects |")
	fmt.Println("|---|---:|---:|---:|---:|---:|")
	kinds := make([]string, 0, len(rep.Kinds))
	for k := range rep.Kinds {
		kinds = append(kinds, k)
	}
	sort.Slice(kinds, func(i, j int) bool {
		gi, gj := strings.HasPrefix(kinds[i], "generated"), strings.HasPrefix(kinds[j], "generated")
		if gi != gj {
			return gi
		}
		return rep.Kinds[kinds[i]].Total > rep.Kinds[kinds[j]].Total
	})
	for _, k := range kinds {
		t := rep.Kinds[k]
		fmt.Printf("| %s | %d | %d | %d | %d | %d |\n", k, t.Total, t.BothAccept, t.BothReject, t.QriOnlyReject, t.KinOnlyReject)
	}
	fmt.Printf("\nValidation time (excluding load): qri %s over %d calls, kin %s over %d calls\n",
		rep.QriValidate.Round(time.Millisecond), rep.QriValidations, rep.KinValidate.Round(time.Millisecond), rep.KinValidations)
	for _, k := range kinds {
		t := rep.Kinds[k]
		if len(t.Examples) == 0 {
			continue
		}
		fmt.Printf("\n### %s: disagreement examples\n\n", k)
		for _, e := range t.Examples {
			fmt.Printf("- `%s` at `%s` = `%s`\n", e.File, e.Path, e.Value)
			if e.QriErr != "" {
				fmt.Printf("  - qri: `%s`\n", e.QriErr)
			}
			if e.KinErr != "" {
				fmt.Printf("  - kin: `%s`\n", e.KinErr)
			}
		}
	}
}
