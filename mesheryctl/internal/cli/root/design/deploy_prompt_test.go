// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package design

import (
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMultiplePatternsConfirmationShowsEachDesign verifies that when several
// designs share a name, `design deploy` lists every design's own file so the
// user can tell them apart before picking an index.
func TestMultiplePatternsConfirmationShowsEachDesign(t *testing.T) {
	readPrompt := capturePrompt(t, "1\n")

	first, second := uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4())
	designs := []models.MesheryPattern{
		{ID: &first, Name: "nginx", PatternFile: "name: nginx\nversion: 0.0.1\n"},
		{ID: &second, Name: "nginx", PatternFile: "name: nginx\nversion: 0.0.2\n"},
	}

	index, err := multiplepatternsConfirmation(designs)
	require.NoError(t, err)

	out := readPrompt()

	assert.Equal(t, 1, index)

	// Each entry has to show its own file, in the order the designs were
	// given, so the index the user types picks the file they saw.
	entries := strings.Split(out, "---------------------")
	require.GreaterOrEqual(t, len(entries), 2)
	for i, want := range []struct {
		id      string
		version string
	}{
		{first.String(), "version: 0.0.1"},
		{second.String(), "version: 0.0.2"},
	} {
		assert.Contains(t, entries[i], fmt.Sprintf("Index: %d\n", i))
		assert.Contains(t, entries[i], "ID: "+want.id)
		assert.Contains(t, entries[i], want.version)
	}
	assert.NotContains(t, entries[0], "version: 0.0.2")
	assert.NotContains(t, entries[1], "version: 0.0.1")
}

func capturePrompt(t *testing.T, input string) func() string {
	t.Helper()
	stdinR, stdinW, err := os.Pipe()
	require.NoError(t, err)
	stdoutR, stdoutW, err := os.Pipe()
	require.NoError(t, err)

	origStdin, origStdout := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = stdinR, stdoutW
	t.Cleanup(func() {
		os.Stdin, os.Stdout = origStdin, origStdout
		_ = stdinR.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
	})

	_, err = stdinW.WriteString(input)
	require.NoError(t, err)
	require.NoError(t, stdinW.Close())

	return func() string {
		t.Helper()
		require.NoError(t, stdoutW.Close())
		out, err := io.ReadAll(stdoutR)
		require.NoError(t, err)
		return string(out)
	}
}
