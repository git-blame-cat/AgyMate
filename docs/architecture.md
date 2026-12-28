# AgyMate 系统架构与核心原理

> 本文面向希望深入了解 AgyMate 底层实现、模块边界、数据流向、15 路并发调度机制以及纵深安全模型的开发者与高级用户。
> 返回：[文档中心](README.md) · [项目首页](../README.md)

---

## 1. 设计哲学与工程约束

AgyMate 的架构围绕四条硬约束展开：

1. **单二进制 Pure Go 内核（`CGO_ENABLED=0`）**
   主程序 `cmd/agymate` 在 macOS / Linux / Windows 全平台保持纯 Go 零 CGO 编译，将 Web 控制台（`frontend/`）、MCP App 单文件包（`internal/mcpapp/dist/app.html`）、Antigravity/Magpie 插件资源（`embeds.go`）及 Swift 辅助源码（`internal/dock/ax_helper.swift`）全部内嵌进同一可执行文件，消除运行时外部目录或 Python 解释器依赖。
2. **数据面绝对只读，控制面严格显式**
   所有遥测与账单采集均严格只读（Antigravity SQLite 以 `mode=ro&_pragma=query_only(1)` 打开，Gemini CLI 会话日志只读扫描）；官方客户端 `main` 与 `ide` 禁止被 `stop` / `heal` / `delete` 变更；只对用户主动创建的隔离沙盒或显式下发的任务执行写操作。
3. **100% 本地回环与零远端遥测**
   Hub 严格拒绝非回环地址监听，强制执行回环 IP、`Host` 白名单、`Origin` 过滤和 `X-AgyMate-Token`（`0600`）校验，不向任何第三方服务器回传使用数据。
4. **按需分层扩展（可选原生能力不拖累核心）**
   macOS 桌面伴侣 `AgyMate.app`（`cmd/agymate-desktop`，Wails v3 + CGO）与 macOS Gemini.app AX 辅助程序（首次调用时由本机 `swiftc` 编译 `ax_helper.swift`）作为独立能力层挂载，绝不影响核心 CLI/Hub 的跨平台编译与运行。

---

## 2. 系统总体架构与模块拓扑

```mermaid
flowchart TB
    subgraph Surfaces["四端交互面（全部连接本地 Loopback Hub）"]
        Web["独立 Web 控制台<br/>127.0.0.1:3778 · Tone UI"]
        Desktop["macOS 桌面伴侣<br/>AgyMate.app · Wails v3 托盘"]
        MCPApp["Antigravity 原生插件<br/>agymate_hub · SEP-1865 MCP App"]
        HUD["窗口悬浮窗 HUD<br/>Shadow-DOM · CDP 增量同步"]
    end

    subgraph Hub["本地 Loopback Hub（internal/hub · 127.0.0.1:3778）"]
        Guard["securityGuard<br/>回环IP · Host/Origin · X-AgyMate-Token"]
        API["REST API + SSE (/api/events)"]
        Poll["后台轮询与状态收敛<br/>overview · recommend · hooks"]
    end

    subgraph Core["核心领域引擎（internal/*）"]
        Inst["instances + rpc<br/>多实例发现 · Connect-RPC · 沙盒与版本收敛"]
        Tele["telemetry<br/>只读 SQLite WAL · Protobuf · FTS5 · 账单与法医"]
        Dock["dock + swarm + nightshift<br/>15路并发池 · 两级公平锁 · shell-mcp · AXObserver"]
        Colab["colab<br/>PKCE OAuth2 · CCU · 看门狗 · GGUF/SSH"]
        Perks["perks<br/>Ultra 7池总账 · gcloud 95%护栏 · API Key验活"]
        Ops["doctor · notify · updater · service · setup"]
    end

    subgraph Local["本机环境与受管资源"]
        AgySQLite[("Antigravity SQLite WAL<br/>严格只读 mode=ro")]
        AgyRPC["Antigravity Language Server<br/>本地 Connect-RPC"]
        AgyCDP["Antigravity CDP<br/>DevToolsActivePort"]
        GeminiCLI[("Gemini CLI JSON 日志<br/>~/.gemini/tmp")]
        GeminiApp["/Applications/Gemini.app<br/>Swift AX Helper + shell-mcp"]
        State[("AgyMate 本地持久化 (0700/0600)<br/>~/.config/agymate & ~/.local/share/agymate")]
    end

    Web & Desktop & MCPApp --> Guard
    Guard --> API --> Poll
    Poll --> Inst & Tele & Dock & Colab & Perks & Ops
    API --> HUD
    Inst --> AgyRPC
    Inst --> AgyCDP
    HUD -.-> AgyCDP
    Tele --> AgySQLite
    Tele --> GeminiCLI
    Dock --> GeminiApp
    Poll --> State
    Dock --> State
```

