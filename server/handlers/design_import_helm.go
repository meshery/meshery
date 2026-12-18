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
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	pCore "github.com/meshery/meshery/server/models/pattern/core"
	"github.com/meshery/meshkit/files"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta2/component"
	"gopkg.in/yaml.v3"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"k8s.io/apimachinery/pkg/runtime"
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

// Use the converted identity, including the namespace Kubernetes will use.
func helmComponentKey(c *component.ComponentDefinition) string {
	metadata, _ := c.Configuration["metadata"].(map[string]any)
	namespace, _ := metadata["namespace"].(string)
	if namespace == "" && c.Metadata.IsNamespaced {
		namespace = "default"
	}
	return strings.Join([]string{c.Component.Version, c.Component.Kind, namespace, c.DisplayName}, "\x00")
}

// The key already compares namespaces, including an implicit "default".
// Compare everything else without changing the saved configuration.
func helmResourceContent(c *component.ComponentDefinition) map[string]any {
	config := maps.Clone(c.Configuration)
	metadata, _ := config["metadata"].(map[string]any)
	metadata = maps.Clone(metadata)
	delete(metadata, "namespace")
	config["metadata"] = metadata
	return config
}

// Mark optional resources ignored so that export and deploy leave them out.
func disabledHelmComponents(ctx context.Context, ch *chart.Chart, manifest string, reg *registry.RegistryManager, active []*component.ComponentDefinition) ([]*component.ComponentDefinition, error) {
	disabled, err := disabledHelmResources(ctx, ch, manifest, disabledHelmSearchLimit)
	if err != nil || disabled == "" {
		return nil, err
	}

	design, err := pCore.NewPatternFileFromK8sManifest(disabled, "", false, reg)
	if err != nil {
		return nil, err
	}
	// The chart can spell the same namespace explicitly or leave it out.
	seen := make(map[string]*component.ComponentDefinition, len(active)+len(design.Components))
	for _, comp := range active {
		seen[helmComponentKey(comp)] = comp
	}
	optional := design.Components[:0]
	for _, comp := range design.Components {
		key := helmComponentKey(comp)
		if prev := seen[key]; prev != nil {
			if !reflect.DeepEqual(helmResourceContent(prev), helmResourceContent(comp)) {
				return nil, errHelmConflict
			}
			continue
		}
		seen[key] = comp
		status := component.Ignored
		comp.Status = &status
		optional = append(optional, comp)
	}

	return optional, nil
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

	// Helm mutates the chart during install. Reuse the uncompressed files,
	// including any subcharts the default render removed.
	raw := make([]*loader.BufferedFile, len(ch.Raw))
	for i, f := range ch.Raw {
		raw[i] = &loader.BufferedFile{Name: f.Name, Data: f.Data}
	}
	settings, err := helmSettings(values, raw)
	if err != nil {
		return "", err
	}
	return searchHelmResources(ctx, manifest, settings, func(override map[string]any, compare bool) (string, error) {
		return renderHelmChart(ctx, raw, override, compare)
	})
}

