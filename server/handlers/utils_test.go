package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/httputil"
	meshkiterrors "github.com/meshery/meshkit/errors"
)

// TestHandlerWrappers_ForwardToHttputil is a smoke test for the four thin
// wrappers in utils.go that forward to server/models/httputil. The full
// behavioral surface (headers, MeshKit serialization, empty-object body)
// is covered by server/models/httputil/httputil_test.go; this test only
// guards the wrapper layer itself against accidental signature drift or
// a missed rename during a future refactor.
func TestHandlerWrappers_ForwardToHttputil(t *testing.T) {
	t.Run("writeJSONError", func(t *testing.T) {
		rec := httptest.NewRecorder()
		writeJSONError(rec, "some error", http.StatusBadRequest)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
			t.Errorf("expected JSON Content-Type, got %q", ct)
		}

		var decoded map[string]string
		if err := json.NewDecoder(rec.Body).Decode(&decoded); err != nil {
			t.Fatalf("body did not parse as JSON: %v", err)
		}
		if decoded["error"] != "some error" {
			t.Errorf("expected wrapper to pass message through, got %q", decoded["error"])
		}
	})

	t.Run("writeMeshkitError", func(t *testing.T) {
		rec := httptest.NewRecorder()
		writeMeshkitError(rec, nil, http.StatusInternalServerError)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500, got %d", rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
			t.Errorf("expected JSON Content-Type, got %q", ct)
		}
	})

	t.Run("writeMeshkitError supplies provider retry delay", func(t *testing.T) {
		tests := []struct {
			name string
			err  error
			want string
		}{
			{
				name: "valid upstream delay is preserved",
				err:  httputil.WithProviderRetryAfter(errors.New("rate limited"), "31"),
				want: "31",
			},
			{
				name: "missing upstream delay uses fallback",
				err:  errors.New("rate limited"),
				want: defaultProviderRetryAfterSeconds,
			},
			{
				name: "invalid upstream delay uses fallback",
				err:  httputil.WithProviderRetryAfter(errors.New("rate limited"), "invalid"),
				want: defaultProviderRetryAfterSeconds,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				rec := httptest.NewRecorder()
				writeMeshkitError(rec, tc.err, http.StatusTooManyRequests)

				if rec.Code != http.StatusTooManyRequests {
					t.Fatalf("expected 429, got %d", rec.Code)
				}
				if got := rec.Header().Get("Retry-After"); got != tc.want {
					t.Fatalf("Retry-After = %q, want %q", got, tc.want)
				}
			})
		}
	})

	t.Run("writeJSONMessage", func(t *testing.T) {
		rec := httptest.NewRecorder()
		writeJSONMessage(rec, map[string]string{"message": "ok"}, http.StatusOK)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}

		var decoded map[string]string
		if err := json.NewDecoder(rec.Body).Decode(&decoded); err != nil {
			t.Fatalf("body did not parse as JSON: %v", err)
		}
		if decoded["message"] != "ok" {
			t.Errorf("expected wrapper to pass payload through, got %q", decoded["message"])
		}
	})

	t.Run("writeJSONEmptyObject", func(t *testing.T) {
		rec := httptest.NewRecorder()
		writeJSONEmptyObject(rec, http.StatusOK)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		if body := rec.Body.String(); body != "{}" {
			t.Errorf("expected body %q, got %q", "{}", body)
		}
	})
}

