package dock

import (
	"bytes"
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/realchendahuang/AgyMate/internal/mcpproto"
)

func TestMCPServerBatchToolJSONRPC(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX /bin/sh fake backend script")
	}
	isolateBackendEnv(t)

	stateDir := t.TempDir()
	projDir := t.TempDir()
	binDir := t.TempDir()
	fakeCLI := writeFakeScript(t, binDir, "fake-gemini-batch", `echo "mcp batch ok"`)
	t.Setenv("AGYMATE_BACKEND_GEMINI_BIN", fakeCLI)

	eng := NewEngine(EngineConfig{
		StateDir: stateDir,
		LogFunc:  func(string, ...any) {},
	})
	srv := NewMCPServer(eng)

	reqObj := map[string]any{
		"jsonrpc": "2.0",
		"id":      42,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "batch",
			"arguments": map[string]any{
				"spec": map[string]any{
					"batch_id": "mcp-e2e-batch",
					"tasks": []map[string]any{
						{
							"dir":        projDir,
							"brief_text": "验证 MCP batch JSON-RPC 端到端返回",
							"backend":    BackendGeminiCLI,
							"timeout":    1,
						},
					},
				},
			},
		},
	}
	reqLine, err := json.Marshal(reqObj)
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := srv.ServeStream(context.Background(), bytes.NewReader(append(reqLine, '\n')), &out); err != nil {
		t.Fatalf("ServeStream failed: %v", err)
	}

	rawResp := strings.TrimSpace(out.String())
	var resp struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  struct {
			IsError bool `json:"isError"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
		Error *mcpproto.RPCError `json:"error"`
	}
	if err := json.Unmarshal([]byte(rawResp), &resp); err != nil {
		t.Fatalf("unmarshal response failed: %v\nraw=%s", err, rawResp)
	}
	if resp.Error != nil {
		t.Fatalf("expected nil JSON-RPC error (must not return -32601 Unknown tool), got: %+v", resp.Error)
	}
	if resp.Result.IsError {
		t.Fatalf("expected tool result isError=false, got content=%+v", resp.Result.Content)
	}
	if len(resp.Result.Content) == 0 {
		t.Fatalf("expected non-empty MCP tool content")
	}

	var manifest BatchManifest
	if err := json.Unmarshal([]byte(resp.Result.Content[0].Text), &manifest); err != nil {
		t.Fatalf("expected BatchManifest JSON in result text, got err=%v text=%q", err, resp.Result.Content[0].Text)
	}
	if manifest.BatchID != "mcp-e2e-batch" || len(manifest.Tasks) != 1 {
		t.Fatalf("unexpected manifest: %+v", manifest)
	}

	// Wait for the background batch to reach terminal state before TempDir cleanup.
	watchCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	st, err := srv.manager.WatchBatch(watchCtx, manifest.BatchID, 15*time.Second)
	if err != nil {
		t.Fatalf("WatchBatch failed: %v", err)
	}
	if st.Status != "done" || st.Done != 1 {
		t.Fatalf("expected batch done=1, got %+v", st)
	}
}
