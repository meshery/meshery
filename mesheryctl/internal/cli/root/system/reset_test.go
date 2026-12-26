package system

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/constants"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	log "github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
)

// This is a Unit test
func TestResetCmd(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	configPath := utils.CopyMeshconfigFixture(t, filepath.Join(currDir, "testdata", "reset", "TestResetContexts.yaml"))
	utils.SetupCustomContextEnv(t, configPath)
	// `-c local2` and `-y` are bound to package-level variables that cobra
	// never resets, so clear them or later tests run against local2 with
	// confirmation prompts skipped.
	t.Cleanup(BreakupFunc)

	httpmock.Activate()
	t.Cleanup(httpmock.DeactivateAndReset)
	org := constants.GetMesheryGitHubOrg()
	repo := constants.GetMesheryGitHubRepo()
	const releaseTag = "v1.0.0"
	releasesURL := "https://github.com/" + org + "/" + repo + "/releases"
	composeURL := "https://raw.githubusercontent.com/" + org + "/" + repo + "/" + releaseTag + "/install/docker/docker-compose.yaml"
	httpmock.RegisterResponder(
		http.MethodGet,
		releasesURL,
		httpmock.NewStringResponder(http.StatusOK, `<a href="/releases/tag/`+releaseTag+`">`+releaseTag+`</a>`),
	)
	httpmock.RegisterResponder(
		http.MethodGet,
		composeURL,
		httpmock.NewStringResponder(http.StatusOK, "services: {}\n"),
	)
	for _, manifestURL := range []string{utils.OperatorURL, utils.BrokerURL, utils.MeshsyncURL} {
		httpmock.RegisterResponder(
			http.MethodGet,
			manifestURL,
			httpmock.NewStringResponder(http.StatusOK, "apiVersion: v1\n"),
		)
	}
	expectedURLs := []string{releasesURL, composeURL, utils.OperatorURL, utils.BrokerURL, utils.MeshsyncURL}

	tests := []utils.CmdTestInput{
		//Test for platform docker
		{
			Name:             "Reset the meshery config file with docker platform",
			Args:             []string{"reset", "-y", "-c", "local2"},
			ExpectedResponse: "reset_docker.output.golden",
		},
		//(As the unit test workflow is triggered, the version of the k8 keeps changing when downloading manifest files, which affect the unit test workflow )
		//Test for platform kubernetes
		// {
		// 	Name:             "Reset the meshery config file with kubernetes platform",
		// 	Args:             []string{"reset", "-y", "-c", "local"},
		// 	ExpectedResponse: "reset_kubernetes.output.golden",
		// },
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			// setting up log to grab logs
			b := utils.SetupMeshkitLoggerTesting(t, false)
			SystemCmd.SetOut(b)
			SystemCmd.SetArgs(tt.Args)
			err = SystemCmd.Execute()
			if err != nil {
				t.Error(err)
			}
			//Collecting the actual response
			actualResponse := b.String()

			testdataDir := filepath.Join(currDir, "testdata/reset/")
			golden := utils.NewGoldenFile(t, tt.ExpectedResponse, testdataDir)

			if *update {
				golden.Write(actualResponse)
			}

			//Collecting the expected response
			expectedResponse := golden.Load()

			//Comparing the expected response with the actual response
			assert.Equal(t, expectedResponse, actualResponse)

			callCounts := httpmock.GetCallCountInfo()
			for _, u := range expectedURLs {
				assert.GreaterOrEqual(t, callCounts[http.MethodGet+" "+u], 1, "expected %s to be fetched", u)
			}
		})
	}
	//Removing the files and directory that were created during the test
	RemoveFileAndDirectory()
}

func RemoveFileAndDirectory() {
	// Removing the meshery.yaml file
	// from the directory
	removeMesheryYaml := os.Remove("meshery.yaml")
	if removeMesheryYaml != nil {
		log.Fatal(removeMesheryYaml)
	}

	// Removing the .meshery directory
	removeMesheryHiddenDirectory := os.RemoveAll(".meshery")
	if removeMesheryHiddenDirectory != nil {
		log.Fatal(removeMesheryHiddenDirectory)
	}
}
