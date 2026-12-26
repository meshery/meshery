package utils

import (
	stderrors "errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// requestError sends a request to a server that answers with handler and
// returns the error MakeRequest reports.
func requestError(t *testing.T, handler http.HandlerFunc) error {
	t.Helper()
	_ = SetupMeshkitLoggerTesting(t, false)
	server := httptest.NewServer(handler)
	defer server.Close()

	req, err := http.NewRequest(http.MethodGet, server.URL, nil)
	require.NoError(t, err)
	resp, err := MakeRequest(req)
	require.Nil(t, resp)
	require.Error(t, err)
	return err
}

// The body comes from the function the server's handlers use, so a change to
// the server's error JSON fails here.
func TestMakeRequestShowsServerError(t *testing.T) {
	serverErr := errors.New("meshery-server-1457", errors.Alert,
		[]string{"Unable to list the environments of workspace"},
		[]string{"workspace not found"},
		[]string{"The workspace has been deleted.", "Your role cannot view it."},
		[]string{"Confirm the workspace still exists."})

	for name, tt := range map[string]struct {
		status      int
		code        string
		description string
	}{
		"400": {http.StatusBadRequest, ErrFailReqStatusCode, "Response Status Code 400. Server emitted an error: "},
		"403": {http.StatusForbidden, ErrFailReqStatusCode, "Response Status Code 403. Server emitted an error: "},
		"404": {http.StatusNotFound, ErrNotFoundCode, ""},
		"500": {http.StatusInternalServerError, ErrMesheryServerInternalErrorCode, ""},
		"502": {http.StatusBadGateway, ErrFailReqStatusCode, "Response Status Code 502. Server emitted an error: "},
	} {
		t.Run(name, func(t *testing.T) {
			err := requestError(t, func(w http.ResponseWriter, _ *http.Request) {
				httputil.WriteMeshkitError(w, serverErr, tt.status)
			})
			assert.Equal(t, tt.code, errors.GetCode(err))
			assert.Equal(t, tt.description+"Unable to list the environments of workspace: workspace not found (meshery-server-1457)", errors.GetLDescription(err))
			assert.Equal(t, "The workspace has been deleted. Your role cannot view it.", errors.GetCause(err))
			assert.Equal(t, "Confirm the workspace still exists.", errors.GetRemedy(err))
		})
	}
}

// An error that is not a MeshKit one reaches the client as {"error": ...}
// only, so mesheryctl's own cause and remediation stay.
func TestMakeRequestKeepsOwnAdviceWithoutServerAdvice(t *testing.T) {
	err := requestError(t, func(w http.ResponseWriter, _ *http.Request) {
		httputil.WriteMeshkitError(w, stderrors.New("workspace not found"), http.StatusNotFound)
	})
	want := ErrNotFound(stderrors.New("workspace not found"))
	assert.Equal(t, want.Error(), err.Error())
}

func TestMakeRequestKeepsOtherBodies(t *testing.T) {
	for name, body := range map[string]string{
		"plain text":            "upstream connect error",
		"empty":                 "",
		"JSON without error":    `{"message":"denied"}`,
		"blank error":           `{"error":" ","longDescription":["details"]}`,
		"error of another type": `{"error":{"message":"denied"}}`,
		"JSON array":            `["denied"]`,
	} {
		t.Run(name, func(t *testing.T) {
			err := requestError(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(body))
			})
			assert.Equal(t, ErrFailReqStatus(http.StatusBadGateway, body).Error(), err.Error())
		})
	}
}

func TestServerErrorMessage(t *testing.T) {
	for name, tt := range map[string]struct{ body, want string }{
		"details repeat the error":  {`{"error":"denied","longDescription":["denied"]}`, "denied"},
		"error ends with a period":  {`{"error":"Denied.","longDescription":["No access."]}`, "Denied: No access."},
		"several details":           {`{"error":"Denied","longDescription":["No access.","Ask an admin."]}`, "Denied: No access. Ask an admin."},
		"line breaks":               {`{"error":"Denied\n\tby policy"}`, "Denied by policy"},
		"terminal escape sequences": {`{"error":"\u001b[2Jden\u200bied\u0007"}`, "[2Jdenied"},
	} {
		t.Run(name, func(t *testing.T) {
			parsed, ok := parseServerError([]byte(tt.body))
			require.True(t, ok)
			assert.Equal(t, tt.want, parsed.message())
		})
	}
}

// Login reads /api/token itself instead of using MakeRequest.
func TestParseTokenResponseShowsServerError(t *testing.T) {
	recorder := httptest.NewRecorder()
	httputil.WriteMeshkitError(recorder, errors.New("meshery-server-1000", errors.Alert,
		[]string{"Session expired"}, []string{strings.Repeat("y", maxErrorBodyBytes)},
		[]string{"The token is too old."}, []string{"Sign in again."}), http.StatusUnauthorized)

	_, err := parseTokenResponse(recorder.Result())
	require.Error(t, err)
	assert.Equal(t, ErrFailReqStatusCode, errors.GetCode(err))
	assert.Contains(t, errors.GetLDescription(err), "Server emitted an error: Session expired: y")
	assert.NotContains(t, errors.GetLDescription(err), "{")
	assert.LessOrEqual(t, strings.Count(errors.GetLDescription(err), "y"), maxErrorBodyBytes-len("Session expired: "))
	assert.Equal(t, "Sign in again.", errors.GetRemedy(err))
}
