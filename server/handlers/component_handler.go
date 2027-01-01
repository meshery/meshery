package handlers

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"

	"github.com/meshery/meshery/server/helpers"
	"github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/models"

	// "github.com/meshery/meshkit/errors"
	// "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/models/events"

	meshkitOci "github.com/meshery/meshkit/models/oci"
	"github.com/meshery/meshkit/models/registration"
	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
	meshkitutils "github.com/meshery/meshkit/utils"

	patternutils "github.com/meshery/meshery/server/models/pattern/utils"
	_models "github.com/meshery/meshkit/models/meshmodel/core/v1beta1"
	"github.com/meshery/schemas/models/v1alpha3/relationship"
	schemav1beta1 "github.com/meshery/schemas/models/v1beta1"
	"github.com/meshery/schemas/models/v1beta1/connection"
	_model "github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta3/component"
	connectionv1beta3 "github.com/meshery/schemas/models/v1beta3/connection"

	"github.com/meshery/meshkit/models/meshmodel/entity"
	"github.com/meshery/meshkit/models/meshmodel/registry"

	regv1beta1 "github.com/meshery/meshkit/models/meshmodel/registry/v1beta1"
	"gorm.io/gorm"
)

/**Meshmodel endpoints **/

// DefaultPageSizeForMeshModelComponents is the default page size used when listing Meshmodel components.
const DefaultPageSizeForMeshModelComponents = 25

func (h *Handler) GetMeshmodelModelsByCategories(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Add("Content-Type", "application/json")
	enc := json.NewEncoder(rw)
	cat := mux.Vars(r)["category"]
	queryParams := r.URL.Query()
	page, offset, limit, search, order, sort, _ := getPaginationParams(r)
	returnAnnotationComp := queryParams.Get("annotations")

	filter := &regv1beta1.ModelFilter{
		Category:    cat,
		Version:     queryParams.Get("version"),
		Limit:       limit,
		Offset:      offset,
		OrderOn:     order,
		Sort:        sort,
		Annotations: returnAnnotationComp,
	}
	if search != "" {
		filter.Greedy = true
		filter.DisplayName = search
	}
	filter.OrderOn, filter.Sort = sanitizeRegistryOrder(filter.OrderOn, filter.Sort, modelOrderColumns)
	entities, count, _, err := h.registryManager.GetEntities(filter)
	if err != nil {
		wrappedErr := ErrGetMeshModels(err)
		h.log.Error(wrappedErr)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
		return
	}
	var modelDefs []_model.ModelDefinition
	for _, model := range entities {
		model, ok := model.(*_model.ModelDefinition)
		if ok {
			modelDefs = append(modelDefs, *model)
		}
	}

	var pgSize int64
	if limit == 0 {
		pgSize = count
	} else {
		pgSize = int64(limit)
	}

	res := models.MeshmodelsDuplicateAPIResponse{
		Page:       page,
		PageSize:   int(pgSize),
		TotalCount: count,
		Models:     models.FindDuplicateModels(modelDefs),
	}

	if err := enc.Encode(res); err != nil {
		if isClientDisconnect(err) {
			h.log.Debug(ErrEncodeResponse(err))
		} else {
			h.log.Error(ErrEncodeResponse(err))
		}
	}
}

func (h *Handler) GetMeshmodelModelsByCategoriesByModel(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Add("Content-Type", "application/json")
	enc := json.NewEncoder(rw)
	cat := mux.Vars(r)["category"]
	model := mux.Vars(r)["model"]
	queryParams := r.URL.Query()
	page, offset, limit, search, order, sort, _ := getPaginationParams(r)
	var greedy bool
	if search == queryParamTrue {
		greedy = true
	}
	returnAnnotationComp := queryParams.Get("annotations")

	order, sort = sanitizeRegistryOrder(order, sort, modelOrderColumns)
	entities, count, _, err := h.registryManager.GetEntities(&regv1beta1.ModelFilter{
		Category:    cat,
		Name:        model,
		Version:     queryParams.Get("version"),
		Limit:       limit,
		Offset:      offset,
		Greedy:      greedy,
		OrderOn:     order,
		Sort:        sort,
		Annotations: returnAnnotationComp,
	})
	if err != nil {
		wrappedErr := ErrGetMeshModels(err)
		h.log.Error(wrappedErr)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
		return
	}

	var modelDefs []_model.ModelDefinition
	for _, model := range entities {
		model, ok := model.(*_model.ModelDefinition)
		if ok {
			modelDefs = append(modelDefs, *model)
		}
	}

	var pgSize int64
	if limit == 0 {
		pgSize = count
	} else {
		pgSize = int64(limit)
	}

	res := models.MeshmodelsDuplicateAPIResponse{
		Page:       page,
		PageSize:   int(pgSize),
		TotalCount: count,
		Models:     models.FindDuplicateModels(modelDefs),
	}

	if err := enc.Encode(res); err != nil {
		if isClientDisconnect(err) {
			h.log.Debug(ErrEncodeResponse(err))
		} else {
			h.log.Error(ErrEncodeResponse(err))
		}
	}
}

func (h *Handler) GetMeshmodelModels(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Add("Content-Type", "application/json")
	enc := json.NewEncoder(rw)
	queryParams := r.URL.Query()
	page, offset, limit, search, order, sort, _ := getPaginationParams(r)
	v := queryParams.Get("version")
	returnAnnotationComp := queryParams.Get("annotations")

	filter := &regv1beta1.ModelFilter{
		Id:          queryParams.Get("id"),
		Registrant:  queryParams.Get("registrant"),
		Version:     v,
		Limit:       limit,
		Offset:      offset,
		OrderOn:     order,
		Sort:        sort,
		Annotations: returnAnnotationComp,

		Components:    queryParams.Get("components") == queryParamTrue,
		Relationships: queryParams.Get("relationships") == queryParamTrue,
		Status:        queryParams.Get("status"),
		Trim:          queryParams.Get("trim") == queryParamTrue,
	}
	if search != "" {
		filter.DisplayName = search
		filter.Name = search
		filter.Greedy = true
	}

	filter.OrderOn, filter.Sort = sanitizeRegistryOrder(filter.OrderOn, filter.Sort, modelOrderColumns)
	entities, count, _, err := h.registryManager.GetEntities(filter)
	if err != nil {
		wrappedErr := ErrGetMeshModels(err)
		h.log.Error(wrappedErr)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
		return
	}
	var modelDefs []_model.ModelDefinition
	for _, model := range entities {
		model, ok := model.(*_model.ModelDefinition)
		if ok {
			modelDefs = append(modelDefs, *model)
		}
	}
	var pgSize int64
	if limit == 0 {
		pgSize = count
	} else {
		pgSize = int64(limit)
	}

	res := models.MeshmodelsDuplicateAPIResponse{
		Page:       page,
		PageSize:   int(pgSize),
		TotalCount: count,
		Models:     models.FindDuplicateModels(modelDefs),
	}

	if err := enc.Encode(res); err != nil {
		if isClientDisconnect(err) {
			h.log.Debug(ErrEncodeResponse(err))
		} else {
			h.log.Error(ErrEncodeResponse(err))
		}
	}
}

func (h *Handler) GetMeshmodelModelsByName(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Add("Content-Type", "application/json")
	enc := json.NewEncoder(rw)
	name := mux.Vars(r)["model"]
	queryParams := r.URL.Query()
	page, offset, limit, search, order, sort, _ := getPaginationParams(r)
	var greedy bool
	if search == queryParamTrue {
		greedy = true
	}
	v := queryParams.Get("version")
	returnAnnotationComp := queryParams.Get("annotations")
	order, sort = sanitizeRegistryOrder(order, sort, modelOrderColumns)
	entities, count, _, err := h.registryManager.GetEntities(&regv1beta1.ModelFilter{
		Name:        name,
		Version:     v,
		Limit:       limit,
		Offset:      offset,
		Greedy:      greedy,
		OrderOn:     order,
		Sort:        sort,
		Annotations: returnAnnotationComp,

		Components:    queryParams.Get("components") == queryParamTrue,
		Relationships: queryParams.Get("relationships") == queryParamTrue,
	})
	if err != nil {
		wrappedErr := ErrGetMeshModels(err)
		h.log.Error(wrappedErr)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
		return
	}

	var modelDefs []_model.ModelDefinition
	for _, model := range entities {
		model, ok := model.(*_model.ModelDefinition)
		if ok {
			modelDefs = append(modelDefs, *model)
		}
	}

	var pgSize int64
	if limit == 0 {
		pgSize = count
	} else {
		pgSize = int64(limit)
	}

	res := models.MeshmodelsDuplicateAPIResponse{
		Page:       page,
		PageSize:   int(pgSize),
		TotalCount: count,
		Models:     models.FindDuplicateModels(modelDefs),
	}

	if err := enc.Encode(res); err != nil {
		if isClientDisconnect(err) {
			h.log.Debug(ErrEncodeResponse(err))
		} else {
			h.log.Error(ErrEncodeResponse(err))
		}
	}
}

