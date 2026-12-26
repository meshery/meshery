package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLogoutHandler_NilUser(t *testing.T) {
	local := &models.DefaultLocalProvider{}
	local.Initialize()

	providers := map[string]models.Provider{local.Name(): local}
	h := newTestHandler(t, providers, "")

	req := httptest.NewRequest(http.MethodGet, "/user/logout", nil)
	rec := httptest.NewRecorder()

	assert.NotPanics(t, func() {
		h.LogoutHandler(rec, req, nil, local)
	})

	resp := rec.Result()
	defer func() {
		_ = resp.Body.Close()
	}()

	require.Equal(t, http.StatusFound, resp.StatusCode)
	assert.Equal(t, "/provider", resp.Header.Get("Location"))

	// Ensure cookies are cleared with negative MaxAge
	cookies := resp.Cookies()
	require.NotEmpty(t, cookies)
	for _, c := range cookies {
		assert.Equal(t, -1, c.MaxAge)
		assert.Empty(t, c.Value)
	}
}

func TestLogoutHandler_ValidUser(t *testing.T) {
	local := &models.DefaultLocalProvider{}
	local.Initialize()

	providers := map[string]models.Provider{local.Name(): local}
	h := newTestHandler(t, providers, "")

	userID := uuid.Must(uuid.NewV4())
	user := &models.User{
		ID:        userID,
		FirstName: "Test",
		LastName:  "User",
	}

	req := httptest.NewRequest(http.MethodGet, "/user/logout", nil)
	rec := httptest.NewRecorder()

	assert.NotPanics(t, func() {
		h.LogoutHandler(rec, req, user, local)
	})

	resp := rec.Result()
	defer func() {
		_ = resp.Body.Close()
	}()

	require.Equal(t, http.StatusFound, resp.StatusCode)
	assert.Equal(t, "/provider", resp.Header.Get("Location"))

	cookies := resp.Cookies()
	require.NotEmpty(t, cookies)
	for _, c := range cookies {
		assert.Equal(t, -1, c.MaxAge)
		assert.Empty(t, c.Value)
	}
}

func TestLogoutHandler_NilProvider(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")

	req := httptest.NewRequest(http.MethodGet, "/user/logout", nil)
	rec := httptest.NewRecorder()

	assert.NotPanics(t, func() {
		h.LogoutHandler(rec, req, nil, nil)
	})

	resp := rec.Result()
	defer func() {
		_ = resp.Body.Close()
	}()

	require.Equal(t, http.StatusFound, resp.StatusCode)
	assert.Equal(t, "/provider", resp.Header.Get("Location"))
}

func TestLogoutHandler_MethodNotAllowed(t *testing.T) {
	local := &models.DefaultLocalProvider{}
	local.Initialize()

	h := newTestHandler(t, map[string]models.Provider{local.Name(): local}, "")

	req := httptest.NewRequest(http.MethodPost, "/user/logout", nil)
	rec := httptest.NewRecorder()

	h.LogoutHandler(rec, req, nil, local)

	resp := rec.Result()
	defer func() {
		_ = resp.Body.Close()
	}()

	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestServeFile_SpecialCharsInFilename(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)

	logsDir := filepath.Join(tmpHome, ".meshery", "logs")
	require.NoError(t, os.MkdirAll(logsDir, 0o755))

	h := newTestHandler(t, map[string]models.Provider{}, "")

	cases := []struct {
		name     string
		filename string
		content  string
	}{
		{name: "percent in filename", filename: "100%.log", content: "hello-percent"},
		{name: "plus in filename", filename: "app+1.log", content: "hello-plus"},
		{name: "literal percent20 in filename", filename: "foo%20bar.log", content: "hello-literal-percent20"},
		{name: "space in filename", filename: "foo bar.log", content: "hello-space"},
	}

	for _, tc := range cases {
		fullPath := filepath.Join(logsDir, tc.filename)
		require.NoError(t, os.WriteFile(fullPath, []byte(tc.content), 0o644))

		for _, endpoint := range []struct {
			path         string
			asAttachment bool
			call         func(http.ResponseWriter, *http.Request)
		}{
			{path: "/api/system/fileView", asAttachment: false, call: h.ViewHandler},
			{path: "/api/system/fileDownload", asAttachment: true, call: h.DownloadHandler},
		} {
			t.Run(fmt.Sprintf("%s_%s", tc.name, endpoint.path), func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, endpoint.path+"?file="+url.QueryEscape(fullPath), nil)
				rec := httptest.NewRecorder()
				endpoint.call(rec, req)

				resp := rec.Result()
				defer func() {
					_ = resp.Body.Close()
				}()

				require.Equal(t, http.StatusOK, resp.StatusCode, "body: %s", rec.Body.String())
				assert.Equal(t, tc.content, rec.Body.String())
				if endpoint.asAttachment {
					assert.Equal(t, fmt.Sprintf("attachment; filename=%q", tc.filename), resp.Header.Get("Content-Disposition"))
				} else {
					assert.Empty(t, resp.Header.Get("Content-Disposition"))
				}
			})
		}
	}
}
