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

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
)

func TestPrepender(t *testing.T) {

	t.Run("Root mesheryctl index", func(t *testing.T) {
		expected := `---
title: mesheryctl
display_title: false
command: mesheryctl
subcommand: nil
categories: [mesheryctl-ref]
aliases:
- /reference/references/mesheryctl/
---

`
		filename := "docs/content/en/reference/mesheryctl/_index.md"
		assert.Equal(t, expected, prepender(filename))
	})

	t.Run("First-level command (_index.md)", func(t *testing.T) {
		expected := `---
title: mesheryctl-adapter
display_title: false
command: adapter
subcommand: nil
categories: [mesheryctl-adapter]
aliases:
- /reference/references/mesheryctl/adapter/
---

`
		filename := "docs/content/en/reference/mesheryctl/adapter/_index.md"
		assert.Equal(t, expected, prepender(filename))
	})

	t.Run("Leaf command (single subcommand)", func(t *testing.T) {
		expected := `---
title: mesheryctl-adapter-deploy
display_title: false
command: adapter
subcommand: deploy
categories: [mesheryctl-adapter]
aliases:
- /reference/references/mesheryctl/adapter/deploy/
---

`
		filename := "docs/content/en/reference/mesheryctl/adapter/deploy.md"
		assert.Equal(t, expected, prepender(filename))
	})

	t.Run("Nested command (two levels deep)", func(t *testing.T) {
		expected := `---
title: mesheryctl-exp-relationship-generate
display_title: false
command: exp
subcommand: relationship
categories: [mesheryctl-exp]
aliases:
- /reference/references/mesheryctl/exp/relationship/generate/
---

`
		filename := "docs/content/en/reference/mesheryctl/exp/relationship/generate.md"
		assert.Equal(t, expected, prepender(filename))
	})

	t.Run("Single command (completion.md)", func(t *testing.T) {
		expected := `---
title: mesheryctl-completion
display_title: false
command: completion
subcommand: nil
categories: [mesheryctl-completion]
aliases:
- /reference/references/mesheryctl/completion/
---

`
		filename := "docs/content/en/reference/mesheryctl/completion.md"
		assert.Equal(t, expected, prepender(filename))
	})

	t.Run("Single command (version.md)", func(t *testing.T) {
		expected := `---
title: mesheryctl-version
display_title: false
command: version
subcommand: nil
categories: [mesheryctl-version]
aliases:
- /reference/references/mesheryctl/version/
---

`
		filename := "docs/content/en/reference/mesheryctl/version.md"
		assert.Equal(t, expected, prepender(filename))
	})

	t.Run("Subcommand (system/start.md)", func(t *testing.T) {
		expected := `---
title: mesheryctl-system-start
display_title: false
command: system
subcommand: start
categories: [mesheryctl-system]
aliases:
- /reference/references/mesheryctl/system/start/
---

`
		filename := "docs/content/en/reference/mesheryctl/system/start.md"
		assert.Equal(t, expected, prepender(filename))
	})
}

func TestPrependerWithoutMesheryctlPath(t *testing.T) {
	expected := `---
title: foo
display_title: false
command: foo
subcommand: nil
categories: [mesheryctl-ref]
---

`
	assert.Equal(t, expected, prepender("foo.md"))
}

