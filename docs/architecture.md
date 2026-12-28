# AgyMate 深度架构白皮书

> 本文面向开发者、架构审查者与高级用户，系统阐述 AgyMate 的整仓分层架构、高内聚模块边界、默认拒绝读鉴权安全链路、统一 MCP 传输层（`internal/mcpproto`）、Ready-Queue Swarm 跨平台编排引擎以及纵深安全设计原则。
> 返回：[文档中心](README.md) · [项目首页](../README.md) · [开发者指南](development.md) · [代码地图](../CODEBASE_MAP.md)

---

## 1. 设计哲学与核心约束

AgyMate 的架构由四条不可妥协的工程红线塑形：

1. **单二进制 Pure Go 内核（`CGO_ENABLED=0`）**
   主程序 `cmd/agymate` 在 6 个目标平台（`darwin/{arm64,amd64}`、`linux/{amd64,arm64}`、`windows/{amd64,arm64}`）均保持纯 Go 零 CGO 编译，通过 `//go:embed` 内嵌 Web 控制台（`frontend/`）、MCP App 单文件包（`internal/mcpapp/dist/app.html`）、Antigravity 插件与 Skill（`antigravity-plugin/`）及 macOS 8 模块 Swift AX 源码（`internal/dock/axhelper/*.swift`），实现单文件自包含交付。
2. **数据面绝对只读，控制面显式隔离**
   Antigravity SQLite 恒定以 `mode=ro&_pragma=query_only(1)` 打开，Gemini CLI 日志严格只读扫描，写盘缓存清理隔离在独立模块 `internal/telemetry/cache_gc.go`；官方 `main` 与 `ide` 实例永久受只读保护。
3. **默认拒绝的本地回环零信任边界**
   Hub 拒绝非回环监听，所有 `/api/*` 默认要求 `X-AgyMate-Token` 或 `Bearer` 鉴权（仅显式豁免 3 个无敏感状态端点），未鉴权跨域请求不回写 CORS 头；客户端统一走 `internal/hubclient/` 完成令牌注入与 401 自动重载。
4. **高内聚、低耦合的公共协议与平台隔离**
   三套 MCP Server 共用一套 `internal/mcpproto/` 传输与取消引擎；跨平台调度公平锁核心沉淀在 `internal/dock/lock_fair.go`，平台原语被压缩到极薄的 `*_darwin.go` / `*_windows.go` / `*_unix.go` / `*_other.go` 文件中。

---

## 2. 整仓分层架构与包依赖图

```mermaid
flowchart TD
    subgraph L1["交互与入口层（Surfaces & Entrypoints）"]
        CLI["cmd/agymate/*_cmd.go<br/>Pure Go 全平台主 CLI"]
        Desktop["cmd/agymate-desktop + internal/gui<br/>macOS Wails v3 托盘伴侣"]
        WebUI["frontend/（Tone UI v1.3）<br/>app.js + js/ 8 零打包模块"]
        MCPUI["mcpapp-ui → internal/mcpapp/dist/app.html<br/>Antigravity 原生 SEP-1865 MCP App"]
        HUD["internal/cdp/hud.js<br/>Shadow-DOM 悬浮窗（CDP 注入）"]
    end

    subgraph L2["本地控制面与协议层（Hub & Protocol）"]
        Hub["internal/hub<br/>server · security · overview · handlers_*"]
        MCPAppSrv["internal/mcpapp/server.go<br/>agymate_hub MCP Server"]
        MCPProto["internal/mcpproto<br/>JSON-RPC 2.0 4MB NDJSON · 写锁 · 并发取消"]
        HubClient["internal/hubclient<br/>Loopback 客户端 · Token 注入 · 401 重载重试"]
    end

    subgraph L3["核心领域引擎层（Domain Engines）"]
        Inst["internal/instances + internal/rpc<br/>paragravity · account · symlinks · discovery · version_sync"]
        Tele["internal/telemetry<br/>store（只读）· search（FTS5）· cache_gc · detail · export"]
        Dock["internal/dock<br/>swarm（Ready-Queue）· runner* · pool · lock_fair · backend*"]
        ColabPerks["internal/colab + internal/perks<br/>PKCE OAuth2 · CCU · 看门狗 · 95% 预算护栏"]
        Ops["internal/doctor · setup · service · hooks · notify · updater"]
    end

    subgraph L4["基础配置与平台原语层（Foundation & Platform）"]
        Cfg["internal/config + internal/version<br/>config · state（14天/Runway）· listen · binary"]
        Drivers["平台驱动隔离<br/>axhelper/*.swift · uia_windows.go · lock_unix/windows.go"]
    end

    CLI --> HubClient
    CLI --> Hub
    CLI --> Dock
    CLI --> Ops
    Desktop --> HubClient
    WebUI --> Hub
    HUD --> Hub
    MCPUI --> MCPAppSrv
    MCPAppSrv --> MCPProto
    MCPAppSrv --> HubClient
    HubClient --> Hub

    Hub --> Inst & Tele & Dock & ColabPerks & Ops
    Dock --> MCPProto
    Dock --> Drivers
    Inst & Tele & Dock & ColabPerks & Ops --> Cfg
```

