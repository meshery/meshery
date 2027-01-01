package patterns

import (
	"fmt"

	"github.com/meshery/meshkit/errors"
)

const ErrProvisionPanicCode = "meshery-server-1497"

// ErrProvisionPanic reports a component that panicked during provisioning execution.
func ErrProvisionPanic(component string, r interface{}) error {
	return errors.New(
		ErrProvisionPanicCode,
		errors.Alert,
		[]string{"Component panicked during provisioning"},
		[]string{fmt.Sprintf("A panic occurred while provisioning component %q: %v", component, r)},
		[]string{"Runtime fault occurred in component visitor execution"},
		[]string{"Inspect component configuration and provider logs for runtime failures"},
	)
}
