// Command gemini-hub-server is the lightweight local status backend (and optional
// host-daemon/shell-mcp runner) embedded inside GeminiHub.app.
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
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
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
	"github.com/realchendahuang/AgyMate/internal/version"
)

//go:embed ui/*
var uiFS embed.FS

const (
	defaultGitHubRepo = "git-blame-cat/AgyMate"
)

type statusSnapshot struct {
	Timestamp        string                      `json:"timestamp"`
	AppVersion       string                      `json:"appVersion"`
	GoVersion        string                      `json:"goVersion"`
	GeminiApp        geminiAppStatus             `json:"geminiApp"`
	HostDaemon       hostDaemonStatus            `json:"hostDaemon"`
	Security         securityStatus              `json:"security"`
	Guardian         *dock.FleetGuardianSnapshot `json:"guardian"`
	GuardianEmbedded bool                        `json:"guardianEmbedded"`
	MCPMetrics       mcpMetricsSummary           `json:"mcpMetrics"`
	ConvPool         []convPoolItem              `json:"convPool"`
	RecentTask       []convLedgerItem            `json:"recentTasks"`
	LastAX           *axCheckResult              `json:"lastAx,omitempty"`
	Update           *updateInfo                 `json:"update,omitempty"`
}

type geminiAppStatus struct {
	Installed   bool     `json:"installed"`
	Running     bool     `json:"running"`
	PID         int      `json:"pid,omitempty"`
	Version     string   `json:"version,omitempty"`
	BundleID    string   `json:"bundleId,omitempty"`
	HealthPause bool     `json:"healthPaused"`
	RecentRuns  int      `json:"recentRuns"`
	LastError   string   `json:"lastError,omitempty"`
	Folders     []string `json:"connectedFolders,omitempty"`
}

type hostDaemonStatus struct {
	Running     bool   `json:"running"`
	Healthy     bool   `json:"healthy"`
	Embedded    bool   `json:"embedded"`
	PID         int    `json:"pid,omitempty"`
	Addr        string `json:"addr,omitempty"`
	StartedAt   string `json:"startedAt,omitempty"`
	Uptime      string `json:"uptime,omitempty"`
	LaunchAgent bool   `json:"launchAgentInstalled"`
	BinaryPath  string `json:"binaryPath,omitempty"`
	Error       string `json:"error,omitempty"`
}

type securityStatus struct {
	FullDiskAccess string        `json:"fullDiskAccess"` // granted | denied | unknown
	Accessibility  string        `json:"accessibility"`  // granted | denied | unknown
	AppCodesign    codesignBrief `json:"appCodesign"`
	CLICodesign    codesignBrief `json:"cliCodesign"`
}

