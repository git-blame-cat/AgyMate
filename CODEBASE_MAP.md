# AgyMate 代码地图（CODEBASE_MAP）

> 面向人类开发者与 AI Agent 的首回合定位索引：一屏掌握最新目录树、全部高内聚模块边界、单二进制嵌入关系、验证命令与架构红线，跳过盲扫目录。

## 1. 仓库顶层目录树

```text
AgyMate/
├── cmd/
│   ├── agymate/                # Pure Go (CGO_ENABLED=0) 全平台主 CLI 与 Hub 入口
│   └── agymate-desktop/        # macOS 原生桌面伴侣 AgyMate.app (Wails v3, CGO_ENABLED=1)
├── internal/
│   ├── mcpproto/               # 统一 JSON-RPC 2.0 4MB 有界 NDJSON 传输、并发调用与取消引擎
│   ├── hubclient/              # 统一本地 Hub loopback 客户端（Token 自动注入 + 401 重载重试）
│   ├── config/                 # 静态配置、运行时状态机（14 天历史/Runway）、回环监听与路径解析
│   ├── version/                # 编译期版本锚点与 VCS 元数据
│   ├── rpc/                    # Antigravity 本地 Connect-RPC 通信客户端
│   ├── cdp/                    # CDP 监听、增量悬浮窗 HUD（hud.js）与可选内置汉化
│   ├── instances/              # 多实例发现、生命周期、OAuth 账号解析、符号链接策略与版本收敛
│   ├── telemetry/              # 只读 SQLite WAL/Protobuf 账单、FTS5 检索、缓存清理与脱敏导出
│   ├── hub/                    # 本地 Loopback HTTP 服务、默认拒绝读鉴权、SSE 与 REST 路由
│   ├── mcpapp/                 # Antigravity 原生 MCP App 服务与内嵌 dist/app.html
│   ├── dock/                   # 跨平台子代理引擎、Ready-Queue Swarm、公平锁、AX/UIA 与 shell-mcp
│   ├── colab/                  # 多账号 Colab PKCE OAuth2、CCU、看门狗、SSH 隧道与 GGUF 部署
│   ├── perks/                  # Ultra 7 池总账、gcloud 95% 预算护栏与 API Key 验活
│   ├── doctor/                 # 全链路只读诊断与安全自愈
│   ├── hooks/                  # 宿主 Hooks 无损安装与生命周期追踪
│   ├── service/                # LaunchAgent / systemd 后台服务注册与启停
│   ├── setup/                  # 自包含安装、初始化与无残留卸载编排
│   ├── notify/                 # Telegram 与通用 Webhook（拨号期 SSRF 防护）
│   ├── updater/                # 客户端版本检查、Zip-Slip 防护解压与 macOS 原子替换
│   └── gui/                    # macOS 桌面托盘逻辑与图标资产
├── frontend/                   # 零打包 Web 控制台（index.html + Tone UI CSS + js/ 8 子模块 + app.js）
├── mcpapp-ui/                  # Bun 构建的 MCP App 源码（构建产物落盘 internal/mcpapp/dist/app.html）
├── antigravity-plugin/         # 随单二进制内嵌的 Antigravity 插件清单与 3 套中文 Skill
├── docs/                       # 中文文档中心、架构白皮书、开发指南、桥接/Windows 指南与 FAQ
├── scripts/                    # 安装脚本（get.sh / install.sh）
├── embeds.go                   # 根包 //go:embed antigravity-plugin
├── config.schema.json          # ~/.config/agymate/config.json 完整 JSON Schema
└── Makefile                    # 构建、6 平台交叉校验、版本与 JS 语法门禁
```

---

## 2. 入口层（`cmd/`）

