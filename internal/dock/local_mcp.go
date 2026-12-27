package dock

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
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
	localMCPFallbackHint = " @gemini-shell-mcp 【重要·终端工具路由与零弹窗红线】执行任何本机终端/shell/脚本命令（包括 ls/pwd/which/git/python3/go test/build/make/npm、访问 127.0.0.1/本地数据库/端口、读取 .env 或联网）" +
		"一律调用已关联的本地终端 MCP（gemini-shell-mcp:host_exec 或 desktop-commander:start_process）；" +
		"严禁调用内置沙箱 run_command（「运行命令」）、严禁把本机代码/文件命令放到远端电脑（remote computer / network sandbox）执行、严禁申请查看或控制本地桌面窗口（Computer Use），" +
		"否则会反复触发人工确认弹窗导致后台任务卡死或超时。"

	localMCPFallbackReminder = "（提醒：本机命令一律走 @gemini-shell-mcp 本地终端 MCP，严禁调用内置「运行命令」、远端电脑沙箱或申请窗口控制）"

	cloudVMPromptHint = " 【云端 Linux 虚拟机通道（cloud-vm）】本次任务启用 Google 云端托管 Linux 虚拟机（Remote Computer + 联网沙盒）" +
		"与远程浏览器（remote_browser）通道：请充分利用云端隔离环境执行 Linux 编译、测试、脚本运行、大文件/数据分析与网页抓取，" +
		"不消耗本机 CPU 与磁盘；最终将精炼结论与关键产物路径写入交付结果。"

	cloudVMReminderHint = "（提醒：继续充分利用 Google 云端 Linux 虚拟机 Remote Computer 与 remote_browser 完成隔离执行与分析，不消耗本机 CPU 与磁盘）"
)

var profileGuidanceBlocks = map[string]string{
	"research": "## 执行 Profile: research（深度调研与多源查证）\n" +
		"- 优先调用 Gemini.app 原生网页检索与浏览能力（`google:search` / `google:browse`），关键结论必须附权威出处 URL。\n" +
		"- 如任务需要本机只读个人上下文，可通过宿主机终端 MCP（`host_exec`）按需调用只读命令 `feishu-context` 或 `wechat-context`。\n" +
		"- 输出结构化 Markdown 结论、引用来源清单与不确定性标注。",
	"ops": "## 执行 Profile: ops（本机运维与只读巡检）\n" +
		"- 遵循只读优先原则：优先使用本机 MCP 或通过 `host_exec` 执行 `dotbox tidy`、`dotbox hosts`、`dotbox doctor` 及只读系统诊断命令。\n" +
		"- 严禁擅自重启服务、修改系统配置或清理数据；所有改动建议需给出可复核命令与风险边界。",
	"colab": "## 执行 Profile: colab（Google Colab GPU/TPU 算力卸载）\n" +
		"- 涉及训练、微调、重推理或大规模数据处理时，优先通过 `host_exec` 使用 `colab-safe` 卸载至无头 Google Colab GPU/TPU（T4/L4/A100/H100/TPU）。\n" +
		"- 标准流程：本地准备自包含脚本与小样本校验 -> `colab-safe` 同步并执行 -> 回收结果/日志/模型权重至项目目录 -> 在 `result.md` 写明算力规格与产物路径。",
	"creative": "## 执行 Profile: creative（多模态视觉审查 / 媒体生成 / 创意表达）\n" +
		"- 若含界面截图附件，请按 Tone UI v1.3 视觉规范逐项检查排版、对比度、留白与信息层级；若为图像/视频/音乐生成任务，将生成产物落盘到指定输出目录并记录文件名。\n" +
		"- 输出精炼、可执行的结果说明，不堆砌空话。",
	"cloud-vm": "## 执行 Profile: cloud-vm（Google 云端 Linux 虚拟机 + 远程浏览器）\n" +
		"- 充分利用 Google 云端托管的 Linux 虚拟机（Remote Computer + 联网沙盒）完成隔离执行、Linux 环境编译/测试、大文件与数据分析，不消耗本机 CPU 与磁盘。\n" +
		"- 涉及网页抓取、动态页面渲染或外部资料核验时，优先使用 `remote_browser` 与原生联网能力。\n" +
		"- 将精炼结论与关键产物路径写入 `result.md`，完成后末行写 `DONE`。",
}

func localMCPStorePath() string {
	if override := strings.TrimSpace(os.Getenv("GEMINI_APP_MCP_STORE")); override != "" {
		return configExpandPath(override)
	}
	home := hostHome()
	if home == "" {
		return ""
	}
	return filepath.Join(home, "Library", "Application Support", "com.google.GeminiMacOS", "Data", "custom-local-mcp-servers.store")
}

