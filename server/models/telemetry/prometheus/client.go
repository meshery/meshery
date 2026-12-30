package prometheus

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/models/telemetry"
	"github.com/meshery/meshkit/logger"
	"github.com/prometheus/common/model"
	"golang.org/x/net/idna"
)

// defaultTimeout bounds every outbound call to Prometheus so a slow or
// unreachable instance can never hang a Meshery request indefinitely.
const defaultTimeout = 30 * time.Second

const (
	queryRangePath   = "/api/v1/query_range"
	instantQueryPath = "/api/v1/query"
)

// ErrResponseTooLarge identifies an upstream response that cannot be returned intact.
var ErrResponseTooLarge = telemetry.ErrResponseTooLarge

// Client is a minimal, dependency-light Prometheus HTTP API client. A Client is
// scoped to a single Prometheus instance + credential and is safe for concurrent
// use.
type Client struct {
	baseURL    string
	baseURLErr error
	authHeader string
	httpClient *http.Client
	log        logger.Handler
}

// New builds a Client for the given Prometheus base URL and secret.
// It uses an SSRF-safe HTTP client that blocks private/loopback destinations.
//
// The secret is interpreted the same way the connection wizard captures it:
//   - "username:password" (contains a colon) -> HTTP Basic auth
//   - any other non-empty value             -> Bearer token (API key / service-account token)
//   - empty                                  -> no auth (anonymous Prometheus)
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
	normalized, err := normalizeBaseURL(baseURL)
	return &Client{
		baseURL:    normalized,
		baseURLErr: err,
		authHeader: authHeader(secret),
		httpClient: utils.NewSafeHTTPClientWithAllowPrivate(defaultTimeout, allowPrivate),
		log:        log,
	}
}

func normalizeBaseURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", errors.New("prometheus: invalid base URL")
	}
	if u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return "", errors.New("prometheus: configure a base URL without a query string or fragment")
	}
	u.User = nil
	u.Path = strings.TrimRight(u.Path, "/")
	if u.RawPath != "" {
		u.RawPath = strings.TrimRight(u.RawPath, "/")
	}
	return strings.TrimRight(u.String(), "/"), nil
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

// BaseURL returns the normalized Prometheus base URL.
func (c *Client) BaseURL() string { return c.baseURL }

// apiError is returned by do for non-2xx Prometheus responses. It carries the
// status code so callers can classify failures (auth vs not-found vs ...).
type apiError struct {
	StatusCode int
	Method     string
	Path       string
	Body       string
	Cause      error
}

func (e *apiError) Error() string {
	return fmt.Sprintf("prometheus: %s %s returned %d: %s", e.Method, e.Path, e.StatusCode, e.Body)
}

func (e *apiError) Unwrap() error { return e.Cause }

type queryFallbackError struct{ cause error }

func (e *queryFallbackError) Error() string {
	return fmt.Sprintf("prometheus: retry after HTTP 414 (URI Too Long) failed: %s", e.cause)
}

func (e *queryFallbackError) Unwrap() error { return e.cause }

// StatusCode returns the HTTP status carried by a Prometheus API error, or 0 when
// err is not one. It lets callers classify failures without depending on the
// unexported error type.
func StatusCode(err error) int {
	var apiErr *apiError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode
	}
	return 0
}

// QueryError returns the message Prometheus gave for rejecting a query, or nil
// when err is any other failure, such as a 400 from a proxy or TLS listener.
func QueryError(err error) error {
	var apiErr *apiError
	if !errors.As(err, &apiErr) || (apiErr.StatusCode != http.StatusBadRequest && apiErr.StatusCode != http.StatusUnprocessableEntity) {
		return nil
	}
	var resp struct {
		Status    string `json:"status"`
		ErrorType string `json:"errorType"`
		Error     string `json:"error"`
	}
	if json.Unmarshal([]byte(apiErr.Body), &resp) != nil || resp.Status != "error" || resp.ErrorType == "" || resp.Error == "" {
		return nil
	}
	message := errors.New(resp.Error)
	var fallback *queryFallbackError
	if errors.As(err, &fallback) {
		return &queryFallbackError{cause: message}
	}
	return message
}

