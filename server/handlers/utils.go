package handlers

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/httputil"
	meshkiterrors "github.com/meshery/meshkit/errors"
	meshkitutils "github.com/meshery/meshkit/utils"
)

// Response helpers
// ----------------
//
// These four helpers are the canonical way to write an HTTP response from
// server/handlers. Never use http.Error — it emits Content-Type: text/plain
// which crashes RTK Query's default baseQuery on the UI (see
// docs/content/en/project/contributing/error-contract.md).
//
// The real implementations live in server/models/httputil so both
// server/handlers and server/models (and any future sibling) can call them
// without an import cycle. These wrappers preserve the original unexported
// identifiers so none of the ~150 existing call sites in this package had to
// change during the migration.
//
// Reach for:
//   - writeMeshkitError     — ANY error path. If err wraps a *meshkiterrors.Error
//                             or *ErrorV2, the code/severity/cause/remediation
//                             survive onto the wire. If it doesn't, the .Error()
//                             string is still emitted as JSON.
//   - writeJSONError        — error paths where the message is a bare string with
//                             no MeshKit wrapper. Prefer promoting the string to
//                             a MeshKit error and using writeMeshkitError instead.
//   - writeJSONMessage      — success paths that return a small status or result
//                             payload (e.g. {"message": "deleted"}).
//   - writeJSONEmptyObject  — success paths that need to return an empty JSON
//                             object ({}) with the Content-Type header set.

func writeJSONError(w http.ResponseWriter, message string, status int) {
	httputil.WriteJSONError(w, message, status)
}

func writeMeshkitError(w http.ResponseWriter, err error, status int) {
	if status == http.StatusTooManyRequests {
		forwardProviderRetryAfter(w, err)
	}
	httputil.WriteMeshkitError(w, err, status)
}

func writeJSONMessage(w http.ResponseWriter, payload any, status int) {
	httputil.WriteJSONMessage(w, payload, status)
}

func writeJSONEmptyObject(w http.ResponseWriter, status int) {
	httputil.WriteJSONEmptyObject(w, status)
}

// isNilProvider reports whether provider is nil, guarding both untyped nil and
// typed nil pointers.
func isNilProvider(provider models.Provider) bool {
	if provider == nil {
		return true
	}
	val := reflect.ValueOf(provider)
	return val.Kind() == reflect.Pointer && val.IsNil()
}

// requireProvider verifies that provider is non-nil (guarding both untyped nil
// and typed nil pointers). When provider is nil, it logs via h.log (if non-nil),
// writes ErrNilProvider() with HTTP 500, and returns false.
func (h *Handler) requireProvider(w http.ResponseWriter, provider models.Provider) bool {
	if isNilProvider(provider) {
		if h != nil && h.log != nil {
			h.log.Error(ErrNilProvider())
		}
		writeMeshkitError(w, ErrNilProvider(), http.StatusInternalServerError)
		return false
	}
	return true
}

// providerStatus returns the HTTP status to surface for a failure that came
// back from the provider layer.
//
// Handlers used to hardcode http.StatusNotFound on every provider error, so a
// 403 from the remote provider reached the browser as a 404 - a response the
// UI did not recognise as a failure at all, which is how a rejected "create
// environment" produced a success toast. ErrFetch/ErrPost now tag the error
// with the provider's real status (see models/httputil.WithProviderStatus);
// this reads it back.
//
// The fallback is http.StatusBadGateway: when the provider never produced an
// HTTP status the failure is still an upstream one (unreachable provider,
// unsupported capability, unreadable response body), and 502 says that
// honestly. It is never 404, because "not found" is a claim about the
// resource that we have no evidence for.
func providerStatus(err error) int {
	return httputil.StatusForProviderError(err, http.StatusBadGateway)
}

// providerStatusOrInternal is providerStatus for a code path the *local*
// provider also reaches. There the failure is a Meshery Server one - its own
// database - and 502 would blame an upstream that was never involved, so the
// fallback stays 500. A tagged provider status is still honoured, which is the
// whole point of reading it back.
func providerStatusOrInternal(err error) int {
	return httputil.StatusForProviderError(err, http.StatusInternalServerError)
}

const defaultProviderRetryAfterSeconds = "1"