### `cmd/agymate/` — 纯 Go（`CGO_ENABLED=0`）跨平台主 CLI
- `cmd/agymate/main.go`：精简顶层 Cobra 根命令装配与全局标志入口。
- `cmd/agymate/init_cmd.go`、`setup_cmd.go`、`launch_cmd.go`：一条命令开箱向导（`agymate init`）、自包含部署/卸载（`setup`/`uninstall`）与 CDP 增强启动（`launch`）。
- `cmd/agymate/status_cmd.go`、`profile_cmd.go`、`telemetry_cmd.go`、`cache_cmd.go`：拆分后的状态/配额/交接、隔离沙盒与绑定管理、只读账单/会话检索/导出、缓存扫描清理命令。
- `cmd/agymate/dock_cmd.go`、`dock_advanced_cmd.go`、`dock_batch_cmd.go`、`dock_shell_mcp_cmd.go`、`dock_shim.go`：GeminiDock 单任务、进阶编排、批处理、内置 `shell-mcp` 与 `grun`/`geminidock`/`gswarm` 跨平台 Shim。
- `cmd/agymate/swarm_cmd.go`、`nightshift_cmd.go`、`fleet_cmd.go`、`guardian_cmd.go`：Ready-Queue Swarm 蜂群、Nightshift 夜间巡航、Fleet 集群与 Guardian 守护子命令。
- `cmd/agymate/colab_cmd.go`、`perks_cmd.go`、`update_agy_cmd.go`：Colab 云算力、Ultra 权益配额与官方客户端更新诊断命令。

### `cmd/agymate-desktop/` — macOS 原生桌面伴侣（`CGO_ENABLED=1`）
- `cmd/agymate-desktop/main.go`、`run_darwin.go`、`run_stub.go`：打包为 `AgyMate.app`，承载菜单栏 SSE 托盘与本地 Hub WebView，非 Darwin 平台走 `run_stub.go` 保持跨平台可编译。

---

## 3. 高内聚公共底层包（`internal/` 基础支撑）

- **`internal/mcpproto/`**：统一三套内置 MCP Server（`agymate_hub`、`agymate dock mcp`、`agymate dock shell-mcp`）的 JSON-RPC 2.0 底层协议栈——提供有界 4MB NDJSON 读写传输、并发安全写锁、并发 `tools/call` 分发与 `notifications/cancelled` 请求取消引擎。
- **`internal/hubclient/`**：统一本地 Hub 回环客户端（供 CLI、MCP App、桌面伴侣复用）——强制回环 `Proxy: nil`、自动注入 `X-AgyMate-Token`、遇到 `401` 自动从磁盘重载轮换后的 `hub.token` 并重试一次。
- **`internal/config/`**：
  - `config.go`：静态配置模型、加载与校验（对应 `config.schema.json`）；
  - `state.go`：`PersistentState` 运行时状态机、语义脏检查、14 天配额历史与 `EstimateRunway` 自适应燃尽预测；
  - `listen.go`（严格回环监听地址校验）与 `binary.go`（跨平台 CLI 路径解析）。
- **`internal/version/`**：`version.go`（编译期 `-ldflags` 注入 `Version`/`Commit`/`BuildTime`，受 `make version-check` 全局对齐校验）。
- **`internal/rpc/`**：`client.go`（Antigravity 本地 Language Server Connect-RPC 客户端）。
- **`internal/cdp/`**：`watcher.go`（120ms 回环 TCP 活性探测与增量指纹同步）、`hud.js`（Shadow-DOM 悬浮窗，支持 Hub Token 透传）与 `zh_inject.js`。

---

## 4. 核心领域业务包（`internal/`）

### 实例管理与隔离沙盒（`internal/instances/`）
- `paragravity.go`：隔离沙盒实例生命周期（创建、启停、重启、销毁、保护 `main`/`ide`）。
- `account.go`：`state.vscdb` 与 OAuth 令牌解析（兼容 Antigravity v2.41+ 统一令牌与串号校验）。
- `symlinks.go`：沙盒符号链接策略（`full`/`minimal`/`none`）、宿主机 Keychain 防泄漏清理与安全迁移。
- `discovery.go`、`version_sync.go`、`shell_bridge.go`：跨平台进程发现、官方自动更新版本收敛与托管 Shell RC Bridge。
- `launch_exec.go`、`launch_darwin.go`、`launch_other.go`、`window_darwin.go`、`window_other.go`、`proc_unix.go`、`proc_windows.go`：平台进程与窗口控制隔离。

### 只读遥测与会话知识库（`internal/telemetry/`）
- `store.go`：严格只读（`mode=ro&_pragma=query_only(1)`）快照、mtime/size 缓存与按工作区聚合。
- `search.go`：跨实例 FTS5 / LIKE 会话全文检索与分页浏览。
- `cache_gc.go`：与只读遥测严格隔离的写盘缓存扫描与清理逻辑。
- `detail.go`、`parser.go`、`export.go`、`gemini_cli.go`、`pricing_override.go`：零分配 Protobuf 线协议解析、上下文法医（膨胀拐点/缓存断崖）、`digest`/`full`/`handoff` 脱敏导出、Gemini CLI 日志聚合与 `pricing.json` 热加载。

