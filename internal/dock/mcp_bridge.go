package dock

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/realchendahuang/AgyMate/internal/mcpproto"
)

const (
	mcpBridgeDefaultTimeoutSec = 60
	mcpBridgeMinTimeoutSec     = 5
	mcpBridgeMaxTimeoutSec     = 300
	mcpBridgeMaxInlineBytes    = 40_000
	mcpBridgeHandshakeTimeout  = 15 * time.Second
)

// antigravityMCPServerConfig maps one entry in ~/.gemini/config/mcp_config.json.
type antigravityMCPServerConfig struct {
	Command   string            `json:"command,omitempty"`
	Args      []string          `json:"args,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	ServerURL string            `json:"serverUrl,omitempty"`
	URL       string            `json:"url,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	Disabled  bool              `json:"disabled,omitempty"`
}

func (c antigravityMCPServerConfig) endpointURL() string {
	if u := strings.TrimSpace(c.ServerURL); u != "" {
		return u
	}
	return strings.TrimSpace(c.URL)
}

func (c antigravityMCPServerConfig) isHTTP() bool {
	return c.endpointURL() != ""
}

func (c antigravityMCPServerConfig) fingerprint() string {
	raw, _ := json.Marshal(c)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

type antigravityMCPConfigFile struct {
	MCPServers map[string]antigravityMCPServerConfig `json:"mcpServers"`
}

func antigravityMCPConfigPath() string {
	if override := strings.TrimSpace(os.Getenv("AGYMATE_MCP_CONFIG_PATH")); override != "" {
		return configExpandPath(override)
	}
	home := hostHome()
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".gemini", "config", "mcp_config.json")
}

func antigravityMCPCacheRoot() string {
	if override := strings.TrimSpace(os.Getenv("AGYMATE_MCP_CACHE_DIR")); override != "" {
		return configExpandPath(override)
	}
	home := hostHome()
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".gemini", "antigravity", "mcp")
}

func antigravitySkillsRoot() string {
	if override := strings.TrimSpace(os.Getenv("AGYMATE_SKILLS_DIR")); override != "" {
		return configExpandPath(override)
	}
	home := hostHome()
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".gemini", "config", "skills")
}

func loadAntigravityMCPServers() (map[string]antigravityMCPServerConfig, error) {
	cfgPath := antigravityMCPConfigPath()
	if cfgPath == "" {
		return nil, errors.New("无法解析用户主目录")
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return nil, fmt.Errorf("读取 %s 失败：%w", cfgPath, err)
	}
	var parsed antigravityMCPConfigFile
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("解析 %s 失败：%w", cfgPath, err)
	}
	out := make(map[string]antigravityMCPServerConfig, len(parsed.MCPServers))
	for name, sc := range parsed.MCPServers {
		if sc.Disabled {
			continue
		}
		if !sc.isHTTP() && strings.TrimSpace(sc.Command) == "" {
			continue
		}
		out[name] = sc
	}
	return out, nil
}

// mcpBridgeSession abstracts a live stdio or Streamable HTTP MCP client connection.
type mcpBridgeSession interface {
	Fingerprint() string
	ListTools(ctx context.Context) ([]map[string]any, string, error)
	CallTool(ctx context.Context, tool string, args map[string]any) (string, bool, error)
	Close()
}

// mcpBridgeHub maintains lazy, reusable per-server MCP sessions for gemini-shell-mcp.
type mcpBridgeHub struct {
	mu       sync.Mutex
	closed   bool
	sessions map[string]mcpBridgeSession
}

func newMCPBridgeHub() *mcpBridgeHub {
	return &mcpBridgeHub{sessions: make(map[string]mcpBridgeSession)}
}

func (h *mcpBridgeHub) Close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.closed = true
	sessions := h.sessions
	h.sessions = make(map[string]mcpBridgeSession)
	h.mu.Unlock()
	for _, sess := range sessions {
		sess.Close()
	}
}

func (h *mcpBridgeHub) invalidate(server string, expect mcpBridgeSession) {
	h.mu.Lock()
	cur, ok := h.sessions[server]
	if ok && (expect == nil || cur == expect) {
		delete(h.sessions, server)
		h.mu.Unlock()
		cur.Close()
		return
	}
	h.mu.Unlock()
}

func (h *mcpBridgeHub) getSession(ctx context.Context, server string, cfg antigravityMCPServerConfig) (mcpBridgeSession, error) {
	fp := cfg.fingerprint()
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, fmt.Errorf("mcp bridge hub closed")
	}
	if existing, ok := h.sessions[server]; ok {
		if existing.Fingerprint() == fp {
			h.mu.Unlock()
			return existing, nil
		}
		delete(h.sessions, server)
		h.mu.Unlock()
		existing.Close()
	} else {
		h.mu.Unlock()
	}

	var sess mcpBridgeSession
	var err error
	if cfg.isHTTP() {
		sess, err = newHTTPMCPSession(ctx, server, cfg, fp)
	} else {
		sess, err = newStdioMCPSession(ctx, server, cfg, fp)
	}
	if err != nil {
		return nil, err
	}

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		// Close() 在建连期间已执行，立即回收新建子进程防止孤儿泄漏
		sess.Close()
		return nil, fmt.Errorf("mcp bridge hub closed")
	}
	prev := h.sessions[server]
	h.sessions[server] = sess
	h.mu.Unlock()
	if prev != nil {
		prev.Close()
	}
	return sess, nil
}

