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

// An old design may have only its chart. Limit those renders separately
// so opening it never has to wait for optional settings on an import.
var legacyHelmRenders = make(chan struct{}, 2)

type helmResourceID struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
}

// Use the converted identity, including the namespace Kubernetes will use.
func helmComponentID(c *component.ComponentDefinition) helmResourceID {
	var id helmResourceID
	id.APIVersion, id.Kind, id.Metadata.Name = c.Component.Version, c.Component.Kind, c.DisplayName
	metadata, _ := c.Configuration["metadata"].(map[string]any)
	id.Metadata.Namespace, _ = metadata["namespace"].(string)
	if id.Metadata.Namespace == "" && c.Metadata.IsNamespaced {
		id.Metadata.Namespace = "default"
	}
	return id
}

func helmComponentKey(c *component.ComponentDefinition) string {
	id := helmComponentID(c)
	return strings.Join([]string{id.APIVersion, id.Kind, id.Metadata.Namespace, id.Metadata.Name}, "\x00")
}

// The key already compares namespaces, including an implicit "default".
// Compare everything else without changing the saved configuration.
func helmResourceContent(resource map[string]any) map[string]any {
	if resource == nil {
		return nil
	}
	config := maps.Clone(resource)
	metadata, _ := config["metadata"].(map[string]any)
	metadata = maps.Clone(metadata)
	delete(metadata, "namespace")
	config["metadata"] = metadata
	return config
}

// Mark optional resources ignored so that export and deploy leave them out.
func disabledHelmComponents(ctx context.Context, ch *chart.Chart, manifest string, reg *registry.RegistryManager, active []*component.ComponentDefinition) ([]*component.ComponentDefinition, error) {
	namespaced := make(map[helmResourceID]bool, len(active))
	for _, comp := range active {
		if comp.Metadata.IsNamespaced {
			namespaced[helmComponentID(comp)] = true
		}
	}
	disabled, discoveryErr := disabledHelmResources(ctx, ch, manifest, namespaced, disabledHelmSearchLimit)
	// A setting rejected by Helm leaves independent results usable.
	if disabled == "" || (discoveryErr != nil && !errors.Is(discoveryErr, errHelmSettingRejected)) {
		return nil, discoveryErr
	}

	design, err := pCore.NewPatternFileFromK8sManifest(disabled, "", false, reg)
	if err != nil {
		return nil, err
	}
	// The chart can spell the same namespace explicitly or leave it out.
	seen := make(map[helmResourceID]*component.ComponentDefinition, len(active)+len(design.Components))
	for _, comp := range active {
		seen[helmComponentID(comp)] = comp
	}
	optional := design.Components[:0]
	for _, comp := range design.Components {
		key := helmComponentID(comp)
		if prev := seen[key]; prev != nil {
			if !reflect.DeepEqual(helmResourceContent(prev.Configuration), helmResourceContent(comp.Configuration)) {
				return nil, errHelmConflict
			}
			continue
		}
		seen[key] = comp
		status := component.Ignored
		comp.Status = &status
		optional = append(optional, comp)
	}

	return optional, discoveryErr
}

// Try each setting on its own. A switch that replaces or reconfigures an
// existing resource cannot be represented by an extra component in the design.
func disabledHelmResources(ctx context.Context, ch *chart.Chart, manifest string, namespaced map[helmResourceID]bool, limit time.Duration) (string, error) {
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
	return searchHelmResources(ctx, manifest, namespaced, settings, func(override map[string]any, replacement string) (string, error) {
		return renderHelmChart(ctx, raw, override, replacement)
	})
}

