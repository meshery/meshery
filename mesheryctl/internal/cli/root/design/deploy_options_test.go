// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package design

import (
	"bytes"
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

func TestDesignDeployOptionsValidateAndQuery(t *testing.T) {
	tests := []struct {
		name      string
		opts      designDeployOptions
		wantErr   string
		wantQuery string
	}{
		{
			name:      "no flags leaves URL unchanged",
			opts:      designDeployOptions{},
			wantQuery: "api/pattern/deploy",
		},
		{
			name:      "wait only",
			opts:      designDeployOptions{Wait: true},
			wantQuery: "api/pattern/deploy?wait=true",
		},
		{
			name:      "wait with timeout",
			opts:      designDeployOptions{Wait: true, WaitTimeout: "2m"},
			wantQuery: "api/pattern/deploy?wait=true&waitTimeout=2m",
		},
		{
			name:      "wait with trimmed timeout at 30m limit",
			opts:      designDeployOptions{Wait: true, WaitTimeout: " 30m "},
			wantQuery: "api/pattern/deploy?wait=true&waitTimeout=30m",
		},
		{
			name:      "dry-run only",
			opts:      designDeployOptions{DryRun: true},
			wantQuery: "api/pattern/deploy?dryRun=true",
		},
		{
			name:    "wait-timeout without wait is rejected",
			opts:    designDeployOptions{WaitTimeout: "2m"},
			wantErr: "--wait-timeout requires --wait",
		},
		{
			name:    "dry-run with wait is rejected",
			opts:    designDeployOptions{DryRun: true, Wait: true},
			wantErr: "--dry-run and --wait cannot be used together",
		},
		{
			name:    "invalid duration is rejected",
			opts:    designDeployOptions{Wait: true, WaitTimeout: "abc"},
			wantErr: "is not a valid duration",
		},
		{
			name:    "whitespace-only duration is rejected",
			opts:    designDeployOptions{Wait: true, WaitTimeout: "   "},
			wantErr: "--wait-timeout cannot be empty",
		},
		{
			name:    "zero duration is rejected",
			opts:    designDeployOptions{Wait: true, WaitTimeout: "0s"},
			wantErr: "--wait-timeout must be a positive duration",
		},
		{
			name:    "negative duration is rejected",
			opts:    designDeployOptions{Wait: true, WaitTimeout: "-5s"},
			wantErr: "--wait-timeout must be a positive duration",
		},
		{
			name:    "duration above 30m is rejected",
			opts:    designDeployOptions{Wait: true, WaitTimeout: "30m1s"},
			wantErr: "--wait-timeout must be a positive duration",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.opts.validate(nil)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantQuery, tc.opts.applyQueryParams("api/pattern/deploy"))
		})
	}
}

