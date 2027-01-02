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

package root

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// exampleFlagPattern matches a flag token such as --token, --page=2, -s or
// -Xauth.json that starts a whitespace-separated word in an example line.
// For a shorthand with an attached value (-Xauth.json) only the flag letter
// (-X) is captured, so the value is not mistaken for part of the flag.
// A closing paren is excluded from attached values so shell substitutions
// like $(brew --prefix) in examples are not mistaken for flags.
var exampleFlagPattern = regexp.MustCompile(`(?:^|\s)(--[a-zA-Z][a-zA-Z0-9-]*|-[a-zA-Z])(?:=[^\s)]*|[^\s=)][^\s)]*)?(?:\s|$)`)

// TestExamplesUseKnownFlags makes sure every flag used in a command's Example
// text is a flag that the example's target command actually accepts. The
// examples are rendered into `--help` and into the reference docs, so a stale
// flag there sends users straight into an "unknown flag" error.
func TestExamplesUseKnownFlags(t *testing.T) {
	walkCommands(RootCmd, func(cmd *cobra.Command) {
		for _, line := range strings.Split(cmd.Example, "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "mesheryctl ") {
				continue
			}

			words := strings.Fields(strings.TrimPrefix(line, "mesheryctl "))
			target, _, err := RootCmd.Find(words)
			if err != nil {
				t.Errorf("example for %q does not resolve to a valid command: %v\n    %s",
					cmd.CommandPath(), err, line)
				continue
			}

			for _, match := range exampleFlagPattern.FindAllStringSubmatch(line, -1) {
				flag := match[1]
				if !commandAcceptsFlag(target, flag) {
					t.Errorf("example for %q uses %s, which %q does not accept:\n    %s",
						cmd.CommandPath(), flag, target.CommandPath(), line)
				}
			}
		}
	})
}

// walkCommands calls fn for cmd and every command below it.
func walkCommands(cmd *cobra.Command, fn func(*cobra.Command)) {
	fn(cmd)
	for _, child := range cmd.Commands() {
		walkCommands(child, fn)
	}
}

// commandAcceptsFlag reports whether cmd accepts flag, counting its own flags,
// flags inherited from parent commands, and cobra's built-in --help/-h.
func commandAcceptsFlag(cmd *cobra.Command, flag string) bool {
	if flag == "--help" || flag == "-h" {
		return true
	}

	if strings.HasPrefix(flag, "--") {
		return cmd.Flag(strings.TrimPrefix(flag, "--")) != nil
	}

	shorthand := strings.TrimPrefix(flag, "-")
	return cmd.Flags().ShorthandLookup(shorthand) != nil ||
		cmd.InheritedFlags().ShorthandLookup(shorthand) != nil ||
		cmd.PersistentFlags().ShorthandLookup(shorthand) != nil
}

// TestExampleResolutionWithLeadingFlags pins the behavior of resolving an
// example command when root-level flags (e.g. --verbose) precede the
// subcommand, so TestExamplesUseKnownFlags checks flags against the right
// target command in that case too.
func TestExampleResolutionWithLeadingFlags(t *testing.T) {
	line := "mesheryctl --verbose system config gke --token auth.json"
	words := strings.Fields(strings.TrimPrefix(line, "mesheryctl "))
	target, _, err := RootCmd.Find(words)
	if err != nil {
		t.Fatalf("expected command to resolve: %v", err)
	}
	if target.Name() != "gke" {
		t.Fatalf("expected target command 'gke', got %q", target.Name())
	}
	for _, match := range exampleFlagPattern.FindAllStringSubmatch(line, -1) {
		flag := match[1]
		if !commandAcceptsFlag(target, flag) {
			t.Errorf("expected target %q to accept flag %q", target.CommandPath(), flag)
		}
	}
}

// TestExamplesGiveValuesToValueFlags catches examples that pass a flag which
// needs a value (a string, int, duration, ... flag) without one, e.g.
// `--spreadsheet-cred --model "[model-name]"`. pflag would read the next word,
// here `--model`, as the flag's value, so a user copying the example gets a
// different command from the one it describes. Both long (--name) and
// shorthand (-n) flags are checked, including inherited ones.
func TestExamplesGiveValuesToValueFlags(t *testing.T) {
	for _, problem := range examplesWithBareValueFlags(RootCmd) {
		t.Error(problem)
	}
}

// TestExamplesWithBareValueFlagsDetectsLongAndShorthand runs the check on a
// small command tree so the detection itself is covered for long flags,
// shorthand flags, and flags inherited from a parent command.
func TestExamplesWithBareValueFlagsDetectsLongAndShorthand(t *testing.T) {
	root := &cobra.Command{Use: "mesheryctl"}
	root.PersistentFlags().StringP("token", "t", "", "inherited value flag")
	child := &cobra.Command{
		Use: "child",
		Run: func(*cobra.Command, []string) {},
		Example: `
mesheryctl child --name --verbose
mesheryctl child -n -v
mesheryctl child -t
mesheryctl child --name foo -n bar -t auth.json --verbose -v
mesheryctl child --name=foo
`,
	}
	child.Flags().StringP("name", "n", "", "value flag")
	child.Flags().BoolP("verbose", "v", false, "boolean flag")
	root.AddCommand(child)

	got := examplesWithBareValueFlags(root)
	want := []string{"passes --name without a value", "passes -n without a value", "passes -t without a value"}
	if len(got) != len(want) {
		t.Fatalf("expected %d problems, got %d: %q", len(want), len(got), got)
	}
	for i := range want {
		if !strings.Contains(got[i], want[i]) {
			t.Errorf("problem %d = %q, want it to mention %q", i, got[i], want[i])
		}
	}
}

// examplesWithBareValueFlags walks every command under root and returns one
// message per example that passes a value flag with nothing after it, or with
// another flag directly after it.
func examplesWithBareValueFlags(root *cobra.Command) []string {
	var problems []string
	walkCommands(root, func(cmd *cobra.Command) {
		for _, line := range strings.Split(cmd.Example, "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "mesheryctl ") {
				continue
			}

			words := strings.Fields(strings.TrimPrefix(line, "mesheryctl "))
			target, _, err := root.Find(words)
			if err != nil {
				continue // reported by TestExamplesUseKnownFlags
			}

			for i, word := range words {
				flag := lookupExampleFlag(target, word)
				if flag == nil || flag.Value.Type() == "bool" || flag.NoOptDefVal != "" {
					continue
				}
				if i+1 >= len(words) || strings.HasPrefix(words[i+1], "-") {
					problems = append(problems, fmt.Sprintf("example for %q passes %s without a value:\n    %s",
						cmd.CommandPath(), word, line))
				}
			}
		}
	})
	return problems
}

// lookupExampleFlag resolves a bare `--name` or single-letter `-n` word in an
// example to the flag it sets, using the same lookup as commandAcceptsFlag.
// Words carrying an inline value (`--name=x`) and anything else return nil.
func lookupExampleFlag(cmd *cobra.Command, word string) *pflag.Flag {
	if strings.Contains(word, "=") {
		return nil
	}
	if strings.HasPrefix(word, "--") {
		return cmd.Flag(strings.TrimPrefix(word, "--"))
	}
	shorthand := strings.TrimPrefix(word, "-")
	if !strings.HasPrefix(word, "-") || len(shorthand) != 1 {
		return nil
	}
	for _, set := range []*pflag.FlagSet{cmd.Flags(), cmd.InheritedFlags(), cmd.PersistentFlags()} {
		if flag := set.ShorthandLookup(shorthand); flag != nil {
			return flag
		}
	}
	return nil
}
