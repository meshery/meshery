package grafana

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestQueryRangeResponseSizeLimit(t *testing.T) {
	const limit = 16 << 20
	for _, size := range []int{limit, limit + 1} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			payload := `"` + strings.Repeat("x", size-2) + `"`
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.(http.Flusher).Flush() // Exercise a chunked response without Content-Length.
				_, _ = w.Write([]byte(payload))
			}))
			defer srv.Close()
			body, err := New(srv.URL, "", nil).QueryRange(context.Background(), "ds1", nil)
			if size == limit {
				if err != nil || string(body) != payload {
					t.Fatalf("at limit: body length %d, error %v", len(body), err)
				}
			} else if body != nil || !errors.Is(err, ErrResponseTooLarge) || !strings.Contains(err.Error(), "16 MiB") {
				t.Fatalf("over limit: body length %d, error %v", len(body), err)
			}
		})
	}
}

func TestQueryRangeFallbackPreservesSizeErrors(t *testing.T) {
	oversized := []byte(`"` + strings.Repeat("x", 16<<20) + `"`)
	for _, tc := range []struct {
		name       string
		sizeAt     string
		wantStatus int
	}{
		{"oversized primary 404", "primary", http.StatusNotFound},
		{"oversized resolved query", "retry", 0},
		{"oversized datasource list", "list", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/datasources":
					if tc.sizeAt == "list" {
						_, _ = w.Write(oversized)
					} else {
						_, _ = w.Write([]byte(`[{"uid":"real-uid","name":"prometheus"}]`))
					}
				case "/api/datasources/proxy/uid/real-uid/api/v1/query_range":
					_, _ = w.Write(oversized)
				default:
					w.WriteHeader(http.StatusNotFound)
					if tc.sizeAt == "primary" {
						_, _ = w.Write(oversized)
					}
				}
			}))
			defer srv.Close()
			c := New(srv.URL, "", nil)
			body, err := c.QueryRange(context.Background(), "prometheus", url.Values{"query": {"bad"}})
			if body != nil || !errors.Is(err, ErrResponseTooLarge) || StatusCode(err) != tc.wantStatus {
				t.Fatalf("single query: body length %d, error %v", len(body), err)
			}
			results := c.QueryRangeBatch(context.Background(), "1", "2", "15", []BatchQuery{{ID: "bad", DS: "prometheus", Query: "bad"}})
			if len(results) != 1 || results[0].Body != nil || !errors.Is(results[0].Err, ErrResponseTooLarge) || StatusCode(results[0].Err) != tc.wantStatus {
				t.Fatalf("batch query: got %+v", results)
			}
		})
	}
}

func TestAuthHeader(t *testing.T) {
	cases := []struct {
		name   string
		secret string
		want   string
	}{
		{"empty", "", ""},
		{"bearer token", "glsa_abc123", "Bearer glsa_abc123"},
		{"basic auth", "admin:password", "Basic YWRtaW46cGFzc3dvcmQ="},
		{"trimmed", "  token  ", "Bearer token"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := authHeader(tc.secret); got != tc.want {
				t.Fatalf("authHeader(%q) = %q, want %q", tc.secret, got, tc.want)
			}
		})
	}
}

func TestSearchBoards(t *testing.T) {
	var gotAuth, gotPath, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		gotQuery = r.URL.Query().Get("query")
		_, _ = w.Write([]byte(`[
			{"uid":"abc","title":"Node Exporter","url":"/d/abc/node","type":"dash-db","tags":["prom"]},
			{"uid":"fold","title":"A Folder","type":"dash-folder"}
		]`))
	}))
	defer srv.Close()

	c := New(srv.URL, "glsa_token", nil)
	boards, err := c.SearchBoards(context.Background(), "node")
	if err != nil {
		t.Fatalf("SearchBoards: %v", err)
	}
	if gotAuth != "Bearer glsa_token" {
		t.Errorf("auth header = %q", gotAuth)
	}
	if gotPath != "/api/search" {
		t.Errorf("path = %q", gotPath)
	}
	if gotQuery != "node" {
		t.Errorf("query = %q", gotQuery)
	}
	if len(boards) != 1 {
		t.Fatalf("expected folders filtered out, got %d boards", len(boards))
	}
	if boards[0].UID != "abc" || boards[0].Title != "Node Exporter" {
		t.Errorf("unexpected board: %+v", boards[0])
	}
}

func TestSearchBoardsPagination(t *testing.T) {
	for _, tc := range []struct {
		name         string
		count, pages int
		failSecond   bool
	}{
		{"short page", 4999, 1, false},
		{"full page then empty", 5000, 2, false},
		{"full page then one", 5001, 2, false},
		{"second page fails", 5001, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				q := r.URL.Query()
				page := q.Get("page")
				if page == "" {
					page = "1"
				} // Grafana defaults to the first page.
				if calls > tc.pages || q.Get("query") != "Operations" || q.Get("type") != "dash-db" || q.Get("limit") != "5000" || page != strconv.Itoa(calls) {
					t.Errorf("unexpected request %d: %s", calls, r.URL)
					w.WriteHeader(http.StatusBadRequest)
					_, _ = fmt.Fprintln(w, "unexpected request")
					return
				}
				if tc.failSecond && calls == 2 {
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = fmt.Fprintln(w, "unavailable")
					return
				}
				hits := make([]rawSearchHit, 0)
				for i := (calls - 1) * 5000; i < min(calls*5000, tc.count); i++ {
					hits = append(hits, rawSearchHit{UID: strconv.Itoa(i), Type: "dash-db"})
				}
				// The upstream page length includes filtered rows.
				if calls == 2 && len(hits) > 0 {
					// An insertion before page two can shift the last hit of page one.
					hits = append([]rawSearchHit{{UID: "4999", Title: "later occurrence", Type: "dash-db"}}, hits...)
				}
				if calls == 1 {
					hits[0].Type = "dash-folder"
				}
				_ = json.NewEncoder(w).Encode(hits)
			}))
			defer srv.Close()
			boards, err := New(srv.URL, "", nil).SearchBoards(context.Background(), "Operations")
			if calls != tc.pages {
				t.Errorf("requests = %d, want %d", calls, tc.pages)
			}
			if tc.failSecond {
				if StatusCode(err) != http.StatusServiceUnavailable || boards != nil {
					t.Fatalf("wanted page-2 error and no partial result, got %v and %d boards", err, len(boards))
				}
				return
			}
			if err != nil || len(boards) != tc.count-1 {
				t.Fatalf("got %d boards, err %v", len(boards), err)
			}
			for i, board := range boards {
				if board.Title == "later occurrence" {
					t.Fatal("repeated hit replaced the first occurrence")
				}
				if board.UID != strconv.Itoa(i+1) {
					t.Fatalf("board %d has UID %q", i, board.UID)
				}
			}
		})
	}
}

