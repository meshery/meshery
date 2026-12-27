package system

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

func TestPrintLogStreamPreservesLinesAcrossReads(t *testing.T) {
	b := utils.SetupMeshkitLoggerTesting(t, false)
	reader := io.MultiReader(strings.NewReader("hello "), strings.NewReader("world\nlast"))
	if err := printLogStream(reader, "pod"); err != nil {
		t.Fatal(err)
	}
	if got, want := b.String(), "pod\t|\thello world\npod\t|\tlast\n"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestSystemLogsPrintsOnlyLinesFromThePod(t *testing.T) {
	setupK8sDashboardTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/apis/apps/v1/namespaces/meshery/deployments":
			_, _ = io.WriteString(w, `{"items":[{"metadata":{"name":"meshery"}}]}`)
		case "/api/v1/namespaces/meshery/pods":
			_, _ = io.WriteString(w, `{"items":[
				{"metadata":{"name":"meshery-0"},"spec":{"containers":[{"name":"server"}]}},
				{"metadata":{"name":"broker-0"},"spec":{"containers":[{"name":"nats"}]}}]}`)
		case "/api/v1/namespaces/meshery/pods/meshery-0/log":
			_, _ = io.WriteString(w, "first\n\nlast\n")
		case "/api/v1/namespaces/meshery/pods/broker-0/log":
			// This container has not logged anything.
		default:
			t.Errorf("unexpected request path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	origCtx := logsCmd.Context()
	origFollow := systemLogsFlags.Follow
	logsCmd.SetContext(context.Background())
	t.Cleanup(func() {
		logsCmd.SetContext(origCtx)
		systemLogsFlags.Follow = origFollow
	})

	for _, follow := range []bool{false, true} {
		systemLogsFlags.Follow = follow
		b := utils.SetupMeshkitLoggerTesting(t, false)
		err := logsCmd.RunE(logsCmd, nil)
		systemLogsFlags.Follow = false
		if err != nil {
			t.Fatal(err)
		}
		_, got, _ := strings.Cut(b.String(), "Starting Meshery logging...\n")
		want := "meshery-0/server\t|\tfirst\nmeshery-0/server\t|\t\nmeshery-0/server\t|\tlast\n"
		if got != want {
			t.Errorf("follow=%v: got %q want %q", follow, got, want)
		}
	}
}
