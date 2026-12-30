// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package events

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func resetWatchFilters() {
	eventWatchFlags = cmdEventWatchFlags{OutputFormat: "table"}
}

func setupWatchAuthEnv(t *testing.T, serverURL string) {
	t.Helper()
	prevToken := utils.TokenFlag
	prevCfg := utils.CfgFile
	prevDefaultCfg := utils.DefaultConfigPath
	t.Cleanup(func() {
		utils.TokenFlag = prevToken
		utils.CfgFile = prevCfg
		utils.DefaultConfigPath = prevDefaultCfg
	})

	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	cfg := fmt.Sprintf(`current-context: local
contexts:
  local:
    endpoint: %s
    token: default
    platform: docker
tokens:
  - name: default
    location: %s
`, serverURL, utils.GetToken(t))
	require.NoError(t, os.WriteFile(cfgPath, []byte(cfg), 0o600))

	utils.SetupCustomContextEnv(t, cfgPath)
	utils.TokenFlag = utils.GetToken(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	mesheryctlflags.InitValidators(EventCmd)
	resetWatchFilters()
	t.Cleanup(resetWatchFilters)
	t.Cleanup(func() { utils.ResetCommandFlags(EventCmd, t) })
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type failingWriter struct {
	err error
}

func (w failingWriter) Write([]byte) (int, error) {
	return 0, w.err
}

func TestEventWatchStreamsAndFormatsTable(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/system/events/subscribe", r.URL.Path)
		assert.Equal(t, "text/event-stream", r.Header.Get("Accept"))
		assert.NotEmpty(t, r.Cookies(), "expected authenticated cookies on SSE request")

		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		flusher := w.(http.Flusher)
		flusher.Flush()

		_, _ = fmt.Fprint(w, ": keepalive\n\n")
		flusher.Flush()

		_, _ = fmt.Fprint(w, "id: 11111111-1111-1111-1111-111111111111:1\n")
		_, _ = fmt.Fprint(w, "retry: 5000\n")
		_, _ = fmt.Fprint(w, "data: {\"id\":\"11111111-1111-1111-1111-111111111111\",\"category\":\"connection\",\"action\":\"update\",\"severity\":\"informational\",\"description\":\"Connection\\nupdated\",\"createdAt\":\"2026-12-20T10:32:01Z\"}\n\n")
		flusher.Flush()

		<-r.Context().Done()
	}))
	defer func() {
		cancel()
		srv.Close()
	}()

	setupWatchAuthEnv(t, srv.URL)

	var out, errOut syncBuffer
	done := make(chan error, 1)
	go func() {
		done <- watchEvents(ctx, &out, &errOut, eventWatchConfig{
			baseURL:        srv.URL,
			filters:        cmdEventWatchFlags{OutputFormat: "table"},
			initialBackoff: 10 * time.Millisecond,
			maxBackoff:     50 * time.Millisecond,
		})
	}()

	require.Eventually(t, func() bool {
		return strings.Contains(out.String(), "Connection updated")
	}, 2*time.Second, 10*time.Millisecond)

	cancel()
	require.NoError(t, <-done)

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	require.Len(t, lines, 2, "expected header and one event row; got:\n%s", out.String())
	assert.Contains(t, lines[0], "TIME")
	assert.Contains(t, lines[0], "SEVERITY")
	assert.Contains(t, lines[0], "CATEGORY")
	assert.Contains(t, lines[0], "ACTION")
	assert.Contains(t, lines[0], "DESCRIPTION")
	assert.Contains(t, lines[1], "10:32:01")
	assert.Contains(t, lines[1], "informational")
	assert.Contains(t, lines[1], "connection")
	assert.Contains(t, lines[1], "update")
	assert.Contains(t, lines[1], "Connection updated")
	assert.Empty(t, errOut.String())
}

