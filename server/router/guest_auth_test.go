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
	"github.com/meshery/meshery/server/models"
)

// The guest gate lets any request that carries a token cookie through, valid or
// not, and leaves it to the route's own authentication. So guest mode is only
// deny by default if every route a guest may not reach has authentication of its
// own. The test below checks that: each route registered without it must be one
// a guest may reach, or be named in guestNoAuthListed.

// guestNoAuthListed are the (method, route) pairs registered without any
// authentication middleware that are not in guestReach. "*" is a route with no
// method restriction; guestReach names only the methods a guest may use on it,
// and a guest is refused the rest. Today anyone can call these pairs with no
// cookie at all; with guest mode on, a request with no cookie gets 401 unless
// guestReach allows it, and one with any token cookie gets through, as before.
// Adding a pair here is a decision that the route is safe to call without
// signing in.
var guestNoAuthListed = []string{
	"* /api/provider",
	"* /error",
	"* /favicon.ico",
	"* /provider/_next",
	"* /provider/favicon.ico",
	"* /user/login",
	"* /user/logout",
	"GET /api/system/availableAdapters",
	"GET /api/system/version",
	"POST /api/user/token",
}

// authMarked is what the marking handler returns for a route wrapped in an
// authentication middleware, so the walk can tell such routes apart.
type authMarked struct{ http.Handler }

// markingHandler is the real handler with the provider middleware made a no-op
// and the authentication middlewares replaced by a marker. Nothing is served;
// the router is only built and walked.
type markingHandler struct {
	models.HandlerInterface
}

func (markingHandler) ProviderMiddleware(next http.Handler) http.Handler { return next }

func (markingHandler) NoCacheMiddleware(next http.Handler) http.Handler { return next }

func (markingHandler) AuthMiddleware(next http.Handler, _ models.AuthenticationMechanism) http.Handler {
	return authMarked{next}
}

func (markingHandler) RegistrationAuthMiddleware(next http.Handler) http.Handler {
	return authMarked{next}
}

// hasAuth reports whether h is an authentication middleware, looking through
// the wrappers the router adds around a route that do not authenticate.
func hasAuth(h http.Handler) bool {
	for {
		switch v := h.(type) {
		case authMarked:
			return true
		case shutdownStream:
			h = v.next
		default:
			return false
		}
	}
}

// noAuthPairs returns every "METHOD template" pair whose route is registered
// without an authentication middleware. A route with no method restriction is
// "* template".
func noAuthPairs(t *testing.T) []string {
	t.Helper()
	r := NewRouter(context.Background(), markingHandler{&handlers.Handler{}}, 0, http.NotFoundHandler(), http.NotFoundHandler())

	seen := map[string]bool{}
	var pairs []string
	walked := 0
	err := r.S.Walk(func(route *mux.Route, _ *mux.Router, _ []*mux.Route) error {
		template, err := route.GetPathTemplate()
		if err != nil {
			return err
		}
		walked++
		if hasAuth(route.GetHandler()) {
			return nil
		}
		methods, _ := route.GetMethods() // an error here only means "no method set"
		if len(methods) == 0 {
			methods = []string{"*"}
		}
		for _, method := range methods {
			key := method + " " + template
			if !seen[key] {
				seen[key] = true
				pairs = append(pairs, key)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking the router: %v", err)
	}
	if walked < 100 {
		t.Fatalf("walked only %d routes, so the walk is not seeing the real route table", walked)
	}
	sort.Strings(pairs)
	return pairs
}

func TestEveryRouteWithoutAuthIsReachableOrListed(t *testing.T) {
	pairs := noAuthPairs(t)
	t.Logf("%d (route, method) pairs have no authentication middleware", len(pairs))

	for _, pair := range pairs {
		if slices.Contains(guestReach, pair) || slices.Contains(guestNoAuthListed, pair) {
			continue
		}
		t.Errorf("%s is registered without authentication, so with guest mode on any token cookie reaches it.\n"+
			"Add authentication to the route, add it to the guest rules if a guest should reach it,\n"+
			"or add it to guestNoAuthListed in this file if it is safe to call without signing in.", pair)
	}

	// Keep the list honest: every entry must still be a route without authentication.
	for _, entry := range guestNoAuthListed {
		if !slices.Contains(pairs, entry) {
			t.Errorf("guestNoAuthListed lists %s, which is not a route without authentication; remove it", entry)
		}
	}
}

// The marker must see the routes it is meant to: ones known to need sign in,
// including a stream the router wraps for shutdown, and one known not to.
func TestAuthMarkerSeesKnownRoutes(t *testing.T) {
	pairs := noAuthPairs(t)
	for _, needsAuth := range []string{"DELETE /api/system/database/reset", "GET /api/system/events/subscribe"} {
		if slices.Contains(pairs, needsAuth) {
			t.Errorf("the walk reports %s as unauthenticated, so the marker is not working", needsAuth)
		}
	}
	if !slices.Contains(pairs, "GET /healthz/live") {
		t.Errorf("the walk does not report GET /healthz/live as unauthenticated; got:\n%s", strings.Join(pairs, "\n"))
	}
}