func TestSearchBoardsResponseBudget(t *testing.T) {
	const budget = 16 << 20
	const emptyPage = `[]`
	firstPage := "[" + strings.Repeat(`{"uid":"board","type":"dash-db"},`, 4999) + `{"uid":"last","type":"dash-db"}]`

	for _, tc := range []struct {
		name       string
		remaining  int
		secondPage string
		status     int
		oversized  bool
	}{
		{"empty page fits exactly", 2, emptyPage, http.StatusOK, false},
		{"empty page exceeds budget", 0, emptyPage, http.StatusOK, true},
		{"oversized body rejected before decoding", 2, "[invalid", http.StatusOK, true},
		{"short error retains diagnostic", 0, "unavailable", http.StatusServiceUnavailable, false},
		{"oversized diagnostic retains status", 0, strings.Repeat("x", budget+1), http.StatusServiceUnavailable, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Query().Get("page") {
				case "1":
					_, _ = fmt.Fprint(w, firstPage, strings.Repeat(" ", budget-tc.remaining-len(firstPage)))
				case "2":
					w.WriteHeader(tc.status)
					_, _ = fmt.Fprint(w, tc.secondPage)
				default:
					t.Errorf("unexpected page request: %s", r.URL)
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer srv.Close()

			boards, err := New(srv.URL, "", nil).SearchBoards(context.Background(), "")
			if tc.status != http.StatusOK && !tc.oversized {
				var upstream *apiError
				if boards != nil || !errors.As(err, &upstream) || upstream.StatusCode != tc.status || upstream.Body != tc.secondPage || errors.Is(err, ErrResponseTooLarge) {
					t.Fatalf("got %d boards and %v, want HTTP %d with diagnostic %q", len(boards), err, tc.status, tc.secondPage)
				}
				return
			}
			if !tc.oversized {
				// The full page fixture contains two distinct UIDs.
				if err != nil || len(boards) != 2 {
					t.Fatalf("got %d boards and %v, want two unique boards", len(boards), err)
				}
				return
			}
			wantStatus := 0
			if tc.status != http.StatusOK {
				wantStatus = tc.status
			}
			if boards != nil || !errors.Is(err, ErrResponseTooLarge) || StatusCode(err) != wantStatus {
				t.Fatalf("got %d boards, status %d and %v, want no boards, status %d and size error", len(boards), StatusCode(err), err, wantStatus)
			}
			if tc.status == http.StatusOK && !strings.Contains(err.Error(), "narrow the dashboard name filter") {
				t.Errorf("search size error should explain how to narrow the search: %v", err)
			}
		})
	}
}

func TestGetBoardNormalizesPanelsAndDatasources(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"dashboard":{
			"uid":"abc","title":"Node","tags":["prom"],
			"templating":{"list":[{"name":"node","label":"Node","type":"query","query":{"query":"up"}}]},
			"panels":[
				{"id":1,"type":"row","title":"sep"},
				{"id":2,"type":"timeseries","title":"CPU","gridPos":{"x":0,"y":0,"w":12,"h":8},
					"datasource":{"type":"prometheus","uid":"ds1"},
					"fieldConfig":{"defaults":{"unit":"percent"}},
					"targets":[
						{"refId":"A","expr":"rate(cpu[5m])","legendFormat":"{{cpu}}"},
						{"refId":"B","expr":"","legendFormat":"empty"},
						{"refId":"C","expr":"mem","datasource":"ds2"}
					]}
			]}}`))
	}))
	defer srv.Close()

	c := New(srv.URL, "", nil)
	board, err := c.GetBoard(context.Background(), "abc")
	if err != nil {
		t.Fatalf("GetBoard: %v", err)
	}
	if len(board.Panels) != 1 {
		t.Fatalf("expected row panel skipped, got %d panels", len(board.Panels))
	}
	p := board.Panels[0]
	if p.Title != "CPU" || p.Unit != "percent" {
		t.Errorf("unexpected panel: %+v", p)
	}
	if len(p.Targets) != 2 {
		t.Fatalf("expected empty-expr target skipped, got %d targets", len(p.Targets))
	}
	if p.Targets[0].DatasourceUID != "ds1" { // inherits panel datasource
		t.Errorf("target A datasource = %q, want ds1", p.Targets[0].DatasourceUID)
	}
	if p.Targets[1].DatasourceUID != "ds2" { // legacy string datasource
		t.Errorf("target C datasource = %q, want ds2", p.Targets[1].DatasourceUID)
	}
	if len(board.TemplateVars) != 1 || board.TemplateVars[0].Query != "up" {
		t.Errorf("unexpected template vars: %+v", board.TemplateVars)
	}
}

func TestGetBoardSkipsHiddenTargets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"dashboard":{"panels":[
			{"type":"row","collapsed":true,"panels":[
				{"id":43,"type":"timeseries","targets":[
					{"refId":"A","expr":"node_filesystem_avail_bytes"},
					{"refId":"B","expr":"node_filesystem_free_bytes","hide":true},
					{"refId":"C","expr":"node_filesystem_size_bytes","hide":false}]}
			]},
			{"id":44,"targets":[{"refId":"A","expr":"up","hide":true}]}
		]}}`))
	}))
	defer srv.Close()

	board, err := New(srv.URL, "", nil).GetBoard(context.Background(), "node-exporter")
	if err != nil {
		t.Fatal(err)
	}
	if len(board.Panels) != 2 || board.Panels[0].ID != 43 || board.Panels[1].ID != 44 {
		t.Fatalf("expected both panels in order, got %+v", board.Panels)
	}
	want := []Target{
		{RefID: "A", Expr: "node_filesystem_avail_bytes"},
		{RefID: "C", Expr: "node_filesystem_size_bytes"},
	}
	if got := board.Panels[0].Targets; !reflect.DeepEqual(got, want) {
		t.Errorf("mixed targets: got %+v, want %+v", got, want)
	}
	if got := board.Panels[1].Targets; len(got) != 0 {
		t.Errorf("all-hidden panel: got %+v, want no targets", got)
	}
}

func TestDatasourceUID(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"missing", ``, ""},
		{"null", `null`, ""},
		{"legacy string", `"ds-uid"`, "ds-uid"},
		{"object form", `{"type":"prometheus","uid":"ds1"}`, "ds1"},
		{"object without uid", `{"type":"prometheus"}`, ""},
		{"template ref", `"${datasource}"`, "${datasource}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := datasourceUID(json.RawMessage(tc.raw)); got != tc.want {
				t.Errorf("datasourceUID(%s) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestCurrentValues(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want []string
	}{
		{"missing", ``, nil},
		{"empty string", `""`, nil},
		{"single string", `"node-1"`, []string{"node-1"}},
		{"multi value", `["node-1","node-2"]`, []string{"node-1", "node-2"}},
		{"empty query entry", `[""]`, nil},
		{"mixed query entries", `["", "node-1", "", "node-2"]`, []string{"node-1", "node-2"}},
		{"empty array", `[]`, []string{}},
		{"unexpected number", `5`, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := currentValues(json.RawMessage(tc.raw), "query"); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("currentValues(%s) = %#v, want %#v", tc.raw, got, tc.want)
			}
		})
	}
	for _, raw := range []string{`""`, `[""]`} {
		if got := currentValues(json.RawMessage(raw), "textbox"); !reflect.DeepEqual(got, []string{""}) {
			t.Errorf("textbox currentValues(%s) = %#v, want one empty string", raw, got)
		}
	}
}