func TestEventWatchStreamsNDJSONAndFilters(t *testing.T) {
	events := []struct {
		id   string
		data string
	}{
		{
			id:   "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa:1",
			data: `{"id":"aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa","category":"connection","action":"update","severity":"informational","description":"ignored info","createdAt":"2026-12-20T10:00:00Z"}`,
		},
		{
			id:   "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb:2",
			data: `{"id":"bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb","category":"connection","action":"update","severity":"error","description":"matched error","metadata":{"error":{"code":"meshery-server-1100"}},"createdAt":"2026-12-20T10:00:01Z"}`,
		},
		{
			id:   "cccccccc-cccc-cccc-cccc-cccccccccccc:3",
			data: `{"id":"cccccccc-cccc-cccc-cccc-cccccccccccc","category":"Connection","action":"update","severity":"error","description":"wrong category case","createdAt":"2026-12-20T10:00:02Z"}`,
		},
		{
			id:   "dddddddd-dddd-dddd-dddd-dddddddddddd:4",
			data: `{"id":"dddddddd-dddd-dddd-dddd-dddddddddddd","category":"pattern","action":"deploy","severity":"critical","description":"wrong category and action","createdAt":"2026-12-20T10:00:03Z"}`,
		},
	}

	ctx, cancel := context.WithCancel(context.Background())

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		for _, ev := range events {
			_, _ = fmt.Fprintf(w, "id: %s\r\n", ev.id)
			_, _ = fmt.Fprintf(w, "data: %s\r\n\r\n", ev.data)
		}
		_, _ = fmt.Fprint(w, "data: {\r\ndata:   \"id\": \"eeeeeeee-eeee-eeee-eeee-eeeeeeeeeeee\",\r\ndata:   \"category\": \"connection\",\r\ndata:   \"action\": \"update\",\r\ndata:   \"severity\": \"critical\",\r\ndata:   \"description\": \"multiline json\"\r\ndata: }\r\n\r\n")
		flusher.Flush()
		<-r.Context().Done()
	}))
	defer func() {
		cancel()
		srv.Close()
	}()

	setupWatchAuthEnv(t, srv.URL)

	var out, errOut syncBuffer
	done := make(chan error, 1)
	go func() {
		done <- watchEvents(ctx, &out, &errOut, eventWatchConfig{
			baseURL: srv.URL,
			filters: cmdEventWatchFlags{
				Severity:     []string{"error", "critical"},
				Category:     []string{"connection"},
				Action:       []string{"update"},
				OutputFormat: "json",
			},
			initialBackoff: 10 * time.Millisecond,
			maxBackoff:     50 * time.Millisecond,
		})
	}()

	require.Eventually(t, func() bool {
		return strings.Contains(out.String(), "multiline json")
	}, 2*time.Second, 10*time.Millisecond)

	cancel()
	require.NoError(t, <-done)

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	require.Len(t, lines, 2, "expected exactly 2 matching NDJSON lines; got:\n%s", out.String())

	var first map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &first))
	assert.Equal(t, "matched error", first["description"])
	assert.Equal(t, map[string]any{"error": map[string]any{"code": "meshery-server-1100"}}, first["metadata"])

	var second map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[1]), &second))
	assert.Equal(t, "multiline json", second["description"])
	assert.Equal(t, "critical", second["severity"])
}

