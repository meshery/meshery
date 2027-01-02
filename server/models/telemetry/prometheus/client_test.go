package prometheus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestQueryRangeResponseSizeLimit(t *testing.T) {
	const limit = 16 << 20
	for _, size := range []int{limit, limit + 1} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			payload := `"` + strings.Repeat("x", size-2) + `"`
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
				_, _ = w.Write([]byte(payload))
			}))
			defer srv.Close()
			body, err := NewForTest(srv.URL, "", nil).QueryRange(context.Background(), "up", "1", "2", "15")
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

func TestHealthReturnsVersion(t *testing.T) {
	var gotAuth, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"status":"success","data":{"version":"2.51.0","revision":"abc"}}`))
	}))
	defer srv.Close()

	c := NewForTest(srv.URL, "glsa_token", nil)
	info, err := c.Health(context.Background())
	if err != nil {
		t.Fatalf("Health: %v", err)
	}
	if gotAuth != "Bearer glsa_token" {
		t.Errorf("auth header = %q", gotAuth)
	}
	if gotPath != "/api/v1/status/buildinfo" {
		t.Errorf("path = %q", gotPath)
	}
	if info.Version != "2.51.0" {
		t.Errorf("version = %q, want 2.51.0", info.Version)
	}
}

// TestHealthUnparseableStillReachable ensures a reachable instance whose body
// isn't the expected shape still counts as reachable (versionless).
func TestHealthUnparseableStillReachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`not json`))
	}))
	defer srv.Close()

	info, err := NewForTest(srv.URL, "", nil).Health(context.Background())
	if err != nil {
		t.Fatalf("Health: %v", err)
	}
	if info.Version != "" {
		t.Errorf("version = %q, want empty", info.Version)
	}
}

func TestHealthSurfacesNon2xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"status":"error"}`))
	}))
	defer srv.Close()

	_, err := NewForTest(srv.URL, "bad", nil).Health(context.Background())
	if err == nil {
		t.Fatal("expected error on 401, got nil")
	}
	if StatusCode(err) != http.StatusUnauthorized {
		t.Errorf("StatusCode = %d, want 401", StatusCode(err))
	}
}

