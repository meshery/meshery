package handlers

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	pCore "github.com/meshery/meshery/server/models/pattern/core"
	"github.com/meshery/meshkit/files"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta2/component"
	"gopkg.in/yaml.v3"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
)

const disabledHelmSearchLimit = 20 * time.Second

// Helm does not interrupt a running template. Keep its slot until it returns,
// even if the caller has stopped waiting.
var optionalHelmRenders = make(chan struct{}, 2)

type helmResourceID struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
}

// Mark optional resources ignored so that export and deploy leave them out.
func disabledHelmComponents(ctx context.Context, ch *chart.Chart, manifest string, reg *registry.RegistryManager, log logger.Handler) []*component.ComponentDefinition {
	warn := func(err error) {
		if err != nil && log != nil {
			log.Warn(fmt.Errorf("some disabled resources of the Helm chart were not imported: %w", err))
		}
	}

	disabled, err := disabledHelmResources(ctx, ch, manifest, disabledHelmSearchLimit)
	warn(err)
	if disabled == "" {
		return nil
	}

	design, err := pCore.NewPatternFileFromK8sManifest(disabled, "", true, reg)
	warn(err)
	for _, comp := range design.Components {
		status := component.Ignored
		comp.Status = &status
	}

	return design.Components
}

// Try each setting on its own. A switch that replaces or reconfigures an
// existing resource cannot be represented by an extra component in the design.
func disabledHelmResources(ctx context.Context, ch *chart.Chart, manifest string, limit time.Duration) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeoutCause(ctx, limit, fmt.Errorf("stopped rendering the chart after %s", limit))
	defer cancel()

	// The default render has already applied dependency conditions and aliases.
	values, err := chartutil.CoalesceValues(ch, nil)
	if err != nil {
		return "", err
	}

	next, stop := iter.Pull(enableEachDisabled(values))
	defer stop()
	override, ok := next()
	if !ok {
		return "", nil
	}

	// Helm mutates the chart during install. Reuse the uncompressed files,
	// including any subcharts the default render removed.
	raw := make([]*loader.BufferedFile, len(ch.Raw))
	for i, f := range ch.Raw {
		raw[i] = &loader.BufferedFile{Name: f.Name, Data: f.Data}
	}
	enabled, _, err := splitHelmManifest(manifest, nil)
	if err != nil {
		return "", err
	}
	parsed := make(map[string]helmResourceID, len(enabled))
	for id, doc := range enabled {
		parsed[doc] = id
	}

	// Ignore content that changes even with identical inputs, e.g. a random password.
	rerendered, err := renderHelmChart(ctx, raw, nil)
	if err != nil {
		return "", err
	}
	again, _, err := splitHelmManifest(rerendered, parsed)
	if err != nil {
		return "", err
	}
	found := map[helmResourceID]bool{}
	var disabled []string
	for ok {
		if ctx.Err() != nil {
			break
		}

		// Run at most two renders at a time. Read them in values order so
		// the same component wins if two switches enable it.
		var batch [2]string
		var wg sync.WaitGroup
		for i := range batch {
			if !ok {
				break
			}
			setting := override
			wg.Go(func() {
				// A chart can reject a setting without invalidating the rest.
				batch[i], _ = renderHelmChart(ctx, raw, setting)
			})
			override, ok = next()
		}
		wg.Wait()
		for _, rendered := range batch {
			if rendered == "" {
				continue
			}
			docs, order, err := splitHelmManifest(rendered, parsed)
			if err != nil || !keepsHelmResources(docs, enabled, again) {
				continue
			}
			for _, id := range order {
				// Do not save disabled Secrets or pass a nested List to the
				// importer, which could expand it into more Secrets.
				if _, active := enabled[id]; active || found[id] || id.Kind == "Secret" || id.Kind == "List" {
					continue
				}
				found[id] = true
				// Keep just this document, not the entire rendered chart.
				disabled = append(disabled, strings.Clone(docs[id]))
			}
		}
	}

	return strings.Join(disabled, "\n---\n"), context.Cause(ctx)
}

func keepsHelmResources(docs, enabled, again map[helmResourceID]string) bool {
	for id, want := range enabled {
		got, ok := docs[id]
		if !ok {
			return false
		}
		if got == want {
			continue
		}
		other, ok := again[id]
		if !ok || other == want {
			return false
		}
		var a, b, candidate any
		if yaml.Unmarshal([]byte(want), &a) != nil || yaml.Unmarshal([]byte(other), &b) != nil ||
			yaml.Unmarshal([]byte(got), &candidate) != nil || !sameStableFields(a, b, candidate) {
			return false
		}
	}
	return true
}

// A random value in one field must not hide a change to another field.
func sameStableFields(a, b, candidate any) bool {
	if reflect.DeepEqual(a, candidate) {
		return true
	}
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		z, match := candidate.(map[string]any)
		if !ok || !match || len(x) != len(y) || len(x) != len(z) {
			return false
		}
		for k, v := range x {
			other, present := y[k]
			got, exists := z[k]
			if !present || !exists || !sameStableFields(v, other, got) {
				return false
			}
		}
	case []any:
		y, ok := b.([]any)
		z, match := candidate.([]any)
		if !ok || !match || len(x) != len(y) || len(x) != len(z) {
			return false
		}
		for i, v := range x {
			if !sameStableFields(v, y[i], z[i]) {
				return false
			}
		}
	case string, bool, int, uint64, int64, float64:
		return reflect.TypeOf(a) == reflect.TypeOf(b) && reflect.TypeOf(a) == reflect.TypeOf(candidate) && a != b
	default:
		return false
	}
	return true
}

