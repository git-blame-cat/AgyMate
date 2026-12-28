# 常见问题与排障速查（FAQ）

> 返回：[文档中心](README.md) · [项目首页](../README.md) · [系统架构](architecture.md) · [开发者指南](development.md)

---

## 一、定位、隐私与合规（ToS）边界

### Q1：AgyMate 是官方工具吗？使用它会触发封号风险吗？
AgyMate 是独立的非官方开源社区伴侣工具。我们**刻意恪守以下合规红线**，以最大化降低合规风险：
- **绝不修改官方客户端**：不篡改 `/Applications/Antigravity.app` 或 `/Applications/Gemini.app` 二进制及代码签名。
- **严格只读遥测**：对 Antigravity 本地 SQLite 数据库始终以 `mode=ro&_pragma=query_only(1)` 只读打开，不写入任何客户端内部状态库。
- **绝不做违规反代或池化**：不构建 OAuth 反向代理网关、不池化/共享他人订阅令牌、不伪造设备指纹、不发送定时假唤醒请求刷配额窗口。
- **多开与切号合规方式**：多开仅使用官方客户端原生支持的 `--user-data-dir` 隔离目录；切号推荐（`agymate quota --best` / `agymate handoff`）仅做本地只读测算与交接简报生成，最终由用户本人在本地窗口操作。

### Q2：AgyMate 会上传我的代码、聊天记录、账单或凭据吗？
**不会，零远端遥测。**
- Hub 仅监听本地回环 `127.0.0.1:3778`（配置非回环地址会被直接拒绝），且全 `/api/*` 默认启用读鉴权。
- 只有当你**主动配置并启用** Telegram/Webhook 推送、Google Colab OAuth2、GCP 预算查询或 `GEMINI_API_KEY` 验活时，AgyMate 才会向你指定的对应官方接口发起必要请求。
- macOS 健康体检仅读取 Keychain 元数据，绝不传递 `-w` 提取明文密钥。

### Q3：AgyMate 与其他常见方案有什么区别？

| 维度 | AgyMate | 仅靠客户端自带状态 | 第三方 OAuth 反代/中转站 | 旧版独立 Python 桥接脚本 |
| :--- | :--- | :--- | :--- | :--- |
| **部署形态** | 单一 Pure Go 二进制（6 平台；可选 macOS `.app`） | 随客户端自带 | 需自建或托管网关 | 需配置 Python 虚拟环境与依赖 |
| **账单与上下文法医** | 只读 SQLite 按项目归并、缓存断崖根因、双语 SVG/PNG 复盘卡 | 无详细按项目/缓存诊断 | 仅统计经代理流量，缺客户端上下文明细 | 无 |
| **多开与串号治理** | 原生隔离沙盒、Keychain 防串号、更新后一键收敛 | 需手动维护启动参数 | 共享令牌池（存在较高 ToS 风险） | 无 |
| **多 Agent 并发桥接** | 原生 15 路池 + Ready-Queue Swarm + 纯 Go `shell-mcp` + Windows UIA / 无头后端 | 需人工逐窗口点按 | 不适用 | 依赖 Python、无统一观测与 Hub 融合 |
| **隐私与安全边界** | 100% 本地回环、默认拒绝读鉴权、严格只读、`0600` 凭据 | 本地客户端 | 流量与令牌经过第三方或中间代理 | 依赖本地脚本实现 |

---

## 二、安装、一键初始化与跨平台

### Q4：`agymate init` 做什么？卡在某一步如何排障？
`agymate init` 是一条命令全链路开箱向导，会自动检测当前操作系统（macOS / Linux / Windows）与可用执行后端（`gemini-app`、`windows-uia`、`gemini-cli`、`claude`、`codex`、`api`），依次引导完成 `setup`、`install-shim`、`install-shell-mcp` 与权限校验。
- **只读预演**：不确定会改动哪些路径时，先运行 `agymate init --dry-run` 或 `agymate init --json` 查看完整计划；
- **定位失败项**：若某一步（如 Xcode CLT、辅助功能权限或本地 MCP 绑定）未通过，运行 `agymate doctor` 与 `agymate dock check`，终端会直接给出对应的单行修复命令；
- **极简模式**：只想运行本地配额/账单控制台而不改动 Antigravity 插件或 Hooks，可改用 `agymate setup --minimal`。