### 仓库目录职责映射

| 路径 | 核心职责 | 备注 |
| :--- | :--- | :--- |
| `cmd/agymate/` | Pure Go 主 CLI、Hub 入口、子命令装配与 shim 生成 | 全平台 `CGO_ENABLED=0` |
| `cmd/agymate-desktop/` + `internal/gui/` | macOS 原生菜单栏托盘与窗口应用（Wails v3） | 可选构建（`darwin` + CGO） |
| `internal/hub/` | 本地 HTTP 服务、`securityGuard`、SSE 广播、配额推荐与 REST 路由 | 默认 `127.0.0.1:3778` |
| `internal/instances/` + `internal/rpc/` | 跨平台进程发现、隔离沙盒生命周期、Shell RC Bridge、更新收敛与 Connect-RPC 客户端 | 严格保护 `main` / `ide` |
| `internal/telemetry/` | 只读 SQLite WAL / 零分配 Protobuf 解析、按项目子代理归并、上下文法医、FTS5 检索、Markdown/ZIP 导出与 `pricing.json` 热加载 | 含 Gemini CLI 日志只读聚合 |
| `internal/cdp/` | `DevToolsActivePort` 120ms 快速探测、指纹增量 HUD 同步与可选内置汉化脚本 | 过滤无关内嵌浏览器页面 |
| `internal/dock/` | 纯 Go Gemini.app 后台子代理引擎、15 路并发池、两级公平锁、内嵌 `ax_helper.swift`、原生 19 工具 MCP Server、纯 Go `shell-mcp`、DAG Swarm、Guardian 与侧栏 GC | 零 Python 依赖 |
| `internal/colab/` | 多账号 Colab PKCE OAuth2、CCU 监控、选卡抽卡 VM、看门狗、`proxy_guard` 隧道与 GGUF 部署 | 内嵌 worker Python 脚本仅在远端 Colab VM 执行 |
| `internal/perks/` | Ultra 7 池 ROI 总账、`gcloud` 结算/预算只读体检、`GEMINI_API_KEY` 验活与本地代理扫描 | 密钥 `0600` 落盘 |
| `internal/mcpapp/` + `mcpapp-ui/` | Antigravity 原生 `agymate_hub` stdio MCP Server 与单文件 SEP-1865 UI 包 | 10 个核心工具 |
| `internal/hooks/` + `internal/notify/` | 无损合并 `~/.gemini/config/hooks.json`（仅 `"agymate"` 键）与 Telegram / 通用 Webhook 推送 | 拨号期 SSRF 防护 |
| `internal/doctor/` + `internal/setup/` + `internal/service/` + `internal/updater/` | 跨平台健康体检与安全自愈、自包含部署/卸载、LaunchAgent/systemd 管理与客户端更新诊断 | 支持 `--dry-run` 与 `--redact` |
| `antigravity-plugin/` | Antigravity 原生插件清单、MCP 配置与 3 套内置 Skill（`agymate` / `gemini-app` / `gswarm`） | 编译期经 `embeds.go` 内嵌 |

---

## 3. 核心数据流解析

### 3.1 实时配额、串号防护与四端推送

