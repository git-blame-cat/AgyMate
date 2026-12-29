# AgyMate 开发者与贡献指南

> 本文面向参与 AgyMate 源码开发、模块扩展、本地校验与发版维护的开发者。关于 PR 礼仪、Issue 模板与行为准则，可配合查阅 [CONTRIBUTING.md](../CONTRIBUTING.md) 与 [代码地图](../CODEBASE_MAP.md)。
> 返回：[文档中心](README.md) · [项目首页](../README.md) · [系统架构](architecture.md)

---

## 1. 本地开发环境要求

| 工具 | 版本要求 | 用途说明 |
| :--- | :--- | :--- |
| **Go** | **1.24+**（当前 `go.mod` 为 `1.26.0`） | 编译核心 Pure Go CLI/Hub、运行单测与 6 平台交叉校验 |
| **Node.js** | 18+（推荐 20+） | 运行 `make js-check` 语法校验、跨 IIFE 作用域审计测试与 Tone UI 校验 |
| **Bun** | 最新稳定版（可选，修改 `mcpapp-ui/` 时必需） | 构建 `mcpapp-ui/` 生成单文件内嵌产物 `internal/mcpapp/dist/app.html` |
| **macOS Xcode CLT** | macOS 13+（仅 macOS 可选） | 编译 `AgyMate.app`（`CGO_ENABLED=1`）及首次运行 `agymate dock` 编译 `axhelper/*.swift` |
| **Git** | 2.30+ | 日常开发与验证 Swarm Git Worktree 隔离编排 |

快速拉取并完成首次全量校验：

```bash
git clone https://github.com/realchendahuang/AgyMate.git
cd AgyMate
make check
```

---

## 2. 目录与模块职责速查

修改前建议先看 **[CODEBASE_MAP.md](../CODEBASE_MAP.md)** 一步定位文件。瘦身后全仓收敛为 **核心 20 个高内聚 Go 包** 与 **7 个零打包前端子模块**，常用核心边界如下：

- **CLI 入口**：`cmd/agymate/`（`main.go` + `init_cmd.go`、`status_cmd.go`、`profile_cmd.go`、`telemetry_cmd.go`、`cache_cmd.go`、`dock_cmd.go`、`swarm_cmd.go`、`fleet_cmd.go`、`guardian_cmd.go` 等）。CLI 层只做参数解析、输出格式化与退出码映射，核心逻辑一律下沉至 `internal/`。
- **公共底层包**：
  - `internal/mcpproto/`：所有内置 stdio MCP Server（`agymate_hub`、`dock mcp`、`dock shell-mcp`）的统一 JSON-RPC 2.0 4MB 有界 NDJSON 传输、写锁与取消引擎；
  - `internal/hubclient/`：本地 Hub 回环客户端（供 CLI、`internal/mcpapp` 与桌面伴侣统一复用），自动处理 `X-AgyMate-Token` 注入与 `401` 令牌重载重试。
- **核心业务包**：
  - `internal/config/`：`config.go`（静态配置）+ `state.go`（运行时状态机与 14 天/Runway 预测）+ `listen.go` + `binary.go`；
  - `internal/telemetry/`：`store.go`（只读快照）+ `search.go`（FTS5/LIKE）+ `cache_gc.go`（写盘清理隔离）+ `detail.go` + `parser.go` + `export.go`；
  - `internal/instances/`：`paragravity.go`（生命周期）+ `account.go`（`state.vscdb`/OAuth）+ `symlinks.go`（符号链接策略）+ `discovery.go` + `version_sync.go`；
  - `internal/dock/`：`lock_fair.go` + `lock_unix.go`/`lock_windows.go` + `axhelper/*.swift`（8 模块）+ `uia_windows.go`（真实批检与会话级守护）+ `runner*.go`（4 文件）+ `swarm.go`（Ready-Queue）；
  - `internal/cdp/` 与 `internal/notify/`：HUD 内置 20 条 LRU 缓存；通知模块采用共享连接池与指数退避重试。
- **零打包 Web 前端**：`frontend/js/` 7 个模块（`utils.js`、`modals.js`、`charts.js`、`workbench.js`、`recap.js`、`dock-panel.js`、`settings-views.js`）+ 精简骨架 `frontend/app.js`，对应 **4 个核心主视图（总览 / 账单 / 会话 / 子代理）+ 2 个运维工具（体检 / 缓存）+ 设置**。

---

## 3. 常见扩展开发规范

### 3.1 新增 CLI 子命令

