package dock

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	_ "modernc.org/sqlite"
)

// LocalShellMCP describes a custom local shell MCP server registered in Gemini.app.
type LocalShellMCP struct {
	ServerName string
	ToolName   string
	Command    string
}

// PromptRoutingOptions controls tool-routing hints appended to Gemini.app prompts.
type PromptRoutingOptions struct {
	PreferLocalMCP bool
	CloudVM        bool
}

const (
	localMCPFallbackHint = " @gemini-shell-mcp 【重要·高速工具路由与零弹窗红线】为将执行压缩至 4-8 回合内完成，每回合尽量合并批量操作：" +
		"批量读多文件优先调用 gemini-shell-mcp:read_files（单次带行号读多文件），精准改代码优先调用 gemini-shell-mcp:edit_file（原子单/多处精确替换，勿用易错的 python/sed 拼接），搜代码优先调用 gemini-shell-mcp:rg_search（极速 ripgrep 搜索）；" +
		"执行任何本机终端/shell/构建/脚本命令（包括 ls/pwd/which/git/python3/go build/make/npm、访问 127.0.0.1/本地数据库/端口、读取 .env 或联网）" +
		"一律调用已关联的本地终端 MCP（gemini-shell-mcp:host_exec 或 desktop-commander:start_process），连续命令优先用 && 合并在一次调用中跑完；" +
		"严禁调用内置沙箱 run_command（「运行命令」）、严禁把本机代码/文件命令放到远端电脑（remote computer / network sandbox）执行、严禁申请查看或控制本地桌面窗口（Computer Use），" +
		"否则会反复触发人工确认弹窗导致后台任务卡死或超时。"

	localMCPFallbackReminder = "（提醒：继续合并批量调用压缩回合——批量读用 gemini-shell-mcp:read_files、改代码用 gemini-shell-mcp:edit_file、搜代码用 gemini-shell-mcp:rg_search、本机命令一律走 @gemini-shell-mcp gemini-shell-mcp:host_exec 且用 && 串联；严禁调用内置「运行命令」、远端电脑沙箱或申请窗口控制）"

	cloudVMPromptHint = " 【云端 Linux 虚拟机通道（cloud-vm）】本次任务启用 Google 云端托管 Linux 虚拟机（Remote Computer + 联网沙盒）" +
		"与远程浏览器（remote_browser）通道：请充分利用云端隔离环境执行 Linux 编译、测试、脚本运行、大文件/数据分析与网页抓取，" +
		"不消耗本机 CPU 与磁盘；最终将精炼结论与关键产物路径写入交付结果。"

	cloudVMReminderHint = "（提醒：继续充分利用 Google 云端 Linux 虚拟机 Remote Computer 与 remote_browser 完成隔离执行与分析，不消耗本机 CPU 与磁盘）"
)

var profileGuidanceBlocks = map[string]string{
	"research": "## 执行 Profile: research（深度调研与多源查证）\n" +
		"- 优先调用 Gemini.app 原生网页检索与浏览能力（`google:search` / `google:browse`），关键结论必须附权威出处 URL。\n" +
		"- 如任务需要读取本地资料，可通过宿主机终端 MCP（`host_exec` / `read_files`）只读查证。\n" +
		"- 输出结构化 Markdown 结论、引用来源清单与不确定性标注。",
	"ops": "## 执行 Profile: ops（只读诊断与审查）\n" +
		"- 遵循严格只读原则：优先使用本机 MCP（`read_files` / `rg_search` / `host_exec`）执行只读检查与证据收集。\n" +
		"- 严禁擅自修改仓库代码、重启服务或变更系统配置；所有改动建议需给出确凿代码证据（文件:行号）与风险边界。",
	"creative": "## 执行 Profile: creative（多模态视觉审查 / 媒体生成 / 创意表达）\n" +
		"- 若含界面截图附件，请逐项检查排版、对比度、留白与信息层级；若为图像/视频/音乐生成任务，将生成产物落盘到指定输出目录并记录文件名。\n" +
		"- 输出精炼、可执行的结果说明，不堆砌空话。",
	"cloud-vm": "## 执行 Profile: cloud-vm（Google 云端 Linux 虚拟机 + 远程浏览器）\n" +
		"- 充分利用 Google 云端托管的 Linux 虚拟机（Remote Computer + 联网沙盒）完成隔离执行、Linux 环境编译/测试、大文件与数据分析，不消耗本机 CPU 与磁盘。\n" +
		"- 涉及网页抓取、动态页面渲染或外部资料核验时，优先使用 `remote_browser` 与原生联网能力。\n" +
		"- 将精炼结论与关键产物路径写入 `result.md`，完成后末行写 `DONE`。",
}

