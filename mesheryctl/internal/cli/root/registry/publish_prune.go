package registry

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
	meshkitUtils "github.com/meshery/meshkit/utils"
)

const (
	publishedModelsManifestFile = ".published-models.json"
	dryRunPreviewLimit          = 10
)

type publishLayout struct {
	manifestDir string
	pagesRoot   string
	imgsRoot    string
	system      string
	format      string
}

type publishPlan struct {
	hasManifest bool
	current     []string
	add         []string
	update      []string
	remove      []string
}

func isSafeModelSlug(slug string) bool {
	if slug == "" || slug == "." || slug == ".." {
		return false
	}
	return !strings.ContainsAny(slug, "/\\")
}

func publishSlugForModel(sys string, m meshkitRegistryUtils.ModelCSV) string {
	if sys == "remote-provider" {
		return m.Model
	}
	return meshkitUtils.FormatName(m.Model)
}

func collectPublishSlugs(sys string, modelList []meshkitRegistryUtils.ModelCSV) ([]string, error) {
	seen := make(map[string]string, len(modelList))
	slugs := make([]string, 0, len(modelList))
	for _, m := range modelList {
		slug := publishSlugForModel(sys, m)
		if !isSafeModelSlug(slug) {
			return nil, fmt.Errorf("unsafe model slug %q", slug)
		}
		if prevModel, ok := seen[slug]; ok {
			return nil, fmt.Errorf("duplicate model slug %q for models %q and %q", slug, prevModel, m.Model)
		}
		seen[slug] = m.Model
		slugs = append(slugs, slug)
	}
	sort.Strings(slugs)
	return slugs, nil
}

func resolveMesheryIOPagesRoot(modelsOut string) (string, error) {
	cleaned := filepath.Clean(modelsOut)
	segments := strings.Split(filepath.ToSlash(cleaned), "/")
	for i, seg := range segments {
		if seg == "meshery.io" {
			prefix := strings.Join(segments[:i], string(filepath.Separator))
			if filepath.IsAbs(cleaned) && prefix == "" {
				prefix = string(filepath.Separator)
			}
			return filepath.Abs(filepath.Join(prefix, "meshery.io", "collections", "_models"))
		}
	}
	return "", fmt.Errorf("website output format %q requires models output path %q to contain a %q path segment", "js", modelsOut, "meshery.io")
}

func resolvePublishLayout(sys, format, modelsOut, imgsOut string) (publishLayout, error) {
	layout := publishLayout{
		system: sys,
		format: format,
	}

	var err error
	if sys == "website" && format == "js" {
		layout.manifestDir, err = filepath.Abs(modelsOut)
		if err != nil {
			return publishLayout{}, err
		}
		layout.pagesRoot, err = resolveMesheryIOPagesRoot(modelsOut)
		if err != nil {
			return publishLayout{}, err
		}
	} else {
		if sys == "remote-provider" && filepath.IsAbs(modelsOut) {
			layout.manifestDir = filepath.Clean(modelsOut)
		} else {
			layout.manifestDir, err = filepath.Abs(filepath.Join("../", modelsOut))
			if err != nil {
				return publishLayout{}, err
			}
		}
		layout.pagesRoot = layout.manifestDir
	}

	layout.imgsRoot, err = filepath.Abs(filepath.Join("../", imgsOut))
	if err != nil {
		return publishLayout{}, err
	}

	return layout, nil
}

func (l publishLayout) manifestPath() string {
	return filepath.Join(l.manifestDir, publishedModelsManifestFile)
}

func loadPublishedManifest(path string) ([]string, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}

	var raw []string
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, false, fmt.Errorf("invalid %s: %w", publishedModelsManifestFile, err)
	}
	if raw == nil {
		return nil, false, fmt.Errorf("invalid %s: expected JSON array of model slugs", publishedModelsManifestFile)
	}

	seen := make(map[string]struct{}, len(raw))
	slugs := make([]string, 0, len(raw))
	for _, s := range raw {
		if !isSafeModelSlug(s) {
			return nil, false, fmt.Errorf("invalid %s: unsafe model slug %q", publishedModelsManifestFile, s)
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		slugs = append(slugs, s)
	}
	sort.Strings(slugs)
	return slugs, true, nil
}

