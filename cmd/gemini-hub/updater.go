package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/realchendahuang/AgyMate/internal/version"
)

const defaultGitHubRepo = "git-blame-cat/AgyMate"

type updateInfo struct {
	CheckedAt  string `json:"checkedAt"`
	Current    string `json:"current"`
	Latest     string `json:"latest,omitempty"`
	HasUpdate  bool   `json:"hasUpdate"`
	CanInstall bool   `json:"canInstall"`
	ReleaseURL string `json:"releaseUrl,omitempty"`
	Notes      string `json:"notes,omitempty"`
	ZipURL     string `json:"zipUrl,omitempty"`
	ZipSHAURL  string `json:"zipShaUrl,omitempty"`
	Error      string `json:"error,omitempty"`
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
		Body       string `json:"body"`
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
	info.Notes = strings.TrimSpace(matched.Body)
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
	// 服务端同样强制校验 CanInstall 与 ZipSHAURL，防止绕过前端直调接口跳过 SHA-256 校验
	if !info.HasUpdate || !info.CanInstall || info.ZipURL == "" || info.ZipSHAURL == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "未找到带完整校验文件的可安装更新包"})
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

	// 仅在父进程确认为 Gemini Hub GUI 时向其发 SIGTERM，等待优雅释放 guardian.lock 后再拉起新版
	appPath := a.appPath
	parentPID := os.Getppid()
	go func() {
		time.Sleep(400 * time.Millisecond)
		relaunchScript := `pcomm="$(ps -o comm= -p "$1" 2>/dev/null || true)"; case "$pcomm" in *"Gemini Hub"*) kill -TERM "$1" 2>/dev/null || true; i=0; while [ "$i" -lt 50 ] && kill -0 "$1" 2>/dev/null; do sleep 0.1; i=$((i + 1)); done ;; esac; open "$2"`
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
