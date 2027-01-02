package graphql

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type graphQLResponse struct {
	Data   json.RawMessage `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

func doGraphQLRequest(t *testing.T, h http.Handler, query string) (*httptest.ResponseRecorder, graphQLResponse) {
	t.Helper()
	body, err := json.Marshal(map[string]string{"query": query})
	if err != nil {
		t.Fatalf("marshal query: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/system/graphql/query", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	var resp graphQLResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response (status=%d, body=%s): %v", rec.Code, rec.Body.String(), err)
	}
	return rec, resp
}

func aliasedTypenameQuery(count int) string {
	var b strings.Builder
	b.WriteString("query { ")
	for i := 0; i < count; i++ {
		fmt.Fprintf(&b, "a%d: __typename ", i)
	}
	b.WriteString("}")
	return b.String()
}

func TestGraphQLQueryComplexityLimit(t *testing.T) {
	h := New(Options{})

	t.Run("within-limit query passes", func(t *testing.T) {
		rec, resp := doGraphQLRequest(t, h, `query { __typename }`)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
		}
		if len(resp.Errors) > 0 {
			t.Fatalf("unexpected GraphQL errors: %+v", resp.Errors)
		}
	})

	t.Run("exact limit of 100 aliases passes", func(t *testing.T) {
		rec, resp := doGraphQLRequest(t, h, aliasedTypenameQuery(100))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
		}
		if len(resp.Errors) > 0 {
			t.Fatalf("unexpected GraphQL errors at limit 100: %+v", resp.Errors)
		}
	})

	t.Run("oversized aliased query of 101 aliases is rejected before resolvers run", func(t *testing.T) {
		_, resp := doGraphQLRequest(t, h, aliasedTypenameQuery(101))
		if len(resp.Errors) == 0 {
			t.Fatalf("expected complexity limit error, got none (data=%s)", string(resp.Data))
		}
		if !strings.Contains(resp.Errors[0].Message, "exceeds the limit of 100") {
			t.Fatalf("error = %q, want message containing %q", resp.Errors[0].Message, "exceeds the limit of 100")
		}
	})

	t.Run("playground introspection works with complexity limit enabled", func(t *testing.T) {
		const introspection = `query IntrospectionQuery {
			__schema {
				queryType { name }
				mutationType { name }
				types {
					name
					kind
				}
			}
		}`
		rec, resp := doGraphQLRequest(t, h, introspection)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
		}
		if len(resp.Errors) > 0 {
			t.Fatalf("unexpected introspection errors: %+v", resp.Errors)
		}
		if !strings.Contains(string(resp.Data), "__schema") {
			t.Fatalf("expected __schema in introspection data, got: %s", string(resp.Data))
		}
	})

	t.Run("exponentially nested fragments are rejected within budget", func(t *testing.T) {
		var q strings.Builder
		q.WriteString("query { ...F22 }\n")
		q.WriteString("fragment F0 on Query { __typename }\n")
		for i := 1; i <= 22; i++ {
			fmt.Fprintf(&q, "fragment F%d on Query { ...F%d ...F%d }\n", i, i-1, i-1)
		}

		_, resp := doGraphQLRequest(t, h, q.String())
		if len(resp.Errors) == 0 {
			t.Fatalf("expected complexity limit error for nested fragments, got none")
		}
		if !strings.Contains(resp.Errors[0].Message, "exceeds the limit of 100") {
			t.Fatalf("error = %q, want message containing %q", resp.Errors[0].Message, "exceeds the limit of 100")
		}
	})

	t.Run("oversized __schema alias batch is rejected", func(t *testing.T) {
		q := `query {
			s1: __schema { queryType { name } }
			s2: __schema { queryType { name } }
			s3: __schema { queryType { name } }
		}`
		_, resp := doGraphQLRequest(t, h, q)
		if len(resp.Errors) == 0 {
			t.Fatalf("expected __schema selection limit error, got none")
		}
		if !strings.Contains(resp.Errors[0].Message, "__schema selections") {
			t.Fatalf("error = %q, want message containing %q", resp.Errors[0].Message, "__schema selections")
		}
	})
}
