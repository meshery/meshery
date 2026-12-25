package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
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
// still changing when EvaluateDesign reaches its depth limit, with the reason
// found in meshery#25697. Remove a design once a fix lets it settle.
var knownUnsettledCatalogDesigns = map[string]string{
	// RBAC binding and reference relationships rename Roles and bindings back and forth.
	"2fdf5dcb-a3c0-4c2c-a64f-a3943ac87d5f": "All relationships: RBAC rename",
	"479108bc-c07d-4a25-aa02-40d63451f10b": "All relationships: RBAC rename",
	"7b717cb2-24a1-4f4a-976e-ef1c9a982696": "All relationships: RBAC rename",
	"4213db96-87ad-4829-9553-d3c6fdaa9206": "Azure Service Operator: RBAC rename",
	"df959bcd-09c8-40b1-bf58-47ad6be30cd7": "EC2-CONTROLLER: RBAC rename",
	"8f7e1431-3885-4ebf-9ef7-d2ec64bd4eb5": "EC2-CONTROLLER-DESIGN: RBAC rename",
	"e958fd44-4a43-4096-9cd5-ef1e9204996f": "KEDA Setup: RBAC rename",
	"b304db7a-0d0d-4a4b-8e1d-cf6d578229d7": "Meshery Ingress TLS with cert-manager: RBAC rename",
	"f176d529-767d-485b-a68d-79db3f6e8dd2": "Multi tenancy Virtual Cluster: RBAC rename",
	"bef1a2a2-9ae0-4d43-a277-13e8acd8149d": "Rajshree: RBAC rename",
	"a674263f-2e62-49e5-a986-2585b13c6591": "Understanding Relationships: RBAC rename",
	"f4328c69-513c-4fa9-af37-27a2f1475cdf": "Understanding Relationships: RBAC rename",
	"41c80476-8147-4e7e-adaa-1da35c1103a4": "cert-manager-v1.18.2.tgz: RBAC rename",
	"dc027e0a-ae6c-4d44-9d48-76d41322902a": "datadog-3.127.1.tgz: RBAC rename",
	"e81a4aaa-fda4-4840-88ef-5d4a6a831553": "datadog-3.127.1.tgz: RBAC rename",
	"736a8f97-c3f8-4481-888a-1eff27414caa": "node-feature-discovery: RBAC rename",
	"33307744-8085-4f09-9dda-28666c6bb8c1": "rabbitmq-cluster-operator: RBAC rename",

	// Only 100 identified relationships are approved per policy per pass, so alias
	// Containers are added and deleted on alternate passes.
	"bbd15978-2924-48be-bac2-cdfc5331bfb2": "Bank of Anthos: approval limit",

	// Configuration alternates between two values; cause not found yet.
	"c266e87c-48c4-48f7-9b01-b26de6c5c6ed": "TierGate API Gateway Architecture: containerPort alternates with \"TCP\"",
	"aaeda8bd-2133-4e52-bc3f-5014babb23a1": "LoxiLB Multi-Cloud VPN & Connectivity: StorageAccount namespace alternates",
	"7464feb1-450a-47d8-b03c-4318a4b62589": "treafik-enterprise-architecture.yaml: matchLabels and containerPort alternate",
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

// seedErrorRecorder collects the errors that registration records and then skips
// past, which would otherwise leave definitions out of the registry unnoticed.
type seedErrorRecorder struct {
	errs []string
}

func (r *seedErrorRecorder) AddInvalidDefinition(path string, err error) {
	r.errs = append(r.errs, fmt.Sprintf("%s: %v", path, err))
}

func (r *seedErrorRecorder) InsertEntityRegError(hostname, modelName string, entityType entity.EntityType, entityName string, err error) {
	r.errs = append(r.errs, fmt.Sprintf("%s %s of model %q (%s): %v", entityType, entityName, modelName, hostname, err))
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
// docs/data/catalog through EvaluateDesign with the Go engine and a registry seeded
// from models/ as the server seeds it at boot, and checks that each design reaches
// a pass with no component changes before the depth limit.
//
// It takes several minutes, so it is skipped with -short; the Catalog Convergence
// workflow runs it when the catalog, the models or the evaluation code change.
func TestCatalogDesignsSettleWithinDepthLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping catalog convergence test in short mode")
	}
	setViperForTest(t, "USE_GO_POLICY_ENGINE", true)

	base := newTestLogger(t)
	base.SetLevel(logrus.ErrorLevel)

	// A file-backed database lets the parallel subtests share the seeded registry;
	// each connection to an in-memory SQLite database would see an empty one.
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "registry.db"), Logger: base})
	if err != nil {
		t.Fatalf("opening registry database: %v", err)
	}
	rm, err := registry.NewRegistryManager(&db)
	if err != nil {
		t.Fatalf("creating registry manager: %v", err)
	}
	modelDirs, err := models.GetModelDirectoryPaths(filepath.Join("..", "..", "models"))
	if err != nil {
		t.Fatalf("listing model directories: %v", err)
	}
	seedErrors := &seedErrorRecorder{}
	regHelper := registration.NewRegistrationHelper(t.TempDir(), rm, seedErrors)
	seedStart := time.Now()
	for _, dir := range modelDirs {
		regHelper.Register(registration.NewDir(dir))
	}
	t.Logf("seeded %d model directories in %s", len(modelDirs), time.Since(seedStart))
	if len(seedErrors.errs) > 0 {
		t.Fatalf("seeding the registry recorded %d errors:\n%s", len(seedErrors.errs), strings.Join(seedErrors.errs, "\n"))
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
