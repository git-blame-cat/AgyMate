package dock

import (
	"strings"
	"testing"
)

func TestCompactShellOutput_StripANSI(t *testing.T) {
	t.Setenv("GEMINI_SHELL_MCP_NOISE_FOLD", "")
	raw := "\x1b[32mPASS\x1b[0m \x1b[1;34minternal/dock\x1b[0m\n\x1b]0;window title\x07ok\n"
	cleaned, saved := CompactShellOutput(raw)
	want := "PASS internal/dock\nok\n"
	if cleaned != want {
		t.Fatalf("StripANSI mismatch:\ngot:  %q\nwant: %q", cleaned, want)
	}
	if saved != len(raw)-len(want) || saved <= 0 {
		t.Fatalf("unexpected savedBytes=%d (raw=%d want=%d)", saved, len(raw), len(want))
	}
}

func TestCompactShellOutput_CarriageReturnProgressBar(t *testing.T) {
	t.Setenv("GEMINI_SHELL_MCP_NOISE_FOLD", "")
	raw := "Downloading...\n  10% [=>   ]\r  50% [===> ]\r 100% [=====]\nDone\n"
	cleaned, saved := CompactShellOutput(raw)
	want := "Downloading...\n 100% [=====]\nDone\n"
	if cleaned != want {
		t.Fatalf("CarriageReturn mismatch:\ngot:  %q\nwant: %q", cleaned, want)
	}
	if saved <= 0 {
		t.Fatalf("expected positive savedBytes, got %d", saved)
	}
}

func TestCompactShellOutput_FoldDuplicatesAndBlankLines(t *testing.T) {
	t.Setenv("GEMINI_SHELL_MCP_NOISE_FOLD", "")
	raw := strings.Join([]string{
		"start",
		"polling status...",
		"polling status...",
		"polling status...",
		"polling status...",
		"polling status...",
		"",
		"",
		"",
		"",
		"keep-twice",
		"keep-twice",
		"end",
	}, "\n") + "\n"

	cleaned, saved := CompactShellOutput(raw)
	want := strings.Join([]string{
		"start",
		"polling status...",
		"... [重复 4 次已折叠] ...",
		"",
		"keep-twice",
		"keep-twice",
		"end",
	}, "\n") + "\n"

	if cleaned != want {
		t.Fatalf("FoldDuplicatesAndBlankLines mismatch:\ngot:\n%s\nwant:\n%s", cleaned, want)
	}
	if saved <= 0 {
		t.Fatalf("expected positive savedBytes, got %d", saved)
	}
}

func TestCompactShellOutput_ProtectCriticalErrors(t *testing.T) {
	t.Setenv("GEMINI_SHELL_MCP_NOISE_FOLD", "")
	raw := strings.Join([]string{
		"--- FAIL: TestFoo (0.01s)",
		"--- FAIL: TestFoo (0.01s)",
		"--- FAIL: TestFoo (0.01s)",
		"ERROR: connection refused",
		"ERROR: connection refused",
		"ERROR: connection refused",
		"panic: nil pointer dereference",
		"panic: nil pointer dereference",
		"panic: nil pointer dereference",
		"fatal: repository not found",
		"fatal: repository not found",
		"fatal: repository not found",
		"exit status 1",
		"exit status 1",
		"exit status 1",
		"internal/dock/local_mcp.go:42: undefined: foo",
		"internal/dock/local_mcp.go:42: undefined: foo",
		"internal/dock/local_mcp.go:42: undefined: foo",
	}, "\n") + "\n"

	cleaned, saved := CompactShellOutput(raw)
	if cleaned != raw || saved != 0 {
		t.Fatalf("critical error lines must never be folded: saved=%d\ngot:\n%s", saved, cleaned)
	}
}

func TestCompactShellOutput_CleanInputZeroLoss(t *testing.T) {
	t.Setenv("GEMINI_SHELL_MCP_NOISE_FOLD", "")
	raw := "line 1\nline 2\n\n\nline 3\n"
	cleaned, saved := CompactShellOutput(raw)
	if cleaned != raw || saved != 0 {
		t.Fatalf("expected zero loss on clean input: saved=%d\ngot:  %q\nwant: %q", saved, cleaned, raw)
	}
}

func TestCompactShellOutput_NoiseFoldSwitch(t *testing.T) {
	t.Setenv("GEMINI_SHELL_MCP_NOISE_FOLD", "")
	if !NoiseFoldEnabled() {
		t.Fatal("expected NoiseFoldEnabled() to default to true")
	}

	raw := "\x1b[31mnoise\x1b[0m\ndup\ndup\ndup\ndup\n"
	for _, offVal := range []string{"0", "false", "OFF", "off"} {
		t.Setenv("GEMINI_SHELL_MCP_NOISE_FOLD", offVal)
		if NoiseFoldEnabled() {
			t.Fatalf("expected NoiseFoldEnabled()=false for %q", offVal)
		}
		cleaned, saved := CompactShellOutput(raw)
		if cleaned != raw || saved != 0 {
			t.Fatalf("expected bypass when GEMINI_SHELL_MCP_NOISE_FOLD=%q: saved=%d cleaned=%q", offVal, saved, cleaned)
		}
	}

	t.Setenv("GEMINI_SHELL_MCP_NOISE_FOLD", "1")
	if !NoiseFoldEnabled() {
		t.Fatal("expected NoiseFoldEnabled()=true for '1'")
	}
}