func searchHelmResources(ctx context.Context, manifest string, settings iter.Seq[map[string]any], render func(map[string]any, bool) (string, error)) (string, error) {
	next, stop := iter.Pull(settings)
	defer stop()
	override, ok := next()
	if !ok {
		return "", nil
	}

	// Share the limit across Lists, YAML documents and all render attempts.
	// yaml.v3's own limit only covers an individual Decode call.
	budget := &helmAliasBudget{nodes: 400_000, bytes: 10 << 20}
	enabled, declarations, err := splitHelmManifest(ctx, manifest, nil, budget)
	if err != nil {
		return "", err
	}
	// The design retains every default declaration. A single map entry
	// cannot establish that a switch preserved both copies.
	if len(declarations) != len(enabled) {
		return "", errHelmConflict
	}
	parsed := make(map[string]helmResourceID, len(enabled))
	for id, doc := range enabled {
		parsed[doc] = id
	}

	// Compare with the same generated text on both sides. A change in
	// the rest of the same field, such as an image tag, still matters.
	rerendered, err := render(nil, true)
	if err != nil {
		return "", err
	}
	again, _, err := splitHelmManifest(ctx, rerendered, parsed, budget)
	if err != nil {
		return "", err
	}
	if len(again) != len(enabled) || !containsHelmResources(again, enabled, false) {
		return "", errHelmRenderVaries
	}
	checkDefaults := func() error {
		text, err := render(nil, true)
		if err != nil {
			return err
		}
		current, _, err := splitHelmManifest(ctx, text, parsed, budget)
		if err != nil {
			return err
		}
		if !maps.Equal(again, current) {
			return errHelmRenderVaries
		}
		return nil
	}
	varies := !maps.Equal(enabled, again)
	if varies {
		if err := checkDefaults(); err != nil {
			return "", err
		}
	}
	var recheckDefaults bool
	found := map[helmResourceID]int{}
	var disabled []string
	for ok {
		if ctx.Err() != nil {
			break
		}

		// Run at most two renders at a time. Keep components in values order.
		var batch [2]struct {
			override map[string]any
			manifest string
		}
		var wg sync.WaitGroup
		for i := range batch {
			if !ok {
				break
			}
			batch[i].override = override
			wg.Go(func() {
				// A chart can reject a setting without invalidating the rest.
				batch[i].manifest, _ = render(batch[i].override, false)
			})
			override, ok = next()
		}
		wg.Wait()
		for _, candidate := range batch {
			if candidate.manifest == "" {
				continue
			}
			docs, order, err := splitHelmManifest(ctx, candidate.manifest, parsed, budget)
			if err != nil {
				return "", err
			}
			if len(docs) <= len(enabled) || !containsHelmResources(docs, enabled, false) {
				continue
			}
			comparison := docs
			if varies {
				text, err := render(candidate.override, true)
				if err != nil {
					continue
				}
				comparison, _, err = splitHelmManifest(ctx, text, parsed, budget)
				if err != nil {
					return "", err
				}
			}
			if !containsHelmResources(comparison, again, true) {
				// A timestamp may have changed during the search. Check the
				// defaults once at the end, regardless of how many switches failed.
				recheckDefaults = true
				continue
			}
			// One setting may add a ConfigMap and the worker that reads it.
			// On conflict, keep only the defaults, never a partial set.
			for id, doc := range docs {
				if i, ok := found[id]; ok && disabled[i] != doc {
					return "", errHelmConflict
				}
			}
			for _, id := range order {
				// Do not save disabled Secrets or pass a nested List to the
				// importer, which could expand it into more Secrets.
				if _, active := enabled[id]; active || id.Kind == "Secret" || id.Kind == "List" {
					continue
				}
				// A generated value in the default render may also be used
				// here, for example as a ConfigMap key. Never mix the two.
				if varies && comparison[id] != docs[id] {
					return "", errHelmRenderVaries
				}
				if _, ok := found[id]; ok {
					continue
				}
				found[id] = len(disabled)
				// Keep just this document, not the entire rendered chart.
				disabled = append(disabled, strings.Clone(docs[id]))
			}
		}
	}

	if err := context.Cause(ctx); err != nil {
		return "", err
	}
	if recheckDefaults {
		if err := checkDefaults(); err != nil {
			return "", err
		}
	}
	return strings.Join(disabled, "\n---\n"), nil
}

func containsHelmResources(docs, want map[helmResourceID]string, compareContent bool) bool {
	for id, expected := range want {
		if got, ok := docs[id]; !ok || (compareContent && got != expected) {
			return false
		}
	}
	return true
}

var (
	errHelmRenderVaries = errors.New("the chart renders differently each time")
	errHelmConflict     = errors.New("the chart contains conflicting definitions of the same resource")
)

// Fix the output of direct randAlphaNum calls on a throwaway chart. The
// resources saved in the design always come from the unmodified templates.
var randomHelmText = regexp.MustCompile(`(\{\{-?\s*\(?\s*)randAlphaNum\s+([0-9]{1,4})(\s*\)?\s*(?:\||-?\}\}))`)

func fixHelmComparisonValues(ch *chart.Chart) {
	for _, t := range ch.Templates {
		if bytes.Contains(t.Data, []byte("randAlphaNum")) {
			t.Data = randomHelmText.ReplaceAll(t.Data, []byte(`${1}repeat ${2} "x"${3}`))
		}
	}
	for _, child := range ch.Dependencies() {
		fixHelmComparisonValues(child)
	}
}

