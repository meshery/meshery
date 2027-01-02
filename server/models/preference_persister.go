package models

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/meshery/meshkit/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SessionPreferencePersister assists with persisting session in store.
type SessionPreferencePersister struct {
	DB *database.Handler
}
type UserPreference struct {
	ID              string `json:"userId"`
	PreferenceBytes []byte `json:"preference"`
}

// ReadFromPersister - reads the session data for the given userID
func (s *SessionPreferencePersister) ReadFromPersister(userID string) (*Preference, error) {
	if s.DB == nil {
		return nil, ErrDBConnection
	}

	if userID == "" {
		return nil, ErrUserID
	}

	data := NewDefaultPreference()
	var u UserPreference
	err := s.DB.Model(&UserPreference{}).Where("id = ?", userID).First(&u).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return data, nil
		}
		return nil, ErrDBRead(err)
	}
	err = json.Unmarshal(u.PreferenceBytes, data)
	if err != nil {
		return nil, ErrUnmarshal(err, "User Preference Data")
	}
	return data, nil
}

// WriteToPersister persists session for the user. It stamps UpdatedAt on
// update, because the write is a local edit.
func (s *SessionPreferencePersister) WriteToPersister(userID string, data *Preference) error {
	return s.writePreferences(userID, data, true)
}

// writePreservingUpdatedAt persists data as given, without stamping UpdatedAt.
// It is for remote-originated writes rather than local edits, so neither an
// adopted remote timestamp nor a local version is overwritten with time.Now().
func (s *SessionPreferencePersister) writePreservingUpdatedAt(userID string, data *Preference) error {
	return s.writePreferences(userID, data, false)
}

func (s *SessionPreferencePersister) writePreferences(userID string, data *Preference, stampUpdatedAt bool) error {
	if s.DB == nil {
		return ErrDBConnection
	}

	if userID == "" {
		return ErrUserID
	}

	if data == nil {
		return ErrNilConfigData
	}

	insertBytes, err := json.Marshal(data)
	if err != nil {
		return ErrMarshal(err, "User Config Data")
	}

	return withSerializedWriteTransaction(s.DB, func(tx *gorm.DB) error {
		const maxAttempts = 2
		for attempt := 0; attempt < maxAttempts; attempt++ {
			p := UserPreference{
				ID:              userID,
				PreferenceBytes: insertBytes,
			}
			res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&p)
			if res.Error != nil {
				return ErrDBCreate(res.Error)
			}
			if res.RowsAffected > 0 {
				return nil
			}

			updateBytes := insertBytes
			if stampUpdatedAt {
				// Stamp a shallow copy so the caller's Preference stays unchanged
				// and cannot diverge from insertBytes on a retry-after-delete.
				updated := *data
				updated.UpdatedAt = time.Now()
				var marshalErr error
				updateBytes, marshalErr = json.Marshal(&updated)
				if marshalErr != nil {
					return ErrMarshal(marshalErr, "User Config Data")
				}
			}

			updateRes := tx.Model(&UserPreference{}).
				Where("id = ?", userID).
				Update("preference_bytes", updateBytes)
			if updateRes.Error != nil {
				return ErrDBPut(updateRes.Error)
			}
			if updateRes.RowsAffected > 0 {
				return nil
			}

			// SQLite and PostgreSQL report matched rows for UPDATE, so RowsAffected == 0
			// means the row was deleted concurrently. On drivers without found-rows
			// semantics (e.g. MySQL), writing identical bytes can also report 0, so
			// check existence before retrying.
			var exists int64
			if err := tx.Model(&UserPreference{}).Where("id = ?", userID).Limit(1).Count(&exists).Error; err != nil {
				return ErrDBRead(err)
			}
			if exists > 0 {
				return nil
			}
		}

		return ErrDBPut(fmt.Errorf("user preference for user %s was deleted concurrently during update", userID))
	})
}

// DeleteFromPersister removes the session for the user
func (s *SessionPreferencePersister) DeleteFromPersister(userID string) error {
	if s.DB == nil {
		return ErrDBConnection
	}

	if userID == "" {
		return ErrUserID
	}

	res := s.DB.Model(&UserPreference{}).Where("id = ?", userID).Delete(&UserPreference{})
	if res.Error != nil {
		return ErrDBDelete(res.Error, userID)
	}
	if res.RowsAffected == 0 {
		return ErrResultNotFound(fmt.Errorf("user preference for user %s not found", userID))
	}
	return nil
}

// // ClosePersister closes the badger store
// func (s *SessionPreferencePersister) ClosePersister() {
// 	if s.db == nil {
// 		return
// 	}
// 	_ = s.db.Close()
// 	s.cache = nil
// }