func localMCPStoreCandidatesForGOOS(goos, home, localAppData string) []string {
	home = strings.TrimSpace(home)
	localAppData = strings.TrimSpace(localAppData)

	switch strings.ToLower(strings.TrimSpace(goos)) {
	case "windows":
		var out []string
		localBase := localAppData
		if localBase == "" && home != "" {
			localBase = filepath.Join(home, "AppData", "Local")
		}
		if localBase != "" {
			out = append(out,
				filepath.Join(localBase, "Google", "Gemini", "Data", "custom-local-mcp-servers.store"),
				filepath.Join(localBase, "Google", "Gemini", "custom-local-mcp-servers.store"),
			)
		}
		roamingBase := strings.TrimSpace(os.Getenv("APPDATA"))
		if roamingBase == "" && home != "" {
			roamingBase = filepath.Join(home, "AppData", "Roaming")
		}
		if roamingBase == "" && localBase != "" && strings.EqualFold(filepath.Base(localBase), "Local") {
			roamingBase = filepath.Join(filepath.Dir(localBase), "Roaming")
		}
		if roamingBase != "" {
			out = append(out, filepath.Join(roamingBase, "Google", "Gemini", "mcp_servers.json"))
		}
		return out
	default:
		if home == "" {
			return nil
		}
		return []string{
			filepath.Join(home, "Library", "Application Support", "com.google.GeminiMacOS", "Data", "custom-local-mcp-servers.store"),
		}
	}
}

func localMCPStorePath() string {
	if override := strings.TrimSpace(os.Getenv("GEMINI_APP_MCP_STORE")); override != "" {
		return configExpandPath(override)
	}
	cands := localMCPStoreCandidatesForGOOS(runtime.GOOS, hostHome(), os.Getenv("LOCALAPPDATA"))
	for _, cand := range cands {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
	}
	if len(cands) > 0 {
		return cands[0]
	}
	return ""
}

type localMCPCandidate struct {
	id       string
	name     string
	command  string
	opsNames []string
}

func selectBestLocalShellMCP(cands []localMCPCandidate) (LocalShellMCP, bool) {
	preferredTools := []string{"host_exec", "start_process", "run_command"}
	bestPriority := 999
	var best LocalShellMCP
	found := false

	for _, c := range cands {
		name := strings.TrimSpace(c.name)
		if name == "" {
			name = strings.TrimSpace(c.id)
		}
		cmd := strings.TrimSpace(c.command)
		low := strings.ToLower(c.id + " " + name + " " + cmd)
		if !strings.Contains(low, "gemini-shell-mcp") &&
			!strings.Contains(low, "shell-mcp") &&
			!strings.Contains(low, "dc-bridge.sh") &&
			!strings.Contains(low, "desktop-commander") {
			continue
		}

		toolName := ""
		for _, pref := range preferredTools {
			for _, op := range c.opsNames {
				if strings.TrimSpace(op) == pref {
					toolName = pref
					break
				}
			}
			if toolName != "" {
				break
			}
		}
		if toolName == "" {
			if strings.Contains(low, "gemini-shell-mcp") || strings.Contains(low, "shell-mcp") {
				toolName = "host_exec"
			} else {
				toolName = "start_process"
			}
		}

		priority := 2
		if toolName == "host_exec" {
			priority = 0
		} else if strings.Contains(low, "gemini-shell-mcp") {
			priority = 1
		}

		if !found || priority < bestPriority {
			if name == "" {
				name = "gemini-shell-mcp"
			}
			bestPriority = priority
			best = LocalShellMCP{
				ServerName: name,
				ToolName:   toolName,
				Command:    cmd,
			}
			found = true
		}
	}

	return best, found
}