// --- stdio MCP client ---

type stdioMCPSession struct {
	name         string
	fp           string
	cmd          *exec.Cmd
	stdin        io.WriteCloser
	reader       *bufio.Reader
	stderrTail   *cappedBuffer
	instructions string

	mu     sync.Mutex
	nextID atomic.Int64
	closed atomic.Bool
}

func mergeEnvWithOverrides(base []string, overrides map[string]string) []string {
	if len(overrides) == 0 {
		return base
	}
	idxByKey := make(map[string]int, len(base))
	out := make([]string, len(base))
	copy(out, base)
	for i, kv := range out {
		if k, _, ok := strings.Cut(kv, "="); ok {
			idxByKey[k] = i
		}
	}
	for k, v := range overrides {
		entry := k + "=" + v
		if idx, ok := idxByKey[k]; ok {
			out[idx] = entry
		} else {
			idxByKey[k] = len(out)
			out = append(out, entry)
		}
	}
	return out
}

func newStdioMCPSession(ctx context.Context, name string, cfg antigravityMCPServerConfig, fp string) (*stdioMCPSession, error) {
	cmdPath := configExpandPath(strings.TrimSpace(cfg.Command))
	args := make([]string, len(cfg.Args))
	for i, a := range cfg.Args {
		args[i] = a
	}
	cmd := exec.Command(cmdPath, args...)
	baseEnv := buildShellMCPEnv()
	if caFile := resolveLocalCAFile(); caFile != "" {
		baseEnv = mergeEnvWithOverrides(baseEnv, map[string]string{
			"SSL_CERT_FILE":       caFile,
			"NODE_EXTRA_CA_CERTS": caFile,
		})
	}
	cmd.Env = mergeEnvWithOverrides(baseEnv, cfg.Env)
	configureShellExecCmd(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("打开 %s stdin 失败：%w", name, err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("打开 %s stdout 失败：%w", name, err)
	}
	stderrBuf := &cappedBuffer{limit: 8192}
	cmd.Stderr = stderrBuf

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("启动 stdio MCP %s (%s) 失败：%w", name, cmdPath, err)
	}

	s := &stdioMCPSession{
		name:       name,
		fp:         fp,
		cmd:        cmd,
		stdin:      stdin,
		reader:     bufio.NewReaderSize(stdout, 2*1024*1024),
		stderrTail: stderrBuf,
	}

	initCtx, cancel := context.WithTimeout(ctx, mcpBridgeHandshakeTimeout)
	defer cancel()
	initRes, err := s.callLocked(initCtx, "initialize", map[string]any{
		"protocolVersion": mcpproto.DefaultProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    "agymate-mcp-bridge",
			"version": "1.0.0",
		},
	})
	if err != nil {
		s.Close()
		return nil, fmt.Errorf("stdio MCP %s initialize 失败：%w", name, err)
	}
	var parsedInit struct {
		Instructions string `json:"instructions"`
	}
	_ = json.Unmarshal(initRes, &parsedInit)
	s.instructions = strings.TrimSpace(parsedInit.Instructions)
	_ = s.notifyLocked("notifications/initialized", map[string]any{})
	return s, nil
}

func (s *stdioMCPSession) Fingerprint() string { return s.fp }

func (s *stdioMCPSession) Close() {
	if s.closed.Swap(true) {
		return
	}
	if s.stdin != nil {
		_ = s.stdin.Close()
	}
	if s.cmd != nil && s.cmd.Process != nil {
		killShellExecProcessGroup(s.cmd)
		done := make(chan struct{})
		go func() {
			_ = s.cmd.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(1500 * time.Millisecond):
		}
	}
}

func (s *stdioMCPSession) stderrSummary() string {
	if s.stderrTail == nil {
		return ""
	}
	raw, _ := s.stderrTail.snapshot()
	txt := strings.TrimSpace(string(raw))
	if len(txt) > 600 {
		txt = txt[len(txt)-600:]
	}
	return txt
}

func (s *stdioMCPSession) notifyLocked(method string, params any) error {
	payload := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = s.stdin.Write(append(raw, '\n'))
	return err
}

func (s *stdioMCPSession) callLocked(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if s.closed.Load() {
		return nil, errors.New("会话已关闭")
	}
	reqID := s.nextID.Add(1)
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      reqID,
		"method":  method,
		"params":  params,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	if _, err := s.stdin.Write(append(raw, '\n')); err != nil {
		return nil, fmt.Errorf("写入请求失败：%w", err)
	}

	type readRes struct {
		result json.RawMessage
		err    error
	}
	ch := make(chan readRes, 1)
	go func() {
		for {
			line, rerr := s.reader.ReadBytes('\n')
			trimmed := bytes.TrimSpace(line)
			if len(trimmed) > 0 && bytes.HasPrefix(trimmed, []byte("{")) {
				var env struct {
					ID     json.RawMessage    `json:"id"`
					Result json.RawMessage    `json:"result"`
					Error  *mcpproto.RPCError `json:"error"`
				}
				if json.Unmarshal(trimmed, &env) == nil && mcpIDMatchesInt(env.ID, reqID) {
					if env.Error != nil {
						ch <- readRes{err: fmt.Errorf("MCP error (%d): %s", env.Error.Code, env.Error.Message)}
						return
					}
					ch <- readRes{result: env.Result}
					return
				}
			}
			if rerr != nil {
				msg := rerr.Error()
				if se := s.stderrSummary(); se != "" {
					msg += " | stderr: " + se
				}
				ch <- readRes{err: errors.New(msg)}
				return
			}
		}
	}()

	select {
	case res := <-ch:
		return res.result, res.err
	case <-ctx.Done():
		// 超时后立刻关闭该卡死子进程，释放阻塞读取的 goroutine，确保下次自动重建健康进程
		s.Close()
		return nil, fmt.Errorf("调用 %s.%s 超时：%w", s.name, method, ctx.Err())
	}
}

