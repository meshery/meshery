package adapter

import (
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/errors"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// eventStreamResponder answers like an HTTP endpoint with the given status,
// content type and body.
func eventStreamResponder(status int, contentType, body string) httpmock.Responder {
	return func(*http.Request) (*http.Response, error) {
		resp := httpmock.NewStringResponse(status, body)
		resp.Header.Set("Content-Type", contentType)
		return resp, nil
	}
}

// waitWithDeadline fails the test instead of letting a wait function run until
// its 20 minute timer.
func waitWithDeadline(t *testing.T, wait func() error) error {
	t.Helper()

	done := make(chan error, 1)
	go func() { done <- wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		require.FailNow(t, "still waiting after the event stream ended")
		return nil
	}
}

// TestWaitForResponseOnEventStream verifies that the wait functions report the
// result of an operation, and fail right away when no result can arrive.
func TestWaitForResponseOnEventStream(t *testing.T) {
	const sse = "text/event-stream"

	type waitFunc func(*config.MesheryCtlConfig, string, string) (string, error)
	commands := []struct {
		name       string
		wait       waitFunc
		arg        string
		query      string
		success    string
		failure    string
		streamCode string
		failedCode string
	}{
		{
			name:       "deploy",
			wait:       waitForDeployResponse,
			arg:        "mesh is now installed",
			query:      "cli_deploy",
			success:    `data: {"summary":"done","details":"mesh is now installed"}` + "\n\n",
			failure:    `data: {"summary":"failed","details":"Error installing"}` + "\n\n",
			streamCode: ErrCreatingDeployResponseStreamCode,
			failedCode: ErrFailedDeployingMeshCode,
		},
		{
			name:       "validate",
			wait:       waitForValidateResponse,
			arg:        "smi",
			query:      "cli_validate",
			success:    `data: {"summary":"Smi conformance test completed successfully","details":"passed"}` + "\n\n",
			failure:    `data: {"summary":"failed","details":"error running tests"}` + "\n\n",
			streamCode: ErrCreatingValidateResponseStreamCode,
			failedCode: ErrSMIConformanceTestsFailedCode,
		},
	}

	for _, command := range commands {
		tests := []struct {
			name        string
			status      int
			contentType string
			body        string
			wantCode    string
		}{
			{name: "result arrives", status: http.StatusOK, contentType: sse, body: command.success},
			{name: "operation fails", status: http.StatusOK, contentType: sse, body: command.failure, wantCode: command.failedCode},
			{name: "stream ends without a result", status: http.StatusOK, contentType: sse, body: `data: {"summary":"working"}` + "\n\n", wantCode: command.streamCode},
			{name: "response is not an event stream", status: http.StatusOK, contentType: "text/html", body: "<html></html>\n", wantCode: command.streamCode},
			{name: "stream can't be opened", status: http.StatusNotFound, contentType: "text/plain", body: "404\n", wantCode: command.streamCode},
		}

		for _, tt := range tests {
			t.Run(command.name+"/"+tt.name, func(t *testing.T) {
				testContext := utils.InitTestEnvironment(t)
				defer utils.StopMockery(t)
				_ = utils.SetupMeshkitLoggerTesting(t, false)
				utils.TokenFlag = utils.GetToken(t)

				mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
				require.NoError(t, err)

				httpmock.RegisterResponder("GET", testContext.BaseURL+"/api/system/adapter/events?client="+command.query,
					eventStreamResponder(tt.status, tt.contentType, tt.body))

				err = waitWithDeadline(t, func() error {
					_, err := command.wait(mctlCfg, command.arg, "")
					return err
				})

				if tt.wantCode == "" {
					assert.NoError(t, err)
					return
				}
				assert.Equal(t, tt.wantCode, errors.GetCode(err))
			})
		}
	}
}

// TestWaitIgnoresOtherOperations verifies that a result is only accepted from
// the operation the command started, when the server reports its ID.
func TestWaitIgnoresOtherOperations(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	utils.TokenFlag = utils.GetToken(t)

	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	require.NoError(t, err)

	// Another operation fails first, then this command's operation succeeds.
	body := `data: {"summary":"failed","details":"Error installing","operation_id":"other-op"}` + "\n\n" +
		`data: {"summary":"done","details":"mesh is now installed","operation_id":"my-op"}` + "\n\n"
	httpmock.RegisterResponder("GET", testContext.BaseURL+"/api/system/adapter/events?client=cli_deploy",
		eventStreamResponder(http.StatusOK, "text/event-stream", body))

	err = waitWithDeadline(t, func() error {
		_, err := waitForDeployResponse(mctlCfg, "mesh is now installed", "my-op")
		return err
	})
	assert.NoError(t, err)
}

// TestOperationIDFromResponse verifies reading the operation ID returned by the
// server, and that an older server's empty response gives no ID.
func TestOperationIDFromResponse(t *testing.T) {
	assert.Equal(t, "my-op", operationIDFromResponse(`{"operationId":"my-op"}`))
	assert.Equal(t, "", operationIDFromResponse(""))
	assert.Equal(t, "", operationIDFromResponse("not json"))
}

// openEventStreamResponder serves body on an event stream that stays open
// until the test ends, as the server's stream does.
func openEventStreamResponder(t *testing.T, body string) httpmock.Responder {
	return func(*http.Request) (*http.Response, error) {
		pr, pw := io.Pipe()
		t.Cleanup(func() { _ = pw.Close() })
		go func() { _, _ = io.WriteString(pw, body) }()
		resp := httpmock.NewStringResponse(http.StatusOK, "")
		resp.Body = pr
		resp.Header.Set("Content-Type", "text/event-stream")
		return resp, nil
	}
}

// staggeredEventStreamResponder serves each event gap after the previous one,
// on an event stream that stays open until the test ends.
func staggeredEventStreamResponder(t *testing.T, gap time.Duration, events ...string) httpmock.Responder {
	return func(*http.Request) (*http.Response, error) {
		pr, pw := io.Pipe()
		t.Cleanup(func() { _ = pw.Close() })
		go func() {
			for i, event := range events {
				if i > 0 {
					time.Sleep(gap)
				}
				if _, err := io.WriteString(pw, event); err != nil {
					return
				}
			}
		}()
		resp := httpmock.NewStringResponse(http.StatusOK, "")
		resp.Body = pr
		resp.Header.Set("Content-Type", "text/event-stream")
		return resp, nil
	}
}

// setVetIdleTimeout sets how long istio-vet must stay quiet to count as
// finished, for the rest of the test.
func setVetIdleTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	old := vetIdleTimeout
	vetIdleTimeout = d
	t.Cleanup(func() { vetIdleTimeout = old })
}

