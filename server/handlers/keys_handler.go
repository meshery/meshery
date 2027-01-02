package handlers

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/httputil"
)

func (h *Handler) logErr(err error) {
	if h != nil && h.log != nil {
		h.log.Error(err)
	}
}

func (h *Handler) logInfo(msg string) {
	if h != nil && h.log != nil {
		h.log.Info(msg)
	}
}

func (h *Handler) GetUsersKeys(w http.ResponseWriter, req *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	token, ok := req.Context().Value(models.TokenCtxKey).(string)
	if !ok {
		tokenErr := models.ErrGetToken(errors.New("token missing from request context"))
		h.logErr(tokenErr)
		writeMeshkitError(w, tokenErr, http.StatusInternalServerError)
		return
	}

	if !h.requireProvider(w, provider) {
		return
	}

	q := req.URL.Query()
	orgID := mux.Vars(req)["orgID"]
	// The route is organization-scoped (/api/identity/orgs/{orgID}/users/keys),
	// so a missing identifier is a malformed request, not an unscoped
	// listing. Treating "" as "no scope" would bypass the membership
	// check below for any caller able to reach this handler without the
	// path variable.
	parsedOrgID, err := uuid.FromString(orgID)
	if err != nil || parsedOrgID == uuid.Nil {
		var invalidOrgIDErr error
		switch {
		case orgID == "":
			invalidOrgIDErr = models.ErrInvalidUUID(errors.New("organization ID is required"))
		case err != nil:
			invalidOrgIDErr = models.ErrInvalidUUID(fmt.Errorf("invalid organization ID %q: %w", orgID, err))
		default:
			invalidOrgIDErr = models.ErrInvalidUUID(fmt.Errorf("invalid organization ID %q: must not be the nil UUID", orgID))
		}
		h.logErr(invalidOrgIDErr)
		writeMeshkitError(w, invalidOrgIDErr, http.StatusBadRequest)
		return
	}

	// Authorize the caller against the organization in the request before
	// the provider is consulted. Without this check any authenticated
	// member could list the key records of an organization they do not
	// belong to simply by naming its identifier.
	if !userIsMemberOfOrg(user, orgID, provider) {
		forbiddenErr := ErrGetUsersKeys(errors.New("the caller is not a member of the requested organization"))
		h.logErr(forbiddenErr)
		writeMeshkitError(w, forbiddenErr, http.StatusForbidden)
		return
	}

	resp, err := provider.GetUsersKeys(token, q.Get("page"), q.Get("pagesize"), q.Get("search"), q.Get("order"), q.Get("filter"), orgID)
	if err != nil {
		handlerErr := httputil.PreserveProviderResponseMetadata(ErrGetUsersKeys(err), err)
		h.logErr(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(w, string(resp)); err != nil {
		h.logErr(err)
	}
}

// userIsMemberOfOrg reports whether user belongs to the organization
// identified by orgID. It returns false for a nil user, for a user whose
// organization memberships were not resolved (nil Organizations or nil
// OrganizationsWithRoles), and for a user with no membership record for
// orgID - an unmeasured membership list is treated as no membership, never
// as an implicit grant. The local provider is exempt: it serves a
// single-user deployment whose system user carries no organization
// memberships, and it validates that the organization exists instead
// (DefaultLocalProvider.GetUsersKeys). The exemption is a concrete type
// assertion, not a provider-properties check, so a remote provider cannot
// claim it by advertising itself as local; a wrapper around the local
// provider fails closed (403) rather than open.
func userIsMemberOfOrg(user *models.User, orgID string, provider models.Provider) bool {
	if _, isLocal := provider.(*models.DefaultLocalProvider); isLocal {
		return true
	}
	if user == nil || user.Organizations == nil || user.Organizations.OrganizationsWithRoles == nil {
		return false
	}
	parsedOrgID, err := uuid.FromString(orgID)
	if err != nil {
		return false
	}
	for _, org := range *user.Organizations.OrganizationsWithRoles {
		if org.ID == parsedOrgID {
			return true
		}
	}
	return false
}
