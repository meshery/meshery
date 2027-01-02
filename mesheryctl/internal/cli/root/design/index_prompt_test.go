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
	"bufio"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/assert"
)

// TestReadDesignIndex pins the contract of the design index prompt: it returns
// exactly the index the user typed, asks again on anything invalid, and returns
// an error if the input ends first. It must never fall back to a default entry,
// because that would apply or deploy a design the user did not choose.
func TestReadDesignIndex(t *testing.T) {
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	tests := []struct {
		name    string
		input   string
		count   int
		want    int
		wantErr bool
	}{
		{name: "a valid index is returned", input: "1\n", count: 3, want: 1},
		{name: "the first entry can still be chosen explicitly", input: "0\n", count: 3, want: 0},
		{name: "surrounding whitespace is ignored", input: "  2 \n", count: 3, want: 2},
		{name: "a non-numeric answer is asked again, not treated as index 0", input: "abc\n2\n", count: 3, want: 2},
		{name: "an empty answer is asked again, not treated as index 0", input: "\n1\n", count: 3, want: 1},
		{name: "an index past the end is asked again", input: "3\n1\n", count: 3, want: 1},
		{name: "a negative index is asked again", input: "-1\n2\n", count: 3, want: 2},
		{name: "a last answer without a newline is accepted", input: "1", count: 3, want: 1},
		{name: "closed input returns an error instead of index 0", input: "", count: 3, wantErr: true},
		{name: "input that ends after an invalid answer returns an error", input: "abc\n", count: 3, wantErr: true},
		{name: "input that ends after only an invalid answer without a newline returns an error", input: "abc", count: 3, wantErr: true},
		{name: "a whitespace-only final answer without a newline returns an error", input: "   ", count: 3, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readDesignIndex(bufio.NewReader(strings.NewReader(tt.input)), "", tt.count)
			if tt.wantErr {
				assert.Error(t, err)
				assert.Equal(t, -1, got, "no design may be selected when the prompt fails")
				return
			}
			assert.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestReadDesignIndexReportsTheReadError(t *testing.T) {
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	_, err := readDesignIndex(bufio.NewReader(strings.NewReader("")), "", 2)
	assert.ErrorIs(t, err, io.EOF)
}

// An invalid answer must tell the user what would be accepted, so the re-prompt
// is self-correcting.
func TestReadDesignIndexTellsTheValidRange(t *testing.T) {
	logs := utils.SetupMeshkitLoggerTesting(t, false)

	got, err := readDesignIndex(bufio.NewReader(strings.NewReader("abc\n1\n")), "", 3)

	assert.NoError(t, err)
	assert.Equal(t, 1, got)
	assert.Contains(t, logs.String(), "Invalid index: enter a number from 0 to 2")
}

// A final answer that is only whitespace and has no newline is still an invalid
// answer, so it is reported before the read error ends the prompt; it must not
// select a design.
func TestReadDesignIndexReportsAWhitespaceOnlyFinalAnswer(t *testing.T) {
	logs := utils.SetupMeshkitLoggerTesting(t, false)

	got, err := readDesignIndex(bufio.NewReader(strings.NewReader("   ")), "", 3)

	assert.ErrorIs(t, err, io.EOF)
	assert.Equal(t, -1, got)
	assert.Contains(t, logs.String(), "Invalid index")
}

// A read that fails with something other than a clean end of input hands back the
// bytes read so far. Those bytes are a partial answer, so even when they happen to
// be a valid index they must not select a design.
func TestReadDesignIndexRejectsAPartialAnswerOnAReadFailure(t *testing.T) {
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	readFailure := errors.New("connection reset")
	reader := io.MultiReader(strings.NewReader("1"), iotest.ErrReader(readFailure))

	got, err := readDesignIndex(bufio.NewReader(reader), "", 3)

	assert.ErrorIs(t, err, readFailure)
	assert.Equal(t, -1, got, "a partial answer from a failed read must not select a design")
}