### 核心模块拆分与边界说明

- **前端 8 个高内聚零打包模块（`frontend/js/`）**：`utils.js`（工具与不透明源安全存储）、`modals.js`（模态窗与 `⌘K`）、`charts.js`（配额环与趋势图）、`workbench.js`（会话详情与上下文法医）、`recap.js`（双语 SVG/PNG 复盘分享卡）、`dock-panel.js`（子代理中枢与 Guardian）、`colab-perks.js`（Colab 与 Ultra 权益）、`settings-views.js`（体检、缓存与设置）。全部模块通过 `window.__agymate` (`NS`) 显式交换符号，由精简骨架 `frontend/app.js` 协调生命周期。
- **配置与状态分离（`internal/config/`）**：`config.go` 仅承载静态配置读写与校验；`state.go` 独立维护 `PersistentState` 运行时状态机、14 天配额历史压缩与自适应燃尽预测（`EstimateRunway`）；`listen.go` 强制回环绑定；`binary.go` 统一二进制路径解析。
- **遥测读写彻底分离（`internal/telemetry/`）**：`store.go` 仅做只读快照与工作区聚合；`search.go` 专责 FTS5/LIKE 跨实例检索；`cache_gc.go` 隔离所有缓存清理写盘动作，从文件边界杜绝只读路径误写。
- **实例隔离与账号解耦（`internal/instances/`）**：`paragravity.go` 管理沙盒生命周期；`account.go` 专注 `state.vscdb` 与 OAuth 令牌解析（兼容 v2.41+ 统一令牌）；`symlinks.go` 封装符号链接策略（`full`/`minimal`/`none`）与宿主机 Keychain 防泄露迁移。

---

## 3. Hub 默认读鉴权 + CORS + CDP HUD Token 透传安全链路

为消除本地回环 API 被恶意网页通过跨源请求探测或读取敏感元数据的风险，Hub 在 `internal/hub/security.go` 中实施**默认拒绝读鉴权（Default-Deny Read Auth）**与严格 CORS 策略：

