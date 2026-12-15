package resolver

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/meshery/meshery/server/handlers"
	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/database"
	meshkiterrors "github.com/meshery/meshkit/errors"
)

// resyncAuthProvider is a remote provider for the resyncCluster
// authorization tests. It records whether the resolver reached the database
// persister, so a denied reset or flush can be shown never to have touched
// the database. Unlike stubTestProvider it is a concrete provider, so
// GetProviderType answers instead of panicking on a nil embedded interface.
type resyncAuthProvider struct {
	*models.DefaultLocalProvider
	persisterCalled bool
}

func (p *resyncAuthProvider) GetProviderType() models.ProviderType {
	return models.RemoteProviderType
}

func (p *resyncAuthProvider) GetGenericPersister() *database.Handler {
	p.persisterCalled = true
	return nil
}

// resyncTestUser builds a user the way the remote provider returns one,
// from its wire shape, so the organization/role nesting under test is the
// one SessionInjectorMiddleware actually puts in the context.
func resyncTestUser(t *testing.T, wire string) *models.User {
	t.Helper()
	var user models.User
	if err := json.Unmarshal([]byte(wire), &user); err != nil {
		t.Fatalf("failed to build test user: %v", err)
	}
	return &user
}

func resyncCtxWithUser(user *models.User) context.Context {
	if user == nil {
		return context.Background()
	}
	return context.WithValue(context.Background(), models.UserCtxKey, user)
}

// TestResyncCluster_HardResetNonAdminIsForbidden is the regression test for
// any authenticated member being able to wipe the system database through
// GraphQL: resyncCluster with clearDB+hardReset dropped every table except
// events and re-seeded without ever looking at the caller, who is in the
// context. A non-admin must now be denied before the database is reached.
func TestResyncCluster_HardResetNonAdminIsForbidden(t *testing.T) {
	tests := []struct {
		name string
		user *models.User
	}{
		{
			name: "plain member",
			user: resyncTestUser(t, `{"roleNames":["user"],"organizations":{"organizationsWithRoles":[{"roleNames":["user"]}]}}`),
		},
		{
			name: "team admin is not an org or provider admin",
			user: resyncTestUser(t, `{"roleNames":["user"],"organizations":{"organizationsWithRoles":[{"roleNames":["team admin"]}]}}`),
		},
		{
			name: "workspace admin is not an org or provider admin",
			user: resyncTestUser(t, `{"roleNames":["workspace admin"],"organizations":{"organizationsWithRoles":[{"roleNames":["workspace admin"]}]}}`),
		},
		{
			name: "no roles measured",
			user: resyncTestUser(t, `{}`),
		},
		{
			name: "nil user",
			user: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := &Resolver{}
			provider := &resyncAuthProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
			actions := &model.ReSyncActions{ClearDb: "true", HardReset: "true", ReSync: "true"}

			status, err := r.resyncCluster(resyncCtxWithUser(tc.user), provider, actions, "")

			if err == nil {
				t.Fatalf("expected hard reset to be forbidden, got nil error")
			}
			if code := meshkiterrors.GetCode(err); code != handlers.ErrResetForbiddenCode {
				t.Fatalf("expected code %s, got %s", handlers.ErrResetForbiddenCode, code)
			}
			if status != model.StatusUnknown {
				t.Fatalf("expected StatusUnknown, got %v", status)
			}
			if provider.persisterCalled {
				t.Fatalf("a denied hard reset must not reach the database")
			}
		})
	}
}

// TestResyncCluster_FlushNonAdminIsForbidden covers the clearDB flush
// without a hard reset: deleting a cluster's recorded MeshSync resources
// requires Workspace, Org, or Provider Admin, so plain members, team
// admins, and a missing user are denied before any cluster lookup or
// database access.
func TestResyncCluster_FlushNonAdminIsForbidden(t *testing.T) {
	tests := []struct {
		name string
		user *models.User
	}{
		{
			name: "plain member",
			user: resyncTestUser(t, `{"roleNames":["user"],"organizations":{"organizationsWithRoles":[{"roleNames":["user"]}]}}`),
		},
		{
			name: "team admin is not a workspace, org, or provider admin",
			user: resyncTestUser(t, `{"roleNames":["team admin"],"organizations":{"organizationsWithRoles":[{"roleNames":["team admin"]}]}}`),
		},
		{
			name: "no roles measured",
			user: resyncTestUser(t, `{}`),
		},
		{
			name: "nil user",
			user: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := &Resolver{}
			provider := &resyncAuthProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
			actions := &model.ReSyncActions{ClearDb: "true"}

			status, err := r.resyncCluster(resyncCtxWithUser(tc.user), provider, actions, "ctx-1")

			if err == nil {
				t.Fatalf("expected flush to be forbidden, got nil error")
			}
			if code := meshkiterrors.GetCode(err); code != handlers.ErrFlushMeshSyncForbiddenCode {
				t.Fatalf("expected code %s, got %s", handlers.ErrFlushMeshSyncForbiddenCode, code)
			}
			if status != model.StatusUnknown {
				t.Fatalf("expected StatusUnknown, got %v", status)
			}
			if provider.persisterCalled {
				t.Fatalf("a denied flush must not reach the database")
			}
		})
	}
}

