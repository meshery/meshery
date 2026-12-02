package router

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"net/http"

	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/logger"
)

// Option configures NewRouter.
type Option func(*routerOptions)

type routerOptions struct {
	log                    logger.Handler
	preRecoveryMiddlewares []mux.MiddlewareFunc
}

// WithLogger sets the logger the recovery middleware writes contained panics
// to. Without it a panic is still contained, counted and passed to the
// registered hooks; it is just not logged.
func WithLogger(log logger.Handler) Option {
	return func(o *routerOptions) { o.log = log }
}

// WithPreRecoveryMiddleware registers middleware before the recovery middleware,
// ensuring it executes outside recovery and observes recovered 500 responses and durations.
func WithPreRecoveryMiddleware(mw ...mux.MiddlewareFunc) Option {
	return func(o *routerOptions) {
		o.preRecoveryMiddlewares = append(o.preRecoveryMiddlewares, mw...)
	}
}

// recoveryMiddleware answers a panicking HTTP handler with a structured 500
// instead of an aborted connection.
//
// net/http already stops a handler panic from crashing the process: it logs the
// panic and closes the connection. What the client gets then is a reset with no
// body, and the panic is invisible to Meshery's own counters and hooks. This
// middleware turns it into the same MeshKit error body every other failure
// uses, logs the stack server-side only, and reports it through
// utils.ReportRecoveredPanic like any other contained panic.
//
// It does not help a goroutine a handler starts: that needs its own guard
// (utils.SafeGo or utils.Guard).
func recoveryMiddleware(log logger.Handler) mux.MiddlewareFunc {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rw := &recoveryWriter{ResponseWriter: w}
			defer func() {
				recovered := recover()
				if recovered == nil {
					return
				}
				// net/http's own signal to abort a response quietly; it is not
				// a defect and must reach net/http untouched.
				if recovered == http.ErrAbortHandler {
					panic(recovered)
				}

				utils.ReportRecoveredPanic("http "+r.Method+" "+routeLabel(r), recovered, log)

				// A hijacked connection (WebSocket) is no longer HTTP, so there is
				// nothing to answer on it.
				if rw.hijacked {
					return
				}
				// The client already holds part of the response. Returning now
				// would let net/http finish it as if it were complete, so a
				// truncated body would look whole. Abort it instead, quietly,
				// as net/http itself does for http.ErrAbortHandler.
				if rw.wroteHeader {
					panic(http.ErrAbortHandler)
				}
				// Headers the handler set describe the body it meant to send,
				// not this error body. A stale length or encoding would stop the
				// client from reading it.
				h := w.Header()
				h.Del("Content-Length")
				h.Del("Content-Encoding")
				httputil.WriteMeshkitError(w, models.ErrHandlerPanic(), http.StatusInternalServerError)
			}()
			next.ServeHTTP(rw, r)
		})
	}
}

// routeLabel names a request by its route template, so the label stays
// low-cardinality (no ids) when it is used as a counter key.
func routeLabel(r *http.Request) string {
	if route := mux.CurrentRoute(r); route != nil {
		if tmpl, err := route.GetPathTemplate(); err == nil && tmpl != "" {
			return tmpl
		}
	}
	return "unmatched"
}

// recoveryWriter records whether the response has started, so the middleware
// knows if it can still send a 500. It passes Flush, FlushError, and Hijack
// through, because Meshery serves streaming responses and GraphQL subscriptions
// over WebSocket; wrapping the writer must not take any of them away.
type recoveryWriter struct {
	http.ResponseWriter
	wroteHeader bool
	hijacked    bool
}

func (w *recoveryWriter) WriteHeader(code int) {
	// Interim 1xx statuses (100, 103) are followed by the real one, so the
	// response has not started and a 500 can still be sent. 101 Switching
	// Protocols is final. The flag is set only after the delegated call
	// returns: net/http panics on a status it rejects (outside 100-999) before
	// committing anything, and then a 500 can still be sent.
	w.ResponseWriter.WriteHeader(code)
	if isFinalStatus(code) {
		w.wroteHeader = true
	}
}

func (w *recoveryWriter) Write(b []byte) (int, error) {
	w.wroteHeader = true
	return w.ResponseWriter.Write(b)
}

// Flush implements http.Flusher. Flushing sends the headers, so the response
// has started.
func (w *recoveryWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		w.wroteHeader = true
		f.Flush()
	}
}

// FlushError implements the FlushError interface checked by http.ResponseController.
func (w *recoveryWriter) FlushError() error {
	if f, ok := w.ResponseWriter.(interface{ FlushError() error }); ok {
		err := f.FlushError()
		if !errors.Is(err, http.ErrNotSupported) {
			w.wroteHeader = true
		}
		return err
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		w.wroteHeader = true
		f.Flush()
		return nil
	}
	return http.ErrNotSupported
}

// Hijack implements http.Hijacker for WebSocket upgrades.
func (w *recoveryWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := hijackResponseWriter(w.ResponseWriter)
	if err == nil {
		w.hijacked = true
	}
	return conn, rw, err
}

// Unwrap lets http.NewResponseController reach the underlying writer.
func (w *recoveryWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

type flushErrorWriter struct {
	http.ResponseWriter
	target      interface{ FlushError() error }
	wroteHeader bool
}

func preserveFlushError(w http.ResponseWriter) http.ResponseWriter {
	if _, ok := w.(interface{ FlushError() error }); ok {
		return w
	}
	target, ok := findFlushError(w)
	if !ok {
		return w
	}
	return &flushErrorWriter{ResponseWriter: w, target: target}
}

func findFlushError(w http.ResponseWriter) (interface{ FlushError() error }, bool) {
	for w != nil {
		if f, ok := w.(interface{ FlushError() error }); ok {
			return f, true
		}
		u, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return nil, false
		}
		w = u.Unwrap()
	}
	return nil, false
}

func (w *flushErrorWriter) WriteHeader(code int) {
	w.ResponseWriter.WriteHeader(code)
	if isFinalStatus(code) {
		w.wroteHeader = true
	}
}

func (w *flushErrorWriter) Write(b []byte) (int, error) {
	w.wroteHeader = true
	return w.ResponseWriter.Write(b)
}

func (w *flushErrorWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		w.wroteHeader = true
		f.Flush()
	}
}

func (w *flushErrorWriter) FlushError() error {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.target.FlushError()
}

func (w *flushErrorWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return hijackResponseWriter(w.ResponseWriter)
}

func (w *flushErrorWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func isFinalStatus(code int) bool {
	return code >= http.StatusOK || code == http.StatusSwitchingProtocols
}

func hijackResponseWriter(w http.ResponseWriter) (net.Conn, *bufio.ReadWriter, error) {
	h, ok := w.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("the underlying ResponseWriter does not support hijacking")
	}
	return h.Hijack()
}