func (s *stdioMCPSession) ListTools(ctx context.Context) ([]map[string]any, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := s.callLocked(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, "", err
	}
	var resp struct {
		Tools []map[string]any `json:"tools"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, "", err
	}
	return resp.Tools, s.instructions, nil
}

func (s *stdioMCPSession) CallTool(ctx context.Context, tool string, args map[string]any) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if args == nil {
		args = map[string]any{}
	}
	raw, err := s.callLocked(ctx, "tools/call", map[string]any{
		"name":      tool,
		"arguments": args,
	})
	if err != nil {
		return "", true, err
	}
	text, isErr := formatMCPToolCallResult(raw)
	return text, isErr, nil
}

// --- Streamable HTTP MCP client ---

type httpMCPSession struct {
	name         string
	fp           string
	endpoint     string
	headers      map[string]string
	client       *http.Client
	instructions string

	mu        sync.Mutex
	sessionID string
	nextID    atomic.Int64
}

func resolveLocalCAFile() string {
	candidates := []string{
		strings.TrimSpace(os.Getenv("SSL_CERT_FILE")),
		"/etc/ssl/cert.pem",
		"/opt/homebrew/etc/ca-certificates/cert.pem",
		"/etc/ssl/certs/ca-certificates.crt",
	}
	for _, p := range candidates {
		if p == "" {
			continue
		}
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Size() > 0 {
			return p
		}
	}
	return ""
}

// buildMCPBridgeHTTPClient 显式从本地 PEM 文件构建 RootCAs，使 Go 走纯用户态 X.509 校验，
// 避免在 macOS Gemini.app App Sandbox 内因 trustd Mach IPC 被拒而触发 OSStatus -26276。
func buildMCPBridgeHTTPClient() *http.Client {
	pool := x509.NewCertPool()
	loaded := false
	for _, p := range []string{
		strings.TrimSpace(os.Getenv("SSL_CERT_FILE")),
		"/etc/ssl/cert.pem",
		"/opt/homebrew/etc/ca-certificates/cert.pem",
		"/etc/ssl/certs/ca-certificates.crt",
	} {
		if p == "" {
			continue
		}
		if raw, err := os.ReadFile(p); err == nil && pool.AppendCertsFromPEM(raw) {
			loaded = true
		}
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if loaded {
		tr.TLSClientConfig = &tls.Config{
			RootCAs:    pool,
			MinVersion: tls.VersionTLS12,
		}
	}
	return &http.Client{Transport: tr}
}

func newHTTPMCPSession(ctx context.Context, name string, cfg antigravityMCPServerConfig, fp string) (*httpMCPSession, error) {
	hdrs := make(map[string]string, len(cfg.Headers))
	for k, v := range cfg.Headers {
		hdrs[k] = v
	}
	s := &httpMCPSession{
		name:     name,
		fp:       fp,
		endpoint: cfg.endpointURL(),
		headers:  hdrs,
		client:   buildMCPBridgeHTTPClient(),
	}
	initCtx, cancel := context.WithTimeout(ctx, mcpBridgeHandshakeTimeout)
	defer cancel()
	if err := s.initializeLocked(initCtx); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *httpMCPSession) Fingerprint() string { return s.fp }
func (s *httpMCPSession) Close()              {}

func (s *httpMCPSession) initializeLocked(ctx context.Context) error {
	s.sessionID = ""
	raw, _, err := s.postRPCLocked(ctx, "initialize", map[string]any{
		"protocolVersion": mcpproto.DefaultProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    "agymate-mcp-bridge",
			"version": "1.0.0",
		},
	}, false)
	if err != nil {
		return fmt.Errorf("HTTP MCP %s initialize 失败：%w", s.name, err)
	}
	var parsedInit struct {
		Instructions string `json:"instructions"`
	}
	_ = json.Unmarshal(raw, &parsedInit)
	s.instructions = strings.TrimSpace(parsedInit.Instructions)
	// 发送 notifications/initialized（服务端可能返回 202/204 或忽略，非致命）
	_, _, _ = s.postRPCLocked(ctx, "notifications/initialized", map[string]any{}, true)
	return nil
}

func (s *httpMCPSession) postRPCLocked(ctx context.Context, method string, params any, isNotification bool) (json.RawMessage, int, error) {
	var reqID int64
	payload := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	}
	if !isNotification {
		reqID = s.nextID.Add(1)
		payload["id"] = reqID
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range s.headers {
		req.Header.Set(k, v)
	}
	if s.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", s.sessionID)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	if sid := strings.TrimSpace(resp.Header.Get("Mcp-Session-Id")); sid != "" {
		s.sessionID = sid
	}
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if isNotification {
		return nil, resp.StatusCode, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		preview := strings.TrimSpace(string(respBody))
		if len(preview) > 400 {
			preview = preview[:400]
		}
		return nil, resp.StatusCode, fmt.Errorf("HTTP %d: %s", resp.StatusCode, preview)
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "text/event-stream") {
		return parseSSEJSONRPC(respBody, reqID), resp.StatusCode, extractSSEJSONRPCError(respBody, reqID)
	}
	var env struct {
		Result json.RawMessage    `json:"result"`
		Error  *mcpproto.RPCError `json:"error"`
	}
	if err := json.Unmarshal(respBody, &env); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("解析 JSON-RPC 响应失败：%w", err)
	}
	if env.Error != nil {
		return nil, resp.StatusCode, fmt.Errorf("MCP error (%d): %s", env.Error.Code, env.Error.Message)
	}
	return env.Result, resp.StatusCode, nil
}

func parseSSEJSONRPC(body []byte, wantID int64) json.RawMessage {
	var fallback json.RawMessage
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || !strings.HasPrefix(data, "{") {
			continue
		}
		var env struct {
			ID     json.RawMessage `json:"id"`
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal([]byte(data), &env) == nil && len(env.Result) > 0 {
			if mcpIDMatchesInt(env.ID, wantID) {
				return env.Result
			}
			fallback = env.Result
		}
	}
	return fallback
}

func extractSSEJSONRPCError(body []byte, wantID int64) error {
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || !strings.HasPrefix(data, "{") {
			continue
		}
		var env struct {
			ID    json.RawMessage    `json:"id"`
			Error *mcpproto.RPCError `json:"error"`
		}
		if json.Unmarshal([]byte(data), &env) == nil && env.Error != nil {
			if mcpIDMatchesInt(env.ID, wantID) || len(env.ID) == 0 {
				return fmt.Errorf("MCP error (%d): %s", env.Error.Code, env.Error.Message)
			}
		}
	}
	return nil
}

func (s *httpMCPSession) callWithSessionRetry(ctx context.Context, method string, params any) (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	hadSession := s.sessionID != ""
	raw, status, err := s.postRPCLocked(ctx, method, params, false)
	if err != nil && hadSession && (status == http.StatusNotFound || status == http.StatusBadRequest) {
		// MCP Session 过期时自动重新 initialize 并重试一次
		if ierr := s.initializeLocked(ctx); ierr == nil {
			raw, _, err = s.postRPCLocked(ctx, method, params, false)
		}
	}
	return raw, err
}

func (s *httpMCPSession) ListTools(ctx context.Context) ([]map[string]any, string, error) {
	raw, err := s.callWithSessionRetry(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, "", err
	}
	var resp struct {
		Tools []map[string]any `json:"tools"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, "", err
	}
	return resp.Tools, s.instructions, nil
}

