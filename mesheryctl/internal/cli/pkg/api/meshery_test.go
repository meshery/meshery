package api

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
)

type makeRequestTestCase struct {
	name             string
	httpMethod       string
	urlPath          string
	hasToken         bool
	expectedResponse *http.Response
	expectedError    error
}

func TestMakeRequest_Failures(t *testing.T) {

	testContext := utils.InitTestEnvironment(t)

	tests := []makeRequestTestCase{
		{
			name:             "Given no token provided when received a GET request then an error is returned",
			httpMethod:       http.MethodGet,
			urlPath:          "/",
			hasToken:         false,
			expectedResponse: nil,
			expectedError:    utils.ErrAttachAuthToken(fmt.Errorf("Not Set does not exist")),
		},
		{
			name:             "Given server not reachable when received a GET request then an error is returned",
			httpMethod:       http.MethodGet,
			urlPath:          "/",
			hasToken:         true,
			expectedResponse: nil,
			expectedError: func() error {
				errCtx := fmt.Sprintf("Unable to connect to Meshery server at %s (current context).", testContext.BaseURL)
				failedReqErr := utils.ErrFailRequest(fmt.Errorf("%s", errCtx))
				errRemediation := errors.GetRemedy(failedReqErr)
				return utils.ErrFailRequest(fmt.Errorf("%s\n%s\n%s", errCtx, errRemediation, generateErrorReferenceDetails("ErrFailRequestCode", utils.ErrFailRequestCode)))
			}(),
		},
	}

	for _, tt := range tests {

		t.Run(tt.name, func(t *testing.T) {

			if tt.hasToken {
				utils.TokenFlag = utils.GetToken(t)
			}

			url := testContext.BaseURL + tt.urlPath

			httpmock.RegisterResponder(tt.httpMethod, url, nil)

			defer func() {
				utils.TokenFlag = "Not Set"
			}()

			_ = utils.SetupMeshkitLoggerTesting(t, false)

			resp, err := makeRequest(url, tt.httpMethod, nil, nil)
			if tt.expectedError != nil {
				utils.AssertMeshkitErrorsEqual(t, tt.expectedError, err)
			} else {
				assert.Equal(t, tt.expectedResponse, resp)
			}

		})
	}
}

func TestGenerateErrorReferenceDetails(t *testing.T) {
	tests := []struct {
		name              string
		referenceCodeName string
		code              string
		expected          string
	}{
		{
			name:              "standard hyphenated error code",
			referenceCodeName: "ErrFailRequestCode",
			code:              "mesheryctl-1090",
			expected:          "\nFor additional details see https://docs.meshery.io/reference/error-codes#ErrFailRequestCode-1090",
		},
		{
			name:              "multi-segment prefix extracts final numeric suffix",
			referenceCodeName: "ErrFailRequestCode",
			code:              "meshkit-errors-1090",
			expected:          "\nFor additional details see https://docs.meshery.io/reference/error-codes#ErrFailRequestCode-1090",
		},
		{
			name:              "hyphenless error code does not panic",
			referenceCodeName: "ErrFailRequestCode",
			code:              "1090",
			expected:          "\nFor additional details see https://docs.meshery.io/reference/error-codes#ErrFailRequestCode-1090",
		},
		{
			name:              "empty error code omits trailing hyphen",
			referenceCodeName: "ErrFailRequestCode",
			code:              "",
			expected:          "\nFor additional details see https://docs.meshery.io/reference/error-codes#ErrFailRequestCode",
		},
		{
			name:              "trailing hyphen falls back to original code",
			referenceCodeName: "ErrFailRequestCode",
			code:              "mesheryctl-",
			expected:          "\nFor additional details see https://docs.meshery.io/reference/error-codes#ErrFailRequestCode-mesheryctl-",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := generateErrorReferenceDetails(tc.referenceCodeName, tc.code)
			if got != tc.expected {
				t.Fatalf("generateErrorReferenceDetails(%q, %q) = %q, want %q", tc.referenceCodeName, tc.code, got, tc.expected)
			}
		})
	}
}

// utils.InitTestEnvironment swaps http.DefaultTransport for the whole test binary. The
// httptest-based tests in this package only reach their server if that swap is undone
// when the test that made it ends, whatever order -shuffle runs them in.
func TestInitTestEnvironmentDeactivatesHTTPMockWhenTestEnds(t *testing.T) {
	t.Run("caller", func(t *testing.T) {
		testContext := utils.InitTestEnvironment(t)
		if http.DefaultTransport != httpmock.DefaultTransport {
			t.Fatal("InitTestEnvironment did not activate httpmock")
		}
		httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/system/version",
			httpmock.NewStringResponder(http.StatusOK, `{}`))
	})

	if http.DefaultTransport == httpmock.DefaultTransport {
		t.Error("httpmock is still active after the test that called InitTestEnvironment ended")
	}
	if n := httpmock.DefaultTransport.NumResponders(); n != 0 {
		t.Errorf("%d httpmock responder(s) left registered after the test that called InitTestEnvironment ended", n)
	}
}