### Q5：下载 `AgyMate.app`（macOS）提示「无法验证开发者」或「已损坏」怎么办？
如果该 Release 未启用 Apple Developer ID 公证，`.app` 会采用 ad-hoc 签名，首次从浏览器下载会带上 macOS 隔离属性（quarantine）。任选以下一种方式即可正常打开：
1. 在「访达」中对 `/Applications/AgyMate.app` **右键 → 打开 → 确认打开**；
2. 或在终端清除隔离属性后启动：
   ```bash
   xattr -dr com.apple.quarantine /Applications/AgyMate.app
   ```
CLI 安装（一行脚本 / Homebrew / 源码编译）不受此影响。

### Q6：Linux 和 Windows 分别支持哪些功能？
- **macOS（`arm64`/`amd64`，Tier 1）**：全功能支持（核心 Hub/CLI/账单/会话库/多开/Colab/Perks/MCP App + 可选 `AgyMate.app` 桌面伴侣 + 原生 Swift AX 15 路并发桥接 + 无头 CLI/API 后端）。
- **Windows（`amd64`/`arm64`，Tier 1）**：Pure Go 零 CGO 单二进制，支持核心 Hub/CLI/账单/会话库/Colab/Perks，内置**原生 Windows UIA 驱动**（免 TCC 授权）、`LockFileEx` 跨进程公平锁、`.cmd` Shim 与无头 CLI/API 后端；后台服务目前建议前台运行 `agymate serve`。详阅 [Windows 与全平台原生支持指南](windows-guide.md)。
- **Linux（`amd64`/`arm64`，Tier 1）**：支持全部核心能力、`systemd --user` 后台服务、隔离多开与全平台无头 CLI/API `gswarm` 编排；不包含 macOS 专属 `AgyMate.app` 与桌面 AX/UIA 驱动。

### Q7：如何预览安装变更或彻底无残留卸载？
```bash
agymate setup --dry-run      # 只读预览将要写入的文件与服务，绝不改盘
agymate setup --minimal      # 仅装配置与后台 Hub，不写入 Antigravity Hooks/插件
agymate uninstall            # 卸载服务/Hooks/插件/桌面应用与启动器（保留配置便于重装）
agymate uninstall --keep-app # 卸载服务与插件，但保留桌面应用
agymate uninstall --purge    # 连同 ~/.config/agymate 与 ~/.local/share/agymate 一起彻底清除
```

---

## 三、Hub 鉴权、配额、账单与隔离多开

### Q8：直接 `curl` 或外部脚本调用本地 Hub `/api/*` 返回 `401 Unauthorized` 怎么办？
从 `v0.15.2` 起，Hub 对全部 `/api/*` 路由启用**默认拒绝读鉴权**（仅豁免 `/api/health`、`/api/events`、`/api/colab/oauth/callback`），防止本机浏览器中的未知网页跨域探测或读取本地账号与会话数据。
通过脚本或 `curl` 访问本地 API 时，读取 `0600` 权限的 `~/.config/agymate/hub.token` 并放入请求头 `X-AgyMate-Token`（或 `Authorization: Bearer <token>`）：

```bash
TOKEN="$(cat ~/.config/agymate/hub.token)"
HUB_ADDR="127.0.0.1:3778"
curl -sS -H "X-AgyMate-Token: $TOKEN" "http://${HUB_ADDR}/api/overview"
# 或使用 Bearer 方式：
curl -sS -H "Authorization: Bearer $TOKEN" "http://${HUB_ADDR}/api/dock"
```

> 切勿将 `hub.token` 提交到版本库或贴到公开 Issue；如果你在 Go 代码中调用 Hub，建议直接复用 `internal/hubclient/`，可自动注入令牌并在 Hub 重启轮换后自动重载重试。

### Q9：为什么 Antigravity 2.33+ 窗口右上角看不到悬浮窗（HUD）？
Antigravity 2.33+ 默认不再自动开放本地调试端口（`DevToolsActivePort`）。AgyMate 不修改官方 `.app` 包，因此需要通过内置的 CDP 增强命令启动：
```bash
agymate launch                # 以本地临时 CDP 端口启动官方客户端（不改安装包签名）
agymate launch --restart      # 若主窗口已打开，优雅重启并开启 HUD
agymate launch --install-app  # macOS 生成 ~/Applications/Antigravity (AgyMate).app 快捷启动器
```
也可以随时运行 `agymate doctor` 查看哪一个运行中实例缺少 CDP 端口。

