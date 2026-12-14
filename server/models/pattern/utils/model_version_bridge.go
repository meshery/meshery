package utils

import (
	"github.com/gofrs/uuid"
	connectionv1beta1 "github.com/meshery/schemas/models/v1beta1/connection"
	environmentv1beta1 "github.com/meshery/schemas/models/v1beta1/environment"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	modelv1beta2 "github.com/meshery/schemas/models/v1beta2/model"
	connectionv1beta3 "github.com/meshery/schemas/models/v1beta3/connection"
	environmentv1beta3 "github.com/meshery/schemas/models/v1beta3/environment"
)

// ModelV1beta1ToV1beta2 copies a v1beta1 model definition into the v1beta2
// shape that v1beta2/component embeds. Unlike the component bridge it is a
// copy, not an alias: the registrant is a different connection version, so
// the two models cannot share memory. Fields the older connection lacks
// (description, url, schemas, transition map) stay zero.
func ModelV1beta1ToV1beta2(src *modelv1beta1.ModelDefinition) *modelv1beta2.ModelDefinition {
	if src == nil {
		return nil
	}
	dst := &modelv1beta2.ModelDefinition{
		ID:            src.ID,
		SchemaVersion: src.SchemaVersion,
		Version:       src.Version,
		Name:          src.Name,
		DisplayName:   src.DisplayName,
		Description:   src.Description,
		Status:        modelv1beta2.ModelDefinitionStatus(src.Status),
		CategoryId:    src.CategoryId,
		Registrant: connectionv1beta3.Connection{
			ID:             src.Registrant.ID,
			Name:           src.Registrant.Name,
			CredentialID:   src.Registrant.CredentialID,
			ConnectionType: src.Registrant.Type,
			SubType:        src.Registrant.SubType,
			Kind:           src.Registrant.Kind,
			Metadata:       src.Registrant.Metadata,
			Status:         connectionv1beta3.ConnectionStatus(src.Registrant.Status),
			Owner:          src.Registrant.UserID,
			CreatedAt:      src.Registrant.CreatedAt,
			UpdatedAt:      src.Registrant.UpdatedAt,
			DeletedAt:      src.Registrant.DeletedAt,
			SchemaVersion:  src.Registrant.SchemaVersion,
		},
		RegistrantId:       src.RegistrantId,
		Category:           src.Category,
		SubCategory:        src.SubCategory,
		Model:              modelv1beta2.Model(src.Model),
		ComponentsCount:    src.ComponentsCount,
		RelationshipsCount: src.RelationshipsCount,
		CreatedAt:          src.CreatedAt,
		UpdatedAt:          src.UpdatedAt,
		Components:         src.Components,
		Relationships:      src.Relationships,
	}
	if src.Registrant.OrganizationID != nil {
		dst.Registrant.OrganizationID = *src.Registrant.OrganizationID
	}
	for _, env := range src.Registrant.Environments {
		if env == nil {
			dst.Registrant.Environments = append(dst.Registrant.Environments, nil)
			continue
		}
		e := environmentv1beta3.Environment{
			ID: env.ID, SchemaVersion: env.SchemaVersion, Name: env.Name, Description: env.Description,
			OrganizationID: env.OrganizationID, Owner: env.Owner, CreatedAt: env.CreatedAt,
			Metadata: env.Metadata, UpdatedAt: env.UpdatedAt, DeletedAt: env.DeletedAt,
		}
		dst.Registrant.Environments = append(dst.Registrant.Environments, &e)
	}
	if src.Metadata != nil {
		md := modelv1beta2.ModelDefinition_Metadata(*src.Metadata)
		dst.Metadata = &md
	}
	return dst
}

// ModelV1beta2ToV1beta1 is the inverse of ModelV1beta1ToV1beta2; it drops the
// v1beta3 connection fields the v1beta1 connection has no place for.
func ModelV1beta2ToV1beta1(src *modelv1beta2.ModelDefinition) *modelv1beta1.ModelDefinition {
	if src == nil {
		return nil
	}
	dst := &modelv1beta1.ModelDefinition{
		ID:            src.ID,
		SchemaVersion: src.SchemaVersion,
		Version:       src.Version,
		Name:          src.Name,
		DisplayName:   src.DisplayName,
		Description:   src.Description,
		Status:        modelv1beta1.ModelDefinitionStatus(src.Status),
		CategoryId:    src.CategoryId,
		Registrant: connectionv1beta1.Connection{
			ID:            src.Registrant.ID,
			Name:          src.Registrant.Name,
			CredentialID:  src.Registrant.CredentialID,
			Type:          src.Registrant.ConnectionType,
			SubType:       src.Registrant.SubType,
			Kind:          src.Registrant.Kind,
			Metadata:      src.Registrant.Metadata,
			Status:        connectionv1beta1.ConnectionStatus(src.Registrant.Status),
			UserID:        src.Registrant.Owner,
			CreatedAt:     src.Registrant.CreatedAt,
			UpdatedAt:     src.Registrant.UpdatedAt,
			DeletedAt:     src.Registrant.DeletedAt,
			SchemaVersion: src.Registrant.SchemaVersion,
		},
		RegistrantId:       src.RegistrantId,
		Category:           src.Category,
		SubCategory:        src.SubCategory,
		Model:              modelv1beta1.Model(src.Model),
		ComponentsCount:    src.ComponentsCount,
		RelationshipsCount: src.RelationshipsCount,
		CreatedAt:          src.CreatedAt,
		UpdatedAt:          src.UpdatedAt,
		Components:         src.Components,
		Relationships:      src.Relationships,
	}
	// The v1beta1 connection has a nil organization where v1beta3 holds the
	// zero UUID; keep that distinction so nil checks downstream still work.
	if org := src.Registrant.OrganizationID; org != uuid.Nil {
		dst.Registrant.OrganizationID = &org
	}
	for _, env := range src.Registrant.Environments {
		if env == nil {
			dst.Registrant.Environments = append(dst.Registrant.Environments, nil)
			continue
		}
		e := environmentv1beta1.Environment{
			ID: env.ID, SchemaVersion: env.SchemaVersion, Name: env.Name, Description: env.Description,
			OrganizationID: env.OrganizationID, Owner: env.Owner, CreatedAt: env.CreatedAt,
			Metadata: env.Metadata, UpdatedAt: env.UpdatedAt, DeletedAt: env.DeletedAt,
		}
		dst.Registrant.Environments = append(dst.Registrant.Environments, &e)
	}
	if src.Metadata != nil {
		md := modelv1beta1.ModelDefinition_Metadata(*src.Metadata)
		dst.Metadata = &md
	}
	return dst
}

// ModelReferenceV1beta2ToV1beta1 converts the reference a v1beta2 model
// yields into the v1beta1 reference that component and relationship
// definitions still carry.
func ModelReferenceV1beta2ToV1beta1(src modelv1beta2.ModelReference) modelv1beta1.ModelReference {
	return modelv1beta1.ModelReference{
		DisplayName: src.DisplayName,
		ID:          src.ID,
		Model:       modelv1beta1.Model(src.Model),
		Name:        src.Name,
		Registrant:  modelv1beta1.RegistrantReference(src.Registrant),
		Version:     src.Version,
	}
}
