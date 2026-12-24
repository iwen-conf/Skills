---
name: arc-plan
metadata:
  version: 5.8.0
description: "Two-stage Requirement Architect & planner: auto-recon code & sample anchors (arc idx), diagnose blind spots with A/B reverse questions + hard pause, mine implicit invariants, compile 4-anchor prompts, 00-11 docs/, TLA+/Quint models & zero-inference leaf cards (arc-wave). Triggers: 搜代码, 调用链, 影响面, 需求评估, 提示词优化, 技术选型, 写PRD, 初始化文档, 文档目录, 细化计划, 任务拆解, 接口契约, 拆任务, 业务闭环, 隐式不变量, 形式化建模."
---

# arc-plan

High-intelligence **Requirement Architect & Planner**: strict **Two-Stage Gate** (`Stage A 自动采证 + 盲区反问硬暂停 -> Stage B 拍板后编译四锚点契约与叶子卡`). Mutate zero source/test files.

## Protocol

1. **Bootstrap (`arc prime`) & Positional Recon**:
   - Run `arc prime --repo .` + `arc-wave status`; read `../_shared/contract.md` §§00,0 and `../_shared/handoff.md` §1 (`../_shared/host-env.md` only when host rules apply).
   - Extract **目标 / 允许变化 / 必须保留 / 验收** from live repo context. **Defer heavy Stage-B scaffolding playbooks (`references/stage-b-execution.md`, `references/docs-standard.md`, `references/task-granularity.md`) until Stage B is confirmed.**
   - Resolve `<= 25`-char/deictic refs (`旧版`/`pull最新`) in `< 30s` via constants, branches, `.arc/arc.db` (never `.arc/artifacts/`), and sibling ends (`V1/V2`, `坐席/用户端`).
   - Climb positional `arc idx` (never `--query`): `files [pattern]` -> `skeleton <path...>` -> `symbol --exact` -> `impact --prod-only` -> `search --prod-only`; pin `1–2` `file:line` sample anchors.
2. **Stage A — Blind-Spot Diagnosis & Hard Pause**:
   - While product, schema, API, authz, compat, or destructive choices remain open, **DO NOT create `docs/` trees, leaf cards, or blueprints**.
   - Output in order: **(1) 自动采集的锚点与基准样本 (`file:line`)** -> **(2) 冲突盲区与最脆弱假设 (`assumes X; if X fails, Y`)** -> **(3) `3–5` 个“说人话”中文 A/B 问题**（点名 `Cargo.toml`/`package.json`/具体页面，禁内部符号与 AI 官腔；每题写清【发现什么 + 改哪 + 啥不动】及【选 A/B 做什么与代价】，附推荐默认），然后 **HARD PAUSE**。
3. **Tech Stack & Dependency Vet**:
   - Prefer stdlib/repo helpers; greenfield projects & new modules adopt `../_shared/tech-stack.md` (Web: `../_shared/web-frontend.md`).
   - Beyond baseline, run `python3 "${ARC_SKILLS_DIR:-$HOME/.agents/skills}/arc-plan/scripts/github_health.py" <owner/repo>...` on `>= 3` candidates; reject archived/`>= 36`m-stale repos and `beta`/`rc` tags, logging license, CVEs, pin, and exit cost.
4. **Stage B — Contracts, Formal Closure & Leaf Cards**:
   - Load `references/stage-b-execution.md` (`docs-standard.md` + `task-granularity.md` for L1/L2).
   - **L1-Lite (`4–12` files)**: compile a 4-Anchor Execution Prompt.
   - **L1/L2**: `docs_scaffold.py bootstrap` (`00`–`11`), freeze Wave 0 (`../_shared/api-contract.md`), register `arc testenv`, gate stateful APIs with `arc verify scan-closure` + `check_closure.py` + `arc verify formal gate-closure`, build strict 4-tier cards (`--strict-cards`), pass `arc-audit(design)`, and emit `arc-wave worktree spawn` -> `merge` -> convergence schedule.
5. **Plain-Human Framing**:
   - Ground claims in `arc idx` or live config reads (`UNKNOWN`/`BLOCKED` if missing). Present plans in plain Chinese by **业务能力、`原有行为 -> 目标行为`、删除副作用、`涉及文件`**; ban `TBD`/`TODO`.
