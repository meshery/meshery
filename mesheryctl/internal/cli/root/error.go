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

package root

import "github.com/meshery/meshkit/errors"

// Please reference the following before contributing an error code:
// https://docs.meshery.io/project/contributing/contributing-error
// https://github.com/meshery/meshkit/blob/master/errors/errors.go
const (
	ErrProcessingConfigCode        = "mesheryctl-1010"
	ErrCreatingConfigFileCode      = "mesheryctl-1011"
	ErrAddingTokenToConfigCode     = "mesheryctl-1012"
	ErrAddingContextToConfigCode   = "mesheryctl-1013"
	ErrUnmarshallingConfigFileCode = "mesheryctl-1014"
	ErrGettingRequestContextCode   = "mesheryctl-1015"
	ErrUnmarshallingAPIDataCode    = "mesheryctl-1016"
	ErrConnectingToServerCode      = "mesheryctl-1017"
)

var (
	ErrCreatingConfigFile = errors.New(ErrCreatingConfigFileCode, errors.Alert, []string{"Unable to create config file"}, []string{"Unable to create config file"}, []string{}, []string{})

	ErrAddingTokenToConfig = errors.New(ErrAddingTokenToConfigCode, errors.Alert, []string{"Unable to add token to config"}, []string{"Unable to add token to config"}, []string{"mesheryctl could not read or write the new config file"}, []string{"Make sure you can write to the config file and its folder. Then rename the newest backup in that folder (its name ends in .bak.yaml, or in a number such as .bak.1.yaml) back to the config file name and run `mesheryctl version` again, with the same --config flag if you used one"})

	ErrAddingContextToConfig = errors.New(ErrAddingContextToConfigCode, errors.Alert, []string{"Unable to add context to config"}, []string{"Unable to add context to config"}, []string{"mesheryctl could not read or write the new config file"}, []string{"Make sure you can write to the config file and its folder. Then rename the newest backup in that folder (its name ends in .bak.yaml, or in a number such as .bak.1.yaml) back to the config file name and run `mesheryctl version` again, with the same --config flag if you used one"})

	ErrUnmarshallingConfigFile = errors.New(ErrUnmarshallingConfigFileCode, errors.Alert, []string{"Error processing json in config file"}, []string{"Error processing json in config file"}, []string{"The new config file was changed by another program, or has a value of the wrong type"}, []string{"Rename the newest backup in the config file's folder (its name ends in .bak.yaml, or in a number such as .bak.1.yaml) back to the config file name, then run `mesheryctl version` again, with the same --config flag if you used one"})
)

func ErrProcessingConfig(err error) error {
	e := errors.New(ErrProcessingConfigCode, errors.Alert, []string{"Error processing config"}, []string{"Error processing config"}, []string{"The config file has a value of the wrong type, or was written for an older version of mesheryctl"}, []string{"Correct the value named in the error. Or run `mesheryctl version`, with the same --config flag if you used one, and accept the prompt, which backs up the config file and creates a new one"})
	e.LongDescription[0] += ": " + err.Error()
	return e
}

func ErrConnectingToServer(err error) error {
	e := errors.New(ErrConnectingToServerCode, errors.Fatal, []string{"Unable to communicate with Meshery server"}, []string{"Unable to communicate with Meshery server"}, []string{"Meshery server is not running, or the endpoint of the current context does not point to it"}, []string{"See https://docs.meshery.io for help getting started with Meshery"})
	// The cause goes into the same part: MeshKit joins parts with "." and no
	// space, and errorutil reads only the literal above.
	e.LongDescription[0] += ": " + err.Error()
	return e
}

func ErrGettingRequestContext(err error) error {
	e := errors.New(ErrGettingRequestContextCode, errors.Fatal, []string{"Unable to get request context"}, []string{"Unable to get request context"}, []string{"The endpoint of the current context is not a valid URL"}, []string{"Check the endpoint with `mesheryctl system context view`, with the same --config flag if you used one, and correct it in the config file"})
	e.LongDescription[0] += ": " + err.Error()
	return e
}

func ErrUnmarshallingAPIData(err error) error {
	e := errors.New(ErrUnmarshallingAPIDataCode, errors.Fatal, []string{"Error processing json API data"}, []string{"Error processing json API data"}, []string{"The endpoint of the current context did not return Meshery version data. Another service or a proxy may have answered instead"}, []string{"Check with `mesheryctl system context view`, with the same --config flag if you used one, that the endpoint points to your Meshery server"})
	e.LongDescription[0] += ": " + err.Error()
	return e
}
