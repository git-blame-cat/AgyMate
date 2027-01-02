package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/realchendahuang/AgyMate/internal/dock"
	"github.com/realchendahuang/AgyMate/internal/version"
)

//go:embed ui/*
var uiFS embed.FS

func runHubServer(args []string) {
	fsFlags := flag.NewFlagSet("gemini-hub", flag.ExitOnError)
	addrFlag := fsFlags.String("addr", "127.0.0.1:0", "listen address")
	tokenFlag := fsFlags.String("token", "", "optional auth token (random if empty)")
	appPathFlag := fsFlags.String("app-path", "", "path to enclosing GeminiHub.app bundle")
	readyFileFlag := fsFlags.String("ready-file", "", "optional file path to write JSON {addr,token,url}")
	_ = fsFlags.Parse(args)

	token := strings.TrimSpace(*tokenFlag)
	if token == "" {
		b := make([]byte, 24)
		_, _ = rand.Read(b)
		token = hex.EncodeToString(b)
	}

	stateDir := dock.DefaultStateDir("")
	dockDir := dock.DefaultDataDir()
	cliPath := dock.ResolveHubBinary("")

	appPath := strings.TrimSpace(*appPathFlag)
	if appPath == "" {
		if exe, err := os.Executable(); err == nil {
			// .../GeminiHub.app/Contents/MacOS/gemini-hub -> .../GeminiHub.app
			cand := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
			if strings.HasSuffix(cand, ".app") {
				appPath = cand
			} else {
				appPath = exe
			}
		}
	}

	app := &hubApp{
		token:       token,
		appPath:     appPath,
		cliPath:     cliPath,
		dockDir:     dockDir,
		stateDir:    stateDir,
		engine:      newDockEngine(),
		shellSrv:    dock.NewHostDaemonShellMCPServer(),
		appCodesign: inspectCodesign(appPath),
		cliCodesign: inspectCodesign(cliPath),
	}

	ln, err := net.Listen("tcp", *addrFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "listen %s failed: %v\n", *addrFlag, err)
		os.Exit(1)
	}
	defer ln.Close()

	actualAddr := ln.Addr().String()
	pageURL := fmt.Sprintf("http://%s/?token=%s", actualAddr, token)

	if rf := strings.TrimSpace(*readyFileFlag); rf != "" {
		payload, _ := json.Marshal(map[string]any{
			"addr":  actualAddr,
			"token": token,
			"url":   pageURL,
			"pid":   os.Getpid(),
		})
		_ = os.WriteFile(rf, payload, 0o600)
	}
	// 输出单行 ready JSON 供 Swift 启动器读取
	readyLine, _ := json.Marshal(map[string]any{
		"ready": true,
		"addr":  actualAddr,
		"token": token,
		"url":   pageURL,
		"pid":   os.Getpid(),
	})
	fmt.Println(string(readyLine))
	// Swift 启动器读完单行 readyLine 后即释放读端管道，后续将 Go 侧 stdout 切至黑洞，防止子进程继承断管触发 SIGPIPE
	if devNull, derr := os.OpenFile(os.DevNull, os.O_WRONLY, 0); derr == nil {
		os.Stdout = devNull
	}

	go app.refreshUpdateAsync()

	uiSub, err := fs.Sub(uiFS, "ui")
	if err != nil {
		fmt.Fprintf(os.Stderr, "embed ui error: %v\n", err)
		os.Exit(1)
	}

	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.FS(uiSub)))
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "pid": os.Getpid(), "version": version.Version})
	})
	mux.HandleFunc("/api/health", app.requireAuth(app.handleTrayHealth))
	mux.HandleFunc("/api/status", app.requireAuth(app.handleStatus))
	mux.HandleFunc("/api/action/check-ax", app.requireAuth(app.handleCheckAX))
	mux.HandleFunc("/api/action/restart-daemon", app.requireAuth(app.handleRestartDaemon))
	mux.HandleFunc("/api/action/open-settings", app.requireAuth(app.handleOpenSettings))
	mux.HandleFunc("/api/action/open-logs", app.requireAuth(app.handleOpenLogs))
	mux.HandleFunc("/api/action/guardian-mode", app.requireAuth(app.handleGuardianMode))
	mux.HandleFunc("/api/action/guardian-toggle", app.requireAuth(app.handleGuardianToggle))
	mux.HandleFunc("/api/action/guardian-prefill", app.requireAuth(app.handleGuardianPrefill))
	mux.HandleFunc("/api/action/refresh-mcp-cache", app.requireAuth(app.handleRefreshMCPCache))
	mux.HandleFunc("/api/action/gc", app.requireAuth(app.handleGC))
	mux.HandleFunc("/api/action/check-update", app.requireAuth(app.handleCheckUpdate))
	mux.HandleFunc("/api/action/update", app.requireAuth(app.handleApplyUpdate))

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// 在 GeminiHub.app 进程树内直接内置启动 host-daemon 与 guardian，统一继承 io.geminihub.app 签名与 TCC 权限
	app.daemonParent = ctx
	app.startEmbeddedHostDaemon()
	if runtime.GOOS == "darwin" && app.resolveAXHelperPath() != "" {
		if err := app.startEmbeddedGuardian(); err != nil {
			fmt.Fprintf(os.Stderr, "auto start embedded guardian skipped: %v\n", err)
		}
	}

	// 收到退出信号后并行停 HTTP 服务与内置守护，保证在 2s 内释放锁与状态文件
	var stopOnce sync.Once
	stopDone := make(chan struct{})
	go func() {
		<-ctx.Done()
		stopOnce.Do(func() {
			defer close(stopDone)
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				_ = srv.Shutdown(shutCtx)
			}()
			go func() {
				defer wg.Done()
				app.stopAllEmbedded()
			}()
			wg.Wait()
			// 待 HTTP 请求与内置守护全部收尾后，再统一释放共享 MCP 连接池
			if app.shellSrv != nil {
				app.shellSrv.Close()
			}
		})
	}()

	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(os.Stderr, "http serve error: %v\n", err)
		app.stopAllEmbedded()
		if app.shellSrv != nil {
			app.shellSrv.Close()
		}
		os.Exit(1)
	}
	<-stopDone
}