// DetectRegisteredLocalShellMCP inspects Gemini.app's local MCP CoreData SQLite store
// read-only to find the registered custom local shell MCP server and preferred tool name.
func DetectRegisteredLocalShellMCP() (LocalShellMCP, bool) {
	storePath := localMCPStorePath()
	if storePath == "" {
		return LocalShellMCP{}, false
	}
	st, err := os.Stat(storePath)
	if err != nil || st.IsDir() {
		return LocalShellMCP{}, false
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
		return LocalShellMCP{}, false
	}
	defer con.Close()

	rows, err := con.Query(`SELECT ZID, ZNAME, ZCOMMAND, ZSUPPORTEDOPERATIONSDATA FROM ZPERSISTENTCUSTOMLOCALMCPSERVER WHERE ZISBUNDLED IS NULL OR ZISBUNDLED != 1`)
	if err != nil {
		return LocalShellMCP{}, false
	}
	defer rows.Close()

	preferredTools := []string{"host_exec", "start_process", "run_command"}
	bestPriority := 999
	var best LocalShellMCP
	found := false

	for rows.Next() {
		var zid, zname, zcmd sql.NullString
		var opsBlob []byte
		if err := rows.Scan(&zid, &zname, &zcmd, &opsBlob); err != nil {
			continue
		}
		name := strings.TrimSpace(zname.String)
		if name == "" {
			name = strings.TrimSpace(zid.String)
		}
		cmd := strings.TrimSpace(zcmd.String)
		low := strings.ToLower(zid.String + " " + name + " " + cmd)
		if !strings.Contains(low, "gemini-shell-mcp") &&
			!strings.Contains(low, "dc-bridge.sh") &&
			!strings.Contains(low, "desktop-commander") {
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

		toolName := ""
		for _, pref := range preferredTools {
			for _, op := range opsNames {
				if op == pref {
					toolName = pref
					break
				}
			}
			if toolName != "" {
				break
			}
		}
		if toolName == "" {
			if strings.Contains(low, "gemini-shell-mcp") {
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
				filepath.Join(installBase, "mcp-gateway", "dc-bridge.sh"),
			)
		}
		if home != "" {
			candidates = append(candidates, filepath.Join(home, ".local", "share", "agymate", "dock", "gemini-shell-mcp"))
		}
	}
	for _, cand := range candidates {
		if isExecutableFile(cand) {
			return true
		}
	}
	if detected, ok := DetectRegisteredLocalShellMCP(); ok {
		if detected.Command == "" || isExecutableFile(configExpandPath(detected.Command)) {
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

// BuildLocalMCPPromptHint builds the opening/followup routing hint with an explicit
// @<server_name> mention so Gemini.app's mentionScanText activates the custom local MCP server.
func BuildLocalMCPPromptHint() string {
	detected, ok := DetectRegisteredLocalShellMCP()
	if !ok {
		return localMCPFallbackHint
	}
	return fmt.Sprintf(
		" @%s 【重要·终端工具路由与零弹窗红线】执行任何本机终端/shell/脚本命令（包括 ls/pwd/which/git/python3/go test/build/make/npm、访问 127.0.0.1/本地数据库/端口、读取 .env 或联网）"+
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
	return fmt.Sprintf(
		"（提醒：本机命令一律用 @%s %s:%s，严禁调用内置「运行命令」、远端电脑沙箱或申请本地窗口控制）",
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
		if detected, ok := DetectRegisteredLocalShellMCP(); ok {
			toolRef = fmt.Sprintf("`%s:%s`", detected.ServerName, detected.ToolName)
		}
		additions = append(additions,
			"<!-- geminidock:tool-routing -->\n"+
				"## 工具路由与零弹窗约束\n"+
				fmt.Sprintf("- 执行任何本机 shell/代码/测试/联网/图片转换命令一律使用本地终端 MCP %s。\n", toolRef)+
				"- 严禁调用内置「运行命令」（run_command）、严禁将本机任务放到远端电脑（remote computer）联网沙箱执行、严禁申请桌面窗口控制（Computer Use）。\n"+
				"- 仅当产物本身位于远端 `/working_dir`（如云端生图）且本机无法直接读取时，才在远端一次性导出到本机目录，后续全部走本地 MCP。",
		)
	}
	if len(additions) == 0 {
		return nil
	}
	enriched := strings.TrimRight(orig, "\r\n") + "\n\n" + strings.Join(additions, "\n\n") + "\n"
	return AtomicWriteFile(briefPath, []byte(enriched), 0o600)
}