// TestResyncCluster_FlushAllowedRolesReachContextChecks shows callers with
// a flush role pass authorization and reach the existing cluster-context
// validation. The flush itself is never driven: with no matching cluster
// context the resolver stops at ErrEmptyCurrentK8sContext, before any
// deletion. The workspace-admin case also pins the split between the two
// gates: the same caller is denied a hard reset above.
func TestResyncCluster_FlushAllowedRolesReachContextChecks(t *testing.T) {
	tests := []struct {
		name string
		user *models.User
	}{
		{
			name: "workspace admin",
			user: resyncTestUser(t, `{"organizations":{"organizationsWithRoles":[{"roleNames":["workspace admin"]}]}}`),
		},
		{
			name: "org admin",
			user: resyncTestUser(t, `{"organizations":{"organizationsWithRoles":[{"roleNames":["organization admin"]}]}}`),
		},
		{
			name: "provider admin",
			user: resyncTestUser(t, `{"roleNames":["admin"]}`),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := &Resolver{}
			provider := &resyncAuthProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
			actions := &model.ReSyncActions{ClearDb: "true"}

			_, err := r.resyncCluster(resyncCtxWithUser(tc.user), provider, actions, "unmatched-id")

			if err == nil {
				t.Fatalf("expected ErrEmptyCurrentK8sContext, got nil error")
			}
			if code := meshkiterrors.GetCode(err); code != ErrEmptyCurrentK8sContextCode {
				t.Fatalf("expected authorized flush to reach context checks with code %s, got %s", ErrEmptyCurrentK8sContextCode, code)
			}
			if provider.persisterCalled {
				t.Fatalf("flush with no matching cluster must not reach the database")
			}
		})
	}
}

// TestResyncCluster_ReSyncOnlyIsNotGated pins the scope of the gates:
// ReSync alone only triggers discovery, so a plain member passes
// authorization and reaches the existing handler/context validation
// (which fails here because no handler is in the context).
func TestResyncCluster_ReSyncOnlyIsNotGated(t *testing.T) {
	r := &Resolver{}
	provider := &resyncAuthProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
	user := resyncTestUser(t, `{"roleNames":["user"]}`)
	actions := &model.ReSyncActions{ReSync: "true"}

	_, err := r.resyncCluster(resyncCtxWithUser(user), provider, actions, "ctx-1")

	if err == nil {
		t.Fatalf("expected resync validation error, got nil")
	}
	if code := meshkiterrors.GetCode(err); code != ErrResyncClusterCode {
		t.Fatalf("expected ReSync-only to reach resync validation with code %s, got %s", ErrResyncClusterCode, code)
	}
}

// TestResyncCluster_PanickingProviderFailsClosed covers odd providers: a
// stub embedding a nil models.Provider interface panics on
// GetProviderType, and authorization must deny rather than crash.
func TestResyncCluster_PanickingProviderFailsClosed(t *testing.T) {
	r := &Resolver{}
	admin := resyncTestUser(t, `{"roleNames":["admin"]}`)

	for _, actions := range []*model.ReSyncActions{
		{ClearDb: "true", HardReset: "true"},
		{ClearDb: "true"},
	} {
		status, err := r.resyncCluster(resyncCtxWithUser(admin), &stubTestProvider{}, actions, "")
		if err == nil {
			t.Fatalf("expected denial for panicking provider with actions %+v, got nil error", actions)
		}
		if status != model.StatusUnknown {
			t.Fatalf("expected StatusUnknown, got %v", status)
		}
	}
}
