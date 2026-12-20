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

func TestErrUnsupportedPlatformKeepsSentenceIntact(t *testing.T) {
	err := ErrUnsupportedPlatform("foo", "/home/user/.meshery/config.yaml")

	assert.Equal(t, "The platform foo is not supported for the deployment of Meshery.", errors.GetCause(err))
	assert.Equal(t, "Supported platforms are:\n\n- docker\n- kubernetes\n\nVerify this setting in your meshconfig at /home/user/.meshery/config.yaml or verify by executing `mesheryctl system context view`", errors.GetRemedy(err))
}

func TestErrApplyManifestKeepsSentenceIntact(t *testing.T) {
	err := ErrApplyManifest(fmt.Errorf("boom"), false, true)

	assert.Equal(t, "Error applying manifest with update: true and delete: false", errors.GetSDescription(err))
}
