package machines

import (
	stderrors "errors"
	"testing"

	"github.com/meshery/meshkit/errors"
)

func callErrorConstructor(fn func() error) (recovered any, result error) {
	defer func() {
		recovered = recover()
	}()
	result = fn()
	return
}

func TestErrorConstructorsHandleNilUnderlyingError(t *testing.T) {
	tests := []struct {
		name string
		fn   func() error
		code string
	}{
		{"ErrInititalizeK8sMachine", func() error { return ErrInititalizeK8sMachine(nil) }, ErrInititalizeK8sMachineCode},
		{"ErrAssertMachineCtx", func() error { return ErrAssertMachineCtx(nil) }, ErrAssetMachineCtxCode},
		{"ErrInvalidType", func() error { return ErrInvalidType(nil) }, ErrInvalidTypeCode},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recovered, got := callErrorConstructor(tt.fn)
			if recovered != nil {
				t.Errorf("constructor panicked with nil underlying error: %v", recovered)
				return
			}
			if got == nil {
				t.Fatal("constructor returned a nil error")
			}

			meshErr, ok := got.(*errors.Error)
			if !ok {
				t.Fatalf("expected *errors.Error, got %T", got)
			}
			if meshErr.Code != tt.code {
				t.Errorf("error code = %q, want %q", meshErr.Code, tt.code)
			}
			if len(meshErr.LongDescription) != 1 || meshErr.LongDescription[0] != "No underlying error was provided." {
				t.Errorf("long description = %v, want nil-error fallback", meshErr.LongDescription)
			}
		})
	}
}

func TestErrorConstructorsPreserveUnderlyingError(t *testing.T) {
	cause := stderrors.New("underlying failure")
	tests := []struct {
		name string
		fn   func() error
	}{
		{"ErrInititalizeK8sMachine", func() error { return ErrInititalizeK8sMachine(cause) }},
		{"ErrAssertMachineCtx", func() error { return ErrAssertMachineCtx(cause) }},
		{"ErrInvalidType", func() error { return ErrInvalidType(cause) }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.fn()
			meshErr, ok := got.(*errors.Error)
			if !ok {
				t.Fatalf("expected *errors.Error, got %T", got)
			}
			if len(meshErr.LongDescription) != 1 || meshErr.LongDescription[0] != cause.Error() {
				t.Errorf("long description = %v, want %q", meshErr.LongDescription, cause.Error())
			}
		})
	}
}

func TestErrInvalidTypeHasTypeSpecificDescription(t *testing.T) {
	result := ErrInvalidType(stderrors.New("unexpected value"))
	got, ok := result.(*errors.Error)
	if !ok {
		t.Fatalf("expected *errors.Error, got %T", result)
	}

	if len(got.ShortDescription) != 1 || got.ShortDescription[0] != "Provided value has an invalid type" {
		t.Errorf("short description = %v, want %q", got.ShortDescription, "Provided value has an invalid type")
	}
	if len(got.ProbableCause) != 1 || got.ProbableCause[0] != "The provided value does not match the expected type." {
		t.Errorf("probable cause = %v, want %q", got.ProbableCause, "The provided value does not match the expected type.")
	}
	if len(got.SuggestedRemediation) != 1 || got.SuggestedRemediation[0] != "Provide a value of the expected type." {
		t.Errorf("remediation = %v, want %q", got.SuggestedRemediation, "Provide a value of the expected type.")
	}
}
