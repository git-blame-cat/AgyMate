package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/realchendahuang/AgyMate/internal/dock"
	"github.com/realchendahuang/AgyMate/internal/version"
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

func (a *hubApp) collectStatus(ctx context.Context) statusSnapshot {
	a.mu.RLock()
	lastAX := a.lastAX
	lastUp := a.lastUpdate
	a.mu.RUnlock()

	gem := a.collectGeminiAppStatus(lastAX)
	hd := collectHostDaemonStatus(ctx, a.cliPath)
	sec := a.collectSecurityStatus(lastAX)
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

func (a *hubApp) readGeminiAppBundleInfo() (installed bool, ver, bundleID string) {
	plistPath := "/Applications/Gemini.app/Contents/Info.plist"
	st, err := os.Stat(plistPath)
	if err != nil {
		return false, "", ""
	}
	a.gemInfoMu.Lock()
	defer a.gemInfoMu.Unlock()
	// 仅在 Info.plist mtime 变化时读取一次，避免每 6s 轮询重复 fork defaults
	if a.gemInfoChecked && st.ModTime().Equal(a.gemInfoMtime) {
		return true, a.gemInfoVersion, a.gemInfoBundle
	}
	if out, derr := exec.Command("defaults", "read", "/Applications/Gemini.app/Contents/Info", "CFBundleShortVersionString").Output(); derr == nil {
		a.gemInfoVersion = strings.TrimSpace(string(out))
	}
	if out, derr := exec.Command("defaults", "read", "/Applications/Gemini.app/Contents/Info", "CFBundleIdentifier").Output(); derr == nil {
		a.gemInfoBundle = strings.TrimSpace(string(out))
	}
	a.gemInfoMtime = st.ModTime()
	a.gemInfoChecked = true
	return true, a.gemInfoVersion, a.gemInfoBundle
}

func (a *hubApp) collectGeminiAppStatus(lastAX *axCheckResult) geminiAppStatus {
	st := geminiAppStatus{}
	st.Installed, st.Version, st.BundleID = a.readGeminiAppBundleInfo()
	if out, err := exec.Command("pgrep", "-x", "Gemini").Output(); err == nil {
		lines := strings.Fields(strings.TrimSpace(string(out)))
		if len(lines) > 0 {
			st.Running = true
			if pid, perr := strconv.Atoi(lines[0]); perr == nil {
				st.PID = pid
			}
		}
	}
	if raw, err := os.ReadFile(filepath.Join(a.stateDir, "gemini-app-health.json")); err == nil {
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
	home := dock.HostHomeDir()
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

func (a *hubApp) collectSecurityStatus(lastAX *axCheckResult) securityStatus {
	sec := securityStatus{
		FullDiskAccess: probeFullDiskAccess(),
		Accessibility:  "unknown",
		AppCodesign:    a.appCodesign,
		CLICodesign:    a.cliCodesign,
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
	home := dock.HostHomeDir()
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
