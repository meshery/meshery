package models

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/errors"
)

// TestRemoteProviderCallsKeepBackendRetryAfter drives real remote calls from
// across the provider against a backend that answers 429 with Retry-After 7,
// with a full body and with a body cut short, and a 404 with a body cut short.
// The calls tagged the status but not the delay, so the handler answered a 429
// with the default Retry-After of 1, and a body that could not be read lost
// the status as well.
func TestRemoteProviderCallsKeepBackendRetryAfter(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	calls := []struct {
		name string
		call func(p *RemoteProvider, r *http.Request, token string) error
	}{
		{"list user keys", func(p *RemoteProvider, _ *http.Request, token string) error {
			_, err := p.GetUsersKeys(token, "0", "10", "", "", "", id.String())
			return err
		}},
		{"get user", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.GetUserByID(r, id.String())
			return err
		}},
		{"list event types", func(p *RemoteProvider, _ *http.Request, token string) error {
			_, err := p.GetEventTypes(token, id, id)
			return err
		}},
		{"list designs", func(p *RemoteProvider, _ *http.Request, token string) error {
			_, err := p.GetMesheryPatterns(token, "0", "10", "", "", "", nil, "false", nil)
			return err
		}},
		{"get design", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.GetMesheryPattern(r, id.String(), "false")
			return err
		}},
		{"delete design", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.DeleteMesheryPattern(r, id.String())
			return err
		}},
		{"list filters", func(p *RemoteProvider, _ *http.Request, token string) error {
			_, err := p.GetMesheryFilters(token, "0", "10", "", "", nil)
			return err
		}},
		{"get filter file", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.GetMesheryFilterFile(r, id.String())
			return err
		}},
		{"delete filter", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.DeleteMesheryFilter(r, id.String())
			return err
		}},
		{"list applications", func(p *RemoteProvider, _ *http.Request, token string) error {
			_, err := p.GetMesheryApplications(token, "0", "10", "", "", "")
			return err
		}},
		{"list schedules", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.GetSchedules(r, "0", "10", "")
			return err
		}},
		{"delete schedule", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.DeleteSchedule(r, id.String())
			return err
		}},
		{"get performance profile", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.GetPerformanceProfile(r, id.String())
			return err
		}},
		{"list test configs", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.SMPTestConfigFetch(r, "0", "10", "", "")
			return err
		}},
		{"get test config", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.SMPTestConfigGet(r, id.String())
			return err
		}},
		{"delete connection", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.DeleteConnection(r, id)
			return err
		}},
		{"delete credential", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.DeleteUserCredential(r, id)
			return err
		}},
	}
	scenarios := []struct {
		name       string
		handler    http.HandlerFunc
		wantStatus int
		wantDelay  string
		wantCode   bool
	}{
		{
			name: "rate limited",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", "7")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":"slow down"}`))
			},
			wantStatus: http.StatusTooManyRequests,
			wantDelay:  "7",
		},
		{
			name: "rate limited with a body cut short",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", "7")
				w.Header().Set("Content-Length", "100")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte("short"))
			},
			wantStatus: http.StatusTooManyRequests,
			wantDelay:  "7",
			wantCode:   true,
		},
		{
			name: "not found with a body cut short",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", "100")
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte("short"))
			},
			wantStatus: http.StatusNotFound,
			wantCode:   true,
		},
	}

	for _, c := range calls {
		for _, sc := range scenarios {
			t.Run(c.name+"/"+sc.name, func(t *testing.T) {
				server := httptest.NewServer(sc.handler)
				defer server.Close()

				remote := newTestRemoteProvider(t, server.URL)
				remote.Capabilities = allTestCapabilities()
				req := httptest.NewRequest(http.MethodGet, "/api/x", nil)
				req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "token"})

				err := c.call(remote, req, "token")
				if err == nil {
					t.Fatal("expected an error")
				}
				if got := httputil.StatusForProviderError(err, http.StatusInternalServerError); got != sc.wantStatus {
					t.Errorf("error maps to status %d, want %d (err: %v)", got, sc.wantStatus, err)
				}
				if delay, _ := httputil.ProviderRetryAfterSeconds(err); delay != sc.wantDelay {
					t.Errorf("retry after = %q, want %q", delay, sc.wantDelay)
				}
				if sc.wantCode {
					if code := errors.GetCode(err); code == "" || code == "None" {
						t.Errorf("error has no MeshKit code (err: %v)", err)
					}
				}
			})
		}
	}
}

// allTestCapabilities enables every feature the calls above need, each on its
// own path of the test backend.
func allTestCapabilities() Capabilities {
	features := []Feature{
		UsersProfile, UsersIdentity, UsersKeys, PersistResults, PersistResult, PersistEvents,
		PersistMesheryPatterns, PersistMesheryFilters, PersistMesheryApplications,
		PersistSchedules, PersistPerformanceProfiles, PersistSMPTestProfile,
		PersistConnection, PersistCredentials, PersistOrganizations,
	}
	caps := make(Capabilities, 0, len(features))
	for _, f := range features {
		caps = append(caps, Capability{Feature: f, Endpoint: "/api/" + string(f)})
	}
	return caps
}

// remoteMetadataExempt lists the RemoteProvider methods the guard below skips,
// and why.
var remoteMetadataExempt = map[string]string{
	"Logout":             "its callers redirect on any error, so no status is answered",
	"persistEventRemote": "only logs a body that cannot be read; nothing is returned",
	"putConnection":      "returns its own status value next to the error",
	"ExtensionProxy":     "proxies an arbitrary extension response",
	// Changed in their own pull request.
	"PublishCatalogPattern":   "catalog calls, changed separately",
	"UnPublishCatalogPattern": "catalog calls, changed separately",
	"PublishCatalogFilter":    "catalog calls, changed separately",
	"UnPublishCatalogFilter":  "catalog calls, changed separately",
	"CloneMesheryFilter":      "catalog calls, changed separately",
}

// TestRemoteProviderErrorsCarryResponseMetadata reads remote_provider.go and
// fails when a RemoteProvider method returns, or assigns to err, an ErrFetch,
// ErrPost, ErrDelete or ErrStatusCode built from a response status without
// withRemoteResponseMetadata, or returns an error for a response body it could
// not read without it. Either way a 429's Retry-After, and for a body that
// cannot be read the status too, would not reach the client.
func TestRemoteProviderErrorsCarryResponseMetadata(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "remote_provider.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}

	statusErrs := map[string]bool{"ErrFetch": true, "ErrPost": true, "ErrDelete": true, "ErrStatusCode": true}
	isHelper := func(e ast.Expr) bool {
		call, ok := e.(*ast.CallExpr)
		if !ok {
			return false
		}
		id, ok := call.Fun.(*ast.Ident)
		return ok && id.Name == "withRemoteResponseMetadata"
	}
	isStatusErr := func(e ast.Expr) bool {
		call, ok := e.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return false
		}
		id, ok := call.Fun.(*ast.Ident)
		if !ok || !statusErrs[id.Name] {
			return false
		}
		sel, ok := call.Args[len(call.Args)-1].(*ast.SelectorExpr)
		return ok && sel.Sel.Name == "StatusCode"
	}
	isErrCheck := func(e ast.Expr) bool {
		b, ok := e.(*ast.BinaryExpr)
		if !ok || b.Op != token.NEQ {
			return false
		}
		x, ok1 := b.X.(*ast.Ident)
		y, ok2 := b.Y.(*ast.Ident)
		return ok1 && ok2 && x.Name == "err" && y.Name == "nil"
	}
	isBodyRead := func(s ast.Stmt) bool {
		as, ok := s.(*ast.AssignStmt)
		if !ok || len(as.Rhs) != 1 {
			return false
		}
		call, ok := as.Rhs[0].(*ast.CallExpr)
		if !ok {
			return false
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "ReadAll" || len(call.Args) != 1 {
			return false
		}
		arg, ok := call.Args[0].(*ast.SelectorExpr)
		return ok && arg.Sel.Name == "Body"
	}

	checkedStatus, checkedReads := 0, 0
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || fn.Body == nil {
			continue
		}
		star, ok := fn.Recv.List[0].Type.(*ast.StarExpr)
		if !ok {
			continue
		}
		if recv, ok := star.X.(*ast.Ident); !ok || recv.Name != "RemoteProvider" {
			continue
		}
		if _, exempt := remoteMetadataExempt[fn.Name.Name]; exempt {
			continue
		}

		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch s := n.(type) {
			case *ast.ReturnStmt:
				if len(s.Results) > 0 && isStatusErr(s.Results[len(s.Results)-1]) {
					t.Errorf("%s: %s returns a status error without withRemoteResponseMetadata", fset.Position(s.Pos()), fn.Name.Name)
				}
			case *ast.AssignStmt:
				if len(s.Lhs) == 1 && len(s.Rhs) == 1 {
					if id, ok := s.Lhs[0].(*ast.Ident); ok && id.Name == "err" {
						if isStatusErr(s.Rhs[0]) {
							t.Errorf("%s: %s assigns a status error without withRemoteResponseMetadata", fset.Position(s.Pos()), fn.Name.Name)
						} else if isHelper(s.Rhs[0]) {
							checkedStatus++
						}
					}
				}
			case *ast.BlockStmt:
				for i, st := range s.List {
					if !isBodyRead(st) || i+1 >= len(s.List) {
						continue
					}
					checkedReads++
					ast.Inspect(s.List[i+1], func(m ast.Node) bool {
						ifs, ok := m.(*ast.IfStmt)
						if !ok || !isErrCheck(ifs.Cond) {
							return true
						}
						ast.Inspect(ifs.Body, func(r ast.Node) bool {
							ret, ok := r.(*ast.ReturnStmt)
							if !ok || len(ret.Results) == 0 {
								return true
							}
							last := ret.Results[len(ret.Results)-1]
							if id, ok := last.(*ast.Ident); ok && id.Name == "nil" {
								return true
							}
							if !isHelper(last) {
								t.Errorf("%s: %s returns a body read error without withRemoteResponseMetadata", fset.Position(ret.Pos()), fn.Name.Name)
							}
							return true
						})
						return false
					})
				}
			}
			return true
		})
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if ret, ok := n.(*ast.ReturnStmt); ok && len(ret.Results) > 0 && isHelper(ret.Results[len(ret.Results)-1]) {
				checkedStatus++
			}
			return true
		})
	}
	// Guard the guard: if the parse finds next to nothing, the checks above
	// prove nothing.
	if checkedReads < 50 || checkedStatus < 100 {
		t.Fatalf("checked %d body reads and %d wrapped errors, want at least 50 and 100", checkedReads, checkedStatus)
	}
}