### Q10：等效 API 账单是怎么算的？新模型怎么补充或改单价？
AgyMate 从本地只读 SQLite WAL 与 Gemini CLI 日志中提取每轮输入、缓存读取与输出 Token，乘以内置模型公开费率得出等效 API 费用（支持 `std` / `promo` / `nc_std` / `nc_promo` 四种口径与 USD/CNY 换算）。
如果新发布模型尚未内置，或想按自定义单价核算，直接编辑 `~/.config/agymate/pricing.json`（热加载，无需重启 Hub）：
```json
{
  "enums": { "1700": "New Model Pro" },
  "models": [
    { "match": "new model pro", "stdIn": 3.0, "stdCache": 0.15, "stdOut": 15.0 }
  ]
}
```

### Q11：多开实例出现「账号串号」或「共享钥匙串」警告怎么处理？
Antigravity 2.36+ 会主动探测系统 Keychain；如果旧版隔离沙盒曾经软链了宿主机 `~/Library/Keychains`，就会导致子沙盒悄悄读到主账号凭证。
运行一键自愈即可安全移除该软链（不会删除或轮换任何账号 Token）：
```bash
agymate doctor --fix
# 或针对单个/全部隔离实例执行
agymate profile heal --all
```
自愈完成后重启对应沙盒并在其中登录目标账号即可。

### Q12：Antigravity 官方客户端自动更新后，隔离多开窗口全关闭或状态异常怎么办？
官方 Squirrel 更新器替换 `/Applications/Antigravity.app` 时会重启共享该包的所有实例。AgyMate Hub 会自动检测版本变化并在后台自愈已停止的沙盒；你也可以手动一键收敛并恢复更新前打开的窗口：
```bash
agymate update-agy            # 诊断官方客户端更新权限与待安装更新包（加 --apply 应用）
agymate profile sync          # 清理滞后沙盒旧缓存、同步开发环境软链与版本戳
agymate profile sync --restart # 同时优雅重启仍运行旧版二进制的窗口
```
在 Web 控制台顶部横幅中也可直接点击「一键同步」或「恢复更新前窗口」。

---

## 四、Gemini.app 桥接、Windows UIA 与 Ready-Queue Swarm

### Q13：首次运行 `agymate dock`（macOS）为什么需要 Xcode CLT 和辅助功能权限？
macOS 下 `agymate dock` 内嵌了 8 模块 Swift 辅助功能助手源码（`internal/dock/axhelper/*.swift`），首次调用时会用本机 `swiftc` 自动编译为 `~/.local/share/agymate/dock/bin/gemini-ax-helper`，并通过 macOS Accessibility API 实现后台静默操控 Gemini.app（不抢前台焦点）。
1. 安装 Xcode Command Line Tools：`xcode-select --install`
2. 运行环境自检：`agymate dock check`
3. 打开 **系统设置 → 隐私与安全性 → 辅助功能**，勾选你的终端应用与 `gemini-ax-helper`。
> **提示**：升级 AgyMate 重编 `gemini-ax-helper` 后，若系统报退出码 `10`（权限失效），请在辅助功能列表中先选中该条目点 `-` 移除，再点 `+` 重新添加。

### Q14：Windows 原生 UIA 驱动如何调试与校准选择器？
Windows 10/11 使用内置纯 Go UIA 驱动（`--backend windows-uia`，免 TCC 授权），当宿主机桌面版客户端升级导致控件名称或 AutomationId 变动时，可按以下 3 步免编译热校准：
1. **检查 UIA 探测状态**：运行 `agymate dock check`，确认已找到目标客户端主窗口；
2. **导出实时控件树**：运行 `agymate dock dump --json` 查看输入框、发送按钮、模型切换与审批按钮的最新 UIA 节点属性（`Name`、`AutomationId`、`ControlType`）；
3. **热覆盖选择器配置**：将调整后的匹配规则写入 `~/.config/agymate/win_uia_selectors.json`（Windows 下对应 `%USERPROFILE%\.config\agymate\win_uia_selectors.json`），保存即生效，无需重编二进制。完整字段示例见 [Windows 与全平台原生支持指南](windows-guide.md)。

### Q15：任务反复卡在 `needs_attention`（退出码 `17`）怎么办？
这是因为 Gemini.app 默认内置沙箱在跑 `git`、`go test`、`npm` 或访问本地回环端口时会弹出人工确认框。根治分两步：
1. **核心方案（强烈推荐）**：运行 `agymate dock install-shell-mcp`，按终端提示把 `~/.local/share/agymate/dock/gemini-shell-mcp`（Windows 为 `.cmd`）绑定到 **Gemini.app → 自定义 → 关联应用（连接器）→ 自定义 → 本地 MCP**（名称填 `gemini-shell-mcp`）。绑定后引擎会自动路由 `@gemini-shell-mcp` 走零弹窗高速通道。
2. **兜底方案（可选）**：运行 `agymate dock guardian install` 开启事件驱动自动审批守护。

