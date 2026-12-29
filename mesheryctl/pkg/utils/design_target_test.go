package utils

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestResolveDesignTarget(t *testing.T) {
	const (
		cafe      = "7b2e9c10-0000-4000-8000-000000000001"
		logger    = "cafe1234-0000-4000-8000-000000000002"
		spaced    = "9a000000-0000-4000-8000-000000000003"
		uuidNamed = "9b000000-0000-4000-8000-000000000004"
		uuidName  = "dc76a1b2-0000-4000-8000-000000000001"
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"patterns":[{"id":%q,"name":"cafe"},{"id":%q,"name":"logger"},{"id":%q,"name":" cafe "},{"id":%q,"name":%q},{"id":"9c000000-0000-4000-8000-000000000005","name":%q}]}`,
			cafe, logger, spaced, uuidNamed, uuidName, strings.ToUpper(logger))
	}))
	defer server.Close()
	setupAuthenticatedContext(t, server.URL)

	for input, want := range map[string]string{
		"cafe":                  cafe,
		" cafe ":                spaced,
		"cafe12":                logger,
		logger:                  logger,
		strings.ToUpper(logger): logger,
		uuidName:                uuidNamed,
	} {
		got, isID, err := ResolveDesignTarget(server.URL, input)
		if err != nil || !isID || got != want {
			t.Errorf("ResolveDesignTarget(%q) = (%q, %v, %v), want %q", input, got, isID, err, want)
		}
	}
	if _, isID, err := ResolveDesignTarget(server.URL, "logg"); err == nil && isID {
		t.Error("a name prefix must not resolve")
	}
}

func TestResolveDesignTargetTrailingSpace(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `{"patterns":[{"id":"7b2e9c10-0000-4000-8000-000000000001","name":"cafe"},{"id":"cafe1234-0000-4000-8000-000000000002","name":"logger"}]}`)
	}))
	defer server.Close()
	setupAuthenticatedContext(t, server.URL)

	_, isID, err := ResolveDesignTarget(server.URL, "cafe ")
	if err != nil || isID {
		t.Errorf("\"cafe \" must not resolve, got isID=%v err=%v", isID, err)
	}
}
