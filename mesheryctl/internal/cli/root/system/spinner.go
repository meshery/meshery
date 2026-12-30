package system

import (
	"github.com/briandowns/spinner"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

// newSystemSpinner creates the spinner shown while a system operation is in
// flight. Tests replace it to capture the spinner's output.
var newSystemSpinner = utils.CreateDefaultSpinner

// stopSpinnerWithResult stops s. The final message of a system operation
// spinner reports success, and the spinner prints it on every Stop, so it is
// cleared first when the operation failed.
func stopSpinnerWithResult(s *spinner.Spinner, success bool) {
	if !success {
		s.Lock()
		s.FinalMSG = ""
		s.Unlock()
	}
	s.Stop()
}