func searchHelmResources(ctx context.Context, manifest string, namespaced map[helmResourceID]bool, settings iter.Seq[map[string]any], render func(map[string]any, string) (string, error)) (string, error) {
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

	// A literal tag can match one replacement for randAlphaNum. If the
	// defaults vary, compare both charts again using a different value.
	replacements := [...]string{"x", "y"}
	defaults := func(replacement string) (map[helmResourceID]string, error) {
		text, err := render(nil, replacement)
		if err != nil {
			return nil, err
		}
		docs, _, err := splitHelmManifest(ctx, text, parsed, budget)
		if err != nil {
			return nil, err
		}
		if len(docs) != len(enabled) || !containsHelmResources(docs, enabled, false) {
			return nil, errHelmRenderVaries
		}
		return docs, nil
	}
	again, err := defaults(replacements[0])
	if err != nil {
		return "", err
	}
	checkDefaults := func() error {
		current, err := defaults(replacements[0])
		if err != nil {
			return err
		}
		if !maps.EqualFunc(again, current, sameHelmResource) {
			return errHelmRenderVaries
		}
		return nil
	}
	alternate, err := defaults(replacements[1])
	if err != nil {
		return "", err
	}
	varies := !maps.EqualFunc(enabled, again, sameHelmResource) || !maps.EqualFunc(enabled, alternate, sameHelmResource)
	if varies {
		if err := checkDefaults(); err != nil {
			return "", err
		}
	}
	type result struct {
		override map[string]any
		manifest string
		err      error
	}
	var rejected []error
	// Many settings can fail for the same reason, which is kept only once.
	seen := map[string]bool{}
	reject := func(errs ...error) {
		for _, err := range errs {
			if err != nil && !seen[err.Error()] {
				seen[err.Error()] = true
				rejected = append(rejected, err)
			}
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
		var batch [2]result
		var wg sync.WaitGroup
		for i := range batch {
			if !ok {
				break
			}
			batch[i].override = override
			wg.Go(func() {
				// A chart can reject a setting without invalidating the rest.
				batch[i].manifest, batch[i].err = render(batch[i].override, "")
			})
			override, ok = next()
		}
		wg.Wait()
	candidates:
		for _, candidate := range batch {
			if candidate.err != nil {
				reject(candidate.err)
				continue
			}
			if candidate.manifest == "" {
				continue
			}
			docs, order, err := splitHelmManifest(ctx, candidate.manifest, parsed, budget)
			if err != nil {
				return "", err
			}
			if len(docs) <= len(enabled) {
				continue
			}
			alignHelmNamespaces(docs, enabled, namespaced)
			if !containsHelmResources(docs, enabled, !varies) {
				recheckDefaults = true
				continue
			}
			var comparison [2]map[helmResourceID]string
			if varies {
				// Render the pair in the same two slots. Parse in sequence so
				// the limits on YAML aliases apply across both documents.
				var pair [2]result
				for i, replacement := range replacements {
					wg.Go(func() {
						pair[i].manifest, pair[i].err = render(candidate.override, replacement)
					})
				}
				wg.Wait()
				if pair[0].err != nil || pair[1].err != nil {
					reject(pair[0].err, pair[1].err)
					continue
				}
				for i, expected := range [2]map[helmResourceID]string{again, alternate} {
					comparison[i], _, err = splitHelmManifest(ctx, pair[i].manifest, parsed, budget)
					if err != nil {
						return "", err
					}
					// The candidate had both the defaults and a new resource.
					// An empty render or List lost them all.
					if len(comparison[i]) == 0 {
						return "", errHelmRenderVaries
					}
					alignHelmNamespaces(comparison[i], expected, namespaced)
					if !containsHelmResources(comparison[i], expected, true) {
						// A timestamp may have changed during the search.
						recheckDefaults = true
						continue candidates
					}
				}
			}
			// One setting may add a ConfigMap and the worker that reads it.
			// On conflict, keep only the defaults, never a partial set.
			for id, doc := range docs {
				if i, ok := found[id]; ok && !sameHelmResource(disabled[i], doc) {
					return "", errHelmConflict
				}
			}
			for _, id := range order {
				// Do not save disabled Secrets or pass a nested List to the
				// importer, which could expand it into more Secrets.
				_, active := enabled[id]
				if _, ok := docs[id]; !ok || active || id.Kind == "Secret" || id.Kind == "List" {
					continue
				}
				if id.Metadata.Name == "" {
					return "", errHelmUnnamed
				}
				// A generated value in the default render may also be used
				// here, for example as a ConfigMap key. Never mix the two.
				if varies && (!sameHelmResource(comparison[0][id], docs[id]) || !sameHelmResource(comparison[1][id], docs[id])) {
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
	var discoveryErr error
	if renderErr := errors.Join(rejected...); renderErr != nil {
		discoveryErr = fmt.Errorf("%w: %w", errHelmSettingRejected, renderErr)
	}
	return strings.Join(disabled, "\n---\n"), discoveryErr
}

// Kubernetes places a namespaced resource without a namespace in "default".
// Match the active key when a setting only spells that namespace differently.
func alignHelmNamespaces(docs, want map[helmResourceID]string, namespaced map[helmResourceID]bool) {
	for id := range want {
		key, twin := id, id
		switch id.Metadata.Namespace {
		case "":
			key.Metadata.Namespace, twin.Metadata.Namespace = "default", "default"
		case "default":
			twin.Metadata.Namespace = ""
		default:
			continue
		}
		if _, ok := docs[id]; ok || !namespaced[key] {
			continue
		}
		got, ok := docs[twin]
		if _, active := want[twin]; !ok || active {
			continue
		}
		delete(docs, twin)
		docs[id] = got
	}
}

// The caller has matched resource IDs, including effective namespaces.
// A List item and a standalone document can describe the same object.
// Decode only differences and keep the original YAML for conversion.
func sameHelmResource(a, b string) bool {
	if a == b {
		return true
	}
	var left, right map[string]any
	if utilyaml.UnmarshalStrict([]byte(a), &left) != nil || utilyaml.UnmarshalStrict([]byte(b), &right) != nil {
		return false
	}
	return reflect.DeepEqual(helmResourceContent(left), helmResourceContent(right))
}

func containsHelmResources(docs, want map[helmResourceID]string, compareContent bool) bool {
	for id, expected := range want {
		if got, ok := docs[id]; !ok || (compareContent && !sameHelmResource(got, expected)) {
			return false
		}
	}
	return true
}

var (
	errHelmSettingRejected = errors.New("Helm could not render one or more optional settings")
	errHelmRenderVaries    = errors.New("the chart renders differently each time")
	errHelmConflict        = errors.New("the chart contains conflicting definitions of the same resource")
	errHelmUnnamed         = errors.New("the chart contains a resource without a name")
)

// Fix the output of direct randAlphaNum calls on a throwaway chart. The
// resources saved in the design always come from the unmodified templates.
var randomHelmText = regexp.MustCompile(`(\{\{-?\s*\(?\s*)randAlphaNum\s+([0-9]{1,4})(\s*\)?\s*(?:\||-?\}\}))`)

func fixHelmComparisonValues(ch *chart.Chart, replacement []byte) {
	for _, t := range ch.Templates {
		if bytes.Contains(t.Data, []byte("randAlphaNum")) {
			t.Data = randomHelmText.ReplaceAll(t.Data, replacement)
		}
	}
	for _, child := range ch.Dependencies() {
		fixHelmComparisonValues(child, replacement)
	}
}

func renderHelmChart(ctx context.Context, raw []*loader.BufferedFile, override map[string]any, replacement string) (string, error) {
	return runHelmRender(ctx, optionalHelmRenders, func() (string, error) {
		chart, err := loader.LoadFiles(raw)
		if err != nil {
			return "", err
		}
		if replacement != "" {
			fixHelmComparisonValues(chart, []byte(fmt.Sprintf(`${1}repeat ${2} %q${3}`, replacement)))
		}
		// MergeTables modifies its first argument. An override can be rendered more than once.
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
		if previous, ok := docs[id]; ok && !sameHelmResource(previous, doc) {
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
			// Missing or null items add nothing. Discovery cannot read any other value.
			if items.Kind != 0 && (items.Kind != yaml.ScalarNode || items.ShortTag() != "!!null") {
				itemErr = errors.New("cannot read items in Helm List")
			}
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
	// the dependencies whose conditions we need to inspect. Helm checks
	// conditions before importing values, so skip the imports too.
	conditions := make(map[*chart.Dependency]string)
	visitHelmDependencies(original, "", func(_ string, dep *chart.Dependency) {
		if dep.Condition != "" {
			conditions[dep] = dep.Condition
		}
		dep.Condition, dep.Tags, dep.ImportValues = "", nil, nil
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
