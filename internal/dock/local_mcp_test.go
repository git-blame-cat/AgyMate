package dock

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func createTestMCPStore(t *testing.T, dir string) string {
	t.Helper()
	storePath := filepath.Join(dir, "custom-local-mcp-servers.store")
	con, err := sql.Open("sqlite", storePath)
	if err != nil {
		t.Fatal(err)
	}
	defer con.Close()
	_, err = con.Exec(`
		CREATE TABLE ZPERSISTENTCUSTOMLOCALMCPSERVER (
			ZID TEXT,
			ZNAME TEXT,
			ZCOMMAND TEXT,
			ZISBUNDLED INTEGER,
			ZSUPPORTEDOPERATIONSDATA BLOB
		);
		INSERT INTO ZPERSISTENTCUSTOMLOCALMCPSERVER VALUES
			('git', 'Git', 'git_mcp_server', 1, '[{"name":"git_status"}]'),
			('dc-1', 'desktop-commander', '/tmp/dc-bridge.sh', 0, '[{"name":"start_process"}]'),
			('gsm-1', 'gemini-shell-mcp', '/Users/test/.local/share/geminidock/gemini-shell-mcp', 0, '[{"name":"host_exec"},{"name":"read_log"}]');
	`)
	if err != nil {
		t.Fatal(err)
	}
	return storePath
}

func TestDetectRegisteredLocalShellMCP(t *testing.T) {
	dir := t.TempDir()
	storePath := createTestMCPStore(t, dir)
	t.Setenv("GEMINI_APP_MCP_STORE", storePath)

	got, ok := DetectRegisteredLocalShellMCP()
	if !ok {
		t.Fatal("expected DetectRegisteredLocalShellMCP to find gemini-shell-mcp")
	}
	if got.ServerName != "gemini-shell-mcp" || got.ToolName != "host_exec" {
		t.Fatalf("unexpected detected MCP: %+v", got)
	}
}

func TestPromptRoutingAndLocalMCPInjection(t *testing.T) {
	dir := t.TempDir()
	storePath := createTestMCPStore(t, dir)
	t.Setenv("GEMINI_APP_MCP_STORE", storePath)
	t.Setenv("GEMINI_APP_PREFER_LOCAL_MCP", "1")

	proj := filepath.Join(dir, "repo")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}

	// Default / code profile -> injects @gemini-shell-mcp + host_exec
	codeOpts := PromptRoutingForProfile("code")
	if !codeOpts.PreferLocalMCP || codeOpts.CloudVM {
		t.Fatalf("unexpected code routing opts: %+v", codeOpts)
	}
	opening := BuildPromptWithOptions(proj, proj, "t1", codeOpts)
	if !strings.Contains(opening, "@gemini-shell-mcp") || !strings.Contains(opening, "gemini-shell-mcp:host_exec") {
		t.Fatalf("opening prompt missing @gemini-shell-mcp routing: %s", opening)
	}
	followup := BuildFollowupPromptWithOptions(proj, proj, "t1", codeOpts)
	if !strings.Contains(followup, "@gemini-shell-mcp") {
		t.Fatalf("followup prompt missing @gemini-shell-mcp: %s", followup)
	}
	cont := BuildContinuePromptWithOptions(proj, proj, "t1", codeOpts)
	if !strings.Contains(cont, "@gemini-shell-mcp") {
		t.Fatalf("continue prompt missing @gemini-shell-mcp: %s", cont)
	}
	steer := BuildSteerPromptWithOptions(proj, proj, "t1", "换方案", codeOpts)
	if !strings.Contains(steer, "@gemini-shell-mcp") {
		t.Fatalf("steer prompt missing @gemini-shell-mcp: %s", steer)
	}
	q := BuildQualityFollowupPromptWithOptions(proj, proj, "t1", []string{"缺验证"}, 1, codeOpts)
	if !strings.Contains(q, "@gemini-shell-mcp") {
		t.Fatalf("quality prompt missing @gemini-shell-mcp: %s", q)
	}

	// cloud-vm profile -> uses cloud VM hint and does NOT inject @gemini-shell-mcp
	cloudOpts := PromptRoutingForProfile("cloud-vm")
	if !cloudOpts.CloudVM || cloudOpts.PreferLocalMCP {
		t.Fatalf("unexpected cloud-vm routing opts: %+v", cloudOpts)
	}
	cloudOpening := BuildPromptWithOptions(proj, proj, "t1", cloudOpts)
	if !strings.Contains(cloudOpening, "cloud-vm") || strings.Contains(cloudOpening, "@gemini-shell-mcp") {
		t.Fatalf("unexpected cloud-vm opening prompt: %s", cloudOpening)
	}

	// Explicit opt-out via GEMINI_APP_PREFER_LOCAL_MCP=0
	t.Setenv("GEMINI_APP_PREFER_LOCAL_MCP", "0")
	offOpts := PromptRoutingForProfile("code")
	if offOpts.PreferLocalMCP {
		t.Fatalf("expected PreferLocalMCP=false when GEMINI_APP_PREFER_LOCAL_MCP=0")
	}
}

