# AgyMate 文档中心

欢迎来到 **AgyMate** 中文参考资料导航。这里收录了从 3 分钟快速上手、Gemini.app 15 路并发算力池接入，到系统底层架构、安全边界与排障速查的完整文档。

> 返回项目首页：[README.md](../README.md) · [English README](../README_EN.md)

---

## 文档地图

### 1. 快速开始与核心指南

| 文档 | 内容摘要 | 适合读者 |
| :--- | :--- | :--- |
| [项目首页（README.md）](../README.md) | 产品定位、界面预览、8 大核心能力、3 分钟安装、配置分层与 CLI 速查 | 所有用户 |
| [Gemini.app 桥接与 15 路并发指南](gemini-app-bridge.md) | 零 Python 桥接、内置纯 Go `shell-mcp` 零弹窗配置、AXObserver 守护与 `gswarm` 并发编排实战 | 需要卸载重活 / 多 Agent 并发的用户 |
| [Windows 与全平台原生支持指南](windows-guide.md) | Windows 10/11 原生 UIA 驱动、`LockFileEx` 跨进程锁、`.cmd` Shim、虚拟机 UIA 树热校准与全平台无头 `--backend` | Windows / Linux 用户与跨平台开发者 |
| [宿主 Agent 算力路由模板](agent-routing-template.md) | 可直接复制到 `AGENTS.md` / `CLAUDE.md` 的标准化算力路由规则与场景决策表 | Antigravity / Claude Code / Codex / Cursor 用户 |

### 2. 原理、架构与排障

| 文档 | 内容摘要 | 适合读者 |
| :--- | :--- | :--- |
| [系统架构与原理（architecture.md）](architecture.md) | 单二进制模块拓扑、实时配额/账单/沙盒数据流、15 路并发护栏与两级公平锁、纵深安全边界 | 进阶用户 / 架构审查 / 贡献者 |
| [常见问题与排障速查（faq.md）](faq.md) | 合规与 ToS 边界、macOS 桌面包签名、HUD 与多开排障、Gemini.app 退出码与 `needs_attention` 根治、工具对比 | 排障 / 选型评估 |

### 3. 内置 Skill 与深度手册（随插件自动分发）

执行 `agymate setup` 后，以下 3 套 Skill 会自动随插件安装到 Antigravity，也可直接作为命令参考查阅：

- **AgyMate 主技能**：[`antigravity-plugin/skills/agymate/SKILL.md`](../antigravity-plugin/skills/agymate/SKILL.md) — MCP App（`agymate_hub`）与全量 CLI 日常运维速查。
- **Gemini.app 桥接技能**：[`antigravity-plugin/skills/gemini-app/SKILL.md`](../antigravity-plugin/skills/gemini-app/SKILL.md)
  - 能力矩阵（6 Profile / `--chat` + 6 原生工具 / 媒体 / GC / Nightshift / Perf）：[`capabilities.md`](../antigravity-plugin/skills/gemini-app/references/capabilities.md)
  - 多 Agent 编排手册（`batch` / `gswarm` / `plan.json` 模板 / 原子合码回滚）：[`swarm-playbook.md`](../antigravity-plugin/skills/gemini-app/references/swarm-playbook.md)
  - 退出码与排障手册：[`troubleshooting.md`](../antigravity-plugin/skills/gemini-app/references/troubleshooting.md)
- **多 Agent Swarm 技能**：[`antigravity-plugin/skills/gswarm/SKILL.md`](../antigravity-plugin/skills/gswarm/SKILL.md) — DAG 拆解、Worktree 隔离与验绿合码 5 步流。

### 4. 项目规范与元信息

- **安全模型与漏洞披露**：[`SECURITY.md`](../SECURITY.md)
- **版本更新日志**：[`CHANGELOG.md`](../CHANGELOG.md)
- **配置 Schema（`config.json`）**：[`config.schema.json`](../config.schema.json)
- **参与贡献指南**：[`CONTRIBUTING.md`](../CONTRIBUTING.md)
- **开源许可与第三方致谢**：[`LICENSE`](../LICENSE) · [`NOTICE`](../NOTICE)
