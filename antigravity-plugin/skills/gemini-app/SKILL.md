---
name: gemini-app
description: 把代码、多模态分析、深度调研、全媒体生成、云端沙箱或批量任务通过纯 CLI（grun）派给本机 Gemini.app（Task/Chat 模式），支持最高 15 路后台静默并发与原生零弹窗 shell-mcp 通道。
---

# Gemini.app 桥接与并发算力池（`grun` / `gswarm`）

通过纯 CLI（`grun` = `agymate dock`，`gswarm` = `agymate swarm`）把重活卸载到 macOS 本机 `/Applications/Gemini.app` 独立额度池，后台静默不抢焦点，由内置纯 Go `gemini-shell-mcp` 零弹窗读写本地文件与执行命令。

## 极速低耗派活规范（核心，压低主控启动税）

1. **本机已就绪事实（免重复预检）**：
   - `/Users/zhangzhengwei/code` 已挂载，该目录下所有仓库直接派单，**无需**每次先跑 `resolve-mount`；
   - `gemini-shell-mcp` 已绑定（`read_files` / `edit_file` / `rg_search` / `host_exec` / `read_log` + `mcp_describe` / `mcp_call` 统一中转全部 Antigravity MCP）；
   - 本机 `~/.gemini/GEMINI.md` 全局规则、全部个人 Skills 渐进索引与全部 Antigravity MCP 工具清单会由 `grun` 自动注入任务书，主控派单时**无需**重复粘贴全局规则、Skill 或 MCP 清单；
   - **Task 模式**可选模型仅有 `Neon`（主力推理）和 `Helium`（高速执行）；**Chat 模式**可选 `Neon High` / `Neon` / `Helium High` 等。
2. **2 步直发，禁无效预检**：
   - 读完本文件后直接 1 条 `run_command` 派发；**禁止**常规派单前跑 `check` / `resolve-mount` / `list-models` / `--help`；
   - **禁止**先通读大段业务源码再写大篇幅任务书，也**不要**提前翻 `references/*.md`（仅在报错、非 `~/code` 目录或使用 `media`/`--tool` 等特殊能力时按需查阅）。
3. **默认 `--prompt` 短指令内联**：
   - 常规单任务直接 `--prompt "<200~400字：目标、只读/改动边界、验收或交付项>"` 直发，省去落盘写长 `brief.md`；仅多模块复杂约束才用 `--brief <brief.md>`。
4. **同一任务必须复用 `--conv-id` 续跑（核心铁律），非必要不新建/不改名**：
   - **同一问题/同一任务的连续排查、改完再测、按 review 修复**：**必须**把上一次 `grun run` 返回的 `conv_id` 通过 `--conv-id <conv_id>` 传回去续跑（底层走 `continue-conv`，保留完整上下文、主控只发增量指令、纯后台绝对零闪屏；单会话连续跑超过 ~8–10 轮或明显切子课题时再换新）。
   - **仅 2 种情况不传 `--conv-id`**：① 独立对抗审查（需要隔离上下文防自己审自己偏心）；② 开启全新不相关主题，或同时并发跑多路任务。
   - 不传 `--conv-id` 时也**不要传 `--new-conv`**（优先零弹窗复用池内空闲槽位，池空时底层自动建槽兜底）；常规派单**不传 `--conv-title`**。
5. **静默等待、杜绝无意义播报**：
   - 派发命令调用 `run_command` 时使用 `WaitMsBeforeAsync: 500` 与 `NotificationTimeoutSeconds: 900`（15 分钟防卡死兜底）；正常 3–8 分钟任务全程静默，跑完即自动唤醒汇报，不做 5 分钟中途 `grun peek` 空转巡检。
6. **默认不开 `--quality-gate`**：
   - `--quality-gate` 仅检查五段式格式且会跳过主控最优雅方案复核钩子，常规任务一律不加，交卷后由主控钩子统一复核。

## 核心命令速查