func TestEventWatchReconnectsWithLastEventID(t *testing.T) {
	var (
		mu       sync.Mutex
		attempts int
		seenIDs  []string
	)

	ctx, cancel := context.WithCancel(context.Background())

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		attempts++
		attempt := attempts
		seenIDs = append(seenIDs, r.Header.Get("Last-Event-ID"))
		mu.Unlock()

		if attempt == 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = fmt.Fprint(w, "temporarily unavailable")
			return
		}

		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)

		if attempt == 1 {
			// Filtered-out event still advances the cursor so it is not replayed.
			_, _ = fmt.Fprint(w, "id: 11111111-1111-1111-1111-111111111111:1\n")
			_, _ = fmt.Fprint(w, "data: {\"category\":\"pattern\",\"action\":\"create\",\"severity\":\"informational\",\"description\":\"first\"}\n\n")
			_, _ = fmt.Fprint(w, "id: 22222222-2222-2222-2222-222222222222:2\n")
			_, _ = fmt.Fprint(w, "data: {\"category\":\"connection\",\"action\":\"update\",\"severity\":\"error\",\"description\":\"second-filtered\"}\n\n")
			flusher.Flush()
			return // Drop connection to trigger reconnect.
		}

		_, _ = fmt.Fprint(w, "id: 33333333-3333-3333-3333-333333333333:3\n")
		_, _ = fmt.Fprint(w, "data: {\"category\":\"pattern\",\"action\":\"deploy\",\"severity\":\"success\",\"description\":\"after-reconnect\"}\n\n")
		flusher.Flush()
		<-r.Context().Done()
	}))
	defer func() {
		cancel()
		srv.Close()
	}()

	setupWatchAuthEnv(t, srv.URL)

	var out, errOut syncBuffer
	done := make(chan error, 1)
	go func() {
		done <- watchEvents(ctx, &out, &errOut, eventWatchConfig{
			baseURL: srv.URL,
			filters: cmdEventWatchFlags{
				Category:     []string{"pattern"},
				OutputFormat: "table",
			},
			initialBackoff: 10 * time.Millisecond,
			maxBackoff:     40 * time.Millisecond,
		})
	}()

	require.Eventually(t, func() bool {
		return strings.Contains(out.String(), "after-reconnect")
	}, 3*time.Second, 10*time.Millisecond)

	cancel()
	require.NoError(t, <-done)

	mu.Lock()
	defer mu.Unlock()
	require.GreaterOrEqual(t, attempts, 3)
	assert.Equal(t, "", seenIDs[0])
	assert.Equal(t, "22222222-2222-2222-2222-222222222222:2", seenIDs[1])
	assert.Equal(t, "22222222-2222-2222-2222-222222222222:2", seenIDs[2])
	assert.Contains(t, out.String(), "first")
	assert.NotContains(t, out.String(), "second-filtered")
	assert.Contains(t, errOut.String(), "reconnecting")
}

func TestEventWatchStopsOnNonRetryableErrors(t *testing.T) {
	for name, tt := range map[string]struct {
		handler  http.HandlerFunc
		wantCode string
	}{
		"401 unauthorized": {
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
			},
			wantCode: utils.ErrUnauthenticatedCode,
		},
		"403 forbidden": {
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusForbidden)
				_, _ = fmt.Fprint(w, "forbidden")
			},
			wantCode: utils.ErrFailReqStatusCode,
		},
		"302 redirect": {
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Location", "/login")
				w.WriteHeader(http.StatusFound)
			},
			wantCode: utils.ErrInvalidTokenCode,
		},
		"html login page": {
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprint(w, "<html>login</html>")
			},
			wantCode: utils.ErrUnauthenticatedCode,
		},
		"non-sse content type": {
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprint(w, "{}")
			},
			wantCode: utils.ErrInvalidAPIResponseCode,
		},
		"prefix-matching non-sse content type": {
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream-json")
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprint(w, "{}")
			},
			wantCode: utils.ErrInvalidAPIResponseCode,
		},
	} {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				tt.handler(w, r)
			}))
			defer srv.Close()

			setupWatchAuthEnv(t, srv.URL)

			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()

			var out, errOut syncBuffer
			err := watchEvents(ctx, &out, &errOut, eventWatchConfig{
				baseURL:        srv.URL,
				filters:        cmdEventWatchFlags{OutputFormat: "json"},
				initialBackoff: 10 * time.Millisecond,
				maxBackoff:     50 * time.Millisecond,
			})
			require.Error(t, err)
			assert.Equal(t, tt.wantCode, meshkiterrors.GetCode(err))
			assert.Equal(t, int32(1), calls.Load(), "non-retryable error must not reconnect")
		})
	}
}