func TestDoc(t *testing.T) {
	cmd := &cobra.Command{
		Use: "test",
	}

	t.Run("Test linkHandler function (directory structure)", func(t *testing.T) {
		assert.Equal(t,
			"/reference/mesheryctl",
			linkHandler("docs/content/en/reference/mesheryctl/_index.md"),
		)

		assert.Equal(t,
			"/reference/mesheryctl/adapter",
			linkHandler("docs/content/en/reference/mesheryctl/adapter/_index.md"),
		)

		assert.Equal(t,
			"/reference/mesheryctl/adapter/deploy",
			linkHandler("docs/content/en/reference/mesheryctl/adapter/deploy.md"),
		)

		assert.Equal(t,
			"/reference/mesheryctl/exp/relationship/generate",
			linkHandler("docs/content/en/reference/mesheryctl/exp/relationship/generate.md"),
		)
	})

	t.Run("Test GenMarkdownTreeCustom function skips root _index.md", func(t *testing.T) {
		cmd.AddCommand(&cobra.Command{
			Use: "sub",
		})
		markDownPath := t.TempDir()
		rootIndex := filepath.Join(markDownPath, "_index.md")
		err := os.WriteFile(rootIndex, []byte("hand-authored"), 0644)
		assert.NoError(t, err)

		err = GenMarkdownTreeCustom(cmd, markDownPath, prepender, linkHandler)
		assert.NoError(t, err)

		content, err := os.ReadFile(rootIndex)
		assert.NoError(t, err)
		assert.Equal(t, "hand-authored", string(content))
	})

	t.Run("Test HasSeeAlso function", func(t *testing.T) {

		assert.False(t, hasSeeAlso(cmd))

		parentCmd := &cobra.Command{Use: "parent"}
		childCmd := &cobra.Command{Use: "child"}
		parentCmd.AddCommand(childCmd)
		assert.True(t, hasSeeAlso(childCmd))
	})

	t.Run("Test GenMarkdownCustom with initial setup", func(t *testing.T) {
		cmd.Annotations = map[string]string{
			"link":    "test_link",
			"caption": "test_caption",
		}
		cmd.Example = "test_example"
		cmd.Long = "test_long"
		manuallyAddedContent, _ := getManuallyAddedContentMap("test.md")
		buf := &bytes.Buffer{}
		err := GenMarkdownCustom(cmd, buf, manuallyAddedContent)
		assert.NoError(t, err)
		output := buf.String()
		assert.Contains(t, output, "test_link")
		assert.Contains(t, output, "test_caption")
		assert.Contains(t, output, "test_example")
	})

	t.Run("Test GenMarkdownCustom with parent command and manually added content", func(t *testing.T) {

		parentCmd := &cobra.Command{Use: "parent"}
		parentCmd.AddCommand(cmd)
		cmd.Long = "Find test_long"
		cmd.Run = func(cmd *cobra.Command, args []string) {}
		cmd.Example = "// test_example"
		file, _ := os.CreateTemp("", "test.md")
		defer func() { _ = os.Remove(file.Name()) }()
		_, err := file.WriteString("{{< example >}}")
		assert.NoError(t, err)
		_ = file.Close()
		manuallyAddedContent, _ := getManuallyAddedContentMap(file.Name())
		buf := &bytes.Buffer{}
		err = GenMarkdownCustom(cmd, buf, manuallyAddedContent)
		assert.NoError(t, err)
		output := buf.String()
		assert.Contains(t, output, "test_link")
		assert.Contains(t, output, "codeblock-pre")
		assert.Contains(t, output, "test_caption")
		assert.Contains(t, output, "test_example")
		assert.Contains(t, output, "See Also")
		assert.Contains(t, output, "#documenting")
	})
	t.Run("Test getManuallyAddedContentMap function", func(t *testing.T) {
		_, err := getManuallyAddedContentMap("test.md")
		assert.NoError(t, err)

		file, err := os.CreateTemp("", "test.md")
		assert.NoError(t, err)
		defer func() { _ = os.Remove(file.Name()) }()

		_, err = file.WriteString("{{< example >}}")
		assert.NoError(t, err)
		_ = file.Close()

		contentMap, err := getManuallyAddedContentMap(file.Name())
		assert.NoError(t, err)
		assert.Contains(t, contentMap, 0)
		assert.Equal(t, "example", contentMap[0])
	})

	t.Run("Test printOptions function", func(t *testing.T) {
		cmdWithFlags := &cobra.Command{Use: "testWithFlags"}
		cmdWithFlags.Flags().String("flag1", "default1", "description1")
		cmdWithFlags.Flags().String("flag2", "default2", "description2")

		buf := &bytes.Buffer{}
		err := printOptions(buf, cmdWithFlags)
		assert.NoError(t, err)
		output := buf.String()
		assert.Contains(t, output, "## Options")
		assert.Contains(t, output, "--flag1")
		assert.Contains(t, output, "--flag2")

		parentCmd := &cobra.Command{Use: "parent"}
		parentCmd.PersistentFlags().String("parentFlag", "defaultParent", "parent description")
		parentCmd.AddCommand(cmdWithFlags)

		buf = &bytes.Buffer{}
		err = printOptions(buf, cmdWithFlags)
		assert.NoError(t, err)
		output = buf.String()
		assert.Contains(t, output, "## Options inherited from parent commands")
		assert.Contains(t, output, "--parentFlag")
	})
}

