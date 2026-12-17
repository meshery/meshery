package handlers

import (
	"fmt"
	"iter"
	"maps"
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
)

// Check the budget between renders. The normal import is always kept.
const disabledHelmSearchLimit = 20 * time.Second

type helmResourceID struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
}

// Mark optional resources ignored so that export and deploy leave them out.
func disabledHelmComponents(ch *chart.Chart, manifest string, reg *registry.RegistryManager, log logger.Handler) []*component.ComponentDefinition {
	warn := func(err error) {
		if err != nil && log != nil {
			log.Warn(fmt.Errorf("some disabled resources of the Helm chart were not imported: %w", err))
		}
	}

	disabled, err := disabledHelmResources(ch, manifest, disabledHelmSearchLimit)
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
func disabledHelmResources(ch *chart.Chart, manifest string, limit time.Duration) (string, error) {
	deadline := time.Now().Add(limit)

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
	enabled, _ := splitHelmManifest(manifest, nil)
	parsed := make(map[string]helmResourceID, len(enabled))
	for id, doc := range enabled {
		parsed[doc] = id
	}

	// Ignore content that changes even with identical inputs, e.g. a random password.
	rerendered, err := renderHelmChart(raw, nil)
	if err != nil {
		return "", err
	}
	again, _ := splitHelmManifest(rerendered, parsed)
	for id, doc := range enabled {
		if got, ok := again[id]; ok && got != doc {
			enabled[id] = ""
		}
	}

	found := map[helmResourceID]bool{}
	var disabled []string
	for ok {
		if time.Now().After(deadline) {
			err = fmt.Errorf("stopped rendering the chart after %s", limit)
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
				batch[i], _ = renderHelmChart(raw, setting)
			})
			override, ok = next()
		}
		wg.Wait()
		for _, rendered := range batch {
			docs, order := splitHelmManifest(rendered, parsed)
			if !keepsHelmResources(docs, enabled) {
				continue
			}
			for _, id := range order {
				if _, active := enabled[id]; active || found[id] {
					continue
				}
				found[id] = true
				// Keep just this document, not the entire rendered chart.
				disabled = append(disabled, strings.Clone(docs[id]))
			}
		}
	}

	return strings.Join(disabled, "\n---\n"), err
}

func keepsHelmResources(docs, enabled map[helmResourceID]string) bool {
	for id, want := range enabled {
		got, ok := docs[id]
		if !ok || (want != "" && got != want) {
			return false
		}
	}
	return true
}

func renderHelmChart(raw []*loader.BufferedFile, override map[string]any) (string, error) {
	chart, err := loader.LoadFiles(raw)
	if err != nil {
		return "", err
	}
	chart.Values = chartutil.MergeTables(override, chart.Values)

	return files.ConvertHelmChartToKubernetesManifest(files.IdentifiedFile{Type: core.HelmChart, ParsedFile: chart})
}

// Reuse the identity of unchanged documents instead of decoding them again.
func splitHelmManifest(manifest string, parsed map[string]helmResourceID) (map[helmResourceID]string, []helmResourceID) {
	docs := map[helmResourceID]string{}
	var order []helmResourceID
	for _, doc := range strings.Split("\n"+manifest, "\n---") {
		doc = strings.TrimSpace(doc)
		id, ok := parsed[doc]
		if !ok {
			if err := yaml.Unmarshal([]byte(doc), &id); err != nil || id.Kind == "" {
				continue
			}
		}
		if _, ok := docs[id]; !ok {
			order = append(order, id)
		}
		docs[id] = doc
	}

	return docs, order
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
