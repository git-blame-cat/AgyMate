package dock

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func createDesktopCommanderOnlyStore(t *testing.T, dir string) string {
	t.Helper()
	storePath := filepath.Join(dir, "dc-only.store")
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
			('dc-1', 'desktop-commander', '/tmp/dc-bridge.sh', 0, '[{"name":"start_process"}]');
	`)
	if err != nil {
		t.Fatal(err)
	}
	return storePath
}

func TestTurboLocalMCPCompositeToolHintsAndRedlines(t *testing.T) {
	t.Run("registered gemini-shell-mcp", func(t *testing.T) {
		dir := t.TempDir()
		storePath := createTestMCPStore(t, dir)
		t.Setenv("GEMINI_APP_MCP_STORE", storePath)

		hint := BuildLocalMCPPromptHint()
		for _, want := range []string{
			"@gemini-shell-mcp",
			"gemini-shell-mcp:read_files",
			"gemini-shell-mcp:edit_file",
			"gemini-shell-mcp:rg_search",
			"gemini-shell-mcp:host_exec",
			"&&",
			"4-8 回合",
			"run_command",
			"remote computer",
			"Computer Use",
		} {
			if !strings.Contains(hint, want) {
				t.Errorf("BuildLocalMCPPromptHint() missing %q in:\n%s", want, hint)
			}
		}

		reminder := BuildLocalMCPReminderHint()
		for _, want := range []string{
			"@gemini-shell-mcp",
			"gemini-shell-mcp:read_files",
			"gemini-shell-mcp:edit_file",
			"gemini-shell-mcp:rg_search",
			"gemini-shell-mcp:host_exec",
			"&&",
			"运行命令",
			"远端电脑沙箱",
			"窗口控制",
		} {
			if !strings.Contains(reminder, want) {
				t.Errorf("BuildLocalMCPReminderHint() missing %q in:\n%s", want, reminder)
			}
		}
	})

	t.Run("fallback when store missing", func(t *testing.T) {
		t.Setenv("GEMINI_APP_MCP_STORE", filepath.Join(t.TempDir(), "nonexistent.store"))

		hint := BuildLocalMCPPromptHint()
		for _, want := range []string{
			"@gemini-shell-mcp",
			"gemini-shell-mcp:read_files",
			"gemini-shell-mcp:edit_file",
			"gemini-shell-mcp:rg_search",
			"gemini-shell-mcp:host_exec",
			"&&",
			"run_command",
			"remote computer",
			"Computer Use",
		} {
			if !strings.Contains(hint, want) {
				t.Errorf("fallback BuildLocalMCPPromptHint() missing %q in:\n%s", want, hint)
			}
		}

		reminder := BuildLocalMCPReminderHint()
		for _, want := range []string{
			"@gemini-shell-mcp",
			"read_files",
			"edit_file",
			"rg_search",
			"host_exec",
			"&&",
		} {
			if !strings.Contains(reminder, want) {
				t.Errorf("fallback BuildLocalMCPReminderHint() missing %q in:\n%s", want, reminder)
			}
		}
	})

	t.Run("desktop-commander only keeps start_process and batching", func(t *testing.T) {
		dir := t.TempDir()
		storePath := createDesktopCommanderOnlyStore(t, dir)
		t.Setenv("GEMINI_APP_MCP_STORE", storePath)

		hint := BuildLocalMCPPromptHint()
		if !strings.Contains(hint, "@desktop-commander") || !strings.Contains(hint, "desktop-commander:start_process") {
			t.Errorf("expected desktop-commander:start_process in:\n%s", hint)
		}
		if strings.Contains(hint, "desktop-commander:read_files") {
			t.Errorf("did not expect gemini-shell-mcp composite tools on desktop-commander:\n%s", hint)
		}
		if !strings.Contains(hint, "&&") || !strings.Contains(hint, "run_command") {
			t.Errorf("expected chaining and redlines in desktop-commander hint:\n%s", hint)
		}
	})
}

func TestTurboPromptCodebaseMapDetection(t *testing.T) {
	dir := t.TempDir()
	storePath := createTestMCPStore(t, dir)
	t.Setenv("GEMINI_APP_MCP_STORE", storePath)
	t.Setenv("GEMINI_APP_PREFER_LOCAL_MCP", "1")
	opts := PromptRoutingForProfile("code")

	// Case 1: project without CODEBASE_MAP.md
	repoNoMap := filepath.Join(dir, "repo-no-map")
	if err := os.MkdirAll(repoNoMap, 0o755); err != nil {
		t.Fatal(err)
	}
	pNoMap := BuildPromptWithOptions(repoNoMap, repoNoMap, "task1", opts)
	if strings.Contains(pNoMap, "CODEBASE_MAP.md") {
		t.Fatalf("did not expect CODEBASE_MAP.md when absent: %s", pNoMap)
	}

	// Case 2: empty CODEBASE_MAP.md or directory should not trigger
	repoEmptyMap := filepath.Join(dir, "repo-empty-map")
	if err := os.MkdirAll(repoEmptyMap, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoEmptyMap, "CODEBASE_MAP.md"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(BuildPromptWithOptions(repoEmptyMap, repoEmptyMap, "task1", opts), "CODEBASE_MAP.md") {
		t.Fatalf("did not expect empty CODEBASE_MAP.md to trigger map injection")
	}

	repoDirMap := filepath.Join(dir, "repo-dir-map")
	if err := os.MkdirAll(filepath.Join(repoDirMap, "CODEBASE_MAP.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(BuildPromptWithOptions(repoDirMap, repoDirMap, "task1", opts), "CODEBASE_MAP.md") {
		t.Fatalf("did not expect directory CODEBASE_MAP.md to trigger map injection")
	}

	// Case 3: non-empty CODEBASE_MAP.md with same mountDir
	repoWithMap := filepath.Join(dir, "repo-with-map")
	if err := os.MkdirAll(repoWithMap, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoWithMap, "CODEBASE_MAP.md"), []byte("# Codebase Map\n- internal/dock/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pSameMount := BuildPromptWithOptions(repoWithMap, repoWithMap, "task2", opts)
	if !strings.Contains(pSameMount, "CODEBASE_MAP.md") || !strings.Contains(pSameMount, ".gemini-task/task2/brief.md") {
		t.Fatalf("expected CODEBASE_MAP.md alongside brief.md in opening prompt:\n%s", pSameMount)
	}
	if strings.Contains(pSameMount, "\n") {
		t.Fatalf("expected single-line opening prompt for safe AX submission, got:\n%s", pSameMount)
	}

	// Case 4: non-empty CODEBASE_MAP.md with parent mountDir
	pParentMount := BuildPromptWithOptions(repoWithMap, dir, "task3", opts)
	if !strings.Contains(pParentMount, "repo-with-map/CODEBASE_MAP.md") || !strings.Contains(pParentMount, "repo-with-map/.gemini-task/task3/brief.md") {
		t.Fatalf("expected relative repo-with-map/CODEBASE_MAP.md in parent-mounted opening prompt:\n%s", pParentMount)
	}
}

func TestTurboPromptEliminatesIncrementalAppendTax(t *testing.T) {
	dir := t.TempDir()
	storePath := createTestMCPStore(t, dir)
	t.Setenv("GEMINI_APP_MCP_STORE", storePath)
	t.Setenv("GEMINI_APP_PREFER_LOCAL_MCP", "1")
	opts := PromptRoutingForProfile("code")

	proj := filepath.Join(dir, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}

	prompts := map[string]string{
		"opening-same":    BuildPromptWithOptions(proj, proj, "t1", opts),
		"opening-mounted": BuildPromptWithOptions(proj, dir, "t1", opts),
		"continue-same":   BuildContinuePromptWithOptions(proj, proj, "t1", opts),
		"continue-mount":  BuildContinuePromptWithOptions(proj, dir, "t1", opts),
		"followup-same":   BuildFollowupPromptWithOptions(proj, proj, "t1", opts),
		"followup-mount":  BuildFollowupPromptWithOptions(proj, dir, "t1", opts),
	}

	for name, p := range prompts {
		for _, forbidden := range []string{"分批写", "每做完一项追加", "接着往 result.md 追加"} {
			if strings.Contains(p, forbidden) {
				t.Errorf("%s prompt still contains incremental append tax %q:\n%s", name, forbidden, p)
			}
		}
		if !strings.Contains(p, "批量工具调用") {
			t.Errorf("%s prompt missing batched tool-call instruction:\n%s", name, p)
		}
		if !strings.Contains(p, "一次性") || !strings.Contains(p, "DONE") {
			t.Errorf("%s prompt missing single-shot result.md + DONE instruction:\n%s", name, p)
		}
	}
}

func TestTurboEnrichBriefWithCompositeTools(t *testing.T) {
	dir := t.TempDir()
	storePath := createTestMCPStore(t, dir)
	t.Setenv("GEMINI_APP_MCP_STORE", storePath)
	t.Setenv("GEMINI_APP_PREFER_LOCAL_MCP", "1")

	brief := filepath.Join(dir, "brief.md")
	if err := os.WriteFile(brief, []byte("# 任务\n重构模块\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := EnrichBriefWithRouting(brief, "code"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(brief)
	if err != nil {
		t.Fatal(err)
	}
	txt := string(raw)
	for _, want := range []string{
		"`gemini-shell-mcp:read_files`",
		"`gemini-shell-mcp:edit_file`",
		"`gemini-shell-mcp:rg_search`",
		"`gemini-shell-mcp:host_exec`",
		"&&",
		"4-8 回合",
		"run_command",
		"remote computer",
		"Computer Use",
	} {
		if !strings.Contains(txt, want) {
			t.Errorf("enriched brief missing %q:\n%s", want, txt)
		}
	}
}
