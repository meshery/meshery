package display

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
)

func TestListAsyncPagination(t *testing.T) {
	type items struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}

	type apiResponse struct {
		Code  int     `json:"code"`
		Items []items `json:"items"`
	}

	tests := []struct {
		name             string
		displayData      DisplayDataAsync
		processDataFunc  listRowBuilder[[]items]
		urlPath          string
		expectedError    error
		exceptedResponse string
		apiResponse      apiResponse
		hasToken         bool
	}{
		{
			name: "Given_All_Requirements_Met_When_ListAsyncPagination_Then_Successful_Response",
			displayData: DisplayDataAsync{
				PageSize:         2,
				Page:             1,
				UrlPath:          "test",
				DataType:         "items",
				DisplayCountOnly: false,
				IsPage:           true,
				Header:           []string{"ID", "Name"},
			},
			processDataFunc: func(data *[]items) ([][]string, int64) {
				return [][]string{{"1", "Item1"}, {"2", "Item2"}}, 2
			},
			urlPath: "/test?page=0&pagesize=2",
			apiResponse: apiResponse{
				Code: 200,
				Items: []items{
					{ID: "1", Name: "Item1"},
					{ID: "2", Name: "Item2"},
				},
			},
			exceptedResponse: "Total number of items: 2\nPage: 1\n\x1b[1mID\x1b[0m  \x1b[1mNAME \x1b[0m  \n  1   Item1  \n  2   Item2  \n",
			expectedError:    nil,
			hasToken:         true,
		},
		{
			name: "Given_All_Requirements_Met_When_ListAsyncPagination_Then_Successful_Count_Response",
			displayData: DisplayDataAsync{
				PageSize:         2,
				Page:             1,
				UrlPath:          "test",
				DataType:         "items",
				DisplayCountOnly: true,
				IsPage:           false,
				Header:           []string{"ID", "Name"},
			},
			processDataFunc: func(data *[]items) ([][]string, int64) {
				return [][]string{{"1", "Item1"}, {"2", "Item2"}}, 2
			},
			urlPath: "/test?page=0&pagesize=2",
			apiResponse: apiResponse{
				Code: 200,
				Items: []items{
					{ID: "1", Name: "Item1"},
					{ID: "2", Name: "Item2"},
				},
			},
			exceptedResponse: "Total number of items: 2\n",
			expectedError:    nil,
			hasToken:         true,
		},
		{
			name: "Given_All_Requirements_Met_When_ListAsyncPagination_Then_Successful_Count_Empty_Response",
			displayData: DisplayDataAsync{
				PageSize:         2,
				Page:             1,
				UrlPath:          "test",
				DataType:         "items",
				DisplayCountOnly: true,
				IsPage:           false,
				Header:           []string{"ID", "Name"},
			},
			processDataFunc: func(data *[]items) ([][]string, int64) {
				return [][]string{}, 0
			},
			urlPath: "/test?page=0&pagesize=2",
			apiResponse: apiResponse{
				Code:  200,
				Items: []items{},
			},
			exceptedResponse: "No items found\n",
			expectedError:    nil,
			hasToken:         true,
		},
		{
			name: "Given_Missing_Token_When_ListAsyncPagination_Then_Error_Returned",
			displayData: DisplayDataAsync{
				PageSize:         2,
				Page:             1,
				UrlPath:          "test",
				DataType:         "items",
				DisplayCountOnly: true,
				IsPage:           false,
				Header:           []string{"ID", "Name"},
			},
			processDataFunc: func(data *[]items) ([][]string, int64) {
				return [][]string{}, 0
			},
			urlPath: "/test?page=0&pagesize=2",
			apiResponse: apiResponse{
				Code:  400,
				Items: []items{},
			},
			exceptedResponse: "",
			expectedError:    utils.ErrAttachAuthToken(fmt.Errorf("Not Set does not exist")),
			hasToken:         false,
		},
		{
			name: "Given_Meshery_Server_Is_Not_Reachable_When_ListAsyncPagination_Then_Error_Returned",
			displayData: DisplayDataAsync{
				PageSize:         2,
				Page:             1,
				UrlPath:          "test",
				DataType:         "items",
				DisplayCountOnly: true,
				IsPage:           false,
				Header:           []string{"ID", "Name"},
			},
			processDataFunc: func(data *[]items) ([][]string, int64) {
				return [][]string{}, 0
			},
			urlPath: "/test?page=0&pagesize=2",
			apiResponse: apiResponse{
				Code:  302,
				Items: []items{},
			},
			exceptedResponse: "",
			expectedError:    utils.ErrInvalidToken(),
			hasToken:         true,
		},
	}

	utils.SetupContextEnv(t)
	utils.StartMockery(t)
	testContext := utils.NewTestHelper(t)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.hasToken {
				utils.TokenFlag = utils.GetToken(t)
			}

			mApiResponse, err := json.Marshal(tt.apiResponse.Items)
			if err != nil {
				t.Fatalf("Failed to marshal API response: %v", err)
			}

			url := testContext.BaseURL + tt.urlPath

			httpmock.RegisterResponder("GET", url,
				httpmock.NewStringResponder(tt.apiResponse.Code, string(mApiResponse)))

			originalStdout := os.Stdout

			// Create a pipe to capture output.
			reader, writer, _ := os.Pipe()
			os.Stdout = writer

			// Restore stdout at the end of the test.
			defer func() {
				os.Stdout = originalStdout
				utils.TokenFlag = "Not Set"
			}()

			_ = utils.SetupMeshkitLoggerTesting(t, false)

			err = ListAsyncPagination(tt.displayData, tt.processDataFunc)

			if tt.expectedError != nil {
				assert.EqualError(t, err, tt.expectedError.Error())
			} else {
				_ = writer.Close()

				// Read captured output.
				var buf bytes.Buffer
				_, _ = buf.ReadFrom(reader)
				output := buf.String()

				// Clean both actual and expected output to remove ANSI code and normalize formatting
				cleanedActual := utils.CleanStringFromHandlePagination(output)
				cleanExpected := utils.CleanStringFromHandlePagination(tt.exceptedResponse)
				assert.Equal(t, cleanExpected, cleanedActual)
				assert.NoError(t, err)
			}
		})
	}
}

