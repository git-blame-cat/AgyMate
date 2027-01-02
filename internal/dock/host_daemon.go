package dock

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	hostDaemonFilename      = "host-daemon.json"
	hostDaemonLabel         = "io.agymate.host-daemon"
	hostDaemonDialTimeout   = 500 * time.Millisecond
	hostDaemonCallTimeout   = 630 * time.Second
	hostDaemonHealthTimeout = 1500 * time.Millisecond
)

// HostDaemonInfo records the loopback address and bearer token of the unsandboxed host daemon.
type HostDaemonInfo struct {
	Addr      string `json:"addr"`
	Token     string `json:"token"`
	PID       int    `json:"pid"`
	StartedAt string `json:"started_at"`
}

type hostDaemonCallRequest struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

type hostDaemonCallResponse struct {
	ToolMetric string `json:"tool_metric"`
	Text       string `json:"text"`
	IsError    bool   `json:"is_error"`
	ErrorKind  string `json:"error_kind,omitempty"`
	Items      int    `json:"items,omitempty"`
	Unknown    bool   `json:"unknown,omitempty"`
}

// HostDaemonInfoPath returns <DefaultDataDir>/host-daemon.json.
func HostDaemonInfoPath() string {
	return filepath.Join(DefaultDataDir(), hostDaemonFilename)
}

// HostDaemonLaunchAgentLabel returns the macOS LaunchAgent label for the host daemon.
func HostDaemonLaunchAgentLabel() string {
	return hostDaemonLabel
}

// UninstallHostDaemonLaunchAgent removes any leftover standalone host-daemon LaunchAgent
// so embedded host-daemon inside GeminiHub.app never races against a duplicate process.
func UninstallHostDaemonLaunchAgent() error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	home := hostHome()
	if home == "" {
		return nil
	}
	plistPath := filepath.Join(home, "Library", "LaunchAgents", hostDaemonLabel+".plist")
	if _, err := os.Stat(plistPath); os.IsNotExist(err) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = exec.CommandContext(ctx, "launchctl", "bootout", fmt.Sprintf("gui/%d/%s", os.Getuid(), hostDaemonLabel)).Run()
	cancel()
	if err := os.Remove(plistPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// ReadHostDaemonInfo loads the active host daemon endpoint and token from disk.
func ReadHostDaemonInfo() (HostDaemonInfo, error) {
	raw, err := os.ReadFile(HostDaemonInfoPath())
	if err != nil {
		return HostDaemonInfo{}, err
	}
	var info HostDaemonInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return HostDaemonInfo{}, err
	}
	info.Addr = strings.TrimSpace(info.Addr)
	info.Token = strings.TrimSpace(info.Token)
	if info.Addr == "" || info.Token == "" {
		return HostDaemonInfo{}, errors.New("invalid host-daemon.json")
	}
	return info, nil
}

// ProbeHostDaemon verifies that the local unsandboxed host daemon is alive and authenticated.
func ProbeHostDaemon(ctx context.Context) (HostDaemonInfo, bool) {
	info, err := ReadHostDaemonInfo()
	if err != nil {
		return HostDaemonInfo{}, false
	}
	reqCtx, cancel := context.WithTimeout(ctx, hostDaemonHealthTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "http://"+info.Addr+"/health", nil)
	if err != nil {
		return info, false
	}
	req.Header.Set("Authorization", "Bearer "+info.Token)
	resp, err := hostDaemonHTTPClient(hostDaemonHealthTimeout).Do(req)
	if err != nil {
		return info, false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return info, resp.StatusCode == http.StatusOK
}

// ServeHostDaemon runs the unsandboxed local HTTP tool execution daemon on 127.0.0.1.
// Sandboxed Gemini.app gemini-shell-mcp instances forward tools/call here so host_exec
// and mcp_call execute with full macOS user-session privileges (Keychain, certs, gh, git).
func ServeHostDaemon(ctx context.Context) error {
	return ServeHostDaemonWithServer(ctx, nil)
}

// ServeHostDaemonWithServer runs the local host daemon backed by the supplied ShellMCPServer
// (or creates and owns a dedicated instance when srvLogic is nil) so embedded callers can
// reuse the same live MCP bridge connection pool for cache refresh.
func ServeHostDaemonWithServer(ctx context.Context, srvLogic *ShellMCPServer) error {
	if ctx == nil {
		ctx = context.Background()
	}
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return fmt.Errorf("生成守护随机令牌失败：%w", err)
	}
	token := hex.EncodeToString(tokenBytes)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("监听 127.0.0.1 失败：%w", err)
	}
	defer ln.Close()

	// 宿主机守护内禁用二次代理，直接在本进程执行全部工具并全局复用 MCP 连接池
	ownedSrv := srvLogic == nil
	if ownedSrv {
		srvLogic = NewHostDaemonShellMCPServer()
		defer srvLogic.Close()
	}
	go srvLogic.WarmupMCPToolCache(ctx)

	checkAuth := func(r *http.Request) bool {
		got := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		if len(got) != len(token) {
			return false
		}
		return subtle.ConstantTimeCompare([]byte(got), []byte(token)) == 1
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if !checkAuth(r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "pid": os.Getpid()})
	})
	mux.HandleFunc("/tools/call", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if !checkAuth(r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req hostDaemonCallRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024*1024)).Decode(&req); err != nil {
			http.Error(w, "invalid request: "+err.Error(), http.StatusBadRequest)
			return
		}
		if req.Arguments == nil {
			req.Arguments = map[string]any{}
		}
		metric, outcome, unknown := srvLogic.dispatchTool(r.Context(), req.Name, req.Arguments)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(hostDaemonCallResponse{
			ToolMetric: metric,
			Text:       outcome.Text,
			IsError:    outcome.IsError,
			ErrorKind:  outcome.ErrorKind,
			Items:      outcome.Items,
			Unknown:    unknown,
		})
	})

	info := HostDaemonInfo{
		Addr:      ln.Addr().String(),
		Token:     token,
		PID:       os.Getpid(),
		StartedAt: time.Now().Format(time.RFC3339),
	}
	infoPath := HostDaemonInfoPath()
	rawInfo, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(infoPath), 0o700); err != nil {
		return fmt.Errorf("创建守护状态目录失败：%w", err)
	}
	if err := AtomicWriteFile(infoPath, append(rawInfo, '\n'), 0o600); err != nil {
		return fmt.Errorf("写入 %s 失败：%w", infoPath, err)
	}
	defer func() {
		// 同进程重启时新旧实例 PID 相同，必须同时核对 Token 与 Addr 避免误删新守护配置
		if cur, rerr := ReadHostDaemonInfo(); rerr == nil && cur.PID == info.PID && cur.Token == info.Token && cur.Addr == info.Addr {
			_ = os.Remove(infoPath)
		}
	}()

	httpSrv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		if serr := httpSrv.Serve(ln); serr != nil && !errors.Is(serr, http.ErrServerClosed) {
			errCh <- serr
			return
		}
		errCh <- nil
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutCtx)
		return nil
	case serr := <-errCh:
		return serr
	}
}

