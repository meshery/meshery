package models

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/database"
	mesheryerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta2/organization"
	"github.com/meshery/schemas/models/v1beta3/environment"
	"github.com/meshery/schemas/models/v1beta3/workspace"
	"golang.org/x/oauth2"
	"gorm.io/gorm"
)

// This file extends the parity harness in provider_parity_test.go to the other
// list methods, to paging, to the filter inputs, and to looking up an ID that
// does not exist. Every case makes one call through the Provider interface and
// runs it on both implementations.

// parityStore is a local provider and the database its persisters share.
type parityStore struct {
	*DefaultLocalProvider
	db *database.Handler
}

func newParityStore(t *testing.T) *parityStore {
	t.Helper()

	db := newMigratedDB(t)
	return &parityStore{db: db, DefaultLocalProvider: &DefaultLocalProvider{
		GenericPersister:                db,
		ConnectionPersister:             &ConnectionPersister{DB: db},
		EnvironmentPersister:            &EnvironmentPersister{DB: db},
		MesheryApplicationPersister:     &MesheryApplicationPersister{DB: db},
		MesheryFilterPersister:          &MesheryFilterPersister{DB: db},
		MesheryK8sContextPersister:      &MesheryK8sContextPersister{DB: db},
		MesheryPatternPersister:         &MesheryPatternPersister{DB: db},
		MesheryPatternResourcePersister: &PatternResourcePersister{DB: db},
		OrganizationPersister:           &OrganizationPersister{DB: db},
		PerformanceProfilesPersister:    &PerformanceProfilePersister{DB: db},
		WorkspacePersister:              &WorkspacePersister{DB: db},
	}}
}

// create stores record as is, so a case can set any column it filters on.
func (s *parityStore) create(t *testing.T, record any) {
	t.Helper()

	if err := s.db.Create(record).Error; err != nil {
		t.Fatalf("seed %T: %v", record, err)
	}
}

func (s *parityStore) connection(t *testing.T, conn connections.Connection) string {
	t.Helper()

	conn.ID = mustUUID(t)
	s.create(t, &conn)
	return conn.ID.String()
}

func (s *parityStore) k8sContext(t *testing.T, name string, status connections.ConnectionStatus) {
	t.Helper()

	connectionID := s.connection(t, connections.Connection{Name: name, Kind: "kubernetes", Status: status})
	s.create(t, &K8sContext{ID: name, Name: name, ConnectionID: connectionID})
}

func (s *parityStore) environment(t *testing.T, name string, orgID core.Uuid) string {
	t.Helper()

	env := environment.Environment{ID: mustUUID(t), Name: name, OrganizationID: orgID}
	s.create(t, &env)
	return env.ID.String()
}

func (s *parityStore) workspace(t *testing.T, name string, orgID core.Uuid) string {
	t.Helper()

	ws := workspace.Workspace{ID: mustUUID(t), Name: name, OrganizationID: orgID}
	s.create(t, &ws)
	return ws.ID.String()
}

func (s *parityStore) design(t *testing.T, name, visibility string, updatedAt time.Time) string {
	t.Helper()

	id := mustUUID(t)
	s.create(t, &MesheryPattern{ID: &id, Name: name, Visibility: visibility, UpdatedAt: &updatedAt})
	return id.String()
}

func (s *parityStore) filter(t *testing.T, name, visibility string) {
	t.Helper()

	s.create(t, &MesheryFilter{ID: uuidPtr(mustUUID(t)), Name: name, Visibility: visibility})
}

// assign makes a record a member of an environment or a workspace.
func assign(t *testing.T, add func(req *http.Request, ownerID, memberID string) ([]byte, error), ownerID, memberID string) {
	t.Helper()

	if _, err := add(nil, ownerID, memberID); err != nil {
		t.Fatalf("assign %s to %s: %v", memberID, ownerID, err)
	}
}

// each seeds one record per name for a method that lists every record.
func each(seed func(t *testing.T, s *parityStore, name string)) func(*testing.T, *parityStore, []string) string {
	return func(t *testing.T, s *parityStore, names []string) string {
		t.Helper()

		for _, name := range names {
			seed(t, s, name)
		}
		return ""
	}
}