```mermaid
sequenceDiagram
    participant Caller as 调用方（Web / CLI / MCP / CDP HUD / 外部网页）
    participant Guard as securityGuard (internal/hub/security.go)
    participant Handler as REST / SSE Handler
    participant Disk as ~/.config/agymate/hub.token (0600)

    Note over Caller,Disk: 1. 令牌获取路径
    alt 同源 Web 控制台
        Caller->>Guard: GET /
        Guard-->>Caller: 返回 index.html（注入 <meta name="agymate-token">）
    else CLI / MCP App / 桌面伴侣（internal/hubclient）
        Caller->>Disk: 读取 0600 hub.token 并自动注入 X-AgyMate-Token
    else Antigravity CDP 悬浮窗 HUD
        Note right of Caller: Hub 通过受信任本机 CDP 通道注入 hud.js 时透传 hubToken
    end

    Note over Caller,Handler: 2. 请求校验链
    Caller->>Guard: HTTP 请求（含 RemoteAddr / Host / Origin / Token）
    Guard->>Guard: 校验 isLoopbackRemote & isAllowedHost（127.0.0.1 / localhost / [::1]）
    alt 非回环来源或非法 Host
        Guard-->>Caller: 403 Forbidden
    end
    alt 携带非白名单 Origin（非 OAuth 回调）
        Guard-->>Caller: 403 Forbidden
    end
    alt 命中 /api/* 且不在 3 条豁免白名单内
        Note right of Guard: 仅豁免 /api/health、/api/events、/api/colab/oauth/callback
        Guard->>Guard: 常量时间比对 X-AgyMate-Token 或 Authorization: Bearer
        alt Token 缺失或无效
            Guard-->>Caller: 不回写 CORS 头，直接返回 401 Unauthorized
        else Token 有效
            Guard->>Handler: 放行请求（受信任回环 Origin 才回写 ACAO + Vary: Origin）
            Handler-->>Caller: 200 OK JSON 响应
        end
    end
    Note over Caller,Disk: 3. 令牌轮换自愈（hubclient）
    opt hubclient 收到 401
        Caller->>Disk: 重新读取最新 hub.token 并自动重试一次
    end
```

### 关键安全细节

- **反向白名单设计（`requiresReadAuth`）**：所有以 `/api/` 开头的路径默认强制鉴权，新增 API 路由无需人工补登白名单即可天然受保护；仅 `/api/health`（存活探针）、`/api/events`（只推送轻量刷新信号，不含敏感数据）与 `/api/colab/oauth/callback`（浏览器 OAuth 重定向回跳）被显式豁免。
- **未鉴权跨域零信息泄露**：对于需要读鉴权的 `GET`/`HEAD` 请求，若未提供有效 Token，中间件在返回 `401` 前显式关闭 `allowCORS`，绝不回写 `Access-Control-Allow-Origin`，防止浏览器脚本读取错误体或探测端点存在性。
- **受信任 CDP HUD 透传**：`internal/cdp/watcher.go` 仅向当前实例绑定的本机 `DevToolsActivePort` 注入 `hud.js`，并将 `hubToken` 透传给悬浮窗脚本，使其在跨源的 `antigravity://` / 本地端口页面中仍能携带合法 `X-AgyMate-Token` 通过 `OPTIONS` 预检并安全查询会话详情。
- **令牌轮换无感恢复**：`internal/hubclient/` 在内存缓存读取到的 `hub.token`；若 Hub 重启并轮换令牌导致请求返回 `401`，客户端自动重载磁盘令牌并重试一次，确保长驻的 MCP Server 与桌面伴侣无需重启即可自愈。

---

## 4. `internal/mcpproto` 统一三套 MCP 传输层

AgyMate 内置三套面向不同场景的 stdio MCP Server，过去各自维护 JSON-RPC 2.0 读写循环容易出现缓冲截断、并发写交错或取消信号漏处理。重构后全部收敛到 `internal/mcpproto/`：

```mermaid
flowchart TD
    subgraph Servers["三套内置 stdio MCP Server（业务与工具层）"]
        S1["agymate_hub<br/>internal/mcpapp/server.go<br/>10 工具 + SEP-1865 UI 资源"]
        S2["agymate dock mcp<br/>internal/dock/mcp*.go<br/>19 编排与舰队工具"]
        S3["agymate dock shell-mcp<br/>internal/dock/shell_mcp.go<br/>5 零弹窗高速本机工具"]
    end

    subgraph Proto["internal/mcpproto（统一协议与传输层）"]
        Reader["有界 4MB NDJSON Reader<br/>拒绝超长帧防 OOM"]
        Router["JSON-RPC 2.0 分发器<br/>initialize · tools/list · tools/call · resources/*"]
        Cancel["并发执行与取消引擎<br/>per-request context.CancelFunc<br/>处理 notifications/cancelled"]
        Writer["互斥写锁 Writer<br/>sync.Mutex 保障并发响应帧不交错"]
    end

    Client["宿主 Agent / Gemini.app<br/>stdin / stdout NDJSON"] <--> Reader
    Reader --> Router
    Router --> Cancel
    Cancel --> S1 & S2 & S3
    S1 & S2 & S3 --> Writer
    Writer --> Client
```

