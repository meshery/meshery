package system

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/constants"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

// composeFor returns a compose file whose Meshery image has the given tag.
func composeFor(tag string) string {
	return `services:
  meshery:
    image: meshery/meshery:` + tag + `
    ports: ["9081:9081"]
volumes:
  meshery-config:
    driver: local
`
}

// editedCompose is a compose file for v1.0.80 with changes made by hand.
const editedCompose = `# my changes
services:
    meshery:
        image: meshery/meshery:stable-v1.0.80 # pinned
        restart: always
        ports: ["9081:9081"]
    database:
        image: postgres:16
        environment: {POSTGRES_PASSWORD: x}
volumes:
    meshery-config:
`

const pinnedWatchtower = `    watchtower:
        image: containrrr/watchtower:1.7.1
`

// startImagePullRecorder points the Docker client at a server that accepts every
// request, and returns a function that lists the images it was asked to pull.
func startImagePullRecorder(t *testing.T) func() []string {
	t.Helper()
	var mu sync.Mutex
	var pulled []string
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.47")
		w.Header().Set("Ostype", "linux")
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/images/create") {
			mu.Lock()
			defer mu.Unlock()
			pulled = append(pulled, r.URL.Query().Get("fromImage")+":"+r.URL.Query().Get("tag"))
		}
		// The Id is read when an image is inspected after its pull.
		_, _ = w.Write([]byte(`{"Id":"sha256:` + strings.Repeat("0", 64) + `"}`))
	}))
	t.Cleanup(daemon.Close)
	t.Setenv("DOCKER_HOST", strings.Replace(daemon.URL, "http://", "tcp://", 1))
	t.Setenv("DOCKER_CONFIG", t.TempDir())
	t.Setenv("DOCKER_CONTEXT", "")

	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), pulled...)
	}
}