// shortVetIdleTimeout makes istio-vet count as finished soon after its last
// event, so tests don't wait out the real quiet period.
func shortVetIdleTimeout(t *testing.T) {
	t.Helper()
	setVetIdleTimeout(t, 100*time.Millisecond)
}

// vetEvents are the events of a clean istio-vet run. They carry the operation
// ID of the validate request, which the Istio adapter has to copy onto each vet
// event for the CLI to count it, and no event type, which means INFO.
const vetEvents = `data: {"operation_id":"my-op","summary":"Vetter: podsinmesh ran successfully","details":"No notes generated"}` + "\n\n" +
	`data: {"operation_id":"my-op","summary":"Vetter: meshversion ran successfully","details":"No notes generated"}` + "\n\n" +
	`data: {"operation_id":"my-op","summary":"Vetter: applabel ran successfully","details":"No notes generated"}` + "\n\n"

// TestWaitForIstioVetResponse verifies that an istio-vet validation ends once
// its events stop, and fails when the adapter reports an error event.
func TestWaitForIstioVetResponse(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		wantCode string
	}{
		{name: "clean run", body: vetEvents},
		{
			name: "warning note",
			body: vetEvents + `data: {"operation_id":"my-op","event_type":1,"summary":"Service reviews has an unnamed port","details":"this is an error-prone setup"}` + "\n\n",
		},
		{
			name:     "vetter reports an error after another succeeds",
			body:     vetEvents + `data: {"operation_id":"my-op","event_type":2,"summary":"Vetter: serviceportprefix reported error","details":"failed to list services"}` + "\n\n",
			wantCode: ErrIstioVetFailedCode,
		},
		{
			name:     "error note",
			body:     vetEvents + `data: {"operation_id":"my-op","event_type":2,"summary":"Dangling route destination host","details":"host reviews.default is not found"}` + "\n\n",
			wantCode: ErrIstioVetFailedCode,
		},
		{
			name:     "cluster sync fails",
			body:     `data: {"operation_id":"my-op","event_type":2,"summary":"Failed to sync: Request timed out","details":"istio service mesh was either not found or is not deployed"}` + "\n\n",
			wantCode: ErrIstioVetFailedCode,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			defer utils.StopMockery(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			utils.TokenFlag = utils.GetToken(t)
			shortVetIdleTimeout(t)

			mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
			require.NoError(t, err)

			httpmock.RegisterResponder("GET", testContext.BaseURL+"/api/system/adapter/events?client=cli_validate",
				openEventStreamResponder(t, tt.body))

			err = waitWithDeadline(t, func() error {
				_, err := waitForValidateResponse(mctlCfg, "istio-vet", "my-op")
				return err
			})

			if tt.wantCode == "" {
				assert.NoError(t, err)
				return
			}
			assert.Equal(t, tt.wantCode, errors.GetCode(err))
		})
	}
}