func (h *Handler) GetMeshmodelCategories(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Add("Content-Type", "application/json")
	enc := json.NewEncoder(rw)
	page, offset, limit, search, order, sort, _ := getPaginationParams(r)
	filter := &regv1beta1.CategoryFilter{
		Limit:   limit,
		Offset:  offset,
		OrderOn: order,
		Sort:    sort,
	}
	if search != "" {
		filter.Greedy = true
		filter.Name = search
	}

	filter.OrderOn, filter.Sort = sanitizeRegistryOrder(filter.OrderOn, filter.Sort, categoryOrderColumns)
	categories, count, _, err := h.registryManager.GetEntities(filter)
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

	res := models.MeshmodelCategoriesAPIResponse{
		Page:       page,
		PageSize:   int(pgSize),
		TotalCount: count,
		Categories: categories,
	}

	if err := enc.Encode(res); err != nil {
		if isClientDisconnect(err) {
			h.log.Debug(ErrEncodeResponse(err))
		} else {
			h.log.Error(ErrEncodeResponse(err))
		}
	}
}

func (h *Handler) GetMeshmodelCategoriesByName(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Add("Content-Type", "application/json")
	enc := json.NewEncoder(rw)
	page, offset, limit, search, order, sort, _ := getPaginationParams(r)
	name := mux.Vars(r)["category"]
	var greedy bool
	if search == queryParamTrue {
		greedy = true
	}
	order, sort = sanitizeRegistryOrder(order, sort, categoryOrderColumns)
	categories, count, _, err := h.registryManager.GetEntities(&regv1beta1.CategoryFilter{
		Name:    name,
		Limit:   limit,
		Greedy:  greedy,
		Offset:  offset,
		OrderOn: order,
		Sort:    sort,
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

	res := models.MeshmodelCategoriesAPIResponse{
		Page:       page,
		PageSize:   int(pgSize),
		TotalCount: count,
		Categories: categories,
	}

	if err := enc.Encode(res); err != nil {
		if isClientDisconnect(err) {
			h.log.Debug(ErrEncodeResponse(err))
		} else {
			h.log.Error(ErrEncodeResponse(err))
		}
	}
}

func (h *Handler) GetMeshmodelComponentsByNameByModelByCategory(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Add("Content-Type", "application/json")
	enc := json.NewEncoder(rw)
	page, offset, limit, search, order, sort, _ := getPaginationParams(r)
	name := mux.Vars(r)["name"]

	queryParams := r.URL.Query()
	var greedy bool
	if search == queryParamTrue {
		greedy = true
	}
	typ := mux.Vars(r)["model"]
	cat := mux.Vars(r)["category"]
	v := queryParams.Get("version")
	returnAnnotationComp := queryParams.Get("annotations")
	order, sort = sanitizeRegistryOrder(order, sort, componentOrderColumns)
	entities, count, _, err := h.registryManager.GetEntities(&regv1beta1.ComponentFilter{
		Name:         name,
		CategoryName: cat,
		ModelName:    typ,
		APIVersion:   queryParams.Get("apiVersion"),
		Version:      v,
		Offset:       offset,
		Greedy:       greedy,
		Limit:        limit,
		OrderOn:      order,
		Sort:         sort,
		Annotations:  returnAnnotationComp,
	})
	if err != nil {
		wrappedErr := ErrGetMeshModels(err)
		h.log.Error(wrappedErr)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
		return
	}

	comps := processComponentDefinitions(entities)

	var pgSize int64
	if limit == 0 {
		pgSize = count
	} else {
		pgSize = int64(limit)
	}

	response := models.MeshmodelComponentsDuplicateAPIResponse{
		Page:       page,
		PageSize:   int(pgSize),
		TotalCount: count,
		Components: models.FindDuplicateComponents(comps),
	}

	if err := enc.Encode(response); err != nil {
		if isClientDisconnect(err) {
			h.log.Debug(ErrEncodeResponse(err))
		} else {
			h.log.Error(ErrEncodeResponse(err))
		}
	}
}

func (h *Handler) GetMeshmodelComponentsByNameByCategory(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Add("Content-Type", "application/json")
	enc := json.NewEncoder(rw)
	page, offset, limit, search, order, sort, _ := getPaginationParams(r)
	name := mux.Vars(r)["name"]
	var greedy bool
	queryParams := r.URL.Query()
	if search == queryParamTrue {
		greedy = true
	}
	cat := mux.Vars(r)["category"]
	v := queryParams.Get("version")
	returnAnnotationComp := queryParams.Get("annotations")

	order, sort = sanitizeRegistryOrder(order, sort, componentOrderColumns)
	entities, count, _, err := h.registryManager.GetEntities(&regv1beta1.ComponentFilter{
		Name:         name,
		ModelName:    queryParams.Get("model"),
		CategoryName: cat,
		APIVersion:   queryParams.Get("apiVersion"),
		Version:      v,
		Offset:       offset,
		Limit:        limit,
		Greedy:       greedy,
		OrderOn:      order,
		Sort:         sort,
		Annotations:  returnAnnotationComp,
	})
	if err != nil {
		wrappedErr := ErrGetMeshModels(err)
		h.log.Error(wrappedErr)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
		return
	}
	comps := processComponentDefinitions(entities)

	var pgSize int64
	if limit == 0 {
		pgSize = count
	} else {
		pgSize = int64(limit)
	}

	response := models.MeshmodelComponentsDuplicateAPIResponse{
		Page:       page,
		PageSize:   int(pgSize),
		TotalCount: count,
		Components: models.FindDuplicateComponents(comps),
	}

	if err := enc.Encode(response); err != nil {
		if isClientDisconnect(err) {
			h.log.Debug(ErrEncodeResponse(err))
		} else {
			h.log.Error(ErrEncodeResponse(err))
		}
	}
}

func (h *Handler) GetMeshmodelComponentsByNameByModel(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Add("Content-Type", "application/json")
	enc := json.NewEncoder(rw)
	page, offset, limit, search, order, sort, _ := getPaginationParams(r)
	name := mux.Vars(r)["name"]
	var greedy bool
	queryParams := r.URL.Query()

	if search == queryParamTrue {
		greedy = true
	}
	typ := mux.Vars(r)["model"]
	v := queryParams.Get("version")

	returnAnnotationComp := queryParams.Get("annotations")

	order, sort = sanitizeRegistryOrder(order, sort, componentOrderColumns)
	entities, count, _, err := h.registryManager.GetEntities(&regv1beta1.ComponentFilter{
		Name:        name,
		ModelName:   typ,
		APIVersion:  queryParams.Get("apiVersion"),
		Version:     v,
		Offset:      offset,
		Greedy:      greedy,
		Limit:       limit,
		OrderOn:     order,
		Sort:        sort,
		Annotations: returnAnnotationComp,
	})
	if err != nil {
		wrappedErr := ErrGetMeshModels(err)
		h.log.Error(wrappedErr)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
		return
	}
	comps := processComponentDefinitions(entities)

	var pgSize int64
	if limit == 0 {
		pgSize = count
	} else {
		pgSize = int64(limit)
	}

	response := models.MeshmodelComponentsDuplicateAPIResponse{
		Page:       page,
		PageSize:   int(pgSize),
		TotalCount: count,
		Components: models.FindDuplicateComponents(comps),
	}

	if err := enc.Encode(response); err != nil {
		if isClientDisconnect(err) {
			h.log.Debug(ErrEncodeResponse(err))
		} else {
			h.log.Error(ErrEncodeResponse(err))
		}
	}
}

func (h *Handler) GetAllMeshmodelComponentsByName(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Add("Content-Type", "application/json")
	enc := json.NewEncoder(rw)
	page, offset, limit, search, order, sort, _ := getPaginationParams(r)
	name := mux.Vars(r)["name"]
	var greedy bool
	queryParams := r.URL.Query()
	if search == queryParamTrue {
		greedy = true
	}
	v := queryParams.Get("version")
	returnAnnotationComp := queryParams.Get("annotations")
	order, sort = sanitizeRegistryOrder(order, sort, componentOrderColumns)
	entities, count, _, err := h.registryManager.GetEntities(&regv1beta1.ComponentFilter{
		Name:        name,
		Trim:        queryParams.Get("trim") == queryParamTrue,
		APIVersion:  queryParams.Get("apiVersion"),
		Version:     v,
		ModelName:   queryParams.Get("model"),
		Offset:      offset,
		Limit:       limit,
		Greedy:      greedy,
		OrderOn:     order,
		Sort:        sort,
		Annotations: returnAnnotationComp,
	})
	if err != nil {
		wrappedErr := ErrGetMeshModels(err)
		h.log.Error(wrappedErr)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
		return
	}

	comps := processComponentDefinitions(entities)

	var pgSize int64
	if limit == 0 {
		pgSize = count
	} else {
		pgSize = int64(limit)
	}

	response := models.MeshmodelComponentsDuplicateAPIResponse{
		Page:       page,
		PageSize:   int(pgSize),
		TotalCount: count,
		Components: models.FindDuplicateComponents(comps),
	}

	if err := enc.Encode(response); err != nil {
		if isClientDisconnect(err) {
			h.log.Debug(ErrEncodeResponse(err))
		} else {
			h.log.Error(ErrEncodeResponse(err))
		}
	}
}

func (h *Handler) GetMeshmodelComponentByModel(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Add("Content-Type", "application/json")
	enc := json.NewEncoder(rw)
	page, offset, limit, search, order, sort, _ := getPaginationParams(r)
	typ := mux.Vars(r)["model"]
	queryParams := r.URL.Query()
	v := queryParams.Get("version")

	returnAnnotationComp := queryParams.Get("annotations")
	filter := &regv1beta1.ComponentFilter{
		Id:          queryParams.Get("id"),
		ModelName:   typ,
		Version:     v,
		Trim:        queryParams.Get("trim") == queryParamTrue,
		APIVersion:  queryParams.Get("apiVersion"),
		Limit:       limit,
		Offset:      offset,
		OrderOn:     order,
		Sort:        sort,
		Annotations: returnAnnotationComp,
	}
	if search != "" {
		filter.Greedy = true
		filter.DisplayName = search
	}
	filter.OrderOn, filter.Sort = sanitizeRegistryOrder(filter.OrderOn, filter.Sort, componentOrderColumns)
	entities, count, _, err := h.registryManager.GetEntities(filter)
	if err != nil {
		wrappedErr := ErrGetMeshModels(err)
		h.log.Error(wrappedErr)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
		return
	}
	comps := processComponentDefinitions(entities)

	var pgSize int64
	if limit == 0 {
		pgSize = count
	} else {
		pgSize = int64(limit)
	}

	response := models.MeshmodelComponentsDuplicateAPIResponse{
		Page:       page,
		PageSize:   int(pgSize),
		TotalCount: count,
		Components: models.FindDuplicateComponents(comps),
	}

	if err := enc.Encode(response); err != nil {
		if isClientDisconnect(err) {
			h.log.Debug(ErrEncodeResponse(err))
		} else {
			h.log.Error(ErrEncodeResponse(err))
		}
	}
}

func (h *Handler) GetMeshmodelComponentByModelByCategory(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Add("Content-Type", "application/json")
	enc := json.NewEncoder(rw)
	page, offset, limit, search, order, sort, _ := getPaginationParams(r)
	typ := mux.Vars(r)["model"]
	cat := mux.Vars(r)["category"]
	queryParams := r.URL.Query()
	v := queryParams.Get("version")
	returnAnnotationComp := queryParams.Get("annotations")
	filter := &regv1beta1.ComponentFilter{
		CategoryName: cat,
		ModelName:    typ,
		Version:      v,
		Trim:         queryParams.Get("trim") == queryParamTrue,
		APIVersion:   queryParams.Get("apiVersion"),
		Limit:        limit,
		Offset:       offset,
		OrderOn:      order,
		Sort:         sort,
		Annotations:  returnAnnotationComp,
	}
	if search != "" {
		filter.Greedy = true
		filter.DisplayName = search
	}
	filter.OrderOn, filter.Sort = sanitizeRegistryOrder(filter.OrderOn, filter.Sort, componentOrderColumns)
	entities, count, _, err := h.registryManager.GetEntities(filter)
	if err != nil {
		wrappedErr := ErrGetMeshModels(err)
		h.log.Error(wrappedErr)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
		return
	}
	comps := processComponentDefinitions(entities)

	var pgSize int64
	if limit == 0 {
		pgSize = count
	} else {
		pgSize = int64(limit)
	}

	response := models.MeshmodelComponentsDuplicateAPIResponse{
		Page:       page,
		PageSize:   int(pgSize),
		TotalCount: count,
		Components: models.FindDuplicateComponents(comps),
	}

	if err := enc.Encode(response); err != nil {
		if isClientDisconnect(err) {
			h.log.Debug(ErrEncodeResponse(err))
		} else {
			h.log.Error(ErrEncodeResponse(err))
		}
	}
}

func (h *Handler) GetMeshmodelComponentByCategory(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Add("Content-Type", "application/json")
	enc := json.NewEncoder(rw)
	page, offset, limit, search, order, sort, _ := getPaginationParams(r)
	cat := mux.Vars(r)["category"]
	queryParams := r.URL.Query()
	v := queryParams.Get("version")
	returnAnnotationComp := queryParams.Get("annotations")
	filter := &regv1beta1.ComponentFilter{
		CategoryName: cat,
		Version:      v,
		Trim:         queryParams.Get("trim") == queryParamTrue,
		APIVersion:   queryParams.Get("apiVersion"),
		Limit:        limit,
		Offset:       offset,
		OrderOn:      order,
		Sort:         sort,
		Annotations:  returnAnnotationComp,
	}
	if search != "" {
		filter.Greedy = true
		filter.DisplayName = search
	}
	filter.OrderOn, filter.Sort = sanitizeRegistryOrder(filter.OrderOn, filter.Sort, componentOrderColumns)
	entities, count, _, err := h.registryManager.GetEntities(filter)
	if err != nil {
		wrappedErr := ErrGetMeshModels(err)
		h.log.Error(wrappedErr)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
		return
	}
	comps := processComponentDefinitions(entities)

	var pgSize int64
	if limit == 0 {
		pgSize = count
	} else {
		pgSize = int64(limit)
	}

	response := models.MeshmodelComponentsDuplicateAPIResponse{
		Page:       page,
		PageSize:   int(pgSize),
		TotalCount: count,
		Components: models.FindDuplicateComponents(comps),
	}

	if err := enc.Encode(response); err != nil {
		if isClientDisconnect(err) {
			h.log.Debug(ErrEncodeResponse(err))
		} else {
			h.log.Error(ErrEncodeResponse(err))
		}
	}
}

func (h *Handler) GetAllMeshmodelComponents(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Add("Content-Type", "application/json")
	enc := json.NewEncoder(rw)
	page, offset, limit, search, order, sort, _ := getPaginationParams(r)
	queryParams := r.URL.Query()
	v := queryParams.Get("version")
	returnAnnotationComp := queryParams.Get("annotations")
	filter := &regv1beta1.ComponentFilter{
		Id:          queryParams.Get("id"),
		Version:     v,
		Trim:        queryParams.Get("trim") == queryParamTrue,
		APIVersion:  queryParams.Get("apiVersion"),
		Limit:       limit,
		Offset:      offset,
		OrderOn:     order,
		Sort:        sort,
		Annotations: returnAnnotationComp,
	}
	if search != "" {
		filter.Greedy = true
		filter.DisplayName = search
	}
	filter.OrderOn, filter.Sort = sanitizeRegistryOrder(filter.OrderOn, filter.Sort, componentOrderColumns)
	entities, count, _, err := h.registryManager.GetEntities(filter)
	if err != nil {
		wrappedErr := ErrGetMeshModels(err)
		h.log.Error(wrappedErr)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
		return
	}
	comps := processComponentDefinitions(entities)

	var pgSize int64

	if limit == 0 {
		pgSize = count
	} else {
		pgSize = int64(limit)
	}

	res := models.MeshmodelComponentsDuplicateAPIResponse{
		Page:       page,
		PageSize:   int(pgSize),
		TotalCount: count,
		Components: models.FindDuplicateComponents(comps),
	}

	if err := enc.Encode(res); err != nil {
		if isClientDisconnect(err) {
			h.log.Debug(ErrEncodeResponse(err))
		} else {
			h.log.Error(ErrEncodeResponse(err))
		}
	}
}

const (
	maxRegistryRegistrationPayloadSize = 10 << 20 // 10 MiB
	maxEntityStatusPayloadSize         = 1 << 20  // 1 MiB
)

// decodeBoundedRegistryBody decodes the first JSON value and then consumes the
// remainder, preserving any MaxBytesError even when only trailing data exceeds
// the limit.
func decodeBoundedRegistryBody(body io.Reader, dst any) error {
	if err := json.NewDecoder(body).Decode(dst); err != nil {
		return err
	}
	_, err := io.Copy(io.Discard, body)
	return err
}

// RegisterMeshmodelComponents expects the request body to be JSON, decoded into a registry.MeshModelRegistrantData.
func (h *Handler) RegisterMeshmodelComponents(rw http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(rw, r.Body, maxRegistryRegistrationPayloadSize)
	var cc registry.MeshModelRegistrantData
	err := decodeBoundedRegistryBody(r.Body, &cc)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			h.log.Error(ErrRequestBody(err))
			writeMeshkitError(rw, ErrRequestBody(err), http.StatusRequestEntityTooLarge)
			return
		}
		h.log.Error(ErrRequestBody(err))
		writeMeshkitError(rw, ErrRequestBody(err), http.StatusBadRequest)
		return
	}
	var c component.ComponentDefinition
	switch cc.EntityType {
	case entity.ComponentDefinition:
		var isModelError bool
		var isRegistranError bool
		err = json.Unmarshal(cc.Entity, &c)
		if err != nil {
			h.log.Error(models.ErrUnmarshal(err, "component definition"))
			writeMeshkitError(rw, models.ErrUnmarshal(err, "component definition"), http.StatusBadRequest)
			return
		}
		// Reject model metadata or component kind values that could escape the
		// registry or SVG directories (CWE-22).
		if c.Model != nil && (!isSafePathComponent(c.Model.Name) || !isSafePathComponent(c.Model.Version) || !isSafePathComponent(c.Model.Model.Version)) {
			err := fmt.Errorf("invalid model name or version: must be a single path component")
			h.log.Error(ErrRequestBody(err))
			writeMeshkitError(rw, ErrRequestBody(err), http.StatusBadRequest)
			return
		}
		if !isSafePathComponent(c.Component.Kind) {
			err := fmt.Errorf("invalid component kind: must be a single path component")
			h.log.Error(ErrRequestBody(err))
			writeMeshkitError(rw, ErrRequestBody(err), http.StatusBadRequest)
			return
		}
		utils.WriteSVGsOnFileSystem(&c)
		isRegistranError, isModelError, err = h.registryManager.RegisterEntity(cc.Connection, &c)
		helpers.HandleError(registry.RegistrantHostToV1beta1(cc.Connection), &c, err, isModelError, isRegistranError)
	}
	err = helpers.WriteLogsToFiles()
	if err != nil {
		// WriteLogsToFiles is an internal flush of registry-attempt
		// state to REGISTRY_LOG_FILE — the failure is server-side
		// (filesystem permissions, disk full, marshal error), so
		// surface a 500 with structured remediation instead of the
		// previous raw 400.
		wrappedErr := ErrWriteRegistryLogs(err)
		h.log.Error(wrappedErr)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
		return
	}
}