func (a *hubApp) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		got := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		if got == "" {
			got = strings.TrimSpace(r.URL.Query().Get("token"))
		}
		if len(got) != len(a.token) || subtle.ConstantTimeCompare([]byte(got), []byte(a.token)) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
			return
		}
		next(w, r)
	}
}

// handleTrayHealth 提供给 Swift 菜单栏 15s 定时探活的零子进程轻量接口。
func (a *hubApp) handleTrayHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	_, hdHealthy := dock.ProbeHostDaemon(r.Context())
	pol := dock.ResolveEffectiveGuardianPolicy("")
	var gState struct {
		Trusted *bool `json:"trusted"`
	}
	_ = dock.ReadJSONFile(filepath.Join(a.stateDir, "guardian.json"), &gState)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"hostDaemonHealthy": hdHealthy,
		"fullDiskAccess":    probeFullDiskAccess(),
		"guardianEmbedded":  a.isEmbeddedGuardianRunning(),
		"guardianMode":      pol.EffectiveMode,
		"guardianTrusted":   gState.Trusted,
	})
}

func (a *hubApp) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	snap := a.collectStatus(r.Context())
	writeJSON(w, http.StatusOK, snap)
}

func (a *hubApp) handleCheckAX(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	_, resp := a.engine.Check(r.Context())
	res := &axCheckResult{
		CheckedAt:        time.Now().Format("15:04:05"),
		OK:               resp.OK,
		Trusted:          resp.Trusted,
		Model:            resp.WindowTitle,
		ConnectedFolders: resp.ConnectedFolders,
		Error:            resp.Error,
	}
	a.mu.Lock()
	a.lastAX = res
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ax": res})
}

