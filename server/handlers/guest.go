package handlers

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/internal/guest"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
)

// guestUserRoute is the "who am I" route. A guest has no account to look up, so
// the gate answers it itself instead of asking a provider.
const guestUserRoute = "/api/user"

var (
	readOnly = []string{http.MethodGet}
	readHead = []string{http.MethodGet, http.MethodHead}
)

// GuestRules returns every request a guest may make: a method and the route
// template the router registers it under. Anything not listed is refused.
//
// The list has two parts. The first answers who the guest is. The second is what
// a visitor with no account has to reach to load the app and sign in, so turning
// guest mode on does not break signing in: the provider chooser, the sign-in
// round trip, the static files, and the health probes (which carry no cookie, so
// refusing them would get the pod restarted). Every rule is read-only. A route
// that needs an account, or changes anything, does not belong here.
//
// The route-walk test in package router holds the same list as a literal, so
// changing it is a visible change to what a guest can reach.
func GuestRules() []guest.Rule {
	var rules []guest.Rule
	add := func(methods []string, templates ...string) {
		for _, template := range templates {
			for _, method := range methods {
				rules = append(rules, guest.Rule{Method: method, Template: template})
			}
		}
	}

	// Who am I. Answered by the gate itself.
	add(readOnly, guestUserRoute)

	// Choosing a provider and signing in. /api/user/token is where the provider
	// sends the browser back with its token, and /auth/redirect stores it.
	add(readOnly,
		"/api/provider", "/api/providers", "/api/providers/stream",
		"/provider", "/provider/_next", "/provider/favicon.ico",
		"/auth/login", "/auth/redirect", "/user/login", "/api/user/token",
		"/error",
	)

	// The app shell and its static files. "/" is still behind the provider
	// authentication, which sends a visitor with no token to the provider chooser.
	add(readOnly, "/favicon.ico")
	add(readHead, "/", "/_next", "/ui/public/static/img/meshmodels")

	// Kubernetes health probes.
	add(readOnly, "/healthz/live", "/healthz/ready")

	return rules
}

// GuestMiddleware returns the guest gate for the router to install, or nil when
// guest mode is off, so a server that does not use guest mode runs no extra code
// on any request.
func (h *Handler) GuestMiddleware() func(http.Handler) http.Handler {
	if h.config == nil || h.config.GuestSigner == nil {
		return nil
	}
	allow, err := guest.NewAllowlist(GuestRules()...)
	if err != nil {
		// GuestRules is fixed in this file, so an error here is a typo in it, and
		// the tests build the gate and fail on it before it can ship.
		panic(err)
	}
	return newGuestGate(h.config.GuestSigner, allow, h.log).middleware
}

// guestGate lets a request that carries no sign-in through only when the guest
// allowlist permits it. A request with a provider token is not a guest and is
// never touched, so signing in behaves exactly as it does without guest mode.
type guestGate struct {
	signer *guest.Signer
	allow  *guest.Allowlist
	log    logger.Handler
}

func newGuestGate(signer *guest.Signer, allow *guest.Allowlist, log logger.Handler) *guestGate {
	return &guestGate{signer: signer, allow: allow, log: log}
}

// middleware is a mux middleware. mux runs it after the route is matched, which
// is what makes the route template available to check.
//
// The order is cheapest first: the sign-in check, then the allowlist, and only
// then the cookie, so a refused request costs no signature check and a request
// that needs no session never has one made.
func (g *guestGate) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hasCookie(r, models.TokenCookieName) {
			next.ServeHTTP(w, r)
			return
		}

		template := routeTemplate(r)
		if !g.allow.Allows(r.Method, template) {
			g.log.Debugf("guest request refused: %s %s", r.Method, template)
			writeMeshkitError(w, ErrGuestNotAllowed(), http.StatusUnauthorized)
			return
		}

		// A guest has a session only where one is used: the who-am-I answer, and later
		// the design check. Every other allowed request, such as a health probe or a
		// static file, passes untouched and is given no cookie.
		if r.Method == http.MethodGet && template == guestUserRoute {
			session, err := g.session(w, r)
			if err != nil {
				g.log.Error(ErrGuestSession(err))
				writeMeshkitError(w, ErrGuestSession(err), http.StatusInternalServerError)
				return
			}
			g.serveUser(w, session)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// session returns the guest's session, issuing and setting a new cookie when the
// request has none or has one the server cannot trust. A valid cookie is not
// reissued, so a returning guest costs one signature check and no response header.
func (g *guestGate) session(w http.ResponseWriter, r *http.Request) (guest.Session, error) {
	if c, err := r.Cookie(guest.CookieName); err == nil {
		if session, ok := g.signer.Verify(c.Value); ok {
			return session, nil
		}
	}

	session, value, err := g.signer.Issue()
	if err != nil {
		return guest.Session{}, err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     guest.CookieName,
		Value:    value,
		Path:     "/",
		Expires:  session.Expires,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
	return session, nil
}

// serveUser answers the "who am I" route for a guest. The user is encoded before
// anything is written, so an encoding failure is a 500 and not an empty 200.
func (g *guestGate) serveUser(w http.ResponseWriter, session guest.Session) {
	body, err := json.Marshal(models.GuestUser(uuid.UUID(session.ID)))
	if err != nil {
		g.log.Error(models.ErrEncoding(err, "user data"))
		writeMeshkitError(w, models.ErrEncoding(err, "user data"), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
}

// routeTemplate is the template the matched route was registered under, for
// example "/api/pattern/{id}", or "" when there is none.
func routeTemplate(r *http.Request) string {
	route := mux.CurrentRoute(r)
	if route == nil {
		return ""
	}
	template, err := route.GetPathTemplate()
	if err != nil {
		return ""
	}
	return template
}

// hasCookie reports whether the request carries a non-empty cookie of that name.
func hasCookie(r *http.Request, name string) bool {
	c, err := r.Cookie(name)
	return err == nil && c.Value != ""
}

// isHTTPS reports whether the client reached the server over TLS, directly or
// through a proxy that terminated it. A client can only set this for its own
// cookie, so trusting the header costs nothing.
func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}