func (h *Handler) GetMeshmodelRegistrants(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Add("Content-Type", "application/json")
	enc := json.NewEncoder(rw)
	page, offset, limit, search, order, sort, _ := getPaginationParams(r)
	order, sort = sanitizeRegistryOrder(order, sort, registrantOrderColumns)

	filter := &_models.HostFilter{
		Limit:   limit,
		Offset:  offset,
		Sort:    sort,
		OrderOn: order,
	}
	if search != "" {
		filter.Greedy = true
		filter.DisplayName = search
	}
	hosts, count, err := h.registryManager.GetRegistrants(filter)
	if err != nil {
		h.log.Error(ErrGetMeshModels(err))
		writeMeshkitError(rw, ErrGetMeshModels(err), http.StatusInternalServerError)
		return
	}

	var pgSize int64

	if limit == 0 {
		pgSize = count
	} else {
		pgSize = int64(limit)
	}
	res := models.MeshmodelRegistrantsAPIResponse{
		Page:        page,
		PageSize:    int(pgSize),
		TotalCount:  count,
		Registrants: hosts,
	}

	if err := enc.Encode(res); err != nil {
		if isClientDisconnect(err) {
			h.log.Debug(ErrEncodeResponse(err))
		} else {
			h.log.Error(ErrEncodeResponse(err))
		}
	}
}

