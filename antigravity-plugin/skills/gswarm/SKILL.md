---
name: gswarm
description: 用本机 Gemini.app 独立额度池跑多 Agent DAG Swarm（推荐 8–12 路并发，硬上限 15 路；自动 worktree 隔离 + 可选对抗审查 + 2 轮熔断 + 验绿原子合码），把 Antigravity / Codex / Claude Code 主控配额消耗压到最低。
---

# `/gswarm` — Gemini.app 高并发多 Agent 编排（DAG + Worktree）

> 核心目标：**主控只做大脑（拆解、派活、验收、拍板），将多模块实现、并发重构、只读排查与调研并发下放至本机 Gemini.app 独立额度池（推荐 8–12 路并发，硬上限 15 路）**。
> 命令：`gswarm`（=`agymate swarm`）、`grun`（=`agymate dock`）。全程后台静默执行不抢焦点，底层空闲槽位不足时自动建槽兜底，并自动注入本机 `~/.gemini/GEMINI.md` 全局工程规范。

## 极速派活前事实（免重复预检）

- `/Users/zhangzhengwei/code` 已挂载、`gemini-shell-mcp` 已绑定，该目录下仓库**无需**先跑 `resolve-mount` / `check` / `list-models`；非此目录再检查。
- Task 模式节点统一写 `"model": "Neon"`（常规开发）或 `"model": "Helium"`（高速批处理）；`chat_mode: true` 节点可用 `"Neon High"`。
- 后台运行 `gswarm run` 时 `run_command` 使用 `WaitMsBeforeAsync: 500` + `NotificationTimeoutSeconds: 900`（15 分钟防卡死兜底），全程静默等待，不做中途无效轮询；默认不开 `quality_gate`。

## 标准 5 步执行流

1. **快速定界（主控避免通读大仓）**
   - 仅看目录骨架、`git status` 与核心接口，将任务拆为 2–12 个**互不重叠 `owned_paths`** 的独立节点，并明确可机验的验收命令。
2. **编写 `plan.json`（显式模型 + Profile + Worktree）**
   - 并行写代码节点一律设 `"worktree": true`，并显式写 `"model": "Neon"`（或 `"Helium"`）；
   - 纯文案/生图/调研节点可设 `"chat_mode": true`（跳过 git worktree），搭配 `profile` / `tool` / `notebook` / `gem`；
   - `"review"` 默认关闭，仅在需要独立交叉审查时启用；
   - 5 套内置模板：`gswarm init --out plan.json --template code|research|ui-audit|colab-ml|content-media`。
3. **静态校验 + 并发派发**
   ```bash
   gswarm validate plan.json --json && gswarm run plan.json --max-concurrent 12 --json
   ```
   - 扁平无依赖且无需自动合码的只读批量审查/调研，可直接用 `grun batch --spec tasks.json --max-concurrent 4 --watch --json`。
4. **运行中盯盘、纠偏与断点续跑**
   - 查状态 / 留言板：`gswarm status latest`、`gswarm board latest --tail 30`
   - 单任务透视：`grun peek <task_id> --tail 15 --json`
   - 仅续跑失败/未完成节点：`gswarm resume latest --max-concurrent 12 --json`（支持 `--nodes id1,id2`）
   - 退出码 `3`（开启 review 且 2 轮熔断 `needs_human`）：读取 `board` 摘要，向用户呈现 2–3 个决策选项。
5. **验绿原子合码与清理**
   ```bash
   gswarm merge latest --dry-run --json
   gswarm merge latest --strategy squash --verify-cmd "<验收命令>" --cleanup --json
   ```
   - 验收失败时 `gswarm merge` 会自动 `git reset --hard` 回滚并保留 worktree 供排查。
   - 侧栏会话累积过多时执行：`grun gc --max-age-hours 6 --keep 15 --sidebar`。

## 进阶参考（按需读取）

- 完整 `plan.json` 字段、5 套模板与合码护栏：[../gemini-app/references/swarm-playbook.md](../gemini-app/references/swarm-playbook.md)
- 6 大 Profile、`--chat` + 6 工具、`media`/`gc`/`perf`：[../gemini-app/references/capabilities.md](../gemini-app/references/capabilities.md)
- 退出码、`needs_attention` 与 `shell-mcp` 排障：[../gemini-app/references/troubleshooting.md](../gemini-app/references/troubleshooting.md)