### 核心保障机制

1. **有界 4MB NDJSON 帧读取**：防止异常超大参数或畸形输入耗尽内存，同时支持大段代码片段与多文件批量读取。
2. **写锁串行化输出**：并发执行的 `tools/call` 协程在回写 `stdout` 时统一经由内部互斥锁，杜绝 JSON 帧粘连或半帧损坏。
3. **并发 `tools/call` 与 `notifications/cancelled` 联动**：每个在途请求登记独立 `context.WithCancel`，当宿主发送 `notifications/cancelled` 通知时，立即取消对应 `ctx` 并终止底层子进程或 HTTP 请求，避免僵尸任务占用资源。

---

## 5. Dock Ready-Queue Swarm 并发编排与跨平台驱动架构

`internal/dock/` 将多平台 AI 执行后端抽象为统一 `WorkerBackend` 接口，并在其上构建 **Ready-Queue 动态就绪队列**、**15 路全局并发护栏**与**跨平台两级公平锁**：

```mermaid
flowchart TD
    Plan["plan.json DAG 任务图<br/>静态校验：无环 · 无重 ID · owned_paths 不重叠"] --> RQ["Ready-Queue 动态就绪队列<br/>internal/dock/swarm.go<br/>前置节点完成即刻释放后继，无 Wave 同步栅栏"]

    RQ --> WT["Git Worktree 隔离池<br/>.gemini-swarm/&lt;run_id&gt;/worktrees/&lt;node_id&gt;<br/>并发建树互斥锁 + 原子快照提交"]
    WT --> Gate["15 路全局并发闸门 + 槽位池<br/>internal/dock/pool.go<br/>无锁轮询 · 默认 15m 保留 · MaxReservedPerMount=8"]
    Gate --> Watch["运行器与早期失联快检<br/>internal/dock/runner*.go<br/>60s 无产出失联自动重派"]

    Watch --> FairLock["跨平台两级公平锁核心<br/>internal/dock/lock_fair.go<br/>High/Low 优先级 + FCFS 票据队列"]
    FairLock --> LockOS["极薄平台锁原语<br/>lock_unix.go (flock) / lock_windows.go (LockFileEx)"]

    Watch --> Backend["WorkerBackend 统一接口<br/>internal/dock/backend.go"]
    Backend --> D1["macOS 原生驱动<br/>axhelper/*.swift（8 模块）<br/>静默 AX + AXObserver Guardian"]
    Backend --> D2["Windows 原生驱动<br/>uia_windows.go + uia_selectors.go<br/>纯 Go UIA · 免 TCC · JSON 热校准"]
    Backend --> D3["无头 CLI 驱动<br/>backend_cli.go<br/>gemini-cli / claude / codex<br/>进程组回收 + 10MB 缓冲"]
    Backend --> D4["纯 Go API 驱动<br/>backend_api.go<br/>x-goog-api-key + 内置 shell-mcp 闭环"]

    D1 & D2 --> ShellMCP["agymate dock shell-mcp<br/>host_exec · read_files · edit_file · rg_search · read_log"]
    WT --> Merge["gswarm merge --verify-cmd<br/>拓扑序合码 · 验收失败自动 git reset --hard 回滚"]
```

### 五大关键机制

1. **Ready-Queue 动态就绪队列（`internal/dock/swarm.go`）**：
   彻底移除早期按 Wave 层级等待整波结束的同步栅栏。只要某个节点的全部前置依赖完成，调度器即刻将其推入就绪队列并拉起执行，消除长尾慢节点对无关分支的连带阻塞。