// UpdateEntityStatus expects the request body to be a JSON object with id, status, displayName (and legacy displayname) fields.
func (h *Handler) UpdateEntityStatus(rw http.ResponseWriter, r *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	r.Body = http.MaxBytesReader(rw, r.Body, maxEntityStatusPayloadSize)
	userID := user.ID
	token, err := provider.GetProviderToken(r)
	if err != nil {
		h.log.Error(ErrRetrieveUserToken(err))
		writeMeshkitError(rw, ErrRetrieveUserToken(err), http.StatusInternalServerError)
		return
	}
	entityType := mux.Vars(r)["entityType"]
	var updateData struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		// displayName is the canonical wire key (EntityStatusPayload in the
		// schemas registry construct); displayname is the legacy spelling
		// still sent by pre-/api/registry clients.
		DisplayName       string `json:"displayName"`
		DisplayNameLegacy string `json:"displayname"`
	}
	err = decodeBoundedRegistryBody(r.Body, &updateData)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			h.log.Error(ErrRequestBody(err))
			writeMeshkitError(rw, ErrRequestBody(err), http.StatusRequestEntityTooLarge)
			return
		}
		h.log.Error(ErrRequestBody(err))
		writeMeshkitError(rw, ErrRequestBody(err), http.StatusBadRequest)
		return
	}
	if updateData.DisplayName == "" {
		updateData.DisplayName = updateData.DisplayNameLegacy
	}

	eventBuilder := events.NewEvent().ActedUpon(userID).FromOwner(userID).FromSystem(*h.SystemID).WithCategory(entityType).WithAction("update")
	err = h.registryManager.UpdateEntityStatus(updateData.ID, updateData.Status, entityType)
	if err != nil {
		wrappedErr := ErrUpdateEntityStatus(err)
		eventBuilder.WithSeverity(events.Error).WithDescription(fmt.Sprintf("Failed to update '%s' status to %s", updateData.DisplayName, updateData.Status)).WithMetadata(map[string]interface{}{
			"error": wrappedErr,
		})
		_event := eventBuilder.Build()
		h.persistAndPublish(provider, token, userID, _event)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
		return
	}

	description := fmt.Sprintf("Status of '%s' updated to %s.", updateData.DisplayName, updateData.Status)

	event := eventBuilder.WithSeverity(events.Informational).WithDescription(description).Build()
	h.persistAndPublish(provider, token, userID, event)

	// Respond with success status
	rw.WriteHeader(http.StatusNoContent)
}

// processComponentDefinitions processes a list of entities and extracts component definitions,
// it also sets the ModelReference field for each component definition.
func processComponentDefinitions(entities []entity.Entity) []component.ComponentDefinition {
	comps := make([]component.ComponentDefinition, 0, len(entities))
	for _, r := range entities {
		comp, ok := r.(*component.ComponentDefinition)
		if ok {
			if comp.Model != nil {
				comp.ModelReference = patternutils.ModelReferenceV1beta2ToV1beta1(comp.Model.ToReference())
			}

			comps = append(comps, *comp)
		}

	}
	return comps
}

// setRegistryLogger opens meshkit's registry log files. It is a variable so
// tests can make it fail without touching the real home directory. It is
// package-level state: a test that replaces it must not call t.Parallel and
// must restore the original with t.Cleanup.
var setRegistryLogger = meshkitRegistryUtils.SetLogger

// request content byte in form value and header of the type in form