func redirectHost(u *url.URL) (string, error) {
	host := u.Hostname()
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.String(), nil
	}
	if strings.IndexFunc(host, func(r rune) bool { return r > 127 }) < 0 {
		return strings.ToLower(host), nil
	}
	return idna.Lookup.ToASCII(host)
}

func redirectPort(u *url.URL) (port, defaultPort string) {
	defaultPort = "80"
	if u.Scheme == "https" {
		defaultPort = "443"
	}
	port = u.Port()
	if port == "" {
		return defaultPort, defaultPort
	}
	return strings.TrimLeft(port, "0"), defaultPort
}

// Only replay the form when the redirect preserves POST and its destination
// authority. Allow HTTP to HTTPS upgrades, but never downgrade a later hop.
func followFormRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 || req.Method != http.MethodPost || req.URL.User != nil {
		return http.ErrUseLastResponse
	}
	previous := via[len(via)-1].URL
	upgrade := previous.Scheme == "http" && req.URL.Scheme == "https"
	if req.URL.Scheme != previous.Scheme && !upgrade {
		return http.ErrUseLastResponse
	}
	fromHost, fromErr := redirectHost(previous)
	toHost, toErr := redirectHost(req.URL)
	fromPort, fromDefault := redirectPort(previous)
	toPort, toDefault := redirectPort(req.URL)
	if fromErr != nil || toErr != nil || toHost == "" || fromHost != toHost ||
		(fromPort != toPort && (!upgrade || fromPort != fromDefault || toPort != toDefault)) {
		return http.ErrUseLastResponse
	}
	if authorization := via[0].Header.Get("Authorization"); authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	return nil
}

