# Cross-Agent Collaboration Protocol

Applies to **Claude Code**, **Codex**, **Grok Build**, **Gemini CLI / Antigravity**, and **Cursor** for zero-copy handoff.

## 1. Single Source of Truth
- **Git Worktree**: Authoritative for source, branches, and diffs.
- **TursoDB Ledger (`.arc/arc.db` + `.arc/handoff/`)**: Task CAS state (`draft -> ready -> running -> verifying -> done`, `--expected-version`), frozen contracts, verify/formal/storyline receipts (ban legacy `story.db` & 0-byte DBs), and `arc testenv` metadata. Plaintext passwords/tokens live strictly in git-excluded `0600` `.arc/test-credentials.local.json` and `.arc/sessions.local.json`. Chat memory never overrides `.arc/arc.db` or `git status`.

## 2. Entry & Complexity Routing
- **Entry**: Run `arc-wave status` (+ `arc db status` & `arc testenv status` if `.arc/arc.db` exists) and `arc idx doctor --format json`; resume from recorded `write_scope`, CAS version, and registered `arc testenv` baselines.
- **L0 (`<= 3` files, no API/SQL/auth/money/cost)**: `arc-code` -> `gate.sh check` (+ `--profile fast` if tests touched) -> `arc update --changed-only`.
- **L1**: Freeze contract + `arc-audit(design)` -> `arc-code` (sync `arc testenv`) -> `arc-verify(standard)` + fresh-session `arc-audit(accept)` (reusing `arc testenv` + `acceptance_bundle.py check` + `cost-and-risk-scan.py --diff`; `sec-cost` when triggered) -> `arc task complete`.
- **L2**: Wave 0 contract freeze + `arc testenv` + `DESIGN GO` -> `arc-wave plan` + `arc task create` (disjoint worktrees) -> `arc-verify(deep)` + fresh-session `arc-audit(accept)` + triggered `sec-cost`.

## 3. Handoff & Completion
- **Handoff & Peer-WIP**: Run `arc update --changed-only` and `arc-wave handoff --task <ID> --agent <name> --scope '<paths>'|@<file> --note "..."`. Omitted scope = empty; dirty files never grant write permission. Inspect `git diff` on dirty/`Peer-WIP` ingress to avoid reverting peer fixes; pause on mid-turn mutation. Prefer a different agent family for `arc-verify`/`arc-audit`.
- **Done & Push Gate**: `gate.sh check` PASS + `arc index flush --repo .` + `arc task complete --expected-version <N>`. Before `git push`, run `check` (`push_summary.py --repo . --task <slug> --require-stage push`) and output **3 separate business-semantic Markdown tables** with exact `涉及文件`: **新增功能（Added）**, **删除与收敛（Deleted — 副作用）**, **修改调整（Modified — 原有行为 -> 现在行为）**.

## 4. User Intent & Preservation (2026-12-06 / 12-07)
Apply `skills/_shared/contract.md` §0 and `skills/_shared/merge-and-deploy.md`:
- Record **目标 / 允许变化 / 必须保留 / 验收** before edits; honor latest steering (`[SUPERSEDED YYYY-MM-DD]` on overrides).
- `write_scope` never authorizes business retirement, data/config/ledger reset, host revival, or publishing. Freeze `--scope`, `--require-check`, `--forbid-pattern`, `--delivery-ceiling` via `gate.sh start`; exact authorized deletes use `--allow-delete <path>`; `pr_open` never authorizes `pr_merge`.
- Preserve WIP, accounts/seeds, credentials, history, and initial failures; never weaken assertions or run partial-source `rsync --delete`. Transfer prefers verified `wcp` (never alias to `scp`).
- Resolve `<= 25`-char / deictic prompts (`旧版`/`几分钟`/`之前的颜色`) within 30s against constants, remotes/branches, and sibling ends (`小说/小店`, `V1/V2`, `坐席/用户端`). Green runs continuously; Yellow asks 1 plain-Chinese business choice (zero code symbols); Red enforces `delivery_ceiling` and checks target deploy/healthcheck/rollback scripts. Ban optimistic UI lies and raw DTO/probe copy; report unverified items honestly as `FAIL` / `BLOCKED` / `NOT_RUN`.
