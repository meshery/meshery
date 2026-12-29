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
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"time"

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
	defaultWatchInitialBackoff = 500 * time.Millisecond
	defaultWatchMaxBackoff     = 10 * time.Second
)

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

	if cfg.filters.OutputFormat == "table" {
		if _, err := fmt.Fprintf(out, "%-8s  %-13s  %-12s  %-10s  %s\n", "TIME", "SEVERITY", "CATEGORY", "ACTION", "DESCRIPTION"); err != nil {
			return err
		}
	}

	streamURL := fmt.Sprintf("%s/%s", strings.TrimRight(cfg.baseURL, "/"), eventsSubscribeApiPath)
	// No client timeout: SSE streams remain open until canceled or disconnected.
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

		resp, retryable, err := openEventStream(ctx, client, streamURL, lastEventID)
		if err != nil {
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

		var writeErr error
		streamErr := readSSEStream(resp.Body, func(id string, data []byte) error {
			backoff = cfg.initialBackoff
			if id != "" {
				lastEventID = id
			}
			if err := handleWatchEvent(out, cfg.filters, data); err != nil {
				writeErr = err
				return err
			}
			return nil
		})
		_ = resp.Body.Close()

		if ctx.Err() != nil {
			return nil
		}
		if writeErr != nil {
			return writeErr
		}
		if streamErr == nil {
			return nil
		}

		_, _ = fmt.Fprintf(errOut, "Event stream interrupted (%v); reconnecting in %s...\n", streamErr, backoff)
		if !waitBackoff(ctx, backoff) {
			return nil
		}
		backoff = nextBackoff(backoff, cfg.maxBackoff)
	}
}

func openEventStream(ctx context.Context, client *http.Client, streamURL, lastEventID string) (*http.Response, bool, error) {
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

	contentType := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	if !strings.HasPrefix(contentType, "text/event-stream") {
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

func readSSEStream(r io.Reader, onEvent func(id string, data []byte) error) error {
	reader := bufio.NewReader(r)
	var (
		evID      string
		dataLines []string
	)

	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return err
		}

		line = strings.TrimSuffix(line, "\n")
		line = strings.TrimSuffix(line, "\r")

		if line == "" {
			if len(dataLines) > 0 {
				payload := []byte(strings.Join(dataLines, "\n"))
				if err := onEvent(evID, payload); err != nil {
					return err
				}
			}
			evID = ""
			dataLines = dataLines[:0]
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
			}
		case "data":
			dataLines = append(dataLines, value)
		}
	}
}

func handleWatchEvent(out io.Writer, filters cmdEventWatchFlags, data []byte) error {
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

	_, err := fmt.Fprintf(out, "%-8s  %-13s  %-12s  %-10s  %s\n",
		utils.FormatTime(&ev.CreatedAt, "15:04:05", "N/A"),
		string(ev.Severity),
		ev.Category,
		ev.Action,
		strings.Join(strings.Fields(ev.Description), " "),
	)
	return err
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
