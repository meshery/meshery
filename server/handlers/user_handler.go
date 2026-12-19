package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"encoding/json"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	pkgerrors "github.com/pkg/errors"

	"github.com/meshery/meshery/server/models"
)

// UserHandler returns info about the logged in user
func (h *Handler) UserHandler(w http.ResponseWriter, _ *http.Request, _ *models.Preference, user *models.User, _ models.Provider) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(user); err != nil {
		obj := "user data"
		if h != nil && h.log != nil {
			h.log.Error(models.ErrEncoding(err, obj))
		}
		writeMeshkitError(w, models.ErrEncoding(err, obj), http.StatusInternalServerError)
		return
	}
}

func (h *Handler) GetUserByIDHandler(w http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if provider == nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrNilProvider())
		}
		writeMeshkitError(w, ErrNilProvider(), http.StatusInternalServerError)
		return
	}

	userID := mux.Vars(r)["id"]
	parsedID, err := uuid.FromString(userID)
	if err != nil || parsedID == uuid.Nil {
		var invalidErr error
		if err != nil {
			invalidErr = models.ErrInvalidUUID(fmt.Errorf("invalid user ID %q: %w", userID, err))
		} else {
			invalidErr = models.ErrInvalidUUID(fmt.Errorf("invalid user ID %q: must not be the nil UUID", userID))
		}
		if h != nil && h.log != nil {
			h.log.Error(invalidErr)
		}
		writeMeshkitError(w, invalidErr, http.StatusBadRequest)
		return
	}
	canonicalID := parsedID.String()
	resp, err := provider.GetUserByID(r, canonicalID)
	if err != nil {
		if errors.Is(err, models.ErrUserIsSystemInstance) {
			// The requested ID is this Meshery instance's own system UUID; it
			// isn't a real user record. Return a 204 so callers can render a
			// "system" placeholder without treating it as a fetch failure.
			w.WriteHeader(http.StatusNoContent)
			return
		}
		handlerErr := ErrGetUser(err)
		if h != nil && h.log != nil {
			h.log.Error(handlerErr)
		}
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}

	if resp == nil {
		writeMeshkitError(w, ErrUserNotFound(canonicalID), http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(w, string(resp)); err != nil {
		if h != nil && h.log != nil {
			h.log.Error(err)
		}
	}
}

func (h *Handler) GetUsers(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if provider == nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrNilProvider())
		}
		writeMeshkitError(w, ErrNilProvider(), http.StatusInternalServerError)
		return
	}

	token, ok := req.Context().Value(models.TokenCtxKey).(string)
	if !ok {
		writeMeshkitError(w, ErrFetchToken(fmt.Errorf("token not found in request context")), http.StatusInternalServerError)
		return
	}

	q := req.URL.Query()

	resp, err := provider.GetUsers(token, q.Get("page"), q.Get("pagesize"), q.Get("search"), q.Get("order"), q.Get("filter"))
	if err != nil {
		handlerErr := ErrGetUsers(err)
		if h != nil && h.log != nil {
			h.log.Error(handlerErr)
		}
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(w, string(resp)); err != nil {
		if h != nil && h.log != nil {
			h.log.Error(err)
		}
	}
}

