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
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/models/events"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

const (
	watchUsageMsg              = "Usage: mesheryctl event watch\nRun 'mesheryctl event watch --help' to see detailed help message"
	eventsSubscribeApiPath     = "api/system/events/subscribe"
	maxWatchErrorBytes         = 4096
	maxSSELineBytes            = 1 << 20 // 1 MiB
	maxSSEFrameBytes           = 4 << 20 // 4 MiB
	defaultWatchInitialBackoff = 500 * time.Millisecond
	defaultWatchMaxBackoff     = 10 * time.Second
	defaultWatchIdleTimeout    = 45 * time.Second // ~3x server's 15s keepalive interval
	tableTimeWidth             = 8
	tableSeverityWidth         = 13
	tableCategoryWidth         = 16
	tableActionWidth           = 18
)

var (
	ansiEscapeRe = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\))`)
	errSSELimit  = errors.New("SSE limit exceeded")
)

type wrappedOutputError struct {
	meshkitErr error
	cause      error
}

func (e wrappedOutputError) Error() string { return e.meshkitErr.Error() }

func (e wrappedOutputError) Unwrap() []error { return []error{e.meshkitErr, e.cause} }

func wrapOutputError(err error) error {
	return wrappedOutputError{meshkitErr: utils.ErrTableRender(err), cause: err}
}

type cmdEventWatchFlags struct {
	Severity     []string `json:"severity"`
	Category     []string `json:"category"`
	Action       []string `json:"action"`
	OutputFormat string   `json:"output-format" validate:"oneof=table json"`
}

type eventWatchConfig struct {
	baseURL        string
	filters        cmdEventWatchFlags
	initialBackoff time.Duration
	maxBackoff     time.Duration
	idleTimeout    time.Duration
}

var eventWatchFlags cmdEventWatchFlags

var watchEventCmd = &cobra.Command{
	Use:   "watch",
	Short: "Stream events in real time",
	Long: `Stream newly published Meshery events in real time over Server-Sent Events (SSE)
Find more information at: https://docs.meshery.io/reference/mesheryctl/event/watch`,
	Example: `
// Stream all new events
mesheryctl event watch

// Monitor errors and critical events
mesheryctl event watch --severity error,critical

// Monitor connection-related events
mesheryctl event watch --category connection

// Monitor deployment events
mesheryctl event watch --action deploy

// Stream newline-delimited JSON for automation
mesheryctl event watch --output-format json
`,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", watchUsageMsg))
		}
		return nil
	},
	PreRunE: func(cmd *cobra.Command, args []string) error {
		eventWatchFlags.OutputFormat = strings.ToLower(strings.TrimSpace(eventWatchFlags.OutputFormat))
		if err := mesheryctlflags.ValidateCmdFlags(cmd, &eventWatchFlags); err != nil {
			return err
		}
		return validateEventFilters(cmd, &eventWatchFlags.Severity, &eventWatchFlags.Category, &eventWatchFlags.Action)
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return utils.ErrLoadConfig(err)
		}

		parent := cmd.Context()
		if parent == nil {
			parent = context.Background()
		}
		ctx, stop := signal.NotifyContext(parent, os.Interrupt)
		defer stop()

		return watchEvents(ctx, cmd.OutOrStdout(), cmd.ErrOrStderr(), eventWatchConfig{
			baseURL:        mctlCfg.GetBaseMesheryURL(),
			filters:        eventWatchFlags,
			initialBackoff: defaultWatchInitialBackoff,
			maxBackoff:     defaultWatchMaxBackoff,
			idleTimeout:    defaultWatchIdleTimeout,
		})
	},
}

