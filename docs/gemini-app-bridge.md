# Gemini.app 桥接与 15 路并发算力池指南（`agymate dock` / `gswarm`）

> 返回：[文档中心](README.md) · [项目首页](../README.md) · [系统架构](architecture.md) · [排障 FAQ](faq.md)

AgyMate 将 macOS 本机 `/Applications/Gemini.app`（Task / Chat 模式）完全封装为纯 Go、零 Python、后台静默、零弹窗的 **本地 AI 子代理引擎与 15 路并发编排平台**。无论宿主是 Antigravity、Claude Code、Codex 还是 Cursor，都可以把繁重的功能实现、单测补齐、重构、深度调研与全模态媒体生成卸载到 Gemini.app 的独立额度池，把主控配额和上下文消耗压到最低。

---

## 核心架构一览

```text
宿主 Agent（Antigravity / Claude Code / Codex / Cursor）
   │  只负责：定界、拆解、派活、验收、拍板
   ▼
agymate dock (grun) / agymate swarm (gswarm) / agymate dock mcp (19 工具)
   ├─ 内嵌 Swift AX Helper（零 Python，后台静默操控 Gemini.app，不抢焦点）
   ├─ 15 路全局并发硬护栏 + 两级优先级 FCFS 公平锁 + 自动 Worktree 隔离 + 验绿原子合码回滚
   ├─ 内置纯 Go `agymate dock shell-mcp`（host_exec / read_files / edit_file / rg_search / read_log）
   ├─ 事件驱动 AXObserver Guardian（按策略自动放行审批确认框）
   └─ 生命周期可观测性（task_perf.jsonl / lock_hold.jsonl / mcp_tool_metrics.jsonl + 侧栏受管 GC）
   ▼
/Applications/Gemini.app（实测硬上限 15 路并发，推荐 8–12 路，独立额度池）
```

### 为什么这套桥接既快又稳？
1. **单二进制零 Python**：Swift AX 辅助助手源码与纯 Go `shell-mcp` 全部内嵌在 `agymate` 二进制内，无需克隆或维护第二个 Python 仓库；`grun` / `geminidock` / `gswarm` shim 全量路由原生实现。
2. **零弹窗高速本地执行（`agymate dock shell-mcp`）**：Gemini.app 内置沙箱跑本机 `git` / `go test` / `npm` / 本地回环服务会反复弹确认框；通过内置 `gemini-shell-mcp` 提供批量 `read_files`、原子 `edit_file`、`rg_search` 和进程组安全的 `host_exec`，可将常见代码任务压缩到 4–8 回合且零弹窗。
3. **15 路并发硬护栏 + Worktree 隔离**：macOS Gemini.app 同时运行任务硬上限为 15（可通过 `AGYMATE_DOCK_MAX_RUNNING` 下调并钳位至 `[1, 15]`），引擎自动无锁排队等待槽位、为并发写代码节点自动创建独立 Git worktree、支持 `gswarm merge --verify-cmd` 验绿原子合码与失败自动 `git reset --hard` 回滚。
4. **生命周期可观测与防污染**：`agymate dock perf` 聚合诊断排队/派发/生成耗时、锁等待 P50/P95 与 MCP 工具延迟；`conv_ledger.jsonl` + `agymate dock gc --sidebar` 只回收受管会话，绝不误删私聊。

---

## 5 分钟完整接入

> **前置条件**：macOS 15+（Apple Silicon）、已安装并登录 `/Applications/Gemini.app`、已安装 Xcode Command Line Tools（`xcode-select --install`）。

### 第 1 步：安装 AgyMate 与快捷命令（`grun` / `gswarm`）

```bash
# 若尚未安装 AgyMate
curl -fsSL https://raw.githubusercontent.com/realchendahuang/AgyMate/main/scripts/get.sh | sh

# 安装原生命令别名（grun / geminidock / gswarm -> agymate，零 Python 回退）
agymate dock install-shim
```

### 第 2 步：安装内置 `shell-mcp` 并在 Gemini.app 绑定（零弹窗核心）

```bash
# 生成无参数可执行入口 ~/.local/share/agymate/dock/gemini-shell-mcp 并自动完成 stdio 握手测试
agymate dock install-shell-mcp
```

随后在 **Gemini.app** 完成一次性 UI 绑定：
1. 打开 **Gemini.app → 自定义 → 关联应用（连接器）→ 自定义 → 本地 MCP**
2. 名称填 `gemini-shell-mcp`，路径填终端输出的绝对路径（默认 `~/.local/share/agymate/dock/gemini-shell-mcp` 展开值）
3. 启用开关。绑定后 `agymate dock` 会自动探测并在任务书与提示词中注入 `@gemini-shell-mcp` 路由指令。

