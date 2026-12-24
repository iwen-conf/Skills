---
name: check
metadata:
  version: 2.9.0
description: "Gate-verified Git commit/push (3-table business ledger via push_summary.py), PR, release, and CNB (.cnb.yml / TAPD) delivery. Triggers: commit, push, PR, release, 提交, 推送, 开PR, 发版, 合并分支, CNB."
---

# check

Carry verified changes to the requested Git or CNB delivery state without touching unowned files.

Read `../_shared/contract.md` §0 first and honor the **latest authorized delivery stage** (`edit_only < commit < push < pr_open < pr_merge < deploy`). Implementation/design approval alone does not add commit/push/release/deploy, and `pr_open` never authorizes `pr_merge`. Before authorized remote deploy/upload, inspect target deploy/healthcheck/rollback scripts and verify CLI flags.

## Protocol

1. **Worktree Zero-Residue, Secret Exclusion & `HEAD` Guard**:
   - Start with `git status --short --branch -uall` and `arc-wave worktree check --repo .`: verify **zero** stray/dirty linked worktrees and **zero** unmerged/lingering `arc/*` branches (`worktree merge` + `worktree land` first; `push_summary.py` and `gate.sh` hard-block on residue).
   - Confirm `gate.sh check` / `arc-verify` PASS receipts match `HEAD`, and ensure `.arc/arc.db*`, `.arc/*.local.json`, and `.arc/verify/` stay git-excluded with zero plaintext secrets in staged diffs.
   - Protect user WIP: ban unapproved `git switch`, `checkout`, `reset --hard`, `clean`, `stash -u/-a`, `gh pr checkout`, or moving untracked files to `/tmp`. Re-verify `git status` + `HEAD` before staging, commit, and push.
2. **Identity, At-Most-Once & Layered Delivery Proof**:
   - Stage only task-owned paths; forbid AI `Co-Authored-By:`. Verify `git remote -v`, branch, and authenticated identity before first remote write.
   - Treat timeouts on at-most-once ops (publish/tag/release) as `UNKNOWN` and re-read remote state before retrying. Close multi-step deliveries with a numbered ledger (`done / not applicable / remaining`).
3. **Delivery Ceiling Guard & Business-Semantic 3-Table Ledger**:
   - Before `commit`, `push`, `pr_open`, `pr_merge`, or `deploy` (and in PRs/release notes), run:
     `python3 "${ARC_SKILLS_DIR:-$HOME/.agents/skills}/check/scripts/push_summary.py" --repo . --task <slug> --require-stage <commit|push|pr_open|pr_merge|deploy>`
   - Abort immediately on `BLOCKED`. Synthesize complete Git diff evidence in **plain human Chinese** (colleague-level prose, zero AI jargon) by business capability + exact `涉及文件` into **three separate Markdown tables**:
     - **新增功能（Added）**: `| 新增业务功能 | 解决什么问题 / 业务效果 | 涉及文件 | 验证结论 |`
     - **删除与收敛（Deleted — 副作用）**: `| 移除的功能 / 旧行为 | 副作用与影响面 | 涉及文件 | 替代与验证 |`
     - **修改调整（Modified）**: `| 修改的业务功能 | 原有行为 -> 现在行为 | 涉及文件 | 验证结论 |`
   - After authorized push, read back remote ref (`<remote>/<branch>: <old_sha>..<new_sha>`).
4. **CNB Platform Work**:
   - Whenever the repo or request uses CNB (`CNB_*`, `.cnb.yml`, PR `!iid`, TAPD), load `../_shared/cnb.md` and `references/cnb-pipelines.md`.
5. **Release Worthiness Mode (`值不值得发版`)**:
   - Classify commits since the last tag by user-visible impact + counts (`N feat / N fix / N chore`), state `release` or `skip`, semver bump, top deletion/behavior risks, and `涉及文件`.