// forwardProviderRetryAfter copies the validated delta-seconds form of the
// provider's Retry-After header onto the downstream response. The API contract
// requires every 429 response to include a positive delay, so a missing or
// invalid provider value falls back to one second.
func forwardProviderRetryAfter(w http.ResponseWriter, err error) {
	retryAfter, ok := httputil.ProviderRetryAfterSeconds(err)
	if !ok {
		retryAfter = defaultProviderRetryAfterSeconds
	}
	w.Header().Set("Retry-After", retryAfter)
}

const (
	defaultPageSize = 25
	queryParamTrue  = "true"
)

func getPaginationParams(req *http.Request) (page, offset, limit int, search, order, sortOnCol, status string) {

	urlValues := req.URL.Query()
	page, _ = strconv.Atoi(urlValues.Get("page"))
	// pageSize is the canonical camelCase wire param (schemas registry
	// construct); pagesize is the legacy spelling still sent by
	// pre-/api/registry clients.
	limitstr := urlValues.Get("pageSize")
	if limitstr == "" {
		limitstr = urlValues.Get("pagesize")
	}
	if limitstr != "all" {
		limit, _ = strconv.Atoi(limitstr)
		if limit <= 0 {
			limit = defaultPageSize
		}
	}

	search = urlValues.Get("search")
	order = urlValues.Get("order")
	sortOnCol = urlValues.Get("sort")
	status = urlValues.Get("status")

	if page < 0 {
		page = 0
	}
	// page * limit can overflow an absurd page value and wrap to a negative
	// offset, which registry filters reject as invalid pagination and the
	// handlers then report as a server error. Cap the offset instead.
	const maxInt = int(^uint(0) >> 1)
	if limit > 0 && page > maxInt/limit {
		offset = maxInt
	} else {
		offset = page * limit
	}

	if sortOnCol == "" {
		sortOnCol = "updated_at"
	}
	return
}

// extractBoolQueryParams reads the named boolean query parameters from the request
// and returns a map of each parameter to its value.
//
// An absent or empty parameter is reported as false, so clients may omit a flag
// or send flag= instead of flag=false. Every non-empty value for a present
// parameter must be a valid boolean (see strconv.ParseBool); invalid values are
// rejected with ErrInvalidBoolQueryParam naming the offending parameter.
func extractBoolQueryParams(r *http.Request, params ...string) (map[string]bool, error) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		// ParseQuery still returns every pair it could decode. Fail only when the
		// malformed pair belongs to one of the requested parameters, and never
		// echo the raw query back to the caller.
		for _, pair := range strings.Split(r.URL.RawQuery, "&") {
			rawName, rawValue, _ := strings.Cut(pair, "=")
			name, nameErr := url.QueryUnescape(rawName)
			if nameErr != nil {
				continue
			}
			_, valueErr := url.QueryUnescape(rawValue)
			if valueErr == nil && !strings.Contains(pair, ";") {
				continue
			}
			for _, param := range params {
				if name == param {
					return nil, ErrInvalidBoolQueryParam(param, "malformed encoding")
				}
			}
		}
	}
	result := make(map[string]bool, len(params))
	for _, param := range params {
		values := query[param]
		if len(values) == 0 {
			result[param] = false
			continue
		}
		var val bool
		for i, value := range values {
			parsed := false
			if value != "" {
				var err error
				parsed, err = strconv.ParseBool(value)
				if err != nil {
					return nil, ErrInvalidBoolQueryParam(param, value)
				}
			}
			if i > 0 && parsed != val {
				return nil, ErrInvalidBoolQueryParam(param, "conflicting repeated values")
			}
			val = parsed
		}
		result[param] = val
	}
	return result, nil
}

// requireBoolQueryParams parses the named boolean query parameters using
// extractBoolQueryParams. When any parameter is malformed or conflicting, it
// logs via h.log (if non-nil), writes the MeshKit error with HTTP 400, and
// returns false.
func (h *Handler) requireBoolQueryParams(rw http.ResponseWriter, r *http.Request, params ...string) (map[string]bool, bool) {
	parsed, err := extractBoolQueryParams(r, params...)
	if err != nil {
		if h != nil && h.log != nil {
			h.log.Error(err)
		}
		writeMeshkitError(rw, err, http.StatusBadRequest)
		return nil, false
	}
	return parsed, true
}

