package design

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	meshkiterrors "github.com/meshery/meshkit/errors"
)

// TestDesignRemediationFormat is a regression test for issue #22681: the
// suggested-remediation strings carried a bare "%v" format verb that was never
// fed through Sprintf, so the usage message was appended as a stray slice
// element and the literal "%v" surfaced to the user. Each remediation must now
// contain the interpolated usage text and no literal format verb.
func TestDesignRemediationFormat(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string // a distinctive substring of the interpolated usage message
	}{
		{"ErrDesignManifest", ErrDesignManifest(), "mesheryctl design import"},
		{"ErrDesignFileNotProvided", ErrDesignFileNotProvided(), "mesheryctl design import"},
		{"ErrUndeployDesign", ErrUndeployDesign(nil), "mesheryctl design undeploy"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.err == nil {
				t.Fatalf("%s returned nil, expected a wrapped error", tc.name)
			}

			remedy := meshkiterrors.GetRemedy(tc.err)
			if !strings.Contains(remedy, tc.want) {
				t.Errorf("suggested remediation %q does not contain interpolated usage text %q", remedy, tc.want)
			}
			if strings.Contains(remedy, "%s") || strings.Contains(remedy, "%v") {
				t.Errorf("suggested remediation %q still contains a literal format verb", remedy)
			}
		})
	}
}

func TestErrUndeployDesignDetail(t *testing.T) {
	const defaultDetail = "Unable to undeploy design due to empty path"

	t.Run("nil error uses default empty path detail", func(t *testing.T) {
		err := ErrUndeployDesign(nil)
		if got := meshkiterrors.GetLDescription(err); got != defaultDetail {
			t.Errorf("expected default detail %q, got %q", defaultDetail, got)
		}
	})

	t.Run("empty error string uses default empty path detail", func(t *testing.T) {
		err := ErrUndeployDesign(errors.New(""))
		if got := meshkiterrors.GetLDescription(err); got != defaultDetail {
			t.Errorf("expected default detail %q for empty error, got %q", defaultDetail, got)
		}
	})

	t.Run("non-nil error threads custom error message as detail", func(t *testing.T) {
		customMsg := "Usage: mesheryctl design undeploy -f [file | URL]"
		err := ErrUndeployDesign(errors.New(customMsg))
		if got := meshkiterrors.GetLDescription(err); got != customMsg {
			t.Errorf("expected custom detail %q, got %q", customMsg, got)
		}
	})
}

// MeshKit joins the parts of a cause or remediation with "." and no space, so
// no part may run into the one before it ("corrupted.The YAML").
func TestDesignErrorPartsAreSpaced(t *testing.T) {
	cause := errors.New("boom")
	runTogether := regexp.MustCompile(`\.[^ ]`)
	for name, err := range map[string]error{
		"ErrParseDesignFile":          ErrParseDesignFile(cause),
		"ErrDeleteDesign":             ErrDeleteDesign(cause, "my-design"),
		"ErrDesignInvalidApiResponse": ErrDesignInvalidApiResponse("empty response"),
		"ErrEvaluateDesignResponse":   ErrEvaluateDesignResponse(cause),
	} {
		for _, text := range []string{meshkiterrors.GetCause(err), meshkiterrors.GetRemedy(err)} {
			if runTogether.MatchString(text) {
				t.Errorf("%s: parts run together in %q", name, text)
			}
		}
	}
}