func TestEventWatchStopsOnOutputWriteError(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		_, _ = fmt.Fprint(w, "data: {\"category\":\"pattern\",\"action\":\"deploy\",\"severity\":\"success\",\"description\":\"boom\"}\n\n")
		flusher.Flush()
	}))
	defer srv.Close()

	setupWatchAuthEnv(t, srv.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	wantErr := errors.New("broken pipe")
	var errOut syncBuffer
	err := watchEvents(ctx, failingWriter{err: wantErr}, &errOut, eventWatchConfig{
		baseURL:        srv.URL,
		filters:        cmdEventWatchFlags{OutputFormat: "json"},
		initialBackoff: 10 * time.Millisecond,
		maxBackoff:     50 * time.Millisecond,
	})
	require.ErrorIs(t, err, wantErr)
	assert.Equal(t, utils.ErrTableRenderCode, meshkiterrors.GetCode(err))
	assert.Equal(t, int32(1), calls.Load(), "output write error must not trigger reconnect")
}

func TestEventWatchRejectsInvalidInput(t *testing.T) {
	const severities = "emergency alert critical error warning informational debug success"
	for name, tt := range map[string]struct {
		args []string
		want error
	}{
		"extra argument":   {[]string{"watch", "extra"}, utils.ErrInvalidArgument(errors.New("too many arguments specified\n\n" + watchUsageMsg))},
		"unknown severity": {[]string{"watch", "--severity", "error,bogus"}, utils.ErrFlagsInvalid(errors.New("Invalid value for --severity 'bogus': valid values are " + severities))},
		"empty severity":   {[]string{"watch", "--severity", ""}, utils.ErrFlagsInvalid(errors.New("Invalid value for --severity '': valid values are " + severities))},
		"empty category":   {[]string{"watch", "--category", ""}, utils.ErrFlagsInvalid(errors.New("Invalid value for --category '': must not be blank"))},
		"blank action":     {[]string{"watch", "--action", " "}, utils.ErrFlagsInvalid(errors.New("Invalid value for --action ' ': must not be blank"))},
		"output format":    {[]string{"watch", "--output-format", "yaml"}, utils.ErrFlagsInvalid(errors.New("Invalid value for --output-format 'yaml': valid values are table json"))},
	} {
		t.Run(name, func(t *testing.T) {
			_ = utils.InitTestEnvironment(t)
			defer utils.StopMockery(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			mesheryctlflags.InitValidators(EventCmd)
			resetWatchFilters()
			defer resetWatchFilters()
			defer utils.ResetCommandFlags(EventCmd, t)

			EventCmd.SetArgs(tt.args)
			err := EventCmd.Execute()
			require.Error(t, err)
			utils.AssertMeshkitErrorsEqual(t, err, tt.want)
			assert.Zero(t, httpmock.GetTotalCallCount(), "nothing is sent to the server")
		})
	}
}

func TestEventWatchCommandCancelsCleanly(t *testing.T) {
	connected := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		select {
		case connected <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	setupWatchAuthEnv(t, srv.URL)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var out bytes.Buffer
	EventCmd.SetOut(&out)
	EventCmd.SetErr(&bytes.Buffer{})
	EventCmd.SetContext(ctx)
	mesheryctlflags.InitValidators(EventCmd)
	watchEventCmd.SetContext(EventCmd.Context())
	defer func() {
		EventCmd.SetOut(nil)
		EventCmd.SetErr(nil)
		EventCmd.SetContext(context.Background())
		watchEventCmd.SetContext(context.Background())
	}()

	EventCmd.SetArgs([]string{"watch", "--output-format", "json"})
	done := make(chan error, 1)
	go func() {
		done <- EventCmd.Execute()
	}()

	select {
	case <-connected:
	case err := <-done:
		t.Fatalf("watch command exited before connecting: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SSE connection")
	}

	cancel()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("watch command did not exit after context cancellation")
	}
}

func TestEventWatchRejectsInsecureRemoteEndpoint(t *testing.T) {
	assert.NoError(t, validateStreamURL("https://meshery.example.com/api/system/events/subscribe"))
	assert.NoError(t, validateStreamURL("http://localhost:9081/api/system/events/subscribe"))
	assert.NoError(t, validateStreamURL("http://127.0.0.1:9081/api/system/events/subscribe"))
	assert.NoError(t, validateStreamURL("http://[::1]:9081/api/system/events/subscribe"))

	var out, errOut syncBuffer
	err := watchEvents(context.Background(), &out, &errOut, eventWatchConfig{
		baseURL:        "http://remote.example.com:9081",
		filters:        cmdEventWatchFlags{OutputFormat: "json"},
		initialBackoff: 10 * time.Millisecond,
		maxBackoff:     50 * time.Millisecond,
	})
	require.Error(t, err)
	assert.Equal(t, utils.ErrInvalidArgumentCode, meshkiterrors.GetCode(err))
	assert.Contains(t, err.Error(), "https://")
}

func TestEventWatchEmptyIDClearsCursor(t *testing.T) {
	var (
		mu       sync.Mutex
		attempts int
		seenIDs  []string
	)
	ctx, cancel := context.WithCancel(context.Background())

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		attempts++
		attempt := attempts
		seenIDs = append(seenIDs, r.Header.Get("Last-Event-ID"))
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)

		switch attempt {
		case 1:
			_, _ = fmt.Fprint(w, "id: 11111111-1111-1111-1111-111111111111:1\n")
			_, _ = fmt.Fprint(w, "data: {\"category\":\"pattern\",\"action\":\"create\",\"severity\":\"informational\",\"description\":\"first\"}\n\n")
			// Event without id must preserve the previous cursor.
			_, _ = fmt.Fprint(w, "data: {\"category\":\"pattern\",\"action\":\"create\",\"severity\":\"informational\",\"description\":\"second\"}\n\n")
			flusher.Flush()
		case 2:
			// Explicitly empty id must clear the cursor.
			_, _ = fmt.Fprint(w, "id:\n")
			_, _ = fmt.Fprint(w, "data: {\"category\":\"pattern\",\"action\":\"create\",\"severity\":\"informational\",\"description\":\"cleared\"}\n\n")
			flusher.Flush()
		default:
			_, _ = fmt.Fprint(w, "data: {\"category\":\"pattern\",\"action\":\"create\",\"severity\":\"informational\",\"description\":\"done\"}\n\n")
			flusher.Flush()
			<-r.Context().Done()
		}
	}))
	defer func() {
		cancel()
		srv.Close()
	}()

	setupWatchAuthEnv(t, srv.URL)

	var out, errOut syncBuffer
	done := make(chan error, 1)
	go func() {
		done <- watchEvents(ctx, &out, &errOut, eventWatchConfig{
			baseURL:        srv.URL,
			filters:        cmdEventWatchFlags{OutputFormat: "json"},
			initialBackoff: 10 * time.Millisecond,
			maxBackoff:     50 * time.Millisecond,
		})
	}()

	require.Eventually(t, func() bool {
		return strings.Contains(out.String(), `"done"`)
	}, 2*time.Second, 10*time.Millisecond)

	cancel()
	require.NoError(t, <-done)

	mu.Lock()
	defer mu.Unlock()
	require.GreaterOrEqual(t, len(seenIDs), 3)
	assert.Equal(t, "", seenIDs[0])
	assert.Equal(t, "11111111-1111-1111-1111-111111111111:1", seenIDs[1])
	assert.Equal(t, "", seenIDs[2])
}