func (h *Handler) RegisterMeshmodels(rw http.ResponseWriter, r *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	var response models.RegistryAPIResponse
	regErrorStore := models.NewRegistrationFailureLogHandler()
	var tempFilePath string
	var mu sync.Mutex
	defer func() {
		_ = r.Body.Close()
	}()
	userID := user.ID
	var message string

	token, err := provider.GetProviderToken(r)
	if err != nil {
		h.log.Error(ErrRetrieveUserToken(err))
		writeMeshkitError(rw, ErrRetrieveUserToken(err), http.StatusInternalServerError)
		return
	}

	//Here the codes handles to decode and store the data from the payload
	const maxRegisterMeshmodelsPayloadSize = 4 << 20 // 4 MiB
	r.Body = http.MaxBytesReader(rw, r.Body, maxRegisterMeshmodelsPayloadSize)

	var importRequest schemav1beta1.ImportRequest

	err = decodeBoundedRegistryBody(r.Body, &importRequest)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			h.log.Info("Request body exceeds maximum allowed size")
			h.sendErrorEvent(userID, provider, "Request body exceeds maximum allowed size", err, token)
			writeMeshkitError(rw, ErrRequestBody(err), http.StatusRequestEntityTooLarge)
			return
		}
		h.log.Info("Error in unmarshalling request body")
		h.sendErrorEvent(userID, provider, "Error in unmarshalling request body", err, token)
		writeMeshkitError(rw, models.ErrUnmarshal(err, "import request"), http.StatusBadRequest)
		return
	}

	registrationHelper := registration.NewRegistrationHelper(
		utils.UI,
		h.registryManager,
		regErrorStore,
	)
	var dir models.ModelDir
	switch importRequest.UploadType {
	case "csv":
		err := setRegistryLogger(false)
		if err != nil {
			h.handleError(rw, err, "Error setting logger")
			h.sendErrorEvent(userID, provider, "Error setting logger", err, token)
			return
		}
		fetchBase64DataFromDataURL := func(dataURL string) ([]byte, error) {
			if strings.HasPrefix(dataURL, "data:text/csv;base64,") {
				base64Data := strings.TrimPrefix(dataURL, "data:text/csv;base64,")
				return base64.StdEncoding.DecodeString(base64Data)
			}
			return nil, ErrFileType("file is not of type csv")
		}
		modelCSVData, err := fetchBase64DataFromDataURL(importRequest.ImportBody.ModelCsv)
		if err != nil {
			h.handleError(rw, err, "Error fetching or decoding Model CSV")
			h.sendErrorEvent(userID, provider, "Error fetching or decoding Model CSV", err, token)
			return
		}
		modelCsvFile, err := os.CreateTemp("", "model-*.csv")
		if err != nil {
			err = ErrCreateFile(err, "Error creating temp file for Model CSV")
			h.handleError(rw, err, "Error creating temp file for Model CSV")
			h.sendErrorEvent(userID, provider, "Error creating temp file for Model CSV", err, token)
			return
		}
		defer func() {
			if err := modelCsvFile.Close(); err != nil {
				h.log.Error(err)
			}
		}()

		_, err = modelCsvFile.Write(modelCSVData)
		if err != nil {
			err = ErrWritingIntoFile(err, "Error writing Model CSV to temp file")
			h.handleError(rw, err, "Error writing Model CSV to temp file")
			h.sendErrorEvent(userID, provider, "Error writing Model CSV to temp file", err, token)
			return
		}

		componentCSVData, err := fetchBase64DataFromDataURL(importRequest.ImportBody.ComponentCsv)
		if err != nil {
			h.handleError(rw, err, "Error fetching or decoding Component CSV")
			h.sendErrorEvent(userID, provider, "Error fetching or decoding Component CSV", err, token)
			return
		}

		componentCsvFile, err := os.CreateTemp("", "component-*.csv")
		if err != nil {
			err = ErrCreateFile(err, "Error creating temp file for Component CSV")
			h.handleError(rw, err, "Error creating temp file for Component CSV")
			h.sendErrorEvent(userID, provider, "Error creating temp file for Component CSV", err, token)
			return
		}
		defer func() {
			if err := componentCsvFile.Close(); err != nil {
				h.log.Error(err)
			}
		}()

		_, err = componentCsvFile.Write(componentCSVData)
		if err != nil {
			err = ErrWritingIntoFile(err, "Error writing Component CSV to temp file")
			h.handleError(rw, err, "Error writing Component CSV to temp file")
			h.sendErrorEvent(userID, provider, "Error writing Component CSV to temp file", err, token)
			return
		}

		relationshipCSVData, err := fetchBase64DataFromDataURL(importRequest.ImportBody.RelationshipCSV)
		if err != nil {
			h.handleError(rw, err, "Error fetching or decoding Model CSV")
			h.sendErrorEvent(userID, provider, "Error fetching or decoding Model CSV", err, token)
			return
		}
		relationshipCsvFile, err := os.CreateTemp("", "relationship-*.csv")
		if err != nil {
			err = ErrCreateFile(err, "Error creating temp file for Model CSV")
			h.handleError(rw, err, "Error creating temp file for Model CSV")
			h.sendErrorEvent(userID, provider, "Error creating temp file for Model CSV", err, token)
			return
		}
		defer func() {
			if err := relationshipCsvFile.Close(); err != nil {
				h.log.Error(err)
			}
		}()

		_, err = relationshipCsvFile.Write(relationshipCSVData)
		if err != nil {
			err = ErrWritingIntoFile(err, "Error writing Model CSV to temp file")
			h.handleError(rw, err, "Error writing Model CSV to temp file")
			h.sendErrorEvent(userID, provider, "Error writing Model CSV to temp file", err, token)
			return
		}

		var wg sync.WaitGroup
		modelLocation := filepath.Join(os.Getenv("HOME"), utils.RegistryLocation)
		if _, err := os.Stat(modelLocation); os.IsNotExist(err) {
			_ = os.MkdirAll(modelLocation, 0755)
		}

		tempDir, err := os.MkdirTemp("", "tempData")
		if err != nil {
			h.handleError(rw, err, "Error creating temporary directory")
			h.sendErrorEvent(userID, provider, "Error creating temporary directory", err, token)
			return
		}
		defer func() {
			if err := os.RemoveAll(tempDir); err != nil {
				h.log.Error(err)
			}
		}()
		selectedModel := strings.TrimSpace(importRequest.ImportBody.Model.Model)
		err = meshkitRegistryUtils.InvokeGenerationFromSheet(&wg, tempDir, 0, 0, "", selectedModel, modelCsvFile.Name(), componentCsvFile.Name(), "", relationshipCsvFile.Name(), 0, nil)
		if err != nil {
			h.handleError(rw, err, "Error invoking generation from sheet")
			h.sendErrorEvent(userID, provider, "Error invoking generation from sheet", err, token)
			return
		}

		modelDirPaths, err := models.GetModelDirectoryPaths(tempDir)
		if err != nil {
			h.log.Error(models.ErrSeedingComponents(err))
		}
		if selectedModel != "" && len(modelDirPaths) == 0 {
			err := ErrModelNotFound(selectedModel)
			writeMeshkitError(rw, err, http.StatusNotFound)
			h.sendErrorEvent(userID, provider, err.Error(), err, token)
			return
		}
		h.sendEventForImport(userID, provider, 0, "", true, token)

		if importRequest.Register {
			for _, dirPath := range modelDirPaths {
				dir := models.NewModelDir(dirPath)
				registrationHelper.Register(dir)
			}
		} else {
			return
		}

		if _, err := os.Stat(modelLocation); os.IsNotExist(err) {
			_ = os.MkdirAll(modelLocation, 0755)
		}

		err = utils.CopyDirectory(tempDir, modelLocation)
		if err != nil {
			h.handleError(rw, err, "Error copying data to model location")
			h.sendErrorEvent(userID, provider, "Error copying data to model location", err, token)
			return
		}

	//Case when it is URL and them the model is generated from the URL
	case "url":

		model := &meshkitRegistryUtils.ModelCSV{
			Model:             importRequest.ImportBody.Model.Model,
			ModelDisplayName:  importRequest.ImportBody.Model.ModelDisplayName,
			PrimaryColor:      importRequest.ImportBody.Model.PrimaryColor,
			SecondaryColor:    importRequest.ImportBody.Model.SecondaryColor,
			Category:          importRequest.ImportBody.Model.Category,
			Registrant:        importRequest.ImportBody.Model.Registrant,
			Shape:             importRequest.ImportBody.Model.Shape,
			SubCategory:       importRequest.ImportBody.Model.SubCategory,
			SVGColor:          importRequest.ImportBody.Model.SvgColor,
			SVGWhite:          importRequest.ImportBody.Model.SvgWhite,
			SVGComplete:       importRequest.ImportBody.Model.SvgComplete,
			IsAnnotation:      strconv.FormatBool(importRequest.ImportBody.Model.IsAnnotation),
			PublishToRegistry: strconv.FormatBool(importRequest.ImportBody.Model.PublishToRegistry),
		}
		setDefaultValues(model)
		//Model generation starts from here
		model.Model = strings.ToLower(model.Model)

		if err := validateModelSourceURL(importRequest.ImportBody.Url); err != nil {
			reqErr := models.ErrDoRequest(err, "GET", importRequest.ImportBody.Url)
			h.log.Error(reqErr)
			writeMeshkitError(rw, reqErr, http.StatusBadRequest)
			h.sendErrorEvent(userID, provider, "Invalid URL for model generation", reqErr, token)
			return
		}
		// Reject surrounding whitespace rather than silently sharing the workspace
		// of the model with the same name without that whitespace.
		if model.Model == "" || !isSafePathComponent(model.Model) || strings.TrimSpace(model.Model) != model.Model {
			pathErr := fmt.Errorf("invalid model name: must be a non-empty single path component without leading or trailing whitespace")
			h.log.Error(ErrRequestBody(pathErr))
			writeMeshkitError(rw, ErrRequestBody(pathErr), http.StatusBadRequest)
			h.sendErrorEvent(userID, provider, "Invalid model name", pathErr, token)
			return
		}

		pkg, version, err := meshkitRegistryUtils.GenerateModels(model.Registrant, importRequest.ImportBody.Url, model.Model)
		if err != nil {
			h.handleError(rw, err, "Error generating model")
			h.sendErrorEvent(userID, provider, "Error generating model", err, token)
			return
		}
		if strings.TrimSpace(version) == "" || !isSafePathComponent(version) {
			verErr := fmt.Errorf("invalid model version: must be a non-empty single path component")
			h.log.Error(ErrRequestBody(verErr))
			writeMeshkitError(rw, ErrRequestBody(verErr), http.StatusBadRequest)
			h.sendErrorEvent(userID, provider, "Invalid model version", verErr, token)
			return
		}
		modelDirPath, compDirPath, err := utils.CreateVersionedDirectoryForModelAndComp(version, model.Model)
		if err != nil {
			h.handleError(rw, err, "Error decoding JSON into ModelCSV")
			h.sendErrorEvent(userID, provider, "Error decoding JSON into ModelCSV", err, token)
			return
		}
		filePath := filepath.Join(modelDirPath, model.Model+".json")
		modelDef := model.CreateModelDefinition(version, utils.DefVersion)
		err = modelDef.WriteModelDefinition(filePath, "json")
		if err != nil {
			h.handleError(rw, err, "Error decoding JSON into ModelCSV")
			h.sendErrorEvent(userID, provider, "Error decoding JSON into ModelCSV", err, token)
			return
		}

		//Component generation starts here
		lengthofComps, _, err := meshkitRegistryUtils.GenerateComponentsFromPkg(pkg, compDirPath, utils.DefVersion, modelDef, model.Group)
		if err != nil {
			h.handleError(rw, err, "Error generating components")
			h.sendErrorEvent(userID, provider, "Error generating components", err, token)
			return
		}

		//Event when the URL is used to show that we g
		h.sendEventForImport(userID, provider, lengthofComps, model.Model, false, token)
		if importRequest.Register {
			dir = models.NewModelDir(modelDirPath)
			registrationHelper.Register(dir)
		} else {
			return
		}

	case "file":
		if importRequest.ImportBody.FileName != "" && !isSafePathComponent(importRequest.ImportBody.FileName) {
			fnErr := fmt.Errorf("invalid file name: must be a single path component")
			h.log.Error(ErrRequestBody(fnErr))
			writeMeshkitError(rw, ErrRequestBody(fnErr), http.StatusBadRequest)
			h.sendErrorEvent(userID, provider, "Invalid file name", fnErr, token)
			return
		}
		base64Data, err := json.Marshal(importRequest.ImportBody.ModelFile)
		if err != nil {
			h.log.Error(models.ErrMarshal(err, "model file"))
			writeMeshkitError(rw, models.ErrMarshal(err, "model file"), http.StatusInternalServerError)
			return
		}
		base64String := string(base64Data)
		// Remove surrounding JSON string quotes safely
		if len(base64String) < 2 || base64String[0] != '"' || base64String[len(base64String)-1] != '"' {
			invalidErr := ErrInvalidBase64Data(fmt.Errorf("model file must be a base64-encoded string"))
			h.log.Error(invalidErr)
			writeMeshkitError(rw, invalidErr, http.StatusBadRequest)
			return
		}
		base64String = base64String[1 : len(base64String)-1]

		decodedBytes, err := base64.StdEncoding.DecodeString(base64String)
		if err != nil {
			h.log.Error(fmt.Errorf("invalid base64 data: %w", err))
			writeMeshkitError(rw, ErrInvalidBase64Data(err), http.StatusBadRequest)
			return
		}
		tempFilePath, err = CreateTemp(importRequest.ImportBody.FileName, decodedBytes)
		if err != nil {
			err = meshkitutils.ErrCreateFile(err, "Error creating temp file")
			h.handleError(rw, err, err.Error())
			h.sendErrorEvent(userID, provider, "Error creating temp file", err, token)
			return
		}
		defer func() {
			if err := os.Remove(tempFilePath); err != nil {
				h.log.Error(err)
			}
		}()

		dir = models.NewModelDir(tempFilePath)
		if importRequest.Register {
			registrationHelper.Register(dir)
		}
	case "urlImport":
		downloadFile := func(targetURL string) ([]byte, error) {
			if _, err := utils.ValidateSafeURL(targetURL); err != nil {
				return nil, models.ErrDoRequest(err, "GET", targetURL)
			}
			client := utils.NewSafeHTTPClient(60 * time.Second)
			resp, err := client.Get(targetURL)
			if err != nil {
				return nil, models.ErrDoRequest(err, "GET", targetURL)
			}
			defer func() {
				_ = resp.Body.Close()
			}()

			if resp.StatusCode != http.StatusOK {
				return nil, models.ErrDoRequest(fmt.Errorf("failed to download file. Status code: %d", resp.StatusCode), "GET", targetURL)
			}

			const maxDownloadFileSize = 10 * 1024 * 1024
			fileData, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxDownloadFileSize)+1))
			if err != nil {
				return nil, models.ErrDoRequest(err, "GET", targetURL)
			}
			if len(fileData) > maxDownloadFileSize {
				return nil, models.ErrDoRequest(fmt.Errorf("file size exceeds maximum allowed limit of %d bytes", maxDownloadFileSize), "GET", targetURL)
			}

			return fileData, nil
		}

		// Download the file from the provided URL
		fileData, err := downloadFile(importRequest.ImportBody.Url)
		if err != nil {
			h.log.Error(err)
			writeMeshkitError(rw, err, http.StatusBadRequest)
			h.sendErrorEvent(userID, provider, "Error downloading file from URL", err, token)
			return
		}
		isOCI := meshkitOci.IsOCIArtifact(fileData)
		fileType := ".tar"
		if !isOCI {
			fileType = detectFileType(fileData)
		}
		name := "model" + fileType
		//write the file to a temp file
		tempFilePath, err = CreateTemp(name, fileData)
		if err != nil {
			err = meshkitutils.ErrCreateFile(err, "Error creating temp file")
			h.handleError(rw, err, "Error creating temp file")
			h.sendErrorEvent(userID, provider, "Error creating temp file", err, token)
			return
		}
		defer func() {
			if err := os.Remove(tempFilePath); err != nil {
				h.log.Error(err)
			}
		}()

		dir = models.NewModelDir(tempFilePath)
		if importRequest.Register {
			registrationHelper.Register(dir)
		}
	}

	h.handleRegistrationAndError(registrationHelper, &mu, &response, regErrorStore)
	var errMsg string
	message = writeMessageString(&response)
	if response.EntityCount.TotalErrCount > 0 {
		errMsg = ErrMsgContruct(&response)
	}

	h.sendSuccessResponse(rw, userID, provider, message, errMsg, &response, token)

}

