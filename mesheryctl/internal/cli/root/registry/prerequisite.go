// # Copyright Meshery Authors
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

package registry

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// verifyRepoRoot checks that the current working directory is the root of a
// meshery/meshery repository fork.
func verifyRepoRoot() error {
	cwd, err := os.Getwd()
	if err != nil {
		return ErrPrerequisiteFailed(err, "Ensure current working directory is accessible and retry")
	}
	return verifyRepoRootDir(cwd)
}

// verifyRepoRootDir validates that dir is the root of a meshery/meshery repository fork.
func verifyRepoRootDir(dir string) error {
	cleanDir, err := filepath.EvalSymlinks(filepath.Clean(dir))
	if err != nil {
		cleanDir = filepath.Clean(dir)
	}

	gitRoot, err := findMesheryGitRoot(cleanDir)
	if err != nil {
		return ErrPrerequisiteFailed(
			err,
			"Execute this command from the root of a meshery/meshery repository fork",
		)
	}

	cleanGitRoot, err := filepath.EvalSymlinks(filepath.Clean(gitRoot))
	if err != nil {
		cleanGitRoot = filepath.Clean(gitRoot)
	}

	if !strings.EqualFold(cleanDir, cleanGitRoot) {
		relPath, relErr := filepath.Rel(cleanGitRoot, cleanDir)
		if relErr != nil {
			relPath = cleanDir
		}
		return ErrPrerequisiteFailed(
			fmt.Errorf("command executed from subdirectory '%s'", relPath),
			fmt.Sprintf("Navigate to the repository root directory at '%s' before executing this command", cleanGitRoot),
		)
	}

	if !isMesheryRepo(cleanGitRoot) {
		return ErrPrerequisiteFailed(
			fmt.Errorf("current git repository at '%s' is not a meshery/meshery repository", cleanGitRoot),
			"Ensure this command is executed from a clone or fork of github.com/meshery/meshery",
		)
	}

	return nil
}

// findMesheryGitRoot locates the root of the enclosing git repository. If the nearest
// git root is a nested repo (e.g. submodule), it continues upwards to find an enclosing
// repository that contains Meshery markers.
func findMesheryGitRoot(startDir string) (string, error) {
	curr := filepath.Clean(startDir)
	var firstGitRoot string

	for {
		gitPath := filepath.Join(curr, ".git")
		if isValidGitEntry(gitPath) {
			if firstGitRoot == "" {
				firstGitRoot = curr
			}
			if isMesheryRepo(curr) {
				return curr, nil
			}
		}

		parent := filepath.Dir(curr)
		if parent == curr {
			break
		}
		curr = parent
	}

	if firstGitRoot != "" {
		return firstGitRoot, nil
	}
	return "", fmt.Errorf("not inside a git repository: %s", startDir)
}

// isValidGitEntry verifies that gitPath is either a valid .git directory
// or a .git worktree file pointing to an existing directory.
func isValidGitEntry(gitPath string) bool {
	info, err := os.Stat(gitPath)
	if err != nil {
		return false
	}
	if info.IsDir() {
		return true
	}
	_, err = resolveGitFileTarget(gitPath)
	return err == nil
}

// resolveGitFileTarget reads a .git file (worktree/submodule) and verifies that the
// target gitdir exists and is a directory.
func resolveGitFileTarget(gitFilePath string) (string, error) {
	data, err := os.ReadFile(gitFilePath)
	if err != nil {
		return "", err
	}
	content := strings.TrimSpace(string(data))
	if !strings.HasPrefix(content, "gitdir:") {
		return "", fmt.Errorf("invalid gitfile format in %s", gitFilePath)
	}
	target := strings.TrimSpace(strings.TrimPrefix(content, "gitdir:"))
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(gitFilePath), target)
	}
	target = filepath.Clean(target)
	info, err := os.Stat(target)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("gitfile target does not exist or is not a directory: %s", target)
	}
	return target, nil
}

