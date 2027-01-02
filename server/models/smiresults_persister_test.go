package models

import (
	"encoding/json"
	"testing"

	"github.com/gofrs/uuid"
	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSMIResultsPersister_NilSafety(t *testing.T) {
	fakeID := core.Uuid(uuid.Must(uuid.NewV4()))
	cases := []struct {
		name string
		p    *SMIResultsPersister
	}{
		{name: "nil persister", p: nil},
		{name: "nil db handler", p: &SMIResultsPersister{DB: nil}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.NotPanics(t, func() {
				res, err := tc.p.GetResults(1, 10)
				assert.Nil(t, res)
				assert.Equal(t, ErrDBConnection, err)
			})

			assert.NotPanics(t, func() {
				res, err := tc.p.GetResult(fakeID)
				assert.Nil(t, res)
				assert.Equal(t, ErrDBConnection, err)
			})

			assert.NotPanics(t, func() {
				err := tc.p.WriteResult(fakeID, []byte("{}"))
				assert.Equal(t, ErrDBConnection, err)
			})

			assert.NotPanics(t, func() {
				err := tc.p.DeleteResult(fakeID)
				assert.Equal(t, ErrDBConnection, err)
			})

			assert.NotPanics(t, func() {
				err := tc.p.UpdateResult(fakeID, SmiResultWithID{})
				assert.Equal(t, ErrDBConnection, err)
			})
		})
	}
}

func TestSMIResultsPersister_InputValidation(t *testing.T) {
	db := newMigratedDB(t)
	p := &SMIResultsPersister{DB: db}
	fakeID := core.Uuid(uuid.Must(uuid.NewV4()))

	// Empty / nil result
	err := p.WriteResult(fakeID, nil)
	assert.Error(t, err)
	assert.Equal(t, ErrResultDataCode, mkerrors.GetCode(err))

	err = p.WriteResult(fakeID, []byte{})
	assert.Error(t, err)
	assert.Equal(t, ErrResultDataCode, mkerrors.GetCode(err))

	// Invalid JSON
	err = p.WriteResult(fakeID, []byte("invalid-json"))
	assert.Error(t, err)
	assert.Equal(t, ErrUnmarshalCode, mkerrors.GetCode(err))
}

func TestSMIResultsPersister_CRUD_And_NotFound(t *testing.T) {
	db := newMigratedDB(t)
	p := &SMIResultsPersister{DB: db}

	id := core.Uuid(uuid.Must(uuid.NewV4()))
	smiRes := SmiResult{
		ID:                id,
		Date:              "2026-11-30",
		MeshName:          "Istio",
		MeshVersion:       "1.22.0",
		CasesPassed:       "15",
		PassingPercentage: "100%",
		Status:            "pass",
	}

	data, err := json.Marshal(smiRes)
	require.NoError(t, err)

	// 1. WriteResult (insert)
	err = p.WriteResult(id, data)
	require.NoError(t, err)

	// 2. GetResult (success)
	fetchedBytes, err := p.GetResult(id)
	require.NoError(t, err)
	require.NotNil(t, fetchedBytes)

	var fetched SmiResult
	err = json.Unmarshal(fetchedBytes, &fetched)
	require.NoError(t, err)
	assert.Equal(t, id, fetched.ID)
	assert.Equal(t, "Istio", fetched.MeshName)
	assert.Equal(t, "100%", fetched.PassingPercentage)

	// 3. GetResult (not found)
	nonExistentID := core.Uuid(uuid.Must(uuid.NewV4()))
	missingBytes, err := p.GetResult(nonExistentID)
	assert.Nil(t, missingBytes)
	require.Error(t, err)
	assert.Equal(t, ErrResultNotFoundCode, mkerrors.GetCode(err))

	// 4. WriteResult on existing record (atomic upsert update)
	smiRes.PassingPercentage = "95%"
	smiRes.Status = "partial"
	updatedData, err := json.Marshal(smiRes)
	require.NoError(t, err)

	err = p.WriteResult(id, updatedData)
	require.NoError(t, err)

	fetchedUpdatedBytes, err := p.GetResult(id)
	require.NoError(t, err)
	var fetchedUpdated SmiResult
	err = json.Unmarshal(fetchedUpdatedBytes, &fetchedUpdated)
	require.NoError(t, err)
	assert.Equal(t, "95%", fetchedUpdated.PassingPercentage)
	assert.Equal(t, "partial", fetchedUpdated.Status)

	// 5. Add second record with older date to pin down date desc ordering
	idOlder := core.Uuid(uuid.Must(uuid.NewV4()))
	smiResOlder := SmiResult{
		ID:          idOlder,
		Date:        "2026-10-15",
		MeshName:    "Linkerd",
		MeshVersion: "2.14.0",
		Status:      "pass",
	}
	dataOlder, err := json.Marshal(smiResOlder)
	require.NoError(t, err)
	err = p.WriteResult(idOlder, dataOlder)
	require.NoError(t, err)

	// GetResults (pagination, 0-indexed page)
	listBytes, err := p.GetResults(0, 10)
	require.NoError(t, err)
	require.NotNil(t, listBytes)

	var page SmiResultPage
	err = json.Unmarshal(listBytes, &page)
	require.NoError(t, err)
	assert.Equal(t, 2, page.TotalCount)
	require.Len(t, page.Results, 2)
	// Assert newer date comes first (date desc ordering)
	assert.Equal(t, "2026-11-30", page.Results[0].Date)
	assert.Equal(t, "2026-10-15", page.Results[1].Date)

	// 6. DeleteResult on existing record
	err = p.DeleteResult(id)
	require.NoError(t, err)

	deletedBytes, err := p.GetResult(id)
	assert.Nil(t, deletedBytes)
	require.Error(t, err)
	assert.Equal(t, ErrResultNotFoundCode, mkerrors.GetCode(err))

	// 7. DeleteResult on non-existent record returns ErrResultNotFound
	err = p.DeleteResult(nonExistentID)
	require.Error(t, err)
	assert.Equal(t, ErrResultNotFoundCode, mkerrors.GetCode(err))

	// 8. UpdateResult on non-existent record returns ErrResultNotFound
	err = p.UpdateResult(nonExistentID, SmiResultWithID{})
	require.Error(t, err)
	assert.Equal(t, ErrResultNotFoundCode, mkerrors.GetCode(err))
}