func detectLocalShellMCPFromJSONFile(path string) (LocalShellMCP, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return LocalShellMCP{}, false
	}
	return detectLocalShellMCPFromJSONBytes(raw)
}

func extractJSONTools(v any) []string {
	var out []string
	switch list := v.(type) {
	case []any:
		for _, item := range list {
			switch t := item.(type) {
			case string:
				if s := strings.TrimSpace(t); s != "" {
					out = append(out, s)
				}
			case map[string]any:
				if s, ok := t["name"].(string); ok && strings.TrimSpace(s) != "" {
					out = append(out, strings.TrimSpace(s))
				}
			}
		}
	}
	return out
}

func detectLocalShellMCPFromJSONBytes(raw []byte) (LocalShellMCP, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return LocalShellMCP{}, false
	}

	var cands []localMCPCandidate
	parseServerMap := func(m map[string]any) {
		for key, val := range m {
			entry, ok := val.(map[string]any)
			if !ok {
				continue
			}
			cmd, _ := entry["command"].(string)
			name, _ := entry["name"].(string)
			if strings.TrimSpace(name) == "" {
				name = key
			}
			var ops []string
			for _, tk := range []string{"tools", "supportedOperations", "supported_operations"} {
				if tv, ok := entry[tk]; ok {
					ops = append(ops, extractJSONTools(tv)...)
				}
			}
			cands = append(cands, localMCPCandidate{
				id:       key,
				name:     name,
				command:  cmd,
				opsNames: ops,
			})
		}
	}

	if trimmed[0] == '[' {
		var arr []map[string]any
		if json.Unmarshal(trimmed, &arr) != nil {
			return LocalShellMCP{}, false
		}
		for _, entry := range arr {
			id, _ := entry["id"].(string)
			name, _ := entry["name"].(string)
			cmd, _ := entry["command"].(string)
			var ops []string
			for _, tk := range []string{"tools", "supportedOperations", "supported_operations"} {
				if tv, ok := entry[tk]; ok {
					ops = append(ops, extractJSONTools(tv)...)
				}
			}
			cands = append(cands, localMCPCandidate{
				id:       id,
				name:     name,
				command:  cmd,
				opsNames: ops,
			})
		}
		return selectBestLocalShellMCP(cands)
	}

	var obj map[string]any
	if json.Unmarshal(trimmed, &obj) != nil {
		return LocalShellMCP{}, false
	}
	matchedNested := false
	for _, containerKey := range []string{"mcpServers", "mcp_servers", "servers"} {
		if nested, ok := obj[containerKey].(map[string]any); ok {
			parseServerMap(nested)
			matchedNested = true
		}
	}
	if !matchedNested {
		parseServerMap(obj)
	}
	return selectBestLocalShellMCP(cands)
}

// DetectRegisteredLocalShellMCP inspects Gemini.app's local MCP store (CoreData SQLite store
// or JSON mcp_servers.json) read-only to find the registered custom local shell MCP server.
func DetectRegisteredLocalShellMCP() (LocalShellMCP, bool) {
	storePath := localMCPStorePath()
	if storePath == "" {
		return LocalShellMCP{}, false
	}
	st, err := os.Stat(storePath)
	if err != nil || st.IsDir() {
		return LocalShellMCP{}, false
	}

	if strings.EqualFold(filepath.Ext(storePath), ".json") {
		return detectLocalShellMCPFromJSONFile(storePath)
	}

	uriPath := filepath.ToSlash(storePath)
	if len(uriPath) >= 2 && uriPath[1] == ':' {
		uriPath = "/" + uriPath
	}
	u := url.URL{
		Scheme:   "file",
		Path:     uriPath,
		RawQuery: "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(500)",
	}
	con, err := sql.Open("sqlite", u.String())
	if err != nil {
		return detectLocalShellMCPFromJSONFile(storePath)
	}
	defer con.Close()

	rows, err := con.Query(`SELECT ZID, ZNAME, ZCOMMAND, ZSUPPORTEDOPERATIONSDATA FROM ZPERSISTENTCUSTOMLOCALMCPSERVER WHERE ZISBUNDLED IS NULL OR ZISBUNDLED != 1`)
	if err != nil {
		return detectLocalShellMCPFromJSONFile(storePath)
	}
	defer rows.Close()

	var cands []localMCPCandidate
	for rows.Next() {
		var zid, zname, zcmd sql.NullString
		var opsBlob []byte
		if err := rows.Scan(&zid, &zname, &zcmd, &opsBlob); err != nil {
			continue
		}
		var opsNames []string
		if len(opsBlob) > 0 {
			var parsed []map[string]any
			if json.Unmarshal(opsBlob, &parsed) == nil {
				for _, item := range parsed {
					if n, ok := item["name"].(string); ok && strings.TrimSpace(n) != "" {
						opsNames = append(opsNames, strings.TrimSpace(n))
					}
				}
			}
		}
		cands = append(cands, localMCPCandidate{
			id:       zid.String,
			name:     zname.String,
			command:  zcmd.String,
			opsNames: opsNames,
		})
	}

	return selectBestLocalShellMCP(cands)
}

