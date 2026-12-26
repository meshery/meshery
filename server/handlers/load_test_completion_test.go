package handlers

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/stretchr/testify/require"
)

type completionTestProvider struct {
	models.Provider
	failURL string
}

func (p *completionTestProvider) PublishResults(_ *http.Request, result *models.MesheryResult, _ string) (string, error) {
	if result.Result["URL"] == p.failURL && p.failURL != "" {
		return "", errors.New("simulated result persistence failure")
	}
	return uuid.Must(uuid.NewV4()).String(), nil
}

func decodeLoadTestSSE(t *testing.T, body string) []*models.LoadTestResponse {
	t.Helper()
	var responses []*models.LoadTestResponse
	scanner := bufio.NewScanner(strings.NewReader(body))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var response models.LoadTestResponse
		require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &response))
		responses = append(responses, &response)
	}
	require.NoError(t, scanner.Err())
	return responses
}

func requireSingleFinalCompletion(t *testing.T, responses []*models.LoadTestResponse) {
	t.Helper()
	var completions int
	for i, response := range responses {
		if response.Status == models.LoadTestComplete {
			completions++
			require.Equal(t, len(responses)-1, i, "completion must be the last SSE event")
		}
	}
	require.Equal(t, 1, completions, "each execution must emit one completion event")
}

func TestLoadTestStreamEmitsCompleteAfterAllTargetsAndContextsIncludingFailures(t *testing.T) {
	firstTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer firstTarget.Close()
	secondTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer secondTarget.Close()
	failedTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer failedTarget.Close()

	options := func(targetURL string) *models.LoadTestOptions {
		return &models.LoadTestOptions{
			URL: targetURL, HTTPNumThreads: 1, HTTPQPS: 5, Duration: time.Second,
			LoadGenerator: models.FortioLG, AllowInitialErrors: true,
		}
	}
	targets := []loadTestTarget{
		{clientIndex: 0, options: options(firstTarget.URL)},
		{clientIndex: 1, options: options(failedTarget.URL)},
		{clientIndex: 2, options: options(secondTarget.URL)},
	}
	ctx := context.WithValue(context.Background(), models.KubeClustersKey, []models.K8sContext{
		{Name: "first-context"},
		{Name: "second-context"},
	})
	req := httptest.NewRequest(http.MethodGet, "/load-test", nil).WithContext(ctx)
	recorder := httptest.NewRecorder()
	h := &Handler{log: newTestLogger(t)}

	h.loadTestHelperHandler(recorder, req, "", "completion-test", "", "", &models.Preference{}, targets, &completionTestProvider{failURL: failedTarget.URL}, nil)

	require.Equal(t, "text/event-stream", recorder.Header().Get("Content-Type"))
	responses := decodeLoadTestSSE(t, recorder.Body.String())
	requireSingleFinalCompletion(t, responses)
	var successes, failures int
	for _, response := range responses {
		switch response.Status {
		case models.LoadTestSuccess:
			successes++
		case models.LoadTestError:
			failures++
		}
	}
	require.Equal(t, 4, successes, "both reachable targets should emit a result for each context")
	require.Equal(t, 2, failures, "a failed target in each context should not end the run")
}