func TestTemplateQueryString(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"missing", ``, ""},
		{"plain string", `"up"`, "up"},
		{"object form", `{"query":"up","refId":"A"}`, "up"},
		{"object without query", `{"refId":"A"}`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := templateQueryString(json.RawMessage(tc.raw)); got != tc.want {
				t.Errorf("templateQueryString(%s) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

// TestNormalizeBoardCollapsedRow asserts panels nested inside a collapsed row
// are recovered rather than dropped with the row separator.
func TestNormalizeBoardCollapsedRow(t *testing.T) {
	const body = `{"dashboard":{
		"uid":"abc","title":"Nested",
		"panels":[
			{"id":1,"type":"timeseries","title":"Top","gridPos":{"x":0,"y":0,"w":12,"h":8},
				"datasource":{"uid":"ds1"},"targets":[{"refId":"A","expr":"up"}]},
			{"id":2,"type":"row","title":"Collapsed","collapsed":true,"panels":[
				{"id":3,"type":"stat","title":"Hidden","gridPos":{"x":0,"y":9,"w":6,"h":4},
					"datasource":{"uid":"ds1"},"targets":[{"refId":"B","expr":"mem"}]}
			]}
		]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	board, err := New(srv.URL, "", nil).GetBoard(context.Background(), "abc")
	if err != nil {
		t.Fatalf("GetBoard: %v", err)
	}
	if len(board.Panels) != 2 {
		t.Fatalf("expected row dropped and its child recovered (2 panels), got %d: %+v", len(board.Panels), board.Panels)
	}
	if got := board.Panels[1].GridPos; got != (GridPos{X: 0, Y: 9, W: 6, H: 4}) {
		t.Errorf("child of unpositioned header moved from its saved location: %+v", got)
	}
	titles := []string{board.Panels[0].Title, board.Panels[1].Title}
	if !reflect.DeepEqual(titles, []string{"Top", "Hidden"}) {
		t.Errorf("unexpected panel titles: %v", titles)
	}
}

func TestConsecutiveUnpositionedGrafanaRows(t *testing.T) {
	const body = `{"dashboard":{"panels":[
		{"id":1,"gridPos":{"w":12,"h":8}},
		{"type":"row","collapsed":true},
		{"type":"row","collapsed":true,"panels":[
			{"id":2,"gridPos":{"x":0,"y":700,"w":12,"h":3}},
			{"id":3,"gridPos":{"x":12,"y":702,"w":12,"h":2}}]},
		{"type":"row","collapsed":true},
		{"type":"row","collapsed":true,"panels":[
			{"id":4,"gridPos":{"x":0,"y":9000,"w":24,"h":5}}]},
		{"id":5,"gridPos":{"x":12,"w":12,"h":2}},
		{"type":"row","collapsed":true,"panels":[
			{"id":6,"gridPos":{"y":50,"w":24,"h":4}}]},
		{"type":"row","collapsed":true,"panels":[
			{"id":7,"gridPos":{"y":10,"w":24,"h":4}}]},
		{"id":8,"gridPos":{"y":40,"w":24,"h":2}},
		{"type":"row","collapsed":true,"gridPos":{"y":40,"h":1},"panels":[
			{"id":9,"gridPos":{"y":50,"w":24,"h":2}}]}
	]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	board, err := New(srv.URL, "", nil).GetBoard(context.Background(), "abc")
	if err != nil {
		t.Fatal(err)
	}
	// Each missing header occupies one grid row. The first group spans four
	// rows (including the two-row offset of its right-hand child).
	want := []int{0, 9, 11, 14, 19, 22, 27, 40, 42}
	if len(board.Panels) != len(want) {
		t.Fatalf("got %d panels, want %d", len(board.Panels), len(want))
	}
	for i, y := range want {
		if panel := board.Panels[i]; panel.ID != i+1 || panel.GridPos.Y != y {
			t.Errorf("panel %d: got id %d at y=%d, want id %d at y=%d", i, panel.ID, panel.GridPos.Y, i+1, y)
		}
	}
}

// Collapsed groups can store children at identical or stale absolute Y positions.
func TestNormalizeBoardCollapsedRowLayout(t *testing.T) {
	const body = `{"dashboard":{"panels":[
		{"type":"row","gridPos":{"y":4,"h":1},"panels":[
			{"id":4,"gridPos":{"x":0,"y":31,"w":12,"h":5},
			 "targets":[{"refId":"A","expr":"up"},{"refId":"B","expr":"mem"}]}]},
		{"id":5,"gridPos":{"x":0,"y":6,"w":24,"h":2}},
		{"type":"row","gridPos":{"y":3,"h":1},"panels":[
			{"id":2,"gridPos":{"x":12,"y":33,"w":12,"h":2}},
			{"id":3,"gridPos":{"x":0,"y":31,"w":12,"h":6}}]},
		{"id":1,"gridPos":{"x":0,"y":0,"w":24,"h":3}}
	]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	board, err := New(srv.URL, "", nil).GetBoard(context.Background(), "abc")
	if err != nil {
		t.Fatalf("GetBoard: %v", err)
	}
	panels := board.Panels
	want := []struct {
		id  int
		pos GridPos
	}{
		{4, GridPos{X: 0, Y: 11, W: 12, H: 5}},
		{5, GridPos{X: 0, Y: 17, W: 24, H: 2}},
		{2, GridPos{X: 12, Y: 6, W: 12, H: 2}},
		{3, GridPos{X: 0, Y: 4, W: 12, H: 6}},
		{1, GridPos{X: 0, Y: 0, W: 24, H: 3}},
	}
	if len(panels) != len(want) {
		t.Fatalf("got %d panels, want %d", len(panels), len(want))
	}
	for i, expected := range want {
		if panels[i].ID != expected.id || panels[i].GridPos != expected.pos {
			t.Errorf("panel %d: got id %d at %+v, want id %d at %+v", i, panels[i].ID, panels[i].GridPos, expected.id, expected.pos)
		}
	}
	wantTargets := []Target{{RefID: "A", Expr: "up"}, {RefID: "B", Expr: "mem"}}
	if !reflect.DeepEqual(panels[0].Targets, wantTargets) {
		t.Errorf("got targets %+v, want %+v", panels[0].Targets, wantTargets)
	}
}

func TestNormalizeBoardCollapsedRowDefaultPanelHeight(t *testing.T) {
	const body = `{"dashboard":{"panels":[
		{"id":1,"type":"timeseries"},
		{"type":"row","collapsed":true,"gridPos":{"y":3,"h":1},"panels":[
			{"id":2,"gridPos":{"x":0,"y":9,"w":6,"h":4}},
			{"id":3,"gridPos":{"x":6,"y":11,"w":6}}]},
		{"id":4,"gridPos":{"y":8,"w":24,"h":2}}
	]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	board, err := New(srv.URL, "", nil).GetBoard(context.Background(), "abc")
	if err != nil {
		t.Fatalf("GetBoard: %v", err)
	}
	want := []GridPos{
		{},
		{Y: 8, W: 6, H: 4},
		{X: 6, Y: 10, W: 6},
		{Y: 22, W: 24, H: 2},
	}
	if len(board.Panels) != len(want) {
		t.Fatalf("got %d panels, want %d", len(board.Panels), len(want))
	}
	for i, expected := range want {
		if panel := board.Panels[i]; panel.ID != i+1 || panel.GridPos != expected {
			t.Errorf("panel %d: got id %d at %+v, want id %d at %+v", i, panel.ID, panel.GridPos, i+1, expected)
		}
	}
}

func TestNormalizeBoardCollapsedRowWithTiedSibling(t *testing.T) {
	const body = `{"dashboard":{"panels":[
		{"id":4,"gridPos":{"x":12,"y":8,"w":12,"h":2}},
		{"type":"row","collapsed":true,"gridPos":{"y":0,"h":1},"panels":[
			{"id":1,"gridPos":{"x":0,"y":9,"w":6,"h":4}}]},
		{"id":2,"type":"timeseries"},
		{"id":3,"gridPos":{"x":0,"y":8,"w":12,"h":2}}
	]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	board, err := New(srv.URL, "", nil).GetBoard(context.Background(), "abc")
	if err != nil {
		t.Fatalf("GetBoard: %v", err)
	}
	want := []struct {
		id  int
		pos GridPos
	}{
		{4, GridPos{X: 12, Y: 13, W: 12, H: 2}},
		{1, GridPos{Y: 1, W: 6, H: 4}},
		{2, GridPos{Y: 5}},
		{3, GridPos{Y: 13, W: 12, H: 2}},
	}
	if len(board.Panels) != len(want) {
		t.Fatalf("got %d panels, want %d", len(board.Panels), len(want))
	}
	for i, expected := range want {
		if panel := board.Panels[i]; panel.ID != expected.id || panel.GridPos != expected.pos {
			t.Errorf("panel %d: got id %d at %+v, want id %d at %+v", i, panel.ID, panel.GridPos, expected.id, expected.pos)
		}
	}
}

// TestNormalizeBoardTemplateVars exercises multi-value, include-all, and
// single-value template variable normalization end to end.
func TestNormalizeBoardTemplateVars(t *testing.T) {
	const body = `{"dashboard":{
		"uid":"abc","title":"Vars","panels":[],
		"templating":{"list":[
			{"name":"node","label":"Node","type":"query","query":"up","multi":true,"includeAll":true,
				"allValue":"prod-.*","current":{"value":["","$__all","n1","$__all","n2"]}},
			{"name":"job","type":"custom","query":{"query":"a,b"},"current":{"value":"a"}},
			{"name":"Deployment","type":"query","includeAll":true,"allValue":"()","current":{"value":["$__all",""]}},
			{"name":"suffix","type":"textbox","current":{"value":""}},
			{"name":"missing","type":"textbox"},
			{"name":"null","type":"textbox","current":{"value":null}}
		]}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	board, err := New(srv.URL, "", nil).GetBoard(context.Background(), "abc")
	if err != nil {
		t.Fatalf("GetBoard: %v", err)
	}
	if len(board.TemplateVars) != 6 {
		t.Fatalf("expected 6 template vars, got %d", len(board.TemplateVars))
	}
	if got := board.TemplateVars[3].Current; !reflect.DeepEqual(got, []string{""}) {
		t.Errorf("empty text box current = %#v, want one empty string", got)
	}
	for _, variable := range board.TemplateVars[4:] {
		if len(variable.Current) != 0 {
			t.Errorf("%s current = %#v, want no selection", variable.Name, variable.Current)
		}
	}

	node := board.TemplateVars[0]
	if !node.Multi || !node.IncludeAll || node.Query != "up" {
		t.Errorf("unexpected node var: %+v", node)
	}
	if !reflect.DeepEqual(node.Current, []string{"n1", "n2"}) {
		t.Errorf("node.Current = %v, want [n1 n2]", node.Current)
	}
	deployment := board.TemplateVars[2]
	if deployment.AllValue != "()" || !reflect.DeepEqual(deployment.Current, []string{"$__all"}) {
		t.Errorf("unexpected Deployment var: %+v", deployment)
	}
	job := board.TemplateVars[1]
	if job.Query != "a,b" || !reflect.DeepEqual(job.Current, []string{"a"}) {
		t.Errorf("unexpected job var: %+v", job)
	}
}

func TestQueryRangeProxiesVerbatim(t *testing.T) {
	const promResp = `{"status":"success","data":{"resultType":"matrix","result":[]}}`
	var gotPath string
	var gotParams url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotParams = r.URL.Query()
		_, _ = w.Write([]byte(promResp))
	}))
	defer srv.Close()

	c := New(srv.URL, "admin:pass", nil)
	params := url.Values{}
	params.Set("query", "up")
	params.Set("start", "1")
	params.Set("end", "2")
	params.Set("step", "15")
	body, err := c.QueryRange(context.Background(), "ds1", params)
	if err != nil {
		t.Fatalf("QueryRange: %v", err)
	}
	if string(body) != promResp {
		t.Errorf("body not proxied verbatim: %s", body)
	}
	if gotPath != "/api/datasources/proxy/uid/ds1/api/v1/query_range" {
		t.Errorf("path = %q", gotPath)
	}
	if gotParams.Get("query") != "up" || gotParams.Get("step") != "15" {
		t.Errorf("params not forwarded: %v", gotParams)
	}
}

// TestQueryRangeResolvesDatasourceName covers a provisioned-dashboard panel that
// references its datasource by name: the first proxy-by-uid attempt 404s, the
// client resolves the name to a real uid via /api/datasources, and retries.
func TestQueryRangeResolvesDatasourceName(t *testing.T) {
	const promResp = `{"status":"success","data":{"resultType":"matrix","result":[]}}`
	var proxiedUIDs []string
	dsListCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/datasources":
			dsListCalls++
			_, _ = w.Write([]byte(`[{"uid":"abc123","name":"dev-cortex","type":"prometheus"}]`))
		case strings.HasPrefix(r.URL.Path, "/api/datasources/proxy/uid/"):
			uid := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/datasources/proxy/uid/"), "/api/v1/query_range")
			proxiedUIDs = append(proxiedUIDs, uid)
			if uid == "abc123" {
				_, _ = w.Write([]byte(promResp))
				return
			}
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Unable to find datasource"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "", nil)
	body, err := c.QueryRange(context.Background(), "dev-cortex", url.Values{})
	if err != nil {
		t.Fatalf("QueryRange: %v", err)
	}
	if string(body) != promResp {
		t.Errorf("body = %s, want proxied prom response", body)
	}
	if dsListCalls != 1 {
		t.Errorf("expected 1 datasource-list lookup, got %d", dsListCalls)
	}
	want := []string{"dev-cortex", "abc123"} // failed name attempt, then resolved uid
	if !reflect.DeepEqual(proxiedUIDs, want) {
		t.Errorf("proxied uids = %v, want %v", proxiedUIDs, want)
	}
}

// TestQueryRangeValidUIDNoResolution ensures a working uid is proxied directly
// without an extra datasource-list lookup (no overhead on the happy path).
func TestQueryRangeValidUIDNoResolution(t *testing.T) {
	const promResp = `{"status":"success","data":{"resultType":"matrix","result":[]}}`
	dsListCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/datasources" {
			dsListCalls++
		}
		_, _ = w.Write([]byte(promResp))
	}))
	defer srv.Close()

	c := New(srv.URL, "", nil)
	if _, err := c.QueryRange(context.Background(), "good-uid", url.Values{}); err != nil {
		t.Fatalf("QueryRange: %v", err)
	}
	if dsListCalls != 0 {
		t.Errorf("expected no datasource-list lookup on success, got %d", dsListCalls)
	}
}

// TestQueryRangeUnresolvableSurfacesOriginalError verifies that a successful
// lookup with no matching datasource yields a DatasourceNotFoundError.
func TestQueryRangeUnresolvableSurfacesOriginalError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/datasources" {
			_, _ = w.Write([]byte(`[{"uid":"abc123","name":"dev-cortex","type":"prometheus"}]`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"Unable to find datasource"}`))
	}))
	defer srv.Close()

	c := New(srv.URL, "", nil)
	_, err := c.QueryRange(context.Background(), "ghost", url.Values{})
	if err == nil {
		t.Fatal("expected error for unresolvable datasource, got nil")
	}
	var dsErr *DatasourceNotFoundError
	if !errors.As(err, &dsErr) {
		t.Fatalf("expected *DatasourceNotFoundError, got %T: %v", err, err)
	}
	if dsErr.Ref != "ghost" {
		t.Errorf("DatasourceNotFoundError.Ref = %q, want %q", dsErr.Ref, "ghost")
	}
	// The error should self-diagnose by listing what Grafana actually has.
	if !reflect.DeepEqual(dsErr.Available, []string{"dev-cortex (uid=abc123)"}) {
		t.Errorf("Available = %v, want [dev-cortex (uid=abc123)]", dsErr.Available)
	}
}

// TestQueryRangeBatch exercises the fan-out path end to end: a query with a valid
// uid succeeds directly, a query whose ds is a NAME 404s then resolves via
// /api/datasources and succeeds, and a query with an unresolvable ds yields a
// per-result error while the others still succeed. It also asserts the datasource
// list is fetched at most once for the whole batch.
func TestQueryRangeBatch(t *testing.T) {
	const promResp = `{"status":"success","data":{"resultType":"matrix","result":[]}}`
	var mu sync.Mutex
	dsListCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/datasources":
			mu.Lock()
			dsListCalls++
			mu.Unlock()
			_, _ = w.Write([]byte(`[{"uid":"abc123","name":"dev-cortex","type":"prometheus"}]`))
		case strings.HasPrefix(r.URL.Path, "/api/datasources/proxy/uid/"):
			uid := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/datasources/proxy/uid/"), "/api/v1/query_range")
			if uid == "good-uid" || uid == "abc123" {
				_, _ = w.Write([]byte(promResp))
				return
			}
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Unable to find datasource"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "", nil)
	queries := []BatchQuery{
		{ID: "1:A", DS: "good-uid", Query: "up"},    // valid uid, direct success
		{ID: "2:B", DS: "dev-cortex", Query: "mem"}, // name -> resolves to abc123
		{ID: "3:C", DS: "ghost", Query: "cpu"},      // unresolvable -> per-result error
	}
	results := c.QueryRangeBatch(context.Background(), "1", "2", "15", queries)
	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(results))
	}

	byID := map[string]BatchResult{}
	for _, r := range results {
		byID[r.ID] = r
	}

	if r := byID["1:A"]; r.Err != nil || string(r.Body) != promResp {
		t.Errorf("1:A = %+v, want success with prom body", r)
	}
	if r := byID["2:B"]; r.Err != nil || string(r.Body) != promResp {
		t.Errorf("2:B = %+v, want resolved success with prom body", r)
	}
	r := byID["3:C"]
	if r.Err == nil {
		t.Fatalf("3:C expected a per-result error, got nil")
	}
	var dsErr *DatasourceNotFoundError
	if !errors.As(r.Err, &dsErr) || dsErr.Ref != "ghost" {
		t.Errorf("3:C error = %v, want DatasourceNotFoundError{Ref: ghost}", r.Err)
	}

	if dsListCalls != 1 {
		t.Errorf("expected 1 datasource-list lookup for the whole batch, got %d", dsListCalls)
	}
}

func TestQueryRangeBatchValidUIDSkipsDiscovery(t *testing.T) {
	const data = `{"status":"success","data":{"resultType":"matrix","result":[]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/datasources/proxy/uid/prom-main/api/v1/query_range" {
			t.Errorf("unexpected request to %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(data))
	}))
	defer srv.Close()
	results := New(srv.URL, "", nil).QueryRangeBatch(context.Background(), "1", "2", "1", []BatchQuery{{ID: "A", DS: "prom-main", Query: "up"}})
	if len(results) != 1 || results[0].Err != nil || string(results[0].Body) != data {
		t.Fatalf("unexpected results: %+v", results)
	}
}

func TestQueryRangeBatchProxiesUIDWhileDiscoveryIsBlocked(t *testing.T) {
	const expectedLimit = 8
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var active, peak atomic.Int32
	saturated := make(chan struct{})
	overLimit := make(chan struct{}, 1)
	releaseProxy := make(chan struct{})
	var attempts atomic.Int32
	var discoveryCalls atomic.Int32
	directUID := make(chan string, 1)
	discoveryStarted := make(chan struct{})
	releaseDiscovery := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := active.Add(1)
		defer active.Add(-1)
		for prev := peak.Load(); n > prev; prev = peak.Load() {
			if peak.CompareAndSwap(prev, n) {
				if prev < expectedLimit && n >= expectedLimit {
					close(saturated)
				}
				if n > expectedLimit {
					select {
					case overLimit <- struct{}{}:
					default:
					}
				}
				break
			}
		}
		select {
		case <-releaseProxy:
		case <-r.Context().Done():
			return
		}
		if r.URL.Path == "/api/datasources" {
			if discoveryCalls.Add(1) > 1 {
				t.Error("batch requested discovery more than once")
			} else {
				close(discoveryStarted)
			}
			select {
			case <-releaseDiscovery:
				_, _ = w.Write([]byte(`[]`))
			case <-r.Context().Done():
			}
			return
		}
		if attempts.Add(1) <= expectedLimit {
			http.NotFound(w, r)
			return
		}
		select {
		case <-discoveryStarted:
		case <-r.Context().Done():
			return
		}
		directUID <- strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/datasources/proxy/uid/"), "/api/v1/query_range")
		_, _ = w.Write([]byte(`{"status":"success"}`))
	}))
	defer srv.Close()

	queries := make([]BatchQuery, expectedLimit+1)
	for i := range queries {
		ref := "ds-" + strconv.Itoa(i)
		queries[i] = BatchQuery{ID: ref, DS: ref, Query: "up"}
	}
	done := make(chan []BatchResult, 1)
	go func() {
		done <- New(srv.URL, "", nil).QueryRangeBatch(ctx, "1", "2", "1", queries)
	}()

	// Hold the first wave open so an extra proxy call would exceed the limit.
	select {
	case <-saturated:
	case <-ctx.Done():
		t.Fatal("batch did not fill its request slots")
	}
	select {
	case <-overLimit:
	case <-time.After(100 * time.Millisecond):
	}
	close(releaseProxy)
	var uid string
	select {
	case uid = <-directUID:
	case <-ctx.Done():
		t.Fatal("the direct UID did not reach the proxy while discovery was blocked")
	}
	close(releaseDiscovery)
	results := <-done
	if got := peak.Load(); got > expectedLimit {
		t.Errorf("peak concurrent requests = %d, limit %d", got, expectedLimit)
	}
	if len(results) != len(queries) {
		t.Fatalf("got %d results for %d queries", len(results), len(queries))
	}
	for i, result := range results {
		if result.ID != queries[i].ID {
			t.Fatalf("result %d has ID %q, want %q", i, result.ID, queries[i].ID)
		}
		if result.ID == uid {
			if result.Err != nil || string(result.Body) != `{"status":"success"}` {
				t.Errorf("direct UID %s: %+v", uid, result)
			}
		} else {
			var missing *DatasourceNotFoundError
			if !errors.As(result.Err, &missing) || missing.Ref != result.ID {
				t.Errorf("unresolved reference %s: %v", result.ID, result.Err)
			}
		}
	}
}