func (a *hubApp) handleRestartDaemon(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	a.startEmbeddedHostDaemon()
	time.Sleep(150 * time.Millisecond)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mode": "embedded", "pid": os.Getpid()})
}

func (a *hubApp) handleOpenSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Pane string `json:"pane"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req)
	target := "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles"
	switch req.Pane {
	case "accessibility":
		target = "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"
	case "automation":
		target = "x-apple.systempreferences:com.apple.preference.security?Privacy_Automation"
	case "photos":
		target = "x-apple.systempreferences:com.apple.preference.security?Privacy_Photos"
	}
	if err := exec.Command("open", target).Start(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "target": target})
}

func (a *hubApp) handleOpenLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	dir := dock.DefaultLogDir()
	_ = os.MkdirAll(dir, 0o700)
	if err := exec.Command("open", dir).Start(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": dir})
}

func (a *hubApp) handleGuardianMode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Mode string `json:"mode"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	mode := strings.TrimSpace(req.Mode)
	if err := dock.ValidateGuardianMode(mode); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	polBefore := dock.ResolveEffectiveGuardianPolicy("")
	if _, err := dock.SetGuardianMode(mode); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	// 若内置 Guardian 启动时因 pause/fail-closed 被 --mode pause 锁定，恢复自动审批时需原地重启以解除命令行覆盖
	if a.isEmbeddedGuardianRunning() && (polBefore.FailClosed || (polBefore.Exists && !polBefore.AllowAutoApprove)) {
		if err := a.startEmbeddedGuardian(); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "guardian": dock.GuardianStatusSnapshot()})
}

func (a *hubApp) handleGuardianToggle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Enable bool   `json:"enable"`
		Mode   string `json:"mode"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if req.Enable {
		mode := strings.TrimSpace(req.Mode)
		if mode == "" || mode == "pause" {
			mode = "managed"
			// 若当前策略文件处于 pause，开启常驻时同步切回 managed，避免 fail-closed 强制暂停
			if _, err := dock.SetGuardianMode(mode); err != nil {
				writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
				return
			}
		}
		if a.resolveAXHelperPath() != "" {
			if err := a.startEmbeddedGuardian(); err != nil {
				writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
				return
			}
		} else if _, err := dock.InstallGuardianLaunchAgent("4s", mode); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
	} else {
		a.stopEmbeddedGuardian()
		_ = dock.UninstallGuardianLaunchAgent()
		deadline := time.Now().Add(1500 * time.Millisecond)
		for time.Now().Before(deadline) {
			if !dock.GuardianStatusSnapshot().Running {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "guardian": dock.GuardianStatusSnapshot(), "guardianEmbedded": a.isEmbeddedGuardianRunning()})
}

func (a *hubApp) handleGuardianPrefill(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Enabled bool   `json:"enabled"`
		Text    string `json:"text"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if req.Enabled && strings.TrimSpace(req.Text) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "预填前缀不能为空"})
		return
	}
	if _, err := dock.SetGuardianPrefill(req.Enabled, req.Text); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "guardian": dock.GuardianStatusSnapshot()})
}

func (a *hubApp) handleRefreshMCPCache(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	// 直接复用内置 host-daemon 的 ShellMCPServer 与其长连接池（自带互斥防重入）
	refreshed, failed := a.shellSrv.RefreshMCPToolCache(r.Context(), "")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"refreshed": refreshed,
		"failed":    failed,
	})
}

func (a *hubApp) handleGC(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	res, err := a.engine.GCContext(r.Context(), dock.GCOptions{
		MaxAgeHours: 6,
		Keep:        15,
		Sidebar:     false,
		DryRun:      false,
	})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

func (a *hubApp) handleCheckUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	info := a.fetchLatestRelease(r.Context())
	a.mu.Lock()
	a.lastUpdate = info
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "update": info})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
