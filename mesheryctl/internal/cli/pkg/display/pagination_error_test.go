package display

import (
	"errors"
	"testing"

	meshkiterrors "github.com/meshery/meshkit/errors"
)

// ErrPagination keeps its own code whatever the cause is, and still gives the
// cause to a caller that asks for it.
func TestErrPaginationKeepsItsCodeAndCause(t *testing.T) {
	causes := map[string]error{
		"plain":      errors.New("boom"),
		"meshkit":    meshkiterrors.New("test-1", meshkiterrors.Alert, []string{"s"}, []string{"l"}, []string{"c"}, []string{"r"}),
		"meshkit v2": meshkiterrors.NewV2("test-2", meshkiterrors.Alert, []string{"s"}, []string{"l"}, []string{"c"}, []string{"r"}, nil),
	}
	for name, cause := range causes {
		err := ErrPagination(cause, 2)
		if got := meshkiterrors.GetCode(err); got != ErrPaginationCode {
			t.Errorf("%s cause: code = %q, want %q", name, got, ErrPaginationCode)
		}
		var pageErr *PaginationError
		if !errors.As(err, &pageErr) || pageErr.Cause != cause {
			t.Errorf("%s cause: Cause not reachable through *PaginationError", name)
		}
	}
}
