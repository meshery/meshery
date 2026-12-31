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

package utils

import (
	"os"

	"github.com/docker/cli/cli/command"
	dockerconfig "github.com/docker/cli/cli/config"
	cliflags "github.com/docker/cli/cli/flags"
	"github.com/docker/docker/client"
	"github.com/spf13/pflag"
)

// NewDockerAPIClient returns a Docker API client for the endpoint the docker CLI
// would use: DOCKER_HOST, then DOCKER_CONTEXT, then the current context in the
// docker config file, then the default socket.
func NewDockerAPIClient() (client.APIClient, error) {
	return command.NewAPIClientFromFlags(dockerClientOptions(), dockerconfig.LoadDefaultConfigFile(os.Stderr))
}

// dockerClientOptions keeps Compose and the preflight check on the same transport.
func dockerClientOptions() *cliflags.ClientOptions {
	// The docker CLI reads DOCKER_TLS_VERIFY and DOCKER_CERT_PATH as the defaults
	// of its flags, so without installing the flags a TLS DOCKER_HOST, such as the
	// one set by `minikube docker-env`, is contacted over plain HTTP.
	opts := cliflags.NewClientOptions()
	flags := pflag.NewFlagSet("docker", pflag.ContinueOnError)
	opts.InstallFlags(flags)
	opts.SetDefaultOptions(flags)
	return opts
}
