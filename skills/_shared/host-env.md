# Machine Environment & Tooling Reference

On-demand operational reference shared across Antigravity/Gemini, Codex, Claude Code, Grok Build, and Cursor. Always-on host rule files carry the hard redlines; load this file when executing environment-specific commands or troubleshooting.

## 1. Containers (Local Kiri Only; Remote SSH Docker)

- **Local**: Homebrew `docker` / `docker-credential-helper` and Apple `container` are uninstalled. Never install or suggest Docker Desktop, OrbStack, Colima, or Apple `container`.
- **Kiri**: `/Applications/Kiri.app`, CLI `~/.kiri/bin/kiri` + bundled `docker` (context `kiri`, socket `unix://$HOME/.kiri/run/docker.sock`). LaunchAgent `dev.kiri.daemon` (`~/.kiri/daemon.log`). Do not override `DOCKER_HOST` to another engine.
- **Remote Linux Docker (via SSH)**:
  - `ssh nulltech@192.168.1.50 docker ps` (`lazycat50`)
  - `ssh -p 30022 nulltech@192.168.1.26 docker ps` (`build26`)

## 2. Remote Rust Build (`luwen@192.168.0.60`, Zero Local Mac Compilation)

- **Prohibited on macOS**: `cargo build|check|test|run|clippy`, `cargo zigbuild`, `cargo --zig`, or installing Rust cross-targets locally.
- **Sole macOS Exception (2026-10-29)**: A macOS native `.app` (Cocoa/Metal) explicitly designated in project `AGENTS.md` may run its local packaging/install build on macOS; tests, `clippy`, and all other targets still run on `.60`.
- **CNB Pipeline Repos Exception (2026-12-07 / 2026-12-09)**: For repositories with `.cnb.yml` cloud build/release pipelines designated in project `AGENTS.md` (including `ntbms_t113`, `A133BMS`, `RK3506`), **NEVER build or package firmware, installers, upgrade scripts, or APKs on `.60` or macOS** (`cargo zigbuild`, `scripts/build.sh`, `build-install-package.sh`, `build-upgrade-package.sh` are forbidden on `.60`/Mac). All builds & releases MUST go exclusively through CNB `.cnb.yml` pipelines (verified via `cnb build get-build-status` / `get-build-stage` CLI); `.60` is strictly limited to lightweight dev-time `cargo check` / `cargo test` unit tests.
- **Build Host (non-CNB Rust repos & dev-time tests)**: `ssh luwen@192.168.0.60` (Ubuntu 24.04, 56 cores / 125G, key auth; never commit credentials). Use full parallelism: `CARGO_BUILD_JOBS=$(nproc)`, `cargo zigbuild -j $(nproc)`.
- **Toolchain (`mise`)**: `~/.local/bin/mise` manages latest `rust`, `zig`, `go`, `cargo-zigbuild`. In non-interactive SSH shells run `eval "$(~/.local/bin/mise activate bash)"` or `~/.local/bin/mise exec -- cargo ...`.
- **GitHub Proxy on `.60`**: mihomo (`systemctl --user status mihomo`, `~/.config/mihomo/config.yaml`) mixed port `127.0.0.1:7890` (`export https_proxy=http://127.0.0.1:7890` when fetching GitHub/crates).
- **Transfer**: Follow the user's designated tool (prefer verified `wcp`; do not alias `wcp` to `scp` or run partial-source `rsync --delete`). Cross-target examples: `x86_64-unknown-linux-gnu`, `aarch64-unknown-linux-musl`, `armv7-unknown-linux-musleabihf`.

## 3. Frontend Toolchain (`Vite+` / `vp` + `bun`)

2026-10-30 decision: pair **Vite+** (`vp`, `/opt/homebrew/bin/vp`, project dev/check/test/build + global CLI packages) with **bun** (`/opt/homebrew/bin/bun`, project deps + TS/JS execution). Never uninstall `bun` or replace `vp` with `bun` bundler.

