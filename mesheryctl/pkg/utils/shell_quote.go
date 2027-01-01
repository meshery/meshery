package utils

import (
	"regexp"
	"runtime"
	"strings"
)

var (
	shellSafe        = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)
	windowsShellSafe = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./\\-]+$`)
)

// ShellQuote returns s as a single word of a command suggested to the user, quoted only when it holds
// whitespace or characters special to the shell, for the shell of the platform mesheryctl runs on.
func ShellQuote(s string) string {
	return ShellQuoteFor(runtime.GOOS, s)
}

// ShellQuoteFor quotes s for the shells of goos. On Windows it uses double quotes, which group
// a word in cmd.exe, PowerShell and Git Bash alike. A double quote in s is not escaped: Windows
// paths cannot contain one, but other values, such as context names, can. % (cmd.exe) and $ or `
// (PowerShell) are still expanded inside them.
// Elsewhere it uses POSIX single quotes (sh, bash, zsh), inside which nothing is expanded.
func ShellQuoteFor(goos, s string) string {
	if goos == "windows" {
		if s != "" && windowsShellSafe.MatchString(s) {
			return s
		}
		return `"` + s + `"`
	}
	if s != "" && shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
