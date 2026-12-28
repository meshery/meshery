package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/helpers"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/meshmodel/entity"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	regv1alpha3 "github.com/meshery/meshkit/models/meshmodel/registry/v1alpha3"
	regv1beta1 "github.com/meshery/meshkit/models/meshmodel/registry/v1beta1"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1alpha3/relationship"
	"github.com/meshery/schemas/models/v1beta1/model"
)

func (h *Handler) GetMeshmodelRelationshipByName(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Add("Content-Type", "application/json")
	enc := json.NewEncoder(rw)
	page, offset, limit, search, order, sort, _ := getPaginationParams(r)
	typ := mux.Vars(r)["model"]
	name := mux.Vars(r)["name"]
	var greedy bool
	if search == queryParamTrue {
		greedy = true
	}

	order, sort = sanitizeRegistryOrder(order, sort, relationshipOrderColumns)
	entities, count, _, err := h.registryManager.GetEntities(&regv1alpha3.RelationshipFilter{
		Version:   r.URL.Query().Get("version"),
		Kind:      strings.ToLower(name),
		ModelName: typ,
		Greedy:    greedy,
		Limit:     limit,
		Offset:    offset,
		OrderOn:   order,
		Sort:      sort,
	})
	if err != nil {
		wrappedErr := ErrGetMeshModels(err)
		h.log.Error(wrappedErr)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
		return
	}

	var pgSize int64
	if limit == 0 {
		pgSize = count
	} else {
		pgSize = int64(limit)
	}

	response := models.MeshmodelRelationshipsAPIResponse{
		Page:          page,
		PageSize:      int(pgSize),
		TotalCount:    count,
		Relationships: entities,
	}

	if err := enc.Encode(response); err != nil {
		if isClientDisconnect(err) {
			h.log.Debug(ErrEncodeResponse(err))
		} else {
			h.log.Error(ErrEncodeResponse(err))
		}
	}
}

func (h *Handler) GetAllMeshmodelRelationships(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Add("Content-Type", "application/json")
	enc := json.NewEncoder(rw)
	page, offset, limit, _, order, sort, _ := getPaginationParams(r)
	typ := mux.Vars(r)["model"]

	order, sort = sanitizeRegistryOrder(order, sort, relationshipOrderColumns)
	entities, count, _, err := h.registryManager.GetEntities(&regv1alpha3.RelationshipFilter{
		Id:               r.URL.Query().Get("id"),
		Version:          r.URL.Query().Get("version"),
		ModelName:        typ,
		Limit:            limit,
		Offset:           offset,
		OrderOn:          order,
		Sort:             sort,
		Kind:             strings.ToLower(r.URL.Query().Get("kind")),
		SubType:          strings.ToLower(r.URL.Query().Get("subType")),
		RelationshipType: strings.ToLower(r.URL.Query().Get("type")),
	})
	if err != nil {
		wrappedErr := ErrGetMeshModels(err)
		h.log.Error(wrappedErr)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
		return
	}

	var pgSize int64
	if limit == 0 {
		pgSize = count
	} else {
		pgSize = int64(limit)
	}

	response := models.MeshmodelRelationshipsAPIResponse{
		Page:          page,
		PageSize:      int(pgSize),
		TotalCount:    count,
		Relationships: entities,
	}

	if err := enc.Encode(response); err != nil {
		if isClientDisconnect(err) {
			h.log.Debug(ErrEncodeResponse(err))
		} else {
			h.log.Error(ErrEncodeResponse(err))
		}
	}
}

// registeredModel returns the registered model that ref names, or nil when there
// is none. Ignored models are skipped, because reads leave out their
// relationships. A model matches only if it agrees with every field ref supplies. When
// the ID does not match, the model is looked up without it, since an ID issued by
// another registry can still come with a valid name and model version.
func (h *Handler) registeredModel(ref model.ModelReference) (*model.ModelDefinition, error) {
	byName := regv1beta1.ModelFilter{
		Name:       ref.Name,
		Version:    string(ref.Model.Version),
		Registrant: ref.Registrant.Kind,
		Status:     string(model.Enabled),
		// Several hosts can register the same model; the earliest one wins.
		OrderOn: "model_dbs.created_at, model_dbs.id",
		Limit:   1,
	}
	var filters []regv1beta1.ModelFilter
	if ref.ID != (core.Uuid{}) {
		byID := byName
		byID.Id = ref.ID.String()
		filters = append(filters, byID)
	}
	// ModelFilter ignores empty fields, so without an ID a partial reference
	// would match an arbitrary model.
	if ref.Name != "" && ref.Model.Version != "" {
		filters = append(filters, byName)
	}
	for i := range filters {
		entities, _, _, err := h.registryManager.GetEntities(&filters[i])
		if err != nil {
			return nil, err
		}
		for _, e := range entities {
			if m, ok := e.(*model.ModelDefinition); ok {
				return m, nil
			}
		}
	}
	return nil, nil
}

func (h *Handler) RegisterMeshmodelRelationships(rw http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(rw, r.Body, maxRegistryRegistrationPayloadSize)
	dec := json.NewDecoder(r.Body)
	var cc registry.MeshModelRegistrantData
	err := dec.Decode(&cc)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeMeshkitError(rw, ErrRequestBody(err), http.StatusRequestEntityTooLarge)
			return
		}
		writeMeshkitError(rw, ErrRequestBody(err), http.StatusBadRequest)
		return
	}
	var registrationErr error
	switch cc.EntityType {
	case entity.RelationshipDefinition:
		var isModelError bool
		var isRegistranError bool
		var r relationship.RelationshipDefinition
		err = json.Unmarshal(cc.Entity, &r)
		if err != nil {
			writeMeshkitError(rw, ErrRequestBody(err), http.StatusBadRequest)
			return
		}
		registeredModel, err := h.registeredModel(r.Model)
		if err != nil {
			// The cause can carry datastore internals, so it is only logged.
			h.log.Error(ErrGetMeshModels(err))
			writeMeshkitError(rw, ErrGetMeshModels(errors.New("the relationship's model could not be looked up")), http.StatusInternalServerError)
			return
		}
		if registeredModel == nil {
			writeMeshkitError(rw, ErrRelationshipModelNotRegistered(r.Model.Name, string(r.Model.Model.Version)), http.StatusBadRequest)
			return
		}
		// Reads join on ModelId, which is not part of the wire format, and
		// evaluation matches on Model.Name, which the payload may omit.
		r.ModelId = &registeredModel.ID
		r.Model = registeredModel.ToReference()
		r.Model.ID = registeredModel.ID
		models.NormalizeRelationshipCase(&r)
		isRegistranError, isModelError, registrationErr = h.registryManager.RegisterEntity(cc.Connection, &r)
		helpers.HandleError(registry.RegistrantHostToV1beta1(cc.Connection), &r, registrationErr, isModelError, isRegistranError)
	}
	err = helpers.WriteLogsToFiles()
	if err != nil {
		// WriteLogsToFiles is an internal flush of registry-attempt
		// state — surface a 500 with MeshKit metadata so the JSON
		// envelope carries a code and remediation, not just the raw
		// stdlib message.
		wrappedErr := ErrWriteRegistryLogs(err)
		h.log.Error(wrappedErr)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
		return
	}
	if registrationErr != nil {
		// The cause can carry datastore internals, so it is only logged.
		h.log.Error(registrationErr)
		wrappedErr := ErrRegisterRelationship()
		h.log.Error(wrappedErr)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
	}
}