func (s *httpMCPSession) CallTool(ctx context.Context, tool string, args map[string]any) (string, bool, error) {
	if args == nil {
		args = map[string]any{}
	}
	raw, err := s.callWithSessionRetry(ctx, "tools/call", map[string]any{
		"name":      tool,
		"arguments": args,
	})
	if err != nil {
		return "", true, err
	}
	text, isErr := formatMCPToolCallResult(raw)
	return text, isErr, nil
}

func mcpIDMatchesInt(raw json.RawMessage, want int64) bool {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return false
	}
	var n int64
	if json.Unmarshal([]byte(trimmed), &n) == nil {
		return n == want
	}
	return strings.Trim(trimmed, `"`) == fmt.Sprintf("%d", want)
}

func formatMCPToolCallResult(raw json.RawMessage) (string, bool) {
	var parsed struct {
		Content []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			MimeType string `json:"mimeType"`
			URI      string `json:"uri"`
		} `json:"content"`
		StructuredContent any  `json:"structuredContent"`
		IsError           bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return strings.TrimSpace(string(raw)), false
	}
	var parts []string
	for _, c := range parsed.Content {
		if strings.TrimSpace(c.Text) != "" {
			parts = append(parts, c.Text)
		} else if c.URI != "" {
			parts = append(parts, fmt.Sprintf("[%s: %s]", c.Type, c.URI))
		} else if c.Type != "" {
			parts = append(parts, fmt.Sprintf("[%s (%s)]", c.Type, c.MimeType))
		}
	}
	if len(parts) == 0 && parsed.StructuredContent != nil {
		if b, err := json.MarshalIndent(parsed.StructuredContent, "", "  "); err == nil {
			parts = append(parts, string(b))
		}
	}
	if len(parts) == 0 {
		return strings.TrimSpace(string(raw)), parsed.IsError
	}
	return strings.Join(parts, "\n"), parsed.IsError
}

// --- ShellMCPServer handlers: mcp_describe & mcp_call ---

