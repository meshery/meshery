package connections

import (
	"testing"

	"github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
)

func TestErrInvalidConnectionTypeHasCauseAndRemedy(t *testing.T) {
	err := errInvalidConnectionType("foo")

	assert.NotEmpty(t, errors.GetCause(err))
	assert.NotEmpty(t, errors.GetRemedy(err))
}