// TestWaitForIstioVetIgnoresUnrelatedEvents verifies that events of other
// operations, or without an operation ID, neither decide an istio-vet run nor
// start its quiet period. The server sends core events and the events of every
// configured adapter on the same stream.
func TestWaitForIstioVetIgnoresUnrelatedEvents(t *testing.T) {
	// A design save error, which the server publishes without an operation ID.
	unrelatedError := `data: {"event_type":2,"summary":"Error saving design","details":"design not found"}` + "\n\n"
	unrelatedInfo := `data: {"summary":"Adapter connected","details":"meshery-linkerd is up"}` + "\n\n"
	otherOpError := `data: {"operation_id":"other-op","event_type":2,"summary":"Failed to install","details":"timeout"}` + "\n\n"
	vetError := `data: {"operation_id":"my-op","event_type":2,"summary":"Vetter: serviceportprefix reported error","details":"failed to list services"}` + "\n\n"

	tests := []struct {
		name     string
		gap      time.Duration
		events   []string
		wantCode string
	}{
		{name: "error without an operation ID before a clean run", events: []string{unrelatedError, vetEvents}},
		{name: "error of another operation before a clean run", events: []string{otherOpError, vetEvents}},
		{
			// The gap is longer than the quiet period: if the unrelated event
			// started it, the run would succeed before the vet error arrives.
			name:     "event without an operation ID before the vet result",
			gap:      500 * time.Millisecond,
			events:   []string{unrelatedInfo, vetError},
			wantCode: ErrIstioVetFailedCode,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			defer utils.StopMockery(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			utils.TokenFlag = utils.GetToken(t)
			setVetIdleTimeout(t, 300*time.Millisecond)

			mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
			require.NoError(t, err)

			httpmock.RegisterResponder("GET", testContext.BaseURL+"/api/system/adapter/events?client=cli_validate",
				staggeredEventStreamResponder(t, tt.gap, tt.events...))

			err = waitWithDeadline(t, func() error {
				_, err := waitForValidateResponse(mctlCfg, "istio-vet", "my-op")
				return err
			})

			if tt.wantCode == "" {
				assert.NoError(t, err)
				return
			}
			assert.Equal(t, tt.wantCode, errors.GetCode(err))
		})
	}
}

// TestWaitForIstioVetQuietPeriodRestarts verifies that each vet event restarts
// the quiet period, so a result that arrives within it of the previous event
// still counts even when it comes later than one quiet period after the first.
func TestWaitForIstioVetQuietPeriodRestarts(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	utils.TokenFlag = utils.GetToken(t)
	// Events arrive at 0, 200 and 400ms. With a fixed 300ms period the run
	// would end at 300ms; restarted, it ends at 500ms, after the error.
	setVetIdleTimeout(t, 300*time.Millisecond)

	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	require.NoError(t, err)

	httpmock.RegisterResponder("GET", testContext.BaseURL+"/api/system/adapter/events?client=cli_validate",
		staggeredEventStreamResponder(t, 200*time.Millisecond,
			`data: {"operation_id":"my-op","summary":"Vetter: podsinmesh ran successfully","details":"No notes generated"}`+"\n\n",
			`data: {"operation_id":"my-op","summary":"Vetter: meshversion ran successfully","details":"No notes generated"}`+"\n\n",
			`data: {"operation_id":"my-op","event_type":2,"summary":"Vetter: applabel reported error","details":"failed to list pods"}`+"\n\n",
		))

	err = waitWithDeadline(t, func() error {
		_, err := waitForValidateResponse(mctlCfg, "istio-vet", "my-op")
		return err
	})
	assert.Equal(t, ErrIstioVetFailedCode, errors.GetCode(err))
}
