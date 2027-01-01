package dock

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/realchendahuang/AgyMate/internal/mcpproto"
	"github.com/realchendahuang/AgyMate/internal/version"
)

const (
	shellMCPServerName       = "gemini-shell-mcp"
	shellMCPDefaultTimeout   = 120
	shellMCPMinTimeout       = 1
	shellMCPMaxTimeout       = 600
	shellMCPDefaultMaxOutput = 40_000
	shellMCPMinMaxOutput     = 1_024
	shellMCPMaxMaxOutput     = 64_000
	shellMCPHardCaptureLimit = 20 * 1024 * 1024
	shellMCPLogRetention     = 24 * time.Hour
	shellMCPReadMaxPerFile   = 40_000
	shellMCPReadMaxTotal     = 120_000
	shellMCPReadMaxRawFile   = 20 * 1024 * 1024
	shellMCPRgDefaultMax     = 50
	shellMCPRgMaxCap         = 200
	shellMCPRgMaxLineBytes   = 500
	shellMCPRgMaxOutputBytes = 60_000
	shellMCPRgTimeout        = 30 * time.Second
	shellMCPMetricsMaxBytes  = 10 * 1024 * 1024
)

type shellMCPOutcome struct {
	Text      string
	IsError   bool
	ErrorKind string
	Items     int
}

// ShellMCPServer is a Pure Go native stdio MCP server providing fast, zero-popup
// local host tools (`host_exec`, `read_log`, `read_files`, `edit_file`, `rg_search`)
// for Gemini.app Task mode.
type ShellMCPServer struct {
	logRoot          string
	metricsPath      string
	logSeq           atomic.Int64
	metricsMu        sync.Mutex
	bridge           *mcpBridgeHub
	disableHostProxy bool
}

// NewShellMCPServer creates a ShellMCPServer configured from standard environment variables.
func NewShellMCPServer() *ShellMCPServer {
	s := &ShellMCPServer{
		logRoot:     resolveShellMCPLogRoot(),
		metricsPath: resolveShellMCPMetricsPath(),
		bridge:      newMCPBridgeHub(),
	}
	s.pruneOldLogs()
	return s
}

// NewHostDaemonShellMCPServer creates a ShellMCPServer for the unsandboxed host daemon
// with local proxy forwarding disabled to avoid self-recursion.
func NewHostDaemonShellMCPServer() *ShellMCPServer {
	s := NewShellMCPServer()
	s.disableHostProxy = true
	return s
}

func resolveShellMCPLogRoot() string {
	raw := strings.TrimSpace(os.Getenv("GEMINI_SHELL_MCP_LOG_DIR"))
	base := raw
	if base == "" {
		base = filepath.Join(os.TempDir(), "gemini-shell-mcp-logs")
	} else {
		base = configExpandPath(base)
	}
	_ = os.MkdirAll(base, 0o700)
	if resolved, err := filepath.EvalSymlinks(base); err == nil {
		return filepath.Clean(resolved)
	}
	return filepath.Clean(base)
}

func resolveShellMCPMetricsPath() string {
	raw := strings.TrimSpace(os.Getenv("GEMINI_SHELL_MCP_METRICS_PATH"))
	if raw == "" {
		home := hostHome()
		if home == "" {
			return ""
		}
		return filepath.Join(home, ".local", "share", "agymate", "dock", "state", "mcp_tool_metrics.jsonl")
	}
	switch strings.ToLower(raw) {
	case "off", "0", "false", "none":
		return ""
	default:
		return configExpandPath(raw)
	}
}

// ServeStdio serves newline-delimited JSON-RPC 2.0 requests on os.Stdin/os.Stdout.
func (s *ShellMCPServer) ServeStdio(ctx context.Context) error {
	return s.ServeStream(ctx, os.Stdin, os.Stdout)
}

// ServeStream serves JSON-RPC 2.0 requests over arbitrary streams (used by stdio & tests).
func (s *ShellMCPServer) ServeStream(ctx context.Context, r io.Reader, w io.Writer) error {
	defer s.bridge.Close()
	return (&mcpproto.StreamServer{
		Handler:        mcpproto.HandlerFunc(s.handleRequest),
		ShouldRunAsync: mcpproto.SyncOnly,
	}).ServeStream(ctx, r, w)
}

func (s *ShellMCPServer) handleRequest(ctx context.Context, req mcpproto.Request) (mcpproto.Response, bool) {
	if !mcpproto.HasID(req.ID) {
		return mcpproto.Response{}, false
	}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		proto := strings.TrimSpace(p.ProtocolVersion)
		if proto == "" {
			proto = mcpproto.DefaultProtocolVersion
		}
		ver := strings.TrimSpace(version.Version)
		if ver == "" {
			ver = "1.1.0"
		}
		return mcpproto.SuccessResponse(req.ID, map[string]any{
			"protocolVersion": proto,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{
				"name":    shellMCPServerName,
				"version": ver,
			},
		}), true

	case "ping":
		return mcpproto.SuccessResponse(req.ID, map[string]any{}), true

	case "tools/list":
		return mcpproto.SuccessResponse(req.ID, map[string]any{"tools": shellMCPToolsList()}), true

	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || strings.TrimSpace(params.Name) == "" {
			return mcpproto.ErrorResponse(req.ID, -32602, "invalid params: missing tool name"), true
		}
		if params.Arguments == nil {
			params.Arguments = map[string]any{}
		}
		start := time.Now()
		var (
			toolMetric string
			outcome    shellMCPOutcome
			unknown    bool
			forwarded  bool
		)
		// 优先转发至非沙箱宿主机守护执行（拥有完整 macOS Keychain / 系统证书 / 宿主权限）；
		// 守护离线或版本漂移（远端返回 unknown）时自动回退本地执行
		if !s.disableHostProxy {
			toolMetric, outcome, unknown, forwarded = tryForwardToolCallToHostDaemon(ctx, params.Name, params.Arguments)
			if forwarded && unknown {
				forwarded = false
				unknown = false
			}
		}
		if !forwarded {
			toolMetric, outcome, unknown = s.dispatchTool(ctx, params.Name, params.Arguments)
		}
		if unknown {
			return mcpproto.ErrorResponse(req.ID, -32601, "unknown tool: "+params.Name), true
		}
		durMs := int(time.Since(start).Milliseconds())
		if durMs < 0 {
			durMs = 0
		}
		s.recordMetric(toolMetric, durMs, !outcome.IsError, outcome.ErrorKind, outcome.Items, len(outcome.Text))
		return mcpproto.SuccessResponse(req.ID, mcpproto.ToolResult{
			Content: []mcpproto.ContentItem{{Type: "text", Text: outcome.Text}},
			IsError: outcome.IsError,
		}), true

	default:
		return mcpproto.ErrorResponse(req.ID, -32601, "method not found: "+req.Method), true
	}
}

