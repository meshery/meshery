package api

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/errors"
	"github.com/spf13/viper"
)

// Fetch sends a GET request to the given URL and unmarshals the JSON response body into T.
func Fetch[T any](url string) (*T, error) {
	resp, err := makeRequest(url, http.MethodGet, nil, nil)
	if err != nil {
		return nil, err
	}
	return GenerateDataFromBodyResponse[T](resp)
}

func FetchData(url string) ([]byte, error) {
	resp, err := makeRequest(url, http.MethodGet, nil, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, utils.ErrReadFromBody(err)
	}

	return data, nil
}

func Delete(url string) (*http.Response, error) {
	return makeRequest(url, http.MethodDelete, nil, nil)
}

// Add sends a POST request to the given URL path with the provided body and optional headers.
// headers may be nil. Header keys/values will be added to the http.Request before dispatch.
func Add(url string, body io.Reader, headers map[string]string) (*http.Response, error) {
	return makeRequest(url, http.MethodPost, body, headers)
}

// AddWithContext sends a POST request to the given URL path with the provided
// context, body, and optional headers. A context deadline bounds both waiting
// for response headers and reading the returned response body.
func AddWithContext(ctx context.Context, url string, body io.Reader, headers map[string]string) (*http.Response, error) {
	return makeRequestWithContext(ctx, url, http.MethodPost, body, headers)
}

// Update sends a PUT request to the given URL path with the provided body and optional headers.
// headers may be nil. Header keys/values will be added to the http.Request before dispatch.
func Update(url string, body io.Reader, headers map[string]string) (*http.Response, error) {
	return makeRequest(url, http.MethodPut, body, headers)
}

func GenerateDataFromBodyResponse[T any](response *http.Response) (*T, error) {
	if response == nil || response.Body == nil {
		return nil, ErrGenerateDataForInvalidResponse()
	}

	defer func() { _ = response.Body.Close() }()

	data, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, utils.ErrReadFromBody(err)
	}

	var apiResult T
	err = json.Unmarshal(data, &apiResult)
	if err != nil {
		utils.Log.Debugf("Error unmarshalling Api response\nData: %s\nType: %T\n", string(data), apiResult)
		return nil, utils.ErrUnmarshal(err)
	}

	return &apiResult, nil
}

// Send a Http request to meshery server from mesheryctl cli
func makeRequest(urlPath string, httpMethod string, body io.Reader, headers map[string]string) (*http.Response, error) {
	return makeRequestWithContext(context.Background(), urlPath, httpMethod, body, headers)
}

func makeRequestWithContext(ctx context.Context, urlPath string, httpMethod string, body io.Reader, headers map[string]string) (*http.Response, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		return nil, utils.ErrLoadConfig(err)
	}

	currentContext, err := mctlCfg.GetCurrentContext()
	if err != nil {
		return nil, utils.ErrLoadConfig(err)
	}

	if err := mctlCfg.ValidateEndpoint(currentContext); err != nil {
		return nil, err
	}

	baseUrl := mctlCfg.GetBaseMesheryURL()

	utils.Log.Debugf("%s %s/%s\n", httpMethod, baseUrl, urlPath)

	req, err := utils.NewRequest(httpMethod, fmt.Sprintf("%s/%s", baseUrl, urlPath), body)
	if err != nil {
		return nil, err
	}
	req = req.WithContext(ctx)

	// Add any provided headers to the request. This is important for callers
	// that construct bodies externally (e.g., multipart form) and need to
	// preserve Content-Type or other headers.
	for k, v := range headers {
		if http.CanonicalHeaderKey(k) == "Content-Type" {
			// Ensure we set Content-Type directly (replace any existing)
			req.Header.Set(k, v)
		} else {
			req.Header.Add(k, v)
		}
	}

	resp, err := utils.MakeRequest(req)
	if err != nil {
		code := errors.GetCode(err)
		if (code == utils.ErrFailRequestCode || code == utils.ErrReadResponseBodyCode) && stderrors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, utils.ErrFailRequest(fmt.Errorf("request to Meshery server at %s timed out: %w", baseUrl, context.DeadlineExceeded))
		}
		if code == utils.ErrFailRequestCode && !stderrors.Is(ctx.Err(), context.Canceled) {
			currentContext := mctlCfg.Contexts[mctlCfg.CurrentContext]
			endpoint := currentContext.GetEndpoint()
			errCtx := fmt.Sprintf("Unable to connect to Meshery server at %s (current context).", endpoint)
			failedReqErr := utils.ErrFailRequest(fmt.Errorf("%s", errCtx))
			errRemediation := errors.GetRemedy(failedReqErr)
			return nil, utils.ErrFailRequest(fmt.Errorf("%s\n%s\n%s", errCtx, errRemediation, generateErrorReferenceDetails("ErrFailRequestCode", utils.ErrFailRequestCode)))
		}

		return nil, err
	}

	return resp, nil
}

func generateErrorReferenceDetails(referenceCodeName, code string) string {
	codeNumber := code
	if idx := strings.LastIndex(code, "-"); idx != -1 {
		if suffix := code[idx+1:]; suffix != "" {
			codeNumber = suffix
		}
	}
	if codeNumber == "" {
		return fmt.Sprintf("\nFor additional details see https://docs.meshery.io/reference/error-codes#%s", referenceCodeName)
	}
	return fmt.Sprintf("\nFor additional details see https://docs.meshery.io/reference/error-codes#%s-%s", referenceCodeName, codeNumber)
}
