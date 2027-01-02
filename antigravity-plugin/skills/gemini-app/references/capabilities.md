# Gemini.app 桥接能力参考（Capabilities）

本手册是 `skills/gemini-app/SKILL.md` 的深度参考，收录 `gemini-hub dock`（`grun`）的完整能力矩阵：模型策略、多模态输入、4 大 Profile、`--chat` 与 6 大原生工具、全模态媒体、资产发现、侧栏 GC 与性能诊断。

---

## 1. 模型策略与后台静默执行

- **实时查询可用模型**：`grun list-models --json` 读取当前 Gemini.app 账号可用模型。
- **推荐默认策略（Neon-First）**：
  - 常规开发、重构、文档整理、多模态任务显式指定 `--model Neon`（或 `plan.json` 中 `"model": "Neon"`）。
  - 极速扫描、模板批处理可用 `--model Helium`。
  - 复杂架构评审或高难推理按需指定 `--model Carbon`。
- **校验当前模型**：派发后可运行 `grun read-model` 确认实际生效模型。
- **后台静默不抢焦点**：CLI 派发、轮询与回收均通过 macOS Accessibility / Windows UIA 后台静默完成，不强制把 Gemini.app 拉到最前。

---

## 2. 多模态输入（`--attach`）

在 `run`、`batch`、`media` 或 `gswarm`（节点字段 `attachments: [...]`）中支持可重复参数 `--attach <path>`：

```bash
grun run --dir /path/to/repo \
  --brief audit.md \
  --profile creative \
  --model Neon \
  --attach screenshots/desktop.png \
  --attach screenshots/mobile.png \
  --new-conv
```

典型用途：UI 截图走查、PDF 规格提取、设计稿转代码、参考图重绘（`grun media --attach`）、音视频分析。

---

## 3. 4 大能力 Profile（`--profile`）

通过 `--profile code|ops|creative|cloud-vm` 按场景注入提示词引导：

| Profile | 适用场景 | 核心引导 |
| :--- | :--- | :--- |
| `code`（默认） | 本地仓库编码、重构、单测 | 激活本地 `gemini-shell-mcp` 高速批处理与零弹窗规则 |
| `ops` | 本机运维、仓库体检、只读诊断 | 只读优先，通过 `host_exec` 执行诊断命令，严禁擅自改动生产状态 |
| `creative` | UI 视觉走查、内容创作与媒体产出 | 聚焦排版、对比度、留白、信息层级及多媒体产物落盘 |
| `cloud-vm` | 云端隔离计算、文档/图表生成、无本地仓任务 | 使用 Gemini.app 云端托管 Linux VM 与远程浏览器，不消耗本机 CPU/磁盘 |

---

## 4. `--chat` 轻量模式 + 6 大原生工具 + `--notebook` / `--gem`

不需要挂载本地代码仓或创建 git worktree 时，使用 `--chat` 轻量模式（Swarm 节点设 `"chat_mode": true`）：

```bash
grun --chat --brief brief.md --out ./draft.md --model Neon --tool canvas
grun --chat --brief brief.md --out ./article.md --model Neon --notebook "技术资料库" --gem "技术编辑"
```

| `--tool` 值 | 对应原生能力 | 典型用途 |
| :--- | :--- | :--- |
| `deep_research` | Deep Research 深度研究 | 多跳联网检索、交叉核验、带引用长报告 |
| `canvas` | Canvas 交互画布 | 长文档协同、交互式 HTML/React 原型 |
| `remote_browser` | 远端托管浏览器 | 动态 JS 站点取证与操作 |
| `image` | 图像生成 | 封面插画、架构概念图、海报、参考图重绘 |
| `video` | 视频生成 | 产品演示短片、分镜动效 |
| `music` | 音乐生成 | 视频 BGM、播客片头曲、氛围配乐 |

---

## 5. 全模态媒体生成与落盘（`grun media`）

```bash
grun media --kind image --prompt "极简科技感架构图，白底高对比" --aspect 16:9 --out-dir ./assets/cover --json
grun media --kind video --prompt "5 秒产品界面流畅转场动效" --attach ./assets/cover/cover.png --out-dir ./assets/video --json
grun media --kind music --prompt "轻快现代电子背景音乐" --out-dir ./assets/bgm --json
grun media --batch ./media-jobs.json --out-dir ./assets/batch --json
```

---

## 6. 侧栏资产发现、会话 GC 与性能诊断

```bash
# 侧栏资产发现
grun notebooks --json
grun gems --json
grun library --json
grun scheduled --json

# 侧栏会话生命周期回收（仅清理带账本标记的托管会话，绝不误删私聊）
grun gc --max-age-hours 6 --keep 15 --dry-run --json
grun gc --max-age-hours 6 --keep 15 --json

# 性能账本与锁耗时诊断（读取 task_perf.jsonl / lock_hold.jsonl / mcp_tool_metrics.jsonl）
grun perf --hours 24
grun perf --hours 24 --json
```