1. **创建或追加命令文件**：按领域放入 `cmd/agymate/<domain>_cmd.go`（例如状态类放 `status_cmd.go`，缓存类放 `cache_cmd.go`），在 `main.go` 或对应父命令中挂载 Cobra `Command`。
2. **下沉业务逻辑**：在 `internal/<pkg>/` 实现纯函数/结构体方法并编写 `-race` 单测，CLI 层尽量保持薄封装；调用本地 Hub 时复用 `internal/hubclient/`。
3. **支持 `--json` 与脱敏**：面向自动化/Agent 的查询命令应提供稳定的 `--json` 输出；涉及本机路径或账号的诊断命令支持 `--redact`。
4. **同步 Skill 与门禁检查**：若向内置 Skill（`antigravity-plugin/skills/*/SKILL.md`）添加了新命令示例，务必运行 `TestSkillDocCLICommandsMatchCobra`，防止文档示例与真实 Cobra 命令树漂移：
   ```bash
   go test -v ./cmd/agymate -run TestSkillDocCLICommandsMatchCobra
   ```

### 3.2 新增 Hub HTTP API

1. **编写处理器**：在 `internal/hub/handlers_<domain>.go` 新增 `handle*` 方法，并在 `internal/hub/server.go` 的 `http.ServeMux` 中注册路由。
2. **遵循默认拒绝读鉴权与统一校验**：`internal/hub/security.go` 的 `requiresReadAuth` 采用反向白名单——**所有 `/api/*` 路由默认受 `X-AgyMate-Token` / `Bearer` 保护**（仅豁免 `/api/health` 与 `/api/events`）。除非有明确的公开健康探针需求，**严禁**随意扩大豁免名单；所有写接口须接入统一请求解码与参数校验，SSE 订阅须遵守并发上限护栏。
3. **控制响应体积**：禁止在 `GET /api/overview` 中塞入大体积任务列表、槽位数组或完整 `prompt` 正文，明细数据应放在独立子路由按需拉取。
4. **同步客户端与单测**：若 CLI/MCPApp 需调用该新接口，在 `internal/hubclient/` 补充方法，并在 `internal/hub/` 补充覆盖 `401`（无 Token）、`403`（非法 Origin/Host）与 `200`（有效 Token）的测试。

### 3.3 新增或修改前端视图模块（`window.__agymate` 契约与门禁）

AgyMate Web 控制台采用**零构建工具（No-Bundler）多 IIFE 模块化架构**，所有模块按顺序通过 `<script>` 加载，避免引入复杂前端构建链：

1. **模块划分与加载顺序**：
   - 将新视图逻辑封装在独立 IIFE 文件 `frontend/js/<module>.js` 中；
   - 在 `frontend/index.html` 中按依赖顺序引入 `<script src="/js/<module>.js"></script>`（基础工具 `utils.js` 在前，各业务视图居中，总协调骨架 `app.js` 在最后）；
   - 确认 `frontend/embed.go` 已覆盖 `js` 目录（`//go:embed ... js ...`），同时 `Makefile` 的 `JS_FILES` 通配 `frontend/js/*.js`。
2. **`window.__agymate` (`NS`) 显式契约**：
   - 每个模块顶部统一声明 `const NS = (window.__agymate = window.__agymate || {});`；
   - **禁止跨 IIFE 隐式依赖全局变量或未导出的顶层函数**。跨模块调用的工具函数、状态 getter/setter（如 `NS.syncDockNavBadge`、`NS.shellQuote`、`NS.safeStorageGet`）必须显式挂载到 `NS` 并在使用处解构或通过 `NS.<fn>` 调用；
   - 所有 `localStorage` 访问必须走 `NS.safeStorageGet/Set/Remove`，防止在 Magpie/WebView 的不透明 `null` Origin 沙盒中触发 `SecurityError`。
3. **必跑两大前端静态门禁**：
   - **`TestFrontendCrossIIFEScopeAndLoadOrder`**（位于 `internal/hub/frontend_scope_test.go`）：解析 `frontend/index.html` 中的真实 `<script>` 加载顺序，借助 Node `vm` 沙盒与静态作用域审计，拦截任何跨 IIFE 未定义符号或加载顺序倒置；
   - **`TestFrontendI18nEnglishCoverage`**：校验英文切换模式下不存在漏翻的静态或动态中文残留（含 `recap.js` Canvas 复盘导出图）。
   ```bash
   make js-check
   go test -v ./internal/hub -run "TestFrontendCrossIIFEScopeAndLoadOrder|TestFrontendI18nEnglishCoverage"
   ```

---

## 4. 本地校验与测试指南

提交代码前请按改动范围运行对应校验：