```mermaid
sequenceDiagram
    participant Poll as Hub 轮询循环
    participant Inst as instances / rpc
    participant Guard as 身份一致性校验
    participant State as state.json (0600)
    participant SSE as SSE /api/events + Notify

    Poll->>Inst: 发现运行中/离线实例并探测本地 Connect-RPC
    Inst-->>Poll: 返回各实例 5h/周度配额、重置时间、活跃会话与登录邮箱
    Poll->>Guard: 比对沙盒自有 OAuth 令牌与实时 RPC 邮箱
    alt 发生账号串号 (accountMismatch)
        Guard-->>Poll: 拒绝归因与落盘，保留沙盒身份并标记警告徽章
    else 身份一致
        Guard-->>State: 语义脏检查后记录 14 天配额快照与燃尽斜率
        Guard-->>SSE: 广播 SSE 更新（Web / 菜单栏 / MCP App）
        Guard-->>SSE: 触发低配额预警或重置满血复活通知（按窗口去重）
    end
```

- **自适应燃尽预测（`EstimateRunway`）**：结合近期冲刺消耗速率与当前周期平均斜率，同时输出 `hoursUntilEmpty`、`minutesUntilEmpty`、`exhaustAtUnix`、`safeBurnPctPerHour` 与 `paceRatio`，驱动菜单栏紧急倒计时与 `agymate quota --best` / `agymate handoff` 智能切换推荐（含已跨过重置窗口的离线满血待命候选 `standbyCandidates`）。
- **防串号隔离（Antigravity v2.36+）**：隔离沙盒不再软链宿主机 `~/Library/Keychains`，启动时附带 `--use-mock-keychain`，且以沙盒自身 OAuth 令牌（兼容 v2.41+ 统一令牌）作为权威身份，杜绝主账号配额污染子沙盒历史缓存。

### 3.2 只读 SQLite 账单、上下文法医与跨实例会话库

1. **零写入锁冲突采集**：对每个发现的 Antigravity 实例打开只读 SQLite URI（`mode=ro&_pragma=query_only(1)`），配合 mtime/size 缓存与冷扫描零分配 Protobuf 线协议解析器，同时增量聚合 `~/.gemini/tmp/**/chats/session-*.json` 的 Gemini CLI 用量。
2. **按项目归并子代理成本**：沿 `parent_conversation_id` 将子代理（Subagent）消耗自动回卷至父级工作区（Workspace），汇总等效 API 成本、缓存命中率、估算缓存失效浪费、压缩次数与效率评分。
3. **上下文法医判定**：逐轮追踪输入/缓存读取/输出 Token 曲线，自动标记：
   - **膨胀拐点（Context Spike）**：单轮上下文异常跃升；
   - **缓存断崖（Prompt-Cache Bust）**：区分 `model_switch`（模型切换）、`idle_ttl`（缓存超时）、`compaction`（上下文压缩）与 `prefix_change`（前缀变动）四类根因并估算浪费金额；
   - **工具上下文排行**：定位最占窗口的调用工具，并在 Web 端与 CDP HUD 中实时提示 `/compact` 止损时机。
4. **跨实例会话库与脱敏导出**：基于 FTS5 索引支持跨实例分页检索（含已被主库修剪但仍保留在 FTS 中的历史对话），单条导出支持 `digest` / `full` / `handoff` 三种模板，Web 端支持多选批量打包为脱敏 Markdown ZIP（`POST /api/sessions/export`）。

### 3.3 CDP 悬浮窗增量同步与隔离沙盒更新收敛

- **快路径指纹同步**：`internal/cdp/watcher.go` 对 `DevToolsActivePort` 做 120ms 回环 TCP 活性探测，严格按实例端口过滤嵌入式网页（不误注入无关页面）；每 3 秒常规刷新仅下发约 2KB 的轻量状态差分脚本，仅在首次挂载、页面重载或版本变化时注入完整 `hud.js`。
- **Squirrel 自动更新收敛**：当官方 `/Applications/Antigravity.app` 自动升级时，Hub 探测到版本跃迁后会自动为已停止的隔离沙盒清理过期 Chromium/Electron 缓存、修复开发环境软链与 Shell RC Bridge、更新版本戳，并通过 `agymate profile sync` 或仪表盘横幅一键恢复更新前打开的窗口。

