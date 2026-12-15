package selector

import (
	"io"
	"os"
	"testing"
)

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

// GetDefinition used to print its arguments to stdout before doing any work.
// The validation guards run before the registry is touched, so they exercise
// the same code path without needing a registry-backed database.
func TestGetDefinitionDoesNotWriteToStdout(t *testing.T) {
	output := captureStdout(t, func() {
		_, err := New(nil).GetDefinition("Pod", "v1", "", "v1", false)
		if err == nil {
			t.Fatal("expected GetDefinition to reject an empty model name")
		}
	})

	if output != "" {
		t.Fatalf("GetDefinition wrote to stdout: %q", output)
	}
}

func TestFindCompDefinitionWithVersionDoesNotWriteToStdout(t *testing.T) {
	output := captureStdout(t, func() {
		comp, found := FindCompDefinitionWithVersion(nil, "v1")
		if found {
			t.Fatal("expected no component to be found in an empty entity list")
		}
		if comp == nil {
			t.Fatal("expected an empty component instead of nil")
		}
	})

	if output != "" {
		t.Fatalf("FindCompDefinitionWithVersion wrote to stdout: %q", output)
	}
}
