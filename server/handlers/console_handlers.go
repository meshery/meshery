package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/console"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"

	// Registers the Kubernetes console driver. Support for another connection
	// kind arrives as another blank import here, with no change to this file.
	_ "github.com/meshery/meshery/server/console/kubernetes"

	mkerrors "github.com/meshery/meshkit/errors"
)

// copyBufferSize is the chunk size for relaying log output to the client. Log
// lines are small; batching them into a few KiB per frame keeps the frame count
// down without adding perceptible latency to a followed stream.
const copyBufferSize = 8 << 10

// GetConsoleCapabilities handles
// GET /api/integrations/connections/{connectionId}/console/capabilities.
//
// It reports which console kinds the addressed resource admits, so the UI can
// decide whether to offer a terminal or a log tail before the user clicks, and
// which containers they may choose between.
func (h *Handler) GetConsoleCapabilities(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	driver, target, status, err := h.resolveConsoleDriver(req, provider)
	if err != nil {
		h.logConsoleError(err, status)
		writeMeshkitError(w, err, status)
		return
	}

	caps, err := driver.Capabilities(req.Context(), target)
	if err != nil {
		status := consoleErrorStatus(err)
		h.logConsoleError(err, status)
		writeMeshkitError(w, err, status)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(caps); err != nil && !isNilLogger(h.log) {
		h.log.Error(models.ErrMarshal(err, "console capabilities"))
	}
}

// TerminalConsoleHandler handles
// GET /api/integrations/connections/{connectionId}/console/terminal.
//
// It upgrades to a WebSocket and runs an interactive terminal against the
// target for the life of the socket.
func (h *Handler) TerminalConsoleHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	h.serveConsole(w, req, user, provider, console.KindTerminal, func(ctx context.Context, driver console.Driver, target console.TargetRef, socket *console.Socket) error {
		terminal, ok := driver.(console.TerminalDriver)
		if !ok {
			return console.ErrUnsupportedConsole(string(console.KindTerminal), target.Resource, "")
		}
		return terminal.OpenTerminal(ctx, target, console.TerminalOptions{
			Command: req.URL.Query()["command"],
		}, console.TerminalIO{
			Stdin:  socket.Stdin(),
			Stdout: socket.Stdout(),
			Resize: socket.Resize(),
		})
	})
}

// LogConsoleHandler handles
// GET /api/integrations/connections/{connectionId}/console/logs.
//
// It upgrades to a WebSocket and relays the target's log output. With
// `follow=true` the socket stays open until the client leaves; otherwise it
// closes once the available history has been sent.
func (h *Handler) LogConsoleHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	if user == nil {
		h.rejectConsole(w, req, ErrRetrieveUserToken(errors.New("user unauthorized")), http.StatusUnauthorized)
		return
	}

	opts, err := logOptionsFromQuery(req)
	if err != nil {
		h.rejectConsole(w, req, err, http.StatusBadRequest)
		return
	}

	h.serveConsole(w, req, user, provider, console.KindLogs, func(ctx context.Context, driver console.Driver, target console.TargetRef, socket *console.Socket) error {
		streamer, ok := driver.(console.LogStreamer)
		if !ok {
			return console.ErrUnsupportedConsole(string(console.KindLogs), target.Resource, "")
		}
		stream, err := streamer.StreamLogs(ctx, target, opts)
		if err != nil {
			return err
		}
		defer func() {
			_ = stream.Close()
		}()

		// io.CopyBuffer, not io.Copy: the log stream implements WriteTo, which
		// io.Copy would prefer, handing our writer whatever chunk size the
		// stream feels like and bypassing the buffer sizing above.
		_, err = io.CopyBuffer(socket.Stdout(), stream, make([]byte, copyBufferSize))
		switch {
		case err == nil:
			// The stream reached its end. Copy reports that as success.
			return nil
		case errors.Is(err, io.ErrClosedPipe), ctx.Err() != nil:
			// The client left. The socket teardown and the context cancellation
			// race each other, so either may be what surfaces here; neither is
			// a failure worth logging or reporting.
			return nil
		default:
			return console.ErrOpenConsole(err, string(console.KindLogs))
		}
	})
}

// runConsole is the body of a console, run after the socket is upgraded.
type runConsole func(ctx context.Context, driver console.Driver, target console.TargetRef, socket *console.Socket) error