func (s *ShellMCPServer) handleMCPDescribe(ctx context.Context, args map[string]any) shellMCPOutcome {
	servers, err := loadAntigravityMCPServers()
	if err != nil {
		return shellMCPOutcome{Text: "ERROR: " + err.Error(), IsError: true, ErrorKind: "config_error"}
	}
	serverName := strings.TrimSpace(anyString(args["server"]))
	refresh, _ := args["refresh"].(bool)
	if serverName == "" || serverName == "*" {
		if refresh {
			refreshed, failed := s.RefreshMCPToolCache(ctx, "")
			msg := fmt.Sprintf("已强制刷新 %d 个外部 MCP 服务的本地工具缓存", refreshed)
			if len(failed) > 0 {
				msg += fmt.Sprintf("（失败 %d 个：%s）", len(failed), strings.Join(failed, ", "))
			}
			return shellMCPOutcome{Text: msg, Items: refreshed}
		}
		names := make([]string, 0, len(servers))
		for n := range servers {
			names = append(names, n)
		}
		sort.Strings(names)
		var out strings.Builder
		out.WriteString(fmt.Sprintf("已配置 %d 个 Antigravity MCP 服务：\n", len(names)))
		for _, n := range names {
			sc := servers[n]
			kind := "stdio"
			if sc.isHTTP() {
				kind = "http"
			}
			tools := listCachedMCPToolNames(n)
			if len(tools) > 0 {
				out.WriteString(fmt.Sprintf("- %s (%s, %d 工具): %s\n", n, kind, len(tools), strings.Join(tools, ", ")))
			} else {
				out.WriteString(fmt.Sprintf("- %s (%s): 暂无本地缓存，请传 server=\"%s\" 查询\n", n, kind, n))
			}
		}
		return shellMCPOutcome{Text: strings.TrimSpace(out.String()), Items: len(names)}
	}

	sc, ok := servers[serverName]
	if !ok {
		return shellMCPOutcome{Text: fmt.Sprintf("ERROR: 未找到 MCP 服务 %q（请先调用 mcp_describe 查全部服务名）", serverName), IsError: true, ErrorKind: "not_found"}
	}

	var wantTools []string
	if single := strings.TrimSpace(anyString(args["tool"])); single != "" {
		wantTools = append(wantTools, single)
	}
	if arr, ok := args["tools"].([]any); ok {
		for _, item := range arr {
			if t := strings.TrimSpace(anyString(item)); t != "" {
				wantTools = append(wantTools, t)
			}
		}
	}

	// 优先 0ms 读取 Gemini Hub 自有缓存（只读回退 Antigravity 缓存）；refresh=true 时强制直连刷新自有缓存
	if len(wantTools) > 0 {
		var out strings.Builder
		missing := make([]string, 0)
		if refresh {
			missing = append(missing, wantTools...)
		} else {
			for _, t := range wantTools {
				safeName := strings.NewReplacer("/", "_", "\\", "_", "..", "_").Replace(filepath.Base(t))
				if raw, ok := readCachedMCPFile(serverName, safeName+".json"); ok {
					if out.Len() > 0 {
						out.WriteString("\n\n")
					}
					out.WriteString(fmt.Sprintf("=== %s:%s ===\n%s", serverName, t, strings.TrimSpace(string(raw))))
				} else {
					missing = append(missing, t)
				}
			}
		}
		if len(missing) == 0 {
			return shellMCPOutcome{Text: out.String(), Items: len(wantTools)}
		}
		// 缓存未命中或强制刷新时实时连接对应 server 拉取 tools/list 并写入自有缓存目录
		liveTools, inst, lerr := s.liveListServerTools(ctx, serverName, sc)
		if lerr != nil {
			if out.Len() > 0 {
				out.WriteString("\n\n")
			}
			out.WriteString(fmt.Sprintf("ERROR: 实时拉取 %s 工具定义失败：%v", serverName, lerr))
			return shellMCPOutcome{Text: out.String(), IsError: out.Len() == 0, ErrorKind: "bridge_error", Items: len(wantTools)}
		}
		writeServerToolCache(serverName, liveTools, inst)
		byName := make(map[string]map[string]any, len(liveTools))
		for _, lt := range liveTools {
			if n, ok := lt["name"].(string); ok {
				byName[n] = lt
			}
		}
		for _, t := range missing {
			if out.Len() > 0 {
				out.WriteString("\n\n")
			}
			if lt, found := byName[t]; found {
				b, _ := json.Marshal(lt)
				out.WriteString(fmt.Sprintf("=== %s:%s ===\n%s", serverName, t, string(b)))
			} else {
				out.WriteString(fmt.Sprintf("=== %s:%s ===\n[NOT FOUND]", serverName, t))
			}
		}
		return shellMCPOutcome{Text: out.String(), Items: len(wantTools)}
	}

	// 未指定具体 tool：返回 instructions.md + 全部工具名称与一句话描述
	var out strings.Builder
	if !refresh {
		if instRaw, ok := readCachedMCPFile(serverName, "instructions.md"); ok {
			if inst := strings.TrimSpace(string(instRaw)); inst != "" {
				out.WriteString(fmt.Sprintf("# %s 使用说明\n%s\n\n", serverName, inst))
			}
		}
		cachedNames := listCachedMCPToolNames(serverName)
		if len(cachedNames) > 0 {
			out.WriteString(fmt.Sprintf("## 工具清单（%d 个，调用前用 mcp_describe(server=%q, tool=...) 查参数）\n", len(cachedNames), serverName))
			for _, tn := range cachedNames {
				desc := ""
				if raw, ok := readCachedMCPFile(serverName, tn+".json"); ok {
					desc = parseCachedMCPToolBriefDesc(raw)
				}
				if desc != "" {
					out.WriteString(fmt.Sprintf("- %s: %s\n", tn, desc))
				} else {
					out.WriteString(fmt.Sprintf("- %s\n", tn))
				}
			}
			return shellMCPOutcome{Text: strings.TrimSpace(out.String()), Items: len(cachedNames)}
		}
	}

	liveTools, inst, lerr := s.liveListServerTools(ctx, serverName, sc)
	if lerr != nil {
		return shellMCPOutcome{Text: fmt.Sprintf("ERROR: 拉取 %s 工具列表失败：%v", serverName, lerr), IsError: true, ErrorKind: "bridge_error"}
	}
	writeServerToolCache(serverName, liveTools, inst)
	if inst != "" && out.Len() == 0 {
		out.WriteString(fmt.Sprintf("# %s 使用说明\n%s\n\n", serverName, inst))
	}
	out.WriteString(fmt.Sprintf("## 工具清单（%d 个）\n", len(liveTools)))
	for _, lt := range liveTools {
		tn := strings.TrimSpace(anyString(lt["name"]))
		desc := oneLineSummary(anyString(lt["description"]), 120)
		if desc != "" {
			out.WriteString(fmt.Sprintf("- %s: %s\n", tn, desc))
		} else {
			out.WriteString(fmt.Sprintf("- %s\n", tn))
		}
	}
	return shellMCPOutcome{Text: strings.TrimSpace(out.String()), Items: len(liveTools)}
}

