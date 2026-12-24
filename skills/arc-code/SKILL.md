---
name: arc-code
metadata:
  version: 4.14.0
description: "Implement features, root-cause bug repairs, 100x faster optimizations, safe codebase diets (delete half the codebase), refactors, APIs, and Web/mobile/desktop UI inside write_scope via gate.sh & 4-anchor discipline. Triggers: 写代码, 修复报错, 性能优化, 代码瘦身, 删冗余代码, 重构, 前端/Android/鸿蒙/SwiftUI."
---

# arc-code

Ship the smallest complete diff wired to the real entry point under **4-anchor control** (`样本对齐` / `负向边界` / `输出契约` / `分步关卡`).

## Protocol

1. **Load Contract & Touched Stack Specs Only**:
   Read `../_shared/contract.md` (§§0,2) and load only matching specs (`../_shared/tech-stack.md` for greenfield/stack choices):
   - UI (Web/mobile/desktop) -> `../_shared/ui-system.md`
   - Bugs, regressions, runtime failures -> `../_shared/debugging.md`
   - Leaf-card parallel execution / post-merge convergence -> `references/leaf-executor.md`
   - Refactoring, safe diet (`delete half the codebase`), `100x faster` perf, SQL/DB migrations -> `references/refactor-and-db.md`
   - Web (`package.json`, `*.ts`, `*.tsx`, `*.astro`, `vite.config.*`) -> `../_shared/web-frontend.md` + `../_shared/ui-system.md`
   - Go (`*.go`, `go.mod`) -> `../_shared/go-conventions.md` (Explicit Architecture, zero `any`/`interface{}`, `.go <= 1200` lines, 4-tier comments)
   - HTTP/JSON/Upload API -> `../_shared/api-contract.md`
   - Mobile -> `../_shared/android.md` / `../_shared/harmonyos.md` / `../_shared/apple-native.md`
2. **Bootstrap (`arc prime`), Reuse & Sample Alignment**:
   - Start with `arc prime --repo .` (`../_shared/contract.md` §00: positional `arc idx files` -> `skeleton` -> `symbol --exact` / `search --prod-only`; never `--query`).
   - Prefer stdlib & existing repo code; pin `1–2` `file:line` exemplars for error envelopes, tx/CAS, comments, and UI. Extract reusable domain-agnostic helpers into `pkg/<topic>` with tests.
3. **Checkpoint, Peer-WIP, Leaf Execution & Repair/Perf Routing**:
   - Inspect `git diff` / `arc-wave status` (`Peer-WIP`) before touching overlapping files; pause on mid-turn mutations.
   - Start gate via `bash "${ARC_SKILLS_DIR:-$HOME/.agents/skills}/arc-code/scripts/gate.sh" start --task <slug> --scope <file> --require-check tests` (`--forbid-pattern` / `--delivery-ceiling` as needed). Run Green-zone slices continuously without asking `"继续吗"`, checking sibling-end parity (`V1/V2`, `坐席/用户端`).
   - For uncarded `> 3`-file tasks or assigned `docs/03-执行任务/` leaf cards (Grok worktrees, `[?]`/`[!]`), follow `references/leaf-executor.md`.
   - For repairs, follow `../_shared/debugging.md` (`file:line` hypothesis + `gate.sh red`, Round-3 stop, Scope Blast sweep, 5-rung ladder, and seed-pinned property tests per `../arc-verify/references/code-testing-catalog.md` §6).
   - For `100x faster` perf or safe diet (`Bucket A/B/C`), follow `references/refactor-and-db.md` §§5–6.
4. **Negative Boundaries, Preservation & Real Data**:
   - Edit strictly inside `write_scope`; keep still-valid behavior, user data/configs, and regressions. Ban unapproved signature drift and truncated patches (`// 其余代码不变`, `// ...existing code...`).
   - Exact authorized deletions require `gate.sh check --allow-delete <path>`.
   - Bind APIs, charts, and UI controls to verified backend state (no hardcoded mocks, optimistic lies, or raw DTO copy). Register new/migrated TursoDB baselines, actors, and seeds via `arc testenv` (`../_shared/handoff.md` §4).

## Hard Gate

- Run `bash "${ARC_SKILLS_DIR:-$HOME/.agents/skills}/arc-code/scripts/gate.sh" check --task <slug>` (`--frozen <contract>` if Wave 0 locked), `arc update --changed-only`, and `arc index flush --repo .`.
- Zero tests or missing proof cannot pass; on macOS, Rust builds must come from the authorized remote host.
- For UI changes, pass `web-ui-a11y` and verify `375 / 768 / 1280` viewports in `ego-browser` (or Playwright E2E).
- Report in plain human Chinese (`../_shared/contract.md` §4): **新增功能 / 删除副作用 / 原有行为 -> 现在行为 + `涉及文件` + 门禁证据**.
