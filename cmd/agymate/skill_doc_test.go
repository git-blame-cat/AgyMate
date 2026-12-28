package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

var inlineBacktickRe = regexp.MustCompile("`([^`\n]+)`")

// TestSkillDocCLICommandsMatchCobra verifies that every `agymate`, `grun`, `geminidock`,
// and `gswarm` CLI invocation documented across all SKILL.md and references/*.md files
// under antigravity-plugin/skills/ resolves against the real Cobra command tree and flags.
func TestSkillDocCLICommandsMatchCobra(t *testing.T) {
	skillsRoot := filepath.Join("..", "..", "antigravity-plugin", "skills")
	var docPaths []string
	err := filepath.WalkDir(skillsRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".md") {
			docPaths = append(docPaths, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", skillsRoot, err)
	}
	sort.Strings(docPaths)
	if len(docPaths) < 5 {
		t.Fatalf("expected at least 5 markdown files under %s, found %d", skillsRoot, len(docPaths))
	}

	root := buildRootCmd()
	totalChecked := 0

	for _, docPath := range docPaths {
		relPath, _ := filepath.Rel(skillsRoot, docPath)
		raw, err := os.ReadFile(docPath)
		if err != nil {
			t.Fatalf("read %s: %v", docPath, err)
		}
		fileChecked := 0
		lines := strings.Split(string(raw), "\n")
		inCodeFence := false

		for i := 0; i < len(lines); i++ {
			trimmed := strings.TrimSpace(lines[i])
			if strings.HasPrefix(trimmed, "```") {
				inCodeFence = !inCodeFence
				continue
			}

			if !inCodeFence {
				// Also validate inline backtick CLI snippets (e.g. `grun peek <task_id>`).
				for _, m := range inlineBacktickRe.FindAllStringSubmatch(trimmed, -1) {
					snippet := strings.TrimSpace(m[1])
					for _, seg := range splitCompoundShellCommands(snippet) {
						ok, verr := validateSkillCLISegment(root, seg)
						if verr != nil {
							t.Errorf("%s:%d: %v", relPath, i+1, verr)
						} else if ok {
							fileChecked++
						}
					}
				}
				continue
			}

			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}

			// Join trailing backslash line continuations within fenced code blocks.
			startLine := i + 1
			combined := trimmed
			for strings.HasSuffix(combined, `\`) && i+1 < len(lines) {
				combined = strings.TrimSpace(strings.TrimSuffix(combined, `\`))
				i++
				combined += " " + strings.TrimSpace(lines[i])
			}

			// Strip trailing inline shell comments.
			if idx := strings.Index(combined, " #"); idx > 0 {
				combined = strings.TrimSpace(combined[:idx])
			}

			for _, seg := range splitCompoundShellCommands(combined) {
				ok, verr := validateSkillCLISegment(root, seg)
				if verr != nil {
					t.Errorf("%s:%d: %v", relPath, startLine, verr)
				} else if ok {
					fileChecked++
				}
			}
		}

		totalChecked += fileChecked
	}

	if totalChecked < 60 {
		t.Fatalf("expected to validate at least 60 CLI commands across %s, only checked %d", skillsRoot, totalChecked)
	}
}

// TestSkillDocValidatorRejectsInvalidCommands ensures the doc gate catches non-existent
// subcommands and flags across agymate, grun/geminidock, and gswarm shims.
func TestSkillDocValidatorRejectsInvalidCommands(t *testing.T) {
	root := buildRootCmd()
	invalid := []string{
		"grun peek <task_id> --tail 15 --json",
		"grun peek <task_id> [--tail 15] [--json]",
		"grun guardian logs",
		"gswarm merge latest --strategy squash --cleanup",
		"gswarm merge <id|latest> [--strategy squash|merge]",
		"gswarm resume latest --nodes id1,id2",
		"gswarm clean latest --delete-branches",
		"gswarm clean <id|latest> [--delete-branches]",
		"grun run --dir /tmp --brief b.md --tier pro",
		"grun nightshift schedule status --json",
	}
	for _, cmdLine := range invalid {
		if _, err := validateSkillCLISegment(root, cmdLine); err == nil {
			t.Errorf("expected invalid command %q to fail validation, but it passed", cmdLine)
		}
	}
}

// splitCompoundShellCommands splits a command line on shell chaining operators (`&&`, `||`, `;`, ` | `)
// outside quotes, while preserving `|` inside flag value placeholders like `--kind image|video|music`.
func splitCompoundShellCommands(line string) []string {
	var segments []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			}
			cur.WriteByte(ch)
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			cur.WriteByte(ch)
			continue
		}
		if ch == ';' {
			if s := strings.TrimSpace(cur.String()); s != "" {
				segments = append(segments, s)
			}
			cur.Reset()
			continue
		}
		if i+1 < len(line) && ((ch == '&' && line[i+1] == '&') || (ch == '|' && line[i+1] == '|')) {
			if s := strings.TrimSpace(cur.String()); s != "" {
				segments = append(segments, s)
			}
			cur.Reset()
			i++
			continue
		}
		if ch == '|' && i > 0 && i+1 < len(line) && line[i-1] == ' ' && line[i+1] == ' ' {
			if s := strings.TrimSpace(cur.String()); s != "" {
				segments = append(segments, s)
			}
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		segments = append(segments, s)
	}
	return segments
}

// expandShimTokens mirrors cmd/agymate/dock_shim.go routing for grun/geminidock/gswarm.
func expandShimTokens(bin string, args []string) []string {
	switch bin {
	case "agymate", "~/.local/bin/agymate":
		return args
	case "gswarm":
		return append([]string{"swarm"}, args...)
	case "grun", "geminidock":
		if len(args) == 0 {
			return []string{"dock", "status"}
		}
		sub := args[0]
		rest := args[1:]
		switch sub {
		case "status", "fleet-status":
			return append([]string{"dock", "status", "--fleet"}, rest...)
		case "swarm":
			return append([]string{"swarm"}, rest...)
		case "nightshift":
			return append([]string{"nightshift"}, rest...)
		case "list-tools":
			return append([]string{"dock", "list", "tools"}, rest...)
		case "list-models":
			return append([]string{"dock", "list", "models"}, rest...)
		case "notebooks":
			return append([]string{"dock", "list", "notebooks"}, rest...)
		case "gems":
			return append([]string{"dock", "list", "gems"}, rest...)
		case "library":
			return append([]string{"dock", "list", "library"}, rest...)
		case "scheduled":
			return append([]string{"dock", "list", "scheduled"}, rest...)
		case "approve-all":
			return append([]string{"dock", "guardian", "approve-all"}, rest...)
		case "cancel":
			return append([]string{"dock", "cancel", "--task"}, rest...)
		case "dismiss-backup-prompt":
			return append([]string{"dock", "dismiss-backup"}, rest...)
		default:
			if strings.HasPrefix(sub, "-") {
				return append([]string{"dock", "run"}, args...)
			}
			return append([]string{"dock"}, args...)
		}
	default:
		return nil
	}
}

func validateSkillCLISegment(root *cobra.Command, seg string) (bool, error) {
	rawTokens := splitSimpleShellTokens(seg)
	if len(rawTokens) < 2 {
		return false, nil
	}
	bin := rawTokens[0]
	switch bin {
	case "agymate", "~/.local/bin/agymate", "grun", "geminidock", "gswarm":
	default:
		return false, nil
	}

	expanded := expandShimTokens(bin, rawTokens[1:])
	if len(expanded) == 0 {
		return false, nil
	}

	var subTokens []string
	var flags []string
	for _, rawTok := range expanded {
		// Unwrap optional bracket notation like `[--json]` or `[--timeout`
		tok := strings.TrimPrefix(rawTok, "[")
		tok = strings.TrimSuffix(tok, "]")
		if strings.HasPrefix(tok, "--") {
			flagName := strings.TrimPrefix(tok, "--")
			if eq := strings.IndexByte(flagName, '='); eq >= 0 {
				flagName = flagName[:eq]
			}
			if flagName != "" {
				flags = append(flags, flagName)
			}
			continue
		}
		if len(flags) == 0 && !isPositionalPlaceholder(rawTok) {
			subTokens = append(subTokens, tok)
		}
	}
	if len(subTokens) == 0 {
		return false, nil
	}

	cmd, rest, ferr := root.Find(subTokens)
	if ferr != nil || cmd == nil || cmd == root {
		return false, fmt.Errorf("command %q does not resolve to a valid subcommand (err=%v, rest=%v)", seg, ferr, rest)
	}
	// Pure parent group commands (no Run/RunE) must not have unresolved subcommand tokens.
	if cmd.HasSubCommands() && cmd.Run == nil && cmd.RunE == nil && len(rest) > 0 {
		return false, fmt.Errorf("command %q stopped at group %q with unresolved subcommand %v", seg, cmd.CommandPath(), rest)
	}
	// `dock` has a default RunE (status), so an unrecognized subcommand would land in `rest`.
	if cmd.Name() == "dock" && len(subTokens) >= 2 && len(rest) > 0 {
		return false, fmt.Errorf("unknown dock subcommand %q in %q", rest[0], seg)
	}

	for _, fl := range flags {
		if cmd.Flags().Lookup(fl) == nil && cmd.InheritedFlags().Lookup(fl) == nil {
			return false, fmt.Errorf("command %q has no flag --%s (line: %s)", cmd.CommandPath(), fl, seg)
		}
	}
	return true, nil
}

func isPositionalPlaceholder(tok string) bool {
	if tok == "" || tok == "." || tok == ".." || tok == "-" || tok == "..." {
		return true
	}
	if strings.HasPrefix(tok, "<") || strings.HasPrefix(tok, "[") || strings.HasPrefix(tok, "/") || strings.HasPrefix(tok, "~") {
		return true
	}
	if strings.Contains(tok, "@") || strings.Contains(tok, ".") || strings.Contains(tok, "/") || strings.Contains(tok, "|") {
		return true
	}
	return false
}

func splitSimpleShellTokens(s string) []string {
	var out []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			} else {
				cur.WriteByte(ch)
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == ' ' || ch == '\t' {
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteByte(ch)
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}
