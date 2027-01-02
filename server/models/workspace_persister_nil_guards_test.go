package models

import (
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/database"
	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
	workspace "github.com/meshery/schemas/models/v1beta3/workspace"
	"gorm.io/gorm"
)

// TestWorkspacePersister_NilGuards verifies that WorkspacePersister CRUD methods
// return typed MeshKit errors instead of panicking on nil receivers, nil DBs, or nil inputs.
func TestWorkspacePersister_NilGuards(t *testing.T) {
	validID := core.Uuid(uuid.Must(uuid.NewV4()))
	nonNilPersister := &WorkspacePersister{DB: &database.Handler{DB: &gorm.DB{}}}

	tests := []struct {
		name     string
		call     func() error
		wantCode string
	}{
		{
			name: "SaveWorkspace nil persister",
			call: func() error {
				var wp *WorkspacePersister
				_, err := wp.SaveWorkspace(&workspace.Workspace{})
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "SaveWorkspace nil DB",
			call: func() error {
				_, err := (&WorkspacePersister{}).SaveWorkspace(&workspace.Workspace{})
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "SaveWorkspace nil workspace",
			call: func() error {
				_, err := nonNilPersister.SaveWorkspace(nil)
				return err
			},
			wantCode: ErrInvalidWorkspaceCode,
		},
		{
			name: "DeleteWorkspace nil persister",
			call: func() error {
				var wp *WorkspacePersister
				_, err := wp.DeleteWorkspace(&workspace.Workspace{})
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "DeleteWorkspace nil workspace",
			call: func() error {
				_, err := nonNilPersister.DeleteWorkspace(nil)
				return err
			},
			wantCode: ErrInvalidWorkspaceCode,
		},
		{
			name: "UpdateWorkspaceByID nil persister",
			call: func() error {
				var wp *WorkspacePersister
				_, err := wp.UpdateWorkspaceByID(&workspace.Workspace{})
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "UpdateWorkspaceByID nil workspace",
			call: func() error {
				_, err := nonNilPersister.UpdateWorkspaceByID(nil)
				return err
			},
			wantCode: ErrInvalidWorkspaceCode,
		},
		{
			name: "UpdateWorkspace nil persister",
			call: func() error {
				var wp *WorkspacePersister
				_, err := wp.UpdateWorkspace(validID, &workspace.WorkspaceUpdatePayload{})
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "UpdateWorkspace nil payload",
			call: func() error {
				_, err := nonNilPersister.UpdateWorkspace(validID, nil)
				return err
			},
			wantCode: ErrInvalidWorkspaceCode,
		},
		{
			name: "ErrInvalidWorkspace nil err",
			call: func() error {
				return ErrInvalidWorkspace(nil)
			},
			wantCode: ErrInvalidWorkspaceCode,
		},
		{
			name: "GetWorkspaces nil DB",
			call: func() error {
				_, err := (&WorkspacePersister{}).GetWorkspaces("", "", "", "", "", "")
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "GetWorkspace nil persister",
			call: func() error {
				var wp *WorkspacePersister
				_, err := wp.GetWorkspace(validID)
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "GetWorkspaceByID nil DB",
			call: func() error {
				_, err := (&WorkspacePersister{}).GetWorkspaceByID(validID)
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "DeleteWorkspaceByID nil persister",
			call: func() error {
				var wp *WorkspacePersister
				_, err := wp.DeleteWorkspaceByID(validID)
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "AddEnvironmentToWorkspace nil DB",
			call: func() error {
				_, err := (&WorkspacePersister{}).AddEnvironmentToWorkspace(validID, validID)
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "GetWorkspaceEnvironments nil DB",
			call: func() error {
				_, err := (&WorkspacePersister{}).GetWorkspaceEnvironments(validID, "", "", "", "", "")
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "DeleteEnvironmentFromWorkspace nil DB",
			call: func() error {
				_, err := (&WorkspacePersister{}).DeleteEnvironmentFromWorkspace(validID, validID)
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "AddDesignToWorkspace nil DB",
			call: func() error {
				_, err := (&WorkspacePersister{}).AddDesignToWorkspace(validID, validID)
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "DeleteDesignFromWorkspace nil DB",
			call: func() error {
				_, err := (&WorkspacePersister{}).DeleteDesignFromWorkspace(validID, validID)
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "GetWorkspaceDesigns nil DB",
			call: func() error {
				_, err := (&WorkspacePersister{}).GetWorkspaceDesigns(validID, "", "", "", "", "", nil)
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "AddViewToWorkspace nil DB",
			call: func() error {
				_, err := (&WorkspacePersister{}).AddViewToWorkspace(validID, validID)
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "DeleteViewFromWorkspace nil DB",
			call: func() error {
				_, err := (&WorkspacePersister{}).DeleteViewFromWorkspace(validID, validID)
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "GetWorkspaceViews nil DB",
			call: func() error {
				_, err := (&WorkspacePersister{}).GetWorkspaceViews(validID, "", "", "", "", "")
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "AddTeamToWorkspace nil DB",
			call: func() error {
				_, err := (&WorkspacePersister{}).AddTeamToWorkspace(validID, validID)
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "DeleteTeamFromWorkspace nil DB",
			call: func() error {
				_, err := (&WorkspacePersister{}).DeleteTeamFromWorkspace(validID, validID)
				return err
			},
			wantCode: ErrDBConnectionCode,
		},
		{
			name: "GetWorkspaceTeams nil DB",
			call: func() error {
				_, err := (&WorkspacePersister{}).GetWorkspaceTeams(validID, "", "", "", "", "")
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
