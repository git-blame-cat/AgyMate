# AgyMate Swarm Playbook（最高 15 路多 Agent 编排指南）

本手册是 `skills/gemini-app/SKILL.md` 与 `skills/gswarm/SKILL.md` 的深度参考，指导宿主 Agent（Antigravity / Claude Code / Codex / Cursor 等）在不同任务规模下选择 `run`、`batch+watch` 或 `gswarm`，实现高并发、低冲突、可回滚的多 Agent 协作。

---

## 1. 模式选型矩阵

| 场景 | 推荐原语 | 适用规模 | 特点 |
| :--- | :--- | :---: | :--- |
| 单件独立任务（写单测、修 Bug、调研） | `grun run --dir ... --brief ... --model Neon --new-conv` | 1 路 | 同步等待 `result.md` 末行 `DONE` |
| 扁平并行批处理（无前后依赖） | `grun batch` + `grun watch` | 2–15 路（推荐 8–12） | 一次派发 + 单次批量 AX 扫描收口 |
| 有依赖拓扑 / 多模块写代码 / 可选独立 Review | `gswarm run plan.json` | 2–15 路（推荐 8–12） | DAG 波次调度 + 静态 `owned_paths` 防冲突 + 自动 worktree + 原子合码 |

---

## 2. 扁平高并发：`batch` + `watch`

```json
{
  "max_concurrent": 8,
  "tasks": [
    {
      "dir": "/path/to/repo",
      "brief_text": "为 internal/auth/ 补齐边界单测并运行 go test ./internal/auth/...",
      "worktree": true,
      "model": "Neon",
      "timeout": 15
    },
    {
      "dir": "/path/to/repo",
      "brief_text": "为 internal/billing/ 补齐边界单测并运行 go test ./internal/billing/...",
      "worktree": true,
      "model": "Neon",
      "timeout": 15
    }
  ]
}
```

```bash
grun batch --spec tasks.json --json
grun watch --batch <batch_id> --json
grun peek <task_id> --tail 15 --json
grun cancel <task_id>
```

---

## 3. 结构化多 Agent DAG：`gswarm`（`agymate swarm`）

### 3.1 生成模板与静态校验

```bash
# 5 套内置模板：code | research | ui-audit | colab-ml | content-media
gswarm init --out plan.json --template code --project-root /path/to/repo --goal "重构鉴权与计费模块"
gswarm validate plan.json --json
```

### 3.2 `plan.json` 核心字段

- `goal`：本次 Swarm 总目标。
- `project_root`：目标 Git 仓库根目录。
- `max_concurrent`：最大并发度（推荐 `8–12`，引擎强制钳位至硬上限 `15`）。
- `max_review_rounds`：开启审查时的最大返工轮数（默认 `2`，超限自动置 `needs_human`）。
- `tasks[]`：
  - `id`（必填，唯一）：节点标识（同时用于 worktree 分支名 `swarm/<run_id>/<node_id>`）。
  - `title`：可读标题。
  - `brief` 或 `brief_text`：任务书文件路径或内联描述。
  - `depends_on`：前置节点 ID 列表。
  - `owned_paths`：仓库相对路径/通配符列表；`validate` 会静态拦截并发节点的路径重叠。
  - `worktree`：`true` 时自动创建独立 git worktree（写代码并行节点务必开启）。
  - `chat_mode`：`true` 时跳过 git worktree，以 `--chat --out` 执行纯文本/调研/媒体节点。
  - `model`：显式模型名（推荐 `"Neon"`，极速批处理 `"Helium"`，按需重推理 `"Carbon"`）。
  - `profile`：`code` / `research` / `ops` / `colab` / `creative` / `cloud-vm`。
  - `tool` / `notebook` / `gem` / `attachments`：透传给 Gemini.app 原生工具与附件。
  - `review`：默认关闭；显式配置 `{"enabled": true, "criteria": [...], "max_rounds": 2}` 时自动开启独立 Reviewer 对抗审查与两轮熔断闭环。

### 3.3 派发、观测、续跑与原子合码回滚

```bash
# 演练拓扑波次与路由
gswarm run plan.json --dry-run

# 正式并发运行
gswarm run plan.json --max-concurrent 12 --json

# 观测状态与留言板
gswarm status latest
gswarm board latest --tail 30

# 仅续跑未完成/失败节点（可指定重跑特定节点及其下游）
gswarm resume latest --max-concurrent 12 --json

# 无损冲突预检 -> 按 DAG 拓扑合并 + 验收命令（失败自动 git reset --hard 回滚）+ 自动清理
gswarm merge latest --dry-run --json
gswarm merge latest --strategy squash --verify-cmd "go test ./..." --cleanup --json

# 单独清理 worktree
gswarm clean latest [--delete-branches]
```

---

## 4. Worktree 隔离最佳实践

- **绝不让两个并发 Worker 写同一份工作树**：即使 `owned_paths` 互不重叠，测试临时文件或 `git` 索引仍可能相互踩踏；并行写代码一律设 `"worktree": true`。
- **目录挂载零重复授权**：worktree 默认创建在 `<project_root>/.gemini-swarm/<run_id>/worktrees/<node_id>`，天然位于已连接父目录内，无需在 Gemini.app 重复授权。
- **验收与回滚**：始终给 `gswarm merge` 传入 `--verify-cmd`，任一合码冲突或验收非零都会原子回滚主工作树并保留 worktree 供排查。