func renderHelmChart(ctx context.Context, raw []*loader.BufferedFile, override map[string]any, compare bool) (string, error) {
	return runHelmRender(ctx, optionalHelmRenders, func() (string, error) {
		chart, err := loader.LoadFiles(raw)
		if err != nil {
			return "", err
		}
		if compare {
			fixHelmComparisonValues(chart)
		}
		// MergeTables modifies its first argument. An override may be rendered twice.
		chart.Values = chartutil.MergeTables(runtime.DeepCopyJSON(override), chart.Values)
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

// Count extra nodes and text copied from anchors, not ordinary List items.
type helmAliasBudget struct {
	nodes, bytes int
}

var errHelmAliasLimit = errors.New("alias expansion limit exceeded in Helm List")

// Reuse the identity of unchanged documents instead of decoding them again.
func splitHelmManifest(ctx context.Context, manifest string, parsed map[string]helmResourceID, budget *helmAliasBudget) (map[helmResourceID]string, []helmResourceID, error) {
	docs := map[helmResourceID]string{}
	var order []helmResourceID
	var itemErr error
	add := func(id helmResourceID, doc string) {
		if previous, ok := docs[id]; ok && previous != doc {
			itemErr = errHelmConflict
		}
		order = append(order, id)
		docs[id] = doc
	}
	reader := utilyaml.NewYAMLReader(bufio.NewReader(strings.NewReader(manifest)))
	for {
		if err := context.Cause(ctx); err != nil {
			return nil, nil, err
		}
		raw, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return docs, order, itemErr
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
		// Helm prefixes each document with its template filename. Different
		// templates can produce exactly the same resource.
		if bytes.HasPrefix(raw, []byte("# Source: ")) {
			_, raw, _ = bytes.Cut(raw, []byte("\n"))
			raw = bytes.TrimSpace(raw)
		}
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
		items, shared := &res.Items, false
		if items.Kind == yaml.AliasNode && items.Alias != nil {
			items, shared = items.Alias, true
		}
		if items.Kind != yaml.SequenceNode {
			continue
		}
		for i, item := range items.Content {
			// Expand before Decode so that it cannot follow aliases outside
			// the shared budget. Discovery needs every item or none of them.
			standalone, err := budget.withoutAliases(ctx, item, shared)
			if err != nil {
				return nil, nil, err
			}
			var id helmResourceID
			if standalone == nil || standalone.Decode(new(any)) != nil || standalone.Decode(&id) != nil || id.Kind == "" {
				itemErr = fmt.Errorf("cannot read item %d in Helm List", i+1)
				continue
			}
			text, err := yaml.Marshal(standalone)
			if err != nil {
				return nil, nil, err
			}
			add(id, strings.TrimSpace(string(text)))
		}
	}
}

// An item can refer to anchors in other List entries. Copy the nodes to
// preserve their tags and quoting. Skip the entire item on a circular alias.
func (budget *helmAliasBudget) withoutAliases(ctx context.Context, item *yaml.Node, shared bool) (*yaml.Node, error) {
	var err error
	path := make(map[*yaml.Node]bool)
	var copyNode func(*yaml.Node) *yaml.Node
	copyNode = func(n *yaml.Node) *yaml.Node {
		if ctx.Err() != nil {
			err = context.Cause(ctx)
			return nil
		}
		if n.Kind == yaml.AliasNode {
			n = n.Alias
			if n == nil || path[n] {
				return nil
			}
			path[n] = true
			defer delete(path, n)
		}
		if shared || len(path) > 0 {
			budget.nodes--
			budget.bytes -= len(n.Value) + len(n.Tag) + len(n.HeadComment) + len(n.LineComment) + len(n.FootComment)
			if budget.nodes < len(n.Content) || budget.bytes < 0 {
				err = errHelmAliasLimit
				return nil
			}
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
	standalone := copyNode(item)
	return standalone, err
}

// Helm removes disabled dependencies from both the chart and its metadata.
// Recover their conditions and tags from the packaged chart before trying overrides.
func helmSettings(values chartutil.Values, raw []*loader.BufferedFile) (iter.Seq[map[string]any], error) {
	flags := enableEachDisabled(values)
	if len(raw) == 0 {
		return flags, nil
	}
	original, err := loader.LoadFiles(raw)
	if err != nil {
		return nil, err
	}
	// Helm reads tags before it imports subchart values, so take them now.
	tags := make(map[*chart.Dependency][]string)
	helmDependencyTags(original, nil, tags)

	// Let Helm apply aliases and subchart defaults without first pruning
	// the dependencies whose conditions we need to inspect.
	conditions := make(map[*chart.Dependency]string)
	visitHelmDependencies(original, "", func(_ string, dep *chart.Dependency) {
		if dep.Condition != "" {
			conditions[dep] = dep.Condition
		}
		dep.Condition, dep.Tags = "", nil
	})
	if len(conditions) == 0 && len(tags) == 0 {
		return flags, nil
	}
	if err := chartutil.ProcessDependenciesWithMerge(original, nil); err != nil {
		return nil, err
	}
	all, err := chartutil.CoalesceValues(original, nil)
	if err != nil {
		return nil, err
	}

	// Keyed by the joined keys: a tag name may itself contain a dot.
	paths := make(map[string][]string)
	rootTags, _ := values.Table("tags")
	visitHelmDependencies(original, "", func(prefix string, dep *chart.Dependency) {
		// Helm uses the first path that resolves to a boolean.
		for _, key := range strings.Split(strings.TrimSpace(conditions[dep]), ",") {
			if key == "" {
				continue
			}
			path := prefix + key
			value, _ := all.PathValue(path)
			enabled, ok := value.(bool)
			if !ok {
				continue
			}
			// Skip switches already covered by enableEachDisabled.
			current, _ := values.PathValue(path)
			standard := current == false && (path == "enabled" || strings.HasSuffix(path, ".enabled"))
			if !enabled && !standard {
				keys := strings.Split(path, ".")
				paths[strings.Join(keys, "\x00")] = keys
			}
			return
		}

		// A tag can also change another resource. Try each one separately.
		for _, name := range tags[dep] {
			if name == "enabled" && rootTags[name] == false {
				continue
			}
			paths["tags\x00"+name] = []string{"tags", name}
		}
	})
	return func(yield func(map[string]any) bool) {
		for setting := range flags {
			if !yield(setting) {
				return
			}
		}
		for _, path := range slices.Sorted(maps.Keys(paths)) {
			keys := paths[path]
			override := map[string]any{keys[len(keys)-1]: true}
			for _, key := range slices.Backward(keys[:len(keys)-1]) {
				override = map[string]any{key: override}
			}
			if !yield(override) {
				return
			}
		}
	}, nil
}

// Each chart checks its dependencies' tags against the root tags, falling
// back to its own defaults and those of the charts above it.
func helmDependencyTags(ch *chart.Chart, inherited any, out map[*chart.Dependency][]string) {
	tags := inherited
	switch parent := inherited.(type) {
	case nil:
		tags = ch.Values["tags"]
	case map[string]any:
		if own, ok := ch.Values["tags"].(map[string]any); ok {
			merged := maps.Clone(own)
			maps.Copy(merged, parent)
			tags = merged
		}
	}
	table, _ := tags.(map[string]any)
dependencies:
	for _, dep := range ch.Metadata.Dependencies {
		for _, name := range dep.Tags {
			switch table[name] {
			case false:
				out[dep] = append(out[dep], name)
			case true:
				// One true tag already enables this dependency.
				delete(out, dep)
				continue dependencies
			}
		}
	}
	for _, child := range ch.Dependencies() {
		helmDependencyTags(child, tags, out)
	}
}

func visitHelmDependencies(ch *chart.Chart, prefix string, visit func(string, *chart.Dependency)) {
	for _, dep := range ch.Metadata.Dependencies {
		visit(prefix, dep)
	}
	for _, child := range ch.Dependencies() {
		visitHelmDependencies(child, prefix+child.Name()+".", visit)
	}
}

// Templates can check a nested flag independently of its parent.
func enableEachDisabled(values map[string]any) iter.Seq[map[string]any] {
	return func(yield func(map[string]any) bool) {
		if values["disabled"] == true && !yield(map[string]any{"disabled": false}) {
			return
		}
		if values["enabled"] == false && !yield(map[string]any{"enabled": true}) {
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