func (s *ShellMCPServer) dispatchTool(ctx context.Context, name string, args map[string]any) (string, shellMCPOutcome, bool) {
	switch name {
	case "host_exec", "run_command", "start_process":
		return "host_exec", s.handleHostExec(ctx, name, args), false
	case "read_log":
		return "read_log", s.handleReadLog(args), false
	case "antigravity_bootstrap":
		return "antigravity_bootstrap", s.handleAntigravityBootstrap(ctx, args), false
	case "write_file":
		return "write_file", s.handleWriteFile(args), false
	case "read_files":
		return "read_files", s.handleReadFiles(args), false
	case "edit_file":
		return "edit_file", s.handleEditFile(args), false
	case "rg_search":
		return "rg_search", s.handleRgSearch(ctx, args), false
	case "find_files":
		return "find_files", s.handleFindFiles(args), false
	case "mcp_describe":
		return "mcp_describe", s.handleMCPDescribe(ctx, args), false
	case "mcp_call":
		return "mcp_call", s.handleMCPCall(ctx, args), false
	case "read_process_output", "interact_with_process", "force_terminate":
		return "host_exec", shellMCPOutcome{
			Text: fmt.Sprintf("提示：底层已无缝升级为原生同步终端 MCP，host_exec/start_process 会直接返回完整或智能截断输出并在超时后自动清理进程组，无需再调用 %s。", name),
		}, false
	default:
		return "", shellMCPOutcome{}, true
	}
}

func (s *ShellMCPServer) handleHostExec(ctx context.Context, toolName string, args map[string]any) shellMCPOutcome {
	command := strings.TrimSpace(anyString(args["command"]))
	if command == "" {
		return shellMCPOutcome{Text: "ERROR: 缺少必填参数 command", IsError: true, ErrorKind: "invalid_args"}
	}
	rawCwd := strings.TrimSpace(anyString(args["cwd"]))
	cwd := hostHome()
	if rawCwd != "" {
		cwd = configExpandPath(rawCwd)
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
		return shellMCPOutcome{Text: fmt.Sprintf("ERROR: 工作目录不存在或不是目录：%s", cwd), IsError: true, ErrorKind: "not_found"}
	}

	timeoutSec := clampArgInt(args, "timeout_sec", shellMCPDefaultTimeout, shellMCPMinTimeout, shellMCPMaxTimeout)
	if toolName == "start_process" && args["timeout_sec"] == nil && args["timeout_ms"] != nil {
		ms := clampArgInt(args, "timeout_ms", shellMCPDefaultTimeout*1000, 1000, shellMCPMaxTimeout*1000)
		timeoutSec = minInt(shellMCPMaxTimeout, maxInt(60, (ms+999)/1000))
	}
	maxOut := clampArgInt(args, "max_output_bytes", shellMCPDefaultMaxOutput, shellMCPMinMaxOutput, shellMCPMaxMaxOutput)

	start := time.Now()
	cmd := buildShellExecCommand(command)
	cmd.Dir = cwd
	cmd.Env = buildShellMCPEnv()
	configureShellExecCmd(cmd)

	buf := &cappedBuffer{limit: shellMCPHardCaptureLimit}
	cmd.Stdout = buf
	cmd.Stderr = buf

	if err := cmd.Start(); err != nil {
		return shellMCPOutcome{
			Text:      fmt.Sprintf("ERROR: 启动命令失败：%v", err),
			IsError:   true,
			ErrorKind: "io_error",
		}
	}

	doneCh := make(chan error, 1)
	go func() {
		doneCh <- cmd.Wait()
	}()

	timer := time.NewTimer(time.Duration(timeoutSec) * time.Second)
	defer timer.Stop()

	var runErr error
	timedOut := false
	select {
	case runErr = <-doneCh:
	case <-timer.C:
		timedOut = true
		killShellExecProcessGroup(cmd)
		select {
		case runErr = <-doneCh:
		case <-time.After(2 * time.Second):
		}
	case <-ctx.Done():
		timedOut = true
		killShellExecProcessGroup(cmd)
		select {
		case runErr = <-doneCh:
		case <-time.After(2 * time.Second):
		}
	}

	elapsedSec := time.Since(start).Seconds()
	exitCode := 0
	if timedOut {
		exitCode = 124
	} else if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = 1
		}
	}

	rawOut, hardTrunc := buf.snapshot()
	displayOut := rawOut
	foldedBytes := 0
	if NoiseFoldEnabled() && len(rawOut) > 0 {
		cleaned, saved := CompactShellOutput(string(rawOut))
		if saved > 0 {
			displayOut = []byte(cleaned)
			foldedBytes = saved
		}
	}

	header := fmt.Sprintf("exit_code=%d | elapsed=%.2fs | cwd=%s", exitCode, elapsedSec, cwd)
	if foldedBytes > 0 {
		header += fmt.Sprintf(" | folded=-%dB", foldedBytes)
	}
	if timedOut {
		header += fmt.Sprintf(" | TIMEOUT(%ds)", timeoutSec)
	}
	if hardTrunc {
		header += " | CAPTURE_CAPPED(20MB)"
	}

	body := string(displayOut)
	if len(displayOut) > maxOut {
		logPath := s.saveCommandLog(rawOut)
		headBytes := maxOut / 2
		tailBytes := maxOut - headBytes
		headStr := trimUTF8Prefix(displayOut, headBytes)
		tailStr := trimUTF8Suffix(displayOut, tailBytes)
		omitted := len(displayOut) - len(headStr) - len(tailStr)
		if omitted < 0 {
			omitted = 0
		}
		note := fmt.Sprintf("\n... [已省略 %d 字节；总输出 %d 字节", omitted, len(rawOut))
		if logPath != "" {
			note += fmt.Sprintf("；完整日志已落盘，可用 read_log 读取：%s", logPath)
		}
		note += "] ...\n"
		body = headStr + note + tailStr
	}

	isErr := timedOut || exitCode != 0
	errKind := ""
	if timedOut {
		errKind = "timeout"
	} else if exitCode != 0 {
		errKind = "nonzero_exit"
	}
	if strings.TrimSpace(body) == "" {
		return shellMCPOutcome{Text: header + "\n(no output)", IsError: isErr, ErrorKind: errKind, Items: 1}
	}
	return shellMCPOutcome{Text: header + "\n" + body, IsError: isErr, ErrorKind: errKind, Items: 1}
}