func TestDesignCommandsWaitAndDryRun(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	require.True(t, ok)
	samplePath := filepath.Join(filepath.Dir(filename), "fixtures", "sampleDesign.golden")

	captureLogger := func(t *testing.T) *bytes.Buffer {
		t.Helper()
		b := utils.SetupMeshkitLoggerTesting(t, false)
		return b
	}

	t.Run("deploy sends wait and waitTimeout query params", func(t *testing.T) {
		testContext := utils.InitTestEnvironment(t)
		t.Cleanup(func() {
			utils.StopMockery(t)
			utils.ResetCommandFlags(DesignCmd, t)
			resetVariables()
		})
		previousToken := utils.TokenFlag
		utils.TokenFlag = utils.GetToken(t)
		t.Cleanup(func() { utils.TokenFlag = previousToken })

		var gotQuery string
		httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/pattern/deploy",
			func(req *http.Request) (*http.Response, error) {
				gotQuery = req.URL.RawQuery
				return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
			})

		out := captureLogger(t)
		DesignCmd.SetArgs([]string{"deploy", "-f", samplePath, "--skip-save", "--wait", "--wait-timeout", "2m"})
		require.NoError(t, DesignCmd.Execute())
		assert.Equal(t, "verify=true&wait=true&waitTimeout=2m", gotQuery)
		assert.Contains(t, out.String(), "design deployed")
	})

	t.Run("deploy sends dryRun query param and prints dry-run wording", func(t *testing.T) {
		testContext := utils.InitTestEnvironment(t)
		t.Cleanup(func() {
			utils.StopMockery(t)
			utils.ResetCommandFlags(DesignCmd, t)
			resetVariables()
		})
		previousToken := utils.TokenFlag
		utils.TokenFlag = utils.GetToken(t)
		t.Cleanup(func() { utils.TokenFlag = previousToken })

		var gotQuery string
		httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/pattern/deploy",
			func(req *http.Request) (*http.Response, error) {
				gotQuery = req.URL.RawQuery
				return httpmock.NewStringResponse(http.StatusOK, "dry-run ok"), nil
			})

		out := captureLogger(t)
		DesignCmd.SetArgs([]string{"deploy", "-f", samplePath, "--skip-save", "--dry-run"})
		require.NoError(t, DesignCmd.Execute())
		assert.Equal(t, "verify=true&dryRun=true", gotQuery)
		assert.Contains(t, out.String(), "design deploy dry-run completed")
		assert.NotContains(t, out.String(), "design deployed")
	})

	t.Run("deploy surfaces ErrWaitForReady on HTTP 500", func(t *testing.T) {
		testContext := utils.InitTestEnvironment(t)
		t.Cleanup(func() {
			utils.StopMockery(t)
			utils.ResetCommandFlags(DesignCmd, t)
			resetVariables()
		})
		previousToken := utils.TokenFlag
		utils.TokenFlag = utils.GetToken(t)
		t.Cleanup(func() { utils.TokenFlag = previousToken })

		httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/pattern/deploy",
			httpmock.NewStringResponder(http.StatusInternalServerError, `{"code":"meshery-server-1532","message":"timed out waiting for deployment web"}`))

		_ = captureLogger(t)
		DesignCmd.SetArgs([]string{"deploy", "-f", samplePath, "--skip-save", "--wait"})
		err := DesignCmd.Execute()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "meshery-server-1532")
		assert.Contains(t, err.Error(), "timed out waiting for deployment web")
	})

	t.Run("deploy surfaces ErrInvalidWaitTimeout on HTTP 400", func(t *testing.T) {
		testContext := utils.InitTestEnvironment(t)
		t.Cleanup(func() {
			utils.StopMockery(t)
			utils.ResetCommandFlags(DesignCmd, t)
			resetVariables()
		})
		previousToken := utils.TokenFlag
		utils.TokenFlag = utils.GetToken(t)
		t.Cleanup(func() { utils.TokenFlag = previousToken })

		httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/pattern/deploy",
			httpmock.NewStringResponder(http.StatusBadRequest, `{"code":"meshery-server-1533","message":"invalid waitTimeout"}`))

		_ = captureLogger(t)
		DesignCmd.SetArgs([]string{"deploy", "-f", samplePath, "--skip-save", "--wait", "--wait-timeout", "2m"})
		err := DesignCmd.Execute()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "meshery-server-1533")
		assert.Contains(t, err.Error(), "invalid waitTimeout")
	})

	t.Run("apply sends wait and waitTimeout query params", func(t *testing.T) {
		testContext := utils.InitTestEnvironment(t)
		t.Cleanup(func() {
			utils.StopMockery(t)
			utils.ResetCommandFlags(DesignCmd, t)
			resetVariables()
		})
		previousToken := utils.TokenFlag
		utils.TokenFlag = utils.GetToken(t)
		t.Cleanup(func() { utils.TokenFlag = previousToken })

		originalRunE := applyCmd.RunE
		t.Cleanup(func() { applyCmd.RunE = originalRunE })
		applyCmd.RunE = runApply(func(string) applySpinner { return &applyTestSpinner{} })

		var gotQuery string
		httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/pattern/deploy",
			func(req *http.Request) (*http.Response, error) {
				gotQuery = req.URL.RawQuery
				return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
			})

		out := captureLogger(t)
		DesignCmd.SetArgs([]string{"apply", "-f", samplePath, "--skip-save", "--wait", "--wait-timeout", "2m"})
		require.NoError(t, DesignCmd.Execute())
		assert.Equal(t, "verify=true&wait=true&waitTimeout=2m", gotQuery)
		assert.Contains(t, out.String(), "design applied")
	})

	t.Run("deploy dry-run rejects Kubernetes manifest without sending HTTP requests", func(t *testing.T) {
		testContext := utils.InitTestEnvironment(t)
		t.Cleanup(func() {
			utils.StopMockery(t)
			utils.ResetCommandFlags(DesignCmd, t)
			resetVariables()
		})
		previousToken := utils.TokenFlag
		utils.TokenFlag = utils.GetToken(t)
		t.Cleanup(func() { utils.TokenFlag = previousToken })

		manifestPath := filepath.Join(t.TempDir(), "deployment.yaml")
		require.NoError(t, os.WriteFile(manifestPath, []byte("apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: nginx\n"), 0o600))

		httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/pattern/deploy",
			httpmock.NewStringResponder(http.StatusOK, `{}`))

		_ = captureLogger(t)
		DesignCmd.SetArgs([]string{"deploy", "-f", manifestPath, "--dry-run"})
		err := DesignCmd.Execute()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "Kubernetes manifest")
		assert.Zero(t, httpmock.GetTotalCallCount(), "no HTTP request should be sent for rejected manifest")
	})

	t.Run("apply dry-run rejects Kubernetes manifest without sending HTTP requests", func(t *testing.T) {
		testContext := utils.InitTestEnvironment(t)
		t.Cleanup(func() {
			utils.StopMockery(t)
			utils.ResetCommandFlags(DesignCmd, t)
			resetVariables()
		})
		previousToken := utils.TokenFlag
		utils.TokenFlag = utils.GetToken(t)
		t.Cleanup(func() { utils.TokenFlag = previousToken })

		manifestPath := filepath.Join(t.TempDir(), "deployment.yaml")
		require.NoError(t, os.WriteFile(manifestPath, []byte("apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: nginx\n"), 0o600))

		httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/pattern/deploy",
			httpmock.NewStringResponder(http.StatusOK, `{}`))

		_ = captureLogger(t)
		DesignCmd.SetArgs([]string{"apply", "-f", manifestPath, "--dry-run"})
		err := DesignCmd.Execute()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "Kubernetes manifest")
		assert.Zero(t, httpmock.GetTotalCallCount(), "no HTTP request should be sent for rejected manifest")
	})

	t.Run("apply sends dryRun query param and prints dry-run wording", func(t *testing.T) {
		testContext := utils.InitTestEnvironment(t)
		t.Cleanup(func() {
			utils.StopMockery(t)
			utils.ResetCommandFlags(DesignCmd, t)
			resetVariables()
		})
		previousToken := utils.TokenFlag
		utils.TokenFlag = utils.GetToken(t)
		t.Cleanup(func() { utils.TokenFlag = previousToken })

		originalRunE := applyCmd.RunE
		t.Cleanup(func() { applyCmd.RunE = originalRunE })
		applyCmd.RunE = runApply(func(string) applySpinner { return &applyTestSpinner{} })

		var gotQuery string
		httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/pattern/deploy",
			func(req *http.Request) (*http.Response, error) {
				gotQuery = req.URL.RawQuery
				return httpmock.NewStringResponse(http.StatusOK, "dry-run ok"), nil
			})

		out := captureLogger(t)
		DesignCmd.SetArgs([]string{"apply", "-f", samplePath, "--skip-save", "--dry-run"})
		require.NoError(t, DesignCmd.Execute())
		assert.Equal(t, "verify=true&dryRun=true", gotQuery)
		assert.Contains(t, out.String(), "design apply dry-run completed")
		assert.NotContains(t, out.String(), "design applied")
	})

	t.Run("undeploy file sends wait and waitTimeout query params", func(t *testing.T) {
		testContext := utils.InitTestEnvironment(t)
		t.Cleanup(func() {
			utils.StopMockery(t)
			utils.ResetCommandFlags(DesignCmd, t)
			resetVariables()
		})
		previousToken := utils.TokenFlag
		utils.TokenFlag = utils.GetToken(t)
		t.Cleanup(func() { utils.TokenFlag = previousToken })

		var gotQuery string
		httpmock.RegisterResponder(http.MethodDelete, testContext.BaseURL+"/api/pattern/deploy",
			func(req *http.Request) (*http.Response, error) {
				gotQuery = req.URL.RawQuery
				return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
			})

		out := captureLogger(t)
		DesignCmd.SetArgs([]string{"undeploy", "-f", samplePath, "--wait", "--wait-timeout", "2m"})
		require.NoError(t, DesignCmd.Execute())
		assert.Equal(t, "wait=true&waitTimeout=2m", gotQuery)
		assert.Contains(t, out.String(), "design undeployed")
	})

	t.Run("undeploy file sends dryRun query param and prints dry-run wording", func(t *testing.T) {
		testContext := utils.InitTestEnvironment(t)
		t.Cleanup(func() {
			utils.StopMockery(t)
			utils.ResetCommandFlags(DesignCmd, t)
			resetVariables()
		})
		previousToken := utils.TokenFlag
		utils.TokenFlag = utils.GetToken(t)
		t.Cleanup(func() { utils.TokenFlag = previousToken })

		var gotQuery string
		httpmock.RegisterResponder(http.MethodDelete, testContext.BaseURL+"/api/pattern/deploy",
			func(req *http.Request) (*http.Response, error) {
				gotQuery = req.URL.RawQuery
				return httpmock.NewStringResponse(http.StatusOK, "dry-run ok"), nil
			})

		out := captureLogger(t)
		DesignCmd.SetArgs([]string{"undeploy", "-f", samplePath, "--dry-run"})
		require.NoError(t, DesignCmd.Execute())
		assert.Equal(t, "dryRun=true", gotQuery)
		assert.Contains(t, out.String(), "design undeploy dry-run completed")
		assert.NotContains(t, out.String(), "design undeployed")
	})

	t.Run("default invocations send no extra query params", func(t *testing.T) {
		cases := []struct {
			name      string
			method    string
			args      []string
			wantQuery string
		}{
			{
				name:      "deploy default",
				method:    http.MethodPost,
				args:      []string{"deploy", "-f", samplePath, "--skip-save"},
				wantQuery: "verify=true",
			},
			{
				name:      "apply default",
				method:    http.MethodPost,
				args:      []string{"apply", "-f", samplePath, "--skip-save"},
				wantQuery: "verify=true",
			},
			{
				name:      "undeploy default",
				method:    http.MethodDelete,
				args:      []string{"undeploy", "-f", samplePath},
				wantQuery: "",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				testContext := utils.InitTestEnvironment(t)
				t.Cleanup(func() {
					utils.StopMockery(t)
					utils.ResetCommandFlags(DesignCmd, t)
					resetVariables()
				})
				previousToken := utils.TokenFlag
				utils.TokenFlag = utils.GetToken(t)
				t.Cleanup(func() { utils.TokenFlag = previousToken })

				originalRunE := applyCmd.RunE
				t.Cleanup(func() { applyCmd.RunE = originalRunE })
				applyCmd.RunE = runApply(func(string) applySpinner { return &applyTestSpinner{} })

				var gotQuery string
				called := false
				httpmock.RegisterResponder(tc.method, testContext.BaseURL+"/api/pattern/deploy",
					func(req *http.Request) (*http.Response, error) {
						called = true
						gotQuery = req.URL.RawQuery
						return httpmock.NewStringResponse(http.StatusOK, "ok"), nil
					})

				_ = captureLogger(t)
				DesignCmd.SetArgs(tc.args)
				require.NoError(t, DesignCmd.Execute())
				assert.True(t, called)
				assert.Equal(t, tc.wantQuery, gotQuery)
			})
		}
	})

	t.Run("undeploy by saved design ID forwards wait and dry-run flags to deploy endpoint", func(t *testing.T) {
		const designID = "11111111-2222-4333-8444-555555555555"
		cases := []struct {
			name      string
			args      []string
			wantQuery string
			wantLog   string
		}{
			{
				name:      "undeploy id with --wait",
				args:      []string{"undeploy", designID, "--wait"},
				wantQuery: "wait=true",
				wantLog:   "design undeployed",
			},
			{
				name:      "undeploy id with --wait and --wait-timeout",
				args:      []string{"undeploy", designID, "--wait", "--wait-timeout", "2m"},
				wantQuery: "wait=true&waitTimeout=2m",
				wantLog:   "design undeployed",
			},
			{
				name:      "undeploy id with --dry-run",
				args:      []string{"undeploy", designID, "--dry-run"},
				wantQuery: "dryRun=true",
				wantLog:   "design undeploy dry-run completed",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				testContext := utils.InitTestEnvironment(t)
				t.Cleanup(func() {
					utils.StopMockery(t)
					utils.ResetCommandFlags(DesignCmd, t)
					resetVariables()
				})
				previousToken := utils.TokenFlag
				utils.TokenFlag = utils.GetToken(t)
				t.Cleanup(func() { utils.TokenFlag = previousToken })

				httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/pattern?populate=pattern_file&pagesize=10000",
					httpmock.NewStringResponder(http.StatusOK, `{"patterns":[{"id":"`+designID+`","name":"saved"}],"page":0,"page_size":10,"total_count":1}`))
				httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/pattern/"+designID,
					httpmock.NewStringResponder(http.StatusOK, `{"id":"`+designID+`","name":"saved","patternFile":"name: saved\n"}`))
				httpmock.RegisterResponder(http.MethodDelete, testContext.BaseURL+"/api/pattern/"+designID,
					func(_ *http.Request) (*http.Response, error) {
						t.Fatal("unexpected DELETE /api/pattern/{id}")
						return nil, nil
					})

				var gotQuery string
				httpmock.RegisterResponder(http.MethodDelete, testContext.BaseURL+"/api/pattern/deploy",
					func(req *http.Request) (*http.Response, error) {
						gotQuery = req.URL.RawQuery
						return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
					})

				out := captureLogger(t)
				DesignCmd.SetArgs(tc.args)
				require.NoError(t, DesignCmd.Execute())
				assert.Equal(t, tc.wantQuery, gotQuery)
				assert.Contains(t, out.String(), tc.wantLog)
			})
		}
	})

	t.Run("deploy --dry-run without --skip-save does not import design", func(t *testing.T) {
		testContext := utils.InitTestEnvironment(t)
		t.Cleanup(func() {
			utils.StopMockery(t)
			utils.ResetCommandFlags(DesignCmd, t)
			resetVariables()
		})
		previousToken := utils.TokenFlag
		utils.TokenFlag = utils.GetToken(t)
		t.Cleanup(func() { utils.TokenFlag = previousToken })

		httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/pattern/import",
			func(_ *http.Request) (*http.Response, error) {
				t.Fatal("unexpected POST /api/pattern/import during design deploy --dry-run")
				return nil, nil
			})

		var gotQuery string
		httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/pattern/deploy",
			func(req *http.Request) (*http.Response, error) {
				gotQuery = req.URL.RawQuery
				return httpmock.NewStringResponse(http.StatusOK, "dry-run ok"), nil
			})

		out := captureLogger(t)
		DesignCmd.SetArgs([]string{"deploy", "-f", samplePath, "--dry-run"})
		require.NoError(t, DesignCmd.Execute())
		assert.Equal(t, "verify=true&dryRun=true", gotQuery)
		assert.Contains(t, out.String(), "design deploy dry-run completed")
		assert.NotContains(t, out.String(), "design deployed")
		assert.Zero(t, httpmock.GetCallCountInfo()["POST "+testContext.BaseURL+"/api/pattern/import"])
	})

	t.Run("apply --dry-run without --skip-save does not import design", func(t *testing.T) {
		testContext := utils.InitTestEnvironment(t)
		t.Cleanup(func() {
			utils.StopMockery(t)
			utils.ResetCommandFlags(DesignCmd, t)
			resetVariables()
		})
		previousToken := utils.TokenFlag
		utils.TokenFlag = utils.GetToken(t)
		t.Cleanup(func() { utils.TokenFlag = previousToken })

		originalRunE := applyCmd.RunE
		t.Cleanup(func() { applyCmd.RunE = originalRunE })
		applyCmd.RunE = runApply(func(string) applySpinner { return &applyTestSpinner{} })

		httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/pattern/import",
			func(_ *http.Request) (*http.Response, error) {
				t.Fatal("unexpected POST /api/pattern/import during design apply --dry-run")
				return nil, nil
			})

		var gotQuery string
		httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/pattern/deploy",
			func(req *http.Request) (*http.Response, error) {
				gotQuery = req.URL.RawQuery
				return httpmock.NewStringResponse(http.StatusOK, "dry-run ok"), nil
			})

		out := captureLogger(t)
		DesignCmd.SetArgs([]string{"apply", "-f", samplePath, "--dry-run"})
		require.NoError(t, DesignCmd.Execute())
		assert.Equal(t, "verify=true&dryRun=true", gotQuery)
		assert.Contains(t, out.String(), "design apply dry-run completed")
		assert.NotContains(t, out.String(), "design applied")
		assert.Zero(t, httpmock.GetCallCountInfo()["POST "+testContext.BaseURL+"/api/pattern/import"])
	})

	t.Run("wait treats HTTP 200 with failed non-prerequisite component as error", func(t *testing.T) {
		const failedWaitBody = `{"comp-1":[{"Summary":[{"CompName":"web","Success":false,"Message":"Error deploying app/web","Error":{"Code":"meshery-server-1532","ShortDescription":"timed out waiting"},"IsPrerequisite":false}]}]}`
		const failedPrereqBody = `{"comp-1":[{"Summary":[{"CompName":"crd","Success":false,"Message":"prereq failed","Error":"exists","IsPrerequisite":true},{"CompName":"web","Success":true,"Message":"deployed app/web","IsPrerequisite":false}]}]}`

		cases := []struct {
			name        string
			method      string
			args        []string
			body        string
			wantErr     bool
			wantSuccess string
		}{
			{
				name:    "deploy --wait fails on HTTP 200 component failure",
				method:  http.MethodPost,
				args:    []string{"deploy", "-f", samplePath, "--skip-save", "--wait"},
				body:    failedWaitBody,
				wantErr: true,
			},
			{
				name:    "apply --wait fails on HTTP 200 component failure",
				method:  http.MethodPost,
				args:    []string{"apply", "-f", samplePath, "--skip-save", "--wait"},
				body:    failedWaitBody,
				wantErr: true,
			},
			{
				name:    "undeploy --wait fails on HTTP 200 component failure",
				method:  http.MethodDelete,
				args:    []string{"undeploy", "-f", samplePath, "--wait"},
				body:    failedWaitBody,
				wantErr: true,
			},
			{
				name:        "deploy --wait ignores failed prerequisite entry",
				method:      http.MethodPost,
				args:        []string{"deploy", "-f", samplePath, "--skip-save", "--wait"},
				body:        failedPrereqBody,
				wantErr:     false,
				wantSuccess: "design deployed",
			},
			{
				name:        "deploy without --wait preserves HTTP 200 behavior",
				method:      http.MethodPost,
				args:        []string{"deploy", "-f", samplePath, "--skip-save"},
				body:        failedWaitBody,
				wantErr:     false,
				wantSuccess: "design deployed",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				testContext := utils.InitTestEnvironment(t)
				t.Cleanup(func() {
					utils.StopMockery(t)
					utils.ResetCommandFlags(DesignCmd, t)
					resetVariables()
				})
				previousToken := utils.TokenFlag
				utils.TokenFlag = utils.GetToken(t)
				t.Cleanup(func() { utils.TokenFlag = previousToken })

				originalRunE := applyCmd.RunE
				t.Cleanup(func() { applyCmd.RunE = originalRunE })
				applyCmd.RunE = runApply(func(string) applySpinner { return &applyTestSpinner{} })

				httpmock.RegisterResponder(tc.method, testContext.BaseURL+"/api/pattern/deploy",
					httpmock.NewStringResponder(http.StatusOK, tc.body))

				out := captureLogger(t)
				DesignCmd.SetArgs(tc.args)
				err := DesignCmd.Execute()
				if tc.wantErr {
					require.Error(t, err)
					assert.Contains(t, err.Error(), "web")
					assert.Contains(t, err.Error(), "meshery-server-1532")
					assert.NotContains(t, out.String(), "design deployed")
					assert.NotContains(t, out.String(), "design applied")
					assert.NotContains(t, out.String(), "design undeployed")
					return
				}
				require.NoError(t, err)
				assert.Contains(t, out.String(), tc.wantSuccess)
			})
		}
	})

	t.Run("wait returns error when HTTP 200 body is not a JSON object", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			body string
		}{
			{name: "non-JSON body", body: "<html>ok</html>"},
			{name: "null JSON body", body: "null"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				testContext := utils.InitTestEnvironment(t)
				t.Cleanup(func() {
					utils.StopMockery(t)
					utils.ResetCommandFlags(DesignCmd, t)
					resetVariables()
				})
				previousToken := utils.TokenFlag
				utils.TokenFlag = utils.GetToken(t)
				t.Cleanup(func() { utils.TokenFlag = previousToken })

				httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/pattern/deploy",
					httpmock.NewStringResponder(http.StatusOK, tc.body))

				out := captureLogger(t)
				DesignCmd.SetArgs([]string{"deploy", "-f", samplePath, "--skip-save", "--wait"})
				err := DesignCmd.Execute()
				require.Error(t, err)
				assert.Contains(t, err.Error(), "wait response is not a JSON object")
				assert.NotContains(t, out.String(), "design deployed")
			})
		}
	})

	t.Run("client-side validation rejects invalid flag combinations across commands", func(t *testing.T) {
		cases := []struct {
			name    string
			args    []string
			wantErr string
		}{
			{
				name:    "deploy --wait-timeout without --wait",
				args:    []string{"deploy", "-f", samplePath, "--wait-timeout", "2m"},
				wantErr: "--wait-timeout requires --wait",
			},
			{
				name:    "deploy empty --wait-timeout without --wait",
				args:    []string{"deploy", "-f", samplePath, "--wait-timeout="},
				wantErr: "--wait-timeout requires --wait",
			},
			{
				name:    "deploy empty --wait-timeout with --wait",
				args:    []string{"deploy", "-f", samplePath, "--wait", "--wait-timeout="},
				wantErr: "--wait-timeout cannot be empty",
			},
			{
				name:    "undeploy id with empty --wait-timeout",
				args:    []string{"undeploy", "11111111-2222-4333-8444-555555555555", "--wait-timeout="},
				wantErr: "--wait-timeout requires --wait",
			},
			{
				name:    "apply --dry-run with --wait",
				args:    []string{"apply", "-f", samplePath, "--dry-run", "--wait"},
				wantErr: "--dry-run and --wait cannot be used together",
			},
			{
				name:    "undeploy --wait-timeout above 30m",
				args:    []string{"undeploy", "-f", samplePath, "--wait", "--wait-timeout", "31m"},
				wantErr: "--wait-timeout must be a positive duration",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Cleanup(func() {
					utils.ResetCommandFlags(DesignCmd, t)
					resetVariables()
				})
				_ = captureLogger(t)
				DesignCmd.SetArgs(tc.args)
				err := DesignCmd.Execute()
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
			})
		}
	})
}