// serveConsole is the shared lifecycle for every console kind.
//
// Everything that can fail before the console starts — a bad target, an
// unsupported kind, an exhausted console budget — is settled before the socket
// is handed to the driver, and reported through rejectConsole, so the client
// receives the same coded error whether it failed then or mid-stream.
func (h *Handler) serveConsole(w http.ResponseWriter, req *http.Request, user *models.User, provider models.Provider, kind console.Kind, run runConsole) {
	if user == nil {
		h.rejectConsole(w, req, ErrRetrieveUserToken(errors.New("user unauthorized")), http.StatusUnauthorized)
		return
	}

	driver, target, status, err := h.resolveConsoleDriver(req, provider)
	if err != nil {
		h.rejectConsole(w, req, err, status)
		return
	}

	caps, err := driver.Capabilities(req.Context(), target)
	if err != nil {
		h.rejectConsole(w, req, err, consoleErrorStatus(err))
		return
	}
	if !console.Supports(caps, kind) {
		h.rejectConsole(w, req, console.ErrUnsupportedConsole(string(kind), target.Resource, caps.Reason), http.StatusBadRequest)
		return
	}

	release, err := console.Limit.Acquire(user.ID.String())
	if err != nil {
		h.rejectConsole(w, req, err, http.StatusTooManyRequests)
		return
	}
	defer release()

	socket, err := console.Upgrade(w, req, h.log)
	if err != nil {
		// The upgrader has already written an HTTP error response.
		if !isNilLogger(h.log) {
			h.log.Error(err)
		}
		return
	}

	// From here the socket owns the response. Every exit path below closes it
	// with a code, after a terminal control frame explaining why.
	ctx := socket.Start(req.Context())

	if err := socket.SendControl(console.ControlMessage{
		Type:         console.ControlReady,
		Capabilities: &caps,
	}); err != nil {
		if !isNilLogger(h.log) {
			h.log.Debug("console client vanished before it was ready: " + err.Error())
		}
		socket.Close(console.CloseConsoleFailed, "client went away")
		return
	}

	err = run(ctx, driver, target, socket)
	h.finishConsole(socket, kind, err)
}

// finishConsole sends the single terminal control frame that ends every console
// and closes the socket, so a client never has to infer from a bare close code
// why its stream stopped.
func (h *Handler) finishConsole(socket *console.Socket, kind console.Kind, err error) {
	var exitErr *console.ExitError

	switch {
	case err == nil:
		final := console.ControlMessage{Type: console.ControlEOF}
		if kind == console.KindTerminal {
			final = console.ControlMessage{Type: console.ControlExit, ExitCode: 0}
		}
		_ = socket.SendControl(final)
		socket.Close(console.CloseConsoleEnded, "console ended")

	case errors.As(err, &exitErr):
		_ = socket.SendControl(console.ControlMessage{Type: console.ControlExit, ExitCode: exitErr.Code})
		socket.Close(console.CloseConsoleEnded, "command exited")

	default:
		// A driver is expected to return coded errors, but one that leaks a
		// bare error must not put MeshKit's "None" placeholder on the wire.
		if !console.IsCoded(err) {
			err = console.ErrOpenConsole(err, string(kind))
		}
		h.logConsoleError(err, consoleErrorStatus(err))
		socket.Fail(err)
	}
}

// rejectConsole reports a console request that failed before the console
// started.
//
// A WebSocket client is upgraded and sent an error control frame rather than an
// HTTP error: a browser's WebSocket API discards the status and body of a
// refused handshake, so the MeshKit error would otherwise reach the user as an
// anonymous "connection lost". Any other caller, such as a script probing the
// endpoint, gets the error as an ordinary HTTP response with status.
func (h *Handler) rejectConsole(w http.ResponseWriter, req *http.Request, err error, status int) {
	h.logConsoleError(err, status)
	if !console.IsWebSocketRequest(req) {
		writeMeshkitError(w, err, status)
		return
	}
	if !console.IsCoded(err) {
		err = ErrGetConnections(err)
	}
	console.Reject(w, req, h.log, err)
}

// logConsoleError logs a console failure at a level matching its cause: a
// request the client got wrong, or a resource it may not touch, is not a server
// fault.
func (h *Handler) logConsoleError(err error, status int) {
	if isNilLogger(h.log) {
		return
	}
	if status < http.StatusInternalServerError {
		h.log.Warn(err)
		return
	}
	h.log.Error(err)
}

