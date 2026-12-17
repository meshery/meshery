package utils

import (
	"context"
	"testing"
	"time"
)

func TestWithDefaultK8sTimeout(t *testing.T) {
	ctx, cancel := withDefaultK8sTimeout(nil)
	defer cancel()
	if _, ok := ctx.Deadline(); !ok {
		t.Fatal("expected deadline on nil parent context")
	}

	customDeadline := time.Now().Add(5 * time.Second)
	parent, parentCancel := context.WithDeadline(context.Background(), customDeadline)
	defer parentCancel()

	child, childCancel := withDefaultK8sTimeout(parent)
	defer childCancel()
	got, ok := child.Deadline()
	if !ok || !got.Equal(customDeadline) {
		t.Fatalf("expected existing deadline %v, got %v (ok=%v)", customDeadline, got, ok)
	}
}
