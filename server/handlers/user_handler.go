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
		h.logErr(models.ErrEncoding(err, obj))
		writeMeshkitError(w, models.ErrEncoding(err, obj), http.StatusInternalServerError)
		return
	}
}

func (h *Handler) GetUserByIDHandler(w http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if !h.requireProvider(w, provider) {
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
		h.logErr(invalidErr)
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
		h.logErr(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}

	if resp == nil {
		writeMeshkitError(w, ErrUserNotFound(canonicalID), http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(w, string(resp)); err != nil {
		h.logErr(err)
	}
}

func (h *Handler) GetUsers(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if !h.requireProvider(w, provider) {
		return
	}

	token, ok := req.Context().Value(models.TokenCtxKey).(string)
	if !ok {
		tokenErr := ErrFetchToken(fmt.Errorf("token not found in request context"))
		h.logErr(tokenErr)
		writeMeshkitError(w, tokenErr, http.StatusInternalServerError)
		return
	}

	q := req.URL.Query()

	resp, err := provider.GetUsers(token, q.Get("page"), q.Get("pagesize"), q.Get("search"), q.Get("order"), q.Get("filter"))
	if err != nil {
		handlerErr := ErrGetUsers(err)
		h.logErr(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(w, string(resp)); err != nil {
		h.logErr(err)
	}
}

// UserPrefsHandler updates anonymous stats for user or for persisting load test preferences
func (h *Handler) UserPrefsHandler(w http.ResponseWriter, req *http.Request, prefObj *models.Preference, user *models.User, provider models.Provider) {
	if req.Method == http.MethodGet {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(prefObj); err != nil {
			obj := "user preference object"
			h.logErr(models.ErrEncoding(err, obj))
			writeMeshkitError(w, models.ErrEncoding(err, obj), http.StatusInternalServerError)
		}
		return
	}

	if !h.requireProvider(w, provider) {
		return
	}

	defer func() {
		_ = req.Body.Close()
	}()

	// The local provider can return its stored pointer. Deep-copy all fields
	// (including reference-backed maps and slices) before decoding so a
	// rejected update cannot mutate the user's saved preferences.
	var savedDuration string
	if prefObj != nil {
		pending, err := cloneUserPreference(prefObj)
		if err != nil {
			h.logErr(ErrSavingUserPreference(err))
			writeMeshkitError(w, ErrSavingUserPreference(err), http.StatusInternalServerError)
			return
		}
		if pending.LoadTestPreferences != nil {
			savedDuration = pending.LoadTestPreferences.Duration
		}
		prefObj = pending
	}

	if err := json.NewDecoder(req.Body).Decode(&prefObj); err != nil {
		h.logErr(ErrDecoding(err, "user preferences"))
		writeMeshkitError(w, ErrDecoding(err, "user preferences"), http.StatusBadRequest)
		return
	}

	if prefObj == nil {
		err := fmt.Errorf("request body cannot be empty")
		h.logErr(ErrRequestBody(err))
		writeMeshkitError(w, ErrRequestBody(err), http.StatusBadRequest)
		return
	}

	// only validate load test data when LoadTestPreferences is send
	if prefObj.LoadTestPreferences != nil {
		// validate load test data
		qps := prefObj.LoadTestPreferences.QueriesPerSecond
		if qps < 0 {
			err := fmt.Errorf("QPS value less than 0")
			h.logErr(ErrSavingUserPreference(err))
			writeMeshkitError(w, ErrSavingUserPreference(err), http.StatusBadRequest)
			return
		}

		dur := prefObj.LoadTestPreferences.Duration
		parsedDur, err := time.ParseDuration(dur)
		if err != nil {
			err = pkgerrors.Wrap(err, "unable to parse test duration")
			h.logErr(ErrSavingUserPreference(err))
			writeMeshkitError(w, ErrSavingUserPreference(err), http.StatusBadRequest)
			return
		}
		// Allow an unchanged saved non-positive duration so it doesn't block
		// unrelated preference updates or edits to other load test fields.
		if parsedDur <= 0 && dur != savedDuration {
			err := fmt.Errorf("test duration must be greater than 0, got %s", dur)
			h.logErr(ErrSavingUserPreference(err))
			writeMeshkitError(w, ErrSavingUserPreference(err), http.StatusBadRequest)
			return
		}

		c := prefObj.LoadTestPreferences.ConcurrentRequests
		if c < 0 {
			err := fmt.Errorf("number of concurrent requests less than 0")
			h.logErr(ErrSavingUserPreference(err))
			writeMeshkitError(w, ErrSavingUserPreference(err), http.StatusBadRequest)
			return
		}

		// Updates inherit saved load settings. Accept legacy generator names
		// so they don't block unrelated changes such as opting out of usage stats.
		loadGen := prefObj.LoadTestPreferences.LoadGenerator
		if loadGen != "" && loadGen != models.FortioLG.Name() && loadGen != "wrk2" && loadGen != "nighthawk" {
			err := fmt.Errorf("invalid load generator: %s", loadGen)
			h.logErr(ErrSavingUserPreference(err))
			writeMeshkitError(w, ErrSavingUserPreference(err), http.StatusBadRequest)
			return
		}
	}

	if user == nil {
		err := fmt.Errorf("user not found in request context")
		h.logErr(ErrSavingUserPreference(err))
		writeMeshkitError(w, ErrSavingUserPreference(err), http.StatusBadRequest)
		return
	}

	if err := provider.RecordPreferences(req, user.ID.String(), prefObj); err != nil {
		var notQueuedErr *models.PreferenceSavedButRemoteSyncNotQueuedError
		if errors.As(err, &notQueuedErr) {
			h.logErr(ErrSavingUserPreference(err))
			writeMeshkitError(w, ErrSavingUserPreference(err), http.StatusServiceUnavailable)
			return
		}

		err := fmt.Errorf("unable to save user preferences: %v", err)
		h.logErr(ErrSavingUserPreference(err))
		writeMeshkitError(w, ErrSavingUserPreference(err), http.StatusInternalServerError)
		return
	}

	respPref := *prefObj
	respPref.UpdatedAt = time.Now()

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(&respPref); err != nil {
		obj := "user preferences"
		h.logErr(models.ErrEncoding(err, obj))
		writeMeshkitError(w, models.ErrEncoding(err, obj), http.StatusInternalServerError)
		return
	}
}

func cloneUserPreference(src *models.Preference) (*models.Preference, error) {
	if src == nil {
		return nil, nil
	}
	raw, err := json.Marshal(src)
	if err != nil {
		return nil, err
	}
	var dst models.Preference
	if err := json.Unmarshal(raw, &dst); err != nil {
		return nil, err
	}
	return &dst, nil
}

func (h *Handler) ShareDesignHandler(w http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if !h.requireProvider(w, provider) {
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
	if !h.requireProvider(w, provider) {
		return
	}

	statusCode, err := provider.ShareFilter(r)
	if err != nil {
		writeMeshkitError(w, ErrShareFilter(err), statusCode)
		return
	}

	writeJSONMessage(w, map[string]string{"message": "Filter shared"}, http.StatusOK)
}