// allowedDirError signals that a requested path resolved outside every directory
// the file endpoints may serve. A distinct sentinel type lets callers map it to
// HTTP 400 while treating any other failure (a missing or unreadable file) as
// HTTP 500, so a legitimate not-found is never reported as an attack. It is an
// internal control-flow signal; the handler translates it into a structured
// MeshKit error at the response boundary.
type allowedDirError string

func (e allowedDirError) Error() string { return string(e) }

// errFileOutsideAllowedDirs is the sentinel returned by SafeOpenFile for a path
// outside the allowed directories.
const errFileOutsideAllowedDirs = allowedDirError("file path is outside allowed directories")

// allowedFileDirs returns the directories the fileView/fileDownload endpoints
// are permitted to serve from. Only the Meshery registry log directory is
// exposed: these endpoints exist solely to surface those logs, and broadening
// the set to the whole home directory or os.TempDir() would let the
// unauthenticated endpoints read the Meshery database, provider credentials, or
// other processes' temporary files.
//
// Both home-directory derivations are included because the server writes these
// logs through two different helpers whose results can diverge: registry-logs.log
// via os.UserHomeDir() ($HOME) in cmd/main.go, and model-generation.log via
// meshkit's GetHome() (the passwd entry). $HOME and the passwd home differ under
// systemd units, sudo, or containers started with an explicit HOME.
func allowedFileDirs() []string {
	dirs := make([]string, 0, 2)
	seen := make(map[string]bool, 2)
	add := func(home string) {
		if home == "" {
			return
		}
		dir := filepath.Join(home, ".meshery", "logs")
		if !seen[dir] {
			seen[dir] = true
			dirs = append(dirs, dir)
		}
	}
	// A failed home lookup only drops that one entry; it must not disable the
	// remaining allowed directories.
	if home, err := os.UserHomeDir(); err == nil {
		add(home)
	}
	add(meshkitutils.GetHome())
	return dirs
}

// SafeOpenFile opens providedPath for reading, but only when it resolves to a
// file inside one of the allowedFileDirs. The file is opened through os.Root so
// that ".." components and symlinks cannot escape the allowed directory, and so
// that validation and open are a single operation with no time-of-check/
// time-of-use gap (validating a path string that the caller later re-opens lets
// a component be swapped for a symlink in between). The caller owns the returned
// *os.File and must close it.
func SafeOpenFile(providedPath string) (*os.File, error) {
	if providedPath == "" {
		return nil, errFileOutsideAllowedDirs
	}

	// filepath.Abs applies filepath.Clean, lexically resolving any ".." elements
	// up front, so no separate substring check is needed.
	absPath, err := filepath.Abs(providedPath)
	if err != nil {
		return nil, err
	}

	for _, dir := range allowedFileDirs() {
		rel, err := filepath.Rel(dir, absPath)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			continue // absPath is not inside this directory
		}

		root, err := os.OpenRoot(dir)
		if err != nil {
			continue // directory is missing or not a directory
		}
		// os.Root confines the open to dir: a rel that escapes via ".." or a
		// symlink pointing outside dir fails here instead of being followed. The
		// returned file remains valid after the root is closed.
		file, err := root.Open(rel)
		_ = root.Close()
		if err != nil {
			// Inside an allowed dir but not openable (missing, unreadable, or a
			// symlink escaping the root). Never serve it; surface a read error
			// rather than an out-of-bounds rejection.
			return nil, err
		}
		return file, nil
	}

	return nil, errFileOutsideAllowedDirs
}

// isPaginationError reports whether err is a rejected `page` or `pagesize`
// query parameter. That is a client error: answer it with 400.
func isPaginationError(err error) bool {
	code := meshkiterrors.GetCode(err)
	return code == models.ErrPageNumberCode || code == models.ErrPageSizeCode
}

// pageSizeQueryParam reads the canonical pageSize query parameter and falls
// back to the legacy pagesize spelling.
func pageSizeQueryParam(q url.Values) string {
	if pageSize := q.Get("pageSize"); pageSize != "" {
		return pageSize
	}
	return q.Get("pagesize")
}