// UserPrefsHandler updates anonymous stats for user or for persisting load test preferences
func (h *Handler) UserPrefsHandler(w http.ResponseWriter, req *http.Request, prefObj *models.Preference, user *models.User, provider models.Provider) {
	if req.Method == http.MethodGet {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(prefObj); err != nil {
			obj := "user preference object"
			if h != nil && h.log != nil {
				h.log.Error(models.ErrEncoding(err, obj))
			}
			writeMeshkitError(w, models.ErrEncoding(err, obj), http.StatusInternalServerError)
		}
		return
	}

	if provider == nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrNilProvider())
		}
		writeMeshkitError(w, ErrNilProvider(), http.StatusInternalServerError)
		return
	}

	defer func() {
		_ = req.Body.Close()
	}()

	// The local provider can return its stored pointer. Merge into a copy so
	// a rejected generator cannot change the user's saved load settings.
	if prefObj != nil {
		pending := *prefObj
		if prefObj.LoadTestPreferences != nil {
			load := *prefObj.LoadTestPreferences
			pending.LoadTestPreferences = &load
		}
		prefObj = &pending
	}

	if err := json.NewDecoder(req.Body).Decode(&prefObj); err != nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrDecoding(err, "user preferences"))
		}
		writeMeshkitError(w, ErrDecoding(err, "user preferences"), http.StatusBadRequest)
		return
	}

	if prefObj == nil {
		err := fmt.Errorf("request body cannot be empty")
		if h != nil && h.log != nil {
			h.log.Error(ErrRequestBody(err))
		}
		writeMeshkitError(w, ErrRequestBody(err), http.StatusBadRequest)
		return
	}

	// only validate load test data when LoadTestPreferences is send
	if prefObj.LoadTestPreferences != nil {
		// validate load test data
		qps := prefObj.LoadTestPreferences.QueriesPerSecond
		if qps < 0 {
			err := fmt.Errorf("QPS value less than 0")
			if h != nil && h.log != nil {
				h.log.Error(ErrSavingUserPreference(err))
			}
			writeMeshkitError(w, ErrSavingUserPreference(err), http.StatusBadRequest)
			return
		}

		dur := prefObj.LoadTestPreferences.Duration
		if _, err := time.ParseDuration(dur); err != nil {
			err = pkgerrors.Wrap(err, "unable to parse test duration")
			if h != nil && h.log != nil {
				h.log.Error(ErrSavingUserPreference(err))
			}
			writeMeshkitError(w, ErrSavingUserPreference(err), http.StatusBadRequest)
			return
		}

		c := prefObj.LoadTestPreferences.ConcurrentRequests
		if c < 0 {
			err := fmt.Errorf("number of concurrent requests less than 0")
			if h != nil && h.log != nil {
				h.log.Error(ErrSavingUserPreference(err))
			}
			writeMeshkitError(w, ErrSavingUserPreference(err), http.StatusBadRequest)
			return
		}

		// Updates inherit saved load settings. Accept legacy generator names
		// so they don't block unrelated changes such as opting out of usage stats.
		loadGen := prefObj.LoadTestPreferences.LoadGenerator
		if loadGen != "" && loadGen != models.FortioLG.Name() && loadGen != "wrk2" && loadGen != "nighthawk" {
			err := fmt.Errorf("invalid load generator: %s", loadGen)
			if h != nil && h.log != nil {
				h.log.Error(ErrSavingUserPreference(err))
			}
			writeMeshkitError(w, ErrSavingUserPreference(err), http.StatusBadRequest)
			return
		}
	}

	if user == nil {
		err := fmt.Errorf("user not found in request context")
		if h != nil && h.log != nil {
			h.log.Error(ErrSavingUserPreference(err))
		}
		writeMeshkitError(w, ErrSavingUserPreference(err), http.StatusBadRequest)
		return
	}

	if err := provider.RecordPreferences(req, user.ID.String(), prefObj); err != nil {
		var notQueuedErr *models.PreferenceSavedButRemoteSyncNotQueuedError
		if errors.As(err, &notQueuedErr) {
			if h != nil && h.log != nil {
				h.log.Error(ErrSavingUserPreference(err))
			}
			writeMeshkitError(w, ErrSavingUserPreference(err), http.StatusServiceUnavailable)
			return
		}

		err := fmt.Errorf("unable to save user preferences: %v", err)
		if h != nil && h.log != nil {
			h.log.Error(ErrSavingUserPreference(err))
		}
		writeMeshkitError(w, ErrSavingUserPreference(err), http.StatusInternalServerError)
		return
	}

	persistedPref, err := provider.ReadFromPersister(user.ID.String())
	if err != nil || persistedPref == nil {
		readErr := fmt.Errorf("unable to read saved user preferences: persister returned nil")
		if err != nil {
			readErr = fmt.Errorf("unable to read saved user preferences: %w", err)
		}
		if h != nil && h.log != nil {
			h.log.Error(ErrSavingUserPreference(readErr))
		}
		writeMeshkitError(w, ErrSavingUserPreference(readErr), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(persistedPref); err != nil {
		obj := "user preferences"
		if h != nil && h.log != nil {
			h.log.Error(models.ErrEncoding(err, obj))
		}
		writeMeshkitError(w, models.ErrEncoding(err, obj), http.StatusInternalServerError)
		return
	}
}

func (h *Handler) ShareDesignHandler(w http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if provider == nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrNilProvider())
		}
		writeMeshkitError(w, ErrNilProvider(), http.StatusInternalServerError)
		return
	}

	statusCode, err := provider.ShareDesign(r)
	if err != nil {
		writeMeshkitError(w, ErrShareDesign(err), statusCode)
		return
	}

	writeJSONMessage(w, map[string]string{"message": "Design shared"}, http.StatusOK)
}

func (h *Handler) ShareFilterHandler(w http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if provider == nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrNilProvider())
		}
		writeMeshkitError(w, ErrNilProvider(), http.StatusInternalServerError)
		return
	}

	statusCode, err := provider.ShareFilter(r)
	if err != nil {
		writeMeshkitError(w, ErrShareFilter(err), statusCode)
		return
	}

	writeJSONMessage(w, map[string]string{"message": "Filter shared"}, http.StatusOK)
}