// namesIn returns the names of the records a list method answered with, in
// order. page is the method's JSON, or the page struct it returned.
func namesIn(t *testing.T, key string, page any, err error) []string {
	t.Helper()

	if err != nil {
		t.Fatalf("list %s: %v", key, err)
	}
	raw, ok := page.([]byte)
	if !ok {
		if raw, err = json.Marshal(page); err != nil {
			t.Fatalf("marshal %s page: %v", key, err)
		}
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("unmarshal %s page: %v", key, err)
	}
	var records []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(body[key], &records); err != nil {
		t.Fatalf("unmarshal %s in %s: %v", key, raw, err)
	}
	names := make([]string, len(records))
	for i, r := range records {
		names[i] = r.Name
	}
	return names
}

// parityRequest is a request from a signed-in user. The remote provider reads
// the user's token from it.
func parityRequest(t *testing.T) *http.Request {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, "/api/x", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: encodeTestToken(t, oauth2.Token{AccessToken: "token"})})
	return req
}

// setParityInstanceID sets the server's instance ID, which the remote provider
// needs to list Kubernetes contexts.
func setParityInstanceID(t *testing.T) {
	t.Helper()

	instanceID := mustUUID(t)
	setViperKeyForRemoteAuthTest(t, "INSTANCE_ID", &instanceID)
}

// assertForwards makes a remote call and checks that every param in want
// reached the backend.
func assertForwards(t *testing.T, feature Feature, want url.Values, call func(p Provider, req *http.Request) (any, error)) {
	t.Helper()

	var query url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query()
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	remote := newTestRemoteProvider(t, server.URL)
	remote.Capabilities = Capabilities{{Feature: feature, Endpoint: "/parity"}}
	if _, err := call(remote, parityRequest(t)); err != nil {
		t.Fatalf("remote call: %v", err)
	}
	for key, values := range want {
		if got := query[key]; !slices.Equal(got, values) {
			t.Errorf("remote forwarded %s = %v, want %v (query %v)", key, got, values, query)
		}
	}
}

// listInputs are the inputs every list method takes.
type listInputs struct{ page, size, search, order string }