// tryForwardToolCallToHostDaemon forwards a tool call to the unsandboxed local host daemon.
// Returns handled=false when the daemon is unavailable so caller seamlessly falls back to local execution.
func tryForwardToolCallToHostDaemon(ctx context.Context, name string, args map[string]any) (string, shellMCPOutcome, bool, bool) {
	info, err := ReadHostDaemonInfo()
	if err != nil {
		if !tryAutoStartGeminiHubApp(ctx) {
			return "", shellMCPOutcome{}, false, false
		}
		info, err = ReadHostDaemonInfo()
		if err != nil {
			return "", shellMCPOutcome{}, false, false
		}
	}
	metric, out, unknown, ok := doForwardToHostDaemon(ctx, info, name, args)
	if ok {
		return metric, out, unknown, true
	}
	// 旧 host-daemon.json 失效时尝试静默拉起 GeminiHub.app 后重试一次
	if tryAutoStartGeminiHubApp(ctx) {
		if fresh, ferr := ReadHostDaemonInfo(); ferr == nil {
			return doForwardToHostDaemon(ctx, fresh, name, args)
		}
	}
	return "", shellMCPOutcome{}, false, false
}

func tryAutoStartGeminiHubApp(ctx context.Context) bool {
	if runtime.GOOS != "darwin" || strings.TrimSpace(os.Getenv("AGYMATE_NO_AUTO_LAUNCH_HUB")) == "1" {
		return false
	}
	appPath := "/Applications/GeminiHub.app"
	if st, err := os.Stat(appPath); err != nil || !st.IsDir() {
		return false
	}
	_ = exec.Command("open", "-g", "-j", appPath, "--args", "--background").Start()
	deadline := time.Now().Add(1800 * time.Millisecond)
	for time.Now().Before(deadline) {
		if ctx != nil && ctx.Err() != nil {
			return false
		}
		if _, ok := ProbeHostDaemon(ctx); ok {
			return true
		}
		time.Sleep(150 * time.Millisecond)
	}
	return false
}

func doForwardToHostDaemon(ctx context.Context, info HostDaemonInfo, name string, args map[string]any) (string, shellMCPOutcome, bool, bool) {
	payload, err := json.Marshal(hostDaemonCallRequest{Name: name, Arguments: args})
	if err != nil {
		return "", shellMCPOutcome{}, false, false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+info.Addr+"/tools/call", bytes.NewReader(payload))
	if err != nil {
		return "", shellMCPOutcome{}, false, false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+info.Token)

	resp, err := hostDaemonHTTPClient(hostDaemonCallTimeout).Do(req)
	if err != nil {
		return "", shellMCPOutcome{}, false, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", shellMCPOutcome{}, false, false
	}
	var out hostDaemonCallResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 24*1024*1024)).Decode(&out); err != nil {
		return "", shellMCPOutcome{}, false, false
	}
	return out.ToolMetric, shellMCPOutcome{
		Text:      out.Text,
		IsError:   out.IsError,
		ErrorKind: out.ErrorKind,
		Items:     out.Items,
	}, out.Unknown, true
}

func hostDaemonHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy: nil, // 本机 loopback 直连，绕开系统 HTTP_PROXY/HTTPS_PROXY 避免被 Clash 劫持
			DialContext: (&net.Dialer{
				Timeout:   hostDaemonDialTimeout,
				KeepAlive: 30 * time.Second,
			}).DialContext,
		},
	}
}
