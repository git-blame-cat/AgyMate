package dock

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

const maxSteerMessageRunes = 4000

var (
	validSafeIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	validRecipeRe = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

	allowedGuardianModes = map[string]struct{}{
		"strict":   {},
		"balanced": {},
		"auto":     {},
		"off":      {},
		"all":      {},
		"managed":  {},
		"pause":    {},
	}

	allowedGuardianScopes = map[string]struct{}{
		"all":     {},
		"managed": {},
		"pause":   {},
	}
)

// CLIActionResult is the structured result of a native control-plane action.
type CLIActionResult struct {
	OK         bool   `json:"ok"`
	Command    string `json:"command"`
	ExitCode   int    `json:"exitCode"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	Parsed     any    `json:"parsed,omitempty"`
	DurationMs int64  `json:"durationMs"`
}

// ValidateSafeID strictly validates an identifier used in filenames or paths.
// It rejects empty values, surrounding whitespace, NUL bytes, path separators,
// ".." sequences, leading dots/dashes, and non-allowlisted characters.
func ValidateSafeID(kind, id string) error {
	if id == "" || strings.TrimSpace(id) != id {
		return fmt.Errorf("无效的 %s %q：不能为空或包含首尾空白", kind, id)
	}
	if strings.ContainsRune(id, '\x00') || strings.ContainsAny(id, `/\:`) || strings.Contains(id, "..") {
		return fmt.Errorf("无效的 %s %q：禁止包含路径分隔符或相对路径片段", kind, id)
	}
	if !validSafeIDRe.MatchString(id) {
		return fmt.Errorf("无效的 %s %q：仅允许字母/数字开头及字母、数字、点、下划线或连字符（长度 1..128）", kind, id)
	}
	return nil
}

// ValidateTaskID validates taskID / runID against the strict allowlist.
func ValidateTaskID(taskID string) error {
	return ValidateSafeID("taskID", taskID)
}

// ValidateBatchID validates a batchID against path traversal and unsafe characters.
func ValidateBatchID(batchID string) error {
	return ValidateSafeID("batchID", batchID)
}

// ValidateSwarmRunID validates a swarm runID against path traversal and unsafe characters.
func ValidateSwarmRunID(runID string) error {
	return ValidateSafeID("runID", runID)
}

// ValidateSwarmTaskID validates a swarm DAG node ID used in worktree/branch paths.
func ValidateSwarmTaskID(taskID string) error {
	return ValidateSafeID("swarm task.id", taskID)
}

// ValidateGuardianMode validates a Guardian mode value against the strict allowlist.
func ValidateGuardianMode(mode string) error {
	if _, ok := allowedGuardianModes[mode]; !ok {
		return fmt.Errorf("invalid guardian mode %q", mode)
	}
	return nil
}

// ValidateGuardianScope validates a Guardian daemon/approve scope (all | managed | pause).
func ValidateGuardianScope(scope string) error {
	if _, ok := allowedGuardianScopes[scope]; !ok {
		return fmt.Errorf("无效的 guardian scope %q（可选: all|managed|pause）", scope)
	}
	return nil
}

// ValidateRecipe validates a Nightshift recipe name against the strict allowlist.
func ValidateRecipe(recipe string) error {
	if !validRecipeRe.MatchString(recipe) {
		return fmt.Errorf("invalid recipe %q: must match ^[a-z0-9-]{1,64}$", recipe)
	}
	if strings.HasPrefix(recipe, "-") {
		return fmt.Errorf("invalid recipe %q: leading dash not allowed", recipe)
	}
	return nil
}

// ValidateSteerMessage validates a steer message for non-emptiness, length <= 4000 runes, and absence of NUL bytes.
func ValidateSteerMessage(msg string) error {
	if strings.TrimSpace(msg) == "" {
		return errors.New("steer message must not be empty")
	}
	if strings.ContainsRune(msg, '\x00') {
		return errors.New("steer message must not contain NUL bytes")
	}
	if utf8.RuneCountInString(msg) > maxSteerMessageRunes {
		return fmt.Errorf("steer message exceeds maximum length of %d characters", maxSteerMessageRunes)
	}
	return nil
}
