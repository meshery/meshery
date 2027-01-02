package machines

import (
	"fmt"

	"github.com/meshery/meshkit/errors"
)

const (
	ErrInvalidTransitionCode      = "meshery-server-1214"
	ErrInvalidTransitionEventCode = "meshery-server-1215"
	ErrInititalizeK8sMachineCode  = "meshery-server-1216"
	ErrAssetMachineCtxCode        = "meshery-server-1217"
	ErrInvalidTypeCode            = "meshery-server-1218"
	ErrConnectionNotFoundCode     = "meshery-server-1444"
	ErrProviderNotFoundCode       = "meshery-server-1549"
	ErrReadStoredConnectionCode   = "meshery-server-1546"
	ErrConnectionHealthCheckCode  = "meshery-server-1547"
)

func ErrInvalidTransition(from, to StateType) error {
	return errors.New(ErrInvalidTransitionCode, errors.Alert, []string{fmt.Sprintf("transition restricted from \"%s\" to \"%s\"", from, to)}, []string{}, []string{}, []string{})
}

func ErrInvalidTransitionEvent(from StateType, event EventType) error {
	return errors.New(ErrInvalidTransitionEventCode, errors.Alert, []string{fmt.Sprintf("unsupported transition event received \"%s\" for the state \"%s\"", event, from)}, []string{}, []string{}, []string{})
}

func errorMessageOrFallback(err error) string {
	if err == nil {
		return "No underlying error was provided."
	}
	return err.Error()
}

func ErrInititalizeK8sMachine(err error) error {
	return errors.New(ErrInititalizeK8sMachineCode, errors.Alert, []string{"Provided connection id is invalid"}, []string{errorMessageOrFallback(err)}, []string{"Provided ID is not a valid uuid."}, []string{"Hard delete and reinitialise the connection process."})
}

func ErrAssertMachineCtx(err error) error {
	return errors.New(ErrAssetMachineCtxCode, errors.Alert, []string{"type assertion of context to *kubernetes.MachineCtx failed"}, []string{errorMessageOrFallback(err)}, []string{"The machine context has become invalid."}, []string{"Retry the operation or try archiving and reinitializing the connection"})
}

func ErrInvalidType(err error) error {
	return errors.New(ErrInvalidTypeCode, errors.Alert, []string{"Provided value has an invalid type"}, []string{errorMessageOrFallback(err)}, []string{"The provided value does not match the expected type."}, []string{"Provide a value of the expected type."})
}

func ErrConnectionNotFound(id string) error {
	return errors.New(ErrConnectionNotFoundCode, errors.Alert, []string{fmt.Sprintf("No connection found with id \"%s\" while updating its status.", id)}, []string{"The provider returned no connection for the given id without reporting an error."}, []string{"The connection may have been deleted, or the persisted record is missing."}, []string{"Reinitialise the connection, or verify the connection id exists in the provider."})
}

func ErrReadStoredConnection(id string, err error) error {
	return errors.New(ErrReadStoredConnectionCode, errors.Alert, []string{"Unable to read the stored connection to check it before connecting"}, []string{fmt.Sprintf("Connection %s: %v", id, err)}, []string{"The connection was not registered, was deleted, or its credential could not be read"}, []string{"Register the connection again, then connect it"})
}

func ErrConnectionHealthCheck(origin string) error {
	return errors.New(ErrConnectionHealthCheckCode, errors.Alert, []string{"The connection's health check failed"}, []string{fmt.Sprintf("The health check of %s failed", origin)}, []string{"The URL is incorrect or not reachable from Meshery", "The service rejected the linked credential"}, []string{"Check the connection's URL and credential, register the connection again with the corrected details, then connect it"})
}

// ErrProviderNotFound constructs a MeshKit error when a provider cannot be retrieved from context.
func ErrProviderNotFound(err error) error {
	return errors.New(
		ErrProviderNotFoundCode,
		errors.Alert,
		[]string{"Failed to retrieve provider from context"},
		[]string{errorMessageOrFallback(err)},
		[]string{"Provider is not set or is nil in the execution context."},
		[]string{"Ensure a valid provider is attached to the context before running the state machine action."},
	)
}
