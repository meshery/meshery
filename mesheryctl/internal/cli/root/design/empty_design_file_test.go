package design

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/require"
)

// Each reader a design command uses rejects a file that holds no design, so
// apply, deploy --skip-save, undeploy, delete and import never send a blank
// design to the server.
func TestDesignReadersRejectAFileWithNoDesign(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.yaml")
	require.NoError(t, os.WriteFile(empty, []byte("# nothing here\n"), 0o600))
	design := filepath.Join(dir, "design.yaml")
	require.NoError(t, os.WriteFile(design, []byte("name: test-design\n"), 0o600))

	emptyFirst := filepath.Join(dir, "empty-first.yaml")
	require.NoError(t, os.WriteFile(emptyFirst, []byte("---\n# Source: a\n---\nname: test-design\n"), 0o600))

	requireEmptyDesignError := func(t *testing.T, err error) {
		t.Helper()
		require.Error(t, err)
		require.Equal(t, ErrInvalidDesignFileCode, meshkiterrors.GetCode(err))
		require.Contains(t, meshkiterrors.GetSDescription(err), "design file is empty")
	}

	t.Run("readDesignFile", func(t *testing.T) {
		_, err := readDesignFile(empty)
		requireEmptyDesignError(t, err)

		got, err := readDesignFile(design)
		require.NoError(t, err)
		require.Equal(t, "name: test-design\n", string(got))
	})

	t.Run("readPatternFromFile", func(t *testing.T) {
		_, err := readPatternFromFile(empty)
		requireEmptyDesignError(t, err)
	})

	// These readers parse only the first YAML document, so an empty one would
	// become a blank design.
	t.Run("empty first document", func(t *testing.T) {
		for name, read := range map[string]func(string) error{
			"readDesignFile":      func(path string) error { _, err := readDesignFile(path); return err },
			"readPatternFromFile": func(path string) error { _, err := readPatternFromFile(path); return err },
			"readDesignFromFile":  func(path string) error { _, err := readDesignFromFile(path); return err },
		} {
			t.Run(name, func(t *testing.T) {
				require.Equal(t, ErrInvalidDesignFileCode, meshkiterrors.GetCode(read(emptyFirst)))
			})
		}
	})

	t.Run("fetchDesignFile", func(t *testing.T) {
		httpmock.Activate()
		t.Cleanup(httpmock.DeactivateAndReset)
		httpmock.RegisterResponder(http.MethodGet, "https://designs.example.com/empty.yaml",
			httpmock.NewStringResponder(http.StatusOK, "  \n"))
		httpmock.RegisterResponder(http.MethodGet, "https://designs.example.com/design.yaml",
			httpmock.NewStringResponder(http.StatusOK, "name: test-design\n"))

		_, err := fetchDesignFile("https://designs.example.com/empty.yaml")
		requireEmptyDesignError(t, err)

		got, err := fetchDesignFile("https://designs.example.com/design.yaml")
		require.NoError(t, err)
		require.Equal(t, "name: test-design\n", string(got))
	})
}

// design apply, undeploy and import used to send an empty file to the server as
// a blank design. They now fail before any request.
func TestDesignCommandsRejectAnEmptyFileBeforeCallingTheServer(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "empty.yaml")
	require.NoError(t, os.WriteFile(empty, nil, 0o600))

	for name, args := range map[string][]string{
		"apply --skip-save": {"apply", "-f", empty, "--skip-save"},
		"apply":             {"apply", "-f", empty},
		"undeploy":          {"undeploy", "-f", empty},
		"import":            {"import", "-f", empty},
	} {
		t.Run(name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			t.Cleanup(func() {
				utils.StopMockery(t)
				utils.ResetCommandFlags(DesignCmd, t)
				resetVariables()
			})
			previousToken := utils.TokenFlag
			utils.TokenFlag = utils.GetToken(t)
			t.Cleanup(func() { utils.TokenFlag = previousToken })
			_ = utils.SetupMeshkitLoggerTesting(t, false)

			for _, route := range []struct{ method, path string }{
				{http.MethodPost, "/api/pattern/deploy"},
				{http.MethodDelete, "/api/pattern/deploy"},
				{http.MethodPost, "/api/pattern/import"},
			} {
				httpmock.RegisterResponder(route.method, testContext.BaseURL+route.path,
					func(req *http.Request) (*http.Response, error) {
						t.Fatalf("unexpected %s %s for an empty design file", req.Method, req.URL)
						return nil, nil
					})
			}

			DesignCmd.SetArgs(args)
			err := DesignCmd.Execute()
			require.Error(t, err)
			require.Equal(t, ErrInvalidDesignFileCode, meshkiterrors.GetCode(err))
		})
	}
}

// The server imports multi-document Kubernetes manifests and skips their empty
// documents, so import must send a manifest whose first document is empty.
func TestDesignImportSendsAManifestWithAnEmptyFirstDocument(t *testing.T) {
	manifest := "---\n# Source: a\n---\napiVersion: v1\nkind: Service\n"
	manifestPath := filepath.Join(t.TempDir(), "manifest.yaml")
	require.NoError(t, os.WriteFile(manifestPath, []byte(manifest), 0o600))

	testContext := utils.InitTestEnvironment(t)
	t.Cleanup(func() {
		utils.StopMockery(t)
		utils.ResetCommandFlags(DesignCmd, t)
		resetVariables()
	})
	previousToken := utils.TokenFlag
	utils.TokenFlag = utils.GetToken(t)
	t.Cleanup(func() { utils.TokenFlag = previousToken })
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	var sent struct {
		File []byte `json:"file"`
	}
	httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/pattern/import",
		func(req *http.Request) (*http.Response, error) {
			if err := json.NewDecoder(req.Body).Decode(&sent); err != nil {
				return nil, err
			}
			return httpmock.NewStringResponse(http.StatusOK, `[{"id":"3817ec9a-1d83-4f6f-9154-0fd4408ba9f0","name":"manifest"}]`), nil
		})

	DesignCmd.SetArgs([]string{"import", "-f", manifestPath})
	require.NoError(t, DesignCmd.Execute())
	require.Equal(t, manifest, string(sent.File))
}
