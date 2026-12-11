package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"

	meshkitutils "github.com/meshery/meshkit/utils"
	"github.com/meshery/schemas/models/v1beta2/relationship"
	"github.com/tidwall/sjson"

	"github.com/meshery/meshery/server/policies"
)

// guard decides, against HEAD - in the workflow, the master the sync is about
// to commit on, after the pre-commit pull - what each relationship definition
// the sync wrote may keep.
type guard struct {
	root      string
	modelsDir string
	index     *policies.SelectorKindIndex
	committed map[string]bool
	out       io.Writer
	heldBack  int
}

// run holds back the relationship definitions under modelsDir (relative to the
// repository root) that the sync changed or added with unknown selector kinds,
// then fails if any seeded definition still names one.
func run(root, modelsDir string, out io.Writer) error {
	index, err := policies.NewSelectorKindIndex(filepath.Join(root, modelsDir))
	if err != nil {
		return err
	}
	committed, err := gitPaths(root, "ls-tree", "-r", "--name-only", "-z", "HEAD", "--", modelsDir)
	if err != nil {
		return err
	}
	changed, err := gitPaths(root, "diff", "--name-only", "-z", "HEAD", "--", modelsDir)
	if err != nil {
		return err
	}
	added, err := gitPaths(root, "ls-files", "-z", "--others", "--exclude-standard", "--", modelsDir)
	if err != nil {
		return err
	}

	g := &guard{root: root, modelsDir: modelsDir, index: index, committed: map[string]bool{}, out: out}
	for _, p := range committed {
		g.committed[p] = true
	}
	written := append(changed, added...)
	sort.Strings(written)
	for _, p := range written {
		if path.Base(path.Dir(p)) != "relationships" || path.Ext(p) != ".json" {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, p)); os.IsNotExist(err) {
			continue
		}
		if err := g.check(p); err != nil {
			return err
		}
	}
	if g.heldBack > 0 {
		if _, err := fmt.Fprintf(out, "Held back %s. Correct their selector kinds in the Relationships sheet of the Integrations spreadsheet.\n", definitions(g.heldBack)); err != nil {
			return err
		}
	} else if _, err := fmt.Fprintln(out, "Every relationship definition the sync wrote names kinds its model has."); err != nil {
		return err
	}

	violations, err := index.SeededViolations()
	if err != nil {
		return err
	}
	if len(violations) > 0 {
		files := make([]string, 0, len(violations))
		for file := range violations {
			files = append(files, file)
		}
		sort.Strings(files)
		lines := make([]string, 0, len(files))
		for _, file := range files {
			shown := file
			if rel, err := filepath.Rel(root, file); err == nil {
				shown = filepath.ToSlash(rel)
			}
			lines = append(lines, fmt.Sprintf("  %s: %s", shown, strings.Join(violations[file], ", ")))
		}
		return fmt.Errorf("these seeded relationship definitions name a kind their model does not have, and no committed definition replaces them:\n%s", strings.Join(lines, "\n"))
	}
	return nil
}

// check keeps what the sync wrote at p when every selector kind is known, and
// otherwise keeps the committed definition.
func (g *guard) check(p string) error {
	written, err := os.ReadFile(filepath.Join(g.root, p))
	if err != nil {
		return err
	}
	unknown, err := g.unknownKinds(p, written)
	if err != nil || len(unknown) == 0 {
		return err
	}
	g.heldBack++
	kinds := strings.Join(unknown, ", ")

	if g.committed[p] {
		previous, err := git(g.root, "show", "HEAD:"+p)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(g.out, "restored %s: the sync wrote %s, which its model does not have\n", p, kinds); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(g.root, p), previous, 0o644)
	}

	source, carried, err := g.carryForward(p)
	if err != nil {
		return err
	}
	if source != "" {
		if _, err := fmt.Fprintf(g.out, "carried %s forward to %s: the sync wrote %s, which its model does not have\n", source, p, kinds); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(g.root, p), carried, 0o644)
	}
	if _, err := fmt.Fprintf(g.out, "dropped %s: the sync wrote %s, which its model does not have, and no committed version corrects it\n", p, kinds); err != nil {
		return err
	}
	return os.Remove(filepath.Join(g.root, p))
}

// carryForward returns the newest committed definition of the same file in
// another version of p's model, pointed at p's model version, provided its
// selector kinds are all known. A sheet row applies to every model version, so
// the committed copies of one file differ only in model.model.version.
func (g *guard) carryForward(p string) (string, []byte, error) {
	rel := strings.Split(strings.TrimPrefix(p, g.modelsDir+"/"), "/")
	if len(rel) != 5 {
		return "", nil, nil
	}
	model, version, defVersion, name := rel[0], rel[1], rel[2], rel[4]
	versionDirs, err := meshkitutils.GetAllVersionDirsSortedDesc(filepath.Join(g.root, g.modelsDir, model))
	if err != nil {
		return "", nil, err
	}
	for _, dir := range versionDirs {
		other := filepath.Base(dir)
		source := path.Join(g.modelsDir, model, other, defVersion, "relationships", name)
		if other == version || !g.committed[source] {
			continue
		}
		previous, err := git(g.root, "show", "HEAD:"+source)
		if err != nil {
			return "", nil, err
		}
		carried, err := sjson.SetBytes(previous, "model.model.version", version)
		if err != nil {
			return "", nil, fmt.Errorf("pointing %s at %s: %w", source, version, err)
		}
		unknown, err := g.unknownKinds(source, carried)
		if err != nil {
			return "", nil, err
		}
		if len(unknown) == 0 {
			return source, carried, nil
		}
	}
	return "", nil, nil
}

func (g *guard) unknownKinds(p string, raw []byte) ([]string, error) {
	definition := &relationship.RelationshipDefinition{}
	if err := json.Unmarshal(raw, definition); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", p, err)
	}
	return g.index.UnknownSelectorKinds(definition), nil
}

func definitions(n int) string {
	if n == 1 {
		return "1 relationship definition"
	}
	return fmt.Sprintf("%d relationship definitions", n)
}

// git runs git in dir and returns its standard output.
func git(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// gitPaths runs a git command that prints NUL-separated paths.
func gitPaths(dir string, args ...string) ([]string, error) {
	out, err := git(dir, args...)
	if err != nil {
		return nil, err
	}
	paths := []string{}
	for _, p := range strings.Split(string(out), "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths, nil
}
