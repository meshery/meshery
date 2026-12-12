package console

import (
	"strconv"

	"github.com/meshery/meshkit/errors"
)

const (
	ErrNoDriverCode           = "meshery-server-1507"
	ErrUnsupportedConsoleCode = "meshery-server-1508"
	ErrTargetNotFoundCode     = "meshery-server-1509"
	ErrInvalidTargetCode      = "meshery-server-1510"
	ErrOpenConsoleCode        = "meshery-server-1511"
	ErrConsoleLimitCode       = "meshery-server-1512"
	ErrUpgradeCode            = "meshery-server-1513"
	ErrDriverInitCode         = "meshery-server-1514"
	ErrSlowConsumerCode       = "meshery-server-1515"
	ErrConsoleForbiddenCode   = "meshery-server-1516"
	ErrInvalidLogOptionCode   = "meshery-server-1517"
	ErrResolveTargetCode      = "meshery-server-1518"
	ErrCommandNotFoundCode    = "meshery-server-1519"
)

// ErrSlowConsumer is returned when a client stops draining its socket and the
// server's outbound buffer backs up. The console is torn down rather than
// allowed to pin a goroutine and an upstream stream indefinitely.
func ErrSlowConsumer() error {
	return errors.New(
		ErrSlowConsumerCode, errors.None,
		[]string{"Console closed because the client stopped reading"},
		[]string{"Output from the console backed up beyond the server's outbound buffer because the client did not read it, so the console was terminated."},
		[]string{"The browser tab holding the console was suspended or throttled.", "The network path to the client stalled.", "The console produced output faster than the client could consume it."},
		[]string{"Reopen the console.", "If the target emits a very high volume of output, narrow the log stream with a tail limit or a time bound."},
	)
}

// ErrNoDriver is returned when a console is requested against a connection
// whose kind has no registered driver. Emitted with HTTP 400.
func ErrNoDriver(kind string) error {
	return errors.New(
		ErrNoDriverCode, errors.Alert,
		[]string{"Consoles are not supported for this connection kind"},
		[]string{"No console driver is registered for connections of kind '" + kind + "', so terminal and log consoles cannot be opened against its resources."},
		[]string{"The connection's kind does not implement terminal or log console.", "A driver for this kind exists but was not registered at startup."},
		[]string{"Open the console against a connection whose kind supports consoles, e.g. a Kubernetes connection.", "If this kind should support consoles, register its driver with the consoles registry."},
	)
}

// ErrUnsupportedConsole is returned when a driver serves the connection kind
// but cannot serve the requested console kind for the requested target, e.g. a
// terminal against a resource that has no executable process. Emitted with
// HTTP 400.
func ErrUnsupportedConsole(consoleKind, resource, reason string) error {
	ldesc := "A '" + consoleKind + "' console is not available for resource type '" + resource + "'."
	if reason != "" {
		ldesc += " " + reason
	}
	return errors.New(
		ErrUnsupportedConsoleCode, errors.Alert,
		[]string{"Console kind is not supported for this target"},
		[]string{ldesc},
		[]string{"The resource type does not support this console kind.", "The resource is not in a state that admits this console kind, e.g. a pod that is not running."},
		[]string{"Request a console kind the target supports; query the capabilities endpoint for the target to discover which kinds are available."},
	)
}

// ErrTargetNotFound is returned when the addressed resource does not exist on
// the remote end. Emitted with HTTP 404.
func ErrTargetNotFound(err error, target string) error {
	return errors.New(
		ErrTargetNotFoundCode, errors.Alert,
		[]string{"Console target not found"},
		[]string{"The resource '" + target + "' could not be found: " + err.Error()},
		[]string{"The resource was deleted or renamed after the client last listed it.", "The namespace or name in the request is misspelled.", "The connection's credentials do not grant visibility of the resource."},
		[]string{"Refresh the resource list and retry against a resource that still exists.", "Verify the namespace and name, and that the connection's credentials can read the resource."},
	)
}

// ErrInvalidTarget is returned when the target reference is malformed or is
// missing a field the driver requires. Emitted with HTTP 400.
func ErrInvalidTarget(reason string) error {
	return errors.New(
		ErrInvalidTargetCode, errors.Alert,
		[]string{"Invalid console target"},
		[]string{reason},
		[]string{"A required query parameter such as `resource` or `name` was omitted.", "A URL template did not get its parameter substituted."},
		[]string{"Supply `resource` and `name` (and `namespace` for namespaced resources) as query parameters on the console request."},
	)
}

// ErrOpenConsole wraps a failure to establish or sustain the stream to the
// remote target. It is reported to an already-upgraded client as an error
// control frame, and with HTTP 500 otherwise.
func ErrOpenConsole(err error, consoleKind string) error {
	return errors.New(
		ErrOpenConsoleCode, errors.Alert,
		[]string{"Failed to open " + consoleKind + " console"},
		[]string{err.Error()},
		[]string{"The remote API server rejected the streaming upgrade.", "The connection's credentials lack the RBAC permission the console requires, e.g. `pods/exec` or `pods/log`.", "The target became unreachable while the console was being established."},
		[]string{"Confirm the cluster is reachable and that the connection's credentials are authorized for the subresource this console uses.", "Check the Meshery server logs for the underlying transport error."},
	)
}

