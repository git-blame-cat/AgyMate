# AgyMate 文档中心

欢迎来到 **AgyMate** 中文参考资料导航。这里收录了从一条命令 `agymate init` 上手、Gemini.app 与 Windows 原生 UIA 并发算力池接入，到深度架构白皮书、开发者指南与排障速查的完整文档。

> 返回项目首页：[README.md](../README.md) · [English README](../README_EN.md)

---

## 文档地图

### 1. 快速开始与平台指南

| 文档 | 内容摘要 | 适合读者 |
| :--- | :--- | :--- |
| [项目首页（README.md）](../README.md) | 产品定位、4 核心主视图 + 2 运维工具 + 设置、Tone UI v1.3 预览、`agymate init` 快速上手与 CLI 速查 | 所有用户 |
| [Gemini.app 桥接与 15 路并发指南](gemini-app-bridge.md) | 零 Python 桥接、内置纯 Go `shell-mcp` 零弹窗配置、AXObserver 守护与 `gswarm` 并发编排实战 | 需要卸载重活 / 多 Agent 并发的用户 |
| [Windows 与全平台原生支持指南](windows-guide.md) | Windows 10/11 原生 UIA 驱动（真实批检与会话级守护）、`LockFileEx` 跨进程锁、`.cmd` Shim、选择器热校准与全平台无头 `--backend` | Windows / Linux 用户与跨平台开发者 |
| [宿主 Agent 算力路由模板](agent-routing-template.md) | 可直接复制到 `AGENTS.md` / `CLAUDE.md` 的标准化算力路由规则与场景决策表 | Antigravity / Claude Code / Codex / Cursor 用户 |

### 2. 架构、开发与排障

| 文档 | 内容摘要 | 适合读者 |
| :--- | :--- | :--- |
| [深度架构白皮书（architecture.md）](architecture.md) | 整仓核心 20 个高内聚 Go 包分层、默认拒绝读鉴权与 SSE 上限、`mcpproto` 统一传输层、Ready-Queue Swarm 与安全设计原则 | 进阶用户 / 架构审查 / 贡献者 |
| [开发者与贡献指南（development.md）](development.md) | 环境搭建、新增子命令 / Hub API / 前端 7 模块（`window.__agymate` 契约）、测试与 Tone UI 门禁、版本同步与发版流水线 | 二次开发 / 开源贡献者 |
| [代码地图（CODEBASE_MAP.md）](../CODEBASE_MAP.md) | 首回合全仓索引：核心 20 个高内聚 Go 包目录树、单二进制嵌入关系、常用验证命令与工程红线 | 开发者与 AI Agent |
| [常见问题与排障速查（faq.md）](faq.md) | Hub `401` 鉴权、Windows UIA 校准、Swarm 并发上限与槽位回收、`agymate init` 排障、隐私与合规边界 | 排障 / 选型评估 |

### 3. 内置 Skill 与深度手册（随插件自动分发）

执行 `agymate init` 或 `agymate setup` 后，以下 3 套 Skill 会自动随插件安装到 Antigravity，也可直接作为命令参考查阅：

- **AgyMate 主技能**：[`antigravity-plugin/skills/agymate/SKILL.md`](../antigravity-plugin/skills/agymate/SKILL.md) — MCP App（`agymate_hub`）与全量 CLI 日常运维速查。
- **Gemini.app 桥接技能**：[`antigravity-plugin/skills/gemini-app/SKILL.md`](../antigravity-plugin/skills/gemini-app/SKILL.md)
  - 能力矩阵（4 Profile / `--chat` + 6 原生工具 / 媒体 / GC / Perf）：[`capabilities.md`](../antigravity-plugin/skills/gemini-app/references/capabilities.md)
  - 多 Agent 编排手册（`batch` / `gswarm` / `plan.json` 模板 / 原子合码回滚）：[`swarm-playbook.md`](../antigravity-plugin/skills/gemini-app/references/swarm-playbook.md)
  - 退出码与排障手册：[`troubleshooting.md`](../antigravity-plugin/skills/gemini-app/references/troubleshooting.md)
- **多 Agent Swarm 技能**：[`antigravity-plugin/skills/gswarm/SKILL.md`](../antigravity-plugin/skills/gswarm/SKILL.md) — Ready-Queue DAG 拆解、Worktree 隔离与验绿合码 5 步流。

### 4. 项目规范与元信息

- **安全模型与漏洞披露**：[`SECURITY.md`](../SECURITY.md)
- **版本更新日志**：[`CHANGELOG.md`](../CHANGELOG.md)
- **配置 Schema（`config.json`）**：[`config.schema.json`](../config.schema.json)
- **参与贡献规范**：[`CONTRIBUTING.md`](../CONTRIBUTING.md)
- **开源许可与第三方致谢**：[`LICENSE`](../LICENSE) · [`NOTICE`](../NOTICE)