---

## 4. Gemini.app 15 路并发桥接原理深度解析

AgyMate 的原生 Dock 引擎（`internal/dock/`）将 macOS `/Applications/Gemini.app` 转化为高吞吐后台子代理算力池，核心由五层协同机制支撑：

```mermaid
flowchart LR
    Host["宿主 Agent<br/>CLI / gswarm / MCP (19工具)"] --> Gate["全局 15 路并发闸门<br/>WaitForGlobalRunningSlot (无锁轮询)"]
    Gate --> Lock["两级优先级公平锁<br/>AcquireFairLock (High/Low + FCFS 票据)"]
    Lock --> AX["内嵌 Swift AX Helper<br/>后台静默派发 / 状态批量扫描 / 不抢焦点"]
    AX --> App["/Applications/Gemini.app<br/>最高 15 路独立会话并发"]
    App --> ShellMCP["内置纯 Go shell-mcp<br/>host_exec · read_files · edit_file · rg_search · read_log"]
    App -.审批事件.-> Guard["AXObserver Guardian<br/>事件驱动自动放行"]
    App -.任务落盘.-> Result[".gemini-task/<id>/result.md<br/>末行 DONE + 性能账本"]
```

### 4.1 15 路全局并发硬护栏（`internal/dock/pool.go` & `types.go`）
- macOS Gemini.app 实测存在 **15 个同时运行任务**的客户端硬上限（超出即触发排队/拒绝）。
- `CountGlobalRunningTasks` 联合统计 `conv_pool.json` 中的活跃 PID 租约与 `tasks/*.json` 的 `running` 记录，并按 `conv_id` 与 `task_id` 去重，杜绝重复计数或僵尸 PID 占坑（`ReapDeadPoolLeases` 自动回收已退出进程的租约）。
- 排队等待通过 `WaitForGlobalRunningSlot` 以 2.5 秒无锁轮询执行，**等待槽位期间绝不持有 `dispatch.lock`**，确保高优先级的停止、纠偏、状态查询始终响应迅速。环境变量 `AGYMATE_DOCK_MAX_RUNNING` 可自定义更保守的全局上限，并强制钳位在 `[1, 15]`。

### 4.2 两级优先级 + FCFS 跨进程公平锁（`internal/dock/lock_unix.go`）
- macOS Accessibility 操作必须串行化以避免多进程同时操控 Gemini.app 窗口引发 UI 竞态。
- `AcquireFairLock` 在进程内 `sync.Mutex` + 跨进程 `flock(dispatch.lock)` 之上叠加 `lock_queue/*.ticket` 票据队列：
  - **高优先级（`LockPriorityHigh = 0`）**：派发任务、追问、纠偏（`steer`）、停止（`stop`）、释放租约；
  - **低优先级（`LockPriorityLow = 1`）**：状态轮询（`conv-status`）、备份提示检查、侧栏清理（`gc`）、预热会话池。
- 同优先级严格先来先服务（FCFS），自动清理已崩溃进程的遗留票据，并将每次等锁与持锁耗时写入 `lock_hold.jsonl`，供 `agymate dock perf` 诊断 P50/P95 争用。

### 4.3 内置纯 Go `shell-mcp` 零弹窗高速通道（`internal/dock/shell_mcp.go`）
- Gemini.app 内置沙箱在调用本机 `git`、`go test`、`npm` 或访问本地回环端口时会反复弹出人工确认卡片，拖慢回合且导致无人值守挂起。
- `agymate dock shell-mcp` 内嵌完整 JSON-RPC 2.0 stdio MCP Server，提供 5 个低回合本地工具：
  - `host_exec`：独立进程组执行与超时整组强杀、首尾智能截断、完整输出自动落盘至临时日志目录并支持 24 小时自动清理；
  - `read_log`：带目录 containment 边界校验的日志分页读取；
  - `read_files`：单次批量读取多文件（带单文件 40KB / 总量 120KB 保护）；
  - `edit_file`：支持单处与多处原子替换预检，失败不产生半写入；
  - `rg_search`：基于 `rg` 的高速代码检索（带结果条数、行宽、输出体量与 30s 超时保护）。