// TestCodeBlockCopyButton checks that command blocks are copyable and options blocks are not
func TestCodeBlockCopyButton(t *testing.T) {

	newCmd := func(example string) *cobra.Command {
		cmd := &cobra.Command{
			Use:               "test",
			Long:              "test_long",
			Example:           example,
			Run:               func(cmd *cobra.Command, args []string) {},
			DisableAutoGenTag: true,
		}
		cmd.Flags().String("flag1", "default1", "description1")
		return cmd
	}

	render := func(t *testing.T, cmd *cobra.Command) string {
		t.Helper()
		buf := &bytes.Buffer{}
		assert.NoError(t, GenMarkdownCustom(cmd, buf, nil))
		return buf.String()
	}

	t.Run("Command blocks are copyable", func(t *testing.T) {
		output := render(t, newCmd("mesheryctl test --flag1 value"))

		assert.Equal(t, 3, strings.Count(output, "codeblock-pre"))
		assert.Equal(t, 2, strings.Count(output, "<div class='clipboardjs'>"))
	})

	t.Run("Options blocks are not copyable", func(t *testing.T) {
		output := render(t, newCmd("mesheryctl test"))

		index := strings.Index(output, "## Options")
		assert.NotEqual(t, -1, index, "the command under test must emit an Options section")

		assert.NotContains(t, output[index:], "clipboardjs")
		assert.Contains(t, output[index:], "--flag1")
	})

	t.Run("Placeholders survive as text", func(t *testing.T) {
		output := render(t, newCmd("mesheryctl test --file <path-to-file>"))

		assert.Contains(t, output, "--file &lt;path-to-file&gt;")
		assert.NotContains(t, output, "<path-to-file>")
	})

	t.Run("Ampersands are escaped before the angle brackets", func(t *testing.T) {
		output := render(t, newCmd("mesheryctl test a && b"))

		assert.Contains(t, output, "a &amp;&amp; b")
		assert.NotContains(t, output, "&amp;lt;")
	})

	t.Run("A whitespace only example writes no block", func(t *testing.T) {
		output := render(t, newCmd("mesheryctl test\n\t\t"))

		assert.Equal(t, 3, strings.Count(output, "codeblock-pre"))
		assert.Equal(t, 2, strings.Count(output, "<div class='clipboardjs'>"))
		assert.NotContains(t, output, "<div class='clipboardjs'>\n\n\n")
	})
}

func TestSynopsisFromLong(t *testing.T) {
	tests := []struct {
		name string
		long string
		want string
	}{
		{
			name: "Find at the start of ordinary text is kept",
			long: "Find and list all models registered in Meshery.",
			want: "Find and list all models registered in Meshery.",
		},
		{
			name: "Finding mid-sentence is not cut",
			long: "Finding the right model is easy.\nUse the flags below.",
			want: "Finding the right model is easy.\nUse the flags below.",
		},
		{
			name: "Footer with colon is removed",
			long: "Delete a model.\n\nFind more information at: https://docs.meshery.io",
			want: "Delete a model.\n\n",
		},
		{
			name: "Footer without colon is removed",
			long: "Delete a model.\n\nFind more information at https://docs.meshery.io",
			want: "Delete a model.\n\n",
		},
		{
			name: "Ordinary Find text survives while only the footer is removed",
			long: "Find and list all models.\n\nFind more information at https://docs.meshery.io",
			want: "Find and list all models.\n\n",
		},
		{
			name: "Full text is kept when there is no footer",
			long: "Some description with no footer.",
			want: "Some description with no footer.",
		},
		{
			name: "Empty string",
			long: "",
			want: "",
		},
		{
			name: "Footer phrase mid-sentence is kept",
			long: "Use the docs. Find more information at the link below, then run it.",
			want: "Use the docs. Find more information at the link below, then run it.",
		},
		{
			name: "Indented footer is removed",
			long: "Stop all containers.\n\tFind more information at: https://docs.meshery.io",
			want: "Stop all containers.\n\t",
		},
		{
			name: "Mid-sentence phrase kept while the real footer is removed",
			long: "Run it. Find more information at the docs first.\n\nFind more information at https://docs.meshery.io",
			want: "Run it. Find more information at the docs first.\n\n",
		},
		{
			name: "Description that is only the footer becomes empty",
			long: "Find more information at https://docs.meshery.io",
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, synopsisFromLong(tt.long))
		})
	}
}

// TestGenMarkdownCustomSynopsis checks the rendered Synopsis section end to end,
// which the older "Find test_long" test never asserted on.
func TestGenMarkdownCustomSynopsis(t *testing.T) {
	render := func(t *testing.T, long string) string {
		t.Helper()
		cmd := &cobra.Command{
			Use:               "test",
			Short:             "short",
			Long:              long,
			DisableAutoGenTag: true,
		}
		buf := &bytes.Buffer{}
		assert.NoError(t, GenMarkdownCustom(cmd, buf, nil))
		return buf.String()
	}

	t.Run("Ordinary Find text stays in the Synopsis", func(t *testing.T) {
		output := render(t, "Find and list all models.")
		assert.Contains(t, output, "## Synopsis\n\nFind and list all models.")
	})

	t.Run("Only the footer is removed", func(t *testing.T) {
		for _, footer := range []string{
			"Find more information at: https://docs.meshery.io",
			"Find more information at https://docs.meshery.io",
		} {
			output := render(t, "Find and list all models.\n\n"+footer)
			assert.Contains(t, output, "Find and list all models.")
			assert.NotContains(t, output, "Find more information at")
			assert.NotContains(t, output, "https://docs.meshery.io")
		}
	})

	t.Run("Full text is kept when there is no footer", func(t *testing.T) {
		output := render(t, "No footer here.")
		assert.Contains(t, output, "## Synopsis\n\nNo footer here.")
	})
}
