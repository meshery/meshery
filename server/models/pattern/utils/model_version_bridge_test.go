package utils

import (
	"testing"

	"github.com/gofrs/uuid"
	connectionv1beta1 "github.com/meshery/schemas/models/v1beta1/connection"
	environmentv1beta1 "github.com/meshery/schemas/models/v1beta1/environment"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
)

// The v1beta2 component embeds a v1beta2 model whose registrant is a v1beta3
// connection, while a v1beta1 component embeds the v1beta1 shapes. The bridge
// must carry the registrant identity and the model's own fields both ways.
func TestModelBridge_RoundTripKeepsRegistrantAndModelFields(t *testing.T) {
	registrantID := uuid.Must(uuid.NewV4())
	owner := uuid.Must(uuid.NewV4())
	org := uuid.Must(uuid.NewV4())
	src := &modelv1beta1.ModelDefinition{
		ID:          uuid.Must(uuid.NewV4()),
		Name:        "kubernetes",
		DisplayName: "Kubernetes",
		Version:     "v1.30.0",
		Model:       modelv1beta1.Model{Version: "v1.30.0"},
		Metadata:    &modelv1beta1.ModelDefinition_Metadata{},
		Registrant: connectionv1beta1.Connection{
			ID:             registrantID,
			Name:           "meshery",
			Kind:           "meshery",
			Type:           "platform",
			SubType:        "management",
			UserID:         &owner,
			OrganizationID: &org,
		},
	}

	got := ModelV1beta1ToV1beta2(src)
	if got.Name != "kubernetes" || got.Model.Version != "v1.30.0" || got.Metadata == nil {
		t.Fatalf("model fields not carried: %+v", got)
	}
	if got.Registrant.ID != registrantID || got.Registrant.ConnectionType != "platform" ||
		got.Registrant.Owner == nil || *got.Registrant.Owner != owner || got.Registrant.OrganizationID != org {
		t.Fatalf("registrant not carried to v1beta3 connection: %+v", got.Registrant)
	}

	back := ModelV1beta2ToV1beta1(got)
	if back.Registrant.Type != "platform" || back.Registrant.UserID == nil || *back.Registrant.UserID != owner ||
		back.Registrant.OrganizationID == nil || *back.Registrant.OrganizationID != org {
		t.Fatalf("registrant lost on the way back: %+v", back.Registrant)
	}
}

func TestModelBridge_NilStaysNil(t *testing.T) {
	if ModelV1beta1ToV1beta2(nil) != nil || ModelV1beta2ToV1beta1(nil) != nil {
		t.Fatal("nil model must convert to nil")
	}
}

// A registrant with no organization is nil on v1beta1 and the zero UUID on
// v1beta3; the round trip must not turn the nil into a pointer to zero.
func TestModelBridge_RegistrantWithoutOrganizationStaysNil(t *testing.T) {
	src := &modelv1beta1.ModelDefinition{Name: "kubernetes"}

	got := ModelV1beta2ToV1beta1(ModelV1beta1ToV1beta2(src))
	if got.Registrant.OrganizationID != nil {
		t.Fatalf("OrganizationID = %v, want nil", *got.Registrant.OrganizationID)
	}
}

// A registrant's associated environments must survive the model bridge in
// both directions rather than being dropped with the v1beta1 connection.
func TestModelBridge_RegistrantEnvironmentsRoundTrip(t *testing.T) {
	envID := uuid.Must(uuid.NewV4())
	src := &modelv1beta1.ModelDefinition{
		Name: "kubernetes",
		Registrant: connectionv1beta1.Connection{
			Environments: []*environmentv1beta1.Environment{{ID: envID, Name: "production", Description: "prod"}},
		},
	}

	got := ModelV1beta1ToV1beta2(src)
	if len(got.Registrant.Environments) != 1 || got.Registrant.Environments[0].ID != envID ||
		got.Registrant.Environments[0].Name != "production" {
		t.Fatalf("environments not carried to v1beta3: %+v", got.Registrant.Environments)
	}

	back := ModelV1beta2ToV1beta1(got)
	if len(back.Registrant.Environments) != 1 || back.Registrant.Environments[0].ID != envID ||
		back.Registrant.Environments[0].Description != "prod" {
		t.Fatalf("environments lost on the way back: %+v", back.Registrant.Environments)
	}
}