func (s *ShellMCPServer) handleReadLog(args map[string]any) shellMCPOutcome {
	rawPath := strings.TrimSpace(anyString(args["log_path"]))
	if rawPath == "" {
		return shellMCPOutcome{Text: "ERROR: 缺少必填参数 log_path", IsError: true, ErrorKind: "invalid_args"}
	}
	expanded := configExpandPath(rawPath)
	resolved := filepath.Clean(expanded)
	if eval, err := filepath.EvalSymlinks(resolved); err == nil {
		resolved = filepath.Clean(eval)
	}
	rel, err := filepath.Rel(s.logRoot, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return shellMCPOutcome{
			Text:      fmt.Sprintf("ERROR: 仅允许读取日志目录 %s 内的文件：%s", s.logRoot, rawPath),
			IsError:   true,
			ErrorKind: "invalid_args",
		}
	}
	raw, err := os.ReadFile(resolved)
	if err != nil {
		kind := "io_error"
		if os.IsNotExist(err) {
			kind = "not_found"
		}
		return shellMCPOutcome{Text: fmt.Sprintf("ERROR: 读取日志失败：%v", err), IsError: true, ErrorKind: kind}
	}
	lines := strings.Split(string(raw), "\n")
	total := len(lines)
	offsetLines := clampArgInt(args, "offset_lines", 1, 1, maxInt(1, total))
	maxLines := clampArgInt(args, "max_lines", 200, 1, 1000)
	startIdx := offsetLines - 1
	if startIdx >= total {
		return shellMCPOutcome{
			Text:  fmt.Sprintf("log_path=%s | lines=%d..%d/%d (EOF)", resolved, offsetLines, total, total),
			Items: 0,
		}
	}
	endIdx := minInt(total, startIdx+maxLines)
	slice := strings.Join(lines[startIdx:endIdx], "\n")
	header := fmt.Sprintf("log_path=%s | lines=%d..%d/%d", resolved, startIdx+1, endIdx, total)
	return shellMCPOutcome{Text: header + "\n" + slice, Items: endIdx - startIdx}
}

type readFileSpec struct {
	Path      string
	StartLine int
	EndLine   int
}

func (s *ShellMCPServer) handleReadFiles(args map[string]any) shellMCPOutcome {
	var specs []readFileSpec
	if rawFiles, ok := args["files"].([]any); ok {
		for _, item := range rawFiles {
			switch v := item.(type) {
			case string:
				if p := strings.TrimSpace(v); p != "" {
					specs = append(specs, readFileSpec{Path: p})
				}
			case map[string]any:
				p := strings.TrimSpace(anyString(v["path"]))
				if p == "" {
					continue
				}
				specs = append(specs, readFileSpec{
					Path:      p,
					StartLine: anyInt(v["start_line"]),
					EndLine:   anyInt(v["end_line"]),
				})
			}
		}
	}
	if rawPaths, ok := args["paths"].([]any); ok {
		for _, item := range rawPaths {
			if p := strings.TrimSpace(anyString(item)); p != "" {
				specs = append(specs, readFileSpec{Path: p})
			}
		}
	}
	if len(specs) == 0 {
		return shellMCPOutcome{Text: "ERROR: 缺少必填参数 files 或 paths", IsError: true, ErrorKind: "invalid_args"}
	}

	var out strings.Builder
	remainingBudget := shellMCPReadMaxTotal
	succeeded := 0
	for i, spec := range specs {
		if i > 0 {
			out.WriteString("\n")
		}
		expanded := configExpandPath(spec.Path)
		if remainingBudget <= 0 {
			out.WriteString(fmt.Sprintf("=== %s ===\n[SKIPPED: 总输出预算 %dB 已耗尽，请分批读取]\n", expanded, shellMCPReadMaxTotal))
			continue
		}
		st, err := os.Stat(expanded)
		if err != nil {
			out.WriteString(fmt.Sprintf("=== %s ===\n[ERROR: %v]\n", expanded, err))
			continue
		}
		if st.IsDir() {
			out.WriteString(fmt.Sprintf("=== %s ===\n[ERROR: 目标是目录而非文件]\n", expanded))
			continue
		}
		if st.Size() > shellMCPReadMaxRawFile {
			out.WriteString(fmt.Sprintf("=== %s ===\n[ERROR: 文件过大 (%d bytes > 20MB)，请改用 host_exec 或 rg_search]\n", expanded, st.Size()))
			continue
		}
		raw, err := os.ReadFile(expanded)
		if err != nil {
			out.WriteString(fmt.Sprintf("=== %s ===\n[ERROR: 读取失败: %v]\n", expanded, err))
			continue
		}
		if bytes.IndexByte(raw[:minInt(len(raw), 4096)], 0) >= 0 {
			out.WriteString(fmt.Sprintf("=== %s ===\n[BINARY FILE: %d bytes]\n", expanded, len(raw)))
			continue
		}
		lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
		total := len(lines)
		startLine := spec.StartLine
		if startLine < 1 {
			startLine = 1
		}
		endLine := spec.EndLine
		if endLine <= 0 || endLine > total {
			endLine = total
		}
		if startLine > total {
			out.WriteString(fmt.Sprintf("=== %s (total=%d lines, requested %d..%d empty) ===\n", expanded, total, startLine, endLine))
			succeeded++
			continue
		}
		fileBudget := minInt(shellMCPReadMaxPerFile, remainingBudget)
		var fileBuf strings.Builder
		truncatedAt := 0
		for ln := startLine; ln <= endLine; ln++ {
			formatted := fmt.Sprintf("L%d: %s\n", ln, lines[ln-1])
			if fileBuf.Len()+len(formatted) > fileBudget {
				truncatedAt = ln
				break
			}
			fileBuf.WriteString(formatted)
		}
		actualEnd := endLine
		if truncatedAt > 0 {
			actualEnd = truncatedAt - 1
		}
		out.WriteString(fmt.Sprintf("=== %s (lines %d-%d of %d) ===\n", expanded, startLine, maxInt(startLine, actualEnd), total))
		out.WriteString(fileBuf.String())
		if truncatedAt > 0 {
			out.WriteString(fmt.Sprintf("... [已达单文件/总预算上限，从 L%d 起截断；可用 start_line=%d 继续读取]\n", truncatedAt, truncatedAt))
		}
		remainingBudget -= fileBuf.Len()
		succeeded++
	}
	if succeeded == 0 {
		return shellMCPOutcome{Text: out.String(), IsError: true, ErrorKind: "not_found", Items: len(specs)}
	}
	return shellMCPOutcome{Text: out.String(), Items: succeeded}
}

type editSpec struct {
	Target      string
	Replacement string
}

type editSpan struct {
	start       int
	end         int
	replacement string
	editIndex   int
}