### Q16：Swarm 并发上限为什么是 15？槽位池 15 分钟自动回收如何运作？
- **15 路硬护栏与 Ready-Queue**：实测 macOS `/Applications/Gemini.app` 同时运行的后台任务存在 **15 个硬上限**，AgyMate 在 `pool` / `batch` / `swarm` / `research` 全链路内置了 `[1, 15]` 全局闸门（可用 `AGYMATE_DOCK_MAX_RUNNING` 设更保守上限；日常推荐 `--max-concurrent 8` 到 `12` 给前台预留余量）。`gswarm` 采用 **Ready-Queue 动态就绪队列**，任意前置节点完成后立即拉起后继节点，不再等待整波完成。
- **15 分钟槽位自动回收**：任务结束后对话槽位默认保留 **15 分钟** 以便追问或复用（可通过 `GEMINI_APP_RUN_RESERVE_SEC` 调整），且单个挂载目录最多保留 `MaxReservedPerMount = 8` 个预留槽位；超期或超限的陈旧 `reserved` 槽位会在 `PruneIdlePoolEntries` 中自动释放，避免多轮并发后槽位堆积。
- **60 秒早期失联快检**：派发后超过 60 秒（`AGYMATE_DOCK_EARLY_LOST_SEC` 可配）无产出且连续失联会自动触发自愈重派。

### Q17：如何准确指定与核验 Gemini.app 模型档位，以及排查并发慢？
- **显式传 `--model`**：切模型请始终显式传 `--model`（例如 `--model Neon` / `--model Helium` / `--model Carbon`），或在 `plan.json` 节点中写明 `"model": "Neon"`，派发后可用 `agymate dock read-model` 核验。
- **性能与锁争用诊断**：运行以下命令查看 24 小时排队/派发/生成耗时、公平锁等待 P50/P95 及 `shell-mcp` 耗时分布：
  ```bash
  agymate dock perf --hours 24
  agymate dock status --fleet
  ```
更多退出码细节见 [`antigravity-plugin/skills/gemini-app/references/troubleshooting.md`](../antigravity-plugin/skills/gemini-app/references/troubleshooting.md)。

---

## 五、Google Colab 与 Ultra 权益

### Q18：使用 `agymate colab` 必须自己去 Google Cloud 申请 OAuth Client 吗？
默认内置了标准 PKCE OAuth2 流程，直接运行 `agymate colab login` 即可绑定多账号查询 CCU 与活跃 VM；若你希望使用自己的 OAuth 应用，也可通过环境变量 `AGYMATE_COLAB_CLIENT_ID` 与 `AGYMATE_COLAB_CLIENT_SECRET` 覆盖。如需使用选卡开 VM、GGUF 一键部署与无头 Notebook，先跑 `agymate colab check` 确认已安装 `google-colab-cli (>=0.8.1)` 与 SSH `ed25519` 密钥。

### Q19：如何防止 Colab GPU 忘了关机把 CCU 烧光？
通过 `agymate colab up` 或 `agymate colab deploy` 启动的会话默认注入 **VM 端独立看门狗**（如 `--max-hours 4`），到点即使本机休眠或断网，云端 VM 也会自动解绑停止计费；中途需要加时执行 `agymate colab extend <session>`，紧急一键清场执行 `agymate colab nuke`。

### Q20：`agymate perks budget-guard` 会帮我开通计费或自动扣费吗？
不会。默认不加 `--apply` 时只做只读审计与命令预览；即使加上 `--apply`，也只是调用本机已登录的 `gcloud` 为你创建 **95% 预算预警通知**（防反薅护栏），不会开通任何额外付费资源。

---

## 六、提交 Bug 报告前的标准诊断

如果遇到无法自行定位的问题，请先运行以下**自动脱敏**命令收集诊断信息（自动掩码本机目录路径与邮箱前缀，切勿直接粘贴未脱敏的 `config.json` 或 `hub.token`）：

```bash
agymate version
agymate doctor --redact --json
# 若涉及 Gemini.app / Windows UIA 并发桥接，可附带：
agymate dock check
agymate dock perf --hours 24 --json
```
