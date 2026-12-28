# 宿主 Agent 算力路由规则模板（可直接复制到 `AGENTS.md` / `CLAUDE.md`）

将下方代码块复制到你的全局规则（例如 `~/.claude/CLAUDE.md`、`~/.codex/AGENTS.md` 或 Antigravity 全局规则）中，即可让主控 Agent 自动遵循「主控做大脑、重活下放本机 Gemini.app 独立额度池」的协作工作流。

> 前置准备：先完成 [gemini-app-bridge.md](gemini-app-bridge.md) 的 5 分钟接入（`agymate dock install-shim` + `agymate dock install-shell-mcp`）。

---

```markdown
## 算力路由（主控大脑 + 本机 Gemini.app 独立额度池）

- **单线重活下放 `grun`（`agymate dock`）**：凡涉及新功能实现、多文件改动（`>2` 文件或 `>40` 行）、批量补单测、重构或深度调研，优先下放本机 `/Applications/Gemini.app`：
  ```bash
  grun run --dir <repo> --brief <brief.md> --model Neon --new-conv
  ```
- **多模块并行走 `gswarm`（`agymate swarm`）**：当任务可拆为 `2+` 互不重叠 `owned_paths` 的独立切片时，编写 `plan.json`（写代码节点一律设 `"worktree": true`、显式写 `"model": "Neon"`，推荐并发 `8–12`，硬上限 `15`），依次执行：
  ```bash
  gswarm validate plan.json --json
  gswarm run plan.json --max-concurrent 12 --json
  gswarm merge latest --strategy squash --verify-cmd "<验收命令>" --cleanup --json
  ```
- **主控只留高价值轻活**：主控负责需求定界、任务拆解、验收、合码、纯 git 操作以及一眼能改完的极微小修改（`≤2` 文件且 `≤40` 行），避免用昂贵主控上下文硬扛大段样板实现。
- **显式模型约束**：`--tier` 仅用于记录，切模型必须显式传 `--model Neon`（主力）/ `--model Helium`（极速批处理），仅在确需重推理时显式使用 `--model Carbon`。
- **任务书与交付协议**：给 Gemini.app 的任务书须写清目标、修改范围、禁止事项与可机验命令；Worker 完成后将结果写入 `.gemini-task/<id>/result.md` 并在最后一行单独写 `DONE`。
- **防递归**：在 `.gemini-task` / `.gemini-swarm` 环境下作为 Worker 运行时，严禁递归调用 `grun` / `gswarm` / `agymate dock`，宿主机命令优先走 `@gemini-shell-mcp`（`host_exec` / `read_files` / `edit_file` / `rg_search`）。
```
