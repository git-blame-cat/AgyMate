package dock

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/realchendahuang/AgyMate/internal/mcpproto"
)

func runShellMCPRequests(t *testing.T, srv *ShellMCPServer, reqs ...map[string]any) []mcpproto.Response {
	t.Helper()
	var in bytes.Buffer
	for _, r := range reqs {
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatalf("marshal req: %v", err)
		}
		in.Write(raw)
		in.WriteByte('\n')
	}
	var out bytes.Buffer
	if err := srv.ServeStream(context.Background(), &in, &out); err != nil {
		t.Fatalf("ServeStream: %v", err)
	}
	var resps []mcpproto.Response
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var resp mcpproto.Response
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatalf("unmarshal resp %q: %v", line, err)
		}
		resps = append(resps, resp)
	}
	return resps
}

func extractToolText(t *testing.T, resp mcpproto.Response) (string, bool) {
	t.Helper()
	if resp.Error != nil {
		t.Fatalf("unexpected RPC error: %+v", resp.Error)
	}
	m, ok := resp.Result.(map[string]any)
	if !ok {
		t.Fatalf("unexpected result type: %T", resp.Result)
	}
	isErr, _ := m["isError"].(bool)
	content, _ := m["content"].([]any)
	if len(content) == 0 {
		return "", isErr
	}
	item, _ := content[0].(map[string]any)
	text, _ := item["text"].(string)
	return text, isErr
}

func TestShellMCPInitializeAndToolsList(t *testing.T) {
	t.Setenv("GEMINI_SHELL_MCP_LOG_DIR", t.TempDir())
	t.Setenv("GEMINI_SHELL_MCP_METRICS_PATH", filepath.Join(t.TempDir(), "metrics.jsonl"))
	srv := NewShellMCPServer()

	resps := runShellMCPRequests(t, srv,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": "2024-11-05"}},
		map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"},
		map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list"},
	)
	if len(resps) != 2 {
		t.Fatalf("expected 2 responses, got %d", len(resps))
	}
	initRes := resps[0].Result.(map[string]any)
	info := initRes["serverInfo"].(map[string]any)
	if info["name"] != "gemini-shell-mcp" {
		t.Fatalf("serverInfo.name = %v, want gemini-shell-mcp", info["name"])
	}
	tools := resps[1].Result.(map[string]any)["tools"].([]any)
	gotNames := map[string]bool{}
	for _, raw := range tools {
		gotNames[raw.(map[string]any)["name"].(string)] = true
	}
	for _, want := range []string{"host_exec", "read_log", "read_files", "edit_file", "rg_search"} {
		if !gotNames[want] {
			t.Fatalf("missing tool %q in tools/list", want)
		}
	}
}

