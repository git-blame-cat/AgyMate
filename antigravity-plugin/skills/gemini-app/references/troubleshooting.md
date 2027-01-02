# Gemini.app 桥接排障与退出码手册（Troubleshooting）

本手册覆盖 `grun`（`gemini-hub dock`）与 `gswarm`（`gemini-hub swarm`）退出码、`needs_attention` 审批处理、内置 `gemini-shell-mcp` 自检及高并发性能诊断。

---

## 1. `grun` / `gemini-hub dock` 退出码速查

| 退出码 | 含义 | 排查与恢复 |
| :---: | :--- | :--- |
| `0` | 成功完成 | `result.md` 末行为 `DONE`；stdout 末行即 `result.md` 路径 |
| `2` | 参数错误 | 检查 `--dir`、`--brief`、`--spec` 路径及 JSON 格式 |
| `10` | 缺少 macOS 辅助功能权限 | 「系统设置 → 隐私与安全性 → 辅助功能」勾选 `GeminiHub.app` 与宿主终端 |
| `11` | Gemini.app 不可用 / 锁屏 | 确认 `/Applications/Gemini.app` 已安装登录、屏幕未锁定 |
| `12` | 新建会话或切换 Task 模式失败 | 运行 `grun check` 与 `grun dump` 查看 AX 树状态；必要时重启 Gemini.app |
| `13` | 目录未挂载 / 无空闲槽位 / 派发超时 | 先跑 `grun resolve-mount --dir <目录>`；未挂载则在 Gemini.app「设置 → 任务 → 关联的文件夹」添加父目录 |
| `14` | 写入提示词或点击发送失败 | 若报错含 `MAYBE_SENT`，先用 `grun peek <task_id>` 核对是否已发出，避免重复派单 |
| `15` | `gemini-ax-helper` 编译或运行失败 | 确认 `/Applications/GeminiHub.app` 完整安装，必要时运行 `make install` 重装 |
| `16` | 对话提前停止且续跑耗尽无 `DONE` | 用 `grun peek <task_id>` 查看进度，必要时用 `--conv-id` 追问补完 |
| `17` | `needs_attention` 等待人工确认超时 | 见第 3 节；通常是未绑定 `gemini-shell-mcp` 导致触发内置沙箱弹窗 |
| `18` | 追问目标会话不健康 | 原会话仍在运行、待确认或已丢失，改用 `--new-conv` 新派 |
| `19` | 会话失联（`lost`） | 侧栏连续丢失且任务目录长时间无变化，先读残留 `result.md` 再重派 |
| `124` | 总超时 | 增大 `--timeout`（分钟）或 `peek` 后追问 |
| `130` | 收到 `SIGINT` / `SIGTERM` | 外部手动中断 |

---

## 2. `gswarm` / `gemini-hub swarm` 退出码速查

| 退出码 | 含义 | 处理建议 |
| :---: | :--- | :--- |
| `0` | 全部节点 `done` | 执行 `gswarm merge latest --dry-run` 预检后合码 |
| `1` | 存在节点 `failed` | 运行 `gswarm status latest` 与 `gswarm board latest` 定位失败原因，修复后 `gswarm resume latest` |
| `2` | `plan.json` 校验失败 / 参数错误 | 运行 `gswarm validate plan.json` 修复环依赖、重复 ID 或 `owned_paths` 重叠 |
| `3` | 开启 Review 且触发 2 轮熔断（`needs_human`） | 查看 `board` 中 `[needs_human]` 与 Review 结论后由人工拍板 |

---

## 3. 根治 `needs_attention`（退出码 `17`）与零弹窗配置

Gemini.app 默认内置沙箱在执行本机 `git`、`go test`、`npm`、访问 `127.0.0.1` 或联网命令时会弹出人工确认卡片，导致后台任务挂起。

### 根治方案一：绑定内置 `gemini-shell-mcp`（强烈推荐）

```bash
# 在 Gemini.app UI 一次性绑定：
#   Gemini.app -> 自定义 -> 关联应用（连接器）-> 自定义 -> 本地 MCP
#   名称：gemini-shell-mcp
#   路径：/Applications/GeminiHub.app/Contents/MacOS/gemini-shell-mcp
```

绑定后，`grun` 会自动识别已注册的本地 MCP，并在每个任务书与开场提示词中注入 `@gemini-shell-mcp` 路由指令，引导 Worker 全部走高速 `read_files` / `write_file` / `edit_file` / `find_files` / `rg_search` / `host_exec`，彻底绕过慢速沙箱与弹窗。

### 根治方案二：开启内置事件驱动自动审批守护（`guardian`）

在 `GeminiHub.app` 状态面板直接控制内置 Guardian 常驻与模式（`managed` / `all` / `pause`），或通过 CLI 查看：

```bash
grun guardian status
```

---

## 4. 高并发性能与锁争用诊断

```bash
# 综合性能诊断（排队 / 派发 / 生成耗时、锁等待 P50/P95、MCP 工具耗时）
grun perf --hours 24

# 环境与权限综合自检
grun check
```

若频繁出现 `backup-prompt` 争锁，在 Gemini.app 弹窗中勾选「不再提示」即可自动跳过备份提示轮询（或设置 `GEMINI_APP_SKIP_BACKUP_CHECK=1`）。
