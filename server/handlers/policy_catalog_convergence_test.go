package handlers

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/meshery/meshery/server/models"
	gopolicies "github.com/meshery/meshery/server/policies"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/meshmodel/entity"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/meshkit/models/registration"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/sirupsen/logrus"
)

// knownUnsettledCatalogDesigns lists the catalog designs, by catalog ID, that are
// still changing when EvaluateDesign reaches its depth limit, with the reason. See
// meshery#25697. Remove a design once a fix lets it settle.
var knownUnsettledCatalogDesigns = map[string]string{
	// Relationships write different values to the same field, so the value alternates.
	"2fdf5dcb-a3c0-4c2c-a64f-a3943ac87d5f": "All relationships: several Roles for the roleRef of one RoleBinding",
	"479108bc-c07d-4a25-aa02-40d63451f10b": "All relationships: several Roles for the roleRef of one RoleBinding",
	"7b717cb2-24a1-4f4a-976e-ef1c9a982696": "All relationships: several Roles for the roleRef of one RoleBinding",
	"df959bcd-09c8-40b1-bf58-47ad6be30cd7": "EC2-CONTROLLER: several Roles for the roleRef of one RoleBinding",
	"8f7e1431-3885-4ebf-9ef7-d2ec64bd4eb5": "EC2-CONTROLLER-DESIGN: several Roles for the roleRef of one RoleBinding",
	"bef1a2a2-9ae0-4d43-a277-13e8acd8149d": "Rajshree: several Roles for the roleRef of one RoleBinding",
	"a674263f-2e62-49e5-a986-2585b13c6591": "Understanding Relationships: several Roles for the roleRef of one RoleBinding",
	"f4328c69-513c-4fa9-af37-27a2f1475cdf": "Understanding Relationships: several Roles for the roleRef of one RoleBinding",
	"33307744-8085-4f09-9dda-28666c6bb8c1": "rabbitmq-cluster-operator: two Roles for the roleRef of one RoleBinding",
	"c266e87c-48c4-48f7-9b01-b26de6c5c6ed": "TierGate API Gateway Architecture: a Service's targetPort and protocol for one containerPort",
	"aaeda8bd-2133-4e52-bc3f-5014babb23a1": "LoxiLB Multi-Cloud VPN & Connectivity: two Namespaces for one StorageAccount",
	"7464feb1-450a-47d8-b03c-4318a4b62589": "treafik-enterprise-architecture.yaml: two Services for the matchLabels and containerPort of one Deployment",

	// Only 100 identified relationships are approved per policy per pass, so alias
	// Containers are added and deleted on alternate passes.
	"bbd15978-2924-48be-bac2-cdfc5331bfb2": "Bank of Anthos: approval limit",
}

type depthLimitRecorder struct {
	logger.Handler
	reached bool
}

func (r *depthLimitRecorder) Warnf(format string, args ...interface{}) {
	if format == evaluationDepthLimitWarning {
		r.reached = true
	}
	r.Handler.Warnf(format, args...)
}

// seedErrorReporter fails the test on every error that registration records and then
// skips past, which would otherwise leave definitions out of the registry unnoticed.
type seedErrorReporter struct {
	t   *testing.T
	dir string
}

// AddInvalidDefinition does nothing, because registration reports the same failure
// through InsertEntityRegError.
func (r *seedErrorReporter) AddInvalidDefinition(string, error) {}

func (r *seedErrorReporter) InsertEntityRegError(_, _ string, entityType entity.EntityType, entityName string, err error) {
	r.t.Errorf("seeding %s: %s %q: %v", r.dir, entityType, entityName, err)
}

type catalogDesignFile struct {
	id   string
	path string
}

func catalogDesignFiles(t *testing.T) []catalogDesignFile {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "..", "docs", "data", "catalog", "*", "*", "design.yml"))
	if err != nil {
		t.Fatalf("listing catalog designs: %v", err)
	}
	sort.Strings(paths)
	files := make([]catalogDesignFile, 0, len(paths))
	for _, p := range paths {
		files = append(files, catalogDesignFile{id: filepath.Base(filepath.Dir(filepath.Dir(p))), path: p})
	}
	return files
}

// TestCatalogDesignsSettleWithinDepthLimit runs every catalog design checked into
// docs/data/catalog through EvaluateDesign with a registry seeded from models/ as
// the server seeds it at boot, and checks that each design reaches a pass with no
// component changes before the depth limit.
//
// It takes several minutes, so it is skipped with -short; the Catalog Convergence
// workflow runs it when the catalog, the models or the evaluation code change.
func TestCatalogDesignsSettleWithinDepthLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping catalog convergence test in short mode")
	}

	base := newTestLogger(t)
	base.SetLevel(logrus.ErrorLevel)

	// A file-backed database lets the parallel subtests share the seeded registry;
	// each connection to an in-memory SQLite database would see an empty one.
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "registry.db"), Logger: base})
	if err != nil {
		t.Fatalf("opening registry database: %v", err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	rm, err := registry.NewRegistryManager(&db)
	if err != nil {
		t.Fatalf("creating registry manager: %v", err)
	}
	modelDirs, err := models.GetModelDirectoryPaths(filepath.Join("..", "..", "models"))
	if err != nil {
		t.Fatalf("listing model directories: %v", err)
	}
	seedErrors := &seedErrorReporter{t: t}
	regHelper := registration.NewRegistrationHelper(t.TempDir(), rm, seedErrors)
	seedStart := time.Now()
	for _, dir := range modelDirs {
		seedErrors.dir = dir
		regHelper.Register(registration.NewDir(dir))
	}
	t.Logf("seeded %d model directories in %s", len(modelDirs), time.Since(seedStart))
	if t.Failed() {
		t.Fatal("the registry is incomplete, so the designs were not evaluated")
	}

	files := catalogDesignFiles(t)
	if len(files) == 0 {
		t.Fatal("no catalog designs found under docs/data/catalog")
	}

	seen := make(map[string]bool, len(files))
	for _, f := range files {
		seen[f.id] = true
		raw, err := os.ReadFile(f.path)
		if err != nil {
			t.Fatalf("reading %s: %v", f.path, err)
		}
		var design pattern.PatternFile
		if err := json.Unmarshal(raw, &design); err != nil {
			t.Errorf("decoding %s (%s) as a v1beta1 design: %v", f.path, f.id, err)
			continue
		}

		t.Run(f.id, func(t *testing.T) {
			t.Parallel()
			rec := &depthLimitRecorder{Handler: base}
			h := &Handler{log: rec, registryManager: rm, GoEngine: gopolicies.NewGoEngine(base)}
			if _, err := h.EvaluateDesign(context.Background(), pattern.EvaluationRequest{Design: design}, MAX_RE_EVALUATION_DEPTH); err != nil {
				t.Fatalf("evaluating %q (%s): %v", design.Name, f.path, err)
			}

			_, known := knownUnsettledCatalogDesigns[f.id]
			switch {
			case rec.reached && !known:
				t.Errorf("%q (%s, %s) does not settle within %d passes; fix it, or add it to knownUnsettledCatalogDesigns with the reason", design.Name, f.id, f.path, MAX_RE_EVALUATION_DEPTH)
			case !rec.reached && known:
				t.Errorf("%q (%s, %s) now settles; remove it from knownUnsettledCatalogDesigns", design.Name, f.id, f.path)
			}
		})
	}

	for id := range knownUnsettledCatalogDesigns {
		if !seen[id] {
			t.Errorf("knownUnsettledCatalogDesigns lists %s, which is not in docs/data/catalog", id)
		}
	}
}
