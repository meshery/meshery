package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/internal/guest"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
)

var guestTestKey = bytes.Repeat([]byte{0x24}, guest.MinKeyLen)

// guestFixture is a real mux router with the guest gate installed, a handler
// that records the requests that got past the gate, and the signer behind it.
type guestFixture struct {
	router *mux.Router
	signer *guest.Signer
	// reached lists the "METHOD template" of every request that got past the gate.
	reached []string
}

func newGuestFixture(t *testing.T, rules ...guest.Rule) *guestFixture {
	t.Helper()
	signer, err := guest.NewSigner(guestTestKey, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	allow, err := guest.NewAllowlist(rules...)
	if err != nil {
		t.Fatal(err)
	}
	log, err := logger.New("guest_test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	f := &guestFixture{signer: signer}
	record := func(w http.ResponseWriter, r *http.Request) {
		f.reached = append(f.reached, r.Method+" "+routeTemplate(r))
		w.WriteHeader(http.StatusOK)
	}

	f.router = mux.NewRouter()
	f.router.Use(newGuestGate(signer, allow, log).middleware)
	f.router.HandleFunc("/api/user", record).Methods(http.MethodGet, http.MethodPost)
	f.router.HandleFunc("/api/pattern/{id}", record).Methods(http.MethodGet, http.MethodDelete)
	f.router.HandleFunc("/api/system/database/reset", record).Methods(http.MethodGet)
	f.router.PathPrefix("/provider").HandlerFunc(record)
	sub := f.router.PathPrefix("/api/sub").Subrouter()
	sub.HandleFunc("/thing/{id}", record).Methods(http.MethodGet)
	return f
}

func (f *guestFixture) do(method, target string, setup ...func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for _, s := range setup {
		s(req)
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

func withCookie(name, value string) func(*http.Request) {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: name, Value: value}) }
}

func withHeader(name, value string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set(name, value) }
}

// setCookie returns the guest cookie a response set, or nil.
func setCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == guest.CookieName {
			return c
		}
	}
	return nil
}

func TestGuestMiddlewareIsNilWhenGuestModeIsOff(t *testing.T) {
	for name, h := range map[string]*Handler{
		"no signer":              {config: &models.HandlerConfig{}},
		"zero value (no config)": {},
	} {
		if h.GuestMiddleware() != nil {
			t.Errorf("%s: GuestMiddleware returned a gate with guest mode off", name)
		}
	}
}

// The server builds the allowlist from the real rule list at start, so a typo in
// GuestRules fails here and not at a user's first request.
func TestNewGuestAllowlistBuildsFromTheRealRules(t *testing.T) {
	allow, err := NewGuestAllowlist()
	if err != nil {
		t.Fatal(err)
	}
	if !allow.Allows(http.MethodGet, guestUserRoute) {
		t.Fatalf("the allowlist does not permit GET %s", guestUserRoute)
	}
}