// isMesheryRepo checks if the given directory contains characteristic markers
// of a meshery/meshery repository fork, including exact module line and remote URL.
func isMesheryRepo(dir string) bool {
	if !isDirectory(filepath.Join(dir, "mesheryctl")) || !isDirectory(filepath.Join(dir, "server")) {
		return false
	}

	goModPath := filepath.Join(dir, "go.mod")
	content, err := os.ReadFile(goModPath)
	if err != nil {
		return false
	}

	// Compare parsed module directive exactly (supporting unquoted and quoted module paths)
	hasExactModule := false
	for _, rawLine := range strings.Split(string(content), "\n") {
		line, _, _ := strings.Cut(rawLine, "//")
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "module" {
			modPath := fields[1]
			if unquoted, unquoteErr := strconv.Unquote(modPath); unquoteErr == nil {
				modPath = unquoted
			}
			if modPath == "github.com/meshery/meshery" {
				hasExactModule = true
				break
			}
		}
	}
	if !hasExactModule {
		return false
	}

	// Validate git remote points to a meshery/meshery fork/clone
	return hasMesheryRemote(dir)
}

// hasMesheryRemote checks if any configured git remote (e.g. origin, upstream)
// references a meshery/meshery repository or fork.
func hasMesheryRemote(repoRoot string) bool {
	configPaths := getGitConfigFiles(repoRoot)
	for _, cfgPath := range configPaths {
		content, err := os.ReadFile(cfgPath)
		if err != nil {
			continue
		}
		if containsMesheryRemoteURL(string(content)) {
			return true
		}
	}
	return false
}

// getGitConfigFiles discovers candidate git config files for a repo or worktree.
func getGitConfigFiles(repoRoot string) []string {
	var paths []string
	gitEntry := filepath.Join(repoRoot, ".git")
	info, err := os.Stat(gitEntry)
	if err != nil {
		return paths
	}

	var gitDir string
	if info.IsDir() {
		gitDir = gitEntry
	} else {
		target, err := resolveGitFileTarget(gitEntry)
		if err == nil {
			gitDir = target
		}
	}

	if gitDir != "" {
		paths = append(paths, filepath.Join(gitDir, "config"))
		commondirFile := filepath.Join(gitDir, "commondir")
		if cdata, err := os.ReadFile(commondirFile); err == nil {
			cdir := strings.TrimSpace(string(cdata))
			if !filepath.IsAbs(cdir) {
				cdir = filepath.Join(gitDir, cdir)
			}
			paths = append(paths, filepath.Join(cdir, "config"))
		}
	}
	return paths
}

// isMesheryRemoteURL checks if a raw Git remote URL identifies a meshery repository clone or fork,
// comparing the complete repository identity and rejecting names like meshery-other.
func isMesheryRemoteURL(rawURL string) bool {
	u := strings.TrimSpace(rawURL)
	u = strings.Trim(u, "\"")
	u = strings.TrimSuffix(u, "/")
	u = strings.TrimSuffix(u, ".git")
	idx := strings.LastIndexAny(u, "/:")
	if idx == -1 {
		return false
	}
	repoName := u[idx+1:]
	return strings.EqualFold(repoName, "meshery")
}

// cleanGitConfigValue decodes Git configuration values, supporting full or partial
// quoting, escape sequences, and stripping unquoted inline comments (# and ;).
func cleanGitConfigValue(val string) string {
	var sb strings.Builder
	inQuotes := false
	escaped := false

	trimmed := strings.TrimSpace(val)
	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		if escaped {
			switch ch {
			case 't':
				sb.WriteByte('\t')
			case 'n':
				sb.WriteByte('\n')
			case '\\':
				sb.WriteByte('\\')
			case '"':
				sb.WriteByte('"')
			default:
				sb.WriteByte(ch)
			}
			escaped = false
			continue
		}

		if ch == '\\' {
			escaped = true
			continue
		}

		if ch == '"' {
			inQuotes = !inQuotes
			continue
		}

		if !inQuotes && (ch == '#' || ch == ';') {
			break
		}

		sb.WriteByte(ch)
	}

	return strings.TrimSpace(sb.String())
}

