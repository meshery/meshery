package grafana

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/models/telemetry"
	"github.com/meshery/meshkit/logger"
)

// defaultTimeout bounds every outbound call to Grafana so a slow or unreachable
// instance can never hang a Meshery request indefinitely.
const defaultTimeout = 30 * time.Second

const boardSearchPath = "/api/search"

// ErrResponseTooLarge identifies an upstream response that cannot be returned intact.
var ErrResponseTooLarge = telemetry.ErrResponseTooLarge

// Client is a minimal, dependency-light Grafana HTTP API client. A Client is
// scoped to a single Grafana instance + credential and is safe for concurrent
// use.
type Client struct {
	baseURL      string
	authHeader   string
	httpClient   *http.Client
	log          logger.Handler
	requestSlots chan struct{}
}

// New builds a Client for the given Grafana base URL and secret.
// It uses an SSRF-safe HTTP client that blocks private/loopback destinations.
//
// The secret is interpreted the same way the connection wizard captures it:
//   - "username:password" (contains a colon) -> HTTP Basic auth
//   - any other non-empty value             -> Bearer token (API key / service-account token)
//   - empty                                  -> no auth (anonymous Grafana)
func New(baseURL, secret string, log logger.Handler) *Client {
	return newClient(baseURL, secret, log, false)
}

// NewForTest builds a Client for testing against local httptest servers,
// bypassing loopback address restrictions. It must not be called from
// production code; use New instead.
func NewForTest(baseURL, secret string, log logger.Handler) *Client {
	return newClient(baseURL, secret, log, true)
}

func newClient(baseURL, secret string, log logger.Handler, allowPrivate bool) *Client {
	return &Client{
		baseURL:    telemetry.NormalizeBaseURL(baseURL),
		authHeader: authHeader(secret),
		httpClient: utils.NewSafeHTTPClientWithAllowPrivate(defaultTimeout, allowPrivate),
		log:        log,
	}
}

func authHeader(secret string) string {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return ""
	}
	if strings.Contains(secret, ":") {
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(secret))
	}
	return "Bearer " + secret
}

// BaseURL returns the normalized Grafana base URL.
func (c *Client) BaseURL() string { return c.baseURL }

// apiError is returned by do for non-2xx Grafana responses. It carries the
// status code so callers can react to specific conditions (e.g. a 404 when a
// datasource reference turns out to be a name rather than a uid).
type apiError struct {
	StatusCode int
	Method     string
	Path       string
	Body       string
	Cause      error
}

func (e *apiError) Error() string {
	return fmt.Sprintf("grafana: %s %s returned %d: %s", e.Method, e.Path, e.StatusCode, e.Body)
}

func (e *apiError) Unwrap() error { return e.Cause }

// DatasourceNotFoundError indicates a panel referenced a datasource the Grafana
// instance could not resolve — typically a name or stale uid carried by a
// provisioned dashboard, or a datasource the credential is not allowed to see.
// It is distinct from a generic API error so callers can explain it precisely.
//
// Available lists the datasources Grafana actually returned ("name (uid=...)"),
// so the user can immediately see whether Ref is missing entirely (dangling
// reference) or the list came back empty (credential can't read datasources).
type DatasourceNotFoundError struct {
	Ref       string
	Available []string
}

func (e *DatasourceNotFoundError) Error() string {
	if len(e.Available) == 0 {
		return fmt.Sprintf("grafana: datasource %q was not found, and no datasources were listable — the credential may lack permission to read datasources", e.Ref)
	}
	return fmt.Sprintf("grafana: datasource %q was not found; available datasources: %s", e.Ref, strings.Join(e.Available, ", "))
}

// StatusCode returns the HTTP status carried by a Grafana API error, or 0 when
// err is not one. It lets callers classify failures (auth vs not-found vs ...)
// without depending on the unexported error type.
func StatusCode(err error) int {
	var apiErr *apiError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode
	}
	return 0
}

