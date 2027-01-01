package router

import (
	"context"
	"net/http"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/handlers"
	"github.com/meshery/meshery/server/internal/guest"
)

// guestReach is every (method, route template) a guest can reach, written out in
// full. It is deliberately a second copy of handlers.GuestRules: widening what a
// guest can reach has to change this list too, so the change is seen in review
// and cannot slip in beside a route that looks harmless.
var guestReach = []string{
	"GET /",
	"GET /_next",
	"GET /api/provider",
	"GET /api/providers",
	"GET /api/providers/stream",
	"GET /api/user",
	"GET /api/user/token",
	"GET /auth/login",
	"GET /auth/redirect",
	"GET /error",
	"GET /favicon.ico",
	"GET /healthz/live",
	"GET /healthz/ready",
	"GET /provider",
	"GET /provider/_next",
	"GET /provider/favicon.ico",
	"GET /ui/public/static/img/meshmodels",
	"GET /user/login",
	"HEAD /",
	"HEAD /_next",
	"HEAD /ui/public/static/img/meshmodels",
}

// guestRefused are routes a guest must never reach: they read or change an
// account's data, the cluster, the database or the server's own setup. Each must
// also be registered, so this list cannot go stale without the test saying so.
var guestRefused = []string{
	"DELETE /api/system/database/reset",
	"GET /api/system/database",
	"GET /api/system/kubernetes/contexts",
	"POST /api/system/kubernetes/contexts",
	"POST /api/system/kubernetes",
	"GET /api/system/graphql/query",
	"POST /api/system/graphql/query",
	"GET /api/token",
	"GET /api/integrations/credentials",
	"POST /api/integrations/credentials",
	"POST /api/system/events",
	"POST /api/meshmodel/components/register",
	"POST /api/registry/register",
	"POST /api/pattern/deploy",
	"DELETE /api/pattern/{id}",
	"GET /api/pattern/{id}",
	"GET /api/workspaces",
	"GET /api/registry/models",
	"GET /user/logout",
	"GET /api/system/meshsync/resources",
	"PUT /api/system/controllers/config",
}

type registered struct {
	// methods is empty for a route registered for every method.
	methods  []string
	template string
}

// allMethods is what a route with no method restriction answers.
var allMethods = []string{
	http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
	http.MethodPatch, http.MethodDelete, http.MethodOptions,
}

// walkRoutes returns every route the real NewRouter registers.
func walkRoutes(t *testing.T) []registered {
	t.Helper()
	r := NewRouter(context.Background(), &handlers.Handler{}, 0, http.NotFoundHandler(), http.NotFoundHandler())

	var routes []registered
	err := r.S.Walk(func(route *mux.Route, _ *mux.Router, _ []*mux.Route) error {
		template, err := route.GetPathTemplate()
		if err != nil {
			return err
		}
		methods, _ := route.GetMethods() // an error here only means "no method set"
		routes = append(routes, registered{methods: methods, template: template})
		return nil
	})
	if err != nil {
		t.Fatalf("walking the router: %v", err)
	}
	if len(routes) < 100 {
		t.Fatalf("walked only %d routes, so the walk is not seeing the real route table", len(routes))
	}
	return routes
}

func guestAllowlist(t *testing.T) *guest.Allowlist {
	t.Helper()
	allow, err := guest.NewAllowlist(handlers.GuestRules()...)
	if err != nil {
		t.Fatalf("building the guest allowlist: %v", err)
	}
	return allow
}

// reachable returns the sorted "METHOD template" of every (route, method) pair on
// the real router that a guest is allowed to call.
func reachable(routes []registered, allow *guest.Allowlist) (pairs []string, total int) {
	seen := map[string]bool{}
	for _, route := range routes {
		methods := route.methods
		if len(methods) == 0 {
			methods = allMethods
		}
		for _, method := range methods {
			key := method + " " + route.template
			if seen[key] {
				continue
			}
			seen[key] = true
			total++
			if allow.Allows(method, route.template) {
				pairs = append(pairs, key)
			}
		}
	}
	sort.Strings(pairs)
	return pairs, total
}

func TestGuestReachMatchesTheRouteTable(t *testing.T) {
	routes := walkRoutes(t)
	got, total := reachable(routes, guestAllowlist(t))
	t.Logf("%d (route, method) pairs are registered; a guest can reach %d", total, len(got))

	want := slices.Clone(guestReach)
	sort.Strings(want)
	if !slices.Equal(got, want) {
		t.Errorf("what a guest can reach changed.\n got: %s\nwant: %s\n"+
			"If this is intended, update guestReach in this file so the change is reviewed.",
			strings.Join(got, "\n      "), strings.Join(want, "\n      "))
	}
}

// A rule that names a route the router does not register grants nothing today
// and would grant access the day a route with that template is added.
func TestEveryGuestRuleNamesARegisteredRoute(t *testing.T) {
	routes := walkRoutes(t)
	for _, rule := range handlers.GuestRules() {
		found := slices.ContainsFunc(routes, func(r registered) bool {
			return r.template == rule.Template &&
				(len(r.methods) == 0 || slices.Contains(r.methods, rule.Method))
		})
		if !found {
			t.Errorf("rule %s %s matches no registered route", rule.Method, rule.Template)
		}
	}
}

// Guests are read-only: nothing that changes state is on the list.
func TestGuestRulesAreReadOnly(t *testing.T) {
	for _, rule := range handlers.GuestRules() {
		if rule.Method != http.MethodGet && rule.Method != http.MethodHead {
			t.Errorf("rule %s %s lets a guest change something", rule.Method, rule.Template)
		}
	}
}

func TestSensitiveRoutesAreRefusedToGuests(t *testing.T) {
	routes := walkRoutes(t)
	allow := guestAllowlist(t)

	for _, entry := range guestRefused {
		method, template, _ := strings.Cut(entry, " ")
		registeredRoute := slices.ContainsFunc(routes, func(r registered) bool {
			return r.template == template && (len(r.methods) == 0 || slices.Contains(r.methods, method))
		})
		if !registeredRoute {
			t.Errorf("%s is not a registered route, so this list is out of date", entry)
			continue
		}
		if allow.Allows(method, template) {
			t.Errorf("a guest can reach %s", entry)
		}
	}
}
