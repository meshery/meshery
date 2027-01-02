package system

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestInvokeDeleteCRsNilClient(t *testing.T) {
	err := invokeDeleteCRs(context.Background(), nil)
	assert.Error(t, err)
}

func TestDeleteCRNilClient(t *testing.T) {
	err := deleteCR(context.Background(), "brokers", "meshery-broker", nil)
	assert.Error(t, err)
}

func TestDeleteNsNilClient(t *testing.T) {
	err := deleteNs(context.Background(), "meshery", nil)
	assert.Error(t, err)
}
