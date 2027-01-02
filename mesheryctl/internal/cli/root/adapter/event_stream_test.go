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

// vetEvents are vetter results of an istio-vet run. They carry the operation
// ID of the validate request, which the Istio adapter has to copy onto each vet
// event for the CLI to count it, and no event type, which means INFO.
const vetEvents = `data: {"operation_id":"my-op","summary":"Vetter: podsinmesh ran successfully","details":"No notes generated"}` + "\n\n" +
	`data: {"operation_id":"my-op","summary":"Vetter: meshversion ran successfully","details":"No notes generated"}` + "\n\n" +
	`data: {"operation_id":"my-op","summary":"Vetter: applabel ran successfully","details":"No notes generated"}` + "\n\n"

// vetCompleted is the event the Istio adapter sends after the last vetter.
const vetCompleted = `data: {"operation_id":"my-op","summary":"Istio vet completed","details":"All vetters have reported"}` + "\n\n"

// vetError is a vetter that could not run.
const vetError = `data: {"operation_id":"my-op","event_type":2,"summary":"Vetter: serviceportprefix reported error","details":"failed to list services"}` + "\n\n"

// TestWaitForIstioVetResponse verifies that an istio-vet validation succeeds on
// the adapter's completion event, and fails when the adapter reports an error
// event.
func TestWaitForIstioVetResponse(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		wantCode string
	}{
		{name: "clean run", body: vetEvents + vetCompleted},
		{
			name: "warning note",
			body: vetEvents + `data: {"operation_id":"my-op","event_type":1,"summary":"Service reviews has an unnamed port","details":"this is an error-prone setup"}` + "\n\n" + vetCompleted,
		},
		{
			name:     "vetter reports an error after another succeeds",
			body:     vetEvents + vetError + vetCompleted,
			wantCode: ErrIstioVetFailedCode,
		},
		{
			name:     "error note",
			body:     vetEvents + `data: {"operation_id":"my-op","event_type":2,"summary":"Dangling route destination host","details":"host reviews.default is not found"}` + "\n\n" + vetCompleted,
			wantCode: ErrIstioVetFailedCode,
		},
		{
			name:     "cluster sync fails",
			body:     `data: {"operation_id":"my-op","event_type":2,"summary":"Failed to sync: Request timed out","details":"istio service mesh was either not found or is not deployed"}` + "\n\n" + vetCompleted,
			wantCode: ErrIstioVetFailedCode,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			defer utils.StopMockery(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			utils.TokenFlag = utils.GetToken(t)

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

// TestWaitForIstioVetNeedsCompletionEvent verifies that istio-vet succeeds only
// on the completion event of its own operation. The stream closes after the
// events, so a run that did not succeed reports the closed stream.
func TestWaitForIstioVetNeedsCompletionEvent(t *testing.T) {
	tests := []struct {
		name        string
		operationID string
		body        string
		wantCode    string
	}{
		{name: "vetters report but the run never completes", operationID: "my-op", body: vetEvents, wantCode: ErrCreatingValidateResponseStreamCode},
		{
			name:        "another operation completes",
			operationID: "my-op",
			body:        vetEvents + `data: {"operation_id":"other-op","summary":"Istio vet completed","details":"All vetters have reported"}` + "\n\n",
			wantCode:    ErrCreatingValidateResponseStreamCode,
		},
		{
			// The completion event can overtake the results it counts.
			name:        "completion reports an error that has not arrived",
			operationID: "my-op",
			body:        vetEvents + `data: {"operation_id":"my-op","event_type":2,"summary":"Istio vet completed with 1 error","details":"1 of 7 vetters reported an error"}` + "\n\n",
			wantCode:    ErrIstioVetFailedCode,
		},
		{
			name:        "completion without an operation ID",
			operationID: "my-op",
			body:        vetEvents + `data: {"summary":"Istio vet completed","details":"All vetters have reported"}` + "\n\n",
			wantCode:    ErrCreatingValidateResponseStreamCode,
		},
		{
			// An older server returns no operation ID, so every event counts.
			name: "server returned no operation ID",
			body: `data: {"summary":"Vetter: podsinmesh ran successfully","details":"No notes generated"}` + "\n\n" +
				`data: {"summary":"Istio vet completed","details":"All vetters have reported"}` + "\n\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			defer utils.StopMockery(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			utils.TokenFlag = utils.GetToken(t)

			mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
			require.NoError(t, err)

			httpmock.RegisterResponder("GET", testContext.BaseURL+"/api/system/adapter/events?client=cli_validate",
				eventStreamResponder(http.StatusOK, "text/event-stream", tt.body))

			err = waitWithDeadline(t, func() error {
				_, err := waitForValidateResponse(mctlCfg, "istio-vet", tt.operationID)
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
// operations, or without an operation ID, don't decide an istio-vet run. The
// server sends core events and the events of every configured adapter on the
// same stream.
func TestWaitForIstioVetIgnoresUnrelatedEvents(t *testing.T) {
	// A design save error, which the server publishes without an operation ID.
	unrelatedError := `data: {"event_type":2,"summary":"Error saving design","details":"design not found"}` + "\n\n"
	otherOpError := `data: {"operation_id":"other-op","event_type":2,"summary":"Failed to install","details":"timeout"}` + "\n\n"
	otherOpCompleted := `data: {"operation_id":"other-op","summary":"Istio vet completed","details":"All vetters have reported"}` + "\n\n"

	tests := []struct {
		name     string
		body     string
		wantCode string
	}{
		{name: "error without an operation ID before a clean run", body: unrelatedError + vetEvents + vetCompleted},
		{name: "error of another operation before a clean run", body: otherOpError + vetEvents + vetCompleted},
		{name: "another operation completes before the vet result", body: otherOpCompleted + vetError + vetCompleted, wantCode: ErrIstioVetFailedCode},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			defer utils.StopMockery(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			utils.TokenFlag = utils.GetToken(t)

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