func TestPromptAsyncPagination(t *testing.T) {
	type testItem struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}

	type promptAPIResponse struct {
		Items []testItem `json:"items"`
	}

	extractItems := func(data *promptAPIResponse) ([]testItem, int64) {
		return data.Items, int64(len(data.Items))
	}

	formatLabel := func(rows []testItem) []string {
		labels := []string{}
		for _, r := range rows {
			labels = append(labels, fmt.Sprintf("%s (%s)", r.Name, r.ID))
		}
		return labels
	}

	tests := []struct {
		name           string
		page           int
		searchTerm     string
		errNotFoundMsg string
		apiItems       []testItem
		apiStatusCode  int
		hasToken       bool
		expectError    bool
		expectItem     *testItem
		errContains    string
		errIs          error
		errCode        string
	}{
		{
			name:           "Given_Zero_Results_When_PromptAsyncPagination_Then_ErrNotFound",
			searchTerm:     "nonexistent",
			errNotFoundMsg: "No model with name 'nonexistent' found",
			apiItems:       []testItem{},
			apiStatusCode:  200,
			hasToken:       true,
			expectError:    true,
			errContains:    "No model with name 'nonexistent' found",
		},
		{
			name:          "Given_Empty_Later_Page_When_PromptAsyncPagination_Then_No_More_Items",
			page:          1,
			searchTerm:    "stale-results",
			apiItems:      []testItem{},
			apiStatusCode: 200,
			hasToken:      true,
			expectError:   true,
			errContains:   "No more items available",
			errIs:         ErrNoMoreItems,
			errCode:       "mesheryctl-1296",
		},
		{
			name:       "Given_Single_Result_When_PromptAsyncPagination_Then_AutoSelect",
			searchTerm: "istio",
			apiItems: []testItem{
				{ID: "abc-123", Name: "Istio Base"},
			},
			apiStatusCode: 200,
			hasToken:      true,
			expectError:   false,
			expectItem:    &testItem{ID: "abc-123", Name: "Istio Base"},
		},
		{
			name:          "Given_Missing_Token_When_PromptAsyncPagination_Then_AuthError",
			searchTerm:    "istio",
			apiItems:      []testItem{},
			apiStatusCode: 400,
			hasToken:      false,
			expectError:   true,
			errContains:   "Not Set does not exist",
		},
		{
			name:          "Given_Invalid_Token_When_PromptAsyncPagination_Then_InvalidTokenError",
			searchTerm:    "istio",
			apiItems:      []testItem{},
			apiStatusCode: 302,
			hasToken:      true,
			expectError:   true,
		},
	}

	utils.SetupContextEnv(t)
	utils.StartMockery(t)
	testContext := utils.NewTestHelper(t)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.hasToken {
				utils.TokenFlag = utils.GetToken(t)
			}

			defer func() {
				utils.TokenFlag = "Not Set"
			}()

			mApiResponse, err := json.Marshal(promptAPIResponse{Items: tt.apiItems})
			if err != nil {
				t.Fatalf("Failed to marshal API response: %v", err)
			}

			mockURL := fmt.Sprintf("%s/test?page=%d&pagesize=10&search=%s", testContext.BaseURL, tt.page, tt.searchTerm)
			httpmock.RegisterResponder("GET", mockURL,
				httpmock.NewStringResponder(tt.apiStatusCode, string(mApiResponse)))

			_ = utils.SetupMeshkitLoggerTesting(t, false)

			var result testItem
			err = PromptAsyncPagination(
				DisplayDataAsync{
					UrlPath:        "test",
					Page:           tt.page + 1,
					SearchTerm:     tt.searchTerm,
					ErrNotFoundMsg: tt.errNotFoundMsg,
				},
				formatLabel,
				extractItems,
				&result,
			)

			if tt.expectError {
				if !assert.Error(t, err) {
					return
				}
				if tt.errIs != nil {
					assert.ErrorIs(t, err, tt.errIs)
				}
				if tt.errContains != "" {
					assert.ErrorContains(t, err, tt.errContains)
				}
				if tt.errCode != "" {
					assert.Equal(t, tt.errCode, errors.GetCode(err))
				}
			} else {
				assert.NoError(t, err)
				if tt.expectItem != nil {
					assert.Equal(t, tt.expectItem.ID, result.ID)
					assert.Equal(t, tt.expectItem.Name, result.Name)
				}
			}
		})
	}
}