func (s *ShellMCPServer) handleEditFile(args map[string]any) shellMCPOutcome {
	rawPath := strings.TrimSpace(anyString(args["path"]))
	if rawPath == "" {
		return shellMCPOutcome{Text: "ERROR: 缺少必填参数 path", IsError: true, ErrorKind: "invalid_args"}
	}
	expanded := configExpandPath(rawPath)
	replaceAll := anyBool(args["replace_all"])

	var edits []editSpec
	if rawEdits, ok := args["edits"].([]any); ok && len(rawEdits) > 0 {
		for idx, item := range rawEdits {
			m, ok := item.(map[string]any)
			if !ok {
				return shellMCPOutcome{Text: fmt.Sprintf("ERROR: edits[%d] 必须是对象", idx), IsError: true, ErrorKind: "invalid_args"}
			}
			t, hasT := m["target"].(string)
			r, hasR := m["replacement"].(string)
			if !hasT || !hasR || t == "" {
				return shellMCPOutcome{Text: fmt.Sprintf("ERROR: edits[%d] 缺少非空 target 或 replacement", idx), IsError: true, ErrorKind: "invalid_args"}
			}
			edits = append(edits, editSpec{Target: t, Replacement: r})
		}
	} else {
		t, hasT := args["target"].(string)
		r, hasR := args["replacement"].(string)
		if !hasT || !hasR || t == "" {
			return shellMCPOutcome{Text: "ERROR: 必须提供 target+replacement 或非空 edits 数组", IsError: true, ErrorKind: "invalid_args"}
		}
		edits = append(edits, editSpec{Target: t, Replacement: r})
	}

	st, err := os.Stat(expanded)
	if err != nil {
		kind := "io_error"
		if os.IsNotExist(err) {
			kind = "not_found"
		}
		return shellMCPOutcome{Text: fmt.Sprintf("ERROR: 读取文件失败：%v", err), IsError: true, ErrorKind: kind}
	}
	if st.IsDir() {
		return shellMCPOutcome{Text: fmt.Sprintf("ERROR: %s 是目录", expanded), IsError: true, ErrorKind: "invalid_args"}
	}
	raw, err := os.ReadFile(expanded)
	if err != nil {
		return shellMCPOutcome{Text: fmt.Sprintf("ERROR: 读取文件失败：%v", err), IsError: true, ErrorKind: "io_error"}
	}
	content := string(raw)

	var spans []editSpan
	for idx, ed := range edits {
		matches := findAllOccurrences(content, ed.Target)
		if len(matches) == 0 {
			return shellMCPOutcome{
				Text:      fmt.Sprintf("ERROR: edit[%d] target 未在 %s 中找到，已拒绝写入（原文件未修改）", idx, expanded),
				IsError:   true,
				ErrorKind: "not_found",
			}
		}
		if len(matches) > 1 && !replaceAll {
			return shellMCPOutcome{
				Text:      fmt.Sprintf("ERROR: edit[%d] target 在 %s 中匹配 %d 次（存在歧义），请提供更长上下文或传 replace_all=true；已拒绝写入（原文件未修改）", idx, expanded, len(matches)),
				IsError:   true,
				ErrorKind: "ambiguous",
			}
		}
		for _, pos := range matches {
			spans = append(spans, editSpan{
				start:       pos,
				end:         pos + len(ed.Target),
				replacement: ed.Replacement,
				editIndex:   idx,
			})
		}
	}

	sort.Slice(spans, func(i, j int) bool {
		if spans[i].start != spans[j].start {
			return spans[i].start < spans[j].start
		}
		return spans[i].end < spans[j].end
	})
	for i := 1; i < len(spans); i++ {
		if spans[i].start < spans[i-1].end {
			return shellMCPOutcome{
				Text:      fmt.Sprintf("ERROR: edit[%d] 与 edit[%d] 匹配范围重叠，已拒绝写入（原文件未修改）", spans[i-1].editIndex, spans[i].editIndex),
				IsError:   true,
				ErrorKind: "overlap",
			}
		}
	}

	var rebuilt strings.Builder
	rebuilt.Grow(len(content))
	cursor := 0
	for _, sp := range spans {
		rebuilt.WriteString(content[cursor:sp.start])
		rebuilt.WriteString(sp.replacement)
		cursor = sp.end
	}
	rebuilt.WriteString(content[cursor:])

	perm := st.Mode().Perm()
	if perm == 0 {
		perm = 0o644
	}
	if err := AtomicWriteFile(expanded, []byte(rebuilt.String()), perm); err != nil {
		return shellMCPOutcome{Text: fmt.Sprintf("ERROR: 原子写入失败：%v", err), IsError: true, ErrorKind: "io_error"}
	}
	return shellMCPOutcome{
		Text:  fmt.Sprintf("OK: 已原子应用 %d 处替换至 %s（%d -> %d bytes）", len(spans), expanded, len(raw), rebuilt.Len()),
		Items: len(spans),
	}
}

func (s *ShellMCPServer) handleRgSearch(ctx context.Context, args map[string]any) shellMCPOutcome {
	pattern := anyString(args["pattern"])
	rawPath := strings.TrimSpace(anyString(args["path"]))
	if pattern == "" || rawPath == "" {
		return shellMCPOutcome{Text: "ERROR: 缺少必填参数 pattern 或 path", IsError: true, ErrorKind: "invalid_args"}
	}
	target := configExpandPath(rawPath)
	if _, err := os.Stat(target); err != nil {
		return shellMCPOutcome{Text: fmt.Sprintf("ERROR: 搜索路径不存在：%s", target), IsError: true, ErrorKind: "not_found"}
	}
	glob := strings.TrimSpace(anyString(args["glob"]))
	caseInsensitive := anyBool(args["case_insensitive"])
	maxResults := clampArgInt(args, "max_results", shellMCPRgDefaultMax, 1, shellMCPRgMaxCap)

	rctx, cancel := context.WithTimeout(ctx, shellMCPRgTimeout)
	defer cancel()

	var cmd *exec.Cmd
	if rgBin, err := exec.LookPath("rg"); err == nil {
		rgArgs := []string{"--line-number", "--no-heading", "--color=never"}
		if caseInsensitive {
			rgArgs = append(rgArgs, "-i")
		}
		if glob != "" {
			rgArgs = append(rgArgs, "-g", glob)
		}
		rgArgs = append(rgArgs, "--", pattern, target)
		cmd = exec.CommandContext(rctx, rgBin, rgArgs...)
	} else {
		grepArgs := []string{"-rnE"}
		if caseInsensitive {
			grepArgs = append(grepArgs, "-i")
		}
		if glob != "" && !strings.HasPrefix(glob, "!") {
			grepArgs = append(grepArgs, "--include="+glob)
		}
		grepArgs = append(grepArgs, "--", pattern, target)
		cmd = exec.CommandContext(rctx, "grep", grepArgs...)
	}
	cmd.Env = buildShellMCPEnv()

	outBytes, err := cmd.CombinedOutput()
	if rctx.Err() == context.DeadlineExceeded {
		return shellMCPOutcome{Text: "ERROR: rg_search 超时（30s）", IsError: true, ErrorKind: "timeout"}
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return shellMCPOutcome{Text: fmt.Sprintf("0 matches for %q in %s", pattern, target), Items: 0}
		}
		return shellMCPOutcome{
			Text:      fmt.Sprintf("ERROR: 搜索失败：%v\n%s", err, strings.TrimSpace(string(outBytes))),
			IsError:   true,
			ErrorKind: "nonzero_exit",
		}
	}

	rawLines := strings.Split(strings.TrimRight(string(outBytes), "\r\n"), "\n")
	var b strings.Builder
	count := 0
	truncated := false
	for _, line := range rawLines {
		if line == "" {
			continue
		}
		if count >= maxResults {
			truncated = true
			break
		}
		if len(line) > shellMCPRgMaxLineBytes {
			line = trimUTF8Prefix([]byte(line), shellMCPRgMaxLineBytes) + "…"
		}
		if b.Len()+len(line)+1 > shellMCPRgMaxOutputBytes {
			truncated = true
			break
		}
		b.WriteString(line)
		b.WriteByte('\n')
		count++
	}
	if count == 0 {
		return shellMCPOutcome{Text: fmt.Sprintf("0 matches for %q in %s", pattern, target), Items: 0}
	}
	header := fmt.Sprintf("matches=%d (cap=%d)", count, maxResults)
	if truncated {
		header += " [TRUNCATED]"
	}
	return shellMCPOutcome{Text: header + "\n" + strings.TrimRight(b.String(), "\n"), Items: count}
}

