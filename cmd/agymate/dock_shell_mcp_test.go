package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestBuildShellMCPWrapperUnixAndWindows(t *testing.T) {
	unixName, unixContent := buildShellMCPWrapper("darwin", "/Users/alice/bin/agymate")
	if unixName != "gemini-shell-mcp" {
		t.Fatalf("unix defaultFileName = %q, want gemini-shell-mcp", unixName)
	}
	if !strings.HasPrefix(unixContent, "#!/bin/sh\n") {
		t.Fatalf("unix wrapper missing shebang: %q", unixContent)
	}
	if !strings.Contains(unixContent, shellMCPWrapperMarker) {
		t.Fatalf("unix wrapper missing marker")
	}
	if !strings.Contains(unixContent, "exec '/Users/alice/bin/agymate' dock shell-mcp \"$@\"") {
		t.Fatalf("unix wrapper unexpected exec line: %q", unixContent)
	}

	winBin := `C:\Program Files\AgyMate\agymate.exe`
	winName, winContent := buildShellMCPWrapper("windows", winBin)
	if winName != "gemini-shell-mcp.cmd" {
		t.Fatalf("windows defaultFileName = %q, want gemini-shell-mcp.cmd", winName)
	}
	if !strings.HasPrefix(winContent, "@echo off\r\n") {
		t.Fatalf("windows wrapper missing @echo off CRLF: %q", winContent)
	}
	if !strings.Contains(winContent, shellMCPWrapperMarker) {
		t.Fatalf("windows wrapper missing marker")
	}
	wantWinExec := "\"C:\\Program Files\\AgyMate\\agymate.exe\" dock shell-mcp %*\r\n"
	if !strings.Contains(winContent, wantWinExec) {
		t.Fatalf("windows wrapper missing %q, got %q", wantWinExec, winContent)
	}

	// Verify marker detection on written files.
	dir := t.TempDir()
	winPath := filepath.Join(dir, winName)
	if err := writeDockShim(winPath, winContent); err != nil {
		t.Fatal(err)
	}
	if !isShellMCPWrapper(winPath) {
		t.Fatalf("expected isShellMCPWrapper(%s) == true", winPath)
	}
	otherPath := filepath.Join(dir, "other.cmd")
	if err := os.WriteFile(otherPath, []byte("@echo off\r\necho hi\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if isShellMCPWrapper(otherPath) {
		t.Fatalf("expected isShellMCPWrapper(%s) == false", otherPath)
	}
}

func TestShellMCPWrapperCommandAndGuide(t *testing.T) {
	ctx := context.Background()
	winCmd := shellMCPWrapperCommand(ctx, "windows", `C:\Users\alice\.local\share\agymate\dock\gemini-shell-mcp.cmd`)
	if filepath.Base(winCmd.Path) != "cmd.exe" && winCmd.Args[0] != "cmd.exe" {
		t.Fatalf("expected cmd.exe for windows wrapper, got path=%q args=%v", winCmd.Path, winCmd.Args)
	}
	if len(winCmd.Args) < 3 || winCmd.Args[1] != "/C" {
		t.Fatalf("expected /C flag for windows wrapper, got args=%v", winCmd.Args)
	}

	unixCmd := shellMCPWrapperCommand(ctx, "darwin", "/tmp/gemini-shell-mcp")
	if len(unixCmd.Args) != 1 || unixCmd.Args[0] != "/tmp/gemini-shell-mcp" {
		t.Fatalf("expected direct exec for unix wrapper, got args=%v", unixCmd.Args)
	}

	winGuide := formatShellMCPBindGuide("windows", `C:\Users\alice\gemini-shell-mcp.cmd`)
	if !strings.Contains(winGuide, "Gemini 桌面端") || !strings.Contains(winGuide, `C:\Users\alice\gemini-shell-mcp.cmd`) {
		t.Fatalf("unexpected windows bind guide: %q", winGuide)
	}
	macGuide := formatShellMCPBindGuide("darwin", "/Users/alice/gemini-shell-mcp")
	if !strings.Contains(macGuide, "Gemini.app") || !strings.Contains(macGuide, "/Users/alice/gemini-shell-mcp") {
		t.Fatalf("unexpected mac bind guide: %q", macGuide)
	}
}

func TestSmokeTestShellMCPWrapper(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix shell stub test runs on unix hosts")
	}
	dir := t.TempDir()

	okScript := filepath.Join(dir, "gemini-shell-mcp-ok")
	okBody := `#!/bin/sh
# ` + shellMCPWrapperMarker + `
printf '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05"}}\n'
printf '{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"host_exec"},{"name":"read_log"},{"name":"read_files"},{"name":"edit_file"},{"name":"rg_search"},{"name":"mcp_describe"},{"name":"mcp_call"}]}}\n'
`
	if err := writeDockShim(okScript, okBody); err != nil {
		t.Fatal(err)
	}
	if err := smokeTestShellMCPWrapper(okScript); err != nil {
		t.Fatalf("expected smokeTestShellMCPWrapper to pass, got: %v", err)
	}

	badScript := filepath.Join(dir, "gemini-shell-mcp-missing-tool")
	badBody := `#!/bin/sh
# ` + shellMCPWrapperMarker + `
printf '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05"}}\n'
printf '{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"host_exec"}]}}\n'
`
	if err := writeDockShim(badScript, badBody); err != nil {
		t.Fatal(err)
	}
	err := smokeTestShellMCPWrapper(badScript)
	if err == nil || !strings.Contains(err.Error(), "缺少必需工具") {
		t.Fatalf("expected missing tool error, got: %v", err)
	}
}