// do issues a request against the Prometheus API and returns the response body.
// A final non-2xx response retains its status in *apiError even if reading the
// body fails, so callers can still classify the failure.
func (c *Client) do(ctx context.Context, method, path string, query url.Values) ([]byte, error) {
	if c.baseURLErr != nil {
		return nil, c.baseURLErr
	}
	queryGET := method == http.MethodGet && (path == queryRangePath || path == instantQueryPath)
	if queryGET {
		// The initial GET and a possible POST share one query deadline.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultTimeout)
		defer cancel()
	}
	u := c.baseURL + path
	var form io.Reader
	if method == http.MethodPost {
		form = strings.NewReader(query.Encode())
	} else if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, form)
	if err != nil {
		return nil, fmt.Errorf("prometheus: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if c.authHeader != "" {
		req.Header.Set("Authorization", c.authHeader)
	}

	httpClient := c.httpClient
	if method == http.MethodPost {
		postClient := *httpClient
		postClient.CheckRedirect = followFormRedirect
		httpClient = &postClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("prometheus: request to %s failed: %w", path, err)
	}
	if queryGET && resp.StatusCode == http.StatusRequestURITooLong {
		_ = resp.Body.Close()
		body, retryErr := c.do(ctx, http.MethodPost, path, query)
		if retryErr != nil {
			return nil, &queryFallbackError{cause: retryErr}
		}
		return body, nil
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := telemetry.ReadBody(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		message := strings.TrimSpace(string(body))
		if err != nil {
			message = err.Error()
		}
		return nil, &apiError{StatusCode: resp.StatusCode, Method: method, Path: path, Body: message, Cause: err}
	}
	if errors.Is(err, ErrResponseTooLarge) {
		return nil, fmt.Errorf("prometheus: %w from %s; reduce the query time range or number of series", ErrResponseTooLarge, path)
	}
	if err != nil {
		return nil, fmt.Errorf("prometheus: read response from %s: %w", path, err)
	}
	return body, nil
}

type buildInfo struct {
	HealthInfo
	Application string `json:"application"`
}

// Health verifies the instance is reachable and returns its reported version. A
// nil error means the instance answered successfully.
func (c *Client) Health(ctx context.Context) (*HealthInfo, error) {
	info, err := c.buildInfo(ctx)
	if err != nil {
		return nil, err
	}
	return &info.HealthInfo, nil
}

func (c *Client) buildInfo(ctx context.Context) (*buildInfo, error) {
	body, err := c.do(ctx, http.MethodGet, "/api/v1/status/buildinfo", nil)
	if err != nil {
		return nil, err
	}
	var raw struct {
		Data buildInfo `json:"data"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		// Reachable, but the body wasn't the expected shape — report reachable
		// with an unknown version rather than failing the ping.
		return &buildInfo{}, nil
	}
	return &raw.Data, nil
}

// QueryRange runs a Prometheus range query and returns the raw response body
// verbatim, so the UI can render it without the server reshaping time-series data.
func (c *Client) QueryRange(ctx context.Context, query, start, end, step string) ([]byte, error) {
	params := url.Values{
		"query": {query},
		"start": {start},
		"end":   {end},
		"step":  {step},
	}
	return c.do(ctx, http.MethodGet, queryRangePath, params)
}

// Query runs an instant Prometheus query and returns the raw response body
// verbatim. ts is the optional evaluation timestamp (empty means "now").
func (c *Client) Query(ctx context.Context, query, ts string) ([]byte, error) {
	params := url.Values{"query": {query}}
	if strings.TrimSpace(ts) != "" {
		params.Set("time", ts)
	}
	return c.do(ctx, http.MethodGet, instantQueryPath, params)
}

// batchConcurrency bounds how many query_range calls a single batch fans out to
// Prometheus at once, so one dashboard with many panels can't open an unbounded
// number of simultaneous connections to the upstream instance.
const batchConcurrency = 8

// QueryRangeBatch runs many Prometheus range queries against this instance
// concurrently and returns one result per input query, in input order.
//
// A single failing query never fails the whole batch: its result simply carries
// an Err while the others succeed.
//
// start, end and step are the shared Prometheus query_range window for the batch.
func (c *Client) QueryRangeBatch(ctx context.Context, start, end, step string, queries []BatchQuery) []BatchResult {
	results := make([]BatchResult, len(queries))
	if len(queries) == 0 {
		return results
	}

	sem := make(chan struct{}, batchConcurrency)
	var wg sync.WaitGroup
	for i, q := range queries {
		wg.Add(1)
		go func(i int, q BatchQuery) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				results[i] = BatchResult{ID: q.ID, Err: ctx.Err()}
				return
			}
			defer func() { <-sem }()
			body, err := c.QueryRange(ctx, q.Query, start, end, step)
			if err == nil && !telemetry.IsJSONObject(body) {
				body = nil
				err = fmt.Errorf("prometheus: invalid JSON object response from query_range")
			}
			results[i] = BatchResult{ID: q.ID, Body: body, Err: err}
		}(i, q)
	}
	wg.Wait()
	return results
}

// labelValuesResponse is the shape of Prometheus' label / series-name responses:
// a status plus a flat string array.
type labelValuesResponse struct {
	Status string   `json:"status"`
	Data   []string `json:"data"`
}

// MetricNames returns the instance's metric names (the values of the __name__
// label), optionally filtered to those containing search (case-insensitive) and
// capped to limit (when limit > 0).
func (c *Client) MetricNames(ctx context.Context, search string, limit int) ([]string, error) {
	body, err := c.do(ctx, http.MethodGet, "/api/v1/label/__name__/values", nil)
	if err != nil {
		return nil, err
	}
	var resp labelValuesResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("prometheus: decode metric names: %w", err)
	}
	search = strings.ToLower(strings.TrimSpace(search))
	out := make([]string, 0, len(resp.Data))
	for _, name := range resp.Data {
		if search != "" && !strings.Contains(strings.ToLower(name), search) {
			continue
		}
		out = append(out, name)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

// LabelNames returns the instance's label names, optionally constrained to a
// series selector (match[]) when match is non-empty.
func (c *Client) LabelNames(ctx context.Context, match string) ([]string, error) {
	q := url.Values{}
	if strings.TrimSpace(match) != "" {
		q.Set("match[]", match)
	}
	body, err := c.do(ctx, http.MethodGet, "/api/v1/labels", q)
	if err != nil {
		return nil, err
	}
	var resp labelValuesResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("prometheus: decode label names: %w", err)
	}
	return resp.Data, nil
}

var minLabelValuesEncodingVersion = semver.MustParse("3.0.1")

// LabelValues returns the values of a single label, optionally constrained to a
// series selector (match[]) when match is non-empty.
func (c *Client) LabelValues(ctx context.Context, label, match string) ([]string, error) {
	if strings.TrimSpace(label) == "" {
		return nil, fmt.Errorf("prometheus: empty label name")
	}
	q := url.Values{}
	if strings.TrimSpace(match) != "" {
		q.Set("match[]", match)
	}
	segment, err := c.labelValuesSegment(ctx, label)
	if err != nil {
		return nil, err
	}
	body, err := c.do(ctx, http.MethodGet, "/api/v1/label/"+url.PathEscape(segment)+"/values", q)
	if err != nil {
		return nil, err
	}
	var resp labelValuesResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("prometheus: decode label values: %w", err)
	}
	return resp.Data, nil
}

func (c *Client) labelValuesSegment(ctx context.Context, label string) (string, error) {
	encoded := model.EscapeName(label, model.ValueEncodingEscaping)
	// Some legacy-valid names are themselves encoded spellings of other labels.
	decoded := model.UnescapeName(label, model.ValueEncodingEscaping)
	if encoded == label && decoded == label {
		return label, nil
	}
	var version *semver.Version
	if info, err := c.buildInfo(ctx); err == nil && (info.Application == "" || strings.EqualFold(info.Application, "prometheus")) {
		version, _ = semver.StrictNewVersion(strings.TrimPrefix(info.Version, "v"))
	}
	requiresEncoding := strings.Contains(label, "/") || label == "." || label == ".."
	if version == nil {
		if requiresEncoding {
			if model.UnescapeName(encoded, model.ValueEncodingEscaping) != label {
				return "", fmt.Errorf("prometheus: cannot safely look up label %q: its encoded path does not decode to the requested name", label)
			}
			return encoded, nil
		}
		if decoded != label {
			return "", fmt.Errorf("prometheus: cannot safely look up label %q without knowing whether the backend decodes label names", label)
		}
		return label, nil
	}
	if version.LessThan(minLabelValuesEncodingVersion) {
		if requiresEncoding {
			return "", fmt.Errorf("prometheus: looking up values for label %q requires Prometheus %s or newer (server reports %s)", label, minLabelValuesEncodingVersion, version)
		}
		return label, nil
	}
	if decodeLabelSegment(encoded, version) == label {
		return encoded, nil
	}
	if encoded == label {
		// EscapeName passes legacy names through; quote their underscores for a decoding server.
		return "U__" + strings.ReplaceAll(label, "_", "__"), nil
	}
	if !requiresEncoding && decodeLabelSegment(label, version) == label {
		return label, nil
	}
	return "", fmt.Errorf("prometheus: version %s cannot decode a path segment for label %q", version, label)
}

func decodeLabelSegment(segment string, version *semver.Version) string {
	decoded := model.UnescapeName(segment, model.ValueEncodingEscaping)
	if decoded == segment || !version.Equal(minLabelValuesEncodingVersion) {
		return decoded
	}
	rest := strings.TrimPrefix(segment, "U__")
	for {
		_, escape, found := strings.Cut(rest, "_")
		if !found {
			return decoded
		}
		digits, tail, _ := strings.Cut(escape, "_")
		if len(digits) > 4 {
			return segment
		}
		rest = tail
	}
}

// Metadata returns Prometheus' metric metadata response for metric (or all
// metrics when metric is empty), raw and unmodified for the UI to render.
func (c *Client) Metadata(ctx context.Context, metric string) ([]byte, error) {
	q := url.Values{}
	if strings.TrimSpace(metric) != "" {
		q.Set("metric", metric)
	}
	return c.do(ctx, http.MethodGet, "/api/v1/metadata", q)
}
