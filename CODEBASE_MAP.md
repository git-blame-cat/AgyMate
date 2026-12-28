# AgyMate 代码地图（CODEBASE_MAP）

> 面向人类开发者与 AI Agent 的首回合定位索引：一屏掌握入口、核心包、前端/插件目录、单二进制嵌入、验证命令与架构红线，跳过盲扫目录。

## 1. 入口层（`cmd/`）

### `cmd/agymate/` — 纯 Go（`CGO_ENABLED=0`）跨平台主 CLI
- `cmd/agymate/main.go`：顶层命令路由与全局标志解析。
- `cmd/agymate/launch_cmd.go`、`cmd/agymate/setup_cmd.go`、`cmd/agymate/v09_cmds.go`：实例启动、一键初始化、配置/状态等基础子命令。
- `cmd/agymate/dock_cmd.go`、`cmd/agymate/dock_advanced_cmd.go`、`cmd/agymate/dock_batch_cmd.go`：GeminiDock 单任务、进阶编排与批处理子命令。
- `cmd/agymate/dock_shell_mcp_cmd.go`、`cmd/agymate/dock_shim.go`：本地 Shell MCP 服务与兼容 Shim 入口。
- `cmd/agymate/swarm_cmd.go`、`cmd/agymate/nightshift_cmd.go`、`cmd/agymate/fleet_cmd.go`、`cmd/agymate/guardian_cmd.go`：Swarm 蜂群、Nightshift 夜间巡航、Fleet 集群与 Guardian 守护子命令。
- `cmd/agymate/colab_cmd.go`、`cmd/agymate/perks_cmd.go`、`cmd/agymate/update_agy_cmd.go`：Colab 算力桥接、权益配额与自升级命令。

### `cmd/agymate-desktop/` — macOS 原生桌面伴侣（`CGO_ENABLED=1`）
- `cmd/agymate-desktop/main.go`、`run_darwin.go`、`run_stub.go`：打包为 `AgyMate.app`，承载菜单栏托盘与本地 Hub WebView，非 Darwin 平台走 `run_stub.go` 保持跨平台可编译。

## 2. Go 核心业务包（`internal/`）

### 基础配置、版本与协议
- `internal/config/`：`config.go`（配置模型与加载，对应 `config.schema.json`）、`listen.go`（回环监听地址规范化）、`binary.go`（CLI 路径解析）。
- `internal/version/`：`version.go`（编译期 `-ldflags` 注入 `Version`/`Commit`/`BuildTime`，受 `make version-check` 全局对齐校验）。
- `internal/rpc/`：`client.go`（Antigravity 本地 Language Server / RPC 通信客户端）。
- `internal/cdp/`：`watcher.go`（Chrome DevTools Protocol 监听与重连）、`hud.js`（注入宿主页面的轻量浮动 HUD）。

### 实例管理与只读遥测
- `internal/instances/`：
  - `discovery.go`、`paragravity.go`、`shell_bridge.go`、`version_sync.go`：多实例发现、ParaGravity 协同、Shell Bridge 与版本同步。
  - `launch_exec.go`、`launch_darwin.go`、`launch_other.go`、`window_darwin.go`、`window_other.go`、`proc_unix.go`、`proc_windows.go`：跨平台进程/窗口启动与控制。
- `internal/telemetry/`：
  - `store.go`、`parser.go`、`detail.go`、`gemini_cli.go`：只读解析 Antigravity 与 Gemini CLI 本地 SQLite/日志遥测数据。
  - `pricing_override.go`、`export.go`：模型计费覆盖表与结构化导出。

### 本地 Hub 与 MCP App
- `internal/hub/`：
  - `server.go`、`security.go`：本地 HTTP Hub 主服务与回环 + Token 鉴权中间件。
  - `overview.go`、`recommend.go`、`hud_builder.go`：总览聚合、推荐路由与 HUD 状态构造。
  - `handlers_instances.go`、`handlers_sessions.go`、`handlers_telemetry.go`：实例、会话与遥测 REST/SSE 接口。
  - `handlers_dock.go`、`handlers_dock_batch.go`、`handlers_geminidock.go`：Dock/GeminiDock 任务与批处理接口。
  - `handlers_colab.go`、`handlers_perks.go`、`handlers_config.go`、`handlers_updater.go`：Colab、权益、配置与更新接口。
