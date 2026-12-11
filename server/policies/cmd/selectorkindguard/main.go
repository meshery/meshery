// Command selectorkindguard keeps the scheduled model sync from committing a
// relationship definition whose selectors name a component kind their model
// does not have (meshery/meshery#25107).
//
// The sync regenerates every relationship definition from the Relationships
// sheet of the Integrations spreadsheet and commits the result to master. When
// a sheet row carries a misspelled kind, each corrected definition in the
// repository was overwritten again on the next run, and
// TestRelationshipSelectorKindsExistInTheirModel failed on master. This command
// runs between generation and the commit, from the repository root:
//
//	go run ./server/policies/cmd/selectorkindguard -models models
//
// For each relationship definition the sync changed or added whose selectors
// name an unknown kind, it keeps the committed definition: it restores the
// committed file, carries the newest committed version of the same file into a
// model version the sync added, or drops a new file nothing committed
// corrects. It then exits non-zero if any seeded definition still names an
// unknown kind, so the sync commits nothing that would fail that test.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	models := flag.String("models", "models", "models directory, relative to the current directory")
	flag.Parse()

	root, modelsDir, err := locate(*models)
	if err == nil {
		err = run(root, modelsDir, os.Stdout)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// locate returns the repository root and the models directory relative to it.
func locate(models string) (string, string, error) {
	top, err := git(".", "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", err
	}
	root, err := filepath.EvalSymlinks(strings.TrimSpace(string(top)))
	if err != nil {
		return "", "", err
	}
	abs, err := filepath.Abs(models)
	if err != nil {
		return "", "", err
	}
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return "", "", err
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", "", fmt.Errorf("models directory %s is outside the repository at %s", models, root)
	}
	return root, filepath.ToSlash(rel), nil
}