```bash
# 1. 单任务 Task 模式直发（首轮不传 --conv-id；同任务后续每轮务必带 --conv-id <上次返回的 conv_id> 续跑）
#    --profile 可选：code（默认改码）| ops（只读诊断/体检）| research（联网调研）| creative（UI/视觉）| colab | cloud-vm
grun run --dir <项目绝对路径> --prompt "<200~400字清晰目标、边界与验收项>" --model Neon --profile <ops|code|research|creative> [--conv-id <上次conv_id>] [--timeout 15] --json

# 复杂多约束任务用任务书文件：
grun run --dir <项目绝对路径> --brief <brief.md> --model Neon --profile code [--new-conv] [--timeout 20] --json

# 2. 轻量 Chat 模式（不改本地仓、可锁定 Neon High 或原生工具）
grun --chat --prompt "<内容>" --out <out.md> --model "Neon High" [--tool deep_research|canvas|remote_browser|image|video|music] [--notebook <名>] [--gem <名>]

# 3. 扁平并发批处理（无依赖；底层无空槽会自动建槽，无 Hub 且带 --watch 自动回退本地执行）
grun batch --spec <tasks.json> --max-concurrent 4 --watch --json

# 4. 运行观测、纠偏、取消、侧栏 GC 与性能诊断
grun peek <task_id> [--tail 15] --json
grun steer --conv-id <conv_id> --dir <目录> --text "修正方向"
grun cancel <task_id>
grun gc --max-age-hours 6 --keep 15 --sidebar --json
grun perf --hours 24 --json

# 5. 多模块并行改同仓（DAG + Worktree 隔离 + 验绿原子合码）请直接使用 /gswarm
```

## 派活硬约束

- **同仓并发改码必隔离**：2+ 模块同时改同一 Git 仓库一律走 `/gswarm`（开 `"worktree": true` 并划分互不重叠 `owned_paths`），收口用 `gswarm merge --verify-cmd`。
- **模型显式指定**：Task 模式只传 `--model Neon` 或 `--model Helium`（不要传 `"Neon High"`，会被拦截）；Chat 模式可传 `--model "Neon High"`。
- **非 `~/code` 目录先核对挂载**：若目标目录不在 `/Users/zhangzhengwei/code` 下，派发前先跑一次 `grun resolve-mount --dir <目录>`。
- **防递归**：在任务指令中明确禁止 Worker 递归调用 `agymate` / `grun` / `gswarm`。

## 进阶参考（仅报错或用特殊能力时按需读取）

- 能力矩阵（6 Profile、`--chat` + 6 原生工具、`media`、`gc`、`perf`）：[references/capabilities.md](references/capabilities.md)
- 多 Agent DAG 编排、`plan.json` 字段与合码回滚：[references/swarm-playbook.md](references/swarm-playbook.md)
- 退出码、`needs_attention`、`shell-mcp` 与高并发排障：[references/troubleshooting.md](references/troubleshooting.md)

## 更新与同步上游（本地 Fork：`/Users/zhangzhengwei/code/AgyMate`）

当用户要求更新 `agymate` / `gemini-app` 工具链或同步上游新版时，在 `/Users/zhangzhengwei/code/AgyMate` 执行（**严禁运行 `agymate setup`**）：

```bash
cd /Users/zhangzhengwei/code/AgyMate
git fetch upstream && git merge upstream/main
make install-dock
```

- 合并冲突时保留本地源码修复（默认自动建槽兜底、槽位默认保护期 30 分钟、自动注入 `~/.gemini/GEMINI.md` + Skills/MCP 索引、`shell-mcp` 内置 `mcp_describe`/`mcp_call` 懒加载中转、派发默认跳过 `rename-conv` 防弹窗抢前台、`withBackgroundFolderMenu` 隐藏态自愈、`rename-conv` 隐藏跳过并复用桌面快照恢复前台焦点、英文 `"Choose model"` 后缀解析、`batch --watch` 无 Hub 自动回退本地）以及本 Skill 的极速派活与 `--conv-id` 续跑规范；确认无误后推送 `git push origin main`。
- 本 Skill 通过软链直接挂载至 `~/.gemini/config/skills/gemini-app`，无需手动复制。
- 若重编 `gemini-ax-helper` 后 `agymate dock check` 报退出码 `10`，提示用户在「系统设置 → 隐私与安全性 → 辅助功能」先点 `-` 移除 `gemini-ax-helper` 再点 `+` 重新添加。