func watchEvents(ctx context.Context, out, errOut io.Writer, cfg eventWatchConfig) error {
	if cfg.initialBackoff <= 0 {
		cfg.initialBackoff = defaultWatchInitialBackoff
	}
	if cfg.maxBackoff < cfg.initialBackoff {
		cfg.maxBackoff = cfg.initialBackoff
	}
	if cfg.idleTimeout <= 0 {
		cfg.idleTimeout = defaultWatchIdleTimeout
	}

	streamURL := fmt.Sprintf("%s/%s", strings.TrimRight(cfg.baseURL, "/"), eventsSubscribeApiPath)
	if err := validateStreamURL(streamURL); err != nil {
		return err
	}

	if cfg.filters.OutputFormat == "table" {
		if _, err := fmt.Fprintf(out, "%-*s  %-*s  %-*s  %-*s  %s\n",
			tableTimeWidth, "TIME",
			tableSeverityWidth, "SEVERITY",
			tableCategoryWidth, "CATEGORY",
			tableActionWidth, "ACTION",
			"DESCRIPTION",
		); err != nil {
			return wrapOutputError(err)
		}
	}

	// No client timeout: SSE streams remain open until canceled, idle, or disconnected.
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	backoff := cfg.initialBackoff
	lastEventID := ""

	for {
		if ctx.Err() != nil {
			return nil
		}

		streamCtx, cancelStream := context.WithCancel(ctx)
		resp, retryable, err := openEventStream(streamCtx, client, streamURL, lastEventID)
		if err != nil {
			cancelStream()
			if ctx.Err() != nil {
				return nil
			}
			if !retryable {
				return err
			}
			_, _ = fmt.Fprintf(errOut, "Event stream disconnected (%v); reconnecting in %s...\n", err, backoff)
			if !waitBackoff(ctx, backoff) {
				return nil
			}
			backoff = nextBackoff(backoff, cfg.maxBackoff)
			continue
		}

		var idleExpired atomic.Bool
		idleTimer := time.AfterFunc(cfg.idleTimeout, func() {
			idleExpired.Store(true)
			cancelStream()
		})

		var writeErr error
		streamErr := readSSEStream(resp.Body, func() {
			idleTimer.Reset(cfg.idleTimeout)
		}, func(id string, hasID bool, data []byte) error {
			backoff = cfg.initialBackoff
			if hasID {
				lastEventID = id
			}
			if len(data) == 0 {
				return nil
			}
			if err := handleWatchEvent(out, cfg.filters, data); err != nil {
				writeErr = wrapOutputError(err)
				return writeErr
			}
			return nil
		})
		idleTimer.Stop()
		_ = resp.Body.Close()
		cancelStream()

		if ctx.Err() != nil {
			return nil
		}
		if writeErr != nil {
			return writeErr
		}
		if errors.Is(streamErr, errSSELimit) {
			return utils.ErrInvalidAPIResponse(streamErr)
		}
		if streamErr == nil {
			return nil
		}

		if idleExpired.Load() {
			streamErr = fmt.Errorf("no data received for %s", cfg.idleTimeout)
		}
		_, _ = fmt.Fprintf(errOut, "Event stream interrupted (%v); reconnecting in %s...\n", streamErr, backoff)
		if !waitBackoff(ctx, backoff) {
			return nil
		}
		backoff = nextBackoff(backoff, cfg.maxBackoff)
	}
}

func validateStreamURL(rawURL string) error {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" {
		return utils.ErrInvalidArgument(fmt.Errorf("invalid Meshery server URL %q", rawURL))
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme == "https" {
		return nil
	}
	if scheme == "http" && isLoopbackHost(parsed.Hostname()) {
		return nil
	}
	return utils.ErrInvalidArgument(fmt.Errorf("refusing to send credentials over insecure endpoint %q; use https:// for remote Meshery servers", rawURL))
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func openEventStream(ctx context.Context, client *http.Client, streamURL, lastEventID string) (*http.Response, bool, error) {
	if err := validateStreamURL(streamURL); err != nil {
		return nil, false, err
	}
	req, err := utils.NewRequest(http.MethodGet, streamURL, nil)
	if err != nil {
		return nil, false, err
	}
	req = req.WithContext(ctx)
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, true, utils.ErrFailRequest(err)
	}

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		_ = resp.Body.Close()
		return nil, false, utils.ErrInvalidToken()
	case http.StatusUnauthorized:
		_ = resp.Body.Close()
		return nil, false, utils.ErrUnauthenticated()
	case http.StatusRequestTimeout, http.StatusTooManyRequests:
		msg := readErrorSnippet(resp.Body)
		return nil, true, utils.ErrFailReqStatus(resp.StatusCode, msg)
	default:
		msg := readErrorSnippet(resp.Body)
		return nil, resp.StatusCode >= http.StatusInternalServerError, utils.ErrFailReqStatus(resp.StatusCode, msg)
	}

	if utils.ContentTypeIsHTML(resp) {
		_ = resp.Body.Close()
		return nil, false, utils.ErrUnauthenticated()
	}

	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || mediaType != "text/event-stream" {
		_ = resp.Body.Close()
		return nil, false, utils.ErrInvalidAPIResponse(fmt.Errorf("expected text/event-stream response, got %q", resp.Header.Get("Content-Type")))
	}

	return resp, false, nil
}

