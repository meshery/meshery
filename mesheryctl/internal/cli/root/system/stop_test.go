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
	"errors"
	"fmt"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apiextension "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset"
	apiextensionfake "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset/fake"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"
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

func TestInvokeDeleteCRDsWith(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)

	makeCRD := func(name string) *apiextensionsv1.CustomResourceDefinition {
		return &apiextensionsv1.CustomResourceDefinition{
			ObjectMeta: metav1.ObjectMeta{Name: name},
		}
	}

	tests := []struct {
		name            string
		force           bool
		getConfig       func() (*rest.Config, error)
		setupClient     func() apiextension.Interface
		clientErr       error
		wantErr         bool
		wantErrContains string
		verifyClient    func(t *testing.T, client apiextension.Interface)
	}{
		{
			name:  "config error without force returns error",
			force: false,
			getConfig: func() (*rest.Config, error) {
				return nil, errors.New("no kubeconfig")
			},
			wantErr:         true,
			wantErrContains: "cannot invoke delete CRDs",
		},
		{
			name:  "config error with force returns nil",
			force: true,
			getConfig: func() (*rest.Config, error) {
				return nil, errors.New("no kubeconfig")
			},
			wantErr: false,
		},
		{
			name:  "client error without force returns error",
			force: false,
			getConfig: func() (*rest.Config, error) {
				return &rest.Config{}, nil
			},
			clientErr:       errors.New("client init failed"),
			wantErr:         true,
			wantErrContains: "cannot invoke delete CRDs",
		},
		{
			name:  "client error with force returns nil without nil-pointer panic",
			force: true,
			getConfig: func() (*rest.Config, error) {
				return &rest.Config{}, nil
			},
			clientErr: errors.New("client init failed"),
			wantErr:   false,
		},
		{
			name:  "nil config without error and without force returns error",
			force: false,
			getConfig: func() (*rest.Config, error) {
				return nil, nil
			},
			wantErr:         true,
			wantErrContains: "kubeconfig is nil",
		},
		{
			name:  "nil config without error and with force returns nil",
			force: true,
			getConfig: func() (*rest.Config, error) {
				return nil, nil
			},
			wantErr: false,
		},
		{
			name:  "nil client without error and without force returns error",
			force: false,
			getConfig: func() (*rest.Config, error) {
				return &rest.Config{}, nil
			},
			wantErr:         true,
			wantErrContains: "apiextensions client is nil",
		},
		{
			name:  "nil client without error and with force returns nil",
			force: true,
			getConfig: func() (*rest.Config, error) {
				return &rest.Config{}, nil
			},
			wantErr: false,
		},
		{
			name:  "already-absent CRDs succeed idempotently",
			force: false,
			getConfig: func() (*rest.Config, error) {
				return &rest.Config{}, nil
			},
			setupClient: func() apiextension.Interface {
				return apiextensionfake.NewClientset()
			},
			wantErr: false,
		},
		{
			name:  "delete CRD error without force returns error",
			force: false,
			getConfig: func() (*rest.Config, error) {
				return &rest.Config{}, nil
			},
			setupClient: func() apiextension.Interface {
				fc := apiextensionfake.NewClientset(
					makeCRD("brokers.meshery.io"),
					makeCRD("meshsyncs.meshery.io"),
				)
				fc.PrependReactor("delete", "customresourcedefinitions", func(action k8stesting.Action) (bool, runtime.Object, error) {
					return true, nil, errors.New("simulated delete error")
				})
				return fc
			},
			wantErr:         true,
			wantErrContains: "cannot delete CRD brokers.meshery.io",
		},
		{
			name:  "delete CRD error with force continues to delete remaining CRD",
			force: true,
			getConfig: func() (*rest.Config, error) {
				return &rest.Config{}, nil
			},
			setupClient: func() apiextension.Interface {
				fc := apiextensionfake.NewClientset(makeCRD("meshsyncs.meshery.io"))
				fc.PrependReactor("delete", "customresourcedefinitions", func(action k8stesting.Action) (bool, runtime.Object, error) {
					delAction := action.(k8stesting.DeleteAction)
					if delAction.GetName() == "brokers.meshery.io" {
						return true, nil, errors.New("simulated delete error")
					}
					return false, nil, nil
				})
				return fc
			},
			wantErr: false,
			verifyClient: func(t *testing.T, client apiextension.Interface) {
				list, err := client.ApiextensionsV1().CustomResourceDefinitions().List(context.Background(), metav1.ListOptions{})
				require.NoError(t, err)
				assert.Empty(t, list.Items)
			},
		},
		{
			name:  "deletes both broker and meshsync CRDs",
			force: false,
			getConfig: func() (*rest.Config, error) {
				return &rest.Config{}, nil
			},
			setupClient: func() apiextension.Interface {
				return apiextensionfake.NewClientset(
					makeCRD("brokers.meshery.io"),
					makeCRD("meshsyncs.meshery.io"),
				)
			},
			wantErr: false,
			verifyClient: func(t *testing.T, client apiextension.Interface) {
				list, err := client.ApiextensionsV1().CustomResourceDefinitions().List(context.Background(), metav1.ListOptions{})
				require.NoError(t, err)
				assert.Empty(t, list.Items)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			origForce := forceDelete
			forceDelete = tt.force
			t.Cleanup(func() { forceDelete = origForce })

			var fakeClient apiextension.Interface
			if tt.setupClient != nil {
				fakeClient = tt.setupClient()
			}

			err := invokeDeleteCRDsWith(
				tt.getConfig,
				func(_ *rest.Config) (apiextension.Interface, error) {
					return fakeClient, tt.clientErr
				},
			)

			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErrContains)
				return
			}
			require.NoError(t, err)
			if tt.verifyClient != nil {
				tt.verifyClient(t, fakeClient)
			}
		})
	}
}

func TestDeleteCRDNilClient(t *testing.T) {
	err := deleteCRD("brokers.meshery.io", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "apiextensions client is nil")
}