func TestEventWatchSkipsNullPayload(t *testing.T) {
	for _, format := range []string{"table", "json"} {
		t.Run(format, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				flusher := w.(http.Flusher)
				_, _ = fmt.Fprint(w, "data: null\n\n")
				_, _ = fmt.Fprint(w, "data: {\"category\":\"pattern\",\"action\":\"deploy\",\"severity\":\"success\",\"description\":\"real event\"}\n\n")
				flusher.Flush()
				<-r.Context().Done()
			}))
			defer func() {
				cancel()
				srv.Close()
			}()

			setupWatchAuthEnv(t, srv.URL)

			var out, errOut syncBuffer
			done := make(chan error, 1)
			go func() {
				done <- watchEvents(ctx, &out, &errOut, eventWatchConfig{
					baseURL:        srv.URL,
					filters:        cmdEventWatchFlags{OutputFormat: format},
					initialBackoff: 10 * time.Millisecond,
					maxBackoff:     50 * time.Millisecond,
				})
			}()

			require.Eventually(t, func() bool {
				return strings.Contains(out.String(), "real event")
			}, 2*time.Second, 10*time.Millisecond)

			cancel()
			require.NoError(t, <-done)

			lines := strings.Split(strings.TrimSpace(out.String()), "\n")
			if format == "table" {
				require.Len(t, lines, 2, "expected header and 1 event; got:\n%s", out.String())
			} else {
				require.Len(t, lines, 1, "expected 1 NDJSON event; got:\n%s", out.String())
			}
		})
	}
}

