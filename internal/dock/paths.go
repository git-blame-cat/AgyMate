package dock

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	defaultGeminiAppPath        = "/Applications/Gemini.app"
	defaultGeminiHubAppBinDir   = "/Applications/GeminiHub.app/Contents/MacOS"
	defaultAccountConfigRelPath = "Library/Application Support/com.google.GeminiMacOS/account_config"
)

// HostHomeDir returns the current user's home directory without relying on external config packages.
func HostHomeDir() string {
	if h := strings.TrimSpace(os.Getenv("HOME")); h != "" {
		return h
	}
	if h, err := os.UserHomeDir(); err == nil && strings.TrimSpace(h) != "" {
		return h
	}
	return strings.TrimSpace(os.Getenv("USERPROFILE"))
}

// ExpandPath expands leading ~/ or ~ against HostHomeDir.
func ExpandPath(p string) string {
	if p == "~" {
		return HostHomeDir()
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		return filepath.Join(HostHomeDir(), p[2:])
	}
	return p
}

// DefaultDataDir resolves the unified Gemini Hub root data directory.
// Priority: GEMINI_HUB_DATA_DIR -> dirname(AGYMATE_CONFIG) -> dirname(AGYMATE_STATE)
// -> ~/Library/Application Support/Gemini Hub (macOS) or ~/.local/share/gemini-hub.
func DefaultDataDir() string {
	if env := strings.TrimSpace(os.Getenv("GEMINI_HUB_DATA_DIR")); env != "" {
		return ExpandPath(env)
	}
	if env := strings.TrimSpace(os.Getenv("AGYMATE_CONFIG")); env != "" {
		return filepath.Dir(ExpandPath(env))
	}
	if env := strings.TrimSpace(os.Getenv("AGYMATE_STATE")); env != "" {
		return filepath.Dir(ExpandPath(env))
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(HostHomeDir(), "Library", "Application Support", "Gemini Hub")
	}
	return filepath.Join(HostHomeDir(), ".local", "share", "gemini-hub")
}

// DefaultStateDir resolves the persistent state directory for Gemini Hub Dock.
// Priority: explicit override -> AGYMATE_DOCK_STATE_DIR -> GEMINI_APP_RUN_STATE_DIR
// -> <DefaultDataDir>/state.
func DefaultStateDir(override string) string {
	if s := strings.TrimSpace(override); s != "" {
		return ExpandPath(s)
	}
	if env := strings.TrimSpace(os.Getenv("AGYMATE_DOCK_STATE_DIR")); env != "" {
		return ExpandPath(env)
	}
	if env := strings.TrimSpace(os.Getenv("GEMINI_APP_RUN_STATE_DIR")); env != "" {
		return ExpandPath(env)
	}
	return filepath.Join(DefaultDataDir(), "state")
}

// DefaultMCPCacheDir returns the Gemini Hub owned cache directory for external MCP tool schemas.
func DefaultMCPCacheDir() string {
	if env := strings.TrimSpace(os.Getenv("GEMINI_HUB_MCP_CACHE_DIR")); env != "" {
		return ExpandPath(env)
	}
	return filepath.Join(DefaultDataDir(), "mcp-cache")
}

// DefaultLogDir returns the unified log directory (~/Library/Logs/Gemini Hub on macOS).
func DefaultLogDir() string {
	if runtime.GOOS == "darwin" {
		return filepath.Join(HostHomeDir(), "Library", "Logs", "Gemini Hub")
	}
	return filepath.Join(DefaultStateDir(""), "logs")
}

// ResolveHubBinary returns the path to the unified gemini-hub CLI/server binary.
func ResolveHubBinary(explicit string) string {
	if p := strings.TrimSpace(explicit); p != "" {
		return ExpandPath(p)
	}
	if exe, err := os.Executable(); err == nil && strings.TrimSpace(exe) != "" {
		base := filepath.Base(exe)
		if base == "gemini-hub" || base == "gemini-hub.exe" {
			if realPath, rerr := filepath.EvalSymlinks(exe); rerr == nil {
				return realPath
			}
			return exe
		}
		sibling := filepath.Join(filepath.Dir(exe), "gemini-hub")
		if st, serr := os.Stat(sibling); serr == nil && !st.IsDir() {
			return sibling
		}
	}
	if runtime.GOOS == "darwin" {
		bundled := filepath.Join(defaultGeminiHubAppBinDir, "gemini-hub")
		if st, err := os.Stat(bundled); err == nil && !st.IsDir() {
			return bundled
		}
	}
	if lp, err := exec.LookPath("gemini-hub"); err == nil && strings.TrimSpace(lp) != "" {
		return lp
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(defaultGeminiHubAppBinDir, "gemini-hub")
	}
	return filepath.Join(HostHomeDir(), ".local", "bin", "gemini-hub")
}