- `agymate dock install-shell-mcp` 生成无参数可执行包装入口（`~/.local/share/agymate/dock/gemini-shell-mcp`）并自动完成 live stdio 握手验活；绑定后引擎自动在任务书与开场提示词中注入 `@gemini-shell-mcp` 路由指令，并持续记录 `mcp_tool_metrics.jsonl`。

### 4.4 DAG 多 Agent 编排、Worktree 隔离与原子合码（`internal/dock/swarm.go`）
- `agymate swarm`（`gswarm`）解析 `plan.json` 后先执行静态校验：拦截环依赖、重复节点 ID 以及并发写节点的 `owned_paths` 路径重叠。
- 按依赖波次（Wave）并发调度，对开启 `"worktree": true` 的节点在 `<project_root>/.gemini-swarm/<run_id>/worktrees/<node_id>` 创建独立 Git Worktree（天然位于已关联父目录下，零重复授权）。
- 可选开启独立 Reviewer 对抗审查与最多 2 轮熔断（超限转 `needs_human` 交由人工拍板）。
- 收口执行 `gswarm merge --verify-cmd "<cmd>"` 时，按拓扑序合并并运行验收命令；**任一冲突或验收失败均自动执行 `git reset --hard` 回滚主工作树**，并保留各节点 worktree 便于定位。

### 4.5 事件驱动 AXObserver Guardian 与受管侧栏 GC
- **Guardian**：通过 macOS `AXObserver` 事件回调监听审批弹窗并结合低频兜底扫描，按显式策略模式（`strict` / `balanced` / `auto` 等）决定是否放行。
- **侧栏生命周期 GC**：所有由 AgyMate 创建的托管会话均登记于 `conv_ledger.jsonl`；`agymate dock gc --sidebar` 采用分块删除、单遍缺失扫描、部分失败继续与停滞滚动早停策略，**仅回收受管账本中的过期会话，绝不触碰用户的私人对话**。

---

## 5. 纵深安全边界与权限模型

AgyMate 的安全基线（详见 [`SECURITY.md`](../SECURITY.md)）由多层硬校验兜底：

| 安全层 | 核心机制 |
| :--- | :--- |
| **HTTP 网络边界** | 启动与 `PUT /api/config` 均拒绝非回环 `listenAddr`；`securityGuard` 强校验回环 RemoteAddr、`Host` 白名单（含 `[::1]`）与 `Origin` 策略。 |
| **本地鉴权与防 CSRF** | 所有写操作（`POST`/`PUT`/`DELETE`）以及暴露账号/路径元数据的 `GET /api/overview` 均强制校验 256-bit `X-AgyMate-Token`（`subtle.ConstantTimeCompare` 常量时间比对），绝不通过 JSON 暴露令牌。 |
| **最小文件权限** | `config.json`、`hub.token`、`state.json`、`colab_accounts.json`、`gemini_api_key` 及 Dock 运行时任务书/锁文件/结果均按 `0600` 原子写入 `0700` 目录。 |
| **只读与破坏性隔离** | Antigravity SQLite 恒定 `mode=ro&_pragma=query_only(1)`；macOS Keychain 体检绝不传 `-w`；官方 `main`/`ide` 禁止 `stop`/`heal`/`delete`；导出接口校验 `uuidRe` 杜绝路径穿越。 |
| **外联与隧道护栏** | Webhook 通知执行拨号期 SSRF 防护；CDP 与 Colab 本地回环客户端强制 `Proxy: nil`；Colab SSH 转发由 `proxy_guard` 锁死 `127.0.0.1` 且禁止映射 VM 敏感端口 `8080`。 |
| **隐私脱敏与合规边界** | 导出会话（`--redact`）与诊断报告（`agymate doctor --redact --json`）自动掩码用户目录、邮箱、API Key/Token、PEM 私钥；严守 ToS，不做 OAuth 反代、Token 池化、指纹伪造或合成假唤醒。 |