func TestSafeOpenFile(t *testing.T) {
	// Redirect HOME so os.UserHomeDir() (and therefore the allowed directory)
	// is a hermetic temp dir instead of the developer's real home. t.TempDir()
	// is removed automatically, so the test leaves nothing behind. os.UserHomeDir
	// reads $HOME on unix/darwin; on other platforms it reads a different var and
	// this redirect is a no-op, so the hermetic assertions below are skipped.
	if _, ok := os.LookupEnv("HOME"); !ok {
		t.Skip("HOME is not the home-dir source on this platform")
	}
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)

	logsDir := filepath.Join(tmpHome, ".meshery", "logs", "registry")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatalf("failed to create logs dir: %v", err)
	}

	// A real, existing log file: exercises the os.Root open on a path production
	// actually serves and lets us assert the returned content — a wrong return
	// (e.g. an empty or unresolved path) no longer passes silently.
	const wantContent = "registry log line\n"
	validFile := filepath.Join(logsDir, "registry-logs.log")
	if err := os.WriteFile(validFile, []byte(wantContent), 0o644); err != nil {
		t.Fatalf("failed to write log file: %v", err)
	}

	// A legitimate file whose name contains "..": must be served, not rejected.
	dotsFile := filepath.Join(logsDir, "registry..2026-07-16.log")
	if err := os.WriteFile(dotsFile, []byte("rotated\n"), 0o644); err != nil {
		t.Fatalf("failed to write dotted log file: %v", err)
	}

	// A sensitive file inside ~/.meshery but OUTSIDE the logs dir: the point of
	// the fix is that these are no longer reachable through the endpoints.
	sensitiveFile := filepath.Join(tmpHome, ".meshery", "mesherydb.sql")
	if err := os.WriteFile(sensitiveFile, []byte("secret\n"), 0o644); err != nil {
		t.Fatalf("failed to write sensitive file: %v", err)
	}

	t.Run("valid existing log file is served with its content", func(t *testing.T) {
		f, err := SafeOpenFile(validFile)
		if err != nil {
			t.Fatalf("SafeOpenFile(%q) unexpected error: %v", validFile, err)
		}
		defer func() { _ = f.Close() }()
		got, err := io.ReadAll(f)
		if err != nil {
			t.Fatalf("reading returned file: %v", err)
		}
		if string(got) != wantContent {
			t.Errorf("content = %q, want %q", got, wantContent)
		}
	})

	t.Run("filename containing .. is allowed", func(t *testing.T) {
		f, err := SafeOpenFile(dotsFile)
		if err != nil {
			t.Fatalf("SafeOpenFile(%q) unexpected error: %v", dotsFile, err)
		}
		_ = f.Close()
	})

	// wantOutside distinguishes the out-of-allowed-dirs sentinel (handler → 400)
	// from any other open failure such as a missing file (handler → 500), so a
	// benign not-found is never reported to the client as an unsafe-path attack.
	errorCases := []struct {
		name        string
		inputPath   string
		wantOutside bool
	}{
		{"empty path", "", true},
		{"absolute path outside allowed scope", "/etc/passwd", true},
		{"sensitive file inside ~/.meshery but outside logs", sensitiveFile, true},
		{"lexical traversal escaping the logs dir", logsDir + "/../../../../etc/passwd", true},
		{"missing file inside allowed dir", filepath.Join(logsDir, "does-not-exist.log"), false},
	}
	for _, tc := range errorCases {
		t.Run(tc.name, func(t *testing.T) {
			f, err := SafeOpenFile(tc.inputPath)
			if err == nil {
				_ = f.Close()
				t.Fatalf("SafeOpenFile(%q) = nil error, want error", tc.inputPath)
			}
			if got := errors.Is(err, errFileOutsideAllowedDirs); got != tc.wantOutside {
				t.Errorf("errors.Is(err, errFileOutsideAllowedDirs) = %v, want %v (err = %v)", got, tc.wantOutside, err)
			}
		})
	}

	t.Run("symlink escaping the allowed dir is rejected", func(t *testing.T) {
		linkPath := filepath.Join(logsDir, "evil.log")
		if err := os.Symlink("/etc/passwd", linkPath); err != nil {
			t.Skipf("symlinks unsupported in this environment: %v", err)
		}
		t.Cleanup(func() { _ = os.Remove(linkPath) })
		f, err := SafeOpenFile(linkPath)
		if err == nil {
			_ = f.Close()
			t.Fatalf("SafeOpenFile(%q) followed a symlink out of the allowed dir", linkPath)
		}
	})
}

// TestGetPaginationParams verifies that invalid numeric page sizes fall back
// to the default while preserving positive and "all" pagination behavior.
func TestGetPaginationParams(t *testing.T) {
	tests := []struct {
		name          string
		query         string
		expectedLimit int
	}{
		{
			name:          "negative canonical pageSize defaults",
			query:         "?pageSize=-1",
			expectedLimit: defaultPageSize,
		},
		{
			name:          "negative legacy pagesize defaults",
			query:         "?pagesize=-1",
			expectedLimit: defaultPageSize,
		},
		{
			name:          "zero pageSize defaults",
			query:         "?pageSize=0",
			expectedLimit: defaultPageSize,
		},
		{
			name:          "malformed pageSize defaults",
			query:         "?pageSize=abc",
			expectedLimit: defaultPageSize,
		},
		{
			name:          "positive pageSize preserved",
			query:         "?pageSize=1",
			expectedLimit: 1,
		},
		{
			name:          "all preserves unlimited behavior",
			query:         "?pageSize=all",
			expectedLimit: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/test"+tc.query, nil)

			_, _, limit, _, _, _, _ := getPaginationParams(req)

			if limit != tc.expectedLimit {
				t.Errorf("getPaginationParams() limit = %d, want %d", limit, tc.expectedLimit)
			}
		})
	}
}

// TestGetPaginationParamsDoesNotOverflowOffset guards against page * limit
// wrapping to a negative offset for an absurd page value. Registry filters
// reject a negative offset as invalid pagination, which the handlers would
// otherwise report as a server error.
func TestGetPaginationParamsDoesNotOverflowOffset(t *testing.T) {
	page := int(^uint(0)>>1)/2 + 1
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/test?page=%d&pageSize=2", page), nil)

	gotPage, offset, limit, _, _, _, _ := getPaginationParams(req)

	if gotPage != page {
		t.Fatalf("page = %d, want %d", gotPage, page)
	}
	if limit != 2 {
		t.Fatalf("limit = %d, want 2", limit)
	}
	if offset < 0 {
		t.Fatalf("offset = %d, want a non-negative offset", offset)
	}
}

