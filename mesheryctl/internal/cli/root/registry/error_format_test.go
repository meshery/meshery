package registry

import (
	"errors"
	"strings"
	"testing"

	meshkiterrors "github.com/meshery/meshkit/errors"
)

// TestErrGenerateComponentFormat is a regression test for issue #22681: the
// short description carried bare "%s" format verbs that were never fed through
// Sprintf, so compName and modelName were appended as stray slice elements and
// the literal "%s" surfaced to the user. The short description must now contain
// both interpolated values and no literal format verb.
func TestErrGenerateComponentFormat(t *testing.T) {
	const (
		compName  = "my-component"
		modelName = "my-model"
	)
	underlying := errors.New("schema validation failed")

	err := ErrGenerateComponent(underlying, modelName, compName)
	if err == nil {
		t.Fatal("ErrGenerateComponent returned nil, expected a wrapped error")
	}

	sdesc := meshkiterrors.GetSDescription(err)
	if !strings.Contains(sdesc, compName) {
		t.Errorf("short description %q does not contain interpolated compName %q", sdesc, compName)
	}
	if !strings.Contains(sdesc, modelName) {
		t.Errorf("short description %q does not contain interpolated modelName %q", sdesc, modelName)
	}
	if strings.Contains(sdesc, "%s") || strings.Contains(sdesc, "%v") {
		t.Errorf("short description %q still contains a literal format verb", sdesc)
	}
}

// TestErrParsingSheetFormat is a regression test for issue #22753: the probable
// cause carried a bare "%s" verb that was never fed through Sprintf, so the sheet
// name never appeared and a literal "%s" surfaced to the user. The probable cause
// must now contain the interpolated sheet name and no literal format verb.
func TestErrParsingSheetFormat(t *testing.T) {
	const obj = "Models"
	underlying := errors.New("boom")

	err := ErrParsingSheet(underlying, obj)
	if err == nil {
		t.Fatal("ErrParsingSheet returned nil, expected a wrapped error")
	}

	cause := meshkiterrors.GetCause(err)
	if !strings.Contains(cause, obj) {
		t.Errorf("probable cause %q does not contain interpolated sheet name %q", cause, obj)
	}
	if strings.Contains(cause, "%s") || strings.Contains(cause, "%v") {
		t.Errorf("probable cause %q still contains a literal format verb", cause)
	}
}