func TestQueryRangeCanceledAfterSuccessfulDiscovery(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	c := New(srv.URL, "", nil)
	_, err := c.queryRangeWith(ctx, "missing", nil, func() ([]Datasource, error) {
		cancel()
		return nil, nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("query error = %v, want cancellation", err)
	}
}

func TestQueryRangeCanceledDuringDiscovery(t *testing.T) {
	for _, mode := range []string{"batch", "single"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/datasources" {
					cancel()
					<-r.Context().Done()
					return
				}
				http.NotFound(w, r)
			}))
			defer srv.Close()

			c := New(srv.URL, "", nil)
			if mode == "single" {
				_, err := c.QueryRange(ctx, "missing", nil)
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("single query error = %v, want cancellation", err)
				}
				return
			}

			queries := []BatchQuery{{ID: "A", DS: "first"}, {ID: "B", DS: "second"}}
			results := c.QueryRangeBatch(ctx, "1", "2", "1", queries)
			if len(results) != len(queries) {
				t.Fatalf("got %d results for %d queries", len(results), len(queries))
			}
			for i, result := range results {
				if result.ID != queries[i].ID || result.Body != nil || !errors.Is(result.Err, context.Canceled) {
					t.Errorf("result %d = %+v, want cancellation for %s", i, result, queries[i].ID)
				}
			}
		})
	}
}