func TestShellMCPReadFilesEditFileAndRgSearch(t *testing.T) {
	dir := t.TempDir()
	metricsPath := filepath.Join(dir, "metrics.jsonl")
	t.Setenv("GEMINI_SHELL_MCP_LOG_DIR", filepath.Join(dir, "logs"))
	t.Setenv("GEMINI_SHELL_MCP_METRICS_PATH", metricsPath)
	srv := NewShellMCPServer()

	filePath := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(filePath, []byte("alpha\nbeta\ngamma\nbeta\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	resps := runShellMCPRequests(t, srv,
		map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{
				"name": "read_files",
				"arguments": map[string]any{
					"files": []any{map[string]any{"path": filePath, "start_line": 2, "end_line": 3}},
				},
			},
		},
		// Ambiguous edit should fail without modifying file.
		map[string]any{
			"jsonrpc": "2.0", "id": 2, "method": "tools/call",
			"params": map[string]any{
				"name": "edit_file",
				"arguments": map[string]any{
					"path":        filePath,
					"target":      "beta",
					"replacement": "BETA",
				},
			},
		},
		// Multi-edit atomic replacement.
		map[string]any{
			"jsonrpc": "2.0", "id": 3, "method": "tools/call",
			"params": map[string]any{
				"name": "edit_file",
				"arguments": map[string]any{
					"path": filePath,
					"edits": []any{
						map[string]any{"target": "alpha", "replacement": "ALPHA"},
						map[string]any{"target": "gamma", "replacement": "GAMMA"},
					},
				},
			},
		},
		// rg_search should locate GAMMA.
		map[string]any{
			"jsonrpc": "2.0", "id": 4, "method": "tools/call",
			"params": map[string]any{
				"name":      "rg_search",
				"arguments": map[string]any{"pattern": "GAMMA", "path": dir},
			},
		},
	)

	text1, err1 := extractToolText(t, resps[0])
	if err1 || !strings.Contains(text1, "L2: beta") || !strings.Contains(text1, "L3: gamma") {
		t.Fatalf("read_files unexpected: err=%v text=%q", err1, text1)
	}
	text2, err2 := extractToolText(t, resps[1])
	if !err2 || !strings.Contains(text2, "歧义") {
		t.Fatalf("expected ambiguous error, got err=%v text=%q", err2, text2)
	}
	text3, err3 := extractToolText(t, resps[2])
	if err3 || !strings.Contains(text3, "2 处替换") {
		t.Fatalf("atomic edit failed: err=%v text=%q", err3, text3)
	}
	updated, _ := os.ReadFile(filePath)
	if string(updated) != "ALPHA\nbeta\nGAMMA\nbeta\n" {
		t.Fatalf("unexpected file content: %q", string(updated))
	}
	text4, err4 := extractToolText(t, resps[3])
	if err4 || !strings.Contains(text4, "GAMMA") {
		t.Fatalf("rg_search unexpected: err=%v text=%q", err4, text4)
	}

	metricsRaw, err := os.ReadFile(metricsPath)
	if err != nil || !strings.Contains(string(metricsRaw), `"tool":"edit_file"`) {
		t.Fatalf("expected metrics file to record edit_file, err=%v raw=%q", err, string(metricsRaw))
	}
}

func TestShellMCPHostExecAndReadLogContainment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix shell syntax test")
	}
	dir := t.TempDir()
	logDir := filepath.Join(dir, "logs")
	t.Setenv("GEMINI_SHELL_MCP_LOG_DIR", logDir)
	t.Setenv("GEMINI_SHELL_MCP_METRICS_PATH", "off")
	srv := NewHostDaemonShellMCPServer()

	resps := runShellMCPRequests(t, srv,
		map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{
				"name": "host_exec",
				"arguments": map[string]any{
					"command":          "for i in $(seq 1 120); do echo line-$i-0123456789abcdef; done",
					"cwd":              dir,
					"max_output_bytes": 1024,
				},
			},
		},
		// Path traversal outside logDir must be rejected.
		map[string]any{
			"jsonrpc": "2.0", "id": 2, "method": "tools/call",
			"params": map[string]any{
				"name":      "read_log",
				"arguments": map[string]any{"log_path": "/etc/hosts"},
			},
		},
	)

	text1, err1 := extractToolText(t, resps[0])
	if err1 || !strings.Contains(text1, "exit_code=0") || !strings.Contains(text1, "read_log") {
		t.Fatalf("host_exec truncation output unexpected: err=%v text=%q", err1, text1)
	}
	text2, err2 := extractToolText(t, resps[1])
	if !err2 || !strings.Contains(text2, "仅允许读取日志目录") {
		t.Fatalf("read_log traversal should fail: err=%v text=%q", err2, text2)
	}

	// Verify saved log can be read back cleanly.
	entries, err := os.ReadDir(logDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("expected saved log file in %s, err=%v", logDir, err)
	}
	logPath := filepath.Join(logDir, entries[0].Name())
	resps2 := runShellMCPRequests(t, srv, map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "tools/call",
		"params": map[string]any{
			"name":      "read_log",
			"arguments": map[string]any{"log_path": logPath, "offset_lines": 10, "max_lines": 5},
		},
	})
	text3, err3 := extractToolText(t, resps2[0])
	if err3 || !strings.Contains(text3, "line-10-") || !strings.Contains(text3, "line-14-") {
		t.Fatalf("read_log slice unexpected: err=%v text=%q", err3, text3)
	}
}
