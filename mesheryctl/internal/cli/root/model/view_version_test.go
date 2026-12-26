package model

import (
	"path/filepath"
	"testing"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

func TestViewSaveKeepsBothVersions(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	utils.TokenFlag = utils.GetToken(t)
	utils.SetupMeshkitLoggerTesting(t, false)
	mesheryctlflags.InitValidators(ModelCmd)

	oldFolder := utils.MesheryFolder
	utils.MesheryFolder = t.TempDir() // save into a throwaway folder
	defer func() { utils.MesheryFolder = oldFolder }()

	// two versions of one model
	models := map[string]string{
		"11111111-1111-4111-8111-111111111111": "v1.0.0",
		"22222222-2222-4222-8222-222222222222": "v2.0.0",
	}
	for id, version := range models {
		body := `{"total_count":1,"models":[{"id":"` + id + `","version":"` + version + `","name":"demo","displayName":"Demo"}]}`
		httpmock.RegisterResponder("GET",
			testContext.BaseURL+"/api/registry/models?id="+id+"&page=0&pagesize=10",
			httpmock.NewStringResponder(200, body))

		ModelCmd.SetArgs([]string{"view", id, "--save"})
		if err := ModelCmd.Execute(); err != nil {
			t.Fatal(err)
		}
	}

	files, _ := filepath.Glob(filepath.Join(utils.MesheryFolder, "model_*"))
	if len(files) != 2 ||
		filepath.Base(files[0]) != "model_Demo_v1.0.0.yaml" ||
		filepath.Base(files[1]) != "model_Demo_v2.0.0.yaml" {
		t.Fatalf("want model_Demo_v1.0.0.yaml and model_Demo_v2.0.0.yaml, got %v", files)
	}
}