func TestEnrichBriefWithRoutingIdempotent(t *testing.T) {
	dir := t.TempDir()
	storePath := createTestMCPStore(t, dir)
	t.Setenv("GEMINI_APP_MCP_STORE", storePath)
	t.Setenv("GEMINI_APP_PREFER_LOCAL_MCP", "1")

	brief := filepath.Join(dir, "brief.md")
	if err := os.WriteFile(brief, []byte("# 任务\n跑一下测试\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := EnrichBriefWithRouting(brief, "research"); err != nil {
		t.Fatal(err)
	}
	if err := EnrichBriefWithRouting(brief, "research"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(brief)
	if err != nil {
		t.Fatal(err)
	}
	txt := string(raw)
	if strings.Count(txt, "<!-- geminidock:tool-routing -->") != 1 {
		t.Fatalf("expected tool-routing marker once, got:\n%s", txt)
	}
	if strings.Count(txt, "<!-- geminidock:profile=research -->") != 1 {
		t.Fatalf("expected profile marker once, got:\n%s", txt)
	}
	if !strings.Contains(txt, "`gemini-shell-mcp:host_exec`") {
		t.Fatalf("expected host_exec tool ref in brief:\n%s", txt)
	}

	// cloud-vm skips local tool-routing
	cloudBrief := filepath.Join(dir, "brief-cloud.md")
	if err := os.WriteFile(cloudBrief, []byte("# 云端任务\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := EnrichBriefWithRouting(cloudBrief, "cloud-vm"); err != nil {
		t.Fatal(err)
	}
	cloudRaw, _ := os.ReadFile(cloudBrief)
	if strings.Contains(string(cloudRaw), "<!-- geminidock:tool-routing -->") || !strings.Contains(string(cloudRaw), "<!-- geminidock:profile=cloud-vm -->") {
		t.Fatalf("unexpected cloud-vm enriched brief:\n%s", string(cloudRaw))
	}
}

func TestWindowsLocalMCPStoreCandidates(t *testing.T) {
	t.Setenv("APPDATA", "")

	// macOS keeps existing CoreData store path
	macCands := localMCPStoreCandidatesForGOOS("darwin", "/Users/alice", "")
	if len(macCands) != 1 || !strings.HasSuffix(filepath.ToSlash(macCands[0]), "Library/Application Support/com.google.GeminiMacOS/Data/custom-local-mcp-servers.store") {
		t.Fatalf("unexpected darwin candidates: %+v", macCands)
	}

	// Windows probes LocalAppData Data store, LocalAppData store, and Roaming AppData mcp_servers.json
	winCands := localMCPStoreCandidatesForGOOS("windows", `C:\Users\alice`, `C:\Users\alice\AppData\Local`)
	if len(winCands) != 3 {
		t.Fatalf("expected 3 windows candidates, got %d: %+v", len(winCands), winCands)
	}
	norm := func(s string) string { return strings.ReplaceAll(s, "\\", "/") }
	if !strings.HasSuffix(norm(winCands[0]), "Google/Gemini/Data/custom-local-mcp-servers.store") {
		t.Fatalf("unexpected win cand[0]: %s", winCands[0])
	}
	if !strings.HasSuffix(norm(winCands[1]), "Google/Gemini/custom-local-mcp-servers.store") {
		t.Fatalf("unexpected win cand[1]: %s", winCands[1])
	}
	if !strings.HasSuffix(norm(winCands[2]), "Google/Gemini/mcp_servers.json") {
		t.Fatalf("unexpected win cand[2]: %s", winCands[2])
	}
}

func TestWindowsLocalMCPJSONConfigAndCmdWrapper(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "mcp_servers.json")
	cfg := `{
		"mcpServers": {
			"git": {
				"command": "git-mcp"
			},
			"desktop-commander": {
				"command": "C:\\tools\\desktop-commander.exe",
				"tools": ["start_process"]
			},
			"gemini-shell-mcp": {
				"command": "C:\\Users\\alice\\.local\\share\\agymate\\dock\\gemini-shell-mcp.cmd",
				"tools": [{"name": "host_exec"}, {"name": "read_log"}]
			}
		}
	}`
	if err := os.WriteFile(jsonPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GEMINI_APP_MCP_STORE", jsonPath)
	got, ok := DetectRegisteredLocalShellMCP()
	if !ok {
		t.Fatal("expected DetectRegisteredLocalShellMCP to parse mcp_servers.json")
	}
	if got.ServerName != "gemini-shell-mcp" || got.ToolName != "host_exec" || !strings.HasSuffix(got.Command, "gemini-shell-mcp.cmd") {
		t.Fatalf("unexpected JSON-detected MCP: %+v", got)
	}

	// Verify LocalMCPBridgeAvailable detects ~/.local/share/agymate/dock/gemini-shell-mcp.cmd
	fakeHome := t.TempDir()
	dockDir := filepath.Join(fakeHome, ".local", "share", "agymate", "dock")
	if err := os.MkdirAll(dockDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cmdWrapper := filepath.Join(dockDir, "gemini-shell-mcp.cmd")
	if err := os.WriteFile(cmdWrapper, []byte("@echo off\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GEMINI_APP_PREFER_LOCAL_MCP", "")
	t.Setenv("GEMINIDOCK_DIR", filepath.Join(fakeHome, "nonexistent-geminidock"))
	t.Setenv("GEMINI_APP_MCP_DIR", "")
	t.Setenv("GEMINI_APP_MCP_STORE", filepath.Join(fakeHome, "missing.store"))
	t.Setenv("HOME", fakeHome)
	t.Setenv("USERPROFILE", fakeHome)

	if !LocalMCPBridgeAvailable() {
		t.Fatalf("expected LocalMCPBridgeAvailable() to detect %s", cmdWrapper)
	}
}
