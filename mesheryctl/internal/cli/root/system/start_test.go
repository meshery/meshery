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
	"fmt"
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestStartCmdArgs verifies that system start rejects unexpected positional arguments upfront.
func TestStartCmdArgs(t *testing.T) {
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
			Name:          "invalid with unexpected positional arguments",
			Args:          []string{"unexpected-arg"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", startUsageMsg)),
		},
		{
			Name:          "invalid with multiple positional arguments",
			Args:          []string{"arg1", "arg2"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", startUsageMsg)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			err := startCmd.Args(startCmd, tt.Args)
			if tt.ExpectError {
				assert.Error(t, err)
				utils.AssertMeshkitErrorsEqual(t, err, tt.ExpectedError)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestImageRepository(t *testing.T) {
	tests := []struct {
		name  string
		image string
		want  string
	}{
		{
			name:  "standard tagged image",
			image: "meshery/meshery:stable-latest",
			want:  "meshery/meshery",
		},
		{
			name:  "untagged image",
			image: "meshery/meshery",
			want:  "meshery/meshery",
		},
		{
			name:  "tagged image with registry port",
			image: "localhost:5000/meshery/meshery:stable-latest",
			want:  "localhost:5000/meshery/meshery",
		},
		{
			name:  "untagged image with registry port",
			image: "registry.example.com:5000/org/app",
			want:  "registry.example.com:5000/org/app",
		},
		{
			name:  "image with digest",
			image: "localhost:5000/meshery/meshery@sha256:abc123",
			want:  "localhost:5000/meshery/meshery",
		},
		{
			name:  "image with tag and digest",
			image: "localhost:5000/meshery/meshery:v1.0.0@sha256:abc123",
			want:  "localhost:5000/meshery/meshery",
		},
		{
			name:  "single-segment tagged image",
			image: "ubuntu:22.04",
			want:  "ubuntu",
		},
		{
			name:  "single-segment untagged image",
			image: "ubuntu",
			want:  "ubuntu",
		},
		{
			name:  "ipv6 registry with port and tag",
			image: "[::1]:5000/meshery/meshery:v1.0.0",
			want:  "[::1]:5000/meshery/meshery",
		},
		{
			name:  "ipv6 registry with port and no tag",
			image: "[::1]:5000/meshery/meshery",
			want:  "[::1]:5000/meshery/meshery",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, imageRepository(tt.image))
		})
	}
}

func TestBuildAllowedDockerServicesPreservesRegistryPort(t *testing.T) {
	origServices := make(map[string]utils.Service, len(utils.Services))
	for k, v := range utils.Services {
		origServices[k] = v
	}
	origProviderFlag := providerFlag
	t.Cleanup(func() {
		utils.Services = origServices
		providerFlag = origProviderFlag
	})

	providerFlag = ""
	utils.Services = map[string]utils.Service{
		"meshery": {
			Image: "localhost:5000/meshery/meshery:stable-latest",
		},
		"meshery-istio": {
			Image: "registry.internal:5000/meshery/meshery-istio:edge-latest",
		},
		"watchtower": {
			Image: "containrrr/watchtower:latest",
		},
	}

	currCtx := &config.Context{
		Components: []string{"meshery-istio"},
		Channel:    "stable",
		Provider:   "Local",
	}

	allowed, err := buildAllowedDockerServices(currCtx, "v0.8.0", "http://localhost:9081")
	require.NoError(t, err)
	assert.Equal(t, "localhost:5000/meshery/meshery:stable-v0.8.0", allowed["meshery"].Image)
	assert.Equal(t, "registry.internal:5000/meshery/meshery-istio:stable-latest", allowed["meshery-istio"].Image)
	assert.Equal(t, "containrrr/watchtower:latest", allowed["watchtower"].Image)
}

func TestBuildAllowedDockerServicesSkipsWatchtowerRewrite(t *testing.T) {
	origServices := make(map[string]utils.Service, len(utils.Services))
	for k, v := range utils.Services {
		origServices[k] = v
	}
	origProviderFlag := providerFlag
	t.Cleanup(func() {
		utils.Services = origServices
		providerFlag = origProviderFlag
	})

	providerFlag = ""
	utils.Services = map[string]utils.Service{
		"meshery": {
			Image: "localhost:5000/meshery/meshery:stable-latest",
		},
		"meshery-istio": {
			Image: "registry.internal:5000/meshery/meshery-istio:edge-latest",
		},
		"watchtower": {
			Image: "containrrr/watchtower:latest",
		},
	}

	currCtx := &config.Context{
		Components: []string{"watchtower", "meshery-istio"},
		Channel:    "stable",
		Provider:   "Local",
	}

	allowed, err := buildAllowedDockerServices(currCtx, "v0.8.0", "http://localhost:9081")
	require.NoError(t, err)
	assert.Equal(t, "containrrr/watchtower:latest", allowed["watchtower"].Image)
	assert.Equal(t, "containrrr/watchtower:latest", utils.Services["watchtower"].Image)
	assert.Equal(t, "registry.internal:5000/meshery/meshery-istio:stable-latest", allowed["meshery-istio"].Image)
	assert.Equal(t, "localhost:5000/meshery/meshery:stable-v0.8.0", allowed["meshery"].Image)
}

func TestBuildAllowedDockerServicesUsesEdgeForEdgeOnlyAdapters(t *testing.T) {
	origServices := make(map[string]utils.Service, len(utils.Services))
	for k, v := range utils.Services {
		origServices[k] = v
	}
	origProviderFlag := providerFlag
	t.Cleanup(func() {
		utils.Services = origServices
		providerFlag = origProviderFlag
	})

	providerFlag = ""
	utils.Services = map[string]utils.Service{
		"meshery": {
			Image: "meshery/meshery:stable-latest",
		},
		"meshery-consul": {
			Image: "meshery/meshery-consul:stable-latest",
			Ports: []string{"10002:10002"},
		},
		"meshery-nsm": {
			Image: "meshery/meshery-nsm:stable-latest",
			Ports: []string{"10004:10004"},
		},
		"meshery-istio": {
			Image: "meshery/meshery-istio:stable-latest",
			Ports: []string{"10000:10000"},
		},
		"watchtower": {
			Image: "containrrr/watchtower:latest",
		},
	}

	currCtx := &config.Context{
		Components: []string{"meshery-consul", "meshery-nsm", "meshery-istio"},
		Channel:    "stable",
		Provider:   "Local",
	}

	allowed, err := buildAllowedDockerServices(currCtx, "v0.8.0", "http://localhost:9081")
	require.NoError(t, err)
	assert.Equal(t, "meshery/meshery-consul:edge-latest", allowed["meshery-consul"].Image)
	assert.Equal(t, "meshery/meshery-nsm:edge-latest", allowed["meshery-nsm"].Image)
	assert.Equal(t, "meshery/meshery-istio:stable-latest", allowed["meshery-istio"].Image)
	assert.Equal(t, "meshery/meshery:stable-v0.8.0", allowed["meshery"].Image)
	assert.Contains(t, allowed["meshery"].Environment, "ADAPTER_URLS=meshery-consul:10002 meshery-nsm:10004 meshery-istio:10000")
}