### 本地 Hub 与 MCP App（`internal/hub/` & `internal/mcpapp/`）
- `internal/hub/server.go`、`security.go`：本地回环 HTTP 服务、`securityGuard`（全 `/api/*` 默认拒绝读鉴权，仅豁免 `/api/health`、`/api/events`、`/api/colab/oauth/callback`，未鉴权跨域 GET 拒绝回写 CORS）。
- `internal/hub/overview.go`、`recommend.go`、`hud_builder.go`：轻量化概览聚合（~25KB）、Runway 智能切号推荐（含离线满血待命候选）与 HUD 状态构造。
- `internal/hub/handlers_*.go`：`handlers_instances.go`、`handlers_sessions.go`、`handlers_telemetry.go`、`handlers_dock.go`、`handlers_dock_batch.go`、`handlers_geminidock.go`、`handlers_colab.go`、`handlers_perks.go`、`handlers_config.go`、`handlers_updater.go`。
- `internal/mcpapp/`：`server.go`（基于 `internal/mcpproto` 与 `internal/hubclient` 的 `agymate_hub` MCP Server）、`embed.go` 与单文件产物 `dist/app.html`。

### 跨平台子代理引擎与 Ready-Queue Swarm（`internal/dock/`）
- **后端抽象与执行**：`backend.go`（`WorkerBackend` 统一接口）、`backend_api.go`（纯 Go API，使用 `x-goog-api-key` 请求头与错误脱敏）、`backend_cli.go`（无头 CLI，进程组回收 + 10MB 有界输出）、`manager.go`、`pool.go`（15 路全局并发护栏、默认 15 分钟保留期、`MaxReservedPerMount = 8`）、`ledger.go`、`types.go`、`paths.go`。
- **任务运行器（4 文件拆分）**：`runner.go`、`runner_ops.go`、`runner_precheck.go`、`runner_helpers.go`（含 60s 早期失联快检自愈）。
- **高阶编排**：`swarm.go`（**Ready-Queue 动态就绪队列** + Git Worktree 隔离 + 验绿原子合码回滚）、`batch.go`、`nightshift.go`、`fleet.go`、`fleet_native.go`、`guardian.go`、`advanced.go`、`research.go`。
- **跨平台公平锁**：`lock_fair.go`（跨平台两级优先级 + FCFS 票据调度核心）+ `lock_unix.go`（`flock` 薄原语）/`lock_windows.go`（`LockFileEx` 薄原语）。
- **平台桌面驱动**：
  - macOS：`helper_darwin.go` + `axhelper/*.swift`（8 个模块化 Swift 源码：`00_common.swift`、`10_ax_core.swift`、`20_media_and_features.swift`、`30_dispatch.swift`、`40_conv_ops.swift`、`50_approval_and_locks.swift`、`60_guardian.swift`、`main.swift`）；
  - Windows：`helper_windows.go` + `uia_windows.go` + `uia_selectors.go`（纯 Go 原生 UIA 与 JSON 选择器热覆盖）；
  - 其他平台：`helper_other.go`。
- **MCP 与本地工具**：`mcp.go`、`mcp_advanced.go`、`local_mcp.go`、`shell_mcp.go`（基于 `internal/mcpproto`）、`shell_mcp_noise.go`（终端噪音折叠器）、`shell_mcp_unix.go`、`shell_mcp_windows.go`（`taskkill /T /F` 进程树清理）。
- **质量与运维**：`health.go`、`gc.go`（只读候选筛选与受管侧栏回收）、`perf.go`、`prompts.go`、`validators.go`。

### 桌面端、算力、权益与运维子系统
- `internal/gui/`：`app_darwin.go`、`app_stub.go`、`options.go`、`assets.go`、`icon-1024.png`、`tray.png`。
- `internal/colab/`：`client.go`、`oauth.go`、`tunnel.go`、`cli_driver.go`、`quant.go`、`watchdog.go`、`workbench.go`、`embed_assets.go`、`proc_unix.go`、`proc_windows.go` 及 `assets/{llama_worker,notebook_worker,proxy_guard,watchdog}.py`。
- `internal/perks/`：`manager.go`、`agents.go`、`apikey.go`、`gcloud.go`、`types.go`。
- `internal/doctor/`：`types.go`、`agent_config.go`、`plugin.go`、`sidecar.go`、`fusion_checks.go`、`doctor_darwin.go`、`doctor_other.go`。
- `internal/hooks/`、`internal/service/`、`internal/setup/`、`internal/notify/`、`internal/updater/`（含 `ValidateZipSafe` / `ExtractZipSafe` 链式符号链接 Zip-Slip 防护）。

