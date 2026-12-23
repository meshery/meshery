package k8s

import (
	"fmt"

	"github.com/meshery/meshkit/errors"
)

const (
	ErrDryRunCode       = "meshery-server-1318"
	ErrCRDNotServedCode = "meshery-server-1532"
)

func ErrDryRun(err error, obj string) error {
	return errors.New(ErrDryRunCode, errors.Alert, []string{"error performing a dry run on the design"}, []string{err.Error()}, []string{obj}, []string{})
}

// ErrCRDNotServed reports a custom resource definition that was applied, but whose kind the cluster does not serve.
func ErrCRDNotServed(crd, groupVersion string, err error) error {
	long := fmt.Sprintf("%q was applied, but the cluster does not serve it in %q", crd, groupVersion)
	if err != nil {
		long += ": " + err.Error()
	}
	return errors.New(
		ErrCRDNotServedCode,
		errors.Alert,
		[]string{"Custom resource definition is not served by the cluster"},
		[]string{long},
		[]string{"The names in the definition are already used by another custom resource definition.", "The API server is overloaded."},
		[]string{fmt.Sprintf("Run `kubectl describe crd %s` and check its conditions.", crd), "Deploy the design again."},
	)
}
