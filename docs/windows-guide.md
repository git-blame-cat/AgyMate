# Windows 与跨平台（macOS / Windows / Linux）原生支持指南

AgyMate 采用 **「通用纯 Go 编排内核 + 双轨可插拔执行后端」** 架构，实现 macOS、Windows 与 Linux 全平台运行 `agymate dock` 与 `gswarm` 多 Agent DAG 编排：

| 平台 | 桌面端无障碍桥接（吃官方桌面端额度池） | 全平台无头后端（`--backend`） | 跨进程锁 & 快捷命令 |
| :--- | :--- | :--- | :--- |
| **macOS** (`arm64`) | 内嵌 Swift `AXUIElement` + `AXObserver`（`gemini-app`） | `gemini-cli` / `claude` / `codex` / `api` | `flock` + `grun` / `gswarm` / `gemini-shell-mcp` |
| **Windows 10/11** (`amd64`/`arm64`) | 内置原生 Windows **UI Automation (UIA)**（`windows-uia`，单二进制零外部编译依赖、免 TCC 授权） | `gemini-cli` / `claude` / `codex` / `api` | `LockFileEx` + `grun.cmd` / `gswarm.cmd` / `gemini-shell-mcp.cmd` |
| **Linux** (`amd64`/`arm64`) | 暂无官方 Linux Gemini 桌面客户端 | `gemini-cli` / `claude` / `codex` / `api`（开箱直跑 `gswarm`） | `flock` + `grun` / `gswarm` / `gemini-shell-mcp` |

---

## 一、Windows 10/11（含 macOS 上 UTM / Parallels / VMware 虚拟机）5 分钟上手

### 第 1 步：获取或交叉编译 `agymate.exe`

- **直接下载**：从 [GitHub Releases](https://github.com/realchendahuang/AgyMate/releases) 下载对应架构的 `agymate_<ver>_windows_arm64.zip`（Apple Silicon Mac 虚拟机常用）或 `agymate_<ver>_windows_amd64.zip`。
- **在 macOS 上一行交叉编译后拖入 Windows 虚拟机**：
  ```bash
  # Apple Silicon Mac 上运行的 Windows 11 ARM64 虚拟机（如 UTM / Parallels）
  CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -trimpath -o bin/agymate-windows-arm64.exe ./cmd/agymate

  # 常见 x86_64 Windows 10/11 物理机或虚拟机
  CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -o bin/agymate-windows-amd64.exe ./cmd/agymate
  ```

### 第 2 步：安装快捷命令（`.cmd` Shim）与零弹窗本地终端 MCP

在 Windows PowerShell 或命令提示符中执行：

```powershell
# 1. 初始化配置与本地 Hub
.\agymate.exe setup

# 2. 安装 Windows 快捷命令（自动生成 grun.cmd / geminidock.cmd / gswarm.cmd）
.\agymate.exe dock install-shim

# 3. 生成零参数本地终端 MCP 包装入口（~/.local/share/agymate/dock/gemini-shell-mcp.cmd）并握手自检
.\agymate.exe dock install-shell-mcp
```

> 将 `%USERPROFILE%\.local\bin` 加入用户环境变量 `PATH` 后，即可在任意终端直接使用 `agymate`、`grun` 与 `gswarm`。

### 第 3 步：自检环境与本机可用执行后端

```powershell
agymate dock check
```

命令会同时输出：
1. Windows 原生 UIA 驱动与官方 Gemini 桌面 App 的探测状态；
2. 本机全部可用执行后端（`windows-uia`、`gemini-cli`、`claude`、`codex`、`api`）的一览表与就绪状态。

---

## 二、Windows 虚拟机实机校准 UIA 控件树（免重新编译热覆盖）

Windows 桌面版 Gemini 客户端在不同版本或中英文界面下，输入框、发送按钮、审批按钮和侧栏控件的 `Name` / `AutomationId` 可能有细微差异。AgyMate 内置了一键诊断与免编译热覆盖机制：

1. 打开 Windows 版 Gemini 桌面应用并登录；
2. 运行导出命令，将实时 UIA 控件树保存为 JSON：
   ```powershell
   agymate dock dump --json > win-uia-dump.json
   ```
3. 如发现某个控件名称与默认选择器不一致，直接编辑 `~/.config/agymate/win_uia_selectors.json`（或通过环境变量 `AGYMATE_WIN_UIA_SELECTORS` 指定路径）即可**免重新编译即时生效**：
   ```json
   {
     "process_names": ["Gemini.exe", "GoogleGemini.exe"],
     "window_title_keywords": ["Gemini"],
     "input_names": ["Ask Gemini", "向 Gemini 提问", "输入提示"],
     "send_button_names": ["Send", "发送", "提交"],
     "stop_button_names": ["Stop", "停止生成", "停止"],
     "approve_button_names": ["Allow", "允许", "始终允许", "批准"],
     "new_chat_names": ["New chat", "新对话", "新建任务"]
   }
   ```
4. 重新运行 `agymate dock check` 与单任务试跑验证：
   ```powershell
   agymate dock run --dir C:\code\my-app --brief-text "读取 README 并总结架构" --backend windows-uia
   ```

---

## 三、Windows & Linux 全平台无头 `gswarm`（不依赖桌面 App）

即使在未安装官方 Gemini 桌面 App 的 Windows / Linux 服务器或无头容器环境中，也能直接跑满 `gswarm` DAG + Git Worktree 隔离 + 验绿原子合码：

```bash
# 1. 自动选择最优可用后端（有桌面 App 优先桌面，否则自动回退 gemini-cli / claude / codex / api）
gswarm run plan.json --backend auto --max-concurrent 8 --json

# 2. 显式指定官方 CLI 后端（无弹窗、不抢焦点、并发无窗口上限）
gswarm run plan.json --backend gemini-cli --max-concurrent 8 --json
gswarm run plan.json --backend claude --max-concurrent 6 --json
gswarm run plan.json --backend codex --max-concurrent 6 --json

# 3. 零外部依赖纯 Go API 后端（内置 shell-mcp 5 大工具闭环，直接吃 Gemini API / OpenAI 兼容 / Colab GGUF 端点）
export GEMINI_API_KEY="你的 Key"
gswarm run plan.json --backend api --max-concurrent 8 --json

# 4. 验绿原子合码（任一节点验收失败自动 git reset --hard 回滚）
gswarm merge latest --verify-cmd "go test ./..." --cleanup --json
```

> 也可以在 `plan.json` 的顶层或单个节点中分别配置 `"backend": "windows-uia" | "gemini-cli" | "claude" | "codex" | "api"`，实现同一张 DAG 内混编不同算力后端。
