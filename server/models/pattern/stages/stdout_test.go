package stages

import (
	"io"
	"os"
	"testing"
)

// captureStdout replaces the process-wide os.Stdout, so callers must not run in parallel.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()

	original := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("failed to create a stdout pipe: %v", err)
	}
	os.Stdout = writer
	defer func() {
		os.Stdout = original
	}()

	fn()

	if err := writer.Close(); err != nil {
		t.Fatalf("failed to close the stdout writer: %v", err)
	}
	output, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("failed to read captured stdout: %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("failed to close the stdout reader: %v", err)
	}

	return string(output)
}

func TestFormatDoesNotWriteToStdout(t *testing.T) {
	component := chainComponent("format-test")
	component["configuration"] = map[string]interface{}{"CA Bundle": "bundle"}
	design := decodeDesign(t, component)
	nextCalled := false

	output := captureStdout(t, func() {
		Format()(&Data{Pattern: design}, nil, func(_ *Data, err error) {
			nextCalled = true
			if err != nil {
				t.Errorf("Format passed an unexpected error to the next stage: %v", err)
			}
		})
	})

	if !nextCalled {
		t.Fatal("Format did not call the next stage")
	}
	if got := design.Components[0].Configuration["caBundle"]; got != "bundle" {
		t.Fatalf("Format configuration = %#v, want de-formatted caBundle", design.Components[0].Configuration)
	}
	if output != "" {
		t.Fatalf("Format wrote to stdout: %q", output)
	}
}