// do issues a request against the Grafana API and returns the response body.
// Non-2xx responses are surfaced as *apiError carrying the status and a trimmed body.
func (c *Client) do(ctx context.Context, method, path string, query url.Values, responseLimit int) ([]byte, error) {
	if c.baseURL == "" {
		return nil, fmt.Errorf("grafana: empty base URL")
	}
	if c.requestSlots != nil {
		select {
		case c.requestSlots <- struct{}{}:
			defer func() { <-c.requestSlots }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	u := c.baseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, nil)
	if err != nil {
		return nil, fmt.Errorf("grafana: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if c.authHeader != "" {
		req.Header.Set("Authorization", c.authHeader)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("grafana: request to %s failed: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	failed := resp.StatusCode < 200 || resp.StatusCode >= 300
	if failed {
		// An upstream diagnostic is separate from the successful search pages.
		responseLimit = telemetry.MaxResponseSize
	}
	body, err := telemetry.ReadBodyLimit(resp.Body, responseLimit)
	if errors.Is(err, ErrResponseTooLarge) {
		if failed {
			return nil, &apiError{StatusCode: resp.StatusCode, Method: method, Path: path, Body: ErrResponseTooLarge.Error(), Cause: ErrResponseTooLarge}
		}
		if path == boardSearchPath {
			return nil, fmt.Errorf("grafana: %w from %s; narrow the dashboard name filter", ErrResponseTooLarge, path)
		}
		return nil, fmt.Errorf("grafana: %w from %s; reduce the query time range or number of series", ErrResponseTooLarge, path)
	}
	if err != nil {
		return nil, fmt.Errorf("grafana: read response from %s: %w", path, err)
	}
	if failed {
		return nil, &apiError{
			StatusCode: resp.StatusCode,
			Method:     method,
			Path:       path,
			Body:       strings.TrimSpace(string(body)),
		}
	}
	return body, nil
}

// Health verifies the instance is reachable and returns its reported version
// and database status. A nil error means the instance answered successfully.
func (c *Client) Health(ctx context.Context) (*HealthInfo, error) {
	body, err := c.do(ctx, http.MethodGet, "/api/health", nil, telemetry.MaxResponseSize)
	if err != nil {
		return nil, err
	}
	var info HealthInfo
	if err := json.Unmarshal(body, &info); err != nil {
		// Reachable, but the body wasn't the expected shape — report reachable
		// with an unknown version rather than failing the ping.
		return &HealthInfo{}, nil
	}
	return &info, nil
}

// SearchBoards lists dashboards, optionally filtered by a free-text query.
func (c *Client) SearchBoards(ctx context.Context, query string) ([]BoardSummary, error) {
	q := url.Values{}
	q.Set("type", "dash-db")
	const pageSize = 5000
	q.Set("limit", strconv.Itoa(pageSize))
	if strings.TrimSpace(query) != "" {
		q.Set("query", query)
	}
	// Keep the original request deadline and response budget across pages.
	ctx, cancel := context.WithTimeout(ctx, defaultTimeout)
	defer cancel()
	remaining := telemetry.MaxResponseSize
	boards := make([]BoardSummary, 0)
	seen := make(map[string]struct{})
	for page := 1; ; page++ {
		q.Set("page", strconv.Itoa(page))
		body, err := c.do(ctx, http.MethodGet, boardSearchPath, q, remaining)
		if err != nil {
			return nil, err
		}
		remaining -= len(body)
		var hits []rawSearchHit
		if err := json.Unmarshal(body, &hits); err != nil {
			return nil, fmt.Errorf("grafana: decode search response: %w", err)
		}
		for _, h := range hits {
			if h.Type != "" && h.Type != "dash-db" {
				continue
			}
			if _, exists := seen[h.UID]; exists {
				continue
			}
			seen[h.UID] = struct{}{}
			boards = append(boards, BoardSummary{
				UID:   h.UID,
				Title: h.Title,
				URL:   h.URL,
				Tags:  h.Tags,
			})
		}
		if len(hits) < pageSize {
			return boards, nil
		}
	}
}

// GetBoard fetches a single dashboard by UID and normalizes it to a Board.
func (c *Client) GetBoard(ctx context.Context, uid string) (*Board, error) {
	if strings.TrimSpace(uid) == "" {
		return nil, fmt.Errorf("grafana: empty board uid")
	}
	body, err := c.do(ctx, http.MethodGet, "/api/dashboards/uid/"+url.PathEscape(uid), nil, telemetry.MaxResponseSize)
	if err != nil {
		return nil, err
	}
	var raw rawDashboardResponse
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("grafana: decode dashboard response: %w", err)
	}
	return normalizeBoard(raw.Dashboard), nil
}

// ListDatasources returns the datasources configured in the Grafana instance.
func (c *Client) ListDatasources(ctx context.Context) ([]Datasource, error) {
	body, err := c.do(ctx, http.MethodGet, "/api/datasources", nil, telemetry.MaxResponseSize)
	if err != nil {
		return nil, err
	}
	var ds []Datasource
	if err := json.Unmarshal(body, &ds); err != nil {
		return nil, fmt.Errorf("grafana: decode datasources response: %w", err)
	}
	return ds, nil
}

// QueryRange proxies a Prometheus-style range query through Grafana's datasource
// proxy and returns the raw Prometheus response body verbatim, so the UI can
// render it without the server reshaping time-series data.
//
// dsRef accepts a datasource UID or name. params carries the Prometheus
// query_range parameters (query, start, end, step).
func (c *Client) QueryRange(ctx context.Context, dsRef string, params url.Values) ([]byte, error) {
	return c.queryRangeWith(ctx, dsRef, params, func() ([]Datasource, error) {
		return c.ListDatasources(ctx)
	})
}

// retryResolvedQueryRange resolves a datasource reference that returned 404 by
// name against sources and retries the range query once against the resolved
// UID. When the resolved UID exists and the retry fails with anything other
// than a plain 404 (such as a 400 PromQL error, 401/403 auth failure, 5xx
// upstream error, oversized response, or transport/context error), that real
// error is returned instead of being masked as DatasourceNotFoundError.
func (c *Client) retryResolvedQueryRange(ctx context.Context, dsRef string, params url.Values, sources []Datasource, listErr error) ([]byte, error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if errors.Is(listErr, ErrResponseTooLarge) {
		return nil, listErr
	}
	if uid := datasourceUIDByName(sources, dsRef); uid != "" && uid != dsRef {
		body, retryErr := c.queryRangeByUID(ctx, uid, params)
		if retryErr == nil || errors.Is(retryErr, ErrResponseTooLarge) || StatusCode(retryErr) != http.StatusNotFound {
			return body, retryErr
		}
	}
	// Still unresolved. Surface a typed error naming the reference and what
	// datasources are actually available, so the user can see precisely why.
	return nil, &DatasourceNotFoundError{Ref: dsRef, Available: datasourceIdentifiers(sources)}
}

func (c *Client) queryRangeByUID(ctx context.Context, uid string, params url.Values) ([]byte, error) {
	path := "/api/datasources/proxy/uid/" + url.PathEscape(uid) + "/api/v1/query_range"
	return c.do(ctx, http.MethodGet, path, params, telemetry.MaxResponseSize)
}

// batchConcurrency limits concurrent requests to Grafana per batch, including
// discovery and retries. Queries waiting for a shared lookup hold no slot.
const batchConcurrency = 8

// BatchQuery is a single resolved query within a batch. ID is an opaque,
// caller-chosen key (e.g. "<panelID>:<refID>") echoed back on the matching
// result; DS is the datasource reference (uid or name); Query is the resolved
// PromQL expression.
type BatchQuery struct {
	ID    string
	DS    string
	Query string
}

// BatchResult carries the outcome of one BatchQuery. ID matches the input query.
// Exactly one of Body (the raw Prometheus query_range JSON, unmodified) or Err
// (a per-query failure) is set.
type BatchResult struct {
	ID   string
	Body json.RawMessage
	Err  error
}

// QueryRangeBatch runs many Prometheus range queries against this Grafana
// instance concurrently and returns one result per input query, in input order.
//
// Each result carries its own error. Each query tries its reference as a UID
// without waiting for discovery. Only a 404 within the response size limit
// triggers name resolution. These fallbacks share one datasource list lookup.
// If the caller's context has ended when discovery finishes, the context error
// takes precedence over the lookup result, including an oversized list error.
//
// start, end and step are the shared Prometheus query_range window for the batch.
func (c *Client) QueryRangeBatch(ctx context.Context, start, end, step string, queries []BatchQuery) []BatchResult {
	results := make([]BatchResult, len(queries))
	if len(queries) == 0 {
		return results
	}

	batchClient := *c
	batchClient.requestSlots = make(chan struct{}, batchConcurrency)

	listSources := sync.OnceValues(func() ([]Datasource, error) {
		return batchClient.ListDatasources(ctx)
	})

	var wg sync.WaitGroup
	for i, q := range queries {
		wg.Add(1)
		go func(i int, q BatchQuery) {
			defer wg.Done()
			params := url.Values{
				"query": {q.Query},
				"start": {start},
				"end":   {end},
				"step":  {step},
			}
			body, err := batchClient.queryRangeWith(ctx, q.DS, params, listSources)
			if err == nil && !telemetry.IsJSONObject(body) {
				body = nil
				err = fmt.Errorf("grafana: invalid JSON object response from datasource query")
			}
			results[i] = BatchResult{ID: q.ID, Body: body, Err: err}
		}(i, q)
	}
	wg.Wait()
	return results
}

// queryRangeWith tries the reference as a UID before resolving it by name.
func (c *Client) queryRangeWith(ctx context.Context, dsRef string, params url.Values, listSources func() ([]Datasource, error)) ([]byte, error) {
	if strings.TrimSpace(dsRef) == "" {
		return nil, fmt.Errorf("grafana: empty datasource uid")
	}
	body, err := c.queryRangeByUID(ctx, dsRef, params)
	if err == nil {
		return body, nil
	}
	var apiErr *apiError
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound && !errors.Is(err, ErrResponseTooLarge) {
		sources, listErr := listSources()
		return c.retryResolvedQueryRange(ctx, dsRef, params, sources, listErr)
	}
	return nil, err
}

// datasourceUIDByName maps a datasource reference that is actually a name (the
// common provisioned-dashboard case) to its uid. A uid match takes precedence,
// then a name match. Returns "" when nothing matches.
func datasourceUIDByName(sources []Datasource, ref string) string {
	for _, ds := range sources {
		if ds.UID == ref { // already a valid uid
			return ds.UID
		}
	}
	for _, ds := range sources {
		if ds.Name == ref {
			return ds.UID
		}
	}
	return ""
}

// datasourceIdentifiers renders each datasource as "name (uid=...)" for surfacing
// in a not-found error so the user can see what is actually available.
func datasourceIdentifiers(sources []Datasource) []string {
	out := make([]string, 0, len(sources))
	for _, ds := range sources {
		out = append(out, fmt.Sprintf("%s (uid=%s)", ds.Name, ds.UID))
	}
	return out
}

const unsupportedStatCalculation = "unsupported"

func statCalculation(panel rawPanel) string {
	if panel.Type != "stat" || len(panel.Options) == 0 {
		return ""
	}
	var options struct {
		ReduceOptions struct {
			Calcs  []string `json:"calcs"`
			Fields string   `json:"fields"`
			Values bool     `json:"values"`
		} `json:"reduceOptions"`
	}
	err := json.Unmarshal(panel.Options, &options)
	reduction := options.ReduceOptions
	if err != nil || reduction.Fields != "" || reduction.Values || len(reduction.Calcs) > 1 {
		return unsupportedStatCalculation
	}
	if len(reduction.Calcs) == 0 {
		return ""
	}
	calc := reduction.Calcs[0]
	switch calc {
	case "min", "max", "last", "lastNotNull":
	default:
		return unsupportedStatCalculation
	}
	if len(panel.Transformations) > 0 {
		var transformations []struct {
			Disabled bool `json:"disabled"`
		}
		if err := json.Unmarshal(panel.Transformations, &transformations); err != nil {
			return unsupportedStatCalculation
		}
		for _, transformation := range transformations {
			if !transformation.Disabled {
				return unsupportedStatCalculation
			}
		}
	}
	return calc
}

func normalizeBoard(d rawDashboard) *Board {
	board := &Board{
		UID:    d.UID,
		Title:  d.Title,
		Tags:   d.Tags,
		Panels: make([]Panel, 0, len(d.Panels)),
	}
	for _, rp := range flattenPanels(d.Panels) {
		p := Panel{
			StatCalculation: statCalculation(rp),
			ID:              rp.ID,
			Title:           rp.Title,
			Type:            rp.Type,
			GridPos:         rp.GridPos,
			Unit:            rp.FieldConfig.Defaults.Unit,
			Targets:         make([]Target, 0, len(rp.Targets)),
		}
		panelDS := datasourceUID(rp.Datasource)
		for _, rt := range rp.Targets {
			if rt.Hide || strings.TrimSpace(rt.Expr) == "" {
				continue
			}
			if rt.Instant && p.StatCalculation != "" {
				p.StatCalculation = unsupportedStatCalculation
			}
			dsUID := datasourceUID(rt.Datasource)
			if dsUID == "" {
				dsUID = panelDS
			}
			p.Targets = append(p.Targets, Target{
				RefID:         rt.RefID,
				DatasourceUID: dsUID,
				Expr:          rt.Expr,
				LegendFormat:  rt.LegendFormat,
			})
		}
		board.Panels = append(board.Panels, p)
	}
	for _, rv := range d.Templating.List {
		board.TemplateVars = append(board.TemplateVars, TemplateVar{
			Name:       rv.Name,
			Label:      rv.Label,
			Type:       rv.Type,
			Query:      templateQueryString(rv.Query),
			Multi:      rv.Multi,
			IncludeAll: rv.IncludeAll,
			AllValue:   rv.AllValue,
			Current:    currentValues(rv.Current.Value, rv.Type),
		})
	}
	return board
}

// defaultPanelHeight matches the gridRow span fallback in the Meshery renderer,
// ui/components/telemetry/dashboards/BoardView.tsx.
const defaultPanelHeight = 8

func renderedPanelHeight(p rawPanel) int {
	if p.Type != "row" && p.GridPos.H == 0 {
		return defaultPanelHeight
	}
	return p.GridPos.H
}

// flattenPanels drops row separators while recovering panels nested inside a
// collapsed row. Grafana stores a collapsed row's children in the row's own
// "panels" array, whereas an expanded row's children are top-level siblings;
// without descending, panels under a collapsed row would be silently lost.
func flattenPanels(panels []rawPanel) []rawPanel {
	out := make([]rawPanel, 0, len(panels))
	if !slices.ContainsFunc(panels, func(p rawPanel) bool {
		return p.Type == "row" && len(p.Panels) > 0
	}) {
		for _, p := range panels {
			if p.Type != "row" {
				out = append(out, p)
			}
		}
		return out
	}

	placements := make([]struct {
		offset   int
		children []rawPanel
	}, len(panels))
	order := make([]int, len(panels))
	bySavedY := func(i, j int) int {
		return cmp.Compare(panels[i].GridPos.Y, panels[j].GridPos.Y)
	}
	start := 0
	for i, p := range panels {
		order[i] = i
		if p.Type == "row" {
			placements[i].children = flattenPanels(p.Panels)
			if len(placements[i].children) > 0 && p.GridPos == (GridPos{}) {
				slices.SortStableFunc(order[start:i], bySavedY)
				start = i + 1
			}
		}
	}
	slices.SortStableFunc(order[start:], bySavedY)

	offset := 0
	groupBottom := 0
	previousBottom := 0
	for _, i := range order {
		p := panels[i]
		if p.Type != "row" {
			offset = max(offset, groupBottom-p.GridPos.Y)
			placements[i].offset = offset
			previousBottom = max(previousBottom, p.GridPos.Y+offset+renderedPanelHeight(p))
			continue
		}
		children := placements[i].children
		if len(children) == 0 {
			continue
		}
		// A collapsed row can retain stale absolute Y coordinates from its
		// expanded layout. Measure the group from its earliest child so that
		// translating it to the new anchor preserves the spacing within it.
		top := children[0].GridPos.Y
		bottom := top
		for _, child := range children {
			top = min(top, child.GridPos.Y)
			bottom = max(bottom, child.GridPos.Y+renderedPanelHeight(child))
		}
		anchor := max(previousBottom, groupBottom)
		if p.GridPos == (GridPos{}) {
			anchor++
			offset = 0
		} else {
			headerBottom := p.GridPos.Y + renderedPanelHeight(p) + offset
			anchor = max(anchor, headerBottom)
			offset += anchor + bottom - top - headerBottom
		}
		for j := range children {
			children[j].GridPos.Y += anchor - top
		}
		groupBottom = anchor + bottom - top
	}

	for i, p := range panels {
		if p.Type == "row" {
			out = append(out, placements[i].children...)
			continue
		}
		p.GridPos.Y += placements[i].offset
		out = append(out, p)
	}
	return out
}

// currentValues flattens a template variable's "current.value", which may be a
// single string or an array of strings, into a string slice.
func currentValues(raw json.RawMessage, variableType string) []string {
	if len(raw) == 0 {
		return nil
	}
	var s *string
	if err := json.Unmarshal(raw, &s); err == nil {
		if s == nil || (*s == "" && variableType != "textbox") {
			return nil
		}
		return []string{*s}
	}
	var arr []string
	if err := json.Unmarshal(raw, &arr); err == nil {
		if variableType != "textbox" && len(arr) > 0 {
			const allSelection = "$__all"
			allSelected := arr[0] == allSelection
			arr = slices.DeleteFunc(arr, func(value string) bool {
				return value == "" || (value == allSelection && !allSelected)
			})
			if len(arr) == 0 {
				return nil
			}
		}
		return arr
	}
	return nil
}

// datasourceUID extracts a datasource UID from Grafana's polymorphic
// "datasource" field, which may be a bare string (legacy) or an object
// {"type":..,"uid":..} (current).
func datasourceUID(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var obj struct {
		UID string `json:"uid"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		return obj.UID
	}
	return ""
}

// templateQueryString flattens a template variable's "query", which may be a
// string or an object, into a display string.
func templateQueryString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var obj struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		return obj.Query
	}
	return ""
}