| 命令 | 覆盖范围与用途 | 适用场景 |
| :--- | :--- | :--- |
| `make build-mcp-app` | 用 Bun 重新打包 `mcpapp-ui/` 生成 `internal/mcpapp/dist/app.html` | 改动 `mcpapp-ui/` 或 `frontend/tokens.css` 后必跑 |
| `make check` | `go vet ./...` → `go test -race ./...` → `make js-check` → `make version-check` → `make build` | 提交 PR 前的标准全量门禁 |
| `make cross-check` | Pure Go (`CGO_ENABLED=0`) **6 平台**（`darwin/linux/windows` × `arm64/amd64`）编译 + Linux/Windows `go vet` | 改动 `internal/dock`、`instances`、`service`、`setup`、`updater` 或跨平台标签后必跑 |
| `go test -race ./internal/<pkg>` | 单包竞态检测（推荐在开发中高频运行） | 日常快速迭代单个 Go 包 |
| `make build-app` | 构建并签名 macOS 桌面伴侣 `bin/AgyMate.app`（`CGO_ENABLED=1`） | 改动 `cmd/agymate-desktop/` 或 `internal/gui/` 后必跑 |

### Tone UI v1.3 界面审计与实机门禁

改动 `frontend/` 样式、排版、动效或组件结构后，除 `make js-check` 外，建议使用 Tone UI 工具链执行静态与实机校验：

- **静态规则审计**：`tone.mjs audit`（校验 Token 使用、字重收敛、单屏唯一主 CTA、无 `TONE-MOT-004` 减动效违规，目标 `0 MUST / 0 SHOULD`）；
- **多视口实机核验**：`tone.mjs verify`（覆盖桌面宽屏、404px 侧栏与 **390px 移动端**的亮/暗主题，目标 `100/100`、`0 Error / 0 Warning`、`0px` 横向溢出，并配合 `verify --motion` 确认 `prefers-reduced-motion: reduce` 生效）。

---

## 5. 版本同步规则与单机 macOS 解耦发版流水线

### 5.1 版本号四点原子对齐

AgyMate 以 `internal/version/version.go` 中的 `Version` 常量为唯一真相源（Single Source of Truth）。每次发布新版本时，以下 **4 处必须严格一致**：

1. `internal/version/version.go` → `Version = "x.y.z"`
2. `antigravity-plugin/plugin.json` → `"version": "x.y.z"`
3. `mcpapp-ui/package.json` → `"version": "x.y.z"`
4. `internal/mcpapp/dist/app.html` → 由 `make build-mcp-app` 自动将 `__AGYMATE_VERSION__` 替换为 `"x.y.z"`

每次升版后必须执行：

```bash
make build-mcp-app
make version-check
```

`make version-check` 会在 CI `verify-linux` 与发版阶段强制拦截任意一处版本漂移。

### 5.2 单机 macOS 解耦发版流水线（`.github/workflows/release.yml`）

为避免 GitHub 托管 macOS runner 排队阻塞全平台 CLI 发版，发版流水线采用**双轨解耦 + 单机合并构建**设计：

```mermaid
flowchart LR
    Tag["推送 Git Tag (vX.Y.Z)"] --> VL["verify-linux (ubuntu-latest)<br/>gofmt · version-check · js-check<br/>cross-check (6平台) · test -race"]
    VL --> Rel["release (ubuntu-latest)<br/>GoReleaser 快速发布 6 平台 Pure Go CLI<br/>+ checksums.txt + Homebrew Tap"]
    VL & Rel --> Mac["release-macos-app (单台 macos-latest)<br/>校验 Tag 版本对齐 → 顺序编译 arm64 & amd64<br/>AgyMate.app → 一次性上传 .zip + .sha256"]
    Dispatch["workflow_dispatch 手动触发"] -.指定 tag 补传.-> Mac
```

- **快轨（Linux Runner）**：`verify-linux` 通过后，`release` 任务立即通过 GoReleaser 发布全部 6 平台 CLI 压缩包与 `checksums.txt`，数分钟内即可用 `get.sh` / Homebrew 安装。
- **单机 macOS 桌面轨**：`release-macos-app` 收敛到**单台 `macos-latest` runner**，在一次任务内顺序编译 `darwin/arm64` 与 `darwin/amd64` 两份 `AgyMate.app`（支持通过仓库 Secrets 启用 Developer ID 正式签名与 Apple 公证，未配置时自动降级为 ad-hoc 签名），完成后一次性追加上传至对应 GitHub Release。
- **失败补传**：若 macOS 桌面包上传偶发失败，无需重打 Tag，直接在 GitHub Actions 触发 `workflow_dispatch` 即可单独补传对应 Tag 的 `AgyMate.app` 资产。
