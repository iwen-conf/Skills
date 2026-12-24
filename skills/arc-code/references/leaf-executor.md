# Leaf-Card Executor & Convergence Playbook (`arc-code`)

Load this playbook when executing an assigned leaf card under `docs/03-执行任务/` (especially as Grok Build or a lower-capability parallel executor) or during post-merge worktree convergence.

## 1. Staged Checkpoint (Direct `> 3`-File Edits Without an Approved Card)

Before writing code on uncarded `> 3`-file tasks, output (`<= 5` items/section) and wait for `"确认"`:
1. 基准样本 (`file:line`)
2. 计划新建/修改文件清单
3. 核心数据/状态流变化
4. 单一最脆弱假设与风险点

## 2. Parallel Worktree Leaf-Card Discipline (Grok / Low-Tier Executor)

1. **Read Minimal Context**: Read `00-前置约束.md` and **only** the single assigned leaf card first.
2. **Verify Anchors & Start Gate**: Run the card's `<Context-Queries>` verbatim, inspect its `file:line` sample anchor, and run its exact `gate.sh start` command (`--delivery-ceiling edit_only` by default):
   ```bash
   bash "${ARC_SKILLS_DIR:-$HOME/.agents/skills}/arc-code/scripts/gate.sh" start \
     --task <slug> --scope <file> --require-check tests [--forbid-pattern <regex>] [--delivery-ceiling <stage>]
   ```
   Scope, forbid patterns, delivery ceiling, and required checks persist; never reset an existing baseline to hide prior work.
3. **Surgical Edits Only**: Follow `Step 1..N` in exact order inside `write_scope`. Never invent extra abstractions, touch `--frozen` / out-of-scope files, mutate unapproved signatures/return shapes, or emit truncated code (`// 其余代码不变`, `// ...existing code...`, `/* 省略 */`).
4. **Status Ceiling (`[?]`) & Circuit-Breaker (`[!]`)**:
   - Inside an isolated parallel worktree (`arc/<campaign>/<TASK_ID>`), flip **only the assigned leaf card** to `[?]` — leave shared `进度跟踪表.md` untouched so parallel worktrees never conflict (`arc-wave worktree merge` aggregates `[?]` rows automatically).
   - In serial single-worktree mode, sync both the leaf card and `进度跟踪表.md` to `[?]`.
   - Never self-mark `[x]` or commit/push without explicit authorization (high-capability `arc-verify` + `arc-audit(accept)` owns `[?] -> [x]`).
   - Immediately circuit-break to `[!]` + `arc-wave handoff` if live symbols/tables contradict the card, out-of-scope edits are needed, or 2–3 repair attempts fail.

## 3. Post-Merge Convergence & Repair Modes

- **Post-Merge Refinement**: After `arc-wave worktree merge --delete-worktrees`, `arc-code` executes root-cause refinement under `gate.sh check` on `arc/<slug>/integrate` during the `accept -> verify -> code -> accept` loop.
- **Root-Cause Repair (`../../_shared/debugging.md`)**: Prove fault at `file:line` with `gate.sh red ...` or runtime probe; stop speculative edits on recurrence or 3 failed hypotheses; run a Scope Blast sibling sweep (`checked N / fixed M / left K`); verify via the 5-rung runtime ladder. Pair parser/codec/conservation/pagination/idempotency/state bug fixes with a seed-pinned property test ([code-testing-catalog.md](../../arc-verify/references/code-testing-catalog.md) §6).
- **Extreme Performance (`100x faster`) & Safe Diet (`delete half the codebase`)**: Follow [refactor-and-db.md](./refactor-and-db.md) §§5–6 (profile Amdahl bottleneck first; lock characterization baselines; prune Bucket A/B only; ask 1 plain-human Chinese Yellow-zone question before any Bucket C business surface).
