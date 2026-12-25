package k8s

import (
	"fmt"

	"github.com/meshery/meshkit/errors"
)

const (
	ErrDryRunCode       = "meshery-server-1318"
	ErrWaitForReadyCode = "meshery-server-1532"
	ErrCRDNotServedCode = "meshery-server-1538"
)

func ErrDryRun(err error, obj string) error {
	return errors.New(ErrDryRunCode, errors.Alert, []string{"error performing a dry run on the design"}, []string{err.Error()}, []string{obj}, []string{})
}

// ErrCRDNotServed reports a custom resource definition that was applied, but whose kind the cluster does not serve.
func ErrCRDNotServed(crd, groupVersion string, err error) error {
	missing := fmt.Sprintf("Definition %q, version %q.", crd, groupVersion)
	if err != nil {
		missing += " " + err.Error()
	}
	return errors.New(
		ErrCRDNotServedCode,
		errors.Alert,
		[]string{"Custom resource definition is not served by the cluster"},
		[]string{"The definition was applied and stays in the cluster, but the cluster does not serve its kind. The custom resources of this kind were not deployed.", missing},
		[]string{"The names in the definition are already used by another custom resource definition.", "The API server is overloaded.", "The connection is not allowed to read the API group of the definition."},
		[]string{"Run `kubectl describe crd` for the definition and check its conditions.", "Check that the connection can read the API group, for example with `kubectl get --raw /apis/<group>/<version>`.", "Deploy the design again."},
	)
}

func ErrWaitForReady(err error, obj string) error {
	return errors.New(ErrWaitForReadyCode, errors.Alert, []string{"error waiting for the design component to become ready"}, []string{err.Error()}, []string{obj}, []string{"Check the component's status and events in the cluster, or retry without wait to deploy without waiting for readiness"})
}