func TestEventWatchRejectsOversizedLineAndFrame(t *testing.T) {
	t.Run("oversized line", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write(bytes.Repeat([]byte("a"), maxSSELineBytes+16))
		}))
		defer srv.Close()

		setupWatchAuthEnv(t, srv.URL)

		var out, errOut syncBuffer
		err := watchEvents(context.Background(), &out, &errOut, eventWatchConfig{
			baseURL:        srv.URL,
			filters:        cmdEventWatchFlags{OutputFormat: "json"},
			initialBackoff: 10 * time.Millisecond,
			maxBackoff:     50 * time.Millisecond,
		})
		require.Error(t, err)
		assert.Equal(t, utils.ErrInvalidAPIResponseCode, meshkiterrors.GetCode(err))
		assert.Equal(t, int32(1), calls.Load(), "oversized line must not trigger reconnect")
	})

	t.Run("oversized frame", func(t *testing.T) {
		var calls atomic.Int32
		chunk := "data: " + strings.Repeat("x", 64*1024) + "\n"
		repeat := (maxSSEFrameBytes / (64 * 1024)) + 2
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			for range repeat {
				_, _ = fmt.Fprint(w, chunk)
			}
		}))
		defer srv.Close()

		setupWatchAuthEnv(t, srv.URL)

		var out, errOut syncBuffer
		err := watchEvents(context.Background(), &out, &errOut, eventWatchConfig{
			baseURL:        srv.URL,
			filters:        cmdEventWatchFlags{OutputFormat: "json"},
			initialBackoff: 10 * time.Millisecond,
			maxBackoff:     50 * time.Millisecond,
		})
		require.Error(t, err)
		assert.Equal(t, utils.ErrInvalidAPIResponseCode, meshkiterrors.GetCode(err))
		assert.Equal(t, int32(1), calls.Load(), "oversized frame must not trigger reconnect")
	})
}

func TestEventWatchDispatchesFinalFrameWithoutTrailingBlankLine(t *testing.T) {
	var (
		mu       sync.Mutex
		attempts int
		seenIDs  []string
	)
	ctx, cancel := context.WithCancel(context.Background())

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		attempts++
		attempt := attempts
		seenIDs = append(seenIDs, r.Header.Get("Last-Event-ID"))
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)

		if attempt == 1 {
			// No trailing blank line before EOF.
			_, _ = fmt.Fprint(w, "id: final-cursor:9\n")
			_, _ = fmt.Fprint(w, "data: {\"category\":\"pattern\",\"action\":\"deploy\",\"severity\":\"success\",\"description\":\"final-frame\"}\n")
			flusher.Flush()
			return
		}
		<-r.Context().Done()
	}))
	defer func() {
		cancel()
		srv.Close()
	}()

	setupWatchAuthEnv(t, srv.URL)

	var out, errOut syncBuffer
	done := make(chan error, 1)
	go func() {
		done <- watchEvents(ctx, &out, &errOut, eventWatchConfig{
			baseURL:        srv.URL,
			filters:        cmdEventWatchFlags{OutputFormat: "json"},
			initialBackoff: 10 * time.Millisecond,
			maxBackoff:     50 * time.Millisecond,
		})
	}()

	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(seenIDs) >= 2 && strings.Contains(out.String(), "final-frame")
	}, 2*time.Second, 10*time.Millisecond)

	cancel()
	require.NoError(t, <-done)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, "final-cursor:9", seenIDs[1])
}