// A handler config with a signer but no allowlist must not open anything: the
// gate is installed and refuses even the who-am-I route.
func TestGuestMiddlewareWithoutAllowlistFailsClosed(t *testing.T) {
	signer, err := guest.NewSigner(guestTestKey, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	log, err := logger.New("guest_test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{config: &models.HandlerConfig{GuestSigner: signer}, log: log}
	gate := h.GuestMiddleware()
	if gate == nil {
		t.Fatal("GuestMiddleware returned nil with guest mode on")
	}
	r := mux.NewRouter()
	r.Use(gate)
	r.HandleFunc(guestUserRoute, func(w http.ResponseWriter, _ *http.Request) {
		t.Error("the handler ran for a guest with no allowlist")
	}).Methods(http.MethodGet)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, guestUserRoute, nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestGuestGateServesWhoAmI(t *testing.T) {
	f := newGuestFixture(t, guest.Rule{Method: http.MethodGet, Template: guestUserRoute})

	rec := f.do(http.MethodGet, "/api/user")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if len(f.reached) != 0 {
		t.Fatalf("the gate should answer this itself, but %v reached the handler", f.reached)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}

	var user struct {
		ID        string `json:"id"`
		FirstName string `json:"firstName"`
		Email     string `json:"email"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &user); err != nil {
		t.Fatalf("body is not JSON: %v: %s", err, rec.Body)
	}
	if _, err := uuid.FromString(user.ID); err != nil || user.FirstName != "Guest" || user.Email != "guest@meshery.invalid" {
		t.Errorf("user = %+v (id error %v), want a UUID id, first name Guest and the placeholder email", user, err)
	}

	c := setCookie(rec)
	if c == nil {
		t.Fatal("no guest cookie was set for a new guest")
	}
	if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Secure {
		t.Errorf("cookie attributes = %+v, want HttpOnly, SameSite=Lax, Path=/ and not Secure over plain HTTP", c)
	}
	session, ok := f.signer.Verify(c.Value)
	if !ok {
		t.Fatal("the cookie the gate set does not verify")
	}
	if !c.Expires.Equal(session.Expires) {
		t.Errorf("cookie expires %v, session expires %v", c.Expires, session.Expires)
	}
	if user.ID != uuid.UUID(session.ID).String() {
		t.Errorf("user id %s is not the session's id %s", user.ID, uuid.UUID(session.ID))
	}
}

func TestGuestGateRecognisesAReturningGuest(t *testing.T) {
	f := newGuestFixture(t, guest.Rule{Method: http.MethodGet, Template: guestUserRoute})
	first := f.do(http.MethodGet, "/api/user")
	cookie := setCookie(first)

	second := f.do(http.MethodGet, "/api/user", withCookie(guest.CookieName, cookie.Value))
	if c := setCookie(second); c != nil {
		t.Errorf("a valid cookie was reissued: %+v", c)
	}
	if first.Body.String() != second.Body.String() {
		t.Errorf("the same guest got two identities:\n%s\n%s", first.Body, second.Body)
	}
}

func TestGuestGateIssuesANewCookieForAnUntrustedOne(t *testing.T) {
	f := newGuestFixture(t, guest.Rule{Method: http.MethodGet, Template: guestUserRoute})
	good := setCookie(f.do(http.MethodGet, "/api/user")).Value

	expiredSigner, err := guest.NewSigner(guestTestKey, time.Nanosecond)
	if err != nil {
		t.Fatal(err)
	}
	_, expired, err := expiredSigner.Issue()
	if err != nil {
		t.Fatal(err)
	}
	otherKey, err := guest.NewSigner(bytes.Repeat([]byte{0x99}, guest.MinKeyLen), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	_, foreign, err := otherKey.Issue()
	if err != nil {
		t.Fatal(err)
	}

	for name, value := range map[string]string{
		"garbage":           "not-a-cookie",
		"empty":             "",
		"expired":           expired,
		"another key":       foreign,
		"truncated":         good[:len(good)-4],
		"flipped last char": good[:len(good)-1] + string(rune(good[len(good)-1]^1)),
	} {
		t.Run(name, func(t *testing.T) {
			rec := f.do(http.MethodGet, "/api/user", withCookie(guest.CookieName, value))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			c := setCookie(rec)
			if c == nil {
				t.Fatal("no new cookie was issued")
			}
			if c.Value == value {
				t.Fatal("the untrusted cookie was kept")
			}
			if _, ok := f.signer.Verify(c.Value); !ok {
				t.Fatal("the new cookie does not verify")
			}
		})
	}
}

func TestGuestGateRefusesWhatIsNotListed(t *testing.T) {
	f := newGuestFixture(t, guest.Rule{Method: http.MethodGet, Template: guestUserRoute})

	tests := []struct{ name, method, target string }{
		{"unlisted route", http.MethodGet, "/api/system/database/reset"},
		{"listed route, unlisted method", http.MethodPost, "/api/user"},
		{"templated route", http.MethodGet, "/api/pattern/42"},
		{"path prefix route", http.MethodGet, "/provider/anything"},
		{"subrouter route", http.MethodGet, "/api/sub/thing/7"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := f.do(tt.method, tt.target)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", rec.Code)
			}
			if len(f.reached) != 0 {
				t.Fatalf("a refused request reached the handler: %v", f.reached)
			}
			if c := setCookie(rec); c != nil {
				t.Errorf("a refused request was given a guest cookie: %+v", c)
			}
			if !strings.Contains(rec.Body.String(), ErrGuestNotAllowedCode) {
				t.Errorf("body does not carry %s: %s", ErrGuestNotAllowedCode, rec.Body)
			}
		})
	}
}

// What the gate lets through reaches the handler with the guest on the context,
// matched on the route template and not on the path.
func TestGuestGatePassesAllowedRoutesThrough(t *testing.T) {
	f := newGuestFixture(t,
		guest.Rule{Method: http.MethodGet, Template: "/api/pattern/{id}"},
		guest.Rule{Method: http.MethodGet, Template: "/provider"},
		guest.Rule{Method: http.MethodGet, Template: "/api/sub/thing/{id}"},
	)

	for _, tt := range []struct{ target, want string }{
		{"/api/pattern/42", "GET /api/pattern/{id}"},
		{"/api/pattern/another-id", "GET /api/pattern/{id}"},
		{"/provider/deep/path", "GET /provider"},
		{"/api/sub/thing/7", "GET /api/sub/thing/{id}"},
	} {
		f.reached = nil
		rec := f.do(http.MethodGet, tt.target)
		if rec.Code != http.StatusOK || len(f.reached) != 1 || f.reached[0] != tt.want {
			t.Errorf("GET %s: status %d, reached %v, want 200 and [%s]", tt.target, rec.Code, f.reached, tt.want)
			continue
		}
		// Nothing on these routes uses a session, so none is made.
		if c := setCookie(rec); c != nil {
			t.Errorf("GET %s was given a guest cookie %v, want none", tt.target, c)
		}
	}

	// A method that is not listed is still refused on a listed template.
	f.reached = nil
	if rec := f.do(http.MethodDelete, "/api/pattern/42"); rec.Code != http.StatusUnauthorized || len(f.reached) != 0 {
		t.Errorf("DELETE on a GET-only template: status %d, reached %v", rec.Code, f.reached)
	}
}

// A request that carries a provider token is not a guest, so the gate must not
// look at it at all: signing in works as it does with guest mode off.
func TestGuestGateLeavesSignedInRequestsAlone(t *testing.T) {
	f := newGuestFixture(t) // an empty allowlist: a guest could do nothing

	for _, target := range []string{"/api/system/database/reset", "/api/pattern/42", "/provider/x"} {
		f.reached = nil
		rec := f.do(http.MethodGet, target, withCookie(models.TokenCookieName, "a-token"))
		if rec.Code != http.StatusOK || len(f.reached) != 1 {
			t.Errorf("GET %s with a token: status %d, reached %v, want it to pass", target, rec.Code, f.reached)
		}
		if c := setCookie(rec); c != nil {
			t.Errorf("GET %s with a token was given a guest cookie", target)
		}
	}

	// An empty token cookie is no sign-in.
	if rec := f.do(http.MethodGet, "/api/pattern/42", withCookie(models.TokenCookieName, "")); rec.Code != http.StatusUnauthorized {
		t.Errorf("an empty token cookie: status %d, want 401", rec.Code)
	}
}

// A request that matches no route never reaches a middleware, and the router's
// own 404 and 405 answers carry nothing a guest should not see.
func TestGuestGateDoesNotChangeUnmatchedRequests(t *testing.T) {
	f := newGuestFixture(t)
	if rec := f.do(http.MethodGet, "/no/such/route"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown route: status %d, want 404", rec.Code)
	}
	if rec := f.do(http.MethodPut, "/api/user"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("wrong method: status %d, want 405", rec.Code)
	}
	if len(f.reached) != 0 {
		t.Errorf("unmatched requests reached the handler: %v", f.reached)
	}
}

func TestGuestCookieIsSecureBehindATLSProxy(t *testing.T) {
	f := newGuestFixture(t, guest.Rule{Method: http.MethodGet, Template: guestUserRoute})

	for header, wantSecure := range map[string]bool{"https": true, "HTTPS": true, "http": false, "": false} {
		var setup []func(*http.Request)
		if header != "" {
			setup = append(setup, withHeader("X-Forwarded-Proto", header))
		}
		c := setCookie(f.do(http.MethodGet, "/api/user", setup...))
		if c == nil || c.Secure != wantSecure {
			t.Errorf("X-Forwarded-Proto %q: Secure = %v, want %v", header, c != nil && c.Secure, wantSecure)
		}
	}
}

func TestGuestUser(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	u := models.GuestUser(id)
	if u.ID != id || u.FirstName != "Guest" {
		t.Errorf("GuestUser = %+v", u)
	}
	// The whole point of the placeholder email: the user must encode.
	if _, err := json.Marshal(u); err != nil {
		t.Errorf("GuestUser does not encode: %v", err)
	}
}

func BenchmarkGuestGate(b *testing.B) {
	signer, _ := guest.NewSigner(guestTestKey, time.Hour)
	allow, _ := guest.NewAllowlist(GuestRules()...)
	log, _ := logger.New("guest_bench", logger.Options{})
	gate := newGuestGate(signer, allow, log)

	handler := func(http.ResponseWriter, *http.Request) {}
	newRouter := func(withGate bool) *mux.Router {
		r := mux.NewRouter()
		if withGate {
			r.Use(gate.middleware)
		}
		r.HandleFunc("/api/user", handler).Methods(http.MethodGet)
		r.HandleFunc("/api/other", handler).Methods(http.MethodGet)
		return r
	}
	withGate, withoutGate := newRouter(true), newRouter(false)

	_, cookie, _ := signer.Issue()
	run := func(name string, r *mux.Router, target string, c *http.Cookie) {
		b.Run(name, func(b *testing.B) {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			if c != nil {
				req.AddCookie(c)
			}
			b.ReportAllocs()
			for b.Loop() {
				r.ServeHTTP(httptest.NewRecorder(), req)
			}
		})
	}
	token := &http.Cookie{Name: models.TokenCookieName, Value: "t"}
	// The baseline: the same router and recorder with no gate, to read the gate's
	// own cost off the rows below it.
	run("baseline, no gate", withoutGate, "/api/other", token)
	run("signed in", withGate, "/api/other", token)
	run("refused", withGate, "/api/other", nil)
	run("returning guest", withGate, "/api/user", &http.Cookie{Name: guest.CookieName, Value: cookie})
}