func (s *ShellMCPServer) liveListServerTools(ctx context.Context, serverName string, sc antigravityMCPServerConfig) ([]map[string]any, string, error) {
	tctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	sess, err := s.bridge.getSession(tctx, serverName, sc)
	if err != nil {
		return nil, "", err
	}
	tools, inst, err := sess.ListTools(tctx)
	if err != nil {
		s.bridge.invalidate(serverName, sess)
		return nil, "", err
	}
	return tools, inst, nil
}

// writeServerToolCache 仅向 Gemini Hub 自有缓存目录写入并清理过期工具文件，绝不修改或删除 Antigravity 私有缓存目录。
func writeServerToolCache(serverName string, tools []map[string]any, inst string) {
	if len(tools) == 0 && inst == "" {
		return
	}
	cacheDir := filepath.Join(DefaultMCPCacheDir(), serverName)
	if os.MkdirAll(cacheDir, 0o700) != nil {
		return
	}
	if inst != "" {
		_ = AtomicWriteFile(filepath.Join(cacheDir, "instructions.md"), []byte(inst), 0o600)
	}
	written := make(map[string]struct{}, len(tools))
	for _, lt := range tools {
		tn := strings.TrimSpace(anyString(lt["name"]))
		if tn == "" {
			continue
		}
		safeName := strings.NewReplacer("/", "_", "\\", "_", "..", "_").Replace(tn)
		fileName := safeName + ".json"
		if raw, merr := json.MarshalIndent(lt, "", "  "); merr == nil {
			if AtomicWriteFile(filepath.Join(cacheDir, fileName), append(raw, '\n'), 0o600) == nil {
				written[fileName] = struct{}{}
			}
		}
	}
	// 全量刷新自有缓存目录时清理已下线工具的过期 .json 文件
	if len(written) > 0 {
		if entries, err := os.ReadDir(cacheDir); err == nil {
			for _, ent := range entries {
				if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
					continue
				}
				if _, keep := written[ent.Name()]; !keep {
					_ = os.Remove(filepath.Join(cacheDir, ent.Name()))
				}
			}
		}
	}
}

// acquireRefreshGate 以可取消方式获取缓存刷新互斥权，避免慢速预热阻塞前端超时或退出。
func (s *ShellMCPServer) acquireRefreshGate(ctx context.Context) bool {
	if s == nil || s.refreshGate == nil {
		return true
	}
	if ctx == nil {
		s.refreshGate <- struct{}{}
		return true
	}
	select {
	case s.refreshGate <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (s *ShellMCPServer) releaseRefreshGate() {
	if s == nil || s.refreshGate == nil {
		return
	}
	select {
	case <-s.refreshGate:
	default:
	}
}

// RefreshMCPToolCache forces live tools/list refresh for one server (or all servers when targetServer is empty).
func (s *ShellMCPServer) RefreshMCPToolCache(ctx context.Context, targetServer string) (int, []string) {
	if !s.acquireRefreshGate(ctx) {
		return 0, nil
	}
	defer s.releaseRefreshGate()

	servers, err := loadAntigravityMCPServers()
	if err != nil || len(servers) == 0 {
		return 0, nil
	}
	targets := make([]string, 0, len(servers))
	if targetServer != "" {
		if _, ok := servers[targetServer]; ok {
			targets = append(targets, targetServer)
		}
	} else {
		for n := range servers {
			targets = append(targets, n)
		}
		sort.Strings(targets)
	}
	sem := make(chan struct{}, 3)
	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		refreshed int
		failed    []string
	)
	for _, name := range targets {
		sc := servers[name]
		if ctx != nil && ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(serverName string, cfg antigravityMCPServerConfig) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			wctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			tools, inst, lerr := s.liveListServerTools(wctx, serverName, cfg)
			if lerr != nil || len(tools) == 0 {
				mu.Lock()
				failed = append(failed, serverName)
				mu.Unlock()
				return
			}
			writeServerToolCache(serverName, tools, inst)
			mu.Lock()
			refreshed++
			mu.Unlock()
		}(name, sc)
	}
	wg.Wait()
	sort.Strings(failed)
	return refreshed, failed
}

// WarmupMCPToolCache asynchronously populates missing local tool schema caches for configured
// Antigravity MCP servers so antigravity_bootstrap can list their tools immediately on first turn.
func (s *ShellMCPServer) WarmupMCPToolCache(ctx context.Context) {
	if !s.acquireRefreshGate(ctx) {
		return
	}
	defer s.releaseRefreshGate()

	servers, err := loadAntigravityMCPServers()
	if err != nil || len(servers) == 0 {
		return
	}
	sem := make(chan struct{}, 3)
	var wg sync.WaitGroup
	for name, sc := range servers {
		if len(listCachedMCPToolNames(name)) > 0 {
			continue
		}
		if ctx != nil && ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(serverName string, cfg antigravityMCPServerConfig) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			wctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			tools, inst, lerr := s.liveListServerTools(wctx, serverName, cfg)
			if lerr != nil || len(tools) == 0 {
				return
			}
			writeServerToolCache(serverName, tools, inst)
		}(name, sc)
	}
	wg.Wait()
}

