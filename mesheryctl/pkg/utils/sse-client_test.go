package utils

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func collectSSEEvents(t *testing.T, stream string) []Event {
	t.Helper()

	resp := &http.Response{
		Body: io.NopCloser(strings.NewReader(stream)),
	}

	ch, err := ConvertRespToSSE(resp)
	require.NoError(t, err)

	var got []Event
	for ev := range ch {
		got = append(got, ev)
	}
	return got
}

func TestConvertRespToSSE(t *testing.T) {
	tests := []struct {
		name     string
		stream   string
		expected []Event
	}{
		{
			name:   "LF stream",
			stream: "id: 7\nevent: operation\ndata: {\"summary\":\"ready\"}\n\n",
			expected: []Event{
				{
					ID:   "7",
					Name: "operation",
					Data: EventData{Summary: "ready"},
				},
			},
		},
		{
			name:   "CRLF stream",
			stream: "id: 7\r\nevent: operation\r\ndata: {\"summary\":\"ready\"}\r\n\r\n",
			expected: []Event{
				{
					ID:   "7",
					Name: "operation",
					Data: EventData{Summary: "ready"},
				},
			},
		},
		{
			name:   "CRLF without space after colon and multiline data",
			stream: "id:42\r\nevent:deploy\r\ndata:{\"operation_id\":\"op-1\",\r\ndata:\"summary\":\"done\",\"details\":\"ok\"}\r\n\r\n",
			expected: []Event{
				{
					ID:   "42",
					Name: "deploy",
					Data: EventData{
						OperationID: "op-1",
						Summary:     "done",
						Details:     "ok",
					},
				},
			},
		},
		{
			name: "multiple events across comments and retries",
			stream: ": keepalive\r\nretry: 3000\r\n" +
				"id: 1\r\nevent: first\r\ndata: {\"summary\":\"one\"}\r\n\r\n" +
				"id: 2\nevent: second\ndata: {\"summary\":\"two\"}\n\n",
			expected: []Event{
				{ID: "1", Name: "first", Data: EventData{Summary: "one"}},
				{ID: "2", Name: "second", Data: EventData{Summary: "two"}},
			},
		},
		{
			name: "malformed and empty events do not leak into the next event",
			stream: "event: bad\ndata: not json\n\n" +
				"id: 5\n\n" +
				"data: {\"summary\":\"ok\"}\n\n",
			expected: []Event{
				{Data: EventData{Summary: "ok"}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := collectSSEEvents(t, tt.stream)
			assert.Equal(t, tt.expected, got)
		})
	}
}
