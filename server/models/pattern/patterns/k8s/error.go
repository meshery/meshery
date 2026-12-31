package k8s

import (
	"github.com/meshery/meshkit/errors"
)

const (
	ErrDryRunCode       = "meshery-server-1318"
	ErrWaitForReadyCode = "meshery-server-1532"
)

func ErrDryRun(err error, obj string) error {
	return errors.New(ErrDryRunCode, errors.Alert, []string{"error performing a dry run on the design"}, []string{err.Error()}, []string{obj}, []string{})
}

func ErrWaitForReady(err error, obj string) error {
	return errors.New(ErrWaitForReadyCode, errors.Alert, []string{"error waiting for the design component to become ready"}, []string{err.Error()}, []string{obj}, []string{"Check the component's status and events in the cluster, or retry without wait to deploy without waiting for readiness", "For a custom resource definition, run `kubectl describe crd` and check that its names are accepted. Meshery always waits until the cluster serves its kind, so deploy the design again once it does."})
}
