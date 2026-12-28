# Gemini.app 桥接与百倍并发算力池指南（Gemini.app Bridge & `gswarm`）

AgyMate 将 macOS 本机 `/Applications/Gemini.app`（Task / Chat 模式）完全封装为纯 Go、零 Python、后台静默、零弹窗的 **本地 AI 子代理引擎与 15 路并发编排平台**，让 Antigravity、Claude Code、Codex、Cursor 等任意宿主 Agent 都可以把繁重的代码实现、测试、重构、调研与媒体任务卸载到 Gemini.app 的独立额度池，把主控配额和上下文消耗压到最低。

---

## 核心架构

```text
宿主 Agent（Antigravity / Claude Code / Codex / Cursor）
   │  只负责：定界、拆解、派活、验收、拍板
   ▼
agymate dock (grun) / agymate swarm (gswarm) / agymate dock mcp
   ├─ 内嵌 Swift AX Helper（零 Python，后台静默操控 Gemini.app，不抢焦点）
   ├─ 15 路全局并发护栏 + 两级公平锁 + 自动 worktree 隔离 + 原子合码回滚
   ├─ 内置纯 Go `agymate dock shell-mcp`（host_exec / read_files / edit_file / rg_search / read_log）
   └─ 事件驱动 AXObserver Guardian（实时自动放行审批确认框）
   ▼
/Applications/Gemini.app（最高 15 路后台并发，独立额度池）
```

### 为什么这套桥接既快又稳？
1. **单二进制零 Python**：Swift AX 辅助助手与纯 Go `shell-mcp` 全部内嵌在 `agymate` 二进制内，无需克隆或维护第二个 Python 仓库。
2. **零弹窗高速本地执行（`agymate dock shell-mcp`）**：Gemini.app 内置沙箱跑本机 `git` / `go test` / `npm` / 联网会反复弹确认框；通过内置 `gemini-shell-mcp` 提供批量 `read_files`、原子 `edit_file`、`rg_search` 和进程组安全的 `host_exec`，可将常见任务压缩到 4–8 回合且零弹窗。
3. **15 路并发硬护栏 + Worktree 隔离**：macOS Gemini.app 同时运行任务硬上限为 15，引擎自动按 15 路池化排队、为并发写代码节点自动创建独立 Git worktree、支持 `gswarm merge --verify-cmd` 验绿原子合码与失败自动回滚。
4. **生命周期可观测与防污染**：`task_perf.jsonl` + `agymate dock perf` 诊断排队/派发/锁等待/MCP 工具耗时；`conv_ledger.jsonl` + `agymate dock gc` 只回收托管会话，绝不误删私聊。

---

## 5 分钟完整接入

> 前置条件：macOS 15+（Apple Silicon）、已安装并登录 `/Applications/Gemini.app`、已安装 Xcode Command Line Tools（`xcode-select --install`）。

### 第 1 步：安装 AgyMate 与快捷命令（`grun` / `gswarm`）

```bash
# 若尚未安装 AgyMate
curl -fsSL https://raw.githubusercontent.com/realchendahuang/AgyMate/main/scripts/get.sh | sh

# 安装原生命令别名（grun / geminidock / gswarm -> agymate，零 Python）
agymate dock install-shim
```

### 第 2 步：安装内置 `shell-mcp` 并在 Gemini.app 绑定（零弹窗核心）

```bash
# 生成无参数可执行入口 ~/.local/share/agymate/dock/gemini-shell-mcp 并自动完成 stdio 握手测试
agymate dock install-shell-mcp
```

随后在 **Gemini.app** 完成一次性 UI 绑定：
1. 打开 **Gemini.app → 自定义 → 关联应用（连接器）→ 自定义 → 本地 MCP**
2. 名称填 `gemini-shell-mcp`，路径填：`~/.local/share/agymate/dock/gemini-shell-mcp`（请展开为你的实际绝对路径，命令输出中已直接打印）
3. 启用开关。

### 第 3 步：在 Gemini.app 授权顶层代码目录与 macOS 辅助功能权限

1. 在 **Gemini.app → 设置 → 任务 → 关联的文件夹** 中添加你的顶层代码目录（例如 `~/code`），之后该目录下所有子仓库及 worktree 自动生效，无需重复授权。
2. 运行首次环境体检（会自动编译内置 `gemini-ax-helper`）：
   ```bash
   agymate dock check
   ```
3. 若提示缺少辅助功能权限，打开 **系统设置 → 隐私与安全性 → 辅助功能**，勾选你的终端应用与 `~/.local/share/agymate/dock/bin/gemini-ax-helper`。

### 第 4 步：（可选）开启事件驱动自动审批守护

如果希望极少数系统确认弹窗也完全免人工干预：

```bash
agymate dock guardian install
agymate dock guardian status
```

### 第 5 步：给你的宿主 Agent 配上路由规则与 Skill

- **Antigravity 用户**：执行 `agymate setup` 后，插件已自动内置 `agymate`、`gemini-app`、`gswarm` 三套完整 Skill，开箱即用。
- **Claude Code / Codex / Cursor / 通用 Agent 用户**：
  - 将 [agent-routing-template.md](agent-routing-template.md) 里的规则片段复制到你的全局或项目 `AGENTS.md` / `CLAUDE.md`；
  - 如需通过 MCP 工具而非 CLI 调用，可运行 `agymate dock print-mcp-config` 获取标准 MCP 配置 JSON。

---

## 日常实战速查

```bash
# 1. 单任务后台派发（写功能 / 修 Bug / 补单测）
grun run --dir ~/code/my-app --brief /tmp/brief.md --model Neon --new-conv

# 2. 多模块并行 DAG 编排（自动 worktree 隔离 + 验绿原子合码）
gswarm init --out /tmp/plan.json --template code --project-root ~/code/my-app --goal "并行开发 A/B 模块"
gswarm validate /tmp/plan.json --json
gswarm run /tmp/plan.json --max-concurrent 12 --json
gswarm merge latest --strategy squash --verify-cmd "go test ./..." --cleanup --json

# 3. 轻量 Chat / Deep Research / 全模态媒体
grun --chat --brief /tmp/topic.md --out /tmp/report.md --model Neon --tool deep_research
grun media --kind image --prompt "Clean architectural diagram on white paper" --out-dir ./assets --json

# 4. 侧栏清理与性能体检
grun gc --max-age-hours 6 --keep 15 --dry-run
grun perf --hours 24
```

更多细节见内置参考手册：
- [antigravity-plugin/skills/gemini-app/SKILL.md](../antigravity-plugin/skills/gemini-app/SKILL.md)
- [antigravity-plugin/skills/gswarm/SKILL.md](../antigravity-plugin/skills/gswarm/SKILL.md)
- [agent-routing-template.md](agent-routing-template.md)
