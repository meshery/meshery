package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The fixture is the repository's own seeded aws-ecs-controller model. Its
// edge-binding-reference-ftbrz relationship is one of the definitions the
// scheduled model sync kept rewriting from the Relationships sheet with the
// misspelled kind Taskdefination (meshery/meshery#25107).
const (
	fixtureModel = "models/aws-ecs-controller/v1.10.0"
	ftbrz        = "v1.0.0/relationships/edge-binding-reference-ftbrz.json"
)

// syncRepo commits the fixture model to a new repository, as the sync's
// checkout of master, and returns the repository and the committed ftbrz
// definition.
func syncRepo(t *testing.T) (string, []byte) {
	t.Helper()
	// Isolate git from the machine's configuration (signing, hooks, identity).
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := t.TempDir()
	copyTree(t, filepath.Join(repoRoot(t), fixtureModel), filepath.Join(dir, fixtureModel))
	runGit(t, dir, "init", "-q")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "-c", "user.name=sync", "-c", "user.email=sync@example.com", "commit", "-q", "-m", "models")
	committed := readFile(t, filepath.Join(dir, fixtureModel, ftbrz))
	if !bytes.Contains(committed, []byte(`"kind": "TaskDefinition"`)) {
		t.Fatalf("fixture %s no longer selects TaskDefinition; pick another fixture", ftbrz)
	}
	return dir, committed
}

// sheetVersion is what the sync writes from the uncorrected sheet row: the
// committed definition with the kind misspelled.
func sheetVersion(committed []byte) []byte {
	return bytes.Replace(committed, []byte(`"kind": "TaskDefinition"`), []byte(`"kind": "Taskdefination"`), 1)
}

func TestGuardRestoresADefinitionTheSyncRewroteWithAMisspelledKind(t *testing.T) {
	dir, committed := syncRepo(t)
	file := filepath.Join(dir, fixtureModel, ftbrz)
	writeFile(t, file, sheetVersion(committed))

	var out bytes.Buffer
	if err := run(dir, "models", &out); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, file); !bytes.Equal(got, committed) {
		t.Errorf("ftbrz was not restored to its committed definition:\n%s", got)
	}
	if want := "restored " + fixtureModel + "/" + ftbrz + ": the sync wrote aws-ecs-controller/Taskdefination"; !strings.Contains(out.String(), want) {
		t.Errorf("output does not report %q:\n%s", want, out.String())
	}
}

func TestGuardCarriesTheCommittedDefinitionIntoAVersionTheSyncAdds(t *testing.T) {
	dir, committed := syncRepo(t)
	newVersion := "models/aws-ecs-controller/v1.11.0"
	copyTree(t, filepath.Join(dir, fixtureModel), filepath.Join(dir, newVersion))
	repoint := func(b []byte) []byte {
		return bytes.Replace(b, []byte(`"version": "v1.10.0"`), []byte(`"version": "v1.11.0"`), 1)
	}
	file := filepath.Join(dir, newVersion, ftbrz)
	writeFile(t, file, repoint(sheetVersion(committed)))

	var out bytes.Buffer
	if err := run(dir, "models", &out); err != nil {
		t.Fatal(err)
	}
	if got, want := readFile(t, file), repoint(committed); !bytes.Equal(got, want) {
		t.Errorf("v1.11.0 ftbrz is not the committed v1.10.0 definition pointed at v1.11.0:\n%s", got)
	}
	if want := "carried " + fixtureModel + "/" + ftbrz + " forward to " + newVersion + "/" + ftbrz; !strings.Contains(out.String(), want) {
		t.Errorf("output does not report %q:\n%s", want, out.String())
	}
}

func TestGuardDropsANewDefinitionNothingCommittedCorrects(t *testing.T) {
	dir, committed := syncRepo(t)
	file := filepath.Join(dir, fixtureModel, "v1.0.0/relationships/edge-binding-reference-newrow.json")
	writeFile(t, file, sheetVersion(committed))

	var out bytes.Buffer
	if err := run(dir, "models", &out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("the new definition naming Taskdefination was kept (stat error %v)", err)
	}
	if !strings.Contains(out.String(), "dropped "+fixtureModel+"/v1.0.0/relationships/edge-binding-reference-newrow.json") {
		t.Errorf("output does not report the dropped definition:\n%s", out.String())
	}
}

func TestGuardKeepsASyncEditThatNamesOnlyModelledKinds(t *testing.T) {
	dir, committed := syncRepo(t)
	file := filepath.Join(dir, fixtureModel, ftbrz)
	edited := bytes.Replace(committed, []byte(`"description": ""`), []byte(`"description": "A Service runs a TaskDefinition"`), 1)
	writeFile(t, file, edited)

	var out bytes.Buffer
	if err := run(dir, "models", &out); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, file); !bytes.Equal(got, edited) {
		t.Errorf("the sync's valid edit was not kept:\n%s", got)
	}
	if strings.Contains(out.String(), "Held back") {
		t.Errorf("output reports a held-back definition:\n%s", out.String())
	}
}

func TestGuardFailsWhenASeededSelectorNamesAKindItsModelLost(t *testing.T) {
	dir, _ := syncRepo(t)
	if err := os.Remove(filepath.Join(dir, fixtureModel, "v1.0.0/components/TaskDefinition.json")); err != nil {
		t.Fatal(err)
	}

	err := run(dir, "models", &bytes.Buffer{})
	if err == nil {
		t.Fatal("run succeeded although ftbrz selects TaskDefinition, which the model no longer has")
	}
	if want := fixtureModel + "/" + ftbrz + ": aws-ecs-controller/TaskDefinition"; !strings.Contains(err.Error(), want) {
		t.Errorf("error does not name %q: %v", want, err)
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for range 8 {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			if _, err := os.Stat(filepath.Join(dir, "models")); err == nil {
				return dir
			}
		}
		dir = filepath.Dir(dir)
	}
	t.Fatal("could not locate the repository root from " + dir)
	return ""
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), 0o755)
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), raw, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func readFile(t *testing.T, p string) []byte {
	t.Helper()
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func writeFile(t *testing.T, p string, raw []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		t.Fatal(err)
	}
}