---

## 5. 前端、插件与文档目录

- **`frontend/`**：零打包 Tone UI v1.3 Web 控制台与 Sidecar UI。
  - `frontend/embed.go`：暴露 `frontend.FS()`（内嵌 `index.html`、`tokens.css`、`style.css`、`i18n.js`、`js/*.js`、`app.js`、`logo.svg`、`fonts/`）。
  - `frontend/js/`（8 个高内聚零打包子模块，通过 `window.__agymate` (`NS`) 显式共享契约）：
    - `utils.js`：通用工具、安全存储（兼容不透明 `null` Origin）与格式化函数；
    - `modals.js`：创建实例、`⌘K` 快速跳转与各类模态对话框；
    - `charts.js`：配额环、趋势图与热力图绘制；
    - `workbench.js`：会话详情、上下文法医与脱敏导出工作台；
    - `recap.js`：纯前端双语 SVG / PNG 复盘分享卡渲染；
    - `dock-panel.js`：子代理中枢、Guardian 控制面与 Swarm 舰队视图；
    - `colab-perks.js`：Colab 算力池与 Ultra 7 大权益视图；
    - `settings-views.js`：体检、缓存与分标签设置视图。
  - `frontend/app.js`：精简主骨架（状态协调、SSE 监听、路由切换与全局事件装配）。
- **`mcpapp-ui/`**：Bun 构建的 MCP App 源码（`package.json`、`build.mjs`、`src/main.js`、`src/styles.css`），`make build-mcp-app` 生成单文件 `internal/mcpapp/dist/app.html`。
- **`antigravity-plugin/`**：随单二进制内嵌的 Antigravity 插件包（`plugin.json`、`mcp_config.json`、`scripts/run-mcp.sh`、`skills/{agymate,gemini-app,gswarm}/SKILL.md`）。
- **`docs/`**：`README.md`、`architecture.md`、`development.md`、`gemini-app-bridge.md`、`windows-guide.md`、`agent-routing-template.md`、`faq.md` 与 `assets/*.png`。

---

## 6. 单二进制嵌入关系

AgyMate 采用自包含单二进制分发，核心静态与脚本资源均通过 `//go:embed` 编译期打入：

- `embeds.go`：`//go:embed antigravity-plugin` → `AntigravityPluginFS()`，供 `internal/setup` 与 `doctor --fix` 离线释放插件与 Skill。
- `frontend/embed.go`：`//go:embed index.html tokens.css style.css i18n.js js app.js logo.svg fonts` → `frontend.FS()`，由 `internal/hub/server.go` 注入 `<meta name="agymate-token">` 后托管。
- `internal/mcpapp/embed.go`：嵌入 `internal/mcpapp/dist/app.html`；改动 `mcpapp-ui/` 或 `frontend/tokens.css` 后必须重编并提交该产物。
- `internal/dock/helper_darwin.go`：嵌入 `internal/dock/axhelper/*.swift` 8 个模块，首次运行由本机 `swiftc` 编译至 `~/.local/share/agymate/dock/bin/gemini-ax-helper`。
- `internal/colab/embed_assets.go` / `internal/gui/assets.go`：分别嵌入远端 Colab Python Worker 脚本与 macOS 桌面应用图标。

---

## 7. 核心验证与构建命令

