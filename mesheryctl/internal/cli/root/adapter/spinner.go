package adapter

import (
	"github.com/briandowns/spinner"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

// newOperationSpinner creates the spinner shown while an adapter operation
// request is in flight. Tests replace it to capture the spinner's output.
var newOperationSpinner = utils.CreateDefaultSpinner

// stopOperationSpinner stops s. The final message of an operation spinner
// reports success ("ISTIO infrastructure deployed"), and the spinner prints it
// on every Stop, so it is cleared first when the operation failed.
func stopOperationSpinner(s *spinner.Spinner, err error) {
	if err != nil {
		s.Lock()
		s.FinalMSG = ""
		s.Unlock()
	}
	s.Stop()
}