func TestQueryRangeBatchEmpty(t *testing.T) {
	c := New("http://example.invalid", "", nil)
	if got := c.QueryRangeBatch(context.Background(), "1", "2", "15", nil); len(got) != 0 {
		t.Errorf("empty batch = %v, want no results", got)
	}
}

func TestDoSurfacesNon2xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"invalid api key"}`))
	}))
	defer srv.Close()

	c := New(srv.URL, "bad", nil)
	if _, err := c.Health(context.Background()); err == nil {
		t.Fatal("expected error on 401, got nil")
	}
}

func TestHealthReturnsVersion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"commit":"abc","database":"ok","version":"10.4.2"}`))
	}))
	defer srv.Close()

	c := New(srv.URL, "glsa_token", nil)
	info, err := c.Health(context.Background())
	if err != nil {
		t.Fatalf("Health: %v", err)
	}
	if info.Version != "10.4.2" || info.Database != "ok" {
		t.Errorf("unexpected health info: %+v", info)
	}
}

// TestQueryRangeFallbackPreservesNon404RetryErrors verifies that when a
// datasource name resolves to a real UID via /api/datasources and the retried
// query fails with a non-404 status (e.g. invalid PromQL 400, auth 401/403, or
// upstream 500/502), both QueryRange and QueryRangeBatch surface the real error
// instead of masking it as DatasourceNotFoundError.
func TestQueryRangeFallbackPreservesNon404RetryErrors(t *testing.T) {
	cases := []struct {
		name       string
		retryCode  int
		retryBody  string
		wantSubstr string
	}{
		{
			name:       "400 invalid PromQL",
			retryCode:  http.StatusBadRequest,
			retryBody:  `{"status":"error","errorType":"bad_data","error":"parse error: unexpected end of input"}`,
			wantSubstr: "parse error",
		},
		{
			name:       "401 unauthorized",
			retryCode:  http.StatusUnauthorized,
			retryBody:  `{"message":"invalid api key"}`,
			wantSubstr: "invalid api key",
		},
		{
			name:       "403 forbidden",
			retryCode:  http.StatusForbidden,
			retryBody:  `{"message":"permission denied"}`,
			wantSubstr: "permission denied",
		},
		{
			name:       "500 internal error",
			retryCode:  http.StatusInternalServerError,
			retryBody:  `{"message":"query execution failed"}`,
			wantSubstr: "query execution failed",
		},
		{
			name:       "502 bad gateway",
			retryCode:  http.StatusBadGateway,
			retryBody:  `{"message":"upstream prometheus unreachable"}`,
			wantSubstr: "upstream prometheus unreachable",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/datasources":
					_, _ = w.Write([]byte(`[{"uid":"abc123","name":"dev-cortex","type":"prometheus"}]`))
				case "/api/datasources/proxy/uid/abc123/api/v1/query_range":
					w.WriteHeader(tc.retryCode)
					_, _ = w.Write([]byte(tc.retryBody))
				default:
					w.WriteHeader(http.StatusNotFound)
					_, _ = w.Write([]byte(`{"message":"Unable to find datasource"}`))
				}
			}))
			defer srv.Close()

			c := New(srv.URL, "", nil)
			params := url.Values{"query": {"bad(("}, "start": {"1"}, "end": {"2"}, "step": {"15"}}

			body, err := c.QueryRange(context.Background(), "dev-cortex", params)
			if body != nil || err == nil {
				t.Fatalf("single query: body=%q, err=%v; want error", body, err)
			}
			var dsErr *DatasourceNotFoundError
			if errors.As(err, &dsErr) {
				t.Fatalf("single query: retry %d was masked as DatasourceNotFoundError: %v", tc.retryCode, err)
			}
			if StatusCode(err) != tc.retryCode || !strings.Contains(err.Error(), tc.wantSubstr) {
				t.Fatalf("single query: status=%d, err=%v; want status %d containing %q", StatusCode(err), err, tc.retryCode, tc.wantSubstr)
			}

			results := c.QueryRangeBatch(context.Background(), "1", "2", "15", []BatchQuery{
				{ID: "1:A", DS: "dev-cortex", Query: "bad(("},
			})
			if len(results) != 1 || results[0].Body != nil || results[0].Err == nil {
				t.Fatalf("batch query: got %+v, want error", results)
			}
			if errors.As(results[0].Err, &dsErr) {
				t.Fatalf("batch query: retry %d was masked as DatasourceNotFoundError: %v", tc.retryCode, results[0].Err)
			}
			if StatusCode(results[0].Err) != tc.retryCode || !strings.Contains(results[0].Err.Error(), tc.wantSubstr) {
				t.Fatalf("batch query: status=%d, err=%v; want status %d containing %q", StatusCode(results[0].Err), results[0].Err, tc.retryCode, tc.wantSubstr)
			}
		})
	}
}

