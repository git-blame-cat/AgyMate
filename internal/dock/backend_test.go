package dock

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func isolateBackendEnv(t *testing.T) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
	t.Setenv("AGYMATE_BACKEND_GEMINI_BIN", "")
	t.Setenv("AGYMATE_BACKEND_CLAUDE_BIN", "")
	t.Setenv("AGYMATE_BACKEND_CODEX_BIN", "")
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("AGYMATE_GEMINI_API_BASE", "")
	t.Setenv("AGYMATE_API_KEY", "")
	t.Setenv("AGYMATE_API_BASE_URL", "")
	t.Setenv("AGYMATE_API_MODEL", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("OPENAI_BASE_URL", "")
	t.Setenv("OPENAI_MODEL", "")
}

func withMockPlatform(t *testing.T, info PlatformInfo) {
	t.Helper()
	orig := probePlatformFn
	probePlatformFn = func(_ string) PlatformInfo { return info }
	t.Cleanup(func() { probePlatformFn = orig })
}

func writeFakeScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatalf("write fake script %s: %v", name, err)
	}
	return p
}

func TestProbeBackends(t *testing.T) {
	isolateBackendEnv(t)
	withMockPlatform(t, PlatformInfo{
		GOOS:         "linux",
		GOARCH:       "amd64",
		Supported:    false,
		AppInstalled: false,
	})
	t.Setenv("GEMINI_API_KEY", "test-key")

	eng := NewEngine(EngineConfig{StateDir: t.TempDir()})
	statuses := ProbeBackends(eng)
	if len(statuses) != 5 {
		t.Fatalf("expected 5 backend statuses, got %d: %+v", len(statuses), statuses)
	}
	byName := map[string]BackendStatus{}
	for _, st := range statuses {
		byName[st.Name] = st
	}
	if byName[BackendGeminiApp].Available {
		t.Fatalf("expected desktop backend unavailable on linux")
	}
	if !byName[BackendAPI].Available {
		t.Fatalf("expected api backend available when GEMINI_API_KEY is set")
	}
	if byName[BackendGeminiCLI].Available || byName[BackendClaude].Available || byName[BackendCodex].Available {
		t.Fatalf("expected CLI backends unavailable with empty PATH")
	}
}