type codesignBrief struct {
	Path      string `json:"path"`
	Signed    bool   `json:"signed"`
	AdHoc     bool   `json:"adHoc"`
	Authority string `json:"authority,omitempty"`
	ID        string `json:"identifier,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

type mcpToolBreakdown struct {
	Tool       string  `json:"tool"`
	Calls      int     `json:"calls"`
	Errors     int     `json:"errors"`
	AvgMs      float64 `json:"avgMs"`
	TotalBytes int64   `json:"totalBytes"`
}

type mcpRecentCall struct {
	TS         float64 `json:"ts"`
	TimeStr    string  `json:"time"`
	Tool       string  `json:"tool"`
	OK         bool    `json:"ok"`
	DurationMs int64   `json:"durationMs"`
	BytesOut   int64   `json:"bytesOut"`
	Items      int     `json:"items"`
	ErrorKind  string  `json:"errorKind,omitempty"`
}

type mcpMetricsSummary struct {
	WindowHours int                `json:"windowHours"`
	TotalCalls  int                `json:"totalCalls"`
	ErrorCalls  int                `json:"errorCalls"`
	SuccessRate float64            `json:"successRate"`
	AvgMs       float64            `json:"avgMs"`
	ByTool      []mcpToolBreakdown `json:"byTool"`
	Recent      []mcpRecentCall    `json:"recent"`
}

type convPoolItem struct {
	ConvID      string  `json:"convId"`
	MountDir    string  `json:"mountDir"`
	Status      string  `json:"status"`
	Turns       int     `json:"turns"`
	LastOutcome string  `json:"lastOutcome"`
	LastUsed    string  `json:"lastUsed"`
	LastUsedTS  float64 `json:"-"`
}

type convLedgerItem struct {
	ConvID     string `json:"convId"`
	TaskID     string `json:"taskId"`
	Dir        string `json:"dir"`
	Model      string `json:"model"`
	Status     string `json:"status"`
	CreatedAt  string `json:"createdAt"`
	FinishedAt string `json:"finishedAt"`
}

type axCheckResult struct {
	CheckedAt        string   `json:"checkedAt"`
	OK               bool     `json:"ok"`
	Trusted          *bool    `json:"trusted,omitempty"`
	Model            string   `json:"model,omitempty"`
	ConnectedFolders []string `json:"connectedFolders,omitempty"`
	Error            string   `json:"error,omitempty"`
}

type updateInfo struct {
	CheckedAt  string `json:"checkedAt"`
	Current    string `json:"current"`
	Latest     string `json:"latest,omitempty"`
	HasUpdate  bool   `json:"hasUpdate"`
	CanInstall bool   `json:"canInstall"`
	ReleaseURL string `json:"releaseUrl,omitempty"`
	ZipURL     string `json:"zipUrl,omitempty"`
	ZipSHAURL  string `json:"zipShaUrl,omitempty"`
	Error      string `json:"error,omitempty"`
}

type hubApp struct {
	token        string
	appPath      string
	cliPath      string
	dockDir      string
	stateDir     string
	engine       *dock.Engine
	mu           sync.RWMutex
	lastAX       *axCheckResult
	lastUpdate   *updateInfo
	updating     atomic.Bool
	daemonMu     sync.Mutex
	daemonParent context.Context
	daemonCancel context.CancelFunc
	daemonDone   chan struct{}
	guardMu      sync.Mutex
	guardCancel  context.CancelFunc
	guardDone    chan struct{}
	guardGen     uint64
	guardRunning bool
}

func (a *hubApp) stopEmbeddedHostDaemon() {
	a.daemonMu.Lock()
	cancel := a.daemonCancel
	done := a.daemonDone
	a.daemonCancel = nil
	a.daemonDone = nil
	a.daemonMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (a *hubApp) startEmbeddedHostDaemon() {
	// 先等待旧实例完成关停与清理，再拉起新实例，避免同进程重启竞态
	a.stopEmbeddedHostDaemon()

	a.daemonMu.Lock()
	parent := a.daemonParent
	if parent == nil {
		parent = context.Background()
	}
	dctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	a.daemonCancel = cancel
	a.daemonDone = done
	a.daemonMu.Unlock()

	go func() {
		defer close(done)
		if err := dock.ServeHostDaemon(dctx); err != nil && dctx.Err() == nil {
			fmt.Fprintf(os.Stderr, "embedded host-daemon error: %v\n", err)
		}
	}()
}

func resolveBundledAXHelperPath(cliPath string) string {
	if selfExe, err := os.Executable(); err == nil {
		cand := filepath.Join(filepath.Dir(selfExe), "gemini-ax-helper")
		if st, serr := os.Stat(cand); serr == nil && !st.IsDir() {
			return cand
		}
	}
	if cliPath != "" {
		cand := filepath.Join(filepath.Dir(cliPath), "gemini-ax-helper")
		if st, serr := os.Stat(cand); serr == nil && !st.IsDir() {
			return cand
		}
	}
	return ""
}

func (a *hubApp) resolveAXHelperPath() string {
	return resolveBundledAXHelperPath(a.cliPath)
}

func (a *hubApp) isEmbeddedGuardianRunning() bool {
	a.guardMu.Lock()
	defer a.guardMu.Unlock()
	return a.guardRunning
}

func (a *hubApp) stopEmbeddedGuardian() {
	a.guardMu.Lock()
	cancel := a.guardCancel
	done := a.guardDone
	a.guardCancel = nil
	a.guardDone = nil
	a.guardRunning = false
	a.guardMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (a *hubApp) startEmbeddedGuardian() error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("内置 Guardian 仅支持 macOS")
	}
	if a.resolveAXHelperPath() == "" {
		return fmt.Errorf("未找到内置 gemini-ax-helper 可执行文件")
	}
	// 卸载遗留的独立 LaunchAgent，避免双 guardian 竞争锁与 TCC 权限分裂
	_ = dock.UninstallGuardianLaunchAgent()

	a.stopEmbeddedGuardian()

	parent := a.daemonParent
	if parent == nil {
		parent = context.Background()
	}
	gctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	a.guardMu.Lock()
	a.guardGen++
	myGen := a.guardGen
	a.guardCancel = cancel
	a.guardDone = done
	a.guardRunning = true
	a.guardMu.Unlock()

	// 直接复用 dock.Engine.RunGuardianDaemon，统一遵循 ResolveEffectiveGuardianPolicy 的 fail-closed 校验与退避重启
	go func() {
		defer func() {
			a.guardMu.Lock()
			if a.guardGen == myGen {
				a.guardRunning = false
			}
			a.guardMu.Unlock()
			close(done)
		}()
		if err := a.engine.RunGuardianDaemon(gctx, 2*time.Second, "", ""); err != nil && gctx.Err() == nil {
			fmt.Fprintf(os.Stderr, "embedded guardian error: %v\n", err)
		}
	}()
	return nil
}

func main() {
	// 当通过同目录软链 gemini-shell-mcp 启动时，直接进入 stdio MCP 模式（零额外启动壳）
	if filepath.Base(os.Args[0]) == "gemini-shell-mcp" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		srv := dock.NewShellMCPServer()
		if err := srv.ServeStdio(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "shell-mcp error: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "host-daemon":
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			if err := dock.ServeHostDaemon(ctx); err != nil {
				fmt.Fprintf(os.Stderr, "host-daemon error: %v\n", err)
				os.Exit(1)
			}
			return
		case "shell-mcp":
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			srv := dock.NewShellMCPServer()
			if err := srv.ServeStdio(ctx); err != nil {
				fmt.Fprintf(os.Stderr, "shell-mcp error: %v\n", err)
				os.Exit(1)
			}
			return
		case "version":
			fmt.Println(version.Full())
			return
		}
	}

	addrFlag := flag.String("addr", "127.0.0.1:0", "listen address")
	tokenFlag := flag.String("token", "", "optional auth token (random if empty)")
	appPathFlag := flag.String("app-path", "", "path to enclosing GeminiHub.app bundle")
	readyFileFlag := flag.String("ready-file", "", "optional file path to write JSON {addr,token,url}")
	flag.Parse()

	token := strings.TrimSpace(*tokenFlag)
	if token == "" {
		b := make([]byte, 24)
		_, _ = rand.Read(b)
		token = hex.EncodeToString(b)
	}

	stateDir := dock.DefaultStateDir("")
	dockDir := filepath.Dir(stateDir)
	cliPath := config.ResolveCLIBinary("", "")

	appPath := strings.TrimSpace(*appPathFlag)
	if appPath == "" {
		if exe, err := os.Executable(); err == nil {
			// .../GeminiHub.app/Contents/MacOS/gemini-hub-server -> .../GeminiHub.app
			cand := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
			if strings.HasSuffix(cand, ".app") {
				appPath = cand
			} else {
				appPath = exe
			}
		}
	}

	app := &hubApp{
		token:    token,
		appPath:  appPath,
		cliPath:  cliPath,
		dockDir:  dockDir,
		stateDir: stateDir,
		engine: dock.NewEngine(dock.EngineConfig{
			StateDir:  stateDir,
			HelperBin: resolveBundledAXHelperPath(cliPath),
		}),
	}

	ln, err := net.Listen("tcp", *addrFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "listen %s failed: %v\n", *addrFlag, err)
		os.Exit(1)
	}
	defer ln.Close()

	actualAddr := ln.Addr().String()
	pageURL := fmt.Sprintf("http://%s/?token=%s", actualAddr, token)

	if rf := strings.TrimSpace(*readyFileFlag); rf != nilString {
		if rf != "" {
			payload, _ := json.Marshal(map[string]any{
				"addr":  actualAddr,
				"token": token,
				"url":   pageURL,
				"pid":   os.Getpid(),
			})
			_ = os.WriteFile(rf, payload, 0o600)
		}
	}
	// Also emit one structured ready line on stdout for Swift launcher.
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

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(os.Stderr, "http serve error: %v\n", err)
		os.Exit(1)
	}
	// 等待内置 guardian 与 host-daemon 完成子进程终止、锁释放与状态文件清理后再退出
	app.stopEmbeddedGuardian()
	app.stopEmbeddedHostDaemon()
}

const nilString = ""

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
	if a.daemonParent != nil {
		a.startEmbeddedHostDaemon()
		time.Sleep(150 * time.Millisecond)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mode": "embedded", "pid": os.Getpid()})
		return
	}
	if runtime.GOOS != "darwin" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "仅支持 macOS"})
		return
	}
	svc := fmt.Sprintf("gui/%d/%s", os.Getuid(), dock.HostDaemonLaunchAgentLabel())
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "launchctl", "kickstart", "-k", svc).CombinedOutput()
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": strings.TrimSpace(string(out)) + " " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "service": svc})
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
		// 短暂等待 guardian 退出并清理 guardian.json，避免前端立刻读到旧 PID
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
	refreshed, failed := dock.RefreshAllMCPToolCaches(r.Context())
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

func (a *hubApp) collectStatus(ctx context.Context) statusSnapshot {
	a.mu.RLock()
	lastAX := a.lastAX
	lastUp := a.lastUpdate
	a.mu.RUnlock()

	gem := collectGeminiAppStatus(a.stateDir, lastAX)
	hd := collectHostDaemonStatus(ctx, a.cliPath)
	sec := collectSecurityStatus(a.appPath, a.cliPath, lastAX)
	guard := dock.GuardianStatusSnapshot()
	metrics := collectMCPMetrics(filepath.Join(a.stateDir, "mcp_tool_metrics.jsonl"), 24)
	pool := collectConvPool(filepath.Join(a.stateDir, "conv_pool.json"))
	tasks := collectRecentLedger(filepath.Join(a.stateDir, "conv_ledger.jsonl"), 25)

	return statusSnapshot{
		Timestamp:        time.Now().Format("15:04:05"),
		AppVersion:       version.Version,
		GoVersion:        runtime.Version(),
		GeminiApp:        gem,
		HostDaemon:       hd,
		Security:         sec,
		Guardian:         guard,
		GuardianEmbedded: a.isEmbeddedGuardianRunning(),
		MCPMetrics:       metrics,
		ConvPool:         pool,
		RecentTask:       tasks,
		LastAX:           lastAX,
		Update:           lastUp,
	}
}

func collectGeminiAppStatus(stateDir string, lastAX *axCheckResult) geminiAppStatus {
	st := geminiAppStatus{}
	if _, err := os.Stat("/Applications/Gemini.app"); err == nil {
		st.Installed = true
		if out, err := exec.Command("defaults", "read", "/Applications/Gemini.app/Contents/Info", "CFBundleShortVersionString").Output(); err == nil {
			st.Version = strings.TrimSpace(string(out))
		}
		if out, err := exec.Command("defaults", "read", "/Applications/Gemini.app/Contents/Info", "CFBundleIdentifier").Output(); err == nil {
			st.BundleID = strings.TrimSpace(string(out))
		}
	}
	if out, err := exec.Command("pgrep", "-x", "Gemini").Output(); err == nil {
		lines := strings.Fields(strings.TrimSpace(string(out)))
		if len(lines) > 0 {
			st.Running = true
			if pid, perr := strconv.Atoi(lines[0]); perr == nil {
				st.PID = pid
			}
		}
	}
	if raw, err := os.ReadFile(filepath.Join(stateDir, "gemini-app-health.json")); err == nil {
		var h struct {
			Paused bool       `json:"paused"`
			Recent [][]string `json:"recent"`
		}
		if json.Unmarshal(raw, &h) == nil {
			st.HealthPause = h.Paused
			st.RecentRuns = len(h.Recent)
			for i := len(h.Recent) - 1; i >= 0; i-- {
				if len(h.Recent[i]) >= 2 && strings.TrimSpace(h.Recent[i][1]) != "" {
					st.LastError = strings.TrimSpace(h.Recent[i][1])
					break
				}
			}
		}
	}
	if lastAX != nil && len(lastAX.ConnectedFolders) > 0 {
		st.Folders = lastAX.ConnectedFolders
	}
	return st
}

func collectHostDaemonStatus(ctx context.Context, cliPath string) hostDaemonStatus {
	st := hostDaemonStatus{
		BinaryPath: cliPath,
	}
	home := config.HostHomeDir()
	plistPath := filepath.Join(home, "Library", "LaunchAgents", dock.HostDaemonLaunchAgentLabel()+".plist")
	if _, err := os.Stat(plistPath); err == nil {
		st.LaunchAgent = true
	}
	info, healthy := dock.ProbeHostDaemon(ctx)
	if info.PID > 0 {
		st.PID = info.PID
		st.Embedded = info.PID == os.Getpid()
		st.Addr = info.Addr
		st.StartedAt = info.StartedAt
		st.Running = true
		if t, err := time.Parse(time.RFC3339, info.StartedAt); err == nil {
			st.Uptime = formatDurationShort(time.Since(t))
		}
	}
	st.Healthy = healthy
	if !healthy {
		if info.PID == 0 {
			st.Error = "未检测到运行中的 host-daemon"
		} else {
			st.Error = "host-daemon 健康检查未响应"
		}
	}
	return st
}

func collectSecurityStatus(appPath, cliPath string, lastAX *axCheckResult) securityStatus {
	sec := securityStatus{
		FullDiskAccess: probeFullDiskAccess(),
		Accessibility:  "unknown",
		AppCodesign:    inspectCodesign(appPath),
		CLICodesign:    inspectCodesign(cliPath),
	}
	if lastAX != nil && lastAX.Trusted != nil {
		if *lastAX.Trusted {
			sec.Accessibility = "granted"
		} else {
			sec.Accessibility = "denied"
		}
	}
	return sec
}

// probeFullDiskAccess checks whether this process can read a TCC-FDA-protected path
// without triggering any user-facing permission prompt.
func probeFullDiskAccess() string {
	if runtime.GOOS != "darwin" {
		return "unknown"
	}
	home := config.HostHomeDir()
	// Probe standard macOS Full Disk Access protected paths (silently returns EPERM
	// when FDA is missing and never pops a user-facing TCC prompt).
	candidates := []struct {
		path  string
		isDir bool
	}{
		{"/Library/Application Support/com.apple.TCC/TCC.db", false},
		{filepath.Join(home, "Library", "Safari"), true},
		{filepath.Join(home, "Library", "Messages"), true},
	}
	sawDenied := false
	for _, c := range candidates {
		if c.isDir {
			if _, err := os.ReadDir(c.path); err == nil {
				return "granted"
			} else if os.IsPermission(err) {
				sawDenied = true
			}
		} else {
			if f, err := os.Open(c.path); err == nil {
				_ = f.Close()
				return "granted"
			} else if os.IsPermission(err) {
				sawDenied = true
			}
		}
	}
	if sawDenied {
		return "denied"
	}
	return "unknown"
}

func inspectCodesign(target string) codesignBrief {
	b := codesignBrief{Path: target}
	if strings.TrimSpace(target) == "" {
		b.Detail = "未找到路径"
		return b
	}
	if _, err := os.Stat(target); err != nil {
		b.Detail = "文件不存在"
		return b
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "codesign", "-dvv", target).CombinedOutput()
	text := string(out)
	if err != nil {
		b.Detail = "未签名或签名损坏"
		return b
	}
	b.Signed = true
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "Identifier="):
			b.ID = strings.TrimPrefix(line, "Identifier=")
		case strings.HasPrefix(line, "Signature="):
			if strings.EqualFold(strings.TrimPrefix(line, "Signature="), "adhoc") {
				b.AdHoc = true
			}
		case strings.HasPrefix(line, "Authority=") && b.Authority == "":
			b.Authority = strings.TrimPrefix(line, "Authority=")
		}
	}
	if b.AdHoc {
		b.Detail = "ad-hoc（重编后 TCC 授权会失效）"
	} else if b.Authority != "" {
		b.Detail = "固定证书签名（跨更新保留 TCC 权限）"
	}
	return b
}

func collectMCPMetrics(path string, windowHours int) mcpMetricsSummary {
	summary := mcpMetricsSummary{WindowHours: windowHours}
	f, err := os.Open(path)
	if err != nil {
		return summary
	}
	defer f.Close()

	cutoff := float64(time.Now().Add(-time.Duration(windowHours) * time.Hour).Unix())
	type agg struct {
		calls   int
		errs    int
		totalMs int64
		bytes   int64
	}
	byTool := map[string]*agg{}
	var recent []mcpRecentCall
	var totalMs int64

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var rec struct {
			TS         float64 `json:"ts"`
			Tool       string  `json:"tool"`
			OK         bool    `json:"ok"`
			DurationMs int64   `json:"duration_ms"`
			BytesOut   int64   `json:"bytes_out"`
			Items      int     `json:"items"`
			ErrorKind  string  `json:"error_kind"`
		}
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue
		}
		call := mcpRecentCall{
			TS:         rec.TS,
			TimeStr:    time.Unix(int64(rec.TS), 0).Format("15:04:05"),
			Tool:       rec.Tool,
			OK:         rec.OK,
			DurationMs: rec.DurationMs,
			BytesOut:   rec.BytesOut,
			Items:      rec.Items,
			ErrorKind:  rec.ErrorKind,
		}
		recent = append(recent, call)
		if len(recent) > 25 {
			recent = recent[len(recent)-25:]
		}
		if rec.TS < cutoff {
			continue
		}
		summary.TotalCalls++
		totalMs += rec.DurationMs
		if !rec.OK {
			summary.ErrorCalls++
		}
		a := byTool[rec.Tool]
		if a == nil {
			a = &agg{}
			byTool[rec.Tool] = a
		}
		a.calls++
		if !rec.OK {
			a.errs++
		}
		a.totalMs += rec.DurationMs
		a.bytes += rec.BytesOut
	}

	if summary.TotalCalls > 0 {
		summary.SuccessRate = float64(summary.TotalCalls-summary.ErrorCalls) * 100.0 / float64(summary.TotalCalls)
		summary.AvgMs = float64(totalMs) / float64(summary.TotalCalls)
	}
	for tool, a := range byTool {
		avg := 0.0
		if a.calls > 0 {
			avg = float64(a.totalMs) / float64(a.calls)
		}
		summary.ByTool = append(summary.ByTool, mcpToolBreakdown{
			Tool:       tool,
			Calls:      a.calls,
			Errors:     a.errs,
			AvgMs:      avg,
			TotalBytes: a.bytes,
		})
	}
	sort.Slice(summary.ByTool, func(i, j int) bool { return summary.ByTool[i].Calls > summary.ByTool[j].Calls })
	// Reverse recent so newest is first.
	for i, j := 0, len(recent)-1; i < j; i, j = i+1, j-1 {
		recent[i], recent[j] = recent[j], recent[i]
	}
	summary.Recent = recent
	return summary
}

func collectConvPool(path string) []convPoolItem {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc struct {
		Conversations map[string]struct {
			MountDir    string  `json:"mount_dir"`
			Status      string  `json:"status"`
			Turns       int     `json:"turns"`
			LastUsedTS  float64 `json:"last_used_ts"`
			LastOutcome string  `json:"last_outcome"`
		} `json:"conversations"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	var out []convPoolItem
	for id, v := range doc.Conversations {
		lastStr := ""
		if v.LastUsedTS > 0 {
			lastStr = time.Unix(int64(v.LastUsedTS), 0).Format("01-02 15:04")
		}
		out = append(out, convPoolItem{
			ConvID:      id,
			MountDir:    v.MountDir,
			Status:      v.Status,
			Turns:       v.Turns,
			LastOutcome: v.LastOutcome,
			LastUsed:    lastStr,
			LastUsedTS:  v.LastUsedTS,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastUsedTS > out[j].LastUsedTS })
	return out
}

func collectRecentLedger(path string, limit int) []convLedgerItem {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	// Deduplicate by task_id keeping latest status line.
	byTask := map[string]convLedgerItem{}
	var order []string
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var raw struct {
			ConvID     string `json:"conv_id"`
			TaskID     string `json:"task_id"`
			Dir        string `json:"dir"`
			Model      string `json:"model"`
			Status     string `json:"status"`
			CreatedAt  string `json:"created_at"`
			FinishedAt string `json:"finished_at"`
		}
		if json.Unmarshal([]byte(line), &raw) != nil {
			continue
		}
		key := raw.TaskID
		if key == "" {
			key = raw.ConvID + "@" + raw.CreatedAt
		}
		if _, exists := byTask[key]; !exists {
			order = append(order, key)
		}
		byTask[key] = convLedgerItem{
			ConvID:     raw.ConvID,
			TaskID:     raw.TaskID,
			Dir:        raw.Dir,
			Model:      raw.Model,
			Status:     raw.Status,
			CreatedAt:  raw.CreatedAt,
			FinishedAt: raw.FinishedAt,
		}
	}
	var out []convLedgerItem
	for i := len(order) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, byTask[order[i]])
	}
	return out
}