// TestQueryRangeFallbackPreservesTransportRetryError verifies that a network /
// connection error during the resolved-UID retry is surfaced rather than masked
// as DatasourceNotFoundError.
func TestQueryRangeFallbackPreservesTransportRetryError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/datasources":
			_, _ = w.Write([]byte(`[{"uid":"abc123","name":"dev-cortex","type":"prometheus"}]`))
		case "/api/datasources/proxy/uid/abc123/api/v1/query_range":
			hj, ok := w.(http.Hijacker)
			if !ok {
				t.Error("response writer does not support hijacking")
				return
			}
			conn, _, err := hj.Hijack()
			if err == nil {
				_ = conn.Close()
			}
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Unable to find datasource"}`))
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "", nil)
	_, err := c.QueryRange(context.Background(), "dev-cortex", url.Values{"query": {"up"}})
	if err == nil {
		t.Fatal("single query: expected transport error, got nil")
	}
	var dsErr *DatasourceNotFoundError
	if errors.As(err, &dsErr) {
		t.Fatalf("single query: transport error was masked as DatasourceNotFoundError: %v", err)
	}
	if StatusCode(err) != 0 {
		t.Fatalf("single query: StatusCode = %d, want 0 for transport error (%v)", StatusCode(err), err)
	}

	results := c.QueryRangeBatch(context.Background(), "1", "2", "15", []BatchQuery{
		{ID: "1:A", DS: "dev-cortex", Query: "up"},
	})
	if len(results) != 1 || results[0].Err == nil {
		t.Fatalf("batch query: got %+v, want transport error", results)
	}
	if errors.As(results[0].Err, &dsErr) {
		t.Fatalf("batch query: transport error was masked as DatasourceNotFoundError: %v", results[0].Err)
	}
}