- `internal/mcpapp/`：`server.go`（MCP App 协议服务）、`embed.go`（内嵌 `dist/app.html`）、`dist/app.html`（单文件构建产物）。

### GeminiDock 任务编排与跨平台后端（`internal/dock/`）
- 抽象与调度：`backend.go`（`WorkerBackend` 核心接口）、`backend_api.go`、`backend_cli.go`、`manager.go`、`runner.go`、`pool.go`、`ledger.go`、`types.go`、`paths.go`。
- 高阶编排：`batch.go`、`swarm.go`、`nightshift.go`、`fleet.go`、`fleet_native.go`、`guardian.go`、`advanced.go`、`research.go`。
- MCP 与本地工具：`mcp.go`、`mcp_advanced.go`、`local_mcp.go`、`shell_mcp.go`、`shell_mcp_noise.go`、`shell_mcp_unix.go`、`shell_mcp_windows.go`。
- 平台辅助与质量保障：`helper_darwin.go`、`ax_helper.swift`、`helper_windows.go`、`uia_windows.go`、`uia_selectors.go`、`helper_other.go`、`lock_unix.go`、`lock_windows.go`、`health.go`、`gc.go`、`perf.go`、`prompts.go`、`validators.go`。

### 桌面端、算力、权益与运维子系统
- `internal/gui/`：`app_darwin.go`、`app_stub.go`、`options.go`、`assets.go`、`icon-1024.png`、`tray.png`（macOS 原生托盘与图标资产）。
- `internal/colab/`：`client.go`、`oauth.go`、`tunnel.go`、`cli_driver.go`、`quant.go`、`watchdog.go`、`workbench.go`、`embed_assets.go`、`proc_unix.go`、`proc_windows.go` 与 `assets/{llama_worker,notebook_worker,proxy_guard,watchdog}.py`。
- `internal/perks/`：`manager.go`、`agents.go`、`apikey.go`、`gcloud.go`、`types.go`（权益、API Key 与 gcloud 凭证管理）。
- `internal/doctor/`：`types.go`、`agent_config.go`、`plugin.go`、`sidecar.go`、`fusion_checks.go`、`doctor_darwin.go`、`doctor_other.go`（全链路诊断自检）。
- `internal/hooks/`：`installer.go`、`tracker.go`（宿主 Hooks 安装与生命周期状态追踪）。
- `internal/service/`：`service.go`（LaunchAgent / systemd / Windows 后台服务注册与启停）。
- `internal/setup/`：`setup.go`（一键初始化编排：CLI、插件、Hooks、Sidecar、后台服务）。
- `internal/notify/`：`telegram.go`、`webhook.go`（任务完成与异常告警通知）。
- `internal/updater/`：`types.go`、`semver.go`、`zip.go`、`plist.go`、`updater_darwin.go`、`updater_other.go`、`exchange_darwin.go`（版本检查与 macOS `.app` 原子替换）。

## 3. 前端、插件与文档目录

- `frontend/`：零打包 Web Dashboard 与 Sidecar UI。
  - `frontend/embed.go`：向 Go 二进制暴露 `frontend.FS()`。
  - `frontend/index.html`、`tokens.css`、`style.css`、`i18n.js`、`app.js`、`logo.svg`、`fonts/tone-fonts.css`（Tone Token 与自托管字体）。
- `mcpapp-ui/`：Bun 构建的 MCP App 源码。
  - `mcpapp-ui/package.json`、`build.mjs`、`src/main.js`、`src/styles.css`；`bun run build` 生成单文件 `internal/mcpapp/dist/app.html`。
- `antigravity-plugin/`：随单二进制内嵌分发的 Antigravity 插件包。
  - `plugin.json`、`mcp_config.json`、`scripts/run-mcp.sh`、`skills/{agymate,gemini-app,gswarm}/SKILL.md`。
- `docs/`：项目架构与运维文档。
  - `docs/README.md`、`architecture.md`、`agent-routing-template.md`、`gemini-app-bridge.md`、`windows-guide.md`、`faq.md`。

## 4. 单二进制嵌入关系

AgyMate 采用自包含单二进制分发，所有静态资源在编译期通过 `//go:embed` 打入可执行文件：

