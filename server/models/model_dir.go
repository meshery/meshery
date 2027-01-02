package models

import (
	"strings"

	"github.com/meshery/meshkit/models/registration"
	"github.com/meshery/schemas/models/v1alpha3/relationship"
)

// NormalizeRelationshipCase lowercases the fields that classify a relationship.
// The registry compares them exactly, so "Edge" and "edge" would otherwise be
// two kinds.
func NormalizeRelationshipCase(r *relationship.RelationshipDefinition) {
	r.Kind = relationship.RelationshipDefinitionKind(strings.ToLower(string(r.Kind)))
	r.RelationshipType = strings.ToLower(r.RelationshipType)
	r.SubType = strings.ToLower(r.SubType)
}

// ModelDir is a registration.Dir that normalizes the relationships it holds.
// RegistrationHelper.Register parses and stores a package in one call, so
// PkgUnit is the last point where a definition can change before it is stored.
type ModelDir struct {
	registration.Dir
}

// NewModelDir returns the model package at path, ready to be registered.
func NewModelDir(path string) ModelDir {
	return ModelDir{registration.NewDir(path)}
}

// PkgUnit implements registration.RegisterableEntity.
func (d ModelDir) PkgUnit(regErrStore registration.RegistrationErrorStore) (registration.PackagingUnit, error) {
	pkg, err := d.Dir.PkgUnit(regErrStore)
	for i := range pkg.Relationships {
		NormalizeRelationshipCase(&pkg.Relationships[i])
	}
	return pkg, err
}