### 第 3 步：授权顶层代码目录与 macOS 辅助功能权限

1. 在 **Gemini.app → 设置 → 任务 → 关联的文件夹** 中添加你的顶层代码目录（例如 `~/code`），之后该目录下所有子仓库及 `.gemini-swarm/*/worktrees/*` 自动生效，无需重复授权。
2. 运行首次环境体检（首次调用会自动用 `swiftc` 编译内置 `gemini-ax-helper`）：
   ```bash
   agymate dock check
   ```
3. 若提示缺少辅助功能权限，打开 **系统设置 → 隐私与安全性 → 辅助功能**，勾选你的终端应用与 `~/.local/share/agymate/dock/bin/gemini-ax-helper`。

### 第 4 步：（可选）开启事件驱动自动审批守护

如果希望极少数系统确认弹窗也完全免人工干预：

```bash
agymate dock guardian install
agymate dock guardian status
# 按需切换策略模式（strict | balanced | auto | off 等）
agymate dock guardian policy show
```

### 第 5 步：给宿主 Agent 配上路由规则与 Skill / MCP

- **Antigravity 用户**：执行 `agymate setup` 后，插件已自动内置 `agymate`、`gemini-app`、`gswarm` 三套完整中文 Skill，开箱即用。
- **Claude Code / Codex / Cursor / 通用 Agent 用户**：
  - 将 [agent-routing-template.md](agent-routing-template.md) 里的规则片段复制到你的全局或项目 `AGENTS.md` / `CLAUDE.md`；
  - 如需通过标准 MCP 协议调用 19 个原生 Dock 调度工具，运行 `agymate dock print-mcp-config` 即可获取现成 JSON 配置。

---

## 日常实战速查

> **重要提醒**：`--tier` 仅用于记录，**切换模型务必显式传 `--model`**（如 `--model Neon` / `--model Helium` / `--model Carbon`），派发后可用 `agymate dock read-model` 核验。

```bash
# 1. 单任务后台派发（写功能 / 修 Bug / 补单测）
grun run --dir ~/code/my-app --brief /tmp/brief.md --model Neon --new-conv
grun read-model                                        # 核验实际生效模型

# 2. 扁平并发批处理（无前后依赖）
grun batch --spec /tmp/tasks.json --max-concurrent 10 --json
grun watch --batch <batch_id> --json
grun peek <task_id> --tail 15 --json
grun steer --conv-id <conv_id> --dir ~/code/my-app --text "优先补齐边界单测"

# 3. 多模块并行 DAG 编排（自动 Worktree 隔离 + 验绿原子合码回滚）
gswarm init --out /tmp/plan.json --template code --project-root ~/code/my-app --goal "并行开发 A/B 模块"
gswarm validate /tmp/plan.json --json
gswarm run /tmp/plan.json --max-concurrent 12 --json
gswarm status latest
gswarm merge latest --dry-run --json
gswarm merge latest --strategy squash --verify-cmd "go test ./..." --cleanup --json

# 4. 轻量 Chat / Deep Research / 全模态媒体
grun --chat --brief /tmp/topic.md --out /tmp/report.md --model Neon --tool deep_research
grun research --topic "Go 并发锁设计" --out-dir ./reports --concurrency 4 --json
grun media --kind image --prompt "Clean architectural diagram on white paper" --out-dir ./assets --json

# 5. 侧栏资产发现、受管会话 GC 与性能诊断
grun list-models --json
grun notebooks --json
agymate dock gc --max-age-hours 6 --keep 15 --sidebar --dry-run
agymate dock perf --hours 24
```

---

## 延伸阅读

- **宿主路由规则模板**：[agent-routing-template.md](agent-routing-template.md)
- **底层 15 路并发、公平锁与安全边界原理**：[architecture.md](architecture.md)
- **退出码与 `needs_attention` 排障**：[faq.md](faq.md) · [`troubleshooting.md`](../antigravity-plugin/skills/gemini-app/references/troubleshooting.md)
- **内置 Skill 完整参考**：
  - [`antigravity-plugin/skills/gemini-app/SKILL.md`](../antigravity-plugin/skills/gemini-app/SKILL.md)
  - [`antigravity-plugin/skills/gemini-app/references/capabilities.md`](../antigravity-plugin/skills/gemini-app/references/capabilities.md)
  - [`antigravity-plugin/skills/gemini-app/references/swarm-playbook.md`](../antigravity-plugin/skills/gemini-app/references/swarm-playbook.md)
  - [`antigravity-plugin/skills/gswarm/SKILL.md`](../antigravity-plugin/skills/gswarm/SKILL.md)