// TestMetricNamesFiltersAndLimits exercises the case-insensitive substring filter
// and the limit cap.
func TestMetricNamesFiltersAndLimits(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"status":"success","data":["up","go_goroutines","go_memstats_alloc","node_cpu_seconds_total"]}`))
	}))
	defer srv.Close()

	c := NewForTest(srv.URL, "", nil)

	all, err := c.MetricNames(context.Background(), "", 0)
	if err != nil {
		t.Fatalf("MetricNames: %v", err)
	}
	if gotPath != "/api/v1/label/__name__/values" {
		t.Errorf("path = %q", gotPath)
	}
	if len(all) != 4 {
		t.Fatalf("unfiltered = %v, want 4", all)
	}

	// Case-insensitive substring filter on "GO".
	filtered, err := c.MetricNames(context.Background(), "GO", 0)
	if err != nil {
		t.Fatalf("MetricNames: %v", err)
	}
	if !reflect.DeepEqual(filtered, []string{"go_goroutines", "go_memstats_alloc"}) {
		t.Errorf("filtered = %v, want [go_goroutines go_memstats_alloc]", filtered)
	}

	// Limit caps the result.
	limited, err := c.MetricNames(context.Background(), "go", 1)
	if err != nil {
		t.Fatalf("MetricNames: %v", err)
	}
	if len(limited) != 1 || limited[0] != "go_goroutines" {
		t.Errorf("limited = %v, want [go_goroutines]", limited)
	}
}

func TestLabelNamesDecodesData(t *testing.T) {
	var gotMatch string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMatch = r.URL.Query().Get("match[]")
		_, _ = w.Write([]byte(`{"status":"success","data":["__name__","instance","job"]}`))
	}))
	defer srv.Close()

	names, err := NewForTest(srv.URL, "", nil).LabelNames(context.Background(), "up")
	if err != nil {
		t.Fatalf("LabelNames: %v", err)
	}
	if gotMatch != "up" {
		t.Errorf("match[] = %q, want up", gotMatch)
	}
	if !reflect.DeepEqual(names, []string{"__name__", "instance", "job"}) {
		t.Errorf("names = %v", names)
	}
}

func TestLabelValuesDecodesData(t *testing.T) {
	for _, label := range []string{"job", "U__6a_ob"} {
		t.Run(label, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if want := "/api/v1/label/" + label + "/values"; r.URL.Path != want {
					t.Errorf("path = %q, want %q", r.URL.Path, want)
				}
				if got := r.URL.Query().Get("match[]"); got != "up" {
					t.Errorf("match[] = %q, want up", got)
				}
				_, _ = w.Write([]byte(`{"status":"success","data":["node","prometheus"]}`))
			}))
			defer srv.Close()
			values, err := NewForTest(srv.URL, "", nil).LabelValues(context.Background(), label, "up")
			if err != nil || !reflect.DeepEqual(values, []string{"node", "prometheus"}) {
				t.Fatalf("LabelValues = %v, %v; want [node prometheus], nil", values, err)
			}
		})
	}
}

func TestLabelValuesRequestPath(t *testing.T) {
	for _, tc := range []struct{ label, segment, buildData string }{
		{"app.kubernetes.io/name", "U__app_2e_kubernetes_2e_io_2f_name", `{"version":"3.0.1"}`},
		{"service🚀", "service🚀", `{"version":"3.0.1"}`},
		{"U__service_tier🚀", "U__service_tier🚀", `{"version":"3.0.1"}`},
		{"U__service_00061_🚀", "U__service_00061_🚀", `{"version":"3.0.1"}`},
		{"service\U00100000", "service\U00100000", `{"version":"3.1.0"}`},
		{"service\U00100000", "service\U00100000", `{"version":"3.5.0"}`},
		{"U__service_tier\U00100000", "U__service_tier\U00100000", `{"version":"3.5.0"}`},
		{"service界", "U__service_754c_", `{"version":"3.0.1"}`},
		{"service🚀", "U__service_1f680_", `{"version":"3.1.0"}`},
		{"service🚀", "service🚀", `{"application":"Mimir","version":"3.0.1"}`},
		{"service🚀", "service🚀", `{"version":"development"}`},
		{"app.kubernetes.io.name", "U__app_2e_kubernetes_2e_io_2e_name", `{"version":"3.5.0"}`},
		{"service.tier", "service.tier", `{"version":"development"}`},
		{"service-tier", "service-tier", `{"application":"Mimir","version":"3.0.0"}`},
		{"service.tier", "service.tier", ""},
		{"service-tier", "service-tier", ""},
		{".", "U___2e_", ""},
		{"..", "U___2e__2e_", ""},
		{"service/tier", "U__service_2f_tier", ""},
		{"service/🚀", "U__service_2f__1f680_", ""},
		{"U__6a__", "U__6a__", `{"version":"3.0.0"}`},
		{"U__6a__", "U__U____6a____", `{"version":"3.0.1"}`},
		{"U__6a__", "U__U____6a____", `{"version":"3.5.0"}`},
		{"U__service_1f680_", "U__service_1f680_", `{"version":"3.0.1"}`},
		{"U__service_1f680_", "U__U____service__1f680__", `{"version":"3.5.0"}`},
		// VictoriaMetrics v1.122.0 reports a compatibility version without an application name.
		{"service.tier", "service.tier", `{"version":"2.24.0"}`},
		{"service-tier", "service-tier", `{"version":"2.24.0"}`},
	} {
		t.Run(tc.label, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/api/v1/status/buildinfo", func(w http.ResponseWriter, _ *http.Request) {
				if tc.buildData == "" {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				_, _ = fmt.Fprintf(w, `{"status":"success","data":%s}`, tc.buildData)
			})
			mux.HandleFunc("/api/v1/label/"+tc.segment+"/values", func(w http.ResponseWriter, r *http.Request) {
				if got := r.URL.Query().Get("match[]"); got != "workload_info" {
					t.Errorf("match[] = %q, want workload_info", got)
				}
				_, _ = w.Write([]byte(`{"status":"success","data":["checkout"]}`))
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()
			values, err := NewForTest(srv.URL, "", nil).LabelValues(context.Background(), tc.label, "workload_info")
			if err != nil || !reflect.DeepEqual(values, []string{"checkout"}) {
				t.Fatalf("LabelValues = %v, %v; want [checkout], nil", values, err)
			}
		})
	}
}

func TestLabelValuesAmbiguousNameRequiresKnownDecoder(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/status/buildinfo", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	mux.HandleFunc("/api/v1/label/", func(w http.ResponseWriter, _ *http.Request) {
		t.Error("sent an ambiguous lookup without knowing the decoder")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	for _, label := range []string{"U__6a__", "U__service.tier", "service/\U00100000"} {
		_, err := NewForTest(srv.URL, "", nil).LabelValues(context.Background(), label, "workload_info")
		if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("cannot safely look up label %q", label)) {
			t.Errorf("expected a compatibility error for %q, got %v", label, err)
		}
	}
}

func TestLabelValuesRejectsUnsupportedEncoding(t *testing.T) {
	for _, tc := range []struct {
		version, wantError string
		labels             []string
	}{
		{"3.0.0", "requires Prometheus 3.0.1", []string{"app.kubernetes.io/name", ".", ".."}},
		{"3.0.1", "cannot decode", []string{"service/🚀", "U__service🚀", "U__service__00061__🚀"}},
		{"3.5.0", "cannot decode", []string{"service/\U00100000", "U__service\U00100000"}},
	} {
		t.Run(tc.version, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/api/v1/status/buildinfo", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprintf(w, `{"status":"success","data":{"version":%q}}`, tc.version)
			})
			mux.HandleFunc("/api/v1/label/", func(w http.ResponseWriter, _ *http.Request) {
				t.Error("sent a label lookup the server cannot decode")
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()
			for _, label := range tc.labels {
				_, err := NewForTest(srv.URL, "", nil).LabelValues(context.Background(), label, "workload_info")
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Errorf("label %q: expected error containing %q, got %v", label, tc.wantError, err)
				}
			}
		})
	}
}

func TestQueryRangePassthrough(t *testing.T) {
	const promResp = `{"status":"success","data":{"resultType":"matrix","result":[]}}`
	var gotPath string
	var gotParams map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		q := r.URL.Query()
		gotParams = map[string]string{
			"query": q.Get("query"),
			"start": q.Get("start"),
			"end":   q.Get("end"),
			"step":  q.Get("step"),
		}
		_, _ = w.Write([]byte(promResp))
	}))
	defer srv.Close()

	body, err := NewForTest(srv.URL, "admin:pass", nil).QueryRange(context.Background(), "up", "1", "2", "15")
	if err != nil {
		t.Fatalf("QueryRange: %v", err)
	}
	if string(body) != promResp {
		t.Errorf("body not proxied verbatim: %s", body)
	}
	if gotPath != "/api/v1/query_range" {
		t.Errorf("path = %q", gotPath)
	}
	want := map[string]string{"query": "up", "start": "1", "end": "2", "step": "15"}
	if !reflect.DeepEqual(gotParams, want) {
		t.Errorf("params = %v, want %v", gotParams, want)
	}
}

func TestQueryPassthrough(t *testing.T) {
	const promResp = `{"status":"success","data":{"resultType":"vector","result":[]}}`
	var gotPath, gotTime string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotTime = r.URL.Query().Get("time")
		_, _ = w.Write([]byte(promResp))
	}))
	defer srv.Close()

	body, err := NewForTest(srv.URL, "", nil).Query(context.Background(), "up", "12345")
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if string(body) != promResp {
		t.Errorf("body = %s", body)
	}
	if gotPath != "/api/v1/query" {
		t.Errorf("path = %q", gotPath)
	}
	if gotTime != "12345" {
		t.Errorf("time = %q, want 12345", gotTime)
	}
}

// TestQueryRangeBatch exercises the fan-out path end to end: valid queries return
// their bodies, an erroring query yields a per-result error while the others
// succeed, and every input query produces exactly one result (concurrency drops
// nothing).
func TestQueryRangeBatch(t *testing.T) {
	const promResp = `{"status":"success","data":{"resultType":"matrix","result":[]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The "bad" query is rejected by Prometheus with a 400.
		if r.URL.Query().Get("query") == "bad" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"status":"error","errorType":"bad_data","error":"parse error"}`))
			return
		}
		_, _ = w.Write([]byte(promResp))
	}))
	defer srv.Close()

	c := NewForTest(srv.URL, "", nil)
	queries := []BatchQuery{
		{ID: "1", Query: "up"},
		{ID: "2", Query: "bad"},
		{ID: "3", Query: "rate(node_cpu_seconds_total[5m])"},
	}
	results := c.QueryRangeBatch(context.Background(), "1", "2", "15", queries)
	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(results))
	}

	byID := map[string]BatchResult{}
	for _, r := range results {
		byID[r.ID] = r
	}
	if r := byID["1"]; r.Err != nil || string(r.Body) != promResp {
		t.Errorf("1 = %+v, want success with prom body", r)
	}
	if r := byID["3"]; r.Err != nil || string(r.Body) != promResp {
		t.Errorf("3 = %+v, want success with prom body", r)
	}
	if r := byID["2"]; r.Err == nil {
		t.Errorf("2 expected a per-result error, got nil (body=%s)", r.Body)
	}
}

// An upstream proxy may reject the request line before Prometheus sees a valid query.
func TestQueryRangeBatchLongQuery(t *testing.T) {
	const promResp = `{"status":"success","data":{"resultType":"matrix","result":[]}}`
	longQuery := `up{instance=~"` + strings.Repeat("node-0000|", 900) + `node-0899",job="a+b&c"}`
	var shortGET, rejectedGET, longPOST atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.RequestURI) > 8190 {
			rejectedGET.Add(1)
			w.Header().Set("Content-Length", "128")
			w.WriteHeader(http.StatusRequestURITooLong)
			return
		}
		if r.URL.Path != "/prometheus/api/v1/query_range" || r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("unexpected upstream path or authorization")
		}
		switch r.Method {
		case http.MethodGet:
			shortGET.Add(1)
			if got := r.URL.Query().Get("query"); got != "up" {
				t.Errorf("unexpected short query %q", got)
			}
		case http.MethodPost:
			longPOST.Add(1)
			if r.URL.RawQuery != "" || r.PostFormValue("query") != longQuery ||
				r.PostFormValue("start") != "0" || r.PostFormValue("end") != "1" || r.PostFormValue("step") != "1" {
				t.Error("range parameters did not survive the form POST")
			}
		default:
			t.Errorf("unexpected upstream method %s", r.Method)
		}
		_, _ = w.Write([]byte(promResp))
	}))
	defer srv.Close()

	client := NewForTest(srv.URL+"/prometheus", "test-token", nil)
	queries := []BatchQuery{{ID: "short", Query: "up"}, {ID: "long", Query: longQuery}}
	for i, result := range client.QueryRangeBatch(context.Background(), "0", "1", "1", queries) {
		if result.ID != queries[i].ID || result.Err != nil || string(result.Body) != promResp {
			t.Errorf("batch item %d: got id=%q err=%v body=%s", i, result.ID, result.Err, result.Body)
		}
	}
	if shortGET.Load() != 1 || rejectedGET.Load() != 1 || longPOST.Load() != 1 {
		t.Errorf("upstream requests: short GET=%d, oversized GET=%d, form POST=%d", shortGET.Load(), rejectedGET.Load(), longPOST.Load())
	}
}

func TestInstantQueryFormFallback(t *testing.T) {
	const query = `up{job="a+b&c"}`
	const response = `{"status":"success","data":{"resultType":"vector","result":[]}}`
	for _, ts := range []string{"", "123.5"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				w.WriteHeader(http.StatusRequestURITooLong)
				return
			}
			if r.Method != http.MethodPost || r.URL.Path != "/api/v1/query" || r.URL.RawQuery != "" ||
				r.PostFormValue("query") != query || r.PostFormValue("time") != ts || r.PostForm.Has("time") != (ts != "") {
				t.Errorf("unexpected instant query retry: %s %s %v", r.Method, r.URL, r.PostForm)
			}
			_, _ = w.Write([]byte(response))
		}))
		body, err := NewForTest(srv.URL, "", nil).Query(context.Background(), query, ts)
		srv.Close()
		if err != nil || string(body) != response {
			t.Fatalf("time %q: got %s, %v", ts, body, err)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestQueryFallbackSharesDeadline(t *testing.T) {
	const (
		getDelay    = 29 * time.Second
		queryBudget = 30 * time.Second
	)
	for _, path := range []string{instantQueryPath, queryRangePath} {
		t.Run(path, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				client := NewForTest("http://prometheus.test", "", nil)
				var methods []string
				client.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
					methods = append(methods, r.Method)
					if r.Method == http.MethodGet {
						time.Sleep(getDelay)
						return &http.Response{StatusCode: http.StatusRequestURITooLong, Body: http.NoBody}, nil
					}
					if r.Method != http.MethodPost || r.URL.Path != path || r.PostFormValue("query") != "up" {
						t.Fatalf("unexpected retry: %s %s %v", r.Method, r.URL, r.PostForm)
					}
					if path == instantQueryPath && r.PostFormValue("time") != "123.5" {
						t.Fatalf("instant evaluation time was lost: %v", r.PostForm)
					}
					<-r.Context().Done()
					return nil, r.Context().Err()
				})
				var err error
				if path == instantQueryPath {
					_, err = client.Query(context.Background(), "up", "123.5")
				} else {
					_, err = client.QueryRange(context.Background(), "up", "0", "1", "1")
				}
				if elapsed := time.Since(start); !errors.Is(err, context.DeadlineExceeded) || elapsed != queryBudget || !reflect.DeepEqual(methods, []string{"GET", "POST"}) {
					t.Fatalf("attempts %v finished after %v with %v, want GET then POST with a deadline error after %v", methods, elapsed, err, queryBudget)
				}
			})
		})
	}
}

func TestQueryRangeSameHostRedirect(t *testing.T) {
	const query = `up{job="a+b&c"}`
	var mu sync.Mutex
	var attempts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		attempts = append(attempts, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if r.URL.Path == "/prom/api/v1/query_range" {
			u := *r.URL
			u.Path += "/"
			http.Redirect(w, r, u.String(), http.StatusPermanentRedirect)
			return
		}
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusRequestURITooLong)
			return
		}
		if r.PostFormValue("query") != query || r.PostFormValue("step") != "1" || r.Header.Get("Authorization") != "Bearer token" {
			t.Error("redirected POST lost its form or authorization")
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	body, err := NewForTest(srv.URL+"/prom/", "token", nil).QueryRange(context.Background(), query, "0", "1", "1")
	if err != nil || string(body) != "ok" {
		t.Fatalf("got %q, %v", body, err)
	}
	want := []string{"GET /prom/api/v1/query_range", "GET /prom/api/v1/query_range/", "POST /prom/api/v1/query_range", "POST /prom/api/v1/query_range/"}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(attempts, want) {
		t.Fatalf("attempts = %v, want %v", attempts, want)
	}
}

func TestQueryRejectsBaseURLQueryAndFragment(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("invalid base URL sent a request") }))
	defer srv.Close()
	for _, suffix := range []string{"/prom?tenant=x", "/prom#section", "/prom?", "/prom#"} {
		client := NewForTest(srv.URL+suffix, "token", nil)
		if _, err := client.Query(context.Background(), "up", ""); err == nil || !strings.Contains(err.Error(), "base URL") {
			t.Errorf("instant query with %q: %v", suffix, err)
		}
		if _, err := client.QueryRange(context.Background(), "up", "0", "1", "1"); err == nil || !strings.Contains(err.Error(), "base URL") {
			t.Errorf("range query with %q: %v", suffix, err)
		}
	}
}

func TestQueryFallbackRedirectDestination(t *testing.T) {
	for _, tc := range []struct {
		name, base, location string
		follow               bool
	}{
		{"hostname case", "https://METRICS.example", "https://metrics.example/query", true},
		{"default HTTPS port", "https://metrics.example:443", "https://metrics.example/query", true},
		{"default HTTP port", "http://metrics.example", "http://metrics.example:80/query", true},
		{"TLS upgrade", "http://metrics.example", "https://metrics.example/query", true},
		{"TLS downgrade", "https://metrics.example", "http://metrics.example/query", false},
		{"different DNS labels", "https://σ.example", "https://ς.example/query", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := NewForTest(tc.base, "token", nil)
			client.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.Method == http.MethodGet {
					return &http.Response{StatusCode: http.StatusRequestURITooLong, Body: http.NoBody}, nil
				}
				if r.URL.Path == "/api/v1/query" {
					return &http.Response{StatusCode: http.StatusPermanentRedirect, Header: http.Header{"Location": {tc.location}}, Body: http.NoBody}, nil
				}
				if r.Method != http.MethodPost || r.PostFormValue("query") != "up" || r.Header.Get("Authorization") != "Bearer token" {
					t.Error("redirected request lost its POST method, form, or authorization")
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ok"))}, nil
			})
			body, err := client.Query(context.Background(), "up", "")
			if tc.follow {
				if err != nil || string(body) != "ok" {
					t.Fatalf("redirect should succeed, got %q, %v", body, err)
				}
			} else if StatusCode(err) != http.StatusPermanentRedirect {
				t.Fatalf("redirect should stop at HTTP 308, got %q, %v", body, err)
			}
		})
	}
}

func TestQueryFallbackFailureClassification(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusBadRequest, http.StatusUnprocessableEntity} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/prom#etheus/api/v1/query" {
					t.Errorf("escaped base path was lost: %q", r.URL.Path)
				}
				if r.Method == http.MethodGet {
					w.WriteHeader(http.StatusRequestURITooLong)
					return
				}
				if status == http.StatusUnauthorized || status == http.StatusForbidden {
					w.Header().Set("Content-Length", "128")
					w.WriteHeader(status)
					return
				}
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"status":"error","errorType":"bad_data","error":"invalid expression"}`))
			}))
			defer srv.Close()
			_, err := NewForTest(srv.URL+"/prom%23etheus", "", nil).Query(context.Background(), "up", "")
			if StatusCode(err) != status || !strings.Contains(err.Error(), "HTTP 414") {
				t.Fatalf("wanted status %d and original HTTP 414, got %v", status, err)
			}
			if status == http.StatusUnauthorized || status == http.StatusForbidden {
				if !errors.Is(err, io.ErrUnexpectedEOF) || QueryError(err) != nil {
					t.Fatalf("wanted truncated credential rejection, got %v", err)
				}
			} else if queryErr := QueryError(err); queryErr == nil || !strings.Contains(queryErr.Error(), "HTTP 414") || !strings.Contains(queryErr.Error(), "invalid expression") {
				t.Fatalf("wanted query rejection with the original HTTP 414, got %v", queryErr)
			}
		})
	}
}