func (s *ShellMCPServer) handleMCPCall(ctx context.Context, args map[string]any) shellMCPOutcome {
	serverName := strings.TrimSpace(anyString(args["server"]))
	toolName := strings.TrimSpace(anyString(args["tool"]))
	if serverName == "" || toolName == "" {
		return shellMCPOutcome{Text: "ERROR: 缺少必填参数 server 或 tool", IsError: true, ErrorKind: "invalid_args"}
	}
	servers, err := loadAntigravityMCPServers()
	if err != nil {
		return shellMCPOutcome{Text: "ERROR: " + err.Error(), IsError: true, ErrorKind: "config_error"}
	}
	sc, ok := servers[serverName]
	if !ok {
		return shellMCPOutcome{Text: fmt.Sprintf("ERROR: 未找到 MCP 服务 %q", serverName), IsError: true, ErrorKind: "not_found"}
	}

	var toolArgs map[string]any
	switch raw := args["arguments"].(type) {
	case map[string]any:
		toolArgs = raw
	case string:
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			if jerr := json.Unmarshal([]byte(trimmed), &toolArgs); jerr != nil {
				return shellMCPOutcome{Text: fmt.Sprintf("ERROR: arguments JSON 解析失败：%v", jerr), IsError: true, ErrorKind: "invalid_args"}
			}
		}
	}
	if toolArgs == nil {
		toolArgs = map[string]any{}
	}

	timeoutSec := clampArgInt(args, "timeout_sec", mcpBridgeDefaultTimeoutSec, mcpBridgeMinTimeoutSec, mcpBridgeMaxTimeoutSec)
	tctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	var text string
	var isErr bool
	var callErr error
	// 最多 2 次尝试：若复用的子进程/连接已断开则自动重建后重试一次
	for attempt := 0; attempt < 2; attempt++ {
		sess, serr := s.bridge.getSession(tctx, serverName, sc)
		if serr != nil {
			callErr = serr
			break
		}
		text, isErr, callErr = sess.CallTool(tctx, toolName, toolArgs)
		if callErr == nil {
			break
		}
		s.bridge.invalidate(serverName, sess)
		if tctx.Err() != nil {
			break
		}
	}
	if callErr != nil {
		return shellMCPOutcome{
			Text:      fmt.Sprintf("ERROR: 调用 %s:%s 失败：%v", serverName, toolName, callErr),
			IsError:   true,
			ErrorKind: "bridge_error",
		}
	}

	// 超长输出自动截断并落盘日志，可通过 read_log 分段读取完整结果
	if len(text) > mcpBridgeMaxInlineBytes {
		logPath := s.saveCommandLog([]byte(text))
		headBytes := mcpBridgeMaxInlineBytes * 2 / 3
		tailBytes := mcpBridgeMaxInlineBytes - headBytes
		head := trimUTF8Prefix([]byte(text), headBytes)
		tail := trimUTF8Suffix([]byte(text), tailBytes)
		text = fmt.Sprintf(
			"%s\n\n... [输出共 %d 字节已截断，完整结果已保存至 %s，可用 read_log 分段读取] ...\n\n%s",
			head, len(text), logPath, tail,
		)
	}
	errKind := ""
	if isErr {
		errKind = "tool_error"
	}
	return shellMCPOutcome{Text: text, IsError: isErr, ErrorKind: errKind, Items: 1}
}

// --- Local cache & Skill/MCP index builders for EnrichBriefWithRouting ---

// readCachedMCPFile 优先读 Gemini Hub 自有缓存，未命中时只读回退 Antigravity 本地缓存目录。
func readCachedMCPFile(serverName, fileName string) ([]byte, bool) {
	roots := []string{DefaultMCPCacheDir()}
	if agyRoot := antigravityMCPCacheRoot(); agyRoot != "" && filepath.Clean(agyRoot) != filepath.Clean(roots[0]) {
		roots = append(roots, agyRoot)
	}
	for _, root := range roots {
		if root == "" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(root, serverName, fileName))
		if err == nil && len(bytes.TrimSpace(raw)) > 0 {
			return raw, true
		}
	}
	return nil, false
}

func listCachedMCPToolNames(serverName string) []string {
	roots := []string{DefaultMCPCacheDir()}
	if agyRoot := antigravityMCPCacheRoot(); agyRoot != "" && filepath.Clean(agyRoot) != filepath.Clean(roots[0]) {
		roots = append(roots, agyRoot)
	}
	for _, root := range roots {
		if root == "" {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(root, serverName))
		if err != nil {
			continue
		}
		var names []string
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			fn := e.Name()
			if strings.HasSuffix(fn, ".json") {
				names = append(names, strings.TrimSuffix(fn, ".json"))
			}
		}
		if len(names) > 0 {
			sort.Strings(names)
			return names
		}
	}
	return nil
}

func parseCachedMCPToolBriefDesc(raw []byte) string {
	var meta struct {
		Description string `json:"description"`
	}
	if json.Unmarshal(raw, &meta) != nil {
		return ""
	}
	return oneLineSummary(meta.Description, 120)
}

