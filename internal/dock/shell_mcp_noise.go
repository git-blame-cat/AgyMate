package dock

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

var (
	// Matches ANSI CSI sequences, OSC sequences, charset selections, and 2-byte ESC controls.
	reANSIEscape = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[()#][0-9A-Za-z]|\x1b[@-Z\\-_]`)
	// Matches file path + line number references such as foo.go:42 or src/app.ts:12:5.
	reFileLineRef = regexp.MustCompile(`(?i)[a-z0-9_./\\-]+\.[a-z0-9]{1,6}:\d+`)
)

// NoiseFoldEnabled reports whether terminal output noise compression is active.
// Enabled by default; set GEMINI_SHELL_MCP_NOISE_FOLD=0|false|off|no to disable.
func NoiseFoldEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GEMINI_SHELL_MCP_NOISE_FOLD"))) {
	case "0", "false", "off", "no":
		return false
	default:
		return true
	}
}

// isCriticalShellLine identifies diagnostic/error lines that must never be folded or dropped.
func isCriticalShellLine(line string) bool {
	if line == "" {
		return false
	}
	if strings.Contains(line, "FAIL") || strings.Contains(line, "ERROR") {
		return true
	}
	low := strings.ToLower(line)
	if strings.Contains(low, "panic:") ||
		strings.Contains(low, "fatal:") ||
		strings.Contains(low, "exit status") {
		return true
	}
	return reFileLineRef.MatchString(line)
}

// collapseCarriageReturns simulates terminal line overwrites for bare '\r' progress bars,
// keeping the final non-empty overwrite on each line.
func collapseCarriageReturns(line string) string {
	if !strings.ContainsRune(line, '\r') {
		return line
	}
	parts := strings.Split(line, "\r")
	for i := len(parts) - 1; i >= 0; i-- {
		if parts[i] != "" {
			return parts[i]
		}
	}
	return ""
}

// CompactShellOutput strips ANSI escape codes, collapses carriage-return progress bars,
// folds consecutive duplicate lines (>= 3 occurrences), and compresses excessive blank
// lines (> 2 consecutive empty lines -> 1), while always preserving critical error lines.
func CompactShellOutput(raw string) (cleaned string, savedBytes int) {
	if raw == "" || !NoiseFoldEnabled() {
		return raw, 0
	}

	// 1. Strip ANSI escape sequences.
	s := reANSIEscape.ReplaceAllString(raw, "")

	// 2. Normalize CRLF line endings while preserving bare '\r' for progress bar folding.
	s = strings.ReplaceAll(s, "\r\n", "\n")

	hasTrailingNewline := strings.HasSuffix(s, "\n")
	body := s
	if hasTrailingNewline {
		body = strings.TrimSuffix(s, "\n")
	}

	rawLines := strings.Split(body, "\n")
	collapsedLines := make([]string, len(rawLines))
	for i, line := range rawLines {
		collapsedLines[i] = collapseCarriageReturns(line)
	}

	// 3. Fold consecutive duplicate lines (>= 3) and redundant blank lines (> 2 -> 1),
	//    never folding critical error lines.
	out := make([]string, 0, len(collapsedLines))
	i := 0
	for i < len(collapsedLines) {
		line := collapsedLines[i]

		// Handle blank line runs.
		if strings.TrimSpace(line) == "" {
			j := i + 1
			for j < len(collapsedLines) && strings.TrimSpace(collapsedLines[j]) == "" {
				j++
			}
			runLen := j - i
			if runLen > 2 {
				out = append(out, "")
			} else {
				for k := i; k < j; k++ {
					out = append(out, collapsedLines[k])
				}
			}
			i = j
			continue
		}

		// Protect critical error lines from duplicate folding.
		if isCriticalShellLine(line) {
			out = append(out, line)
			i++
			continue
		}

		// Handle non-empty, non-critical duplicate runs.
		j := i + 1
		for j < len(collapsedLines) && collapsedLines[j] == line {
			j++
		}
		runLen := j - i
		if runLen >= 3 {
			out = append(out, line)
			out = append(out, fmt.Sprintf("... [重复 %d 次已折叠] ...", runLen-1))
		} else {
			for k := i; k < j; k++ {
				out = append(out, collapsedLines[k])
			}
		}
		i = j
	}

	cleaned = strings.Join(out, "\n")
	if hasTrailingNewline {
		cleaned += "\n"
	}

	if len(raw) > len(cleaned) {
		savedBytes = len(raw) - len(cleaned)
	}
	return cleaned, savedBytes
}