func (a *hubApp) refreshUpdateAsync() {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	info := a.fetchLatestRelease(ctx)
	a.mu.Lock()
	a.lastUpdate = info
	a.mu.Unlock()
}

// compareSemver 按数字段比较两个主.次.修订版本号（v1 > v2 返回 1，相等返回 0，小于返回 -1）。
func compareSemver(v1, v2 string) int {
	parse := func(raw string) []int {
		core := strings.TrimPrefix(strings.TrimSpace(raw), "v")
		if idx := strings.IndexAny(core, "+-"); idx >= 0 {
			core = core[:idx]
		}
		parts := strings.Split(core, ".")
		out := make([]int, len(parts))
		for i, p := range parts {
			n, _ := strconv.Atoi(p)
			out[i] = n
		}
		return out
	}
	a, b := parse(v1), parse(v2)
	n := len(a)
	if len(b) > n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		ai, bi := 0, 0
		if i < len(a) {
			ai = a[i]
		}
		if i < len(b) {
			bi = b[i]
		}
		if ai > bi {
			return 1
		}
		if ai < bi {
			return -1
		}
	}
	return 0
}

func (a *hubApp) fetchLatestRelease(ctx context.Context) *updateInfo {
	repo := strings.TrimSpace(os.Getenv("GEMINI_HUB_GITHUB_REPO"))
	if repo == "" {
		repo = defaultGitHubRepo
	}
	info := &updateInfo{
		CheckedAt: time.Now().Format("15:04:05"),
		Current:   version.Version,
	}
	// 查询近 10 条 Release 并严格筛选 gemini-hub-v* 正式版，避免与同仓 v* CLI Release 混淆或误降级
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/"+repo+"/releases?per_page=10", nil)
	if err != nil {
		info.Error = err.Error()
		return info
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Gemini-Hub/"+version.Version)
	resp, err := (&http.Client{Timeout: 6 * time.Second}).Do(req)
	if err != nil {
		info.Error = "无法连接 GitHub"
		return info
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		info.Error = fmt.Sprintf("GitHub HTTP %d", resp.StatusCode)
		return info
	}
	type ghRelease struct {
		TagName    string `json:"tag_name"`
		HTMLURL    string `json:"html_url"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	var releases []ghRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 512*1024)).Decode(&releases); err != nil {
		info.Error = err.Error()
		return info
	}
	var matched *ghRelease
	for i := range releases {
		r := &releases[i]
		if r.Draft || r.Prerelease {
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(r.TagName), "gemini-hub-v") {
			matched = r
			break
		}
	}
	if matched == nil {
		info.Error = "未找到 Gemini Hub 正式发布记录"
		return info
	}
	latest := strings.TrimPrefix(strings.TrimSpace(matched.TagName), "gemini-hub-v")
	info.Latest = latest
	info.ReleaseURL = matched.HTMLURL
	archSuffix := "macos-arm64.zip"
	if runtime.GOARCH == "amd64" {
		archSuffix = "macos-x64.zip"
	}
	for _, asset := range matched.Assets {
		name := strings.TrimSpace(asset.Name)
		if strings.HasSuffix(name, archSuffix) {
			info.ZipURL = asset.BrowserDownloadURL
		} else if strings.HasSuffix(name, archSuffix+".sha256") {
			info.ZipSHAURL = asset.BrowserDownloadURL
		}
	}
	if latest != "" && compareSemver(latest, version.Version) > 0 {
		info.HasUpdate = true
		// 必须同时具备压缩包与 .sha256 校验文件才允许一键安装，杜绝跳过完整性校验
		info.CanInstall = runtime.GOOS == "darwin" && info.ZipURL != "" && info.ZipSHAURL != "" && strings.HasSuffix(a.appPath, ".app")
	}
	return info
}

func (a *hubApp) handleApplyUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if runtime.GOOS != "darwin" || !strings.HasSuffix(a.appPath, ".app") {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "仅支持在 macOS GeminiHub.app 内执行一键热更新"})
		return
	}
	if !a.updating.CompareAndSwap(false, true) {
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "更新任务正在进行中，请勿重复点击"})
		return
	}
	defer a.updating.Store(false)
	info := a.fetchLatestRelease(r.Context())
	a.mu.Lock()
	a.lastUpdate = info
	a.mu.Unlock()
	if !info.HasUpdate || info.ZipURL == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "未找到可安装的更新包"})
		return
	}

	tmpDir, err := os.MkdirTemp("", "gemini-hub-update-*")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	defer os.RemoveAll(tmpDir)

	zipPath := filepath.Join(tmpDir, "update.zip")
	if err := downloadFile(r.Context(), info.ZipURL, zipPath); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "下载更新包失败：" + err.Error()})
		return
	}
	// 若 Release 提供 .sha256 则强制校验完整性（下载或解析失败一律拒绝安装，避免静默跳过校验）
	if info.ZipSHAURL != "" {
		shaPath := filepath.Join(tmpDir, "update.zip.sha256")
		if err := downloadFile(r.Context(), info.ZipSHAURL, shaPath); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "下载更新包校验文件失败：" + err.Error()})
			return
		}
		raw, rerr := os.ReadFile(shaPath)
		if rerr != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "读取更新包校验文件失败：" + rerr.Error()})
			return
		}
		fields := strings.Fields(string(raw))
		if len(fields) == 0 {
			writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "更新包校验文件内容为空，已取消安装"})
			return
		}
		want := strings.ToLower(strings.TrimSpace(fields[0]))
		got, herr := fileSHA256Hex(zipPath)
		if herr != nil || got != want {
			writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "更新包 SHA-256 校验失败，已取消安装"})
			return
		}
	}

	extractDir := filepath.Join(tmpDir, "extracted")
	if out, err := exec.CommandContext(r.Context(), "ditto", "-x", "-k", zipPath, extractDir).CombinedOutput(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "解压更新包失败：" + strings.TrimSpace(string(out))})
		return
	}
	newApp := findExtractedApp(extractDir)
	if newApp == "" {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "更新包内未找到 .app"})
		return
	}

	// 严格校验签名与证书 Authority 一致，避免覆盖升级丢失 TCC 授权
	if out, err := exec.CommandContext(r.Context(), "codesign", "--verify", "--deep", "--strict", newApp).CombinedOutput(); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "更新包签名校验失败：" + strings.TrimSpace(string(out))})
		return
	}
	curSign := inspectCodesign(a.appPath)
	newSign := inspectCodesign(newApp)
	if curSign.Signed && !curSign.AdHoc && curSign.Authority != "" {
		if newSign.AdHoc || newSign.Authority != curSign.Authority {
			writeJSON(w, http.StatusBadGateway, map[string]any{
				"ok":    false,
				"error": fmt.Sprintf("签名证书不一致（当前 %q，更新包 %q），已拒绝覆盖以保护系统权限", curSign.Authority, newSign.Authority),
			})
			return
		}
	}

	parentDir := filepath.Dir(a.appPath)
	stageApp := filepath.Join(parentDir, fmt.Sprintf(".%s.new.%d", filepath.Base(a.appPath), os.Getpid()))
	oldApp := filepath.Join(parentDir, fmt.Sprintf(".%s.old.%d", filepath.Base(a.appPath), os.Getpid()))
	_ = os.RemoveAll(stageApp)
	_ = os.RemoveAll(oldApp)
	if out, err := exec.CommandContext(r.Context(), "ditto", newApp, stageApp).CombinedOutput(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "暂存更新包失败：" + strings.TrimSpace(string(out))})
		return
	}
	_ = exec.CommandContext(r.Context(), "xattr", "-cr", stageApp).Run()
	if err := os.Rename(a.appPath, oldApp); err != nil {
		_ = os.RemoveAll(stageApp)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "替换旧版本失败：" + err.Error()})
		return
	}
	if err := os.Rename(stageApp, a.appPath); err != nil {
		_ = os.Rename(oldApp, a.appPath)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "写入新版本失败：" + err.Error()})
		return
	}
	_ = os.RemoveAll(oldApp)

	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": info.Latest, "appPath": a.appPath})

	// 异步向父进程（Gemini Hub）发送 SIGTERM 触发优雅退出，等待旧进程完全释放 guardian.lock 后再拉起新版
	appPath := a.appPath
	parentPID := os.Getppid()
	go func() {
		time.Sleep(400 * time.Millisecond)
		relaunchScript := `kill -TERM "$1" 2>/dev/null || true; i=0; while [ "$i" -lt 50 ] && kill -0 "$1" 2>/dev/null; do sleep 0.1; i=$((i + 1)); done; open "$2"`
		cmd := exec.Command("nohup", "sh", "-c", relaunchScript, "_", strconv.Itoa(parentPID), appPath)
		cmd.Stdin = nil
		cmd.Stdout = nil
		cmd.Stderr = nil
		_ = cmd.Start()
	}()
}

func downloadFile(ctx context.Context, rawURL, dst string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Gemini-Hub/"+version.Version)
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(f, io.LimitReader(resp.Body, 128<<20))
	return err
}

func fileSHA256Hex(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func findExtractedApp(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if e.IsDir() && strings.HasSuffix(e.Name(), ".app") {
			return filepath.Join(dir, e.Name())
		}
	}
	return ""
}

func formatDurationShort(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	mins := int(d.Minutes()) % 60
	if days > 0 {
		return fmt.Sprintf("%d天 %d小时", days, hours)
	}
	if hours > 0 {
		return fmt.Sprintf("%d小时 %d分", hours, mins)
	}
	return fmt.Sprintf("%d分钟", mins)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
