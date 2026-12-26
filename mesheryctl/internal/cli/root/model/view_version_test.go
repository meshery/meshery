package model

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

func TestViewSaveKeepsBothVersions(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	oldToken := utils.TokenFlag
	defer func() { utils.TokenFlag = oldToken }()
	utils.TokenFlag = utils.GetToken(t)
	utils.SetupMeshkitLoggerTesting(t, false)
	mesheryctlflags.InitValidators(ModelCmd)
	defer utils.ResetCommandFlags(ModelCmd, t)

	oldFolder := utils.MesheryFolder
	utils.MesheryFolder = t.TempDir() // save into a throwaway folder
	defer func() { utils.MesheryFolder = oldFolder }()

	cases := []struct {
		id      string
		display string
		version string
		release string
	}{
		{"11111111-1111-4111-8111-111111111111", "Demo", "v1.0.0", ""},
		{"22222222-2222-4222-8222-222222222222", "Demo", "v2.0.0", ""},
		{"33333333-3333-4333-8333-333333333333", "Demo", "", ""},
		{"44444444-4444-4444-8444-444444444444", "Blank", "   ", ""},
		{"55555555-5555-4555-8555-555555555555", "NGINX", "v1.0.0", "2.7.2"},
		{"66666666-6666-4666-8666-666666666666", "NGINX", "v1.0.0", "2.7.3"},
	}
	for _, tc := range cases {
		body := `{"total_count":1,"models":[{"id":"` + tc.id + `","version":"` + tc.version + `","name":"demo","displayName":"` + tc.display + `","model":{"version":"` + tc.release + `"}}]}`
		httpmock.RegisterResponder("GET",
			testContext.BaseURL+"/api/registry/models?id="+tc.id+"&page=0&pagesize=10",
			httpmock.NewStringResponder(200, body))

		ModelCmd.SetArgs([]string{"view", tc.id, "--save"})
		if err := ModelCmd.Execute(); err != nil {
			t.Fatal(err)
		}
	}

	files, err := filepath.Glob(filepath.Join(utils.MesheryFolder, "model_*"))
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(files))
	for i, f := range files {
		got[i] = filepath.Base(f)
	}
	want := []string{
		"model_Blank.yaml",
		"model_Demo.yaml",
		"model_Demo_v1.0.0.yaml",
		"model_Demo_v2.0.0.yaml",
		"model_NGINX_2.7.2_v1.0.0.yaml",
		"model_NGINX_2.7.3_v1.0.0.yaml",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("want %v, got %v", want, got)
	}
}
