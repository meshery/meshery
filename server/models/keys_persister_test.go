package models

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKeyPersister_NilReceiverSafety(t *testing.T) {
	cases := []struct {
		name string
		kp   *KeyPersister
	}{
		{name: "nil persister", kp: nil},
		{name: "nil database handler", kp: &KeyPersister{DB: nil}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.NotPanics(t, func() {
				res, err := tc.kp.GetUsersKeys("", "", "")
				assert.Nil(t, res)
				assert.Equal(t, ErrDBConnection, err)
			})

			assert.NotPanics(t, func() {
				res, err := tc.kp.SaveUsersKey(&Key{})
				assert.Nil(t, res)
				assert.Equal(t, ErrDBConnection, err)
			})

			assert.NotPanics(t, func() {
				res, err := tc.kp.SaveUsersKeys([]Key{})
				assert.Nil(t, res)
				assert.Equal(t, ErrDBConnection, err)
			})

			assert.NotPanics(t, func() {
				fakeID := core.Uuid(uuid.Must(uuid.NewV4()))
				res, err := tc.kp.GetUsersKey(fakeID)
				assert.Nil(t, res)
				assert.Equal(t, ErrDBConnection, err)
			})
		})
	}
}

func TestKeyPersister_SaveNilKey(t *testing.T) {
	db := newMigratedDB(t)
	kp := &KeyPersister{DB: db}

	res, err := kp.SaveUsersKey(nil)
	assert.Nil(t, res)
	assert.Error(t, err)
}

func TestKeyPersister_CRUD_And_NotFound(t *testing.T) {
	db := newMigratedDB(t)
	kp := &KeyPersister{DB: db}

	id := core.Uuid(uuid.Must(uuid.NewV4()))
	now := time.Now().UTC()

	key := &Key{
		ID:          id,
		Function:    "test-function",
		Category:    "security",
		Subcategory: "auth",
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	// 1. Save single key
	saved, err := kp.SaveUsersKey(key)
	require.NoError(t, err)
	assert.Equal(t, id, saved.ID)

	// 2. Get key by ID
	data, err := kp.GetUsersKey(id)
	require.NoError(t, err)
	require.NotNil(t, data)

	var fetched Key
	err = json.Unmarshal(data, &fetched)
	require.NoError(t, err)
	assert.Equal(t, id, fetched.ID)
	assert.Equal(t, "test-function", fetched.Function)

	// 3. Get nonexistent key -> ErrResultNotFound
	nonExistentID := core.Uuid(uuid.Must(uuid.NewV4()))
	missingData, err := kp.GetUsersKey(nonExistentID)
	assert.Nil(t, missingData)
	require.Error(t, err)
	assert.Equal(t, ErrResultNotFoundCode, mkerrors.GetCode(err))

	// 4. Save multiple keys atomically in transaction (exercise multi-key path)
	id2 := core.Uuid(uuid.Must(uuid.NewV4()))
	key2 := Key{
		ID:          id2,
		Function:    "audit-function",
		Category:    "compliance",
		Subcategory: "logging",
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	id3 := core.Uuid(uuid.Must(uuid.NewV4()))
	key3 := Key{
		ID:          id3,
		Function:    "telemetry-function",
		Category:    "observability",
		Subcategory: "metrics",
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	savedMultiple, err := kp.SaveUsersKeys([]Key{key2, key3})
	require.NoError(t, err)
	assert.Len(t, savedMultiple, 2)

	// Assert both saved keys are readable
	data2, err := kp.GetUsersKey(id2)
	require.NoError(t, err)
	require.NotNil(t, data2)
	data3, err := kp.GetUsersKey(id3)
	require.NoError(t, err)
	require.NotNil(t, data3)

	// 5. List keys with search and order
	listData, err := kp.GetUsersKeys("audit", "function asc", "")
	require.NoError(t, err)
	require.NotNil(t, listData)

	var ksPage KeysPage
	err = json.Unmarshal(listData, &ksPage)
	require.NoError(t, err)
	assert.Equal(t, 1, ksPage.TotalCount)
	assert.Len(t, ksPage.Keys, 1)
	assert.Equal(t, id2, ksPage.Keys[0].ID)

	// 6. List keys with updatedAfter filter
	pastTime := now.Add(-1 * time.Hour).UTC().Format("2006-01-02 15:04:05")
	listDataAfter, err := kp.GetUsersKeys("", "updated_at desc", pastTime)
	require.NoError(t, err)
	require.NotNil(t, listDataAfter)

	var ksPageAfter KeysPage
	err = json.Unmarshal(listDataAfter, &ksPageAfter)
	require.NoError(t, err)
	assert.Equal(t, 3, ksPageAfter.TotalCount)
	assert.Len(t, ksPageAfter.Keys, 3)
}

func TestKeyPersister_SaveUsersKeys_EmptySlice(t *testing.T) {
	db := newMigratedDB(t)
	kp := &KeyPersister{DB: db}

	saved, err := kp.SaveUsersKeys([]Key{})
	require.NoError(t, err)
	assert.Empty(t, saved)
}

func TestKeyPersister_DBReadErrors(t *testing.T) {
	db := newMigratedDB(t)
	kp := &KeyPersister{DB: db}

	// Drop keys table to force database read failures
	err := db.Migrator().DropTable(&Key{})
	require.NoError(t, err)

	// GetUsersKeys should propagate ErrDBReadCode
	res, err := kp.GetUsersKeys("", "", "")
	assert.Nil(t, res)
	require.Error(t, err)
	assert.Equal(t, ErrDBReadCode, mkerrors.GetCode(err))

	// GetUsersKey should propagate ErrDBReadCode on DB failure (not ErrResultNotFound)
	fakeID := core.Uuid(uuid.Must(uuid.NewV4()))
	res, err = kp.GetUsersKey(fakeID)
	assert.Nil(t, res)
	require.Error(t, err)
	assert.Equal(t, ErrDBReadCode, mkerrors.GetCode(err))
}