func readErrorSnippet(body io.ReadCloser) string {
	defer func() { _ = body.Close() }()
	b, err := io.ReadAll(io.LimitReader(body, maxWatchErrorBytes))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func readBoundedLine(reader *bufio.Reader, limit int) (string, bool, error) {
	var buf []byte
	for {
		frag, err := reader.ReadSlice('\n')
		if len(buf)+len(frag) > limit {
			return "", false, fmt.Errorf("%w: line exceeds %d bytes", errSSELimit, limit)
		}
		buf = append(buf, frag...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err == nil {
			return string(buf), true, nil
		}
		return string(buf), false, err
	}
}

func readSSEStream(r io.Reader, onLine func(), onEvent func(id string, hasID bool, data []byte) error) error {
	reader := bufio.NewReader(r)
	var (
		evID       string
		hasID      bool
		dataLines  []string
		frameBytes int
	)

	dispatch := func(allowEmptyData bool) error {
		if len(dataLines) > 0 {
			payload := []byte(strings.Join(dataLines, "\n"))
			if err := onEvent(evID, hasID, payload); err != nil {
				return err
			}
		} else if hasID && allowEmptyData {
			if err := onEvent(evID, true, nil); err != nil {
				return err
			}
		}
		evID = ""
		hasID = false
		dataLines = dataLines[:0]
		frameBytes = 0
		return nil
	}

	for {
		line, complete, err := readBoundedLine(reader, maxSSELineBytes)
		if len(line) > 0 && onLine != nil {
			onLine()
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				// Process a complete pending frame missing only the final blank line.
				if len(dataLines) > 0 {
					payload := []byte(strings.Join(dataLines, "\n"))
					if json.Valid(payload) {
						if cbErr := onEvent(evID, hasID, payload); cbErr != nil {
							return cbErr
						}
					}
				} else if hasID && !complete && len(line) == 0 {
					if cbErr := onEvent(evID, true, nil); cbErr != nil {
						return cbErr
					}
				}
			}
			return err
		}

		line = strings.TrimSuffix(line, "\n")
		line = strings.TrimSuffix(line, "\r")

		if line == "" {
			if err := dispatch(true); err != nil {
				return err
			}
			continue
		}

		if strings.HasPrefix(line, ":") {
			continue
		}

		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")

		switch field {
		case "id":
			if !strings.ContainsRune(value, 0) {
				evID = value
				hasID = true
			}
		case "data":
			added := len(value)
			if len(dataLines) > 0 {
				added++ // joining newline
			}
			if frameBytes+added > maxSSEFrameBytes {
				return fmt.Errorf("%w: frame exceeds %d bytes", errSSELimit, maxSSEFrameBytes)
			}
			dataLines = append(dataLines, value)
			frameBytes += added
		}
	}
}

func handleWatchEvent(out io.Writer, filters cmdEventWatchFlags, data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil
	}

	var ev events.Event
	if err := json.Unmarshal(data, &ev); err != nil {
		utils.Log.Debugf("Skipping malformed SSE event payload: %v", err)
		return nil
	}

	if !matchesEventFilters(&ev, filters) {
		return nil
	}

	if filters.OutputFormat == "json" {
		var compacted bytes.Buffer
		if err := json.Compact(&compacted, data); err != nil {
			utils.Log.Debugf("Skipping non-JSON SSE event payload: %v", err)
			return nil
		}
		compacted.WriteByte('\n')
		_, err := out.Write(compacted.Bytes())
		return err
	}

	severity := truncateTableCell(sanitizeTableCell(string(ev.Severity)), tableSeverityWidth)
	category := truncateTableCell(sanitizeTableCell(ev.Category), tableCategoryWidth)
	action := truncateTableCell(sanitizeTableCell(ev.Action), tableActionWidth)
	description := sanitizeTableCell(ev.Description)

	_, err := fmt.Fprintf(out, "%-*s  %-*s  %-*s  %-*s  %s\n",
		tableTimeWidth, utils.FormatTime(&ev.CreatedAt, "15:04:05", "N/A"),
		tableSeverityWidth, severity,
		tableCategoryWidth, category,
		tableActionWidth, action,
		description,
	)
	return err
}

func sanitizeTableCell(text string) string {
	cleaned := ansiEscapeRe.ReplaceAllString(text, "")
	cleaned = strings.Map(func(r rune) rune {
		switch {
		case r == '\n', r == '\t':
			return r
		case r == '\r', r == '\v', r == '\f', r == '\u0085':
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, cleaned)
	return strings.Join(strings.Fields(cleaned), " ")
}

func truncateTableCell(text string, maxRunes int) string {
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return text
	}
	if maxRunes <= 3 {
		return string(runes[:maxRunes])
	}
	return string(runes[:maxRunes-3]) + "..."
}

func matchesEventFilters(ev *events.Event, filters cmdEventWatchFlags) bool {
	if len(filters.Severity) > 0 && !slices.Contains(filters.Severity, strings.ToLower(string(ev.Severity))) {
		return false
	}
	if len(filters.Category) > 0 && !slices.Contains(filters.Category, ev.Category) {
		return false
	}
	if len(filters.Action) > 0 && !slices.Contains(filters.Action, ev.Action) {
		return false
	}
	return true
}

func waitBackoff(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func nextBackoff(current, maxDelay time.Duration) time.Duration {
	next := current * 2
	if next <= 0 || next > maxDelay {
		return maxDelay
	}
	return next
}

func init() {
	flags := watchEventCmd.Flags()
	flags.StringSliceVarP(&eventWatchFlags.Severity, "severity", "", nil, "(optional) Only events with these severities, comma-separated ["+strings.Join(eventSeverities, "|")+"]")
	flags.StringSliceVarP(&eventWatchFlags.Category, "category", "", nil, "(optional) Only events in these categories, comma-separated (for example connection)")
	flags.StringSliceVarP(&eventWatchFlags.Action, "action", "", nil, "(optional) Only events for these actions, comma-separated (for example deploy)")
	flags.StringVarP(&eventWatchFlags.OutputFormat, "output-format", "o", "table", "(optional) format to display in [table|json]")
}