- `embeds.go`（根包 `agymate`）：`//go:embed antigravity-plugin` -> `AntigravityPluginFS()`，供 `internal/setup` 离线释放插件清单与 Skill。
- `frontend/embed.go`：`//go:embed index.html tokens.css style.css i18n.js app.js logo.svg fonts/...` -> `frontend.FS()`，由 `internal/hub/server.go` 直接托管。
- `internal/mcpapp/embed.go`：嵌入 `internal/mcpapp/dist/app.html`；改动 `mcpapp-ui/` 后必须重新构建并提交该产物，且版本号与 `internal/version/version.go` 一致。
- `internal/colab/embed_assets.go` / `internal/gui/assets.go`：分别嵌入 Colab Python Worker 脚本与 macOS 应用/托盘图标。

## 5. 核心验证与构建命令

- `make check`：完整本地门禁（`go vet ./...` -> `go test -race ./...` -> `make js-check` -> `make version-check` -> `make build`）。
- `make cross-check`：纯 Go（`CGO_ENABLED=0`）6 平台交叉编译校验（`darwin/{arm64,amd64}`、`linux/{amd64,arm64}`、`windows/amd64`）并执行 Linux/Windows `go vet ./...`。
- `make build-app`：仅 macOS（`CGO_ENABLED=1`、`MACOSX_DEPLOYMENT_TARGET=13.0`），构建图标、生成 `Info.plist` 并签名产出 `bin/AgyMate.app`。
- `make version-check` / `make js-check`：校验 `version.go`、`antigravity-plugin/plugin.json`、`mcpapp-ui/package.json`、`internal/mcpapp/dist/app.html` 版本同步，以及全部前端/HUD/MCP App JS 语法。
- `.github/workflows/release.yml`：CI 发布解耦为 `verify-linux -> release`（GoReleaser 快速发布 6 平台 CLI 与 `checksums.txt`）及 `verify-macos + release -> release-macos-app`（`arm64`/`amd64` 异步上传 `AgyMate.app`）。

## 6. 架构边界与工程红线

- **只读 SQLite**：`internal/telemetry/` 访问 Antigravity 与 Gemini CLI 本地 SQLite 时必须保持严格只读，严禁写入、建表或长持锁影响宿主 IDE。
- **纯回环 + Token 鉴权**：`internal/config/listen.go` 与 `internal/hub/security.go` 默认仅绑定 `127.0.0.1`，所有敏感变更与本地执行接口必须校验回环来源与 Hub Token，严禁无鉴权暴露至局域网/公网。
- **跨平台 `WorkerBackend` 隔离**：`internal/dock/backend.go` 统一抽象执行后端，平台特定能力严格通过 `*_darwin.go`、`*_windows.go`、`*_unix.go`、`*_other.go` 构建标签隔离，确保 `./cmd/agymate` 在 `CGO_ENABLED=0` 下全平台零 CGO 依赖编译通过。
- **版本与产物原子对齐**：凡调整版本号或 `mcpapp-ui/` 源码，必须同步更新 `internal/version/version.go`、`antigravity-plugin/plugin.json`、`mcpapp-ui/package.json` 并重新构建 `internal/mcpapp/dist/app.html`，避免 CI `verify-linux` 失败。

## 7. 常见改动快速定位

- **新增/修改 CLI 子命令**：先看 `cmd/agymate/main.go` 与对应 `*_cmd.go`，业务逻辑下沉至 `internal/`。
- **修改本地 Hub API 或鉴权**：先看 `internal/hub/server.go`、`security.go` 与对应 `handlers_*.go`，前端调用点在 `frontend/app.js`。
- **调整 Dashboard / Sidecar 界面**：编辑 `frontend/{index.html,tokens.css,style.css,i18n.js,app.js}`，跑 `make js-check` 校验语法。
- **调整 MCP App 界面或协议**：后端看 `internal/mcpapp/server.go`，前端改 `mcpapp-ui/src/` 后运行 `make build-mcp-app` 更新 `internal/mcpapp/dist/app.html`。
- **修改 GeminiDock 调度/并发/平台辅助**：核心接口在 `internal/dock/backend.go`，平台实现在 `helper_{darwin,windows,other}.go`，改完必跑 `make cross-check`。
- **调整遥测统计或计费表**：只读解析在 `internal/telemetry/{store,parser,gemini_cli}.go`，费用覆盖在 `pricing_override.go`。
- **发版与 CI 流水线**：版本锚点在 `internal/version/version.go`，GoReleaser 配置在 `.goreleaser.yaml`，GitHub Actions 在 `.github/workflows/release.yml`。