var (
	ociRepositoryNamePattern = regexp.MustCompile(`^[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*$`)
	ociRepositoryNameInvalid = regexp.MustCompile(`[^a-z0-9]+`)
)

const (
	ociRepositoryNameMinLength = 2
	ociRepositoryNameMaxLength = 255
)

// ociRepositoryName maps a model name to a valid OCI repository name, with
// "model" as the fallback; see ociRepositoryNameOr.
func ociRepositoryName(modelName string) string {
	return ociRepositoryNameOr(modelName, "model")
}

// ociRepositoryNameOr maps name to a valid OCI repository name. A valid name
// is returned unchanged. Any other name is lowercased, and each run of
// characters other than a-z and 0-9, including "." and "_", becomes "-" (so
// "Istio.Base" becomes "istio-base"). fallback, itself a
// valid repository name, replaces a name with nothing left and is appended to
// one that is too short. The mapping is lossy: distinct names can sanitize to
// the same repository name (for example "foo bar" and "foo-bar"), so callers
// pushing to a shared registry should be aware of possible collisions.
func ociRepositoryNameOr(name, fallback string) string {
	if len(name) >= ociRepositoryNameMinLength && len(name) <= ociRepositoryNameMaxLength &&
		ociRepositoryNamePattern.MatchString(name) {
		return name
	}
	sanitized := strings.Trim(ociRepositoryNameInvalid.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(sanitized) > ociRepositoryNameMaxLength {
		sanitized = strings.TrimRight(sanitized[:ociRepositoryNameMaxLength], "-")
	}
	switch {
	case sanitized == "":
		return fallback
	case len(sanitized) < ociRepositoryNameMinLength:
		return sanitized + "-" + fallback
	}
	return sanitized
}

// isSafePathComponent reports whether s can be interpolated into a filesystem
// path as a single component without escaping its parent directory. An empty
// string is harmless (filepath.Join drops it) and is accepted.
func isSafePathComponent(s string) bool {
	return s == "" || utils.IsSafePathSegment(s)
}

// validateModelSourceURL reports whether rawURL may be used as a model
// generation source: an http(s) URL accepted by ValidateSafeURL, or a
// git://github.com URL, which the GitHub generator consumes.
func validateModelSourceURL(rawURL string) error {
	if parsed, err := url.Parse(rawURL); err == nil && parsed.Scheme == "git" && parsed.Host == "github.com" && parsed.User == nil {
		return nil
	}
	_, err := utils.ValidateSafeURL(rawURL)
	return err
}

func parseOptionalBoolQueryParam(r *http.Request, key string, defaultVal bool) (bool, error) {
	values, ok := r.URL.Query()[key]
	if !ok {
		return defaultVal, nil
	}
	raw := ""
	if len(values) > 0 {
		raw = values[0]
	}
	parsed, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("invalid boolean value %q for query parameter %q: %w", raw, key, err)
	}
	return parsed, nil
}

// readExportFile reads a generated export archive from disk. It is a variable
// so tests can simulate read failures. It is package-level state: a test that
// replaces it must not call t.Parallel and must restore the original with
// t.Cleanup.
var readExportFile = os.ReadFile

// uniqueExportModels keeps only model definitions and drops registry rows that
// repeat the same model, preserving the registry's order.
func uniqueExportModels(entities []entity.Entity) []*_model.ModelDefinition {
	seen := make(map[uuid.UUID]struct{}, len(entities))
	models := make([]*_model.ModelDefinition, 0, len(entities))
	for _, e := range entities {
		def, ok := e.(*_model.ModelDefinition)
		if !ok || def == nil {
			continue
		}
		if _, ok := seen[def.ID]; ok {
			continue
		}
		seen[def.ID] = struct{}{}
		models = append(models, def)
	}
	return models
}

// ambiguousExportModelMessage lists every candidate so the caller can retry
// with an exact model name, a version, or a model ID.
func ambiguousExportModelMessage(name string, models []*_model.ModelDefinition) string {
	candidates := make([]string, 0, len(models))
	for _, m := range models {
		candidates = append(candidates, fmt.Sprintf("%s (id: %s, version: %s)", m.Name, m.ID, m.Model.Version))
	}
	return fmt.Sprintf("multiple models match name %q: %s; retry with the exact model name, a version, or by model ID", name, strings.Join(candidates, ", "))
}

// selectExportQueryParam resolves a canonical camelCase export query parameter
// with fallback to its legacy snake_case alias. Repeated occurrences of either
// spelling are rejected; an absent or empty canonical value intentionally falls
// back to a non-empty legacy value for backward compatibility before defaulting.
func selectExportQueryParam(query url.Values, canonical, legacy, defaultValue string) (value, paramName string, err error) {
	canonicalValues := query[canonical]
	if len(canonicalValues) > 1 {
		return "", canonical, fmt.Errorf("query parameter %q must not be repeated", canonical)
	}
	legacyValues := query[legacy]
	if len(legacyValues) > 1 {
		return "", legacy, fmt.Errorf("query parameter %q must not be repeated", legacy)
	}

	if len(canonicalValues) == 1 && canonicalValues[0] != "" {
		return canonicalValues[0], canonical, nil
	}
	if len(legacyValues) == 1 && legacyValues[0] != "" {
		return legacyValues[0], legacy, nil
	}

	return defaultValue, canonical, nil
}

