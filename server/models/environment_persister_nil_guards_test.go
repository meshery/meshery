package models

import (
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/database"
	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta3/environment"
	"gorm.io/gorm"
)

// TestEnvironmentPersister_NilGuards verifies that EnvironmentPersister CRUD methods
// return typed MeshKit errors instead of panicking on nil receivers, nil DBs, or nil inputs.
func TestEnvironmentPersister_NilGuards(t *testing.T) {
	validID := core.Uuid(uuid.Must(uuid.NewV4()))
	nonNilPersister := &EnvironmentPersister{DB: &database.Handler{DB: &gorm.DB{}}}

	tests := []struct {
		name     string
		call     func() error
		wantCode string
	}{
		{
			name: "SaveEnvironment nil persister",
			call: func() error {
				var ep *EnvironmentPersister
				_, err := ep.SaveEnvironment(&environment.Environment{})
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "SaveEnvironment nil DB",
			call: func() error {
				_, err := (&EnvironmentPersister{}).SaveEnvironment(&environment.Environment{})
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "SaveEnvironment nil environment",
			call: func() error {
				_, err := nonNilPersister.SaveEnvironment(nil)
				return err
			},
			wantCode: ErrInvalidEnvironmentCode,
		},
		{
			name: "DeleteEnvironment nil persister",
			call: func() error {
				var ep *EnvironmentPersister
				_, err := ep.DeleteEnvironment(&environment.Environment{})
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "DeleteEnvironment nil environment",
			call: func() error {
				_, err := nonNilPersister.DeleteEnvironment(nil)
				return err
			},
			wantCode: ErrInvalidEnvironmentCode,
		},
		{
			name: "UpdateEnvironmentByID nil persister",
			call: func() error {
				var ep *EnvironmentPersister
				_, err := ep.UpdateEnvironmentByID(&environment.Environment{})
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "UpdateEnvironmentByID nil environment",
			call: func() error {
				_, err := nonNilPersister.UpdateEnvironmentByID(nil)
				return err
			},
			wantCode: ErrInvalidEnvironmentCode,
		},
		{
			name: "UpdateEnvironment nil persister",
			call: func() error {
				var ep *EnvironmentPersister
				_, err := ep.UpdateEnvironment(validID, &environment.EnvironmentPayload{})
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "UpdateEnvironment nil payload",
			call: func() error {
				_, err := nonNilPersister.UpdateEnvironment(validID, nil)
				return err
			},
			wantCode: ErrInvalidEnvironmentCode,
		},
		{
			name: "ErrInvalidEnvironment nil err",
			call: func() error {
				return ErrInvalidEnvironment(nil)
			},
			wantCode: ErrInvalidEnvironmentCode,
		},
		{
			name: "GetEnvironments nil DB",
			call: func() error {
				_, err := (&EnvironmentPersister{}).GetEnvironments("", "", "", "", "", "", "")
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "GetEnvironment nil persister",
			call: func() error {
				var ep *EnvironmentPersister
				_, err := ep.GetEnvironment(validID)
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "GetEnvironmentByID nil DB",
			call: func() error {
				_, err := (&EnvironmentPersister{}).GetEnvironmentByID(validID)
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "DeleteEnvironmentByID nil persister",
			call: func() error {
				var ep *EnvironmentPersister
				_, err := ep.DeleteEnvironmentByID(validID)
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "AddConnectionToEnvironment nil DB",
			call: func() error {
				_, err := (&EnvironmentPersister{}).AddConnectionToEnvironment(validID, validID)
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "GetEnvironmentConnections nil DB",
			call: func() error {
				_, err := (&EnvironmentPersister{}).GetEnvironmentConnections(validID, "", "", "", "", "")
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "DeleteConnectionFromEnvironment nil DB",
			call: func() error {
				_, err := (&EnvironmentPersister{}).DeleteConnectionFromEnvironment(validID, validID)
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.call()
			if err == nil {
				t.Fatalf("expected error with code %q, got nil", tc.wantCode)
			}
			if got := mkerrors.GetCode(err); got != tc.wantCode {
				t.Fatalf("error code = %q, want %q (err: %v)", got, tc.wantCode, err)
			}
		})
	}
}