func TestResolveBackendAutoAndExplicit(t *testing.T) {
	if NormalizeBackend("  Gemini-App ") != BackendGeminiApp || !IsDesktopBackend("gemini-app") {
		t.Fatalf("NormalizeBackend/IsDesktopBackend mismatch for gemini-app")
	}
	if !IsDesktopBackend(BackendWindowsUIA) || !IsDesktopBackend(BackendDesktop) || IsDesktopBackend(BackendAPI) {
		t.Fatalf("IsDesktopBackend unexpected result")
	}

	eng := NewEngine(EngineConfig{StateDir: t.TempDir()})

	t.Run("auto prefers desktop macOS", func(t *testing.T) {
		isolateBackendEnv(t)
		withMockPlatform(t, PlatformInfo{GOOS: "darwin", Supported: true, AppInstalled: true})
		name, wb, err := ResolveBackend(BackendAuto, eng)
		if err != nil || name != BackendGeminiApp || wb != nil {
			t.Fatalf("got (%q, %v, %v), want (%q, nil, nil)", name, wb, err, BackendGeminiApp)
		}
	})

	t.Run("auto prefers desktop Windows UIA", func(t *testing.T) {
		isolateBackendEnv(t)
		withMockPlatform(t, PlatformInfo{GOOS: "windows", Supported: true, AppInstalled: true})
		name, wb, err := ResolveBackend("", eng)
		if err != nil || name != BackendWindowsUIA || wb != nil {
			t.Fatalf("got (%q, %v, %v), want (%q, nil, nil)", name, wb, err, BackendWindowsUIA)
		}
	})

	t.Run("auto fallback priority gemini-cli -> claude -> codex -> api", func(t *testing.T) {
		isolateBackendEnv(t)
		withMockPlatform(t, PlatformInfo{GOOS: "linux", Supported: false})
		binDir := t.TempDir()
		geminiBin := writeFakeScript(t, binDir, "fake-gemini", "echo ok")
		claudeBin := writeFakeScript(t, binDir, "fake-claude", "echo ok")
		codexBin := writeFakeScript(t, binDir, "fake-codex", "echo ok")

		t.Setenv("AGYMATE_BACKEND_GEMINI_BIN", geminiBin)
		t.Setenv("AGYMATE_BACKEND_CLAUDE_BIN", claudeBin)
		t.Setenv("AGYMATE_BACKEND_CODEX_BIN", codexBin)
		t.Setenv("GEMINI_API_KEY", "k")

		name, wb, err := ResolveBackend(BackendAuto, eng)
		if err != nil || name != BackendGeminiCLI || wb == nil {
			t.Fatalf("want gemini-cli, got (%q, %v, %v)", name, wb, err)
		}

		t.Setenv("AGYMATE_BACKEND_GEMINI_BIN", "")
		name, wb, err = ResolveBackend(BackendAuto, eng)
		if err != nil || name != BackendClaude || wb == nil {
			t.Fatalf("want claude, got (%q, %v, %v)", name, wb, err)
		}

		t.Setenv("AGYMATE_BACKEND_CLAUDE_BIN", "")
		name, wb, err = ResolveBackend(BackendAuto, eng)
		if err != nil || name != BackendCodex || wb == nil {
			t.Fatalf("want codex, got (%q, %v, %v)", name, wb, err)
		}

		t.Setenv("AGYMATE_BACKEND_CODEX_BIN", "")
		name, wb, err = ResolveBackend(BackendAuto, eng)
		if err != nil || name != BackendAPI || wb == nil {
			t.Fatalf("want api, got (%q, %v, %v)", name, wb, err)
		}

		// Local 127.0.0.1 OpenAI-compatible endpoint works without API key.
		localSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer localSrv.Close()
		t.Setenv("GEMINI_API_KEY", "")
		t.Setenv("AGYMATE_API_BASE_URL", localSrv.URL+"/v1")
		name, wb, err = ResolveBackend(BackendAuto, eng)
		if err != nil || name != BackendAPI || wb == nil {
			t.Fatalf("want keyless local api, got (%q, %v, %v)", name, wb, err)
		}

		// Nothing configured -> clear Chinese error.
		t.Setenv("AGYMATE_API_BASE_URL", "")
		_, _, err = ResolveBackend(BackendAuto, eng)
		if err == nil || !strings.Contains(err.Error(), "未检测到可用的任务执行后端") {
			t.Fatalf("expected clear Chinese unavailable error, got %v", err)
		}
	})

	t.Run("explicit backends", func(t *testing.T) {
		isolateBackendEnv(t)
		withMockPlatform(t, PlatformInfo{GOOS: "darwin", Supported: false})
		name, wb, err := ResolveBackend(BackendGeminiApp, eng)
		if err != nil || name != BackendGeminiApp || wb != nil {
			t.Fatalf("explicit gemini-app got (%q, %v, %v)", name, wb, err)
		}
		name, wb, err = ResolveBackend(BackendWindowsUIA, eng)
		if err != nil || name != BackendWindowsUIA || wb != nil {
			t.Fatalf("explicit windows-uia got (%q, %v, %v)", name, wb, err)
		}
		if _, _, err := ResolveBackend(BackendClaude, eng); err == nil {
			t.Fatalf("expected unavailable error for explicit claude when missing")
		}
		if _, _, err := ResolveBackend("unknown-xyz", eng); err == nil {
			t.Fatalf("expected error for unknown backend")
		}
	})
}

func TestCLIBackendSuccessAndTimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX /bin/sh fake executable")
	}
	isolateBackendEnv(t)

	binDir := t.TempDir()
	stateDir := t.TempDir()
	projDir := t.TempDir()

	var eventsMu sync.Mutex
	var events []EventKind
	eng := NewEngine(EngineConfig{
		StateDir: stateDir,
		OnEvent: func(ev Event) {
			eventsMu.Lock()
			events = append(events, ev.Kind)
			eventsMu.Unlock()
		},
	})

	// 1. Success via stdout auto-capture into result.md + DONE.
	okScript := writeFakeScript(t, binDir, "fake-gemini-ok", `echo "已完成 CLI 任务修改"`)
	t.Setenv("AGYMATE_BACKEND_GEMINI_BIN", okScript)

	b := NewCLIBackend(BackendGeminiCLI)
	res := b.Run(context.Background(), eng, RunOptions{
		Dir:       projDir,
		BriefText: "测试任务书内容",
		Model:     "Neon", // internal alias should be ignored
	})
	if res.ExitCode != ExitOK || res.Status != "done" {
		t.Fatalf("expected done, got %+v", res)
	}
	if done, detail := CheckResultDone(res.ResultPath); !done {
		t.Fatalf("expected result.md with DONE, got detail=%s", detail)
	}
	if !strings.Contains(res.ResultText, "已完成 CLI 任务修改") {
		t.Fatalf("unexpected ResultText: %q", res.ResultText)
	}
	briefCopy := filepath.Join(filepath.Dir(res.ResultPath), "brief.md")
	if raw, err := os.ReadFile(briefCopy); err != nil || !strings.Contains(string(raw), "测试任务书内容") {
		t.Fatalf("brief.md missing or mismatch: err=%v raw=%q", err, string(raw))
	}
	var st TaskState
	if !ReadJSONFile(res.StateFile, &st) || st.Status != "done" || st.TaskID != res.TaskID {
		t.Fatalf("state file mismatch: %+v", st)
	}

	// 2. Non-zero exit -> failed status.
	failScript := writeFakeScript(t, binDir, "fake-claude-fail", `echo "boom" >&2; exit 3`)
	t.Setenv("AGYMATE_BACKEND_CLAUDE_BIN", failScript)
	resFail := NewCLIBackend(BackendClaude).Run(context.Background(), eng, RunOptions{
		Dir:       projDir,
		BriefText: "会失败的任务",
	})
	if resFail.ExitCode != 3 || resFail.Status != "failed" || !strings.Contains(resFail.Error, "boom") {
		t.Fatalf("expected exit 3 failed with boom, got %+v", resFail)
	}

	// 3. Timeout -> ExitTimeout.
	slowScript := writeFakeScript(t, binDir, "fake-codex-slow", `sleep 5`)
	t.Setenv("AGYMATE_BACKEND_CODEX_BIN", slowScript)
	resTimeout := NewCLIBackend(BackendCodex).Run(context.Background(), eng, RunOptions{
		Dir:        projDir,
		BriefText:  "会超时的任务",
		TimeoutMin: 0.005, // ~300ms
	})
	if resTimeout.ExitCode != ExitTimeout || resTimeout.Status != "timeout" {
		t.Fatalf("expected timeout (124), got %+v", resTimeout)
	}

	eventsMu.Lock()
	evSnapshot := append([]EventKind(nil), events...)
	eventsMu.Unlock()
	if len(evSnapshot) < 6 {
		t.Fatalf("expected lifecycle events for all 3 runs, got %v", evSnapshot)
	}
}