func renderHelmChart(ctx context.Context, raw []*loader.BufferedFile, override map[string]any) (string, error) {
	return runHelmRender(ctx, optionalHelmRenders, func() (string, error) {
		chart, err := loader.LoadFiles(raw)
		if err != nil {
			return "", err
		}
		chart.Values = chartutil.MergeTables(override, chart.Values)
		return files.ConvertHelmChartToKubernetesManifest(files.IdentifiedFile{Type: core.HelmChart, ParsedFile: chart})
	})
}

func runHelmRender(ctx context.Context, slots chan struct{}, render func() (string, error)) (string, error) {
	if err := context.Cause(ctx); err != nil {
		return "", err
	}
	select {
	case slots <- struct{}{}:
	case <-ctx.Done():
		return "", context.Cause(ctx)
	}
	done := make(chan struct{})
	var text string
	var err error
	go func() {
		defer close(done)
		defer func() { <-slots }()
		if ctx.Err() == nil {
			text, err = render()
		}
	}()
	select {
	case <-done:
		if ctx.Err() != nil {
			return "", context.Cause(ctx)
		}
		return text, err
	case <-ctx.Done():
		return "", context.Cause(ctx)
	}
}

// Reuse the identity of unchanged documents instead of decoding them again.
func splitHelmManifest(manifest string, parsed map[string]helmResourceID) (map[helmResourceID]string, []helmResourceID, error) {
	docs := map[helmResourceID]string{}
	var order []helmResourceID
	add := func(id helmResourceID, doc string) {
		if _, ok := docs[id]; !ok {
			order = append(order, id)
		}
		docs[id] = doc
	}
	reader := utilyaml.NewYAMLReader(bufio.NewReader(strings.NewReader(manifest)))
	for {
		raw, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return docs, order, nil
		}
		if err != nil {
			return nil, nil, err
		}
		// The reader keeps the separator that opens the stream. Drop it so a
		// document reads the same wherever it appears.
		if bytes.HasPrefix(raw, []byte("---")) {
			_, raw, _ = bytes.Cut(raw, []byte("\n"))
		}
		raw = bytes.TrimSpace(raw)
		if id, ok := parsed[string(raw)]; ok {
			add(id, string(raw))
			continue
		}
		var res struct {
			helmResourceID `yaml:",inline"`
			Items          yaml.Node `yaml:"items"`
		}
		if err := yaml.Unmarshal(raw, &res); err != nil {
			return nil, nil, err
		}
		if res.Kind == "" {
			continue
		}
		if res.Kind != "List" {
			add(res.helmResourceID, string(raw))
			continue
		}
		// The import adds each item of a List as its own resource.
		if res.Items.Kind != yaml.SequenceNode {
			continue
		}
		for _, item := range res.Items.Content {
			var id helmResourceID
			// A merge may hide a field from Decode, so check the aliases
			// as we copy the item out of its List as well.
			if item.Decode(new(any)) != nil || item.Decode(&id) != nil || id.Kind == "" {
				continue
			}
			standalone := withoutAliases(item)
			if standalone == nil {
				continue
			}
			text, err := yaml.Marshal(standalone)
			if err != nil {
				continue
			}
			add(id, strings.TrimSpace(string(text)))
		}
	}
}

// An item can refer to anchors in other List entries. Copy the nodes to
// preserve their tags and quoting. Skip the entire item on a circular alias.
func withoutAliases(item *yaml.Node) *yaml.Node {
	// Bound extra copies even for merge values skipped by Decode. Use the
	// threshold at which yaml.v3 starts restricting alias expansion.
	remaining := 400_000
	path := make(map[*yaml.Node]bool)
	var copyNode func(*yaml.Node) *yaml.Node
	copyNode = func(n *yaml.Node) *yaml.Node {
		if n.Kind == yaml.AliasNode {
			n = n.Alias
			if n == nil || path[n] {
				return nil
			}
			path[n] = true
			defer delete(path, n)
		}
		if len(path) > 0 {
			if remaining == 0 {
				return nil
			}
			remaining--
		}
		c := *n
		c.Anchor = ""
		c.Content = make([]*yaml.Node, len(n.Content))
		for i, child := range n.Content {
			c.Content[i] = copyNode(child)
			if c.Content[i] == nil {
				return nil
			}
		}
		return &c
	}
	return copyNode(item)
}

// A setting inside a disabled block cannot take effect on its own.
func enableEachDisabled(values map[string]any) iter.Seq[map[string]any] {
	return func(yield func(map[string]any) bool) {
		if values["disabled"] == true {
			yield(map[string]any{"disabled": false})
			return
		}
		if values["enabled"] == false {
			yield(map[string]any{"enabled": true})
			return
		}

		for _, key := range slices.Sorted(maps.Keys(values)) {
			switch value := values[key].(type) {
			case map[string]any:
				for override := range enableEachDisabled(value) {
					if !yield(map[string]any{key: override}) {
						return
					}
				}
			case []any:
				// Helm replaces lists whole, so the override carries every entry.
				for i, entry := range value {
					table, ok := entry.(map[string]any)
					if !ok {
						continue
					}
					for override := range enableEachDisabled(table) {
						list := slices.Clone(value)
						list[i] = chartutil.MergeTables(override, maps.Clone(table))
						if !yield(map[string]any{key: list}) {
							return
						}
					}
				}
			}
		}
	}
}