func TestListAsyncPaginationErrorNamesTheRequestedPage(t *testing.T) {
	utils.SetupContextEnv(t)
	utils.StartMockery(t)
	testContext := utils.NewTestHelper(t)
	utils.TokenFlag = utils.GetToken(t)
	defer func() { utils.TokenFlag = "Not Set" }()
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	// --page is one-based, the API's page parameter is zero-based.
	for _, page := range []int{1, 3} {
		t.Run(fmt.Sprintf("page %d", page), func(t *testing.T) {
			httpmock.RegisterResponder("GET",
				fmt.Sprintf("%s/test?page=%d&pagesize=2", testContext.BaseURL, page-1),
				httpmock.NewStringResponder(500, `{"error":"boom"}`))

			err := ListAsyncPagination(DisplayDataAsync{
				PageSize: 2,
				Page:     page,
				UrlPath:  "test",
				DataType: "items",
				IsPage:   true,
				Header:   []string{"ID"},
			}, func(data *[]struct{}) ([][]string, int64) { return nil, 0 })

			assert.Error(t, err)
			assert.Contains(t, err.Error(), fmt.Sprintf("failed to fetch data for page %d:", page))
		})
	}
}

func TestHandlePaginationAsyncErrorNamesTheLaterPage(t *testing.T) {
	utils.SetupContextEnv(t)
	utils.StartMockery(t)
	testContext := utils.NewTestHelper(t)
	utils.TokenFlag = utils.GetToken(t)
	defer func() { utils.TokenFlag = "Not Set" }()
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	// Page 1 (API page 0) loads, the handler asks for the next page, and page 2
	// (API page 1) fails, so the error must name the page reached by the loop.
	httpmock.RegisterResponder("GET", testContext.BaseURL+"/test?page=0&pagesize=2",
		httpmock.NewStringResponder(200, `[]`))
	httpmock.RegisterResponder("GET", testContext.BaseURL+"/test?page=1&pagesize=2",
		httpmock.NewStringResponder(500, `{"error":"boom"}`))

	var handled []int
	err := HandlePaginationAsync(DisplayDataAsync{
		PageSize: 2,
		Page:     1,
		UrlPath:  "test",
		DataType: "items",
		IsPage:   true,
	}, func(_ *[]struct{}, currentPage int, _ int) (bool, error) {
		handled = append(handled, currentPage)
		return true, nil
	})

	assert.Equal(t, []int{0}, handled, "only the first page should reach the handler")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to fetch data for page 2:")
}

func TestHandlePaginationAsyncDoesNotClearNonTerminalStdout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake clear shell script is POSIX-only")
	}

	utils.SetupContextEnv(t)
	utils.StartMockery(t)
	testContext := utils.NewTestHelper(t)
	utils.TokenFlag = utils.GetToken(t)
	defer func() { utils.TokenFlag = "Not Set" }()
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	httpmock.RegisterResponder("GET", testContext.BaseURL+"/test?page=1&pagesize=2",
		httpmock.NewStringResponder(200, "[]"))

	binDir := t.TempDir()
	marker := filepath.Join(binDir, "clear-called")
	fakeClear := filepath.Join(binDir, "clear")
	script := "#!/bin/sh\n: > \"" + marker + "\"\nprintf \"CLEARED\"\n"
	if err := os.WriteFile(fakeClear, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake clear: %v", err)
	}
	t.Setenv("PATH", binDir)

	origStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("open stdout pipe: %v", err)
	}
	os.Stdout = w
	t.Cleanup(func() {
		os.Stdout = origStdout
		_ = r.Close()
		_ = w.Close()
	})

	err = HandlePaginationAsync(DisplayDataAsync{
		PageSize: 2,
		Page:     2,
		UrlPath:  "test",
		DataType: "items",
		IsPage:   true,
	}, func(_ *[]struct{}, _ int, _ int) (bool, error) {
		return false, nil
	})
	assert.NoError(t, err)

	_ = w.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r)
	assert.Empty(t, buf.String(), "page 2 should not write clear sequences to non-terminal stdout")
	_, statErr := os.Stat(marker)
	assert.True(t, os.IsNotExist(statErr), "page 2 should not invoke clear when stdout is not a terminal")
}
