package guest

import (
	"net/http"
	"testing"
)

func mustAllowlist(t *testing.T, rules ...Rule) *Allowlist {
	t.Helper()
	a, err := NewAllowlist(rules...)
	if err != nil {
		t.Fatalf("NewAllowlist: %v", err)
	}
	return a
}

func TestNewAllowlistRejectsBadRules(t *testing.T) {
	tests := []struct {
		name string
		rule Rule
	}{
		{"unknown method", Rule{"FETCH", "/api/user"}},
		{"lower-case method", Rule{"get", "/api/user"}},
		{"empty method", Rule{"", "/api/user"}},
		{"empty template", Rule{http.MethodGet, ""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if a, err := NewAllowlist(Rule{http.MethodGet, "/ok"}, tt.rule); err == nil || a != nil {
				t.Fatalf("NewAllowlist = (%v, %v), want a nil list and an error", a, err)
			}
		})
	}
}

func TestAllows(t *testing.T) {
	a := mustAllowlist(t,
		Rule{http.MethodGet, "/api/user"},
		Rule{http.MethodGet, "/api/pattern/{id}"},
		Rule{http.MethodPost, "/api/pattern/{id}"},
		Rule{http.MethodGet, "/api/user"}, // a repeat changes nothing
	)

	tests := []struct {
		name             string
		method, template string
		want             bool
	}{
		{"listed route and method", http.MethodGet, "/api/user", true},
		{"second method on one template", http.MethodPost, "/api/pattern/{id}", true},
		{"listed template, unlisted method", http.MethodDelete, "/api/user", false},
		{"unlisted template", http.MethodGet, "/api/system/database/reset", false},
		{"concrete path is not a template", http.MethodGet, "/api/pattern/42", false},
		{"prefix of a listed template", http.MethodGet, "/api", false},
		{"template with trailing slash", http.MethodGet, "/api/user/", false},
		{"case differs", http.MethodGet, "/API/user", false},
		{"get does not imply head", http.MethodHead, "/api/user", false},
		{"get does not imply options", http.MethodOptions, "/api/user", false},
		{"unknown method", "FETCH", "/api/user", false},
		{"lower-case method", "get", "/api/user", false},
		{"empty method", "", "/api/user", false},
		{"no route matched", http.MethodGet, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := a.Allows(tt.method, tt.template); got != tt.want {
				t.Fatalf("Allows(%q, %q) = %v, want %v", tt.method, tt.template, got, tt.want)
			}
		})
	}
}

func TestAllowsDeniesByDefault(t *testing.T) {
	var nilList *Allowlist
	empty := mustAllowlist(t)
	for name, a := range map[string]*Allowlist{"nil list": nilList, "empty list": empty} {
		t.Run(name, func(t *testing.T) {
			if a.Allows(http.MethodGet, "/api/user") {
				t.Fatal("allowed a request with no rule for it")
			}
		})
	}
}

// Every method the list knows must be addable and testable on its own, and must
// not leak onto the others.
func TestAllowsEachMethodAlone(t *testing.T) {
	methods := []string{
		http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions,
	}
	for _, granted := range methods {
		a := mustAllowlist(t, Rule{granted, "/r"})
		for _, asked := range methods {
			if got, want := a.Allows(asked, "/r"), asked == granted; got != want {
				t.Errorf("rule for %s: Allows(%s) = %v, want %v", granted, asked, got, want)
			}
		}
	}
}

func TestAllowsDoesNotAllocate(t *testing.T) {
	a := mustAllowlist(t, Rule{http.MethodGet, "/api/user"})
	if n := testing.AllocsPerRun(100, func() {
		a.Allows(http.MethodGet, "/api/user")
		a.Allows(http.MethodPost, "/api/other")
	}); n != 0 {
		t.Fatalf("Allows allocated %v times per run, want 0", n)
	}
}

func BenchmarkAllows(b *testing.B) {
	rules := make([]Rule, 0, 60)
	for i := 0; i < 60; i++ {
		rules = append(rules, Rule{http.MethodGet, "/api/route/" + string(rune('a'+i%26)) + string(rune('a'+i/26))})
	}
	a, err := NewAllowlist(rules...)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		a.Allows(http.MethodGet, "/api/route/zz")
	}
}