func TestValidateDryRunDesignContent(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		content string
		wantErr string
	}{
		{
			name:    "modern design passes",
			path:    "design.yaml",
			content: "schemaVersion: designs.meshery.io/v1beta1\ncomponents: []\n",
		},
		{
			name:    "legacy v1alpha1 design passes",
			path:    "sample.yaml",
			content: "name: SampleApp\nservices:\n  myapp:\n    type: Application\n    settings:\n      replicas: 1\n",
		},
		{
			name:    "Kubernetes manifest is rejected",
			path:    "deploy.yaml",
			content: "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: nginx\n",
			wantErr: "Kubernetes manifest",
		},
		{
			name:    "multi-document YAML is rejected",
			path:    "bundle.yaml",
			content: "apiVersion: v1\nkind: ConfigMap\n---\napiVersion: v1\nkind: Service\n",
			wantErr: "multiple YAML documents",
		},
		{
			name:    "Docker Compose file is rejected",
			path:    "compose.yaml",
			content: "services:\n  web:\n    image: nginx:latest\n    ports:\n      - '80:80'\n",
			wantErr: "Docker Compose",
		},
		{
			name:    "archive file is rejected",
			path:    "chart.tgz",
			content: "",
			wantErr: "archive",
		},
		{
			name:    "arbitrary YAML object is rejected",
			path:    "random.yaml",
			content: "foo: bar\n",
			wantErr: "not a Meshery design file",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateDryRunDesignContent(tt.path, []byte(tt.content))
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}