// BundledHelperPath returns the prebuilt gemini-ax-helper inside GeminiHub.app if present.
func BundledHelperPath() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	candidates := make([]string, 0, 2)
	if exe, err := os.Executable(); err == nil && strings.TrimSpace(exe) != "" {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "gemini-ax-helper"))
	}
	candidates = append(candidates, filepath.Join(defaultGeminiHubAppBinDir, "gemini-ax-helper"))
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode().Perm()&0o111 != 0 {
			return p
		}
	}
	return ""
}

// DefaultHelperCachePath returns where the compiled native Swift helper lives.
func DefaultHelperCachePath() string {
	if env := strings.TrimSpace(os.Getenv("AGYMATE_DOCK_HELPER_BIN")); env != "" {
		return ExpandPath(env)
	}
	if env := strings.TrimSpace(os.Getenv("GEMINI_APP_RUN_HELPER_BIN")); env != "" {
		return ExpandPath(env)
	}
	if bundled := BundledHelperPath(); bundled != "" {
		return bundled
	}
	return filepath.Join(DefaultDataDir(), "gemini-ax-helper")
}

// DefaultParentRoots returns recommended parent project directories to pre-connect.
func DefaultParentRoots(override []string) []string {
	if len(override) > 0 {
		out := make([]string, 0, len(override))
		for _, r := range override {
			if s := strings.TrimSpace(r); s != "" {
				out = append(out, ExpandPath(s))
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if raw := strings.TrimSpace(os.Getenv("GEMINI_APP_RUN_PARENT_ROOTS")); raw != "" {
		fields := strings.FieldsFunc(raw, func(r rune) bool { return r == ':' || r == ',' })
		out := make([]string, 0, len(fields))
		for _, f := range fields {
			if s := strings.TrimSpace(f); s != "" {
				out = append(out, ExpandPath(s))
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	home := hostHome()
	return []string{
		filepath.Join(home, "work"),
		filepath.Join(home, "Projects"),
	}
}

func hostHome() string {
	return HostHomeDir()
}

// CanonicalPath expands ~, resolves absolute path, and follows symlinks when possible.
func CanonicalPath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = ExpandPath(s)
	if abs, err := filepath.Abs(s); err == nil {
		s = abs
	}
	if resolved, err := filepath.EvalSymlinks(s); err == nil {
		return resolved
	}
	return filepath.Clean(s)
}

// ResolveContainedPath joins relParts under baseDir and guarantees the resulting path
// (including after symlink resolution of any existing ancestor/target) stays strictly
// inside baseDir.
func ResolveContainedPath(baseDir string, relParts ...string) (string, error) {
	base := strings.TrimSpace(baseDir)
	if base == "" || strings.ContainsRune(base, '\x00') {
		return "", fmt.Errorf("基础目录无效")
	}
	absBase, err := filepath.Abs(ExpandPath(base))
	if err != nil {
		return "", fmt.Errorf("解析基础目录失败：%w", err)
	}
	absBase = filepath.Clean(absBase)
	if len(relParts) == 0 {
		return "", fmt.Errorf("目标相对路径不能为空")
	}
	joinedParts := make([]string, 0, len(relParts)+1)
	joinedParts = append(joinedParts, absBase)
	for _, part := range relParts {
		if part == "" || strings.ContainsRune(part, '\x00') {
			return "", fmt.Errorf("目标路径片段无效")
		}
		if filepath.IsAbs(part) || strings.ContainsAny(part, `/\`) || part == "." || part == ".." || strings.Contains(part, "..") {
			return "", fmt.Errorf("目标路径片段越界：%q", part)
		}
		joinedParts = append(joinedParts, part)
	}
	target := filepath.Clean(filepath.Join(joinedParts...))
	return EnsurePathWithin(absBase, target)
}

// EnsurePathWithin verifies target stays strictly inside baseDir, both lexically and
// after resolving symlinks on baseDir and the nearest existing ancestor of target.
func EnsurePathWithin(baseDir, target string) (string, error) {
	if strings.TrimSpace(baseDir) == "" || strings.TrimSpace(target) == "" ||
		strings.ContainsRune(baseDir, '\x00') || strings.ContainsRune(target, '\x00') {
		return "", fmt.Errorf("路径不能为空或包含空字节")
	}
	absBase, err := filepath.Abs(ExpandPath(baseDir))
	if err != nil {
		return "", fmt.Errorf("解析基础目录失败：%w", err)
	}
	absTarget, err := filepath.Abs(ExpandPath(target))
	if err != nil {
		return "", fmt.Errorf("解析目标路径失败：%w", err)
	}
	absBase = filepath.Clean(absBase)
	absTarget = filepath.Clean(absTarget)

	if !isStrictSubpath(absBase, absTarget) {
		return "", fmt.Errorf("路径逃逸出允许边界：%s", target)
	}

	realBase := resolveExistingPrefix(absBase)
	realTarget := resolveExistingPrefix(absTarget)
	if !isStrictSubpath(realBase, realTarget) {
		return "", fmt.Errorf("路径（解析符号链接后）逃逸出允许边界：%s", target)
	}
	return absTarget, nil
}

func isStrictSubpath(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." || filepath.IsAbs(rel) {
		return false
	}
	if strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return true
}

func resolveExistingPrefix(p string) string {
	cur := filepath.Clean(p)
	var suffix []string
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := make([]string, 0, len(suffix)+1)
			parts = append(parts, resolved)
			for i := len(suffix) - 1; i >= 0; i-- {
				parts = append(parts, suffix[i])
			}
			return filepath.Clean(filepath.Join(parts...))
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(p)
		}
		suffix = append(suffix, filepath.Base(cur))
		cur = parent
	}
}

// ValidateWritableOutputDir ensures an output directory is safe to create/write into,
// rejecting filesystem roots, user home itself, ancestors of home, and system directories.
func ValidateWritableOutputDir(rawDir string) (string, error) {
	trimmed := strings.TrimSpace(rawDir)
	if trimmed == "" || strings.ContainsRune(trimmed, '\x00') {
		return "", fmt.Errorf("输出目录路径无效")
	}
	expanded := ExpandPath(trimmed)
	abs, err := filepath.Abs(expanded)
	if err != nil {
		return "", fmt.Errorf("解析输出目录失败：%w", err)
	}
	abs = filepath.Clean(abs)
	if abs == filepath.Dir(abs) {
		return "", fmt.Errorf("拒绝使用文件系统根目录作为输出目录：%s", abs)
	}
	realTarget := resolveExistingPrefix(abs)
	if realTarget == filepath.Dir(realTarget) {
		return "", fmt.Errorf("拒绝使用文件系统根目录作为输出目录：%s", realTarget)
	}

	home := hostHome()
	if home != "" {
		realHome := resolveExistingPrefix(home)
		if realTarget == realHome || isStrictSubpath(realTarget, realHome) {
			return "", fmt.Errorf("拒绝使用用户主目录或其父目录作为输出目录：%s", abs)
		}
	}

	tempRoot := resolveExistingPrefix(os.TempDir())
	if realTarget == tempRoot {
		return "", fmt.Errorf("拒绝直接使用系统临时根目录作为输出目录：%s", abs)
	}

	blockedRoots := []string{
		"/etc", "/private/etc",
		"/var", "/private/var",
		"/usr", "/bin", "/sbin",
		"/System", "/Library", "/Applications", "/opt",
		"/tmp", "/private/tmp", "/private",
		"/Users", "/home", "/root",
	}
	for _, b := range blockedRoots {
		if strings.EqualFold(abs, b) || strings.EqualFold(realTarget, b) {
			return "", fmt.Errorf("拒绝使用系统目录作为输出目录：%s", abs)
		}
	}

	if fi, serr := os.Lstat(abs); serr == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			st, err2 := os.Stat(abs)
			if err2 != nil || !st.IsDir() {
				return "", fmt.Errorf("输出目录符号链接无效或不是目录：%s", abs)
			}
		} else if !fi.IsDir() {
			return "", fmt.Errorf("输出路径已存在且不是目录：%s", abs)
		}
	}
	return abs, nil
}

// AtomicWriteFile writes data to path via a temp file in the same directory and atomic rename.
func AtomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// WriteJSONAtomic marshals v with indentation and writes it atomically.
func WriteJSONAtomic(path string, v any, perm os.FileMode) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return AtomicWriteFile(path, raw, perm)
}

func trimJSONLLines(path string, keep int) {
	all, err := os.ReadFile(path)
	if err != nil {
		return
	}
	trimmed := strings.TrimRight(string(all), "\n")
	if trimmed == "" {
		return
	}
	lines := strings.Split(trimmed, "\n")
	if len(lines) <= keep {
		return
	}
	kept := strings.Join(lines[len(lines)-keep:], "\n") + "\n"
	_ = AtomicWriteFile(path, []byte(kept), 0o600)
}

// ReadJSONFile reads JSON from path into dst. Returns false if file doesn't exist or fails to parse.
func ReadJSONFile(path string, dst any) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return json.Unmarshal(raw, dst) == nil
}

// AccountConfigPath returns the path to Gemini.app's protobuf account_config file.
func AccountConfigPath() string {
	if custom, ok := os.LookupEnv("GEMINI_APP_RUN_ACCOUNT_CONFIG"); ok {
		trimmed := strings.TrimSpace(custom)
		if trimmed == "" {
			return ""
		}
		return CanonicalPath(trimmed)
	}
	if customPlist := strings.TrimSpace(os.Getenv("GEMINI_APP_RUN_PLIST")); customPlist != "" {
		return ""
	}
	return filepath.Join(hostHome(), defaultAccountConfigRelPath)
}

// ResolveActiveUserAlias resolves Gemini.app's active account alias (e.g. "user1", "user2")
// without spawning external processes.
func ResolveActiveUserAlias() string {
	for _, k := range []string{"AGYMATE_DOCK_USER_ALIAS", "GEMINI_APP_RUN_USER_ALIAS"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	p := AccountConfigPath()
	if p == "" {
		return ""
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return ParseActiveUserAliasFromProtobuf(raw)
}

// ParseActiveUserAliasFromProtobuf extracts field 4 (active_user_alias) from
// Gemini.app's protobuf argo.auth.AccountManagerConfig binary without external deps.
func ParseActiveUserAliasFromProtobuf(data []byte) string {
	offset := 0
	var activeAlias string
	for offset < len(data) {
		tag, next, ok := readProtobufVarint(data, offset)
		if !ok {
			return ""
		}
		offset = next
		fieldNum := tag >> 3
		wireType := tag & 0x7
		if fieldNum == 0 {
			return ""
		}
		switch wireType {
		case 0: // varint
			_, next, ok = readProtobufVarint(data, offset)
			if !ok {
				return ""
			}
			offset = next
		case 1: // 64-bit
			if len(data)-offset < 8 {
				return ""
			}
			offset += 8
		case 2: // length-delimited
			length, next, ok := readProtobufVarint(data, offset)
			if !ok || length > uint64(len(data)-next) {
				return ""
			}
			start := next
			end := next + int(length)
			offset = end
			if fieldNum == 4 {
				if length == 0 {
					activeAlias = ""
				} else {
					raw := data[start:end]
					if !utf8.Valid(raw) {
						return ""
					}
					s := string(raw)
					trimmed := strings.TrimSpace(s)
					if trimmed == "" || trimmed != s || !isPrintableASCII(trimmed) {
						return ""
					}
					activeAlias = trimmed
				}
			}
		case 5: // 32-bit
			if len(data)-offset < 4 {
				return ""
			}
			offset += 4
		default:
			return ""
		}
	}
	return activeAlias
}

func readProtobufVarint(data []byte, offset int) (uint64, int, bool) {
	var result uint64
	var shift uint
	for offset < len(data) {
		b := data[offset]
		offset++
		if shift == 63 && b > 1 {
			return 0, offset, false
		}
		result |= uint64(b&0x7F) << shift
		if (b & 0x80) == 0 {
			return result, offset, true
		}
		shift += 7
		if shift > 63 {
			return 0, offset, false
		}
	}
	return 0, offset, false
}

func isPrintableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7E {
			return false
		}
	}
	return true
}

// FormatDuration formats seconds concisely as 1h02m03s / 2m05s / 12s.
func FormatDuration(sec float64) string {
	s := int64(sec)
	if s < 0 {
		s = 0
	}
	m, remS := s/60, s%60
	h, remM := m/60, m%60
	if h > 0 {
		return fmt.Sprintf("%dh%02dm%02ds", h, remM, remS)
	}
	if m > 0 {
		return fmt.Sprintf("%dm%02ds", m, remS)
	}
	return fmt.Sprintf("%ds", remS)
}

// ParsePSEtimeSec parses macOS/POSIX `ps -o etime=` output ([[dd-]hh:]mm:ss) into seconds.
func ParsePSEtimeSec(raw string) float64 {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	days := 0
	if dPart, rest, ok := strings.Cut(s, "-"); ok {
		d, err := strconv.Atoi(strings.TrimSpace(dPart))
		if err != nil || d < 0 {
			return 0
		}
		days = d
		s = rest
	}
	parts := strings.Split(s, ":")
	nums := make([]int, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || n < 0 {
			return 0
		}
		nums = append(nums, n)
	}
	var hours, mins, secs int
	switch len(nums) {
	case 2:
		mins, secs = nums[0], nums[1]
	case 3:
		hours, mins, secs = nums[0], nums[1], nums[2]
	default:
		return 0
	}
	return float64(days*86400 + hours*3600 + mins*60 + secs)
}

func envFloat(key string, defVal, minVal float64) float64 {
	if raw := strings.TrimSpace(os.Getenv(key)); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil {
			if v < minVal {
				return minVal
			}
			return v
		}
	}
	return defVal
}

func envInt(key string, defVal, minVal int) int {
	if raw := strings.TrimSpace(os.Getenv(key)); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil {
			if v < minVal {
				return minVal
			}
			return v
		}
	}
	return defVal
}
