package v1alpha1

import "testing"

func TestCanaryStepStringSetCanaryScaleWeight(t *testing.T) {
	weight := int32(25)
	step := CanaryStep{SetCanaryScale: &SetCanaryScale{Weight: &weight}}

	if got, want := CanaryStepString(step), "setCanaryScale{weight: 25}"; got != want {
		t.Errorf("CanaryStepString() = %q, want %q", got, want)
	}
}