func TestEventWatchSanitizesAndAlignsTableColumns(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		_, _ = fmt.Fprint(w, "data: {\"category\":\"connection\",\"action\":\"update\",\"severity\":\"error\",\"description\":\"first\\u001b[31m red\\u001b[0m\",\"createdAt\":\"2026-12-20T10:00:01Z\"}\n\n")
		_, _ = fmt.Fprint(w, "data: {\"category\":\"very_long_category_name\",\"action\":\"unpublish_request\",\"severity\":\"informational\",\"description\":\"second\\u001b]0;title\\u0007\",\"createdAt\":\"2026-12-20T10:00:02Z\"}\n\n")
		flusher.Flush()
		<-r.Context().Done()
	}))
	defer func() {
		cancel()
		srv.Close()
	}()

	setupWatchAuthEnv(t, srv.URL)

	var out, errOut syncBuffer
	done := make(chan error, 1)
	go func() {
		done <- watchEvents(ctx, &out, &errOut, eventWatchConfig{
			baseURL:        srv.URL,
			filters:        cmdEventWatchFlags{OutputFormat: "table"},
			initialBackoff: 10 * time.Millisecond,
			maxBackoff:     50 * time.Millisecond,
		})
	}()

	require.Eventually(t, func() bool {
		return strings.Contains(out.String(), "second")
	}, 2*time.Second, 10*time.Millisecond)

	cancel()
	require.NoError(t, <-done)

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	require.Len(t, lines, 3, "got:\n%s", out.String())
	descCol := strings.Index(lines[0], "DESCRIPTION")
	require.Greater(t, descCol, 0)
	assert.Equal(t, descCol, strings.Index(lines[1], "first"), "line 1 description shifted:\n%s\n%s", lines[0], lines[1])
	assert.Equal(t, descCol, strings.Index(lines[2], "second"), "line 2 description shifted:\n%s\n%s", lines[0], lines[2])
	assert.Contains(t, lines[2], "unpublish_request")
	assert.NotContains(t, out.String(), "\x1b")
	assert.NotContains(t, out.String(), "\x07")
	assert.NotContains(t, out.String(), "[31m")
	assert.NotContains(t, out.String(), "title")
}

func TestEventWatchReconnectsAfterIdleTimeout(t *testing.T) {
	var (
		mu       sync.Mutex
		attempts int
		seenIDs  []string
	)
	ctx, cancel := context.WithCancel(context.Background())

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		attempts++
		attempt := attempts
		seenIDs = append(seenIDs, r.Header.Get("Last-Event-ID"))
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)

		if attempt == 1 {
			_, _ = fmt.Fprint(w, "id: idle-cursor:1\n")
			_, _ = fmt.Fprint(w, "data: {\"category\":\"pattern\",\"action\":\"deploy\",\"severity\":\"success\",\"description\":\"before-stall\"}\n\n")
			flusher.Flush()
			// Stall silently until the client idle watchdog disconnects.
			<-r.Context().Done()
			return
		}

		_, _ = fmt.Fprint(w, "id: idle-cursor:2\n")
		_, _ = fmt.Fprint(w, "data: {\"category\":\"pattern\",\"action\":\"deploy\",\"severity\":\"success\",\"description\":\"after-idle\"}\n\n")
		flusher.Flush()
		<-r.Context().Done()
	}))
	defer func() {
		cancel()
		srv.Close()
	}()

	setupWatchAuthEnv(t, srv.URL)

	var out, errOut syncBuffer
	done := make(chan error, 1)
	go func() {
		done <- watchEvents(ctx, &out, &errOut, eventWatchConfig{
			baseURL:        srv.URL,
			filters:        cmdEventWatchFlags{OutputFormat: "json"},
			initialBackoff: 10 * time.Millisecond,
			maxBackoff:     50 * time.Millisecond,
			idleTimeout:    80 * time.Millisecond,
		})
	}()

	require.Eventually(t, func() bool {
		return strings.Contains(out.String(), "after-idle")
	}, 2*time.Second, 10*time.Millisecond)

	cancel()
	require.NoError(t, <-done)

	mu.Lock()
	defer mu.Unlock()
	require.GreaterOrEqual(t, attempts, 2)
	assert.Equal(t, "idle-cursor:1", seenIDs[1])
	assert.Contains(t, errOut.String(), "no data received")
}
