package adapter

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRemoveMesh(t *testing.T) {
	utils.SetupContextEnv(t)

	// initialize mock server for handling requests
	utils.StartMockery(t)

	// create a test helper
	testContext := utils.NewTestHelper(t)

	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	fixturesDir := filepath.Join(currDir, "fixtures")
	tests := []struct {
		Name             string
		Args             []string
		URLs             []utils.MockURL
		Token            string
		ExpectedResponse string
		ExpectError      bool
	}{
		{
			Name: "Test Remove Linkerd ",
			Args: []string{"remove", "--yes", "linkerd", "--contexts", "all"},
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/system/sync",
					Response:     "sync.golden",
					ResponseCode: 200,
				},
				{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/system/adapter/operation?" + clustersQuery,
					Response:     "deploy.golden",
					ResponseCode: 200,
				},
			},
			ExpectedResponse: "remove.linkerd.output.golden",
			Token:            filepath.Join(fixturesDir, "token.golden"),
			ExpectError:      false,
		},
		{
			Name: "Test Remove Linkerd with Namespace",
			Args: []string{"remove", "--yes", "linkerd", "--namespace", "linkerd-ns", "--contexts", "all"},
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/system/sync",
					Response:     "sync.golden",
					ResponseCode: 200,
				},
				{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/system/adapter/operation?" + clustersQuery,
					Response:     "deploy.golden",
					ResponseCode: 200,
				},
			},
			ExpectedResponse: "remove.linkerd-namespace.output.golden",
			Token:            filepath.Join(fixturesDir, "token.golden"),
			ExpectError:      false,
		},
		{
			Name: "Test Remove Cilium ",
			Args: []string{"remove", "--yes", "cilium", "service", "mesh", "--contexts", "all"},
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/system/sync",
					Response:     "sync.golden",
					ResponseCode: 200,
				},
				{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/system/adapter/operation?" + clustersQuery,
					Response:     "deploy.golden",
					ResponseCode: 200,
				},
			},
			ExpectedResponse: "remove.cilium.output.golden",
			Token:            filepath.Join(fixturesDir, "token.golden"),
			ExpectError:      false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.Name, func(t *testing.T) {
			t.Cleanup(func() { utils.ResetCommandFlags(AdapterCmd, t) })
			mockClusters(t, testContext.BaseURL)
			for _, url := range tc.URLs {
				apiResponse := utils.NewGoldenFile(t, url.Response, fixturesDir).Load()
				// mock response
				httpmock.RegisterResponder(url.Method, url.URL,
					httpmock.NewStringResponder(url.ResponseCode, apiResponse))
			}
			utils.TokenFlag = tc.Token
			// Expected response
			testdataDir := filepath.Join(currDir, "testdata")
			golden := utils.NewGoldenFile(t, tc.ExpectedResponse, testdataDir)
			buff := utils.SetupMeshkitLoggerTesting(t, false)
			cmd := AdapterCmd
			cmd.SetArgs(tc.Args)
			cmd.SetOut(buff)
			err := cmd.Execute()
			if err != nil {
				// if we're supposed to get an error
				if tc.ExpectError {
					// write it in file
					if *update {
						golden.Write(err.Error())
					}
					expectedResponse := golden.Load()

					utils.Equals(t, expectedResponse, err.Error())
					return
				}
				t.Fatal(err)
			}
			// response being printed in console
			actualResponse := buff.String()

			// write it in file
			if *update {
				golden.Write(actualResponse)
			}
			expectedResponse := golden.Load()
			assert.Equal(t, expectedResponse, actualResponse)
		})
		t.Log("Mesh Deploy test Passed")
	}
	utils.StopMockery(t)
}