func savePublishedManifest(path string, slugs []string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	normalized := make([]string, 0, len(slugs))
	seen := make(map[string]struct{}, len(slugs))
	for _, s := range slugs {
		if !isSafeModelSlug(s) {
			return fmt.Errorf("unsafe model slug %q", s)
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		normalized = append(normalized, s)
	}
	sort.Strings(normalized)

	data, err := json.MarshalIndent(normalized, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, publishedModelsManifestFile+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanupTmp = false
	return nil
}

func (l publishLayout) pageExistsOnDisk(slug string) bool {
	if !isSafeModelSlug(slug) {
		return false
	}
	var target string
	switch {
	case l.system == "remote-provider":
		target = filepath.Join(l.pagesRoot, slug, "model.json")
	case l.format == "md":
		target = filepath.Join(l.pagesRoot, slug, "index.md")
	case l.format == "mdx":
		target = filepath.Join(l.pagesRoot, slug, "index.mdx")
	case l.format == "js":
		target = filepath.Join(l.pagesRoot, slug, slug+".md")
	default:
		return false
	}
	_, err := os.Stat(target)
	return err == nil
}

func buildPublishPlan(layout publishLayout, currentSlugs []string, prune bool) (publishPlan, error) {
	if prune && len(currentSlugs) == 0 {
		return publishPlan{}, fmt.Errorf("refusing to prune: source data contains no models")
	}
	prevSlugs, hasManifest, err := loadPublishedManifest(layout.manifestPath())
	if err != nil {
		return publishPlan{}, err
	}

	plan := publishPlan{
		hasManifest: hasManifest,
		current:     currentSlugs,
	}

	if !hasManifest {
		for _, slug := range currentSlugs {
			if layout.pageExistsOnDisk(slug) {
				plan.update = append(plan.update, slug)
			} else {
				plan.add = append(plan.add, slug)
			}
		}
		return plan, nil
	}

	prevSet := make(map[string]struct{}, len(prevSlugs))
	for _, s := range prevSlugs {
		prevSet[s] = struct{}{}
	}
	currSet := make(map[string]struct{}, len(currentSlugs))
	for _, s := range currentSlugs {
		currSet[s] = struct{}{}
		if _, ok := prevSet[s]; ok {
			plan.update = append(plan.update, s)
		} else {
			plan.add = append(plan.add, s)
		}
	}
	for _, s := range prevSlugs {
		if _, ok := currSet[s]; !ok {
			plan.remove = append(plan.remove, s)
		}
	}
	return plan, nil
}

func formatDryRunSlugs(slugs []string) string {
	if len(slugs) == 0 {
		return ""
	}
	if len(slugs) <= dryRunPreviewLimit {
		return "   (" + strings.Join(slugs, ", ") + ")"
	}
	return "   (" + strings.Join(slugs[:dryRunPreviewLimit], ", ") + ", ...)"
}

func logPublishPlan(plan publishPlan, prune bool) {
	toRemove := plan.remove
	if !prune {
		toRemove = nil
	}
	utils.Log.Info(fmt.Sprintf("Models to add:     %d%s", len(plan.add), formatDryRunSlugs(plan.add)))
	utils.Log.Info(fmt.Sprintf("Models to update:  %d", len(plan.update)))
	if prune && !plan.hasManifest {
		utils.Log.Info(fmt.Sprintf("Models to remove:  unknown (no %s manifest yet; this publish will seed it and pruning will take effect on subsequent runs)", publishedModelsManifestFile))
	} else {
		utils.Log.Info(fmt.Sprintf("Models to remove:  %d%s", len(toRemove), formatDryRunSlugs(toRemove)))
	}
	utils.Log.Info("Dry run: no files were written or removed.")
}

func safeSubdir(root, slug string) (string, error) {
	if !isSafeModelSlug(slug) {
		return "", fmt.Errorf("unsafe model slug %q", slug)
	}
	target := filepath.Join(root, slug)
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("model path %q escapes root directory %q", target, root)
	}
	return target, nil
}

type activeDirEntry struct {
	info     os.FileInfo
	resolved string
}

func resolveCleanPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return filepath.Clean(resolved)
	}
	return filepath.Clean(path)
}

