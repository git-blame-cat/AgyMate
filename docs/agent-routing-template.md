# 宿主 Agent 算力路由规则模板（`AGENTS.md` / `CLAUDE.md`）

> 返回：[文档中心](README.md) · [Gemini.app 桥接指南](gemini-app-bridge.md) · [项目首页](../README.md)

将下方模板复制到你的全局或项目级 Agent 规则文件（例如 Antigravity 全局规则、`~/.claude/CLAUDE.md`、`~/.codex/AGENTS.md` 或 Cursor Rules）中，即可让主控 Agent 自动遵循「**主控做大脑、重活下放本机 Gemini.app 独立额度池**」的高效协作工作流。

> **前置准备**：先完成 [gemini-app-bridge.md](gemini-app-bridge.md) 的 5 分钟接入（`agymate dock install-shim` + `agymate dock install-shell-mcp` + 在 Gemini.app 绑定 `gemini-shell-mcp` 与顶层代码目录）。

---

## 场景路由速查表

| 任务特征 | 推荐路由 | 原因 |
| :--- | :--- | :--- |
| 需求定界、拆解、验收合码、纯 git 或 `≤2` 文件且 `≤40` 行极小改 | **主控直接完成** | 零派发开销，响应最快 |
| 单线新功能、Bug 排查修复、`>2` 文件或 `>40` 行实现、补单测 | **`grun run`**（`agymate dock run`） | 吃 Gemini.app 独立额度池，后台静默不占主控上下文 |
| `2+` 独立模块并行开发、批量重构/测试、多视角调研 | **`gswarm`**（`agymate swarm`） | DAG 波次 + 自动 Git Worktree 防撞车 + 验绿原子合码 |
| 纯文案写作、联网深度调研、生图/视频/作曲（无需改本地仓） | **`grun --chat`** / `profile: cloud-vm` | 跳过目录挂载与 worktree，直接落盘结果文件 |

---

## 可直接复制的规则模板

```markdown
## 算力路由（主控大脑 + 本机 Gemini.app 独立额度池）

- **单线重活下放 `grun`（`agymate dock`）**：凡涉及新功能实现、Bug 排查修复、多文件改动（`>2` 文件或 `>40` 行）、批量补单测、重构或深度调研，优先下放本机 `/Applications/Gemini.app`：
  ```bash
  grun run --dir <repo> --brief <brief.md> --model Neon --new-conv
  ```
- **多模块并行走 `gswarm`（`agymate swarm`）**：当任务可拆为 `2+` 互不重叠 `owned_paths` 的独立切片时，编写 `plan.json`（并行写代码节点一律设 `"worktree": true`、显式写 `"model": "Neon"`，推荐并发 `8–12`，硬上限 `15`），依次执行：
  ```bash
  gswarm validate plan.json --json
  gswarm run plan.json --max-concurrent 12 --json
  gswarm merge latest --strategy squash --verify-cmd "<验收命令>" --cleanup --json
  ```
- **无本地仓任务走轻量 Chat / Cloud VM**：纯深度调研、长文起草或媒体生成使用 `grun --chat --brief <brief.md> --out <out.md> --model Neon`（或在 `plan.json` 设 `"chat_mode": true` / `"profile": "cloud-vm"`）。
- **主控只留高价值轻活**：主控负责需求定界、任务拆解、验收、合码、纯 git 操作以及一眼能改完的极微小修改（`≤2` 文件且 `≤40` 行），避免用昂贵主控上下文硬扛大段样板实现。
- **显式模型约束**：`--tier` 仅用于记录不会切换 UI 档位，切模型必须显式传 `--model Neon`（常规开发主力）/ `--model Helium`（极速批处理），仅在确需重推理时显式使用 `--model Carbon`；派发后必要时用 `grun read-model` 核验。
- **任务书与交付协议**：给 Gemini.app 的任务书须写清目标、修改范围、禁止事项与可机验命令；Worker 完成后将结果写入 `.gemini-task/<id>/result.md` 并在最后一行单独写 `DONE`。
- **防递归与零弹窗通道**：在 `.gemini-task` / `.gemini-swarm` 环境下作为 Worker 运行时，严禁递归调用 `grun` / `gswarm` / `agymate dock`；本地文件读写、搜索与命令执行优先走已绑定的 `@gemini-shell-mcp`（`read_files` / `edit_file` / `rg_search` / `host_exec` / `read_log`）。
```
