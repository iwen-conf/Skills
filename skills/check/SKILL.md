---
name: check
version: 2.3.0
description: Execute gate-verified Git, pre-push Added/Deleted Markdown ledger, PR, package, release, and CNB (`cnb.cool` / `.cnb.yml` / TAPD) delivery actions. Triggers on push, git push, commit, PR, release, 提交, 推送, 开PR, 发版, 合并分支, 打包出包, CNB, cnb.cool, .cnb.yml, CNB流水线, TAPD关联, 值不值得发版.
---

# check

Carry verified changes to the requested Git or CNB delivery state without touching unowned files.

## Protocol

1. **Worktree Safety & Multi-Agent `HEAD` Guard**: Start with `git status --short --branch -uall` and confirm `gate.sh check` / `arc-verify` PASS evidence matches `HEAD`. Treat dirty/untracked files as user work — ban unapproved `git switch`, `git checkout`, `git reset --hard`, `git clean`, `git stash -u/-a`, `gh pr checkout`, or moving untracked WIP into `/tmp` (use a detached temp worktree if a clean checkout is needed). Record `git rev-parse HEAD` before staging and re-verify `git status` + `HEAD` before commit and before push; stop on unexpected drift.
2. **Identity, At-Most-Once & Layered Delivery Proof**: Stage only task-owned paths and forbid AI `Co-Authored-By:` attribution. Before first remote write, verify `git remote -v`, branch, and authenticated identity (stop on mismatch). Treat network/API timeouts on at-most-once ops (publish/tag/release) as `UNKNOWN` — re-read state instead of blind re-publishing. Never collapse source, CI, package, release asset, auto-deployed channel, and public-thread state into one "done" claim; close multi-step deliveries with a numbered completion ledger (`done / not applicable / remaining`).
3. **Pre-Push Split Markdown Tables (`推送前新增/删除/修改三分表`)**: Before executing `git push` (and in every push summary output), run `python3 ~/.agents/skills/check/scripts/push_summary.py --repo .` against `<upstream>..HEAD` (or base merge-base on new branches) and present **three separate Markdown tables**: (1) **新增（Added）** (`| 模块 / 路径 | 新增行数 | 增加了什么 | 验证依据 |`), (2) **删除（Deleted）** (`| 模块 / 路径 | 删除行数 | 删除了什么 | 去向（归并至 X / 冗余清理 / 下线） | 验证依据 |` — covering both deleted files and removed/consolidated rules or functions, never hiding deletions behind vague "cleanup" prose), and (3) **修改（Modified）** (`| 模块 / 路径 | 变更 (+行/-行) | 修改了什么 | 验证依据 |`). After an authorized push, read back remote ref state (`<remote>/<branch>: <old_sha>..<new_sha>`).
4. **CNB Platform Work**: Whenever the repo or request uses CNB (`CNB_*` env, `.cnb.yml`, PR `!iid`, TAPD), load `../_shared/cnb.md` and `references/cnb-pipelines.md` for safe CLI calls, full `.cnb.yml` pipeline triggers/stages, TAPD errcodes, and right-side inline PR review JSON payloads.
5. **Release Worthiness Mode (`值不值得发版`)**: Classify commits since the last published tag (`N feat / N fix / N chore`), state a `release` or `skip` verdict, recommended semver bump, and top risk. Read back live remote/artifact state after every authorized action.
