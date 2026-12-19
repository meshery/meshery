package system

import (
	"fmt"
	"testing"

	"github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
)

func TestErrHealthCheckFailedSeparatesCause(t *testing.T) {
	err := ErrHealthCheckFailed(fmt.Errorf("valid context is not available in meshconfig"))

	assert.Equal(t, "Failed to initialize healthchecker: valid context is not available in meshconfig", errors.GetLDescription(err))
}

// MeshKit joins the strings of each field with ".", so a sentence split
// around a value renders as "The platform .foo. is not supported".
func TestErrorSentencesAreNotSplit(t *testing.T) {
	platformErr := ErrUnsupportedPlatform("foo", "/tmp/config.yaml")
	assert.Equal(t, "The platform is not supported for the deployment of Meshery. Platform: foo", errors.GetCause(platformErr))
	assert.Contains(t, errors.GetRemedy(platformErr), "`mesheryctl system context view`. Meshconfig: /tmp/config.yaml")

	manifestErr := ErrApplyManifest(fmt.Errorf("boom"), false, true)
	assert.Equal(t, "Error applying manifest. Update: true, delete: false", errors.GetSDescription(manifestErr))

	operatorErr := ErrApplyOperatorManifest(fmt.Errorf("boom"), true, false)
	assert.Equal(t, "Error applying operator manifests. Update: false, delete: true", errors.GetSDescription(operatorErr))

	dirErr := ErrCreateDir(fmt.Errorf("boom"), "/tmp/meshery")
	assert.Equal(t, "Error creating directory. Path: /tmp/meshery", errors.GetSDescription(dirErr))
}
