<p align="left">
  <img src="frontend/logo.svg" width="56" height="56" alt="AgyMate Logo" />
</p>

# AgyMate

**Local cockpit, read-only flight recorder & 15-way Gemini.app subagent dock for Antigravity — real-time quota & handoff, context forensics, per-project SQLite billing, cross-instance session library, isolated multi-profile sandboxes, Colab compute, Ultra perks guard, and native MCP App.**

[简体中文](README.md) | **English** · [Docs](docs/README.md) · [Architecture](docs/architecture.md) · [Gemini.app Bridge](docs/gemini-app-bridge.md) · [FAQ](docs/faq.md)

[![Release](https://img.shields.io/github/v/release/realchendahuang/AgyMate?style=flat-square)](https://github.com/realchendahuang/AgyMate/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg?style=flat-square)](LICENSE)
[![Pure Go](https://img.shields.io/badge/Go-Pure%20Go%20(CGO%3D0)-00ADD8?style=flat-square)](go.mod)

> **Community Disclaimer:** AgyMate is an independent, unofficial open-source companion tool. It reads local Antigravity SQLite databases in strictly read-only mode (`mode=ro&_pragma=query_only(1)`) and talks only to local loopback interfaces (`127.0.0.1`). It does not modify official client binaries, never proxies/intercepts accounts, and collects zero remote telemetry.

---

## Highlights

- **Real-Time Quota Cockpit & One-Click Handoff** — Polls local Language Server Connect-RPC daemons for 5-hour / weekly quota buckets, adaptive burn-rate runway (`minutesUntilEmpty` / `safeBurnPctPerHour`), standby full-quota candidates, and live context-window breakdowns. Run `agymate handoff` to generate a redacted handoff prompt, copy it, and focus/launch the healthiest instance in one command. Dispatches completion, error, approval-wait, **low-quota**, and **quota-refill recovery** alerts via **Telegram** and **Webhooks** (Slack, Discord, Feishu/Lark, DingTalk, WeCom, Bark, or HMAC-signed JSON).
- **Per-Project Read-Only SQLite Billing, Context Forensics & Shareable Recap Cards** — Aggregates equivalent API cost (USD / CNY), prompt-cache savings, and Pro (`$20`) / Ultra (`$200`) ROI by **Project Workspace** (rolling up child subagent calls into the parent workspace and merging read-only Gemini CLI logs) across `today`, `yesterday`, `last_5h`, `last_7d`, `this_month`, and `all`. Inspects per-turn context growth to flag **Context Spikes**, **Prompt-Cache Busts** (`model_switch`, `idle_ttl`, `compaction`, `prefix_change`), estimated waste, and top context-heavy tools, with live `/compact` guidance, local **SVG / PNG Usage Recap Cards**, and hot-reloaded custom rates via `~/.config/agymate/pricing.json`.
- **Cross-Instance Session Library & Dual-Engine Redacted Export** — Paginated cross-instance FTS5 full-text search (including pruned sessions restored read-only from FTS), single-session **Digest / Full / Handoff** Markdown export (`agymate export`), and batch redacted Markdown ZIP export (`POST /api/sessions/export`) with explicit privacy redaction toggles for home paths, emails, API keys/tokens, and project names.
- **Isolated Multi-Profile Sandboxes & Auto-Update Convergence** — Works zero-config for single-account users, while power users can provision, heal, bind workspaces (`agymate profile bind`), launch, stop, and delete isolated sandboxes (`agymate profile ...`) while official `main` and `ide` slots remain strictly read-only. Automatically converges stopped sandboxes and restores windows after official Antigravity updates (`agymate profile sync` / `agymate update-agy`).
- **Native Pure Go Gemini.app Bridge & 15-Way Concurrent Swarm (`agymate dock` / `agymate swarm`)** — Zero-Python macOS Accessibility runner (Apple Silicon macOS 15+) + built-in Pure Go `agymate dock shell-mcp` (`host_exec` / `read_files` / `edit_file` / `rg_search` / `read_log`) for zero-popup fast local execution, 15-way concurrency guard (recommended 8–12), two-level fair locking, DAG multi-agent orchestration with automatic git worktree isolation & verified squash-merge rollback (`gswarm`), event-driven AXObserver auto-approval (`guardian`), managed sidebar GC (`--sidebar`), `agymate dock perf` diagnostics, 19-tool Dock MCP server, and 3 bundled skills (`agymate`, `gemini-app`, `gswarm`). See **[Gemini.app Bridge Guide](docs/gemini-app-bridge.md)** and **[Agent Routing Template](docs/agent-routing-template.md)**.
- **Multi-Account Google Colab Cloud Compute & One-Click GGUF Deployment (`agymate colab`)** — Built-in PKCE OAuth2 CCU pool tracking, GPU provisioning with A100 80GB VRAM lottery, VM-side self-unassigning watchdog, `proxy_guard`-protected `127.0.0.1` SSH port forwarding, one-click Hugging Face GGUF deployment as a local OpenAI-compatible API, and headless Notebook jobs.
- **Google AI Ultra Full-Suite Perks & GCP 95% Anti-Overcharge Guard (`agymate perks`)** — Combined ROI ledger across all 7 independent non-competing pools, monthly GCP/Gemini API credit tracking, read-only `gcloud` billing & 95% budget guard audit, `0600` local `GEMINI_API_KEY` verification, and local coding-agent scanner.
- **Four Native Surfaces** — **Antigravity Native Plugin & MCP App** (`agymate_hub`, sidebar / auxiliary pane / inline cards), **Standalone Web Dashboard** (`http://127.0.0.1:3778`, Tone UI + `⌘K`), **macOS Desktop Companion (`AgyMate.app`)** (Wails v3 with SSE menu bar tray, click-to-focus/launch, 1-click Handoff & Doctor Fix), and **Floating Window HUD** (`agymate launch` without touching official app bundles).

---

## Screenshots

| Cockpit Overview (Light) | Cockpit Overview (Dark) |
| :---: | :---: |
| ![Cockpit Overview Light](docs/assets/overview-light.png) | ![Cockpit Overview Dark](docs/assets/overview-dark.png) |
| **Per-Project Billing & Cache Forensics (Light)** | **Gemini.app Subagent Dock & Fleet Telemetry (Dark)** |
| ![Billing & Cache Forensics](docs/assets/telemetry-sessions.png) | ![Subagent Dock & Fleet Telemetry](docs/assets/dock-swarm.png) |

---

## Platform Support

| Platform | Hub / CLI / Billing / MCP App | Background Service | Multi-Profile | Status |
| :--- | :---: | :---: | :---: | :--- |
| **macOS** (`arm64` / `amd64`) | Yes (Core/Hub pure Go; Dock helper needs Xcode CLT + Accessibility) | LaunchAgent (`io.agymate.hub`) | Yes (`~/Applications` launcher) | **Tier 1** |
| **Linux** (`amd64` / `arm64`) | Yes | `systemd --user` (`agymate.service`) | Yes | **Tier 1** |
| **Windows** (`amd64` / `arm64`) | Yes (Pure Go; plugin `run-mcp.sh` requires Git Bash or WSL) | Manual (`agymate serve`) | Experimental | **Beta** |

---

## Quick Install

AgyMate ships as a **single Pure Go (`CGO_ENABLED=0`) binary** with embedded frontend, MCP App UI, and plugin assets.

### Option 1: One-Line Installer (macOS & Linux)

```sh
curl -fsSL https://raw.githubusercontent.com/realchendahuang/AgyMate/main/scripts/get.sh | sh
```

### Option 2: Homebrew (macOS)

```bash
brew install realchendahuang/tap/agymate
agymate setup
```

### Option 3: Build from Source

```bash
git clone https://github.com/realchendahuang/AgyMate.git
cd AgyMate
make install
```

### Preview & Clean Uninstall

```bash
agymate setup --dry-run      # Preview every file & service path before writing anything
agymate setup --minimal      # Hub + background service only (skip Antigravity Hooks/Plugin/Sidecar)
agymate uninstall            # Remove service/hooks/sidecar/plugins plus /Applications/AgyMate.app, launchers & logs (keeps config)
agymate uninstall --keep-app # Same, but keep the desktop app and launchers
agymate uninstall --purge    # Also remove ~/.config/agymate and ~/.local/share/agymate
```

> **macOS desktop downloads**: Releases include `AgyMate_<ver>_darwin_arm64.zip` and `AgyMate_<ver>_darwin_amd64.zip`. If unsigned/ad-hoc signed and macOS reports an unidentified developer, right-click → Open, or run `xattr -dr com.apple.quarantine /Applications/AgyMate.app`. CLI installs are unaffected.

> **First native Dock run on macOS**: `agymate dock` compiles the embedded Swift Accessibility helper with `swiftc` on first use. Install Xcode Command Line Tools (`xcode-select --install`) and grant Accessibility permission to your terminal and `gemini-ax-helper` under System Settings → Privacy & Security → Accessibility.

---

## Configuration

Most users need **zero manual configuration** — `agymate setup` auto-detects Antigravity clients and starts the local Hub on `http://127.0.0.1:3778`.

- **Web Dashboard**: `http://127.0.0.1:3778` (or **Plugins > AgyMate**) → **Settings**
- **CLI**: `agymate config path | show | set pricing.currency CNY | reset --yes`
- **Declarative files (`0600`)**:
  - Main config: `~/.config/agymate/config.json` ([`config.schema.json`](config.schema.json), override `AGYMATE_CONFIG`)
  - Custom model pricing (hot-reloaded): `~/.config/agymate/pricing.json` (`AGYMATE_PRICING`)
  - 14-day quota state: `~/.local/share/agymate/state.json` (`AGYMATE_STATE`)
  - Local CSRF/API token: `~/.config/agymate/hub.token` (`AGYMATE_HUB_TOKEN`)
  - Colab OAuth tokens: `~/.config/agymate/colab_accounts.json` (`AGYMATE_COLAB_ACCOUNTS`)

---

## CLI Cheat Sheet

```bash
# Setup, configuration & service
agymate setup [--dry-run | --minimal | --no-hooks | --no-sidecar | --no-plugin | --with-magpie]
agymate uninstall [--dry-run | --purge | --keep-app]
agymate update-agy [--apply]
agymate fleet [status|guardian|gc|nightshift]
agymate config path | show [--unmasked] | set <key> <val> | reset --yes
agymate service status | install | restart | uninstall
agymate serve [--addr 127.0.0.1:3778]

# Status, quota, handoff, billing, search & export
agymate open [overview|telemetry|sessions|dock|colab|perks|doctor|storage|settings] [--web]
agymate status [--watch] [--interval 5s] [--json]
agymate quota [--best] [--pool auto|gemini|claude] [--json]
agymate handoff [--pool auto|gemini|claude] [--copy] [--focus | --launch] [--no-redact] [--json]
agymate tokens --preset last_7d [--mode std|promo|nc_std|nc_promo] [--source all|antigravity|gemini-cli] [--instance main] [--workspace <path> | --cwd] [--by-workspace] [--csv | --json]
agymate search "<keyword>" [--workspace <path> | --cwd] [--limit 25]
agymate export [cascade-id|latest] [--mode digest|full|handoff] [--redact] [--copy] [--out recap.md]

# Isolated multi-profile sandboxes (main and ide are strictly read-only)
agymate profile list | sync [name...] [--restart]
agymate profile create <name> [--desc "Work"] [--links full|minimal|none] [--inherit host] [--no-mcp] [--launch]
agymate profile launch|stop|delete <name>
agymate profile heal [name|--all] [--sync-env] [--upgrade-links] [--policy full|minimal|none]
agymate profile bind <path> <instance> | unbind <path> | bindings [--json]

# Google Colab compute & Ultra perks
agymate colab [--json] | login [--hint user@gmail.com] | remove <email> | nuke [--account <email>] | check
agymate colab up --gpu A100 --min-vram 60 --max-hours 4
agymate colab deploy --repo unsloth/Qwen3-30B-A3B-GGUF --gpu L4
agymate colab deployments | extend <session> | forward --session <name> --remote-port 8000 | stop <session> | notebook --url <url>
agymate perks [--json] | probe | claim [--tier ultra_20x|ultra_5x|pro] | verify-key --key <KEY> --save | budget-guard [--apply]

# Native Pure Go Gemini.app bridge & 15-way concurrent swarm (macOS 15+ Apple Silicon)
agymate dock install-shim | install-shell-mcp | shell-mcp | mcp | print-mcp-config
agymate dock check | status [--all] [--fleet] [--json] | pool-status | perf [--hours 24] [--json]
agymate dock run --dir <project-dir> --brief <brief.md> --model Neon --new-conv [--timeout 15]
agymate dock batch --spec tasks.json [--watch] | watch --batch <id> | peek <task-id> | cancel --task <id>
agymate dock followup|steer --conv-id <id> --dir <dir> --text "..." | conv-health --conv-id <id> | rename-conv --conv-id <id> --title "<title>"
agymate dock chat --prompt "..." [--out <file>] | media --kind image|video|music --prompt "..." --out-dir <dir> | research --topic "..." --out-dir <dir>
agymate dock gc [--max-age-hours 72] [--keep 50] [--sidebar] [--dry-run]
agymate dock guardian status|install|uninstall|mode|policy|approve-all|loop
agymate dock list tools|models|notebooks|gems|library|scheduled
agymate swarm init|validate|run|status|board|merge|resume|clean
agymate nightshift recipes|run|schedule|history

# Enhanced launch (HUD), diagnostics & cache cleanup
agymate launch [workspace] [--ide] [--no-cdp] [--restart] [--install-app]
agymate doctor [--fix] [--json] [--redact]
agymate cache scan | clean [--keep 20]
```

---

## Security, Documentation & Development

- **Security & Privacy**: See [SECURITY.md](SECURITY.md) (100% loopback, `X-AgyMate-Token`, strictly read-only SQLite, zero Keychain `-w`, ToS-safe boundaries).
- **Full Documentation Index (Chinese)**: [docs/README.md](docs/README.md) · [Architecture](docs/architecture.md) · [Gemini.app Bridge](docs/gemini-app-bridge.md) · [Agent Routing Template](docs/agent-routing-template.md) · [FAQ](docs/faq.md).
- **Development**:
  ```bash
  make verify       # go vet ./..., go test -race ./..., JS syntax check, version-check
  make cross-check  # Pure Go (CGO_ENABLED=0) builds across darwin/linux/windows
  make build        # Build ./bin/agymate
  make build-app    # Build macOS desktop companion ./bin/AgyMate.app
  ```
- **Contributing & License**: See [CONTRIBUTING.md](CONTRIBUTING.md), [LICENSE](LICENSE) (MIT), and [NOTICE](NOTICE).
