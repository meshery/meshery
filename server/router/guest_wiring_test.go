package router

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/meshery/meshery/server/handlers"
	"github.com/meshery/meshery/server/internal/guest"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/core"
	"github.com/spf13/viper"
)

// guestRouter builds the real router from a handler made the way the server
// makes it, with guest mode on. The route-walk tests use an empty Handler, which
// has no guest signer, so the gate is never installed there; this is the test
// that the gate is actually wired into NewRouter.
func guestRouter(t *testing.T) http.Handler {
	t.Helper()
	signer, err := guest.NewSigner(bytes.Repeat([]byte{0x5a}, guest.MinKeyLen), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	log, err := logger.New("guest_wiring_test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	// NewHandlerInstance reads the instance id from viper.
	prev := viper.Get("INSTANCE_ID")
	var id core.Uuid
	viper.Set("INSTANCE_ID", &id)
	t.Cleanup(func() { viper.Set("INSTANCE_ID", prev) })

	allow, err := handlers.NewGuestAllowlist()
	if err != nil {
		t.Fatal(err)
	}
	h := handlers.NewHandlerInstance(&models.HandlerConfig{GuestSigner: signer, GuestAllowlist: allow}, nil, log, nil, nil, nil, nil, nil, nil, "", nil, nil, "")
	return NewRouter(context.Background(), h, 0, http.NotFoundHandler(), http.NotFoundHandler()).S
}

func serve(r http.Handler, method, target string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func guestCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == guest.CookieName {
			return c
		}
	}
	return nil
}

func TestNewRouterRefusesAGuestOutsideTheAllowlist(t *testing.T) {
	r := guestRouter(t)

	rec := serve(r, http.MethodGet, "/api/system/database")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), handlers.ErrGuestNotAllowedCode) {
		t.Fatalf("body %q does not carry %s", rec.Body.String(), handlers.ErrGuestNotAllowedCode)
	}
}

func TestNewRouterServesAGuestItsUser(t *testing.T) {
	r := guestRouter(t)

	rec := serve(r, http.MethodGet, "/api/user")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if guestCookie(rec) == nil {
		t.Fatalf("no %s cookie was set", guest.CookieName)
	}
}

// A request that carries a provider token is not a guest: the gate lets it
// through to the route's own chain, sets no guest cookie and does not refuse it.
func TestNewRouterLeavesASignedInRequestToItsRoute(t *testing.T) {
	r := guestRouter(t)

	rec := serve(r, http.MethodGet, "/api/system/database", &http.Cookie{Name: models.TokenCookieName, Value: "junk"})
	if strings.Contains(rec.Body.String(), handlers.ErrGuestNotAllowedCode) {
		t.Fatalf("the gate refused a request with a token: %d %q", rec.Code, rec.Body.String())
	}
	if guestCookie(rec) != nil {
		t.Fatalf("a request with a token was given a %s cookie", guest.CookieName)
	}
}

// The gate is a mux middleware, so it runs only on a request that matched a
// route. A method the route does not register gets the router's own 405, with or
// without guest mode, and never reaches the gate.
func TestNewRouterLeavesAMethodMismatchToTheRouter(t *testing.T) {
	r := guestRouter(t)

	rec := serve(r, http.MethodPost, "/api/user")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
	if strings.Contains(rec.Body.String(), handlers.ErrGuestNotAllowedCode) {
		t.Fatalf("the gate answered a method mismatch: %q", rec.Body.String())
	}
}