func (h *Handler) ExportModel(rw http.ResponseWriter, r *http.Request) {
	modelId := r.URL.Query().Get("id")
	name := r.URL.Query().Get("name")
	version := r.URL.Query().Get("version")
	// outputFormat/fileType are the canonical camelCase wire params (schemas
	// registry construct); the snake_case spellings are the legacy forms
	// still sent by pre-/api/registry clients.
	query := r.URL.Query()
	selectedOutputFormat, outputFormatParam, err := selectExportQueryParam(query, "outputFormat", "output_format", "json")
	if err != nil {
		writeJSONError(rw, err.Error(), http.StatusBadRequest)
		return
	}
	selectedFileType, fileTypeParam, err := selectExportQueryParam(query, "fileType", "file_type", "oci")
	if err != nil {
		writeJSONError(rw, err.Error(), http.StatusBadRequest)
		return
	}
	if selectedOutputFormat != "json" && selectedOutputFormat != "yaml" {
		writeJSONError(rw, fmt.Sprintf("invalid %s %q: expected \"json\" or \"yaml\"", outputFormatParam, selectedOutputFormat), http.StatusBadRequest)
		return
	}
	if selectedFileType != "oci" && selectedFileType != "tar" {
		writeJSONError(rw, fmt.Sprintf("invalid %s %q: expected \"oci\" or \"tar\"", fileTypeParam, selectedFileType), http.StatusBadRequest)
		return
	}
	hasComponents, err := parseOptionalBoolQueryParam(r, "components", true)
	if err != nil {
		writeMeshkitError(rw, err, http.StatusBadRequest)
		return
	}

	hasRelationships, err := parseOptionalBoolQueryParam(r, "relationships", true)
	if err != nil {
		writeMeshkitError(rw, err, http.StatusBadRequest)
		return
	}

	// id and name are two ways to select the same model; combining them
	// filters on both and would also leave the ambiguity message without a
	// coherent name context. The CLI enforces the same contract, so reject it
	// here for direct API callers too.
	if modelId != "" && name != "" {
		writeJSONError(rw, "only one of model id or model name may be specified", http.StatusBadRequest)
		return
	}
	if modelId == "" && name == "" {
		writeJSONError(rw, "either model id or model name is required", http.StatusBadRequest)
		return
	}

	// 1. Get the model data. An exact name match wins over partial ones: a
	// greedy filter for "kubernetes" also matches
	// "aerospike-kubernetes-operator", and taking the first row exported
	// whichever model the registry happened to order first.
	modelFilter := &regv1beta1.ModelFilter{
		Id:            modelId,
		Name:          name,
		Components:    hasComponents,
		Relationships: hasRelationships,
		Version:       version,
	}
	e, _, _, err := h.registryManager.GetEntities(modelFilter)
	if err != nil {
		h.log.Error(ErrGetMeshModels(err))
		writeMeshkitError(rw, ErrGetMeshModels(err), http.StatusInternalServerError)
		return
	}
	if len(e) == 0 && modelId == "" {
		// No exact name match: fall back to a partial match only when no model
		// carries the exact name at all. A missing requested version must not
		// select a different model whose name partially matches the request.
		exactNameExists := false
		if version != "" {
			exactNameMatches, _, _, err := h.registryManager.GetEntities(&regv1beta1.ModelFilter{Name: name})
			if err != nil {
				h.log.Error(ErrGetMeshModels(err))
				writeMeshkitError(rw, ErrGetMeshModels(err), http.StatusInternalServerError)
				return
			}
			exactNameExists = len(exactNameMatches) > 0
		}
		if !exactNameExists {
			modelFilter.Greedy = true
			e, _, _, err = h.registryManager.GetEntities(modelFilter)
			if err != nil {
				h.log.Error(ErrGetMeshModels(err))
				writeMeshkitError(rw, ErrGetMeshModels(err), http.StatusInternalServerError)
				return
			}
		}
	}

	// No entities found for the given filter
	// This can happen if the model is not found or if the model is not registered
	// or if the model is not in the registry
	// In this case, we return a 404 error
	models := uniqueExportModels(e)
	if len(models) == 0 {
		message := "model with "
		if modelId != "" {
			message += fmt.Sprintf("id %s ", modelId)
		}
		if name != "" {
			message += fmt.Sprintf("name %s ", name)
		}
		if version != "" {
			message += fmt.Sprintf("version %s ", version)
		}
		message += "has not been found"
		writeJSONError(rw, message, http.StatusNotFound)
		return
	}

	// More than one match is ambiguous: exporting the first one would be a
	// guess. List the candidates so the caller can pick an exact name, a
	// version or a model ID.
	if len(models) > 1 {
		writeJSONError(rw, ambiguousExportModelMessage(name, models), http.StatusConflict)
		return
	}

	model := models[0]
	var ok bool
	//This path is used to so that the function can be aware of where the svg file is
	//This is for relative path as we are inside meshery/server/cmd/main.go
	//File is stored in Ui folder so we need to move 2 directories back
	//We do this because we use this in mesheryctl as well
	err = model.ReplaceSVGData("../../")
	if err != nil {
		h.log.Error(err)
	}
	// The model name is interpolated into filesystem paths below. Reject anything
	// that is not a single path component so a hostile name cannot escape the
	// per-request temp directory (CWE-22).
	if model.Name == "." || model.Name == ".." || filepath.Base(model.Name) != model.Name {
		err := fmt.Errorf("invalid model name %q: must be a single path component", model.Name)
		writeMeshkitError(rw, ErrExportModel(err, "model name validation"), http.StatusBadRequest)
		return
	}
	// The model versions are interpolated into the same paths. Apply the same
	// single-component check to both, so a hostile version cannot escape the
	// per-request temp directory either (CWE-22).
	if !isSafePathComponent(model.Model.Version) {
		err := fmt.Errorf("invalid model version %q: must be a single path component", model.Model.Version)
		writeMeshkitError(rw, ErrExportModel(err, "model version validation"), http.StatusBadRequest)
		return
	}
	if !isSafePathComponent(model.Version) {
		err := fmt.Errorf("invalid model version %q: must be a single path component", model.Version)
		writeMeshkitError(rw, ErrExportModel(err, "model version validation"), http.StatusBadRequest)
		return
	}
	// 2. Convert it to oci
	// Fixed pattern: the model name is already preserved in modelDir inside the
	// temp root, and embedding it here risks exceeding filesystem name limits.
	tempDir, err := os.MkdirTemp("", "meshery-model-export-*")
	if err != nil {
		err = meshkitutils.ErrCreateDir(err, "Error creating temp directory")
		h.log.Error(err)
		writeMeshkitError(rw, ErrExportModel(err, "temp directory creation"), http.StatusInternalServerError)
		return
	}
	defer func() {
		if err := os.RemoveAll(tempDir); err != nil {
			h.log.Error(ErrExportModel(err, "temp directory cleanup"))
		}
	}()

	modelDir := filepath.Join(tempDir, model.Name)
	versionDir := filepath.Join(modelDir, model.Model.Version, model.Version)

	// Defense in depth: even if a version slips past the checks above, the
	// working directory must stay inside the per-request temp directory.
	if versionDir != modelDir && !strings.HasPrefix(versionDir, modelDir+string(filepath.Separator)) {
		err := fmt.Errorf("invalid model version: resolved path %q escapes the export directory", versionDir)
		writeMeshkitError(rw, ErrExportModel(err, "model version validation"), http.StatusBadRequest)
		return
	}

	// Create necessary directories: {modelName}/v1.0.0/1.0.0/{components, relationships}
	dirs := []string{
		versionDir,
		filepath.Join(versionDir, "components"),
		filepath.Join(versionDir, "relationships"),
	}

	for _, dir := range dirs {
		err = os.MkdirAll(dir, 0700)
		if err != nil {
			err = meshkitutils.ErrCreateDir(err, "Error creating temp directory")
			h.log.Error(err)
			writeMeshkitError(rw, ErrExportModel(err, "temp directory creation"), http.StatusInternalServerError)
			return
		}
	}

	components := []component.ComponentDefinition{}
	// Components can be nil if hasComponents is false
	if model.Components != nil {
		components, ok = model.Components.([]component.ComponentDefinition)
		if !ok {
			err = ErrExportModelEntityType("components", model.Components)
			h.log.Error(err)
			writeMeshkitError(rw, err, http.StatusInternalServerError)
			return
		}
	}

	relationships := []relationship.RelationshipDefinition{}
	// Relationships can be nil if hasRelationships is false
	if model.Relationships != nil {
		relationships, ok = model.Relationships.([]relationship.RelationshipDefinition)
		if !ok {
			err = ErrExportModelEntityType("relationships", model.Relationships)
			h.log.Error(err)
			writeMeshkitError(rw, err, http.StatusInternalServerError)
			return
		}
	}

	model.Relationships = nil
	model.Components = nil
	// Write model.json to {modelname}/v1.0.0/1.0.0/model.json
	err = model.WriteModelDefinition(filepath.Join(versionDir, fmt.Sprintf("model.%s", selectedOutputFormat)), selectedOutputFormat)
	if err != nil {
		h.log.Error(err)
		writeMeshkitError(rw, ErrExportModel(err, "model definition write"), http.StatusInternalServerError)
		return
	}
	componentsDir := filepath.Join(versionDir, "components")
	relationshipsDir := filepath.Join(versionDir, "relationships")

	for _, comp := range components {
		_ = comp.ReplaceSVGData("../../")
		comp.Model = patternutils.ModelV1beta1ToV1beta2(model)
		_, err := comp.WriteComponentDefinition(componentsDir, selectedOutputFormat)
		if err != nil {
			exportErr := ErrExportModel(err, "component definition write")
			h.log.Error(exportErr)
			writeMeshkitError(rw, exportErr, http.StatusInternalServerError)
			return
		}

	}
	for _, rel := range relationships {
		rel.Model = model.ToReference()
		err := rel.WriteRelationshipDefinition(relationshipsDir, selectedOutputFormat)
		if err != nil {
			exportErr := ErrExportModel(err, "relationship definition write")
			h.log.Error(exportErr)
			writeMeshkitError(rw, exportErr, http.StatusInternalServerError)
			return
		}

	}

	// Write components into {modelname}/v1.0.0/1.0.0/components

	// At this point, the data has been written to the directories:
	// {modelname}/v1.0.0/1.0.0/model.json
	// {modelname}/v1.0.0/1.0.0/components/*.json
	// {modelname}/v1.0.0/1.0.0/relationships/*.json

	// Build OCI image for the model from the modelDir
	var byt []byte
	if selectedFileType == "oci" {
		img, err := meshkitOci.BuildImage(modelDir)
		if err != nil {
			h.log.Error(err)
			writeMeshkitError(rw, ErrExportModel(err, "OCI image build"), http.StatusInternalServerError)
			return
		}

		// Save OCI artifact into a tar file
		tarfileName := filepath.Join(modelDir, "model.tar")
		err = meshkitOci.SaveOCIArtifact(img, tarfileName, ociRepositoryName(model.Name))
		if err != nil {
			h.log.Error(err)
			writeMeshkitError(rw, ErrExportModel(err, "OCI artifact save"), http.StatusInternalServerError)
			return
		}

		// 3. Send response
		byt, err = readExportFile(tarfileName)
		if err != nil {
			h.log.Error(err)
			writeMeshkitError(rw, ErrExportModel(err, "OCI artifact read"), http.StatusInternalServerError)
			return
		}
		rw.Header().Add("Content-Type", "application/x-tar")
		rw.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s.tar\"", model.Name))
	} else {
		var tarData bytes.Buffer
		err := meshkitutils.Compress(modelDir, &tarData)
		if err != nil {
			h.log.Error(err)
			writeMeshkitError(rw, ErrExportModel(err, "tar.gz compress"), http.StatusInternalServerError)
			return
		}
		byt = tarData.Bytes()
		rw.Header().Add("Content-Type", "application/gzip")
		rw.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s.tar.gz\"", model.Name))
	}

	// 3. Send response
	rw.Header().Set("Content-Length", fmt.Sprintf("%d", len(byt)))
	_, err = rw.Write(byt)
	if err != nil {
		if isClientDisconnect(err) {
			h.log.Debug(ErrEncodeResponse(err))
		} else {
			h.log.Error(ErrEncodeResponse(err))
		}
	}
}