// resolveConsoleDriver turns the request into a driver bound to the addressed
// connection plus the target within it. On failure it returns the error and the
// HTTP status it maps to, and leaves reporting it to the caller.
func (h *Handler) resolveConsoleDriver(req *http.Request, provider models.Provider) (console.Driver, console.TargetRef, int, error) {
	var target console.TargetRef

	token, _ := req.Context().Value(models.TokenCtxKey).(string)

	connection, status, err := fetchConnection(req, token, provider)
	if err != nil {
		return nil, target, status, err
	}

	target, err = targetFromQuery(req)
	if err != nil {
		return nil, target, http.StatusBadRequest, err
	}

	driver, err := console.Default.Driver(req.Context(), console.ConnectionContext{
		Connection: connection,
		Provider:   provider,
		Token:      token,
	})
	if err != nil {
		return nil, target, consoleErrorStatus(err), err
	}
	return driver, target, http.StatusOK, nil
}

// targetFromQuery reads the target reference out of the query string.
func targetFromQuery(req *http.Request) (console.TargetRef, error) {
	query := req.URL.Query()
	target := console.TargetRef{
		Resource:  strings.TrimSpace(query.Get("resource")),
		Namespace: strings.TrimSpace(query.Get("namespace")),
		Name:      strings.TrimSpace(query.Get("name")),
		Container: strings.TrimSpace(query.Get("container")),
	}
	if target.Resource == "" {
		return target, console.ErrInvalidTarget("the `resource` query parameter is required")
	}
	if target.Name == "" {
		return target, console.ErrInvalidTarget("the `name` query parameter is required")
	}
	return target, nil
}

// logOptionsFromQuery reads the log stream parameters out of the query string.
func logOptionsFromQuery(req *http.Request) (console.LogOptions, error) {
	query := req.URL.Query()
	opts := console.LogOptions{
		Follow:     query.Get("follow") == "true",
		Previous:   query.Get("previous") == "true",
		Timestamps: query.Get("timestamps") == "true",
	}

	tailLines, err := optionalPositiveInt64(query.Get("tailLines"), "tailLines")
	if err != nil {
		return opts, err
	}
	opts.TailLines = tailLines

	sinceSeconds, err := optionalPositiveInt64(query.Get("sinceSeconds"), "sinceSeconds")
	if err != nil {
		return opts, err
	}
	// The Kubernetes API rejects sinceSeconds=0, and a zero-second window is
	// meaningless anyway; treat it as unset.
	if sinceSeconds != nil && *sinceSeconds == 0 {
		sinceSeconds = nil
	}
	opts.SinceSeconds = sinceSeconds

	return opts, nil
}

// optionalPositiveInt64 parses an absent-or-non-negative integer parameter.
func optionalPositiveInt64(raw, name string) (*int64, error) {
	if raw == "" {
		return nil, nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 0 {
		return nil, console.ErrInvalidLogOption(name)
	}
	return &value, nil
}

// consoleErrorStatus maps a console error's MeshKit code onto an HTTP status.
// Keeping the mapping in one place is why the consoles package returns coded
// errors instead of bare sentinels.
func consoleErrorStatus(err error) int {
	switch mkerrors.GetCode(err) {
	case console.ErrTargetNotFoundCode:
		return http.StatusNotFound
	case console.ErrInvalidTargetCode, console.ErrInvalidLogOptionCode, console.ErrNoDriverCode, console.ErrUnsupportedConsoleCode, console.ErrCommandNotFoundCode:
		return http.StatusBadRequest
	case console.ErrConsoleForbiddenCode:
		return http.StatusForbidden
	case console.ErrConsoleLimitCode:
		return http.StatusTooManyRequests
	default:
		return http.StatusInternalServerError
	}
}

// fetchConnection resolves the {connectionId} path parameter into a connection
// of any kind, returning the HTTP status a failure maps to. Whether that kind
// can serve consoles is the registry's call, not this function's, which is what
// keeps the handler free of Kubernetes.
func fetchConnection(req *http.Request, token string, provider models.Provider) (*connections.Connection, int, error) {
	if isNilProvider(provider) {
		return nil, http.StatusInternalServerError, ErrNilProvider()
	}
	connectionID, err := uuid.FromString(mux.Vars(req)["connectionId"])
	if err != nil || connectionID == uuid.Nil {
		return nil, http.StatusBadRequest, ErrEmptyConnectionID()
	}
	connection, statusCode, err := provider.GetConnectionByID(token, connectionID)
	if err != nil {
		if statusCode < http.StatusContinue {
			statusCode = http.StatusInternalServerError
		}
		return nil, statusCode, err
	}
	if connection == nil {
		if statusCode < http.StatusBadRequest {
			statusCode = http.StatusNotFound
		}
		return nil, statusCode, ErrGetConnections(errors.New("connection not found"))
	}
	return connection, http.StatusOK, nil
}