// TestQueryRangeFallbackStillReturnsNotFoundWhenResolvedUID404s confirms that
// if the resolved UID itself still returns 404, DatasourceNotFoundError is
// still returned as before.
func TestQueryRangeFallbackStillReturnsNotFoundWhenResolvedUID404s(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/datasources" {
			_, _ = w.Write([]byte(`[{"uid":"abc123","name":"dev-cortex","type":"prometheus"}]`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"Unable to find datasource"}`))
	}))
	defer srv.Close()

	c := New(srv.URL, "", nil)
	_, err := c.QueryRange(context.Background(), "dev-cortex", url.Values{"query": {"up"}})
	var dsErr *DatasourceNotFoundError
	if !errors.As(err, &dsErr) || dsErr.Ref != "dev-cortex" {
		t.Fatalf("single query: got %T (%v), want *DatasourceNotFoundError for dev-cortex", err, err)
	}

	results := c.QueryRangeBatch(context.Background(), "1", "2", "15", []BatchQuery{
		{ID: "1:A", DS: "dev-cortex", Query: "up"},
	})
	if len(results) != 1 || !errors.As(results[0].Err, &dsErr) || dsErr.Ref != "dev-cortex" {
		t.Fatalf("batch query: got %+v, want *DatasourceNotFoundError for dev-cortex", results)
	}
}

// TestQueryRangeBatchIsolatesInvalidJSONBody verifies that a 200 OK upstream
// response containing non-JSON, truncated JSON, whitespace, an empty body, or
// non-object JSON (null, scalar, array) is reported as a per-query error with
// Body == nil rather than leaving invalid or non-object bytes in BatchResult.Body.
func TestQueryRangeBatchIsolatesInvalidJSONBody(t *testing.T) {
	const okPayload = `{"status":"success","data":{"resultType":"matrix","result":[]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/datasources" {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		switch r.URL.Query().Get("query") {
		case "ok":
			_, _ = w.Write([]byte(okPayload))
		case "ok_ws":
			_, _ = w.Write([]byte(" \t\r\n" + okPayload + "\r\n "))
		case "html":
			_, _ = w.Write([]byte("<html><body>Sign in</body></html>"))
		case "empty":
			w.WriteHeader(http.StatusOK)
		case "whitespace":
			_, _ = w.Write([]byte("   \n\t  "))
		case "truncated":
			_, _ = w.Write([]byte(`{"status":"success"`))
		case "null":
			_, _ = w.Write([]byte("null"))
		case "number":
			_, _ = w.Write([]byte("123"))
		case "array":
			_, _ = w.Write([]byte("[]"))
		case "string":
			_, _ = w.Write([]byte(`"ok"`))
		case "leading_ff":
			_, _ = w.Write([]byte("\f" + okPayload))
		case "trailing_ff":
			_, _ = w.Write([]byte(okPayload + "\f"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "", nil)
	results := c.QueryRangeBatch(context.Background(), "1", "2", "15", []BatchQuery{
		{ID: "q_ok", DS: "prom-uid", Query: "ok"},
		{ID: "q_ok_ws", DS: "prom-uid", Query: "ok_ws"},
		{ID: "q_html", DS: "prom-uid", Query: "html"},
		{ID: "q_empty", DS: "prom-uid", Query: "empty"},
		{ID: "q_ws", DS: "prom-uid", Query: "whitespace"},
		{ID: "q_trunc", DS: "prom-uid", Query: "truncated"},
		{ID: "q_null", DS: "prom-uid", Query: "null"},
		{ID: "q_number", DS: "prom-uid", Query: "number"},
		{ID: "q_array", DS: "prom-uid", Query: "array"},
		{ID: "q_string", DS: "prom-uid", Query: "string"},
		{ID: "q_leading_ff", DS: "prom-uid", Query: "leading_ff"},
		{ID: "q_trailing_ff", DS: "prom-uid", Query: "trailing_ff"},
	})
	if len(results) != 12 {
		t.Fatalf("expected 12 results, got %d", len(results))
	}
	if results[0].Err != nil || string(results[0].Body) != okPayload {
		t.Fatalf("q_ok: got body=%q err=%v, want body=%q err=nil", string(results[0].Body), results[0].Err, okPayload)
	}
	if results[1].Err != nil || strings.TrimSpace(string(results[1].Body)) != okPayload {
		t.Fatalf("q_ok_ws: got body=%q err=%v, want trimmed body=%q err=nil", string(results[1].Body), results[1].Err, okPayload)
	}
	for _, r := range results[2:] {
		if r.Err == nil || !strings.Contains(r.Err.Error(), "invalid JSON") {
			t.Errorf("%s: expected invalid JSON error, got %v (body=%q)", r.ID, r.Err, string(r.Body))
		}
		if r.Body != nil {
			t.Errorf("%s: expected nil Body on invalid JSON error, got %q", r.ID, string(r.Body))
		}
	}
	if _, err := json.Marshal(results); err != nil {
		t.Fatalf("json.Marshal(results) failed: %v", err)
	}
}

func TestGetBoardStatCalculation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"dashboard":{"panels":[
			{"type":"stat","options":{"reduceOptions":{"calcs":["min"],"values":false,"limit":10},"colorMode":"value"}},
			{"type":"stat"},
			{"type":"timeseries","options":{"reduceOptions":{"calcs":["min"]}}},
			{"type":"custom","options":["plugin-specific"]},
			{"type":"stat","options":{"reduceOptions":{"calcs":["median"]}}},
			{"type":"stat","options":{"reduceOptions":{"calcs":["min","last"]}}},
			{"type":"stat","options":{"reduceOptions":{"calcs":["min"],"fields":"/filtered/"}}},
			{"type":"stat","options":{"reduceOptions":{"calcs":["min"],"values":true}}},
			{"type":"stat","options":{"reduceOptions":{"calcs":"min"}}},
			{"type":"stat","options":{"reduceOptions":{"calcs":[],"limit":10}}},
			{"type":"stat","options":{"reduceOptions":{"calcs":["min"]}},"targets":[{"expr":"up","instant":true}]},
			{"type":"stat","options":{"reduceOptions":{"calcs":["max"]}},"targets":[{"expr":"up","range":true},{"expr":"up","range":true,"instant":true}]},
			{"type":"stat","options":{"reduceOptions":{"calcs":["last"]}},"transformations":[{"id":"reduce","disabled":true},{"id":"reduce"}]},
			{"type":"stat","options":{"reduceOptions":{"calcs":["lastNotNull"]}},"transformations":[{"id":"reduce","disabled":true}],"targets":[{"expr":"up","instant":true,"hide":true},{"expr":" ","instant":true},{"expr":"up","range":true,"instant":false}]},
			{"type":"stat","targets":[{"expr":"up","instant":true}],"transformations":[{"id":"reduce"}]},
			{"type":"stat","options":{"reduceOptions":{"calcs":["max"]}},"targets":[{"expr":"up","range":false}]}
		]}}`))
	}))
	defer srv.Close()
	board, err := New(srv.URL, "", nil).GetBoard(context.Background(), "uptime")
	if err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(board)
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		Panels []map[string]any `json:"panels"`
	}
	if err := json.Unmarshal(wire, &response); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"min", "", "", "", "unsupported",
		"unsupported", "unsupported", "unsupported", "unsupported", "",
		"unsupported", "unsupported", "unsupported", "lastNotNull", "",
		"max", // Legacy Grafana falls back to Range when neither query mode is enabled.
	}
	if len(response.Panels) != len(want) {
		t.Fatalf("got %d panels, want %d", len(response.Panels), len(want))
	}
	for i, calc := range want {
		got, present := response.Panels[i]["statCalculation"]
		if present != (calc != "") || (present && got != calc) {
			t.Errorf("panel %d statCalculation = %v (present: %t), want %q", i, got, present, calc)
		}
		if _, present := response.Panels[i]["reduceOptions"]; present {
			t.Errorf("panel %d exposes reduceOptions", i)
		}
	}
}

// TestQueryRangeFallbackSurfacesDatasourceListFailure verifies that a failed
// datasource-list lookup is reported as the upstream failure instead of being
// masked as a missing datasource. A 503 while resolving a name must not tell
// the user the datasource does not exist, and a direct UID query in the same
// batch must still succeed.
func TestQueryRangeFallbackSurfacesDatasourceListFailure(t *testing.T) {
	const okPayload = `{"status":"success","data":{"resultType":"matrix","result":[]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/datasources":
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`list unavailable`))
		case "/api/datasources/proxy/uid/dev-cortex/api/v1/query_range":
			w.WriteHeader(http.StatusNotFound)
		case "/api/datasources/proxy/uid/abc123/api/v1/query_range":
			_, _ = w.Write([]byte(okPayload))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "", nil)

	_, err := c.QueryRange(context.Background(), "dev-cortex", url.Values{"query": {"up"}})
	if err == nil {
		t.Fatal("single query: expected error, got nil")
	}
	var dsErr *DatasourceNotFoundError
	if errors.As(err, &dsErr) {
		t.Fatalf("single query: list failure was masked as DatasourceNotFoundError: %v", err)
	}
	if got := StatusCode(err); got != http.StatusServiceUnavailable {
		t.Fatalf("single query: status = %d, want %d (%v)", got, http.StatusServiceUnavailable, err)
	}

	results := c.QueryRangeBatch(context.Background(), "1", "2", "15", []BatchQuery{
		{ID: "1:A", DS: "dev-cortex", Query: "up"},
		{ID: "2:A", DS: "abc123", Query: "up"},
	})
	if len(results) != 2 {
		t.Fatalf("batch query: got %d results, want 2", len(results))
	}
	if results[0].Err == nil || errors.As(results[0].Err, &dsErr) {
		t.Fatalf("batch query: list failure was masked as DatasourceNotFoundError: %v", results[0].Err)
	}
	if got := StatusCode(results[0].Err); got != http.StatusServiceUnavailable {
		t.Fatalf("batch query: status = %d, want %d (%v)", got, http.StatusServiceUnavailable, results[0].Err)
	}
	if results[1].Err != nil || string(results[1].Body) != okPayload {
		t.Fatalf("batch query: direct uid result = %+v, want success", results[1])
	}
}
