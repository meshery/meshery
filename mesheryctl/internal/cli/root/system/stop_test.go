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

package system

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apiextension "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func TestStopCmdArgs(t *testing.T) {
	tests := []struct {
		Name          string
		Args          []string
		ExpectError   bool
		ExpectedError error
	}{
		{
			Name:        "valid with no positional arguments",
			Args:        []string{},
			ExpectError: false,
		},
		{
			Name:          "invalid with unexpected positional argument",
			Args:          []string{"unexpected-arg"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("stop does not accept positional arguments\n\n%s", stopUsageMsg)),
		},
		{
			Name:          "invalid with multiple unexpected positional arguments",
			Args:          []string{"arg1", "arg2"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("stop does not accept positional arguments\n\n%s", stopUsageMsg)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			err := stopCmd.Args(stopCmd, tt.Args)
			if tt.ExpectError {
				assert.Error(t, err)
				utils.AssertMeshkitErrorsEqual(t, err, tt.ExpectedError)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func newStopTestKubeAPI(t *testing.T) (*rest.Config, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Success"}`))
	}))
	t.Cleanup(server.Close)
	return &rest.Config{Host: server.URL}, &hits
}

func TestStopKubernetesDeletesHonorContext(t *testing.T) {
	cfg, hits := newStopTestKubeAPI(t)

	kubeClient, err := kubernetes.NewForConfig(cfg)
	require.NoError(t, err)
	crdClient, err := apiextension.NewForConfig(cfg)
	require.NoError(t, err)
	dynamicClient, err := dynamic.NewForConfig(cfg)
	require.NoError(t, err)
	meshkitClient := &meshkitkube.Client{KubeClient: kubeClient, DynamicKubeClient: dynamicClient}

	t.Run("live context reaches the API server", func(t *testing.T) {
		hits.Store(0)
		require.NoError(t, deleteNs(context.Background(), utils.MesheryNamespace, kubeClient))
		assert.Equal(t, int32(1), hits.Load())
	})

	t.Run("canceled context stops every delete before it is sent", func(t *testing.T) {
		hits.Store(0)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		assert.ErrorIs(t, deleteNs(ctx, utils.MesheryNamespace, kubeClient), context.Canceled)
		assert.ErrorIs(t, deleteCRD(ctx, "brokers.meshery.io", crdClient), context.Canceled)
		assert.ErrorIs(t, deleteCR(ctx, "brokers", "meshery-broker", meshkitClient), context.Canceled)

		prevForceDelete := forceDelete
		forceDelete = false
		t.Cleanup(func() { forceDelete = prevForceDelete })
		assert.Error(t, invokeDeleteCRs(ctx, meshkitClient))

		assert.Equal(t, int32(0), hits.Load(), "no request may reach the API server after cancellation")
	})

	t.Run("forced stop honors cancellation", func(t *testing.T) {
		utils.SetupMeshkitLoggerTesting(t, false)
		hits.Store(0)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		previous := forceDelete
		forceDelete = true
		t.Cleanup(func() { forceDelete = previous })

		assert.ErrorIs(t, invokeDeleteCRs(ctx, meshkitClient), context.Canceled)
		assert.Zero(t, hits.Load())
	})
}