2. **Worktree 隔离与原子合码回滚**：
   所有写代码节点在 `<project_root>/.gemini-swarm/<run_id>/worktrees/<node_id>` 独立工作树执行；创建 worktree 受互斥锁保护防止并发修改 `.git/config` 冲突；收口提交采用 `git add -A` + `git reset -q HEAD -- .gemini-task .gemini-swarm`，彻底杜绝 `.gitignore` 规则导致的吞错丢代码；合并阶段若出现冲突或 `--verify-cmd` 失败，自动 `git reset --hard` 回滚主分支并保留现场 worktree。
3. **15 路并发硬护栏与 15 分钟槽位自动回收（`internal/dock/pool.go`）**：
   联合去重统计 `conv_pool.json` 活跃 PID 与 `tasks/*.json` 运行态，强钳位全局上限在 `[1, 15]`（`AGYMATE_DOCK_MAX_RUNNING` 可调保守值）；槽位默认保留窗口为 **15 分钟**（`GEMINI_APP_RUN_RESERVE_SEC` 可覆盖），单挂载目录最多保留 `MaxReservedPerMount = 8` 个槽位，`PruneIdlePoolEntries` 自动回收超限或过期槽位；派发后超过 60 秒（`AGYMATE_DOCK_EARLY_LOST_SEC`）无产出且连续失联触发早期自愈重派。
4. **跨平台两级公平锁（`lock_fair.go` + `lock_unix.go` / `lock_windows.go`）**：
   将高优先级（派发/追问/纠偏/停止）与低优先级（轮询/GC/预热）+ FCFS 票据调度、过期死进程票据清理与 `lock_hold.jsonl` 指标打点统一抽离至 `lock_fair.go`；Unix 与 Windows 仅保留 `flock` 与 `LockFileEx` / `PIDAlive` 极薄原语。
5. **四类跨平台驱动统一收敛**：
   macOS 通过内嵌编译的 8 个 Swift 模块实现不抢焦点后台派发与事件驱动 `AXObserver` 守护；Windows 通过纯 Go COM UIA 驱动免 TCC 权限运行并支持 `~/.config/agymate/win_uia_selectors.json` 热校准；Linux 及无头环境可直跑 `gemini-cli`/`claude`/`codex` 或纯 Go `api` 后端，四者共享同一套 Swarm、Ledger、Perf 与 `shell-mcp` 生态。

---

## 6. 核心业务数据流

### 6.1 实时配额、串号防护与自适应燃尽预测
- Hub 轮询本机运行中与离线实例的 Connect-RPC 接口，并将沙盒自有 OAuth 令牌（`internal/instances/account.go`）与实时 RPC 邮箱比对；一旦检测到 `accountMismatch`，拒绝归因和落盘，保留沙盒身份并挂起告警徽章。
- `internal/config/state.go` 通过语义脏检查记录 14 天配额趋势，并计算 `EstimateRunway`（综合近期冲刺速率与周期斜率输出 `hoursUntilEmpty`、`minutesUntilEmpty`、`safeBurnPctPerHour`、`paceRatio`），驱动 `agymate quota --best`、`agymate handoff` 与菜单栏紧急倒计时。
- `GET /api/overview` 经 `BuildOverview()` 剥离 `recentTasks`、`pool.slots` 与完整 `prompt` 后响应体积控制在约 `25 KB`，确保高频轮询与 SSE 刷新零卡顿。

### 6.2 只读 SQLite 账单、上下文法医与跨实例会话库
- `internal/telemetry/store.go` 以 `mode=ro&_pragma=query_only(1)` 打开每个发现实例的 SQLite WAL，配合 mtime/size 缓存与零分配 Protobuf 解析器，同时增量聚合 `~/.gemini/tmp/**/chats/session-*.json` 的 Gemini CLI 日志。
- 按 `parent_conversation_id` 将子代理成本归并至所属工作区，并在 `detail.go` 中逐轮判定上下文膨胀拐点与 4 类缓存断崖根因（`model_switch` / `idle_ttl` / `compaction` / `prefix_change`），输出估算浪费金额与 `/compact` 建议。