func TestAPIBackendOpenAICompatToolLoop(t *testing.T) {
	isolateBackendEnv(t)

	projDir := t.TempDir()
	targetFile := filepath.Join(projDir, "hello.txt")
	if err := os.WriteFile(targetFile, []byte("hello world\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var turnCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		turn := turnCount.Add(1)
		w.Header().Set("Content-Type", "application/json")

		if turn == 1 {
			readArgs, _ := json.Marshal(map[string]any{"paths": []string{targetFile}})
			editArgs, _ := json.Marshal(map[string]any{
				"path":        targetFile,
				"target":      "hello world",
				"replacement": "hello agymate",
			})
			resp := map[string]any{
				"choices": []map[string]any{
					{
						"message": map[string]any{
							"role":    "assistant",
							"content": "",
							"tool_calls": []map[string]any{
								{
									"id":   "call_read_1",
									"type": "function",
									"function": map[string]any{
										"name":      "read_files",
										"arguments": string(readArgs),
									},
								},
								{
									"id":   "call_edit_2",
									"type": "function",
									"function": map[string]any{
										"name":      "edit_file",
										"arguments": string(editArgs),
									},
								},
							},
						},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		// Verify tool results from turn 1 were sent back.
		if !strings.Contains(string(body), "hello world") || !strings.Contains(string(body), "已原子应用") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"missing expected tool results in messages"}}`))
			return
		}
		resp := map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"role":    "assistant",
						"content": "已将 hello.txt 更新为 hello agymate。",
					},
				},
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	// Keyless 127.0.0.1 OpenAI-compatible endpoint.
	t.Setenv("AGYMATE_API_BASE_URL", srv.URL)

	eng := NewEngine(EngineConfig{StateDir: t.TempDir()})
	res := NewAPIBackend().Run(context.Background(), eng, RunOptions{
		Dir:       projDir,
		BriefText: "读取并修改 hello.txt",
	})
	if res.ExitCode != ExitOK || res.Status != "done" {
		t.Fatalf("expected done, got %+v", res)
	}
	if turnCount.Load() != 2 {
		t.Fatalf("expected 2 API turns, got %d", turnCount.Load())
	}
	edited, err := os.ReadFile(targetFile)
	if err != nil || strings.TrimSpace(string(edited)) != "hello agymate" {
		t.Fatalf("expected file edited to 'hello agymate', got %q (err=%v)", string(edited), err)
	}
	if done, detail := CheckResultDone(res.ResultPath); !done {
		t.Fatalf("expected result.md with DONE, got %s", detail)
	}
	if !strings.Contains(res.ResultText, "hello agymate") {
		t.Fatalf("unexpected result text: %q", res.ResultText)
	}
}

func TestAPIBackendGeminiRESTToolLoop(t *testing.T) {
	isolateBackendEnv(t)

	projDir := t.TempDir()
	targetFile := filepath.Join(projDir, "note.txt")
	if err := os.WriteFile(targetFile, []byte("status=draft\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var turnCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(r.URL.Path, "/v1beta/models/") || !strings.HasSuffix(r.URL.Path, ":generateContent") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		turn := turnCount.Add(1)
		w.Header().Set("Content-Type", "application/json")

		if turn == 1 {
			resp := map[string]any{
				"candidates": []map[string]any{
					{
						"content": map[string]any{
							"role": "model",
							"parts": []map[string]any{
								{
									"functionCall": map[string]any{
										"name": "edit_file",
										"args": map[string]any{
											"path":        targetFile,
											"target":      "status=draft",
											"replacement": "status=published",
										},
									},
								},
							},
						},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		if !strings.Contains(string(body), "functionResponse") || !strings.Contains(string(body), "已原子应用") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"missing functionResponse"}}`))
			return
		}
		resp := map[string]any{
			"candidates": []map[string]any{
				{
					"content": map[string]any{
						"role": "model",
						"parts": []map[string]any{
							{"text": "Gemini REST 工具闭环完成：note.txt 已发布。"},
						},
					},
				},
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	t.Setenv("GEMINI_API_KEY", "fake-gemini-key")
	t.Setenv("AGYMATE_GEMINI_API_BASE", srv.URL)

	eng := NewEngine(EngineConfig{StateDir: t.TempDir()})
	res := NewAPIBackend().Run(context.Background(), eng, RunOptions{
		Dir:       projDir,
		BriefText: "把 note.txt 状态改成 published",
	})
	if res.ExitCode != ExitOK || res.Status != "done" {
		t.Fatalf("expected done, got %+v", res)
	}
	if turnCount.Load() != 2 {
		t.Fatalf("expected 2 Gemini REST turns, got %d", turnCount.Load())
	}
	edited, err := os.ReadFile(targetFile)
	if err != nil || strings.TrimSpace(string(edited)) != "status=published" {
		t.Fatalf("expected note.txt edited to 'status=published', got %q (err=%v)", string(edited), err)
	}
	if done, detail := CheckResultDone(res.ResultPath); !done {
		t.Fatalf("expected result.md with DONE, got %s", detail)
	}
	if !strings.Contains(res.ResultText, "Gemini REST 工具闭环完成") {
		t.Fatalf("unexpected result text: %q", res.ResultText)
	}
}
