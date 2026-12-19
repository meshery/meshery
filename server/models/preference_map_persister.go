package models

import (
	"fmt"
	"sync"
	"time"

	"github.com/jinzhu/copier"
	"github.com/meshery/meshkit/logger"
	"github.com/sirupsen/logrus"
	"github.com/spf13/viper"
)

// MapPreferencePersister assists with persisting session in a badger store
type MapPreferencePersister struct {
	db *sync.Map
}

// NewMapPreferencePersister creates a new MapPreferencePersister instance
func NewMapPreferencePersister() (*MapPreferencePersister, error) {
	return &MapPreferencePersister{
		db: &sync.Map{},
	}, nil
}

// ReadFromPersister reads the session data for the given userID
func (s *MapPreferencePersister) ReadFromPersister(userID string) (*Preference, error) {
	// The server warns about an invalid LOG_LEVEL once at boot, so the error is not repeated here.
	logLevel, _ := ResolveLogLevel(viper.GetViper())
	log, err := logger.New("meshery", logger.Options{
		Format:   logger.SyslogLogFormat,
		LogLevel: int(logLevel),
	})
	if err != nil {
		logrus.Error(err)
	}
	data := NewDefaultPreference()

	if s.db == nil {
		return nil, ErrDBConnection
	}

	if userID == "" {
		return nil, ErrUserID
	}

	dataCopyB, ok := s.db.Load(userID)
	if ok {
		if log != nil {
			log.Debug(fmt.Sprintf("retrieved session for user with id: %s", userID))
		}
		newData, ok1 := dataCopyB.(*Preference)
		if ok1 {
			if log != nil {
				log.Debug(fmt.Sprintf("session for user with id: %s was read in tact.", userID))
			}
			data = newData
		} else {
			if log != nil {
				log.Warn(ErrSessionNotReadIntact(userID))
			}
		}
	} else {
		if log != nil {
			log.Debug(ErrSessionNotFound(userID))
		}
		// Do not store the freshly created default preference on read-miss.
		// Let callers explicitly persist preferences via WriteToPersister.
	}
	return data, nil
}

// WriteToPersister persists session for the user
func (s *MapPreferencePersister) WriteToPersister(userID string, data *Preference) error {
	if s.db == nil {
		return ErrDBConnection
	}

	if userID == "" {
		return ErrUserID
	}

	if data == nil {
		return ErrNilConfigData
	}
	data.UpdatedAt = time.Now()
	newSess := NewDefaultPreference()
	if err := copier.Copy(newSess, data); err != nil {
		return ErrSessionCopy(err)
	}

	s.db.Store(userID, newSess)

	return nil
}

// DeleteFromPersister removes the session for the user
func (s *MapPreferencePersister) DeleteFromPersister(userID string) error {
	if s.db == nil {
		return ErrDBConnection
	}

	if userID == "" {
		return ErrUserID
	}
	s.db.Delete(userID)
	return nil
}

// ClosePersister closes the DB
func (s *MapPreferencePersister) ClosePersister() {
	s.db = nil
}