// TestUpdateDockerPullsLatestImages verifies that system update on Docker pulls
// the images of the version it saves in the meshconfig, and not those of the
// version the compose file was last written for.
func TestUpdateDockerPullsLatestImages(t *testing.T) {
	tests := []struct {
		name           string
		context        string
		compose        string // file that the last start left behind, if any
		skipReset      bool
		downloadStatus int
		wantDownloads  int
		wantPulled     []string // the latest Meshery image when not set
		wantErrCode    string
		wantErr        string
		wantVersion    string
		wantCompose    string // checked when set
	}{
		{
			name:           "pinned version",
			context:        "pinned",
			compose:        composeFor("stable-v1.0.80"),
			downloadStatus: http.StatusOK,
			wantDownloads:  1,
			wantVersion:    "latest",
		},
		{
			name:           "pinned version with --skip-reset keeps the compose file",
			context:        "pinned",
			compose:        editedCompose,
			skipReset:      true,
			downloadStatus: http.StatusOK,
			wantDownloads:  0,
			wantVersion:    "latest",
			wantCompose:    strings.Replace(editedCompose, "stable-v1.0.80", "stable-latest", 1),
		},
		{
			name:           "--skip-reset keeps a private registry",
			context:        "pinned",
			compose:        strings.Replace(editedCompose, "meshery/meshery:", "registry.example:5000/fork/meshery:", 1),
			skipReset:      true,
			downloadStatus: http.StatusOK,
			wantPulled:     []string{"registry.example:5000/fork/meshery:stable-latest", "docker.io/library/postgres:16"},
			wantVersion:    "latest",
			wantCompose:    strings.Replace(editedCompose, "meshery/meshery:stable-v1.0.80", "registry.example:5000/fork/meshery:stable-latest", 1),
		},
		{
			name:           "--skip-reset keeps a pinned watchtower",
			context:        "pinned",
			compose:        strings.Replace(editedCompose, "volumes:\n", pinnedWatchtower+"volumes:\n", 1),
			skipReset:      true,
			downloadStatus: http.StatusOK,
			wantPulled:     []string{"docker.io/meshery/meshery:stable-latest", "docker.io/library/postgres:16", "docker.io/containrrr/watchtower:1.7.1"},
			wantVersion:    "latest",
			wantCompose:    strings.NewReplacer("stable-v1.0.80", "stable-latest", "volumes:\n", pinnedWatchtower+"volumes:\n").Replace(editedCompose),
		},
		{
			name:           "--skip-reset keeps an image with a variable",
			context:        "pinned",
			compose:        strings.Replace(editedCompose, "stable-v1.0.80", "${TAG:-stable-v1.0.80}", 1),
			skipReset:      true,
			downloadStatus: http.StatusOK,
			wantPulled:     []string{"docker.io/meshery/meshery:stable-v1.0.80", "docker.io/library/postgres:16"},
			wantVersion:    "latest",
			wantCompose:    strings.Replace(editedCompose, "stable-v1.0.80", "${TAG:-stable-v1.0.80}", 1),
		},
		{
			name:           "--skip-reset without a compose file downloads it",
			context:        "pinned",
			skipReset:      true,
			downloadStatus: http.StatusOK,
			wantDownloads:  1,
			wantVersion:    "latest",
		},
		{
			name:           "--skip-reset leaves a broken compose file unchanged",
			context:        "pinned",
			compose:        "services: [\n",
			skipReset:      true,
			downloadStatus: http.StatusOK,
			wantDownloads:  0,
			wantErr:        "yaml: ",
			wantVersion:    "v1.0.80",
			wantCompose:    "services: [\n",
		},
		{
			name:           "already on latest",
			context:        "latest",
			compose:        composeFor("stable-latest"),
			downloadStatus: http.StatusOK,
			wantDownloads:  1,
			wantVersion:    "latest",
		},
		{
			name:           "compose file cannot be downloaded",
			context:        "pinned",
			compose:        composeFor("stable-v1.0.80"),
			downloadStatus: http.StatusNotFound,
			wantDownloads:  1,
			wantErrCode:    utils.ErrDownloadFileCode,
			wantVersion:    "v1.0.80",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateComposeGlobals(t)
			composeFile, releaseTag := utils.DockerComposeFile, utils.ReleaseTag
			cfgFile, defaultConfigPath := utils.CfgFile, utils.DefaultConfigPath
			silent, skipReset, prevContext, meshconfig := utils.SilentFlag, utils.SkipResetFlag, tempContext, utils.ViperMeshconfig
			t.Cleanup(func() {
				utils.DockerComposeFile, utils.ReleaseTag = composeFile, releaseTag
				utils.CfgFile, utils.DefaultConfigPath = cfgFile, defaultConfigPath
				utils.SilentFlag, utils.SkipResetFlag, tempContext, utils.ViperMeshconfig = silent, skipReset, prevContext, meshconfig
				viper.Reset()
			})

			configPath := utils.CopyMeshconfigFixture(t, filepath.Join("testdata", "update", "docker.yaml"))
			utils.SetupCustomContextEnv(t, configPath)
			utils.SetupMeshkitLoggerTesting(t, false)
			utils.DockerComposeFile = filepath.Join(t.TempDir(), "meshery.yaml")
			if tt.compose != "" {
				require.NoError(t, os.WriteFile(utils.DockerComposeFile, []byte(tt.compose), 0o600))
			}
			utils.SilentFlag, utils.SkipResetFlag, tempContext = true, tt.skipReset, tt.context

			pulledImages := startImagePullRecorder(t)
			utils.StartMockery(t)
			t.Cleanup(func() { utils.StopMockery(t) })
			repo := constants.GetMesheryGitHubOrg() + "/" + constants.GetMesheryGitHubRepo()
			httpmock.RegisterResponder(http.MethodGet, "https://github.com/"+repo+"/releases",
				httpmock.NewStringResponder(http.StatusOK, `<a href="/`+repo+`/releases/tag/v1.0.88">v1.0.88</a>`))
			httpmock.RegisterResponder(http.MethodGet, "https://github.com/"+repo+"/releases/tag/v1.0.80",
				httpmock.NewStringResponder(http.StatusOK, ""))
			composeURL := "https://raw.githubusercontent.com/" + repo + "/v1.0.88/install/docker/docker-compose.yaml"
			httpmock.RegisterResponder(http.MethodGet, composeURL,
				httpmock.NewStringResponder(tt.downloadStatus, composeFor("stable-latest")))

			err := updateCmd.RunE(updateCmd, nil)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				require.Empty(t, pulledImages())
			} else if tt.wantErrCode == "" {
				require.NoError(t, err)
				if tt.wantPulled != nil {
					require.ElementsMatch(t, tt.wantPulled, pulledImages())
				} else {
					require.Contains(t, pulledImages(), "docker.io/meshery/meshery:stable-latest")
					require.NotContains(t, pulledImages(), "docker.io/meshery/meshery:stable-v1.0.80")
				}
			} else {
				require.Equal(t, tt.wantErrCode, meshkiterrors.GetCode(err))
				require.Empty(t, pulledImages())
			}
			require.Equal(t, tt.wantDownloads, httpmock.GetCallCountInfo()[http.MethodGet+" "+composeURL])

			if tt.wantCompose != "" {
				compose, err := os.ReadFile(utils.DockerComposeFile)
				require.NoError(t, err)
				require.Equal(t, tt.wantCompose, string(compose))
			}

			saved := viper.New()
			saved.SetConfigFile(configPath)
			require.NoError(t, saved.ReadInConfig())
			require.Equal(t, tt.wantVersion, saved.GetString("contexts."+tt.context+".version"))
		})
	}
}