| Scenario | Use | Forbidden |
|---|---|---|
| New frontend | `vp create` | `npm create`, bun scaffold |
| Project deps | `bun install` / `bun add` / `bun remove` (or `vp install` calling bun) | `npm install`, `npm ci`, `yarn` |
| Dev / Check / Test / Build | `vp dev` / `vp check` / `vp test` / `vp build` (honor repo `AGENTS.md` if `bun test` specified) | bun bundler/dev server replacing `vp` |
| Run TS/JS | `bun` (or `vpx`) | `npx tsx` |
| Global CLIs | `vp install -g` / `vp update -g` / `vp uninstall -g` / `vp list -g` | `bun add -g`, `pnpm add -g`, `npm install -g` |
| One-off remote pkgs | `vpx` / `vp dlx` | `npx`, `bunx`, `pnpm dlx` |
| Lockfiles | New repos: `bun.lock`; existing `pnpm-lock.yaml` repos keep pnpm until deps change | Creating/growing `package-lock.json` |

## 4. Remote Databases (Zero Local PostgreSQL Server)

- **Prohibited locally**: `brew install postgresql*`, `brew services start postgresql*`, Postgres.app, `initdb`, `pg_ctl start`, listening on local `5432`, or long-running local PG containers (unless explicitly named for the current task). Local clients (`psql`, `libpq`, `usql`) are allowed.
- **Access**: Connect to remote instances (named test host, sync host `.31`, production) via SSH tunnel `ssh -L <local>:127.0.0.1:<remote> user@server` or remote `docker exec`. Prefer `usql` (SQL), `mongosh` (MongoDB), `redis-cli` / `iredis` (Redis).
- **PG Release Qualification**: Route SQL/tx/lock/index/migration/replication/upgrade qualification to `arc-verify` (claim-based fail-closed evidence on remote prod-shaped instance; `BLOCKED`/`NOT_RUN` if missing).

## 5. Local GUI & Browser (`cua-driver` Background + `agent-browser` + Edge)

- **Cua Driver**: Silent background daemon (`com.trycua.driver.silent`, `serve --no-overlay`, CLI `~/.local/bin/cua-driver`, MCP via `--socket`). Default `delivery_mode: "background"`, prefer `element_token`; never call `bring_to_front` / `get_desktop_state` / `foreground` unless user explicitly authorizes screen takeover; never `cua-driver stop` the shared daemon.
- **Web & Chromium**: Use `agent-browser` CLI for lightweight browsing/scraping/E2E. Obscura is uninstalled (never invoke or reinstall). Real Chromium windows MUST use **Microsoft Edge** (`com.microsoft.edgemac`): `list_windows` / `launch_app` Edge first, then pass its `pid`/`window_id` to `get_browser_state` / `browser_prepare` (ban default Chrome/Brave/Arc/Safari).

## 6. Android Testing

- Default target: remote redroid on `ssh luwen@192.168.0.63` (key auth; local sudo env handling stays strictly in machine-local `~/.codex/AGENTS.md`, never committed to repos). Local AVD fallback: `avdslim` only. Full SOP: [android.md](./android.md).

## 7. UML / Flowcharts / Architecture Diagrams (`lark-cli` Feishu Native Whiteboard)

- For UML, flowcharts, sequence/class/state/swimlane/architecture diagrams, primary delivery MUST use local **`lark-cli`** + `vp dlx @larksuite/whiteboard-cli` (`--as user`; run `lark-cli auth login` if user token expired) writing editable **Feishu native whiteboards** (`whiteboard +update`) and returning the Feishu doc URL.
- Local PNG/SVG is preview/supplement only (except when the user explicitly requests local-only files / WeChat static upload, or Feishu auth is unavailable with user agreement to deliver a local draft first).

## 8. Third-Party / Customer / Bank Ops Instructions

- Write in plain Chinese for non-technical operators: copy-pasteable commands with real addresses, expected output per step, and exact failure feedback to return. Prefer config/admin UI changes or a self-checking binary with Chinese logs over manual DB edits; never re-mention user-banned tools or database names.