- **`make check`**：完整本地门禁（`go vet ./...` → `go test -race ./...` → `make js-check` → `make version-check` → `make build`）。
- **`make cross-check`**：纯 Go（`CGO_ENABLED=0`）**6 平台**交叉编译校验（`darwin/{arm64,amd64}`、`linux/{amd64,arm64}`、`windows/{amd64,arm64}`）并执行 Linux/Windows `go vet ./...`。
- **`make build-mcp-app`**：用 Bun 重新打包 `mcpapp-ui/` 生成 `internal/mcpapp/dist/app.html`（无 Bun 时回退校验已提交产物）。
- **`make build-app` / `make install-app`**：仅 macOS（`CGO_ENABLED=1`、`MACOSX_DEPLOYMENT_TARGET=13.0`），构建图标、`Info.plist`、签名并原子安装 `AgyMate.app`。
- **`make version-check` / `make js-check`**：校验 `version.go`、`antigravity-plugin/plugin.json`、`mcpapp-ui/package.json`、`internal/mcpapp/dist/app.html` 四处版本对齐，以及 `frontend/i18n.js`、`frontend/js/*.js`、`frontend/app.js`、`internal/cdp/hud.js`、`mcpapp-ui/` 全部 JS 语法。
- **前端与 Tone UI 门禁**：
  - `go test -v ./internal/hub -run "TestFrontendCrossIIFEScopeAndLoadOrder|TestFrontendI18nEnglishCoverage"`：校验 8 个零打包 IIFE 子模块跨文件作用域/加载顺序及英文模式零中文残留；
  - `tone.mjs audit` / `tone.mjs verify`（Tone UI v1.3 静态审计与 4 视口含 390px 移动端 + 动效无障碍实机校验，目标 `100/100`、`0E/0W`、`0px` 溢出）。
- **发版流水线（`.github/workflows/release.yml`）**：解耦为 `verify-linux → release`（GoReleaser 快速发布 6 平台 CLI）与 `verify-linux + release → release-macos-app`（单台 `macos-latest` runner 顺序构建并一次性上传 `arm64` + `amd64` 桌面包，支持 `workflow_dispatch` 手动补传）。

---

## 8. 架构边界与工程红线

- **严格只读 SQLite**：`internal/telemetry/` 访问 Antigravity 与 Gemini CLI 本地数据库恒定 `mode=ro&_pragma=query_only(1)`；缓存清理严格隔离在 `cache_gc.go`。
- **默认拒绝读鉴权与纯回环**：`internal/config/listen.go` 拒绝非回环监听；`internal/hub/security.go` 保护全部 `/api/*`（仅 3 条显式豁免），未鉴权跨域 GET 不回写 CORS 头；客户端复用 `internal/hubclient/` 自动注入与轮换 Token。
- **三套 MCP 统一协议层**：`agymate_hub`、`agymate dock mcp`、`agymate dock shell-mcp` 必须复用 `internal/mcpproto/`，禁止重复手写 NDJSON 读写或取消状态机。
- **跨平台 `WorkerBackend` 与零 CGO**：平台差异严格通过 `*_darwin.go`、`*_windows.go`、`*_unix.go`、`*_other.go` 隔离，`./cmd/agymate` 必须始终通过 6 平台 `make cross-check`。
- **隔离 Home 宿主机边界**：自定义或测试隔离 `HomeDir` 下，严禁删除宿主机 `/Applications/AgyMate.app` 或读取宿主机 `XDG_CONFIG_HOME` / `systemd`。
- **版本与产物原子对齐**：改动版本号或 `mcpapp-ui/` / `frontend/tokens.css` 后，必跑 `make build-mcp-app && make version-check`。

---

## 9. 常见改动快速定位

- **新增/修改 CLI 子命令**：看 `cmd/agymate/main.go` 与对应 `*_cmd.go`，同步检查 `TestSkillDocCLICommandsMatchCobra`。
- **修改本地 Hub API 或鉴权**：看 `internal/hub/{server,security}.go` 与对应 `handlers_*.go`，客户端调用看 `internal/hubclient/` 与 `frontend/js/*.js`。
- **调整 Dashboard / Sidecar 界面**：按职责修改 `frontend/js/{utils,modals,charts,workbench,recap,dock-panel,colab-perks,settings-views}.js` 或 `frontend/app.js`，必跑 `make js-check` 与 `TestFrontendCrossIIFEScopeAndLoadOrder`。
- **修改任意 MCP Server 传输或工具**：底层传输看 `internal/mcpproto/`；工具注册分别看 `internal/mcpapp/server.go`、`internal/dock/mcp*.go`、`internal/dock/shell_mcp.go`。
- **修改 GeminiDock 调度、锁或平台驱动**：接口看 `internal/dock/backend.go`，公平锁核心看 `lock_fair.go`，Swarm 调度看 `swarm.go`，macOS 看 `axhelper/*.swift`，Windows 看 `uia_windows.go`，改完必跑 `make cross-check`。
- **调整遥测、检索或计费表**：快照看 `internal/telemetry/store.go`，检索看 `search.go`，法医看 `detail.go`，费用覆盖看 `pricing_override.go`。