// num is a paging input for the methods that take it as a number.
func num(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// parityList is a list method that both providers implement.
type parityList struct {
	method  string
	feature Feature
	// table holds the listed records, and key is their field in the answer.
	table, key string
	// seed stores one record per name. For a method that lists the members of
	// an environment or a workspace, it returns that owner's ID.
	seed func(t *testing.T, s *parityStore, names []string) string
	list func(p Provider, req *http.Request, owner string, in listInputs) (any, error)
}

var (
	parityUserID = uuid.Must(uuid.NewV4())
	parityOrgID  = uuid.Must(uuid.NewV4())
	parityID     = uuid.Must(uuid.NewV4()).String()
)

// pagedOnly are the list methods provider_parity_test.go already runs the
// search and order cases on, so only paging is left to check for them.
var pagedOnly = []parityList{
	{
		"GetPerformanceProfiles", PersistPerformanceProfiles, "performance_profiles", "profiles",
		each(func(t *testing.T, s *parityStore, name string) {
			id := mustUUID(t)
			if err := s.PerformanceProfilesPersister.SavePerformanceProfile(id, &PerformanceProfile{ID: id, Name: name, Owner: parityUserID}); err != nil {
				t.Fatalf("seed profile: %v", err)
			}
		}),
		func(p Provider, _ *http.Request, _ string, in listInputs) (any, error) {
			return p.GetPerformanceProfiles("token", in.page, in.size, in.search, in.order)
		},
	},
	{
		"GetEnvironments", PersistEnvironments, "environments", "environments",
		each(func(t *testing.T, s *parityStore, name string) { s.environment(t, name, parityOrgID) }),
		func(p Provider, _ *http.Request, _ string, in listInputs) (any, error) {
			return p.GetEnvironments("token", in.page, in.size, in.search, in.order, "", "")
		},
	},
	{
		"GetMesheryPatterns", PersistMesheryPatterns, "meshery_patterns", "patterns",
		each(func(t *testing.T, s *parityStore, name string) { s.design(t, name, "", time.Now()) }),
		func(p Provider, _ *http.Request, _ string, in listInputs) (any, error) {
			return p.GetMesheryPatterns("token", in.page, in.size, in.search, in.order, "", nil, "", nil)
		},
	},
	{
		"GetMesheryFilters", PersistMesheryFilters, "meshery_filters", "filters",
		each(func(t *testing.T, s *parityStore, name string) { s.filter(t, name, "") }),
		func(p Provider, _ *http.Request, _ string, in listInputs) (any, error) {
			return p.GetMesheryFilters("token", in.page, in.size, in.search, in.order, nil)
		},
	},
	{
		"GetMesheryApplications", PersistMesheryApplications, "meshery_applications", "applications",
		each(func(t *testing.T, s *parityStore, name string) {
			s.create(t, &MesheryApplication{ID: uuidPtr(mustUUID(t)), Name: name})
		}),
		func(p Provider, _ *http.Request, _ string, in listInputs) (any, error) {
			return p.GetMesheryApplications("token", in.page, in.size, in.search, in.order, "")
		},
	},
}

// parityLists are the other list methods both providers implement.
var parityLists = []parityList{
	{
		"GetConnections", PersistConnection, "connections", "connections",
		each(func(t *testing.T, s *parityStore, name string) { s.connection(t, connections.Connection{Name: name}) }),
		func(p Provider, req *http.Request, _ string, in listInputs) (any, error) {
			return p.GetConnections(req, "", num(in.page), num(in.size), in.search, in.order, "", nil, nil, nil, "")
		},
	},
	{
		"GetK8sContexts", PersistConnection, "k8s_contexts", "contexts",
		each(func(t *testing.T, s *parityStore, name string) { s.k8sContext(t, name, connections.CONNECTED) }),
		func(p Provider, _ *http.Request, _ string, in listInputs) (any, error) {
			return p.GetK8sContexts("token", in.page, in.size, in.search, in.order, "", false)
		},
	},
	{
		"GetUserCredentials", PersistCredentials, "credentials", "credentials",
		each(func(t *testing.T, s *parityStore, name string) {
			if _, err := s.SaveUserCredential("", &Credential{Name: name, UserId: parityUserID}); err != nil {
				t.Fatalf("seed credential: %v", err)
			}
		}),
		func(p Provider, req *http.Request, _ string, in listInputs) (any, error) {
			return p.GetUserCredentials(req, parityUserID.String(), num(in.page), num(in.size), in.search, in.order)
		},
	},
	{
		"GetOrganizations", PersistOrganizations, "organizations", "organizations",
		each(func(t *testing.T, s *parityStore, name string) {
			s.create(t, &organization.Organization{ID: mustUUID(t), Name: name})
		}),
		func(p Provider, _ *http.Request, _ string, in listInputs) (any, error) {
			return p.GetOrganizations("token", in.page, in.size, in.search, in.order, "")
		},
	},
	{
		"GetWorkspaces", PersistWorkspaces, "workspaces", "workspaces",
		each(func(t *testing.T, s *parityStore, name string) { s.workspace(t, name, parityOrgID) }),
		func(p Provider, _ *http.Request, _ string, in listInputs) (any, error) {
			return p.GetWorkspaces("token", in.page, in.size, in.search, in.order, "", "")
		},
	},
	{
		"GetConnectionsOfEnvironment", PersistEnvironments, "connections", "connections",
		func(t *testing.T, s *parityStore, names []string) string {
			owner := s.environment(t, "owner", parityOrgID)
			for _, name := range names {
				assign(t, s.AddConnectionToEnvironment, owner, s.connection(t, connections.Connection{Name: name}))
			}
			return owner
		},
		func(p Provider, req *http.Request, owner string, in listInputs) (any, error) {
			return p.GetConnectionsOfEnvironment(req, owner, in.page, in.size, in.search, in.order, "")
		},
	},
	{
		"GetEnvironmentsOfWorkspace", PersistWorkspaces, "environments", "environments",
		func(t *testing.T, s *parityStore, names []string) string {
			owner := s.workspace(t, "owner", parityOrgID)
			for _, name := range names {
				assign(t, s.AddEnvironmentToWorkspace, owner, s.environment(t, name, parityOrgID))
			}
			return owner
		},
		func(p Provider, req *http.Request, owner string, in listInputs) (any, error) {
			return p.GetEnvironmentsOfWorkspace(req, owner, in.page, in.size, in.search, in.order, "")
		},
	},
	{
		"GetDesignsOfWorkspace", PersistWorkspaces, "meshery_patterns", "designs",
		func(t *testing.T, s *parityStore, names []string) string {
			owner := s.workspace(t, "owner", parityOrgID)
			for _, name := range names {
				assign(t, s.AddDesignToWorkspace, owner, s.design(t, name, "", time.Now()))
			}
			return owner
		},
		func(p Provider, req *http.Request, owner string, in listInputs) (any, error) {
			return p.GetDesignsOfWorkspace(req, owner, in.page, in.size, in.search, in.order, "", nil)
		},
	},
	{
		"GetMesheryPatternResources", PersistMesheryPatternResources, "pattern_resources", "resources",
		each(func(t *testing.T, s *parityStore, name string) {
			s.create(t, &PatternResource{ID: uuidPtr(mustUUID(t)), Name: name})
		}),
		func(p Provider, _ *http.Request, _ string, in listInputs) (any, error) {
			return p.GetMesheryPatternResources("token", in.page, in.size, in.search, in.order, "", "", "", "")
		},
	},
	{
		"GetCatalogMesheryPatterns", MesheryPatternsCatalog, "meshery_patterns", "patterns",
		each(func(t *testing.T, s *parityStore, name string) { s.design(t, name, Published, time.Now()) }),
		func(p Provider, _ *http.Request, _ string, in listInputs) (any, error) {
			return p.GetCatalogMesheryPatterns("token", in.page, in.size, in.search, in.order, "", nil, nil, nil, nil, nil, nil, nil)
		},
	},
	{
		"GetCatalogMesheryFilters", MesheryFiltersCatalog, "meshery_filters", "filters",
		each(func(t *testing.T, s *parityStore, name string) { s.filter(t, name, Published) }),
		func(p Provider, _ *http.Request, _ string, in listInputs) (any, error) {
			return p.GetCatalogMesheryFilters("token", in.page, in.size, in.search, in.order)
		},
	},
}

func TestProviderParity_SearchAndOrder(t *testing.T) {
	setParityInstanceID(t)
	for _, m := range parityLists {
		t.Run(m.method+"/local", func(t *testing.T) {
			runLocalParity(t, func(t *testing.T, tc listParityCase) []string {
				s := newParityStore(t)
				owner := m.seed(t, s, tc.seed)
				stampUpdatedAt(t, s.db, m.table, tc.seed)
				page, err := m.list(s.DefaultLocalProvider, nil, owner, listInputs{"0", "10", tc.search, tc.order})
				return namesIn(t, m.key, page, err)
			})
		})
		t.Run(m.method+"/remote", func(t *testing.T) {
			runRemoteParity(t, m.feature, func(remote *RemoteProvider, tc listParityCase) error {
				_, err := m.list(remote, parityRequest(t), parityID, listInputs{"0", "10", tc.search, tc.order})
				return err
			})
		})
	}
}

// TestProviderParity_Paging asks for the second page of two, which a provider
// that drops page or pagesize cannot answer.
func TestProviderParity_Paging(t *testing.T) {
	setParityInstanceID(t)
	in := listInputs{page: "1", size: "2", order: "name asc"}
	for _, m := range slices.Concat(pagedOnly, parityLists) {
		t.Run(m.method+"/local", func(t *testing.T) {
			s := newParityStore(t)
			owner := m.seed(t, s, []string{"alpha", "beta", "gamma"})
			page, err := m.list(s.DefaultLocalProvider, nil, owner, in)
			if got, want := namesIn(t, m.key, page, err), []string{"gamma"}; !slices.Equal(got, want) {
				t.Errorf("second page = %v, want %v", got, want)
			}
		})
		t.Run(m.method+"/remote", func(t *testing.T) {
			assertForwards(t, m.feature, url.Values{"page": {"1"}, "pagesize": {"2"}}, func(p Provider, req *http.Request) (any, error) {
				return m.list(p, req, parityID, in)
			})
		})
	}
}

// TestProviderParity_FilterInputs covers the inputs only some list methods
// take. The seed stores "match" and "other", and the input must select "match"
// on the local provider and reach the remote backend as wantQuery.
func TestProviderParity_FilterInputs(t *testing.T) {
	setParityInstanceID(t)

	const unassigned = `{"assigned":false}`
	var (
		before   = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
		cutoff   = "2021-01-01T00:00:00Z"
		after    = time.Date(2022, 1, 1, 0, 0, 0, 0, time.UTC)
		org      = parityOrgID.String()
		otherOrg = uuid.Must(uuid.NewV4())
	)

	type seedFunc func(t *testing.T, s *parityStore) (owner string)
	type listFunc func(p Provider, req *http.Request, owner string) (any, error)

	seedConnections := func(t *testing.T, s *parityStore) string {
		s.connection(t, connections.Connection{Name: "match", Kind: "grafana", ConnectionType: "telemetry", Status: connections.CONNECTED})
		s.connection(t, connections.Connection{Name: "other", Kind: "kubernetes", ConnectionType: "platform", Status: connections.DISCOVERED})
		return ""
	}
	listConnections := func(filter string, status, kind, connType []string, name string) listFunc {
		return func(p Provider, req *http.Request, _ string) (any, error) {
			return p.GetConnections(req, "", 0, 10, "", "", filter, status, kind, connType, name)
		}
	}
	seedResources := func(t *testing.T, s *parityStore) string {
		s.create(t, &PatternResource{ID: uuidPtr(mustUUID(t)), Name: "match", Namespace: "a", Type: "a", OAMType: "a"})
		s.create(t, &PatternResource{ID: uuidPtr(mustUUID(t)), Name: "other", Namespace: "b", Type: "b", OAMType: "b"})
		return ""
	}
	listResources := func(name, namespace, typ, oamType string) listFunc {
		return func(p Provider, _ *http.Request, _ string) (any, error) {
			return p.GetMesheryPatternResources("token", "0", "10", "", "", name, namespace, typ, oamType)
		}
	}
	seedEnvironments := func(t *testing.T, s *parityStore) string {
		s.environment(t, "match", parityOrgID)
		s.environment(t, "other", otherOrg)
		return ""
	}
	listEnvironments := func(filter, orgID string) listFunc {
		return func(p Provider, _ *http.Request, _ string) (any, error) {
			return p.GetEnvironments("token", "0", "10", "", "", filter, orgID)
		}
	}
	seedWorkspaces := func(t *testing.T, s *parityStore) string {
		s.workspace(t, "match", parityOrgID)
		s.workspace(t, "other", otherOrg)
		return ""
	}
	listWorkspaces := func(filter, orgID string) listFunc {
		return func(p Provider, _ *http.Request, _ string) (any, error) {
			return p.GetWorkspaces("token", "0", "10", "", "", filter, orgID)
		}
	}

	for _, tc := range []struct {
		name      string
		feature   Feature
		key       string
		seed      seedFunc
		list      listFunc
		wantQuery url.Values
	}{
		{"GetConnections filter", PersistConnection, "connections", seedConnections,
			listConnections("type telemetry", nil, nil, nil, ""), url.Values{"filter": {"type telemetry"}}},
		{"GetConnections status", PersistConnection, "connections", seedConnections,
			listConnections("", []string{"connected"}, nil, nil, ""), url.Values{"status": {"connected"}}},
		{"GetConnections kind", PersistConnection, "connections", seedConnections,
			listConnections("", nil, []string{"grafana"}, nil, ""), url.Values{"kind": {"grafana"}}},
		{"GetConnections connType", PersistConnection, "connections", seedConnections,
			listConnections("", nil, nil, []string{"telemetry"}, ""), url.Values{"type": {"telemetry"}}},
		{"GetConnections name", PersistConnection, "connections", seedConnections,
			listConnections("", nil, nil, nil, "match"), url.Values{"name": {"match"}}},
		{"GetMesheryPatternResources name", PersistMesheryPatternResources, "resources", seedResources,
			listResources("match", "", "", ""), url.Values{"name": {"match"}}},
		{"GetMesheryPatternResources namespace", PersistMesheryPatternResources, "resources", seedResources,
			listResources("", "a", "", ""), url.Values{"namespace": {"a"}}},
		{"GetMesheryPatternResources typ", PersistMesheryPatternResources, "resources", seedResources,
			listResources("", "", "a", ""), url.Values{"type": {"a"}}},
		{"GetMesheryPatternResources oamType", PersistMesheryPatternResources, "resources", seedResources,
			listResources("", "", "", "a"), url.Values{"oamType": {"a"}}},
		{"GetEnvironments filter", PersistEnvironments, "environments", seedEnvironments,
			listEnvironments("organization_id "+org, ""), url.Values{"filter": {"organization_id " + org}}},
		{"GetEnvironments orgID", PersistEnvironments, "environments", seedEnvironments,
			listEnvironments("", org), url.Values{"orgId": {org}}},
		{"GetWorkspaces filter", PersistWorkspaces, "workspaces", seedWorkspaces,
			listWorkspaces("organization_id "+org, ""), url.Values{"filter": {"organization_id " + org}}},
		{"GetWorkspaces orgID", PersistWorkspaces, "workspaces", seedWorkspaces,
			listWorkspaces("", org), url.Values{"orgId": {org}}},
		{"GetK8sContexts withStatus", PersistConnection, "contexts",
			func(t *testing.T, s *parityStore) string {
				s.k8sContext(t, "match", connections.CONNECTED)
				s.k8sContext(t, "other", connections.DISCOVERED)
				return ""
			},
			func(p Provider, _ *http.Request, _ string) (any, error) {
				return p.GetK8sContexts("token", "0", "10", "", "", "connected", false)
			}, url.Values{"status": {"connected"}}},
		{"GetMesheryPatterns updatedAfter", PersistMesheryPatterns, "patterns",
			func(t *testing.T, s *parityStore) string {
				s.design(t, "match", "", after)
				s.design(t, "other", "", before)
				return ""
			},
			func(p Provider, _ *http.Request, _ string) (any, error) {
				return p.GetMesheryPatterns("token", "0", "10", "", "", cutoff, nil, "", nil)
			}, url.Values{"updated_after": {cutoff}}},
		{"GetMesheryPatterns visibility", PersistMesheryPatterns, "patterns",
			func(t *testing.T, s *parityStore) string {
				s.design(t, "match", Published, after)
				s.design(t, "other", "private", after)
				return ""
			},
			func(p Provider, _ *http.Request, _ string) (any, error) {
				return p.GetMesheryPatterns("token", "0", "10", "", "", "", []string{Published}, "", nil)
			}, url.Values{"visibility": {Published}}},
		{"GetMesheryFilters visibility", PersistMesheryFilters, "filters",
			func(t *testing.T, s *parityStore) string {
				s.filter(t, "match", Published)
				s.filter(t, "other", "private")
				return ""
			},
			func(p Provider, _ *http.Request, _ string) (any, error) {
				return p.GetMesheryFilters("token", "0", "10", "", "", []string{Published})
			}, url.Values{"visibility": {Published}}},
		{"GetMesheryApplications updatedAfter", PersistMesheryApplications, "applications",
			func(t *testing.T, s *parityStore) string {
				s.create(t, &MesheryApplication{ID: uuidPtr(mustUUID(t)), Name: "match", UpdatedAt: &after})
				s.create(t, &MesheryApplication{ID: uuidPtr(mustUUID(t)), Name: "other", UpdatedAt: &before})
				return ""
			},
			func(p Provider, _ *http.Request, _ string) (any, error) {
				return p.GetMesheryApplications("token", "0", "10", "", "", cutoff)
			}, url.Values{"updated_after": {cutoff}}},
		{"GetConnectionsOfEnvironment filter", PersistEnvironments, "connections",
			func(t *testing.T, s *parityStore) string {
				owner := s.environment(t, "owner", parityOrgID)
				s.connection(t, connections.Connection{Name: "match"})
				assign(t, s.AddConnectionToEnvironment, owner, s.connection(t, connections.Connection{Name: "other"}))
				return owner
			},
			func(p Provider, req *http.Request, owner string) (any, error) {
				return p.GetConnectionsOfEnvironment(req, owner, "0", "10", "", "", unassigned)
			}, url.Values{"filter": {unassigned}}},
		{"GetEnvironmentsOfWorkspace filter", PersistWorkspaces, "environments",
			func(t *testing.T, s *parityStore) string {
				owner := s.workspace(t, "owner", parityOrgID)
				s.environment(t, "match", parityOrgID)
				assign(t, s.AddEnvironmentToWorkspace, owner, s.environment(t, "other", parityOrgID))
				return owner
			},
			func(p Provider, req *http.Request, owner string) (any, error) {
				return p.GetEnvironmentsOfWorkspace(req, owner, "0", "10", "", "", unassigned)
			}, url.Values{"filter": {unassigned}}},
		{"GetDesignsOfWorkspace filter", PersistWorkspaces, "designs",
			func(t *testing.T, s *parityStore) string {
				owner := s.workspace(t, "owner", parityOrgID)
				s.design(t, "match", "", after)
				assign(t, s.AddDesignToWorkspace, owner, s.design(t, "other", "", after))
				return owner
			},
			func(p Provider, req *http.Request, owner string) (any, error) {
				return p.GetDesignsOfWorkspace(req, owner, "0", "10", "", "", unassigned, nil)
			}, url.Values{"filter": {unassigned}}},
	} {
		t.Run(tc.name+"/local", func(t *testing.T) {
			s := newParityStore(t)
			page, err := tc.list(s.DefaultLocalProvider, nil, tc.seed(t, s))
			if got, want := namesIn(t, tc.key, page, err), []string{"match"}; !slices.Equal(got, want) {
				t.Errorf("local provider returned %v, want %v: the input did not take effect", got, want)
			}
		})
		t.Run(tc.name+"/remote", func(t *testing.T) {
			assertForwards(t, tc.feature, tc.wantQuery, func(p Provider, req *http.Request) (any, error) {
				return tc.list(p, req, parityID)
			})
		})
	}
}

// TestProviderParity_ResultsRemote covers the performance and SMI results and
// the saved test configs. Only the remote side is asserted: the local provider
// drops every input of these lists but the paging and the profile ID.
func TestProviderParity_ResultsRemote(t *testing.T) {
	want := url.Values{"page": {"1"}, "pagesize": {"2"}, "search": {"bet"}, "order": {"name asc"}}
	inRange := url.Values{"page": {"1"}, "pagesize": {"2"}, "search": {"bet"}, "order": {"name asc"}, "from": {"2021-01-01"}, "to": {"2022-01-01"}}
	for _, tc := range []struct {
		method  string
		feature Feature
		want    url.Values
		list    func(p Provider, req *http.Request) (any, error)
	}{
		{"FetchResults", PersistPerformanceProfiles, want, func(p Provider, _ *http.Request) (any, error) {
			return p.FetchResults("token", "1", "2", "bet", "name asc", parityID)
		}},
		{"FetchAllResults", PersistResults, inRange, func(p Provider, _ *http.Request) (any, error) {
			return p.FetchAllResults("token", "1", "2", "bet", "name asc", "2021-01-01", "2022-01-01")
		}},
		{"FetchSmiResults", PersistSMIResults, want, func(p Provider, req *http.Request) (any, error) {
			return p.FetchSmiResults(req, "1", "2", "bet", "name asc")
		}},
		{"SMPTestConfigFetch", PersistSMPTestProfile, want, func(p Provider, req *http.Request) (any, error) {
			return p.SMPTestConfigFetch(req, "1", "2", "bet", "name asc")
		}},
	} {
		t.Run(tc.method, func(t *testing.T) { assertForwards(t, tc.feature, tc.want, tc.list) })
	}
}

// TestProviderParity_UnknownID looks up an ID that does not exist. Both
// providers must report it as not found, not as an empty record or as a
// failure, because the handlers can only answer 404 for the first.
func TestProviderParity_UnknownID(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	for _, tc := range []struct {
		method  string
		feature Feature
		// get returns the status the method reports, or 0 if it has none.
		get func(p Provider, req *http.Request) (int, error)
	}{
		{"GetMesheryPattern", PersistMesheryPatterns, func(p Provider, req *http.Request) (int, error) {
			_, err := p.GetMesheryPattern(req, id.String(), "")
			return 0, err
		}},
		{"GetMesheryFilter", PersistMesheryFilters, func(p Provider, req *http.Request) (int, error) {
			_, err := p.GetMesheryFilter(req, id.String())
			return 0, err
		}},
		{"GetMesheryApplication", PersistMesheryApplications, func(p Provider, req *http.Request) (int, error) {
			_, err := p.GetMesheryApplication(req, id.String())
			return 0, err
		}},
		{"GetPerformanceProfile", PersistPerformanceProfiles, func(p Provider, req *http.Request) (int, error) {
			_, err := p.GetPerformanceProfile(req, id.String())
			return 0, err
		}},
		{"GetEnvironmentByID", PersistEnvironments, func(p Provider, req *http.Request) (int, error) {
			_, err := p.GetEnvironmentByID(req, id.String(), "")
			return 0, err
		}},
		{"GetWorkspaceByID", PersistWorkspaces, func(p Provider, req *http.Request) (int, error) {
			_, err := p.GetWorkspaceByID(req, id.String(), "")
			return 0, err
		}},
		{"GetConnectionByID", PersistConnection, func(p Provider, _ *http.Request) (int, error) {
			_, status, err := p.GetConnectionByID("token", id)
			return status, err
		}},
		{"GetCredentialByID", PersistCredentials, func(p Provider, _ *http.Request) (int, error) {
			_, status, err := p.GetCredentialByID("token", id)
			return status, err
		}},
		{"GetK8sContext", PersistConnection, func(p Provider, _ *http.Request) (int, error) {
			_, err := p.GetK8sContext("token", id.String())
			return 0, err
		}},
	} {
		assertNotFound := func(t *testing.T, p Provider) {
			t.Helper()

			status, err := tc.get(p, parityRequest(t))
			switch {
			case err == nil:
				t.Fatal("no error for an unknown ID")
			case status != 0 && status != http.StatusNotFound:
				t.Errorf("returned status %d next to the error, want 404", status)
			case status == 0 && !isNotFound(err):
				t.Errorf("error does not say not found: %v", err)
			}
		}
		t.Run(tc.method+"/local", func(t *testing.T) {
			assertNotFound(t, newParityStore(t).DefaultLocalProvider)
		})
		t.Run(tc.method+"/remote", func(t *testing.T) {
			server := httptest.NewServer(http.NotFoundHandler())
			defer server.Close()
			remote := newTestRemoteProvider(t, server.URL)
			remote.Capabilities = Capabilities{{Feature: tc.feature, Endpoint: "/parity"}}
			assertNotFound(t, remote)
		})
	}
}

// isNotFound reports whether err carries one of the marks handlers tell a
// missing record by.
func isNotFound(err error) bool {
	return mesheryerrors.GetCode(err) == ErrResultNotFoundCode ||
		errors.Is(err, gorm.ErrRecordNotFound) ||
		httputil.StatusForProviderError(err, 0) == http.StatusNotFound
}