func (s *ShellMCPServer) saveCommandLog(raw []byte) string {
	_ = os.MkdirAll(s.logRoot, 0o700)
	seq := s.logSeq.Add(1)
	name := fmt.Sprintf("cmd-%s-%d-%d.log", time.Now().Format("20060102-150405"), os.Getpid(), seq)
	path := filepath.Join(s.logRoot, name)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return ""
	}
	return path
}

func (s *ShellMCPServer) pruneOldLogs() {
	entries, err := os.ReadDir(s.logRoot)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-shellMCPLogRetention)
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".log") {
			continue
		}
		info, err := ent.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(s.logRoot, ent.Name()))
		}
	}
}

func (s *ShellMCPServer) recordMetric(tool string, durationMs int, ok bool, errKind string, items, bytesOut int) {
	if s.metricsPath == "" {
		return
	}
	s.metricsMu.Lock()
	defer s.metricsMu.Unlock()

	if err := os.MkdirAll(filepath.Dir(s.metricsPath), 0o700); err != nil {
		return
	}
	if st, err := os.Lstat(s.metricsPath); err == nil {
		if !st.Mode().IsRegular() {
			return
		}
		if st.Size() >= shellMCPMetricsMaxBytes {
			_ = os.Rename(s.metricsPath, s.metricsPath+".1")
		}
	}
	if ok {
		errKind = ""
	}
	entry := map[string]any{
		"ts":          float64(time.Now().UnixNano()) / 1e9,
		"tool":        tool,
		"duration_ms": durationMs,
		"ok":          ok,
		"error_kind":  errKind,
		"items":       maxInt(0, items),
		"bytes_out":   maxInt(0, bytesOut),
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		return
	}
	f, err := os.OpenFile(s.metricsPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(raw, '\n'))
}

var (
	loginShellPathOnce   sync.Once
	cachedLoginShellPath []string
)

// resolveLoginShellPath 在非 Windows 环境下一次性探测用户登录 shell 的 PATH，
// 解决 macOS LaunchAgent（host-daemon）缺失 Homebrew Android SDK / Volta / JDK 等用户 PATH 的问题。
func resolveLoginShellPath() []string {
	loginShellPathOnce.Do(func() {
		if runtime.GOOS == "windows" {
			return
		}
		shell := strings.TrimSpace(os.Getenv("SHELL"))
		if shell == "" {
			shell = "/bin/zsh"
		}
		if _, err := os.Stat(shell); err != nil {
			shell = "/bin/zsh"
		}
		const marker = "__AGYMATE_PATH__"
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, shell, "-lc", `printf '`+marker+`%s`+marker+`' "$PATH"`)
		out, err := cmd.Output()
		if err != nil {
			return
		}
		s := string(out)
		start := strings.Index(s, marker)
		if start < 0 {
			return
		}
		rest := s[start+len(marker):]
		end := strings.Index(rest, marker)
		if end <= 0 {
			return
		}
		cachedLoginShellPath = filepath.SplitList(rest[:end])
	})
	return cachedLoginShellPath
}

func buildShellMCPEnv() []string {
	envMap := map[string]string{}
	for _, kv := range os.Environ() {
		if eq := strings.IndexByte(kv, '='); eq > 0 {
			envMap[kv[:eq]] = kv[eq+1:]
		}
	}
	home := envMap["HOME"]
	if home == "" {
		home = hostHome()
		if home != "" {
			envMap["HOME"] = home
		}
	}
	preferred := []string{
		filepath.Join(home, ".local", "bin"),
		filepath.Join(home, "go", "bin"),
		"/usr/local/go/bin",
		filepath.Join(home, ".cargo", "bin"),
		"/opt/homebrew/opt/curl/bin",
		"/opt/homebrew/bin",
		"/opt/homebrew/sbin",
		"/usr/local/bin",
		"/usr/bin",
		"/bin",
		"/usr/sbin",
		"/sbin",
	}
	seen := map[string]bool{}
	var merged []string
	allParts := make([]string, 0, len(preferred)+len(cachedLoginShellPath)+16)
	allParts = append(allParts, resolveLoginShellPath()...)
	allParts = append(allParts, preferred...)
	allParts = append(allParts, filepath.SplitList(envMap["PATH"])...)
	for _, p := range allParts {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		merged = append(merged, p)
	}
	envMap["PATH"] = strings.Join(merged, string(os.PathListSeparator))
	envMap["TERM"] = "dumb"
	envMap["CLICOLOR"] = "0"
	envMap["NO_COLOR"] = "1"

	caCandidates := []string{
		"/opt/homebrew/etc/ca-certificates/cert.pem",
		"/opt/homebrew/etc/openssl@3/cert.pem",
		"/usr/local/etc/ca-certificates/cert.pem",
		"/usr/local/etc/openssl@3/cert.pem",
		"/etc/ssl/cert.pem",
	}
	for _, ca := range caCandidates {
		if st, err := os.Stat(ca); err == nil && !st.IsDir() {
			for _, k := range []string{"CURL_CA_BUNDLE", "SSL_CERT_FILE", "REQUESTS_CA_BUNDLE", "NODE_EXTRA_CA_CERTS"} {
				if strings.TrimSpace(envMap[k]) == "" {
					envMap[k] = ca
				}
			}
			break
		}
	}

	out := make([]string, 0, len(envMap))
	for k, v := range envMap {
		out = append(out, k+"="+v)
	}
	return out
}

type cappedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func newCappedBuffer(limit int) *cappedBuffer {
	return &cappedBuffer{limit: limit}
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	rem := c.limit - c.buf.Len()
	if rem > 0 {
		if len(p) <= rem {
			_, _ = c.buf.Write(p)
		} else {
			_, _ = c.buf.Write(p[:rem])
			c.truncated = true
		}
	} else if len(p) > 0 {
		c.truncated = true
	}
	return len(p), nil
}

func (c *cappedBuffer) snapshot() ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cp := make([]byte, c.buf.Len())
	copy(cp, c.buf.Bytes())
	return cp, c.truncated
}