func TestRemoveMeshConfirmation(t *testing.T) {
	const removalPrompt = "Adapter 'linkerd' will be removed from 2 Kubernetes cluster(s): east (https://east.example.com:6443), west (https://west.example.com:6443)."
	for _, tc := range []struct {
		name, input, connections, flag, wantError string
		wantPosts                                 int
		wantPrompt                                bool
	}{
		{name: "decline", input: "n\n", connections: clustersConnectionsBody, wantPrompt: true},
		{name: "yes", flag: "--yes", connections: clustersConnectionsBody, wantPosts: 1},
		{name: "zero clusters", flag: "-y", connections: `{"totalCount":0,"connections":[]}`, wantError: "No Kubernetes cluster is connected"},
		{name: "EOF", connections: clustersConnectionsBody, wantError: "--yes", wantPrompt: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := utils.InitTestEnvironment(t)
			t.Cleanup(func() {
				utils.StopMockery(t)
				utils.ResetCommandFlags(AdapterCmd, t)
			})
			utils.TokenFlag = utils.GetToken(t)
			clusterURL := ctx.BaseURL + "/" + clustersConnectionsPath
			operationURL := ctx.BaseURL + "/api/system/adapter/operation?" + clustersQuery
			httpmock.RegisterResponder("GET", ctx.BaseURL+"/api/system/sync", httpmock.NewStringResponder(200,
				utils.NewGoldenFile(t, "sync.golden", "fixtures").Load()))
			httpmock.RegisterResponder("GET", clusterURL, httpmock.NewStringResponder(200, tc.connections))
			httpmock.RegisterResponder("GET", ctx.BaseURL+"/"+clustersContextsPath,
				httpmock.NewStringResponder(200, clustersContextsBody))
			httpmock.RegisterResponder("POST", operationURL, httpmock.NewStringResponder(200,
				utils.NewGoldenFile(t, "deploy.golden", "fixtures").Load()))

			input, err := os.CreateTemp(t.TempDir(), "stdin")
			require.NoError(t, err)
			originalStdin := os.Stdin
			os.Stdin = input
			t.Cleanup(func() {
				os.Stdin = originalStdin
				_ = input.Close()
			})
			_, err = input.WriteString(tc.input)
			require.NoError(t, err)
			_, err = input.Seek(0, 0)
			require.NoError(t, err)

			args := []string{"remove", "linkerd", "--contexts", "all"}
			if tc.flag != "" {
				args = append(args, tc.flag)
			}
			AdapterCmd.SetArgs(args)
			AdapterCmd.SetOut(utils.SetupMeshkitLoggerTesting(t, false))

			stdoutR, stdoutW, err := os.Pipe()
			require.NoError(t, err)
			originalStdout := os.Stdout
			os.Stdout = stdoutW
			t.Cleanup(func() {
				os.Stdout = originalStdout
				_ = stdoutR.Close()
				_ = stdoutW.Close()
			})

			err = AdapterCmd.Execute()
			os.Stdout = originalStdout
			if tc.wantError == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.wantError)
			}
			require.NoError(t, stdoutW.Close())
			out, err := io.ReadAll(stdoutR)
			require.NoError(t, err)
			if tc.wantPrompt {
				assert.Contains(t, string(out), removalPrompt)
			} else {
				assert.Empty(t, string(out))
			}

			calls := httpmock.GetCallCountInfo()
			assert.Equal(t, 1, calls["GET "+clusterURL])
			assert.Equal(t, tc.wantPosts, calls["POST "+operationURL])
		})
	}
}

// TestRemoveRejectsNon2xx pins that a cluster rejecting the removal makes the
// command fail without reporting the infrastructure as removed.
func TestRemoveRejectsNon2xx(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusBadRequest} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			ctx := utils.InitTestEnvironment(t)
			t.Cleanup(func() {
				utils.StopMockery(t)
				utils.ResetCommandFlags(AdapterCmd, t)
			})
			output := utils.SetupMeshkitLoggerTesting(t, false)
			utils.TokenFlag = utils.GetToken(t)
			httpmock.RegisterResponder(http.MethodGet, ctx.BaseURL+"/api/system/sync", httpmock.NewStringResponder(200,
				utils.NewGoldenFile(t, "sync.golden", "fixtures").Load()))
			mockClusters(t, ctx.BaseURL)
			httpmock.RegisterResponder(http.MethodPost, ctx.BaseURL+"/api/system/adapter/operation?"+clustersQuery,
				httpmock.NewStringResponder(status, `{"message":"rejected"}`))

			AdapterCmd.SetArgs([]string{"remove", "--yes", "linkerd", "--contexts", "all"})
			err := AdapterCmd.Execute()

			require.Error(t, err)
			assert.NotContains(t, output.String(), "infrastructure removed")
		})
	}
}

// TestRemoveTargetsOneCluster pins that an explicit connection ID reaches the
// adapter operation as that cluster's context ID.
func TestRemoveTargetsOneCluster(t *testing.T) {
	ctx := utils.InitTestEnvironment(t)
	t.Cleanup(func() {
		utils.StopMockery(t)
		utils.ResetCommandFlags(AdapterCmd, t)
	})
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	utils.TokenFlag = utils.GetToken(t)
	httpmock.RegisterResponder(http.MethodGet, ctx.BaseURL+"/api/system/sync", httpmock.NewStringResponder(200,
		utils.NewGoldenFile(t, "sync.golden", "fixtures").Load()))
	mockClusters(t, ctx.BaseURL)

	removed := 0
	httpmock.RegisterResponder(http.MethodPost, ctx.BaseURL+"/api/system/adapter/operation?contexts=west-context-id",
		func(*http.Request) (*http.Response, error) {
			removed++
			return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
		})

	AdapterCmd.SetArgs([]string{"remove", "--yes", "linkerd", "--contexts", "9e107d9d-372b-4b55-9c1c-2d3f7a1b2c4d"})
	require.NoError(t, AdapterCmd.Execute())

	assert.Equal(t, 1, removed)
}