// ErrConsoleLimit is returned when a user already holds the maximum number of
// concurrent consoles. Emitted with HTTP 429.
func ErrConsoleLimit(limit int) error {
	return errors.New(
		ErrConsoleLimitCode, errors.Alert,
		[]string{"Too many concurrent consoles"},
		[]string{"This user already holds the maximum of " + strconv.Itoa(limit) + " concurrently open terminal and log consoles."},
		[]string{"Consoles were opened faster than they were closed.", "Browser tabs holding consoles were left open."},
		[]string{"Close an existing terminal or log console and retry.", "The per-user concurrent console limit is " + strconv.Itoa(limit) + "."},
	)
}

// ErrUpgrade is returned when the WebSocket handshake fails. The upgrader has
// already written an HTTP error response by the time this is constructed, so it
// is logged rather than surfaced on the wire.
func ErrUpgrade(err error) error {
	return errors.New(
		ErrUpgradeCode, errors.Alert,
		[]string{"Failed to upgrade connection to a WebSocket"},
		[]string{err.Error()},
		[]string{"The client is not speaking the WebSocket protocol.", "The request's Origin header does not match the server's host and is not in the allowed-origins list.", "An intermediate proxy stripped the upgrade headers."},
		[]string{"Open the console from the Meshery UI, which is served from an allowed origin.", "If Meshery is behind a proxy, configure it to forward `Upgrade` and `Connection` headers."},
	)
}

// ErrDriverInit is returned when a driver cannot be constructed for a
// connection, e.g. its credentials cannot be resolved. Emitted with HTTP 500.
func ErrDriverInit(err error, kind string) error {
	return errors.New(
		ErrDriverInitCode, errors.Alert,
		[]string{"Failed to initialize the console driver"},
		[]string{"A console driver for connection kind '" + kind + "' could not be built: " + err.Error()},
		[]string{"The connection has no credential associated with it.", "The stored credential is malformed or has been revoked.", "The remote provider could not be reached to fetch the credential."},
		[]string{"Re-register the connection so a fresh credential is stored.", "Verify the connection is in a connected state before opening a console against it."},
	)
}

// ErrConsoleForbidden is returned when the remote end refuses the connection's
// credentials for the operation a console needs, e.g. RBAC denies `pods/exec`.
// It is split out of ErrOpenConsole because the fix lies with whoever grants
// the credential, not with the cluster's reachability. Emitted with HTTP 403.
func ErrConsoleForbidden(err error) error {
	return errors.New(
		ErrConsoleForbiddenCode, errors.Alert,
		[]string{"Not authorized to open this console"},
		[]string{"The target refused the connection's credentials: " + err.Error()},
		[]string{"The connection's credentials lack the RBAC permission this console requires: `pods/exec` (create) for a terminal, `pods/log` (get) for logs, and `get` on the addressed resource.", "The connection's token has expired or been revoked."},
		[]string{"Grant the connection's identity the missing permission, e.g. with a Role and RoleBinding in the target namespace.", "Re-register the connection with credentials that are currently valid."},
	)
}

// ErrInvalidLogOption is returned when a log console's stream parameters are
// malformed. Emitted with HTTP 400.
func ErrInvalidLogOption(param string) error {
	return errors.New(
		ErrInvalidLogOptionCode, errors.Alert,
		[]string{"Invalid log console parameter"},
		[]string{"The `" + param + "` query parameter must be a non-negative integer."},
		[]string{"The client sent a negative, fractional or non-numeric value."},
		[]string{"Omit `" + param + "` or set it to a non-negative integer."},
	)
}

// ErrResolveTarget wraps a failure to look up the target, other than it not
// existing, while resolving what consoles it supports. Emitted with HTTP 500.
func ErrResolveTarget(err error, target string) error {
	return errors.New(
		ErrResolveTargetCode, errors.Alert,
		[]string{"Failed to resolve console target"},
		[]string{"The resource '" + target + "' could not be inspected: " + err.Error()},
		[]string{"The cluster's API server is unreachable or timed out.", "The resource's owner is in a state the driver could not interpret."},
		[]string{"Confirm the connection is connected and its cluster is reachable, then retry.", "Check the Meshery server logs for the underlying API error."},
	)
}

// ErrCommandNotFound is returned when the container has no executable at the
// path a terminal tried to start, which is what every minimal (distroless,
// scratch) image reports for a shell. It is split out of ErrOpenConsole because
// nothing is wrong with the cluster or the credentials: the image simply ships
// nothing to run. Emitted with HTTP 400 when it can be.
func ErrCommandNotFound(err error, command string) error {
	return errors.New(
		ErrCommandNotFoundCode, errors.Alert,
		[]string{"No shell or command available in this container"},
		[]string{"The container has no executable for `" + command + "`: " + err.Error()},
		[]string{"The container runs a minimal image (distroless or scratch) that ships without a shell.", "The requested `command` is not installed in the image or is not on its PATH."},
		[]string{"Open the container's logs console instead; it does not need a shell.", "Request a command that exists in the image with the `command` query parameter.", "Attach an ephemeral debug container that has a shell, e.g. `kubectl debug -it <pod> --image=busybox --target=<container>`."},
	)
}