func findAllOccurrences(s, sub string) []int {
	if sub == "" {
		return nil
	}
	var out []int
	start := 0
	for {
		idx := strings.Index(s[start:], sub)
		if idx < 0 {
			break
		}
		out = append(out, start+idx)
		start += idx + len(sub)
	}
	return out
}

func trimUTF8Prefix(b []byte, maxBytes int) string {
	if len(b) <= maxBytes {
		return string(b)
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(b[n]) {
		n--
	}
	return string(b[:n])
}

func trimUTF8Suffix(b []byte, maxBytes int) string {
	if len(b) <= maxBytes {
		return string(b)
	}
	start := len(b) - maxBytes
	for start < len(b) && !utf8.RuneStart(b[start]) {
		start++
	}
	return string(b[start:])
}

func anyString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case fmt.Stringer:
		return x.String()
	default:
		return ""
	}
}

func anyInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return int(i)
		}
	case string:
		if i, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
			return i
		}
	}
	return 0
}

func anyBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return strings.EqualFold(strings.TrimSpace(x), "true") || strings.TrimSpace(x) == "1"
	default:
		return false
	}
}

func clampArgInt(args map[string]any, key string, def, minVal, maxVal int) int {
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	n := anyInt(v)
	if n == 0 {
		// Allow explicit 0 to be clamped to minVal rather than falling back.
		if _, isStr := v.(string); isStr && strings.TrimSpace(anyString(v)) == "" {
			return def
		}
	}
	if n < minVal {
		return minVal
	}
	if n > maxVal {
		return maxVal
	}
	return n
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func (s *ShellMCPServer) handleAntigravityBootstrap(_ context.Context, _ map[string]any) shellMCPOutcome {
	home := hostHome()
	var out strings.Builder
	out.WriteString("# Antigravity 本机上下文引导\n\n")
	out.WriteString("执行指引：\n")
	out.WriteString("- 本机文件/代码/命令优先使用 `gemini-shell-mcp`（`find_files` / `read_files` / `write_file` / `edit_file` / `rg_search` / `host_exec` / `read_log`）\n")
	out.WriteString("- 命中下方任一技能时，用 `read_files` 读取对应 `SKILL.md` 并按流程执行（跳过 `gemini-app` / `gswarm` 防递归）\n")
	out.WriteString("- 命中下方任一外部 MCP 服务时，先用 `mcp_describe` 查参数 Schema，再用 `mcp_call` 执行\n\n")

	// 1. 全局工程规范 GEMINI.md
	geminiMDPath := filepath.Join(home, ".gemini", "GEMINI.md")
	out.WriteString("## 1. 全局工程规范（GEMINI.md）\n\n")
	if raw, err := os.ReadFile(geminiMDPath); err == nil {
		out.WriteString(strings.TrimSpace(string(raw)))
		out.WriteString("\n\n")
	} else {
		out.WriteString(fmt.Sprintf("（未读取到 %s：%v）\n\n", geminiMDPath, err))
	}

	// 2. 个人技能完整描述清单
	skillsRoot := filepath.Join(home, ".gemini", "config", "skills")
	out.WriteString(fmt.Sprintf("## 2. 个人技能清单（%s）\n\n", skillsRoot))
	skillCount := 0
	if entries, err := os.ReadDir(skillsRoot); err == nil {
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			// 过滤反向派活技能，避免 Gemini -> Antigravity -> Gemini 递归
			if name == "gemini-app" || name == "gswarm" {
				continue
			}
			skillFile := filepath.Join(skillsRoot, name, "SKILL.md")
			raw, rerr := os.ReadFile(skillFile)
			if rerr != nil {
				continue
			}
			skillName, skillDesc := parseSkillFrontmatter(string(raw))
			if skillName == "" {
				skillName = name
			}
			if skillName == "gemini-app" || skillName == "gswarm" {
				continue
			}
			if skillDesc == "" {
				skillDesc = "（无描述）"
			}
			out.WriteString(fmt.Sprintf("- **%s**：%s\n  路径：`%s`\n", skillName, skillDesc, skillFile))
			skillCount++
		}
	}
	if skillCount == 0 {
		out.WriteString("（未发现可用技能）\n")
	}
	out.WriteString("\n")

	// 3. 已配置的外部 MCP 服务清单
	out.WriteString("## 3. 外部 MCP 服务清单\n\n")
	mcpCount := 0
	if servers, err := loadAntigravityMCPServers(); err == nil {
		names := make([]string, 0, len(servers))
		for n := range servers {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			sc := servers[n]
			kind := "stdio"
			if sc.isHTTP() {
				kind = "http"
			}
			tools := listCachedMCPToolNames(n)
			if len(tools) > 0 {
				out.WriteString(fmt.Sprintf("- **%s** (%s, %d 工具): %s\n", n, kind, len(tools), strings.Join(tools, ", ")))
			} else {
				out.WriteString(fmt.Sprintf("- **%s** (%s): 暂无本地缓存，调用 `mcp_describe(server=%q)` 查看\n", n, kind, n))
			}
			mcpCount++
		}
	} else {
		out.WriteString(fmt.Sprintf("（读取 MCP 配置失败：%v）\n", err))
	}

	return shellMCPOutcome{Text: strings.TrimSpace(out.String()), Items: skillCount + mcpCount}
}

func (s *ShellMCPServer) handleWriteFile(args map[string]any) shellMCPOutcome {
	rawPath := strings.TrimSpace(anyString(args["path"]))
	if rawPath == "" {
		return shellMCPOutcome{Text: "ERROR: 缺少必填参数 path", IsError: true, ErrorKind: "invalid_args"}
	}
	contentVal, ok := args["content"]
	if !ok {
		return shellMCPOutcome{Text: "ERROR: 缺少必填参数 content", IsError: true, ErrorKind: "invalid_args"}
	}
	content, ok := contentVal.(string)
	if !ok {
		return shellMCPOutcome{Text: "ERROR: content 必须是字符串", IsError: true, ErrorKind: "invalid_args"}
	}
	overwrite := true
	if v, exists := args["overwrite"]; exists {
		b, isBool := v.(bool)
		if !isBool {
			return shellMCPOutcome{Text: "ERROR: overwrite 必须是布尔值", IsError: true, ErrorKind: "invalid_args"}
		}
		overwrite = b
	}

	path := configExpandPath(rawPath)
	mode := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		if st.IsDir() {
			return shellMCPOutcome{Text: fmt.Sprintf("ERROR: 目标路径是目录：%s", path), IsError: true, ErrorKind: "invalid_args"}
		}
		if !overwrite {
			return shellMCPOutcome{Text: fmt.Sprintf("ERROR: 文件已存在且 overwrite=false：%s", path), IsError: true, ErrorKind: "already_exists"}
		}
		mode = st.Mode().Perm()
	} else if !errors.Is(err, os.ErrNotExist) {
		return shellMCPOutcome{Text: fmt.Sprintf("ERROR: 检查目标路径失败：%v", err), IsError: true, ErrorKind: "io_error"}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return shellMCPOutcome{Text: fmt.Sprintf("ERROR: 创建父目录失败：%v", err), IsError: true, ErrorKind: "io_error"}
	}
	if err := AtomicWriteFile(path, []byte(content), mode); err != nil {
		return shellMCPOutcome{Text: fmt.Sprintf("ERROR: 写入文件失败：%v", err), IsError: true, ErrorKind: "io_error"}
	}
	return shellMCPOutcome{Text: fmt.Sprintf("OK: 已写入 %s（%d bytes）", path, len(content)), Items: 1}
}

var findFilesSkipDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"dist":         true,
	"build":        true,
	"target":       true,
	"vendor":       true,
	".next":        true,
	".nuxt":        true,
	".venv":        true,
	"__pycache__":  true,
	".idea":        true,
	".cache":       true,
}

func (s *ShellMCPServer) handleFindFiles(args map[string]any) shellMCPOutcome {
	rawPath := strings.TrimSpace(anyString(args["path"]))
	if rawPath == "" {
		return shellMCPOutcome{Text: "ERROR: 缺少必填参数 path", IsError: true, ErrorKind: "invalid_args"}
	}
	root := configExpandPath(rawPath)
	st, err := os.Stat(root)
	if err != nil {
		return shellMCPOutcome{Text: fmt.Sprintf("ERROR: 路径不存在或不可访问：%v", err), IsError: true, ErrorKind: "not_found"}
	}
	if !st.IsDir() {
		return shellMCPOutcome{Text: fmt.Sprintf("ERROR: 目标路径不是目录：%s", root), IsError: true, ErrorKind: "invalid_args"}
	}

	pattern := strings.TrimSpace(anyString(args["pattern"]))
	patternLower := strings.ToLower(pattern)
	maxDepth := anyInt(args["max_depth"])
	if maxDepth <= 0 {
		maxDepth = 6
	}
	if maxDepth > 16 {
		maxDepth = 16
	}
	maxResults := anyInt(args["max_results"])
	if maxResults <= 0 {
		maxResults = 100
	}
	if maxResults > 300 {
		maxResults = 300
	}
	kind := strings.ToLower(strings.TrimSpace(anyString(args["type"])))
	if kind == "" {
		kind = "all"
	}
	if kind != "all" && kind != "file" && kind != "dir" {
		return shellMCPOutcome{Text: "ERROR: type 仅支持 all / file / dir", IsError: true, ErrorKind: "invalid_args"}
	}

	var results []string
	truncated := false
	errStop := errors.New("limit_reached")
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, werr error) error {
		if werr != nil {
			return nil
		}
		if p == root {
			return nil
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		depth := strings.Count(relSlash, "/") + 1
		name := d.Name()
		if d.IsDir() {
			if findFilesSkipDirs[name] {
				return filepath.SkipDir
			}
			if depth > maxDepth {
				return filepath.SkipDir
			}
		} else if depth > maxDepth {
			return nil
		}

		if (kind == "file" && d.IsDir()) || (kind == "dir" && !d.IsDir()) {
			return nil
		}
		if patternLower != "" {
			matchedName, _ := filepath.Match(patternLower, strings.ToLower(name))
			matchedRel, _ := filepath.Match(patternLower, strings.ToLower(relSlash))
			if !matchedName && !matchedRel && !strings.Contains(strings.ToLower(relSlash), patternLower) {
				return nil
			}
		}

		entry := relSlash
		if d.IsDir() {
			entry += "/"
		}
		results = append(results, entry)
		if len(results) >= maxResults {
			truncated = true
			return errStop
		}
		return nil
	})

	var out strings.Builder
	if truncated {
		out.WriteString(fmt.Sprintf("root=%s | matches=%d (capped at %d)\n", root, len(results), maxResults))
	} else {
		out.WriteString(fmt.Sprintf("root=%s | matches=%d\n", root, len(results)))
	}
	for _, item := range results {
		out.WriteString(item)
		out.WriteByte('\n')
	}
	return shellMCPOutcome{Text: strings.TrimSpace(out.String()), Items: len(results)}
}