func RegisterEntity(content []byte, entityType entity.EntityType, h *Handler) error {
	switch entityType {
	case entity.ComponentDefinition:
		var c component.ComponentDefinition
		err := json.Unmarshal(content, &c)
		if err != nil {
			return meshkitutils.ErrUnmarshal(err)
		}
		isRegistrantError, isModelError, err := h.registryManager.RegisterEntity(registry.RegistrantHostToV1beta3(connection.Connection{
			Kind: c.Model.Registrant.Kind,
		}), &c)
		helpers.HandleError(connection.Connection{
			Kind: c.Model.Registrant.Kind,
		}, &c, err, isModelError, isRegistrantError)
		return nil
	case entity.RelationshipDefinition:
		var r relationship.RelationshipDefinition
		err := json.Unmarshal(content, &r)
		if err != nil {
			return meshkitutils.ErrUnmarshal(err)
		}
		isRegistrantError, isModelError, err := h.registryManager.RegisterEntity(registry.RegistrantHostToV1beta3(connection.Connection{
			Kind: r.Model.Registrant.Kind,
		}), &r)
		helpers.HandleError(connection.Connection{
			Kind: r.Model.Registrant.Kind,
		}, &r, err, isModelError, isRegistrantError)
		return nil
	}
	return meshkitutils.ErrInvalidSchemaVersion
}

// DeleteModel deletes a model and its associated components, relationships, policies,
// and registry entries by UUID. Its connection definitions are deleted with the last copy of
// the model (same name, model version and registrant kind). Returns HTTP 404 if no matching
// model exists.
//
// swagger:route DELETE /api/meshmodels/models/{id} DeleteModel
// responses:
//
//	204:
//	400:
//	404:
//	500:
func (h *Handler) DeleteModel(rw http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	modelID := mux.Vars(r)["id"]
	modelUUID, err := uuid.FromString(modelID)
	if err != nil {
		h.log.Error(models.ErrInvalidUUID(err))
		writeMeshkitError(rw, models.ErrInvalidUUID(err), http.StatusBadRequest)
		return
	}

	err = h.dbHandler.Transaction(func(tx *gorm.DB) error {
		var modelDef _model.ModelDefinition
		if err := tx.Preload("Registrant").First(&modelDef, "id = ?", modelUUID).Error; err != nil {
			return err
		}

		// Delete registry entries for components belonging to this model
		if err := tx.Where("entity IN (?) AND type = ?",
			tx.Model(&component.ComponentDefinition{}).Select("id").Where("model_id = ?", modelUUID),
			entity.ComponentDefinition,
		).Delete(&registry.Registry{}).Error; err != nil {
			return err
		}

		// Delete registry entries for relationships belonging to this model
		if err := tx.Where("entity IN (?) AND type = ?",
			tx.Model(&relationship.RelationshipDefinition{}).Select("id").Where("model_id = ?", modelUUID),
			entity.RelationshipDefinition,
		).Delete(&registry.Registry{}).Error; err != nil {
			return err
		}

		// Delete registry entries for policies belonging to this model
		if err := tx.Where("entity IN (?) AND type = ?",
			tx.Model(&_models.PolicyDefinition{}).Select("id").Where("modelID = ?", modelUUID),
			entity.PolicyDefinition,
		).Delete(&registry.Registry{}).Error; err != nil {
			return err
		}

		// Several hosts can register the same model, and its connection definitions
		// belong to all of those copies, so they go only with the last one.
		var sameName []_model.ModelDefinition
		if err := tx.Preload("Registrant").Where("name = ? AND id <> ?", modelDef.Name, modelUUID).Find(&sameName).Error; err != nil {
			return err
		}
		hasOtherCopy := slices.ContainsFunc(sameName, func(m _model.ModelDefinition) bool {
			return m.Model.Version == modelDef.Model.Version && m.Registrant.Kind == modelDef.Registrant.Kind
		})
		if !hasOtherCopy {
			// A connection definition has no model_id, only a reference to its model.
			// Match the name, model version and registrant kind, the values a model's
			// identity is built from (core.ModelIdentityID in meshery/schemas).
			connectionDefinitions := func() *gorm.DB {
				return tx.Model(&connectionv1beta3.ConnectionDefinition{}).Where(
					"model_reference->>'name' = ? AND model_reference->'model'->>'version' = ? AND model_reference->'registrant'->>'kind' = ?",
					modelDef.Name, modelDef.Model.Version, modelDef.Registrant.Kind)
			}

			// Delete the connection definitions, registry entries first
			if err := tx.Where("entity IN (?) AND type = ?",
				connectionDefinitions().Select("id"),
				entity.ConnectionDefinition,
			).Delete(&registry.Registry{}).Error; err != nil {
				return err
			}
			if err := connectionDefinitions().Delete(&connectionv1beta3.ConnectionDefinition{}).Error; err != nil {
				return err
			}
		}

		// Delete the model's own registry entry
		if err := tx.Where("entity = ? AND type = ?", modelUUID, entity.Model).Delete(&registry.Registry{}).Error; err != nil {
			return err
		}

		// Delete components, relationships, and policies
		if err := tx.Where("model_id = ?", modelUUID).Delete(&component.ComponentDefinition{}).Error; err != nil {
			return err
		}
		if err := tx.Where("model_id = ?", modelUUID).Delete(&relationship.RelationshipDefinition{}).Error; err != nil {
			return err
		}
		if err := tx.Where("modelID = ?", modelUUID).Delete(&_models.PolicyDefinition{}).Error; err != nil {
			return err
		}

		// Delete the model itself
		res := tx.Where("id = ?", modelUUID).Delete(&_model.ModelDefinition{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return nil
	})

	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			writeJSONError(rw, fmt.Sprintf("model with id %s not found", modelID), http.StatusNotFound)
			return
		}
		mesheryErr := models.ErrDBDelete(err, "")
		h.log.Error(mesheryErr)
		writeMeshkitError(rw, mesheryErr, http.StatusInternalServerError)
		return
	}

	rw.WriteHeader(http.StatusNoContent)
}
