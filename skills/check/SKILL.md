---
name: check
version: 2.5.0
description: Execute gate-verified Git, pre-push Added/Deleted Markdown ledger, PR, package, release, and CNB (`cnb.cool` / `.cnb.yml` / TAPD) delivery actions. Triggers on push, git push, commit, PR, release, 提交, 推送, 开PR, 发版, 合并分支, 打包出包, CNB, cnb.cool, .cnb.yml, CNB流水线, TAPD关联, 值不值得发版.
---

# check

Carry verified changes to the requested Git or CNB delivery state without touching unowned files.

## Protocol

1. **Worktree Safety & Multi-Agent `HEAD` Guard**: Start with `git status --short --branch -uall` and confirm `gate.sh check` / `arc-verify` PASS evidence matches `HEAD`. Treat dirty/untracked files as user work — ban unapproved `git switch`, `git checkout`, `git reset --hard`, `git clean`, `git stash -u/-a`, `gh pr checkout`, or moving untracked WIP into `/tmp` (use a detached temp worktree if a clean checkout is needed). Record `git rev-parse HEAD` before staging and re-verify `git status` + `HEAD` before commit and before push; stop on unexpected drift.
2. **Identity, At-Most-Once & Layered Delivery Proof**: Stage only task-owned paths and forbid AI `Co-Authored-By:` attribution. Before first remote write, verify `git remote -v`, branch, and authenticated identity (stop on mismatch). Treat network/API timeouts on at-most-once ops (publish/tag/release) as `UNKNOWN` — re-read state instead of blind re-publishing. Never collapse source, CI, package, release asset, auto-deployed channel, and public-thread state into one "done" claim; close multi-step deliveries with a numbered completion ledger (`done / not applicable / remaining`).
3. **Business-Semantic 3-Table Delivery Ledger (`推送 / PR / 发版业务语义三分表`)**: Before executing `git push` — and in PR descriptions (`开PR`), release notes, and push summaries — run `python3 ~/.agents/skills/check/scripts/push_summary.py --repo .` to gather complete Git diff evidence so nothing is missed, then synthesize rows by **business capability and behavioral side effects** while attaching exact touched paths in a `涉及文件` column (never split mechanically 1-row-per-file or dump `+N/-M` line counts/function names) into **three separate Markdown tables**: (1) **新增功能（Added）** (`| 新增业务功能 | 解决什么问题 / 业务效果 | 涉及文件 | 验证结论 |`), (2) **删除与收敛（Deleted — 重点说明副作用）** (`| 移除的功能 / 旧行为 | 副作用与影响面（谁受影响 / 兼容性 / 行为变化） | 涉及文件 | 替代与验证 |`), and (3) **修改调整（Modified）** (`| 修改的业务功能 | 原有行为 -> 现在行为（业务差异与影响） | 涉及文件 | 验证结论 |`). After an authorized push, read back remote ref state (`<remote>/<branch>: <old_sha>..<new_sha>`).
4. **CNB Platform Work**: Whenever the repo or request uses CNB (`CNB_*` env, `.cnb.yml`, PR `!iid`, TAPD), load `../_shared/cnb.md` and `references/cnb-pipelines.md` for safe CLI calls, full `.cnb.yml` pipeline triggers/stages, TAPD errcodes, and right-side inline PR review JSON payloads.
5. **Release Worthiness Mode (`值不值得发版`)**: Classify commits since the last published tag by **user-visible business impact** alongside commit counts (`N feat / N fix / N chore`), state a `release` or `skip` verdict, recommended semver bump, top business risk / deletion side effects, and `涉及文件`. Read back live remote/artifact state after every authorized action.
