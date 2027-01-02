package models

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	meshmodel "github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/meshkit/models/registration"
	meshkitUtils "github.com/meshery/meshkit/utils"
	"github.com/spf13/viper"
)

var ModelsPath = "../../models"

// versionInfo holds information about a version directory
type versionInfo struct {
	dirName string
	modTime time.Time
	dirPath string
}

// GetModelDirectoryPaths returns one model-definition directory per model: the
// definition directory inside each model's newest version directory.
//
// For every model the version directories are sorted in descending order and
// only the newest (sortedVersionDirs[0]) is used; older versions are not
// consulted. A model's components and relationships are therefore seeded solely
// from its newest version, so a model whose relationships live only in an older
// version will not have them registered. Within that newest version,
// getLatestModelDefDir selects the most recently modified definition directory.
func GetModelDirectoryPaths(modelPath string) ([]string, error) {
	dirEntries := []string{}

	// Read all model directories (e.g., accurate, kubernetes)
	modelsDirs, err := os.ReadDir(modelPath)
	if err != nil {
		return dirEntries, meshkitUtils.ErrReadDir(err, fmt.Sprintf("failed to read models directory '%s'", modelPath))
	}

	for _, modelDir := range modelsDirs {
		if !modelDir.IsDir() {
			continue
		}

		modelName := modelDir.Name()
		modelVersionsDirPath := filepath.Join(modelPath, modelName)

		// Get all version directories sorted in descending order (latest first)
		sortedVersionDirs, err := meshkitUtils.GetAllVersionDirsSortedDesc(modelVersionsDirPath)
		if err != nil {
			continue
		}
		if len(sortedVersionDirs) == 0 {
			continue
		}
		// NOTE
		// Temporarily:  remove this once the connection and credentials of k8s is written to repective version is implemented in the generator, and the namespace bug (where the component isNamespace is incorrectly marked as true) is resolved.
		// if modelName == "kubernetes" {
		// 	sortedVersionDirs[0] = "../../models/kubernetes/v1.32.0-alpha.3"
		// }
		modelDefDirPath, err := getLatestModelDefDir(sortedVersionDirs[0])
		if err != nil {
			continue
		}
		dirEntries = append(dirEntries, modelDefDirPath)
	}

	return dirEntries, nil
}

// getLatestModelDefDir returns the path to the latest model definition directory based on modification time
func getLatestModelDefDir(latestVersionDirPath string) (string, error) {
	entries, err := os.ReadDir(latestVersionDirPath)
	if err != nil {
		return "", meshkitUtils.ErrReadDir(err, fmt.Sprintf("failed to read model definition directory '%s'", latestVersionDirPath))
	}

	if len(entries) == 0 {
		return "", nil
	}

	modelDefs := []versionInfo{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		defDirPath := filepath.Join(latestVersionDirPath, entry.Name())
		fi, err := os.Stat(defDirPath)
		if err != nil {
			continue
		}

		modelDefs = append(modelDefs, versionInfo{
			dirName: entry.Name(),
			modTime: fi.ModTime(),
			dirPath: defDirPath,
		})
	}

	if len(modelDefs) == 0 {
		return "", nil
	}

	sort.Slice(modelDefs, func(i, j int) bool {
		return modelDefs[i].modTime.After(modelDefs[j].modTime)
	})

	return modelDefs[0].dirPath, nil
}

// RunSeedStage runs one seeding stage, converting a panic inside it into a
// logged, structured error.
//
// Nine of the ten stages run in a bare goroutine - the boot goroutine in
// cmd/main.go and the two paths that reseed after a reset
// (handlers.ResetSystemDatabase and the GraphQL resyncCluster hard reset) -
// where Go gives a panic no second chance. The tenth, boot's "content" stage,
// runs synchronously on main's own goroutine, where a panic unwinds main and
// exits just as surely. Either shape takes down the whole process, HTTP
// listener included, which is not a proportionate response to a seeding fault
// - a Meshery Server with an incomplete registry is still useful, and the
// operator can read the error and act on it, whereas a server that exits at
// boot leaves them with a crash loop and no UI to read it in
// (meshery/meshery#21584).
//
// Each stage is wrapped separately so one faulting stage does not skip the
// others.
//
// The cover is bounded by what recover can reach: only panics on the wrapped
// stage's own goroutine. A stage that itself spawns a goroutine - SeedKeys
// does, in keys_helper.go - leaves that goroutine outside this recover, so
// each such spawn site recovers on its own goroutine instead: SeedKeys
// reports through ErrSeedingStagePanic, exactly as a stage panic caught here.
// A wrapper cannot reach a child goroutine, so any future stage that spawns
// one must recover where it spawns, not here.
func RunSeedStage(log logger.Handler, stage string, fn func()) {
	defer func() {
		if r := recover(); r != nil {
			log.Error(ErrSeedingStagePanic(stage, r, debug.Stack()))
		}
	}()
	fn()
}

// SeedComponents registers the latest versions of models, leaving out the
// bundled Kubernetes model when REGISTER_STATIC_K8S is false.
func SeedComponents(log logger.Handler, hc *HandlerConfig, regm *meshmodel.RegistryManager, db *database.Handler) {
	regErrorStore := NewRegistrationFailureLogHandler()
	regHelper := registration.NewRegistrationHelper(utils.UI, regm, regErrorStore)
	modelDirPaths, err := GetModelDirectoryPaths(ModelsPath)
	if err != nil {
		log.Error(ErrSeedingComponents(err))
	}

	// Only cmd/main.go sets the default of true, so an unset value must not read as false.
	skipK8s := viper.IsSet("REGISTER_STATIC_K8S") && !viper.GetBool("REGISTER_STATIC_K8S")
	k8sModelPath := filepath.Join(ModelsPath, "kubernetes") + string(filepath.Separator)

	for _, dirPath := range modelDirPaths {
		if skipK8s && strings.HasPrefix(dirPath, k8sModelPath) {
			log.Info("Skipping registration of the bundled Kubernetes model: REGISTER_STATIC_K8S is false")
			continue
		}
		dir := NewModelDir(dirPath)
		regHelper.Register(dir)
	}

	RegistryLog(log, hc, regm, regErrorStore)

	// Registration has now put every connection definition in the registry and
	// created the registrant Connections they describe. Seeding is folded in
	// here, rather than left to each caller, so that every path that rebuilds
	// the registry - boot, database reset, hard reset - seeds too.
	SeedConnections(log, db, regm)
}