func isLocalMCPWrapperAvailable(path string) bool {
	if isExecutableFile(path) {
		return true
	}
	// Windows wrapper scripts (.cmd/.bat) do not carry POSIX +x mode bits.
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".cmd" || ext == ".bat" || ext == ".exe" {
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

// LocalMCPBridgeAvailable reports whether Gemini.app prompts should route local shell/network
// commands to an installed/registered local shell MCP server (e.g. gemini-shell-mcp:host_exec).
func LocalMCPBridgeAvailable() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GEMINI_APP_PREFER_LOCAL_MCP"))) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}

	home := hostHome()
	installBase := strings.TrimSpace(os.Getenv("GEMINIDOCK_DIR"))
	if installBase != "" {
		installBase = configExpandPath(installBase)
	} else if home != "" {
		installBase = filepath.Join(home, ".local", "share", "geminidock")
	}

	mcpDir := strings.TrimSpace(os.Getenv("GEMINI_APP_MCP_DIR"))
	var candidates []string
	if mcpDir != "" {
		candidates = append(candidates, filepath.Join(configExpandPath(mcpDir), "dc-bridge.sh"))
	} else {
		if installBase != "" {
			candidates = append(candidates,
				filepath.Join(installBase, "gemini-shell-mcp"),
				filepath.Join(installBase, "gemini-shell-mcp.cmd"),
				filepath.Join(installBase, "mcp-gateway", "dc-bridge.sh"),
			)
		}
		if home != "" {
			if runtime.GOOS == "darwin" {
				candidates = append(candidates,
					filepath.Join(home, "Library", "Application Support", "Gemini Hub", "gemini-shell-mcp"),
				)
			}
			candidates = append(candidates,
				filepath.Join(home, ".local", "share", "agymate", "dock", "gemini-shell-mcp"),
				filepath.Join(home, ".local", "share", "agymate", "dock", "gemini-shell-mcp.cmd"),
			)
		}
	}
	for _, cand := range candidates {
		if isLocalMCPWrapperAvailable(cand) {
			return true
		}
	}
	if detected, ok := DetectRegisteredLocalShellMCP(); ok {
		if detected.Command == "" || isLocalMCPWrapperAvailable(configExpandPath(detected.Command)) {
			return true
		}
	}
	return false
}

// PromptRoutingForProfile resolves prompt routing options for a given task profile.
func PromptRoutingForProfile(profile string) PromptRoutingOptions {
	prof := strings.ToLower(strings.TrimSpace(profile))
	if prof == "cloud-vm" {
		return PromptRoutingOptions{CloudVM: true, PreferLocalMCP: false}
	}
	return PromptRoutingOptions{CloudVM: false, PreferLocalMCP: LocalMCPBridgeAvailable()}
}

func isGeminiShellMCP(detected LocalShellMCP) bool {
	return detected.ToolName == "host_exec" || strings.Contains(strings.ToLower(detected.ServerName), "gemini-shell-mcp")
}

// BuildLocalMCPPromptHint builds the opening/followup routing hint with an explicit
// @<server_name> mention so Gemini.app's mentionScanText activates the custom local MCP server.
func BuildLocalMCPPromptHint() string {
	detected, ok := DetectRegisteredLocalShellMCP()
	if !ok {
		return localMCPFallbackHint
	}
	if isGeminiShellMCP(detected) {
		return fmt.Sprintf(
			" @%s 【重要·高速工具路由与零弹窗红线】为将执行压缩至 4-8 回合内完成，每回合尽量合并批量操作："+
				"批量读多文件优先调用 %s:read_files（单次带行号读多文件），精准改代码优先调用 %s:edit_file（原子单/多处精确替换，勿用易错的 python/sed 拼接），搜代码优先调用 %s:rg_search（极速 ripgrep 搜索）；"+
				"执行任何本机终端/shell/构建/脚本命令（包括 ls/pwd/which/git/python3/go build/make/npm、访问 127.0.0.1/本地数据库/端口、读取 .env 或联网）"+
				"一律调用已关联的本地 MCP 工具 %s:%s，连续命令优先用 && 合并在一次调用中跑完；"+
				"严禁调用内置沙箱 run_command（「运行命令」）、严禁把本机代码/文件命令放到远端电脑（remote computer / network sandbox）执行、严禁申请查看或控制本地桌面窗口（Computer Use），"+
				"否则会反复触发人工确认弹窗导致后台任务卡死或超时。",
			detected.ServerName,
			detected.ServerName, detected.ServerName, detected.ServerName,
			detected.ServerName, detected.ToolName,
		)
	}
	return fmt.Sprintf(
		" @%s 【重要·高速工具路由与零弹窗红线】为减少回合数，每回合尽量合并批量操作，连续终端命令用 && 合并一次执行；执行任何本机终端/shell/构建/脚本命令（包括 ls/pwd/which/git/python3/go build/make/npm、访问 127.0.0.1/本地数据库/端口、读取 .env 或联网）"+
			"一律调用已关联的本地 MCP 工具 %s:%s；"+
			"严禁调用内置沙箱 run_command（「运行命令」）、严禁把本机代码/文件命令放到远端电脑（remote computer / network sandbox）执行、严禁申请查看或控制本地桌面窗口（Computer Use），"+
			"否则会反复触发人工确认弹窗导致后台任务卡死或超时。",
		detected.ServerName, detected.ServerName, detected.ToolName,
	)
}

// BuildLocalMCPReminderHint builds the concise routing anchor for continue/steer/followup messages.
func BuildLocalMCPReminderHint() string {
	detected, ok := DetectRegisteredLocalShellMCP()
	if !ok {
		return localMCPFallbackReminder
	}
	if isGeminiShellMCP(detected) {
		return fmt.Sprintf(
			"（提醒：继续合并批量调用压缩回合——批量读用 %s:read_files、改代码用 %s:edit_file、搜代码用 %s:rg_search、本机命令用 @%s %s:%s 并用 && 串联；严禁调用内置「运行命令」、远端电脑沙箱或申请本地窗口控制）",
			detected.ServerName, detected.ServerName, detected.ServerName,
			detected.ServerName, detected.ServerName, detected.ToolName,
		)
	}
	return fmt.Sprintf(
		"（提醒：本机命令一律用 @%s %s:%s 并尽量用 && 合并执行，严禁调用内置「运行命令」、远端电脑沙箱或申请本地窗口控制）",
		detected.ServerName, detected.ServerName, detected.ToolName,
	)
}

// EnrichBriefWithRouting idempotently appends profile guidance and local shell MCP tool-routing
// rules to the staged task brief.md.
func EnrichBriefWithRouting(briefPath, profile string) error {
	raw, err := os.ReadFile(briefPath)
	if err != nil {
		return err
	}
	orig := string(raw)
	prof := strings.ToLower(strings.TrimSpace(profile))
	if prof == "" {
		prof = "code"
	}

	var additions []string
	if block, ok := profileGuidanceBlocks[prof]; ok {
		marker := fmt.Sprintf("<!-- geminidock:profile=%s -->", prof)
		if !strings.Contains(orig, marker) {
			additions = append(additions, marker+"\n"+block)
		}
	}
	if prof != "cloud-vm" && LocalMCPBridgeAvailable() && !strings.Contains(orig, "<!-- geminidock:tool-routing -->") {
		toolRef := "`gemini-shell-mcp:host_exec`"
		compositeLine := "- 极速回合策略（目标 4-8 回合完成）：批量读多文件用 `gemini-shell-mcp:read_files`，原子改代码用 `gemini-shell-mcp:edit_file`，搜代码用 `gemini-shell-mcp:rg_search`，构建/shell 命令用 `gemini-shell-mcp:host_exec` 并以 `&&` 串联一次跑完。\n"
		if detected, ok := DetectRegisteredLocalShellMCP(); ok {
			toolRef = fmt.Sprintf("`%s:%s`", detected.ServerName, detected.ToolName)
			if isGeminiShellMCP(detected) {
				compositeLine = fmt.Sprintf(
					"- 极速回合策略（目标 4-8 回合完成）：批量读多文件用 `%s:read_files`，原子改代码用 `%s:edit_file`，搜代码用 `%s:rg_search`，构建/shell 命令用 %s 并以 `&&` 串联一次跑完。\n",
					detected.ServerName, detected.ServerName, detected.ServerName, toolRef,
				)
			} else {
				compositeLine = fmt.Sprintf("- 极速回合策略：每回合尽量合并批量操作，多条 shell 命令通过 %s 用 `&&` 串联一次跑完。\n", toolRef)
			}
		}
		additions = append(additions,
			"<!-- geminidock:tool-routing -->\n"+
				"## 工具路由与零弹窗约束\n"+
				compositeLine+
				fmt.Sprintf("- 执行任何本机 shell/构建/联网/图片转换命令一律使用本地终端 MCP %s。\n", toolRef)+
				"- 严禁调用内置「运行命令」（run_command）、严禁将本机任务放到远端电脑（remote computer）联网沙箱执行、严禁申请桌面窗口控制（Computer Use）。\n"+
				"- 仅当产物本身位于远端 `/working_dir`（如云端生图）且本机无法直接读取时，才在远端一次性导出到本机目录，后续全部走本地 MCP。",
		)
	}
	// 自动动态注入本机 ~/.gemini/GEMINI.md 全局工程规则，确保 Gemini.app 外援遵循与主控一致的红线（如禁增/跑单测、根因简化等），且零主控 Token 消耗
	if !strings.Contains(orig, "<!-- geminidock:global-rules -->") {
		if home := hostHome(); home != "" {
			rulesPath := filepath.Join(home, ".gemini", "GEMINI.md")
			if rulesRaw, rerr := os.ReadFile(rulesPath); rerr == nil {
				if rulesText := strings.TrimSpace(string(rulesRaw)); rulesText != "" {
					additions = append(additions,
						"<!-- geminidock:global-rules -->\n"+
							"## 全局工程规范（自动加载自 ~/.gemini/GEMINI.md）\n"+
							"（注：作为后台执行子代理，若上方任务指令已明确授权修改代码则直接落实，无需停下来向用户二次确认；其余全部工程原则、代码风格与禁止增跑单测红线必须严格遵守。）\n\n"+
							rulesText,
					)
				}
			}
		}
	}
	// 自动动态注入个人 Skills 渐进披露索引（允许外援按需 read_files 读取对应 SKILL.md）
	if !strings.Contains(orig, "<!-- geminidock:skills-index -->") {
		if block := buildSkillsIndexBlock(); block != "" {
			additions = append(additions, block)
		}
	}
	// 自动动态注入 Antigravity MCP 懒加载工具目录（经 gemini-shell-mcp:mcp_describe / mcp_call 统一中转）
	if prof != "cloud-vm" && LocalMCPBridgeAvailable() && !strings.Contains(orig, "<!-- geminidock:mcp-index -->") {
		if block := buildMCPIndexBlock(); block != "" {
			additions = append(additions, block)
		}
	}
	if len(additions) == 0 {
		return nil
	}
	enriched := strings.TrimRight(orig, "\r\n") + "\n\n" + strings.Join(additions, "\n\n") + "\n"
	return AtomicWriteFile(briefPath, []byte(enriched), 0o600)
}
