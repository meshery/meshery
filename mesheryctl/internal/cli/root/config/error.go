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

package config

import (
	"github.com/meshery/meshkit/errors"
)

const (
	ErrInvalidMeshConfigCode          = "mesheryctl-1008"
	ErrUpdateConfigCode               = "mesheryctl-1009"
	ErrReadMesheryConfigCode          = "mesheryctl-1220"
	ErrDuplicateContextCode           = "mesheryctl-1221"
	ErrWriteMeshConfigCode            = "mesheryctl-1222"
	ErrInvalidVersionCode             = "mesheryctl-1308"
	ErrValidateVersionRequestCode     = "mesheryctl-1309"
	ErrValidateVersionFailRequestCode = "mesheryctl-1310"
)

func ErrInvalidMeshConfig(err error) error {
	return errors.New(ErrInvalidMeshConfigCode, errors.Alert, []string{"Invalid Meshconfig"},
		[]string{err.Error()}, []string{"Loading the Invalid MeshConfig data caused error"}, []string{"Make sure that your 'config.yaml' file in your '.meshery' is valid"})
}

func ErrUpdateConfig(err error) error {
	return errors.New(ErrUpdateConfigCode, errors.Fatal,
		[]string{"Error in writing config"},
		[]string{err.Error()},
		[]string{"Unable to Update config file"},
		[]string{"Ensure that you have the correct context in your meshconfig at `$HOME/.meshery/config.yaml`."})
}

func ErrReadMesheryConfig(err error) error {
	return errors.New(ErrReadMesheryConfigCode, errors.Fatal,
		[]string{"Error in reading config"},
		[]string{err.Error()},
		[]string{"Unable to read config file"},
		[]string{"Ensure that you have the correct context in your meshconfig at `$HOME/.meshery/config.yaml`."})
}

func ErrDuplicateContext(err error) error {
	return errors.New(ErrDuplicateContextCode, errors.Fatal,
		[]string{"Duplicate Context"},
		[]string{err.Error()},
		[]string{"A context with the same name already exists in the config file"},
		[]string{"Use a different name for the context or delete the existing context with the same name"})
}

func ErrWriteMeshConfig(err error) error {
	return errors.New(ErrWriteMeshConfigCode, errors.Fatal,
		[]string{"Error in writing config"},
		[]string{err.Error()},
		[]string{"Unable to write to config file"},
		[]string{"Ensure that you have the correct permissions to write to the config file at `$HOME/.meshery/config.yaml`."})
}

func ErrInvalidVersion(err error) error {
	e := errors.New(ErrInvalidVersionCode, errors.Alert,
		[]string{"Invalid Meshery version"},
		[]string{"The specified version is not a valid Meshery release."},
		[]string{"The version does not match any published Meshery release tag."},
		[]string{"Verify the version tag exists at https://github.com/meshery/meshery/releases or set version to 'latest'."})
	// Keep descriptions literal for errorutil; append the runtime error after.
	e.LongDescription = append(e.LongDescription, err.Error())
	return e
}

func ErrValidateVersionRequest(err error) error {
	e := errors.New(ErrValidateVersionRequestCode, errors.Alert,
		[]string{"Error creating version validation request"},
		[]string{"Failed to build the HTTP request to validate the Meshery release version."},
		[]string{"The configured version contains invalid characters for a URL."},
		[]string{"Verify the version in your meshconfig is a valid release tag or 'latest'."})
	// Keep descriptions literal for errorutil; append the runtime error after.
	e.LongDescription = append(e.LongDescription, err.Error())
	return e
}

func ErrValidateVersionFailRequest(err error) error {
	e := errors.New(ErrValidateVersionFailRequestCode, errors.Alert,
		[]string{"Error validating Meshery release version"},
		[]string{"Failed to complete the HTTP request to validate the Meshery release version."},
		[]string{"GitHub releases could not be reached or returned an unexpected HTTP status."},
		[]string{"Check your network connection and retry, or verify GitHub availability."})
	// Keep descriptions literal for errorutil; append the runtime error after.
	e.LongDescription = append(e.LongDescription, err.Error())
	return e
}