func newActiveDirEntry(path string) (activeDirEntry, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return activeDirEntry{}, false
	}
	return activeDirEntry{
		info:     info,
		resolved: resolveCleanPath(path),
	}, true
}

func pathWithinOrEqual(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func overlapsActiveDir(path string, actives []activeDirEntry) bool {
	info, statErr := os.Stat(path)
	if statErr != nil {
		return false
	}
	resolvedTarget := resolveCleanPath(path)
	for _, active := range actives {
		if active.info != nil && os.SameFile(info, active.info) {
			return true
		}
		if active.resolved != "" && (pathWithinOrEqual(resolvedTarget, active.resolved) || pathWithinOrEqual(active.resolved, resolvedTarget)) {
			return true
		}
	}
	return false
}

func pruneOrphanedModels(layout publishLayout, removeSlugs, currentSlugs []string) error {
	activeImgs := make(map[string]struct{}, len(currentSlugs))
	activeDirs := make([]activeDirEntry, 0, len(currentSlugs)*2)
	for _, s := range currentSlugs {
		activePagePath, err := safeSubdir(layout.pagesRoot, s)
		if err != nil {
			return err
		}
		if entry, ok := newActiveDirEntry(activePagePath); ok {
			activeDirs = append(activeDirs, entry)
		}
		imgSlug := meshkitUtils.FormatName(s)
		activeImgs[imgSlug] = struct{}{}
		activeImgPath, err := safeSubdir(layout.imgsRoot, imgSlug)
		if err != nil {
			return err
		}
		if entry, ok := newActiveDirEntry(activeImgPath); ok {
			activeDirs = append(activeDirs, entry)
		}
	}

	type pruneTarget struct {
		slug    string
		pageDir string
		imgDir  string
	}
	targets := make([]pruneTarget, 0, len(removeSlugs))
	for _, slug := range removeSlugs {
		pageDir, err := safeSubdir(layout.pagesRoot, slug)
		if err != nil {
			return err
		}
		if overlapsActiveDir(pageDir, activeDirs) {
			pageDir = ""
		}
		imgSlug := meshkitUtils.FormatName(slug)
		resolvedImgDir, err := safeSubdir(layout.imgsRoot, imgSlug)
		if err != nil {
			return err
		}
		imgDir := ""
		if _, keep := activeImgs[imgSlug]; !keep && !overlapsActiveDir(resolvedImgDir, activeDirs) {
			imgDir = resolvedImgDir
		}
		targets = append(targets, pruneTarget{
			slug:    slug,
			pageDir: pageDir,
			imgDir:  imgDir,
		})
	}

	for _, t := range targets {
		if t.pageDir != "" {
			if err := os.RemoveAll(t.pageDir); err != nil {
				return err
			}
		}
		if t.imgDir != "" {
			if err := os.RemoveAll(t.imgDir); err != nil {
				return err
			}
		}
		if t.pageDir != "" || t.imgDir != "" {
			utils.Log.Infof("Pruned orphaned model: %s", t.slug)
		}
	}
	return nil
}

func finalizePublishState(layout publishLayout, plan publishPlan, prune bool) error {
	if prune && !plan.hasManifest {
		utils.Log.Infof("No %s manifest found yet; seeding manifest with %d models (pruning will take effect on subsequent runs).", publishedModelsManifestFile, len(plan.current))
	}
	if prune && len(plan.remove) > 0 {
		if err := pruneOrphanedModels(layout, plan.remove, plan.current); err != nil {
			return err
		}
	}
	manifestSlugs := plan.current
	if !prune && len(plan.remove) > 0 {
		manifestSlugs = make([]string, 0, len(plan.current)+len(plan.remove))
		manifestSlugs = append(manifestSlugs, plan.current...)
		manifestSlugs = append(manifestSlugs, plan.remove...)
	}
	return savePublishedManifest(layout.manifestPath(), manifestSlugs)
}