// stripGitConfigInlineComment strips unquoted inline comments (# or ;) from a Git config line.
func stripGitConfigInlineComment(line string) string {
	inQuotes := false
	escaped := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		if ch == '"' {
			inQuotes = !inQuotes
			continue
		}
		if !inQuotes && (ch == '#' || ch == ';') {
			return line[:i]
		}
	}
	return line
}

// isContinuationLine reports whether a line ends with an unescaped trailing backslash.
func isContinuationLine(s string) bool {
	trimmed := strings.TrimRight(s, " \t\r\n")
	backslashes := 0
	for i := len(trimmed) - 1; i >= 0 && trimmed[i] == '\\'; i-- {
		backslashes++
	}
	return backslashes%2 == 1
}

// joinGitConfigLines splits Git config text into logical lines by joining lines
// that end with an unescaped trailing backslash continuation character ('\').
// Comments (# or ;) do not support line continuation per Git specification.
func joinGitConfigLines(configText string) []string {
	rawLines := strings.Split(configText, "\n")
	var lines []string
	var current strings.Builder
	for _, raw := range rawLines {
		trimmedRight := strings.TrimRight(raw, "\r")
		content := stripGitConfigInlineComment(trimmedRight)
		trimmedLeft := strings.TrimSpace(content)

		// Full comment lines never continue onto subsequent lines in Git config
		if current.Len() == 0 && (strings.HasPrefix(trimmedLeft, "#") || strings.HasPrefix(trimmedLeft, ";")) {
			lines = append(lines, trimmedRight)
			continue
		}

		if isContinuationLine(content) {
			trimmed := strings.TrimRight(content, " \t")
			current.WriteString(trimmed[:len(trimmed)-1])
		} else {
			current.WriteString(content)
			lines = append(lines, current.String())
			current.Reset()
		}
	}
	if current.Len() > 0 {
		lines = append(lines, current.String())
	}
	return lines
}

// findSectionHeaderEnd returns the index of the closing ']' for a Git config
// section header starting with '[', ignoring ']' inside quoted subsection names.
func findSectionHeaderEnd(s string) int {
	inQuotes := false
	escaped := false
	for i := 1; i < len(s); i++ {
		ch := s[i]
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' && inQuotes {
			escaped = true
			continue
		}
		if ch == '"' {
			inQuotes = !inQuotes
			continue
		}
		if !inQuotes && ch == ']' {
			return i
		}
	}
	return -1
}

// containsMesheryRemoteURL checks if git config text defines a remote URL for meshery.
// Section and key names are recognized case-insensitively per Git configuration spec,
// while preserving subsection names and URL values.
func containsMesheryRemoteURL(configText string) bool {
	lines := joinGitConfigLines(configText)
	inRemoteSection := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") {
			if closeIdx := findSectionHeaderEnd(trimmed); closeIdx != -1 {
				sectionContent := strings.TrimSpace(trimmed[1:closeIdx])
				fields := strings.Fields(sectionContent)
				if (len(fields) >= 2 && strings.EqualFold(fields[0], "remote")) ||
					strings.HasPrefix(strings.ToLower(sectionContent), "remote.") {
					inRemoteSection = true
				} else {
					inRemoteSection = false
				}
				trimmed = strings.TrimSpace(trimmed[closeIdx+1:])
				if trimmed == "" {
					continue
				}
			}
		}
		if inRemoteSection {
			parts := strings.SplitN(trimmed, "=", 2)
			if len(parts) == 2 {
				key := strings.ToLower(strings.TrimSpace(parts[0]))
				if key == "url" {
					urlVal := cleanGitConfigValue(parts[1])
					if isMesheryRemoteURL(urlVal) {
						return true
					}
				}
			}
		}
	}
	return false
}
