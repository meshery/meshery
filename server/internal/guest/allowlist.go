package guest

import (
	"fmt"
	"net/http"
)

// methodSet is a set of HTTP methods, one bit each, so a route's methods are
// stored and tested without allocating.
type methodSet uint8

const (
	get methodSet = 1 << iota
	head
	post
	put
	patch
	del
	options
)

// methodBit maps an HTTP method to its bit. It reports false for a method the
// allowlist does not know, and such a method is never allowed.
func methodBit(method string) (methodSet, bool) {
	switch method {
	case http.MethodGet:
		return get, true
	case http.MethodHead:
		return head, true
	case http.MethodPost:
		return post, true
	case http.MethodPut:
		return put, true
	case http.MethodPatch:
		return patch, true
	case http.MethodDelete:
		return del, true
	case http.MethodOptions:
		return options, true
	}
	return 0, false
}

// Rule permits one HTTP method on one route template.
type Rule struct {
	// Method is an upper-case HTTP method, for example "GET".
	Method string
	// Template is the route template exactly as registered on the router, for
	// example "/api/user/prefs", never a concrete path such as "/api/pattern/42".
	Template string
}

// Allowlist decides which requests a guest may make. It is deny by default: a
// request is allowed only when a Rule names its method and its route template.
// A method does not imply another, so HEAD and OPTIONS need rules of their own.
//
// Matching on the route template and not the raw path means a guest cannot
// widen a rule with a crafted URL, and the list reads like the router. An
// Allowlist never changes after NewAllowlist returns, so it is safe for
// concurrent use without locking.
type Allowlist struct {
	routes map[string]methodSet
}

// NewAllowlist builds an Allowlist from rules. It returns an error for a rule
// with an unknown method or an empty template, so a typo in the list stops the
// server at start and is never silently dropped. Repeating a method for a
// template is harmless.
func NewAllowlist(rules ...Rule) (*Allowlist, error) {
	routes := make(map[string]methodSet, len(rules))
	for _, r := range rules {
		bit, ok := methodBit(r.Method)
		if !ok {
			return nil, fmt.Errorf("guest: rule for %q has unknown method %q", r.Template, r.Method)
		}
		if r.Template == "" {
			return nil, fmt.Errorf("guest: rule for method %s has an empty route template", r.Method)
		}
		routes[r.Template] |= bit
	}
	return &Allowlist{routes: routes}, nil
}

// Allows reports whether a guest may call method on the route template. An empty
// template, which is what a request that matched no route has, is never allowed,
// and neither is anything on a nil Allowlist. It does not allocate.
func (a *Allowlist) Allows(method, template string) bool {
	if a == nil {
		return false
	}
	bit, ok := methodBit(method)
	return ok && a.routes[template]&bit != 0
}