func TestIsPaginationError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"page number error", models.ErrPageNumber(errors.New("x")), true},
		{"page size error", models.ErrPageSize(errors.New("x")), true},
		{"plain error", errors.New("x"), false},
		{"nil error", nil, false},
		{"other meshkit error", models.ErrResultNotFound(errors.New("x")), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isPaginationError(tc.err); got != tc.want {
				t.Errorf("isPaginationError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// TestExtractBoolQueryParams_ValidAndAbsentValues verifies that valid boolean
// literals parse as expected, absent parameters default to false, and present
// empty parameters also default to false. The UI omits a flag instead of sending
// flag=false.
func TestExtractBoolQueryParams_ValidAndAbsentValues(t *testing.T) {
	params := []string{"dryRun", "skipCRD", "verify", "upgrade"}
	tests := []struct {
		name  string
		query string
		want  map[string]bool
	}{
		{"no query string", "", map[string]bool{"dryRun": false, "skipCRD": false, "verify": false, "upgrade": false}},
		{"present empty value", "dryRun=", map[string]bool{"dryRun": false, "skipCRD": false, "verify": false, "upgrade": false}},
		{"unrelated malformed pair is ignored", "dryRun=true&page=%ZZ", map[string]bool{"dryRun": true, "skipCRD": false, "verify": false, "upgrade": false}},
		{"empty alongside valid value", "dryRun=&verify=true", map[string]bool{"dryRun": false, "skipCRD": false, "verify": true, "upgrade": false}},
		{"true", "dryRun=true", map[string]bool{"dryRun": true, "skipCRD": false, "verify": false, "upgrade": false}},
		{"numeric true", "dryRun=1", map[string]bool{"dryRun": true, "skipCRD": false, "verify": false, "upgrade": false}},
		{"short true", "verify=t", map[string]bool{"dryRun": false, "skipCRD": false, "verify": true, "upgrade": false}},
		{"upper-case true", "upgrade=TRUE", map[string]bool{"dryRun": false, "skipCRD": false, "verify": false, "upgrade": true}},
		{"capitalized true", "skipCRD=True", map[string]bool{"dryRun": false, "skipCRD": true, "verify": false, "upgrade": false}},
		{"explicit false", "dryRun=false&verify=0&upgrade=f", map[string]bool{"dryRun": false, "skipCRD": false, "verify": false, "upgrade": false}},
		{"mixed valid values", "dryRun=true&verify=0&upgrade=T", map[string]bool{"dryRun": true, "skipCRD": false, "verify": false, "upgrade": true}},
		{"unrelated parameters are ignored", "dryRun=true&page=abc&foo=yes", map[string]bool{"dryRun": true, "skipCRD": false, "verify": false, "upgrade": false}},
		{"agreeing repeated values", "dryRun=true&dryRun=1", map[string]bool{"dryRun": true, "skipCRD": false, "verify": false, "upgrade": false}},
		{"empty repeated false values", "dryRun=&dryRun=false", map[string]bool{"dryRun": false, "skipCRD": false, "verify": false, "upgrade": false}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/pattern/deploy?"+tc.query, nil)

			got, err := extractBoolQueryParams(req, params...)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %d entries (%v), want %d (%v)", len(got), got, len(tc.want), tc.want)
			}
			for k, want := range tc.want {
				if got[k] != want {
					t.Errorf("%s = %v, want %v", k, got[k], want)
				}
			}
		})
	}
}

// TestExtractBoolQueryParams_InvalidValues verifies that a present but
// non-boolean value is rejected with an error naming the parameter instead of
// being silently treated as false. A silent false is unsafe for flags such as
// dryRun, where false means "apply for real".
func TestExtractBoolQueryParams_InvalidValues(t *testing.T) {
	params := []string{"dryRun", "skipCRD", "verify", "upgrade"}
	tests := []struct {
		name      string
		query     string
		wantParam string
	}{
		{"yes", "dryRun=yes", "dryRun"},
		{"on", "dryRun=on", "dryRun"},
		{"typo", "dryRun=ture", "dryRun"},
		{"out-of-range number", "verify=2", "verify"},
		{"mixed-case literal", "skipCRD=TRUe", "skipCRD"},
		{"leading space", "upgrade=%20true", "upgrade"},
		{"invalid value among valid ones", "dryRun=true&verify=maybe&upgrade=1", "verify"},
		{"invalid repeated value", "dryRun=true&dryRun=invalid", "dryRun"},
		{"conflicting repeated values", "dryRun=true&dryRun=false", "dryRun"},
		{"empty conflicts with true", "dryRun=true&dryRun=", "dryRun"},
		{"malformed escape", "dryRun=%ZZ", "dryRun"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/pattern/deploy?"+tc.query, nil)

			got, err := extractBoolQueryParams(req, params...)
			if err == nil {
				t.Fatalf("expected an error for %q, got result %v", tc.query, got)
			}
			if got != nil {
				t.Errorf("expected a nil result on error, got %v", got)
			}
			if code := meshkiterrors.GetCode(err); code != "meshery-server-1506" {
				t.Errorf("error code = %q, want %q", code, "meshery-server-1506")
			}
			if !strings.Contains(err.Error(), tc.wantParam) {
				t.Errorf("error %q does not name the parameter %q", err.Error(), tc.wantParam)
			}
		})
	}
}
