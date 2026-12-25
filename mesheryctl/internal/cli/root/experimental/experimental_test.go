package experimental

import (
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
)

func TestExpRejectsUnknownCommand(t *testing.T) {
	ExpCmd.SetArgs([]string{"foo"})
	t.Cleanup(func() { ExpCmd.SetArgs(nil) })

	err := ExpCmd.Execute()
	if err == nil {
		t.Fatal("expected an error for an unknown command")
	}
	if code := meshkiterrors.GetCode(err); code != utils.ErrInvalidArgumentCode {
		t.Fatalf("got error code %q, want %q", code, utils.ErrInvalidArgumentCode)
	}
	want := "'foo' is an invalid command. Use 'mesheryctl exp --help' to display usage guide.\nSee "
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error %q does not contain %q", err.Error(), want)
	}
}