func oneLineSummary(raw string, maxRunes int) string {
	s := strings.Join(strings.Fields(raw), " ")
	runes := []rune(s)
	if maxRunes > 0 && len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "…"
	}
	return s
}

// buildMCPIndexBlock scans ~/.gemini/config/mcp_config.json and Antigravity's local tool schema cache
// to produce a compact lazy-loading directory for brief.md (~2KB, zero schema bloat).
func buildMCPIndexBlock() string {
	servers, err := loadAntigravityMCPServers()
	if err != nil || len(servers) == 0 {
		return ""
	}
	names := make([]string, 0, len(servers))
	for n := range servers {
		names = append(names, n)
	}
	sort.Strings(names)

	var b strings.Builder
	b.WriteString("<!-- geminidock:mcp-index -->\n")
	b.WriteString("## 已同步的 Antigravity MCP 工具目录（懒加载中转）\n")
	b.WriteString("如需调用下方任一外部 MCP（语雀/DBX/DevOps/SLS/ISP/Apollo/YApi/Chrome DevTools），请先调用 `gemini-shell-mcp:mcp_describe(server, tool)` 查看参数定义，再调用 `gemini-shell-mcp:mcp_call(server, tool, arguments)` 执行：\n")
	for _, n := range names {
		tools := listCachedMCPToolNames(n)
		if len(tools) > 0 {
			b.WriteString(fmt.Sprintf("- **%s** (%d): %s\n", n, len(tools), strings.Join(tools, ", ")))
		} else {
			b.WriteString(fmt.Sprintf("- **%s**: 调用 `mcp_describe(server=%q)` 查看工具清单\n", n, n))
		}
	}
	return strings.TrimSpace(b.String())
}

type antigravitySkillMeta struct {
	name string
	path string
	desc string
}

// listAntigravitySkills 扫描本机个人技能目录并过滤反向派活技能（防递归），供 brief 注入与 antigravity_bootstrap 复用。
func listAntigravitySkills() []antigravitySkillMeta {
	root := antigravitySkillsRoot()
	if root == "" {
		return nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	skip := map[string]bool{
		"gemini-app": true,
		"gswarm":     true,
		"agymate":    true,
	}
	var items []antigravitySkillMeta
	for _, e := range entries {
		dirName := e.Name()
		if strings.HasPrefix(dirName, ".") || skip[dirName] {
			continue
		}
		skillPath := filepath.Join(root, dirName, "SKILL.md")
		st, serr := os.Stat(skillPath)
		if serr != nil || st.IsDir() {
			continue
		}
		raw, rerr := os.ReadFile(skillPath)
		if rerr != nil {
			continue
		}
		name, desc := parseSkillFrontmatter(string(raw))
		if name == "" {
			name = dirName
		}
		if skip[name] {
			continue
		}
		items = append(items, antigravitySkillMeta{
			name: name,
			path: skillPath,
			desc: desc,
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].name < items[j].name })
	return items
}

// buildSkillsIndexBlock scans ~/.gemini/config/skills/*/SKILL.md (excluding recursive dispatch skills)
// to mirror Antigravity's progressive disclosure index for Gemini.app workers.
func buildSkillsIndexBlock() string {
	items := listAntigravitySkills()
	if len(items) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString("<!-- geminidock:skills-index -->\n")
	b.WriteString("## 可按需加载的个人 Skills（与 Antigravity 同步）\n")
	b.WriteString("若任务命中下方任一 Skill，允许先用 `gemini-shell-mcp:read_files` 只读加载对应 `SKILL.md` 并严格遵守其规范；若 Skill 中要求调用任意 MCP 工具，统一通过 `gemini-shell-mcp:mcp_describe` + `gemini-shell-mcp:mcp_call` 执行：\n")
	for _, it := range items {
		summary := oneLineSummary(it.desc, 140)
		if summary != "" {
			b.WriteString(fmt.Sprintf("- **%s** (`%s`): %s\n", it.name, it.path, summary))
		} else {
			b.WriteString(fmt.Sprintf("- **%s** (`%s`)\n", it.name, it.path))
		}
	}
	return strings.TrimSpace(b.String())
}

func parseSkillFrontmatter(content string) (string, string) {
	text := strings.ReplaceAll(content, "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return "", ""
	}
	rest := text[4:]
	endIdx := strings.Index(rest, "\n---")
	if endIdx < 0 {
		return "", ""
	}
	lines := strings.Split(rest[:endIdx], "\n")
	var name string
	var descLines []string
	inDescBlock := false
	for _, rawLine := range lines {
		trimmed := strings.TrimSpace(rawLine)
		if inDescBlock {
			if rawLine == "" || strings.HasPrefix(rawLine, " ") || strings.HasPrefix(rawLine, "\t") {
				if trimmed != "" {
					descLines = append(descLines, trimmed)
				}
				continue
			}
			inDescBlock = false
		}
		if strings.HasPrefix(trimmed, "name:") {
			name = strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "name:")), `"'`)
		} else if strings.HasPrefix(trimmed, "description:") {
			val := strings.TrimSpace(strings.TrimPrefix(trimmed, "description:"))
			if val == ">" || val == ">-" || val == "|" || val == "|-" {
				inDescBlock = true
			} else {
				descLines = append(descLines, strings.Trim(val, `"'`))
			}
		}
	}
	return name, strings.Join(descLines, " ")
}