func TestQueryRangeFallbackStopsCrossHostRedirects(t *testing.T) {
	redirectTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("redirect target received a %s request", r.Method)
		w.WriteHeader(http.StatusOK)
	}))
	defer redirectTarget.Close()

	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			var posts atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					w.WriteHeader(http.StatusRequestURITooLong)
					return
				}
				if r.Method == http.MethodPost {
					posts.Add(1)
				}
				w.Header().Set("Location", redirectTarget.URL)
				w.WriteHeader(status)
			}))
			defer srv.Close()

			client := NewForTest(srv.URL, "", nil)
			if _, err := client.QueryRange(context.Background(), "up", "1", "2", "15"); StatusCode(err) != status || !strings.Contains(err.Error(), "414") {
				t.Errorf("expected the fallback redirect status %d, got %v", status, err)
			}
			if got := posts.Load(); got != 1 {
				t.Errorf("expected one form POST, got %d", got)
			}
		})
	}
}

func TestQueryRangeBatchEmpty(t *testing.T) {
	c := NewForTest("http://example.invalid", "", nil)
	if got := c.QueryRangeBatch(context.Background(), "1", "2", "15", nil); len(got) != 0 {
		t.Errorf("empty batch = %v, want no results", got)
	}
}

// TestQueryRangeBatchConcurrencyKeepsAllResults fans out more queries than the
// concurrency cap and asserts every query produces exactly one ordered result.
func TestQueryRangeBatchConcurrencyKeepsAllResults(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Query().Get("query")] = true
		mu.Unlock()
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[]}}`))
	}))
	defer srv.Close()

	c := NewForTest(srv.URL, "", nil)
	const n = 25 // > batchConcurrency (8)
	queries := make([]BatchQuery, n)
	for i := 0; i < n; i++ {
		id := "q" + itoa(i)
		queries[i] = BatchQuery{ID: id, Query: id}
	}
	results := c.QueryRangeBatch(context.Background(), "1", "2", "15", queries)
	if len(results) != n {
		t.Fatalf("expected %d results, got %d", n, len(results))
	}
	gotIDs := make([]string, len(results))
	for i, r := range results {
		if r.Err != nil {
			t.Errorf("result %d errored: %v", i, r.Err)
		}
		gotIDs[i] = r.ID
	}
	wantIDs := make([]string, n)
	for i := range queries {
		wantIDs[i] = queries[i].ID
	}
	if !reflect.DeepEqual(gotIDs, wantIDs) {
		t.Errorf("result order mismatch: got %v, want %v", gotIDs, wantIDs)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != n {
		uniq := make([]string, 0, len(seen))
		for k := range seen {
			uniq = append(uniq, k)
		}
		sort.Strings(uniq)
		t.Errorf("expected %d distinct queries reaching server, got %d: %v", n, len(seen), uniq)
	}
}

func TestMetadataPassthrough(t *testing.T) {
	const resp = `{"status":"success","data":{"up":[{"type":"gauge","help":"up","unit":""}]}}`
	var gotMetric string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMetric = r.URL.Query().Get("metric")
		_, _ = w.Write([]byte(resp))
	}))
	defer srv.Close()

	body, err := NewForTest(srv.URL, "", nil).Metadata(context.Background(), "up")
	if err != nil {
		t.Fatalf("Metadata: %v", err)
	}
	if string(body) != resp {
		t.Errorf("body = %s", body)
	}
	if gotMetric != "up" {
		t.Errorf("metric = %q, want up", gotMetric)
	}
}

// TestQueryRangeBatchIsolatesInvalidJSONBody verifies that a 200 OK upstream
// response containing non-JSON, truncated JSON, whitespace, an empty body, or
// non-object JSON (null, scalar, array) is reported as a per-query error with
// Body == nil rather than leaving invalid or non-object bytes in BatchResult.Body.
func TestQueryRangeBatchIsolatesInvalidJSONBody(t *testing.T) {
	const okPayload = `{"status":"success","data":{"resultType":"matrix","result":[]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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

	c := NewForTest(srv.URL, "", nil)
	results := c.QueryRangeBatch(context.Background(), "1", "2", "15", []BatchQuery{
		{ID: "q_ok", Query: "ok"},
		{ID: "q_ok_ws", Query: "ok_ws"},
		{ID: "q_html", Query: "html"},
		{ID: "q_empty", Query: "empty"},
		{ID: "q_ws", Query: "whitespace"},
		{ID: "q_trunc", Query: "truncated"},
		{ID: "q_null", Query: "null"},
		{ID: "q_number", Query: "number"},
		{ID: "q_array", Query: "array"},
		{ID: "q_string", Query: "string"},
		{ID: "q_leading_ff", Query: "leading_ff"},
		{ID: "q_trailing_ff", Query: "trailing_ff"},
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

// itoa is a tiny dependency-free int->string helper for test query IDs.
func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [20]byte
	pos := len(b)
	for i > 0 {
		pos--
		b[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(b[pos:])
}

func TestNewSafeHTTPClientSSRF(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","data":{"version":"2.51.0","revision":"abc"}}`))
	}))
	defer srv.Close()

	// New uses NewSafeHTTPClientWithAllowPrivate with allowPrivate=false,
	// which forbids loopback destinations.
	c := New(srv.URL, "", nil)
	_, err := c.Health(context.Background())
	if err == nil {
		t.Fatal("expected request to loopback server via New to fail due to SSRF protection, but got nil error")
	}
}

func TestNormalizeBaseURL(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"http://example.com:9090", "http://example.com:9090"},
		{"http://example.com:9090/", "http://example.com:9090"},
		{"http://example.com:9090/sub/path/", "http://example.com:9090/sub/path"},
		{"https://alice:secret@example.com/sub", "https://example.com/sub"},
		{"http://example.com:9090/team%2Fmetrics/", "http://example.com:9090/team%2Fmetrics"},
		{"  https://prometheus.internal.net/api/v1  ", "https://prometheus.internal.net/api/v1"},
	}
	for _, tc := range cases {
		c := NewForTest(tc.input, "", nil)
		if c.BaseURL() != tc.want {
			t.Errorf("BaseURL(%q) = %q, want %q", tc.input, c.BaseURL(), tc.want)
		}
	}
	for _, bad := range []string{
		"http://example.com:9090/sub?foo=bar",
		"http://example.com:9090/sub?",
		"http://example.com:9090/#/dashboard",
	} {
		c := NewForTest(bad, "", nil)
		if c.baseURLErr == nil {
			t.Errorf("expected baseURLErr for %q, got nil", bad)
		}
	}
}