---

## 7. 安全设计原则（Security by Design）

完整威胁模型与漏洞披露流程见 **[SECURITY.md](../SECURITY.md)**，以下为架构层的六大硬防线：

### 7.1 只读零触碰默认登录态
- **零官方二进制篡改**：不修改 `/Applications/Antigravity.app` 或 `/Applications/Gemini.app` 的包体与签名；CDP 悬浮窗与汉化仅通过官方原生 `--remote-debugging-port=0` 挂载。
- **默认槽位只读保护**：官方 `main` 与 `ide` 实例在 CLI 与 Hub API 层均禁止 `stop`、`heal`、`delete` 操作（返回 `403 Forbidden`）。
- **零明文钥匙串读取与防串号**：macOS 体检绝不传递 `-w` 提取 Keychain 明文；隔离沙盒不软链宿主机 `~/Library/Keychains` 且启动携带 `--use-mock-keychain`，彻底阻断 Antigravity 2.36+ 账号串号。

### 7.2 API Key 请求头隔离与错误脱敏
- `internal/dock/backend_api.go` 调用 Gemini REST API 时强制使用官方 `x-goog-api-key` HTTP 请求头，**严禁**将密钥拼接在 URL `?key=` 查询参数中（避免被代理日志、崩溃栈或 HTTP 错误链泄露）。
- 所有网络请求失败返回的错误消息均经过统一密钥脱敏清洗后再落盘日志或返回给调用方；本地保存的 `gemini_api_key`、`hub.token`、`colab_accounts.json` 恒定 `0600` 权限落盘于 `0700` 目录。

### 7.3 Updater 链式符号链接 Zip-Slip 防护
- `internal/updater/zip.go` 中的 `ValidateZipSafe` 不仅校验常规 `../` 路径穿越，还跟踪压缩包内所有已声明的符号链接条目，**阻断后续文件或目录通过链式相对符号链接逃逸出目标解压目录**。
- `ExtractZipSafe` 在实际写入每一条目前实时执行 `filepath.EvalSymlinks` 复检，确保磁盘上已存在或刚创建的符号链接无法把文件重定向到目标目录之外；`extractArchive` 默认统一强制走 `ExtractZipSafe`。

### 7.4 隔离 Home 宿主机边界保护
- 当进程运行在测试沙盒或用户自定义的隔离 `HomeDir`（如 `HOME`、`AGYMATE_CONFIG`、`AGYMATE_STATE` 指向非宿主机默认路径）时：
  - `setup.Uninstall` 检测到 `isHostHomeIsolated` 为真时，**绝不删除宿主机 `/Applications/AgyMate.app`**，也不执行宿主机 `launchctl bootout`；
  - Linux `internal/service/` 在全部 `systemd` 入口强制检查 `isHostHomeIsolated`，且 `SystemdUnitPath` 在自定义 `HomeDir` 下忽略宿主机的 `XDG_CONFIG_HOME` 环境变量，杜绝污染宿主机用户级服务。

### 7.5 路径包含与 Guardian Fail-Closed
- Batch / Swarm / Research 与会话导出入口统一执行严格 ID 校验（`ValidateSafeID` / `uuidRe`）与目录包含校验（`ResolveContainedPath`），阻断路径穿越与篡改 `brief.md` 越界写盘。
- `internal/dock/guardian.go` 遵循 **Fail-Closed** 原则：策略文件缺失、损坏、为符号链接或权限过宽时自动降级为 `pause`（禁止自动审批）。

### 7.6 外联 SSRF 与隧道护栏
- `internal/notify/` 的 Webhook 客户端在底层拨号阶段实施 SSRF 校验；CDP 与 Colab 回环连接强制 `Proxy: nil` 绕过系统代理；Colab SSH 端口转发经 `proxy_guard` 锁死 `127.0.0.1` 并禁止暴露 VM 内部 `8080` 端口。