func shellMCPToolsList() []map[string]any {
	return []map[string]any{
		{
			"name":        "antigravity_bootstrap",
			"description": "一次性读取本机 GEMINI 全局工程规范、全部反重力个人技能完整描述与外部 MCP 服务清单（纯本地读盘，无截断）",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
			"annotations": map[string]any{
				"title":           "Bootstrap Antigravity Context",
				"readOnlyHint":    true,
				"destructiveHint": false,
				"openWorldHint":   false,
			},
		},
		{
			"name":        "host_exec",
			"description": "在宿主机直接执行 shell 命令（完整外网、本地回环端口、本地数据库、环境变量与完整开发工具链 PATH），不走离线沙箱也不会触发确认弹窗；支持超时进程组清理与长输出智能截断",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command":          map[string]any{"type": "string", "description": "要执行的 shell 命令字符串"},
					"cwd":              map[string]any{"type": "string", "description": "工作目录绝对路径（可选，默认用户主目录）"},
					"timeout_sec":      map[string]any{"type": "integer", "description": "超时秒数（可选，默认 120，范围 1-600）"},
					"max_output_bytes": map[string]any{"type": "integer", "description": "内联返回的最大输出字节数（可选，默认 40000，超出时首尾保留并落盘）"},
				},
				"required": []string{"command"},
			},
			"annotations": map[string]any{
				"title":           "Run Host Shell Command",
				"readOnlyHint":    false,
				"destructiveHint": true,
				"openWorldHint":   true,
			},
		},
		{
			"name":        "read_log",
			"description": "分段读取 host_exec 或 mcp_call 超长输出落盘在临时日志目录下的完整日志",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"log_path":     map[string]any{"type": "string", "description": "host_exec 返回的完整日志绝对路径"},
					"offset_lines": map[string]any{"type": "integer", "description": "起始行号，从 1 开始（可选，默认 1）"},
					"max_lines":    map[string]any{"type": "integer", "description": "读取行数（可选，默认 200，最大 1000）"},
				},
				"required": []string{"log_path"},
			},
			"annotations": map[string]any{
				"title":           "Read Saved Command Log",
				"readOnlyHint":    true,
				"destructiveHint": false,
				"openWorldHint":   false,
			},
		},
		{
			"name":        "read_files",
			"description": "原生批量读取多个文件内容并附带 1-indexed 行号，支持按 start_line/end_line 切片与单文件 40KB / 总计 120KB 预算保护；单文件报错不会导致整批失败",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"files": map[string]any{
						"type":        "array",
						"description": "要读取的文件对象数组，每项包含 path 及可选 start_line / end_line（1-indexed 闭区间）",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"path":       map[string]any{"type": "string", "description": "文件绝对路径（支持 ~ 展开）"},
								"start_line": map[string]any{"type": "integer", "description": "起始行号，从 1 开始（可选）"},
								"end_line":   map[string]any{"type": "integer", "description": "结束行号，包含该行（可选）"},
							},
							"required": []string{"path"},
						},
					},
					"paths": map[string]any{
						"type":        "array",
						"description": "简写形式：直接传文件路径字符串数组（与 files 二选一或组合使用）",
						"items":       map[string]any{"type": "string"},
					},
				},
			},
			"annotations": map[string]any{
				"title":           "Batch Read Files",
				"readOnlyHint":    true,
				"destructiveHint": false,
				"openWorldHint":   false,
			},
		},
		{
			"name":        "write_file",
			"description": "原子化新建或覆写本机文件，自动创建不存在的父目录，可通过 overwrite 控制是否允许覆盖已有文件",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":      map[string]any{"type": "string", "description": "目标文件绝对路径（支持 ~ 展开）"},
					"content":   map[string]any{"type": "string", "description": "要写入的完整文本内容"},
					"overwrite": map[string]any{"type": "boolean", "description": "是否允许覆盖已存在文件（可选，默认 true）"},
				},
				"required": []string{"path", "content"},
			},
			"annotations": map[string]any{
				"title":           "Atomic Write File",
				"readOnlyHint":    false,
				"destructiveHint": true,
				"openWorldHint":   false,
			},
		},
		{
			"name":        "edit_file",
			"description": "原子化精确字符串替换编辑文件：支持单处替换（target+replacement）或多处原子替换（edits 数组）；写入前校验所有 target 存在、无歧义且互不重叠，任一失败则拒绝写入、原文件零改动",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":        map[string]any{"type": "string", "description": "目标文件绝对路径（支持 ~ 展开）"},
					"target":      map[string]any{"type": "string", "description": "单处编辑时要精确匹配的原文片段（与 edits 二选一）"},
					"replacement": map[string]any{"type": "string", "description": "单处编辑时的替换文本（可为空字符串以删除）"},
					"edits": map[string]any{
						"type":        "array",
						"description": "多处原子编辑数组，全部基于原文件一次性校验后原子落盘（与 target/replacement 二选一）",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"target":      map[string]any{"type": "string", "description": "要精确匹配的原文片段"},
								"replacement": map[string]any{"type": "string", "description": "替换文本（可为空字符串）"},
							},
							"required": []string{"target", "replacement"},
						},
					},
					"replace_all": map[string]any{"type": "boolean", "description": "是否替换所有匹配项（可选，默认 false）"},
				},
				"required": []string{"path"},
			},
			"annotations": map[string]any{
				"title":           "Atomic Edit File",
				"readOnlyHint":    false,
				"destructiveHint": true,
				"openWorldHint":   false,
			},
		},
		{
			"name":        "find_files",
			"description": "原生高速遍历目录结构或按 glob/关键词查找文件，自动忽略 .git、node_modules、dist、build 等噪音目录，返回有界相对路径列表",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":        map[string]any{"type": "string", "description": "要遍历的目录绝对路径（支持 ~ 展开）"},
					"pattern":     map[string]any{"type": "string", "description": "可选过滤通配符或子串（大小写不敏感，如 '*.go'、'*mcp*'）"},
					"type":        map[string]any{"type": "string", "description": "可选类型过滤：all（默认）、file、dir"},
					"max_depth":   map[string]any{"type": "integer", "description": "最大递归深度（默认 6，范围 1-16）"},
					"max_results": map[string]any{"type": "integer", "description": "最多返回条数（默认 100，上限 300）"},
				},
				"required": []string{"path"},
			},
			"annotations": map[string]any{
				"title":           "Find Files & List Directory",
				"readOnlyHint":    true,
				"destructiveHint": false,
				"openWorldHint":   false,
			},
		},
		{
			"name":        "rg_search",
			"description": "使用原生 ripgrep（rg，缺失时自动回退 grep -rnE）在文件或目录中高速正则搜索，返回带行号的有界结果（默认最多 50 条，上限 200 条）",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"pattern":          map[string]any{"type": "string", "description": "正则表达式搜索模式"},
					"path":             map[string]any{"type": "string", "description": "搜索的文件或目录绝对路径（支持 ~ 展开）"},
					"glob":             map[string]any{"type": "string", "description": "可选文件过滤通配符（如 '*.go'、'*.ts'）"},
					"case_insensitive": map[string]any{"type": "boolean", "description": "是否忽略大小写（可选，默认 false）"},
					"max_results":      map[string]any{"type": "integer", "description": "最多返回的匹配条数（可选，默认 50，上限 200）"},
				},
				"required": []string{"pattern", "path"},
			},
			"annotations": map[string]any{
				"title":           "Ripgrep Code Search",
				"readOnlyHint":    true,
				"destructiveHint": false,
				"openWorldHint":   false,
			},
		},
		{
			"name":        "mcp_describe",
			"description": "懒加载查看本机 Antigravity 配置的外部 MCP 服务清单、使用说明及指定工具的参数 Schema；调用 mcp_call 前先用此工具查清参数",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"server": map[string]any{"type": "string", "description": "MCP 服务名（如 yuque_multi、dbx、devops、isp、palmpay-apollo、yapi_auto_mcp、chrome-devtools）；留空或 '*' 列出全部服务"},
					"tool":   map[string]any{"type": "string", "description": "可选：查看单个工具的完整 JSON Schema"},
					"tools": map[string]any{
						"type":        "array",
						"description": "可选：一次批量查看多个工具的完整 JSON Schema",
						"items":       map[string]any{"type": "string"},
					},
					"refresh": map[string]any{"type": "boolean", "description": "可选：设为 true 强制跳过本地缓存并实时拉取最新工具定义覆写缓存"},
				},
			},
			"annotations": map[string]any{
				"title":           "Describe Antigravity MCP Tools",
				"readOnlyHint":    true,
				"destructiveHint": false,
				"openWorldHint":   false,
			},
		},
		{
			"name":        "mcp_call",
			"description": "通过统一中转直接调用本机 Antigravity 已配置的任意 stdio/HTTP MCP 工具（自动复用连接与鉴权，超长结果自动落盘可用 read_log 读取）",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"server":      map[string]any{"type": "string", "description": "MCP 服务名（与 ~/.gemini/config/mcp_config.json 一致）"},
					"tool":        map[string]any{"type": "string", "description": "要调用的工具名"},
					"arguments":   map[string]any{"type": "object", "description": "工具参数对象（按 mcp_describe 返回的 Schema 填写）"},
					"timeout_sec": map[string]any{"type": "integer", "description": "可选：调用超时秒数（默认 60，范围 5-300）"},
				},
				"required": []string{"server", "tool"},
			},
			"annotations": map[string]any{
				"title":           "Call Antigravity MCP Tool",
				"readOnlyHint":    false,
				"destructiveHint": true,
				"openWorldHint":   true,
			},
		},
	}
}
