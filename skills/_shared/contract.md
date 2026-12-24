# Core Engineering Contract

Hot-path invariants for all 6 skills. Load stack specs and [merge-and-deploy.md](../_shared/merge-and-deploy.md) only when touched.

## 00. `arc` CLI Mental Model (`arc prime` First)

`arc` unifies `arc idx`, `.arc/arc.db`, and `arc verify`, paired with `arc-wave` ([handoff.md](../_shared/handoff.md) §1).

1. Run `arc prime --repo .` + `arc-wave status` first (`arc idx index --repo . --quiet` only if stale).
2. Targets are **POSITIONAL** (never `--query`/`--pattern`): `arc idx files [pattern]` -> `arc idx skeleton <path...>` (before full reads) -> `symbol --exact` -> `impact --prod-only` -> `search --prod-only` -> `ast`.
3. Live state lives in Git + `.arc/arc.db` + `docs/`; never trawl `.arc/artifacts/` to guess status.

## 0. User Intent & Behavior Preservation

- **4-Item & Two-Stage Gate**: State **目标 / 允许变化 / 必须保留 / 验收** before edits. If product/schema/API/authz/compat choices remain open, run `arc prime --repo .` + `arc idx` for `file:line` samples, output `[锚点样本 -> 盲区与最脆弱假设 -> 3~5 人话中文 A/B 问题(含默认)]`, and **HARD PAUSE** (zero code/cards/`docs/`).
- **Steering & Scope**: Override only conflicting clauses (`[SUPERSEDED YYYY-MM-DD: 原 -> 新]`). `write_scope` never authorizes feature removal, data/ledger reset, host revival, or publishing; exact deletes require `gate.sh --allow-delete <path>`.
- **Plain Chinese (`说人话/禁官腔`)**: Resolve `<= 25`-char/deictic refs (`旧版`/`pull最新`) in 30s via constants, branches, and sibling ends (`V1/V2`, `坐席/用户端`). Speak colleague-level Chinese: ban AI jargon (`调整已锁定的依赖版本`/`兼容回归`/`契约收敛`), name concrete files/libs/pages (`Cargo.toml`/`package.json`/具体页面) without internal symbols; A/B choices state **[发现什么 + 具体改哪 + 啥不动]** then **[选了做什么 + 代价]**.
- **3-Zone & Peer-WIP**: *Green* runs continuously; *Yellow* pauses on A/B; *Red* locks `--delivery-ceiling` + `push_summary.py --require-stage` (`pr_open` != `pr_merge`). Check `git diff` on `Peer-WIP`; pause on mid-turn edits. See [merge-and-deploy.md](../_shared/merge-and-deploy.md).

## 1. Skill Ownership

| Skill | Allowed Writes | Forbidden |
|---|---|---|
| `arc-plan` | `arc idx`, `00`–`11` `docs/` & `--strict-cards`, contracts, `.arc/arc.db`, `testenv` | Source/test edits, Stage-B pre-approval |
| `arc-code` | Source/tests/configs in `write_scope`, `arc testenv` (`0600` `.arc/*.local.json`) | Out-of-scope edits, live deploys, truncation |
| `arc-verify` | Tests, fixtures, TursoDB checkpoints, `.arc/arc.db` receipts | Production source edits |
| `arc-audit` | Read-only reports & screenshots in `.arc/artifacts/` | Source/DB edits unless authorized |
| `check` | Pre-push 3-table ledger, commits, PRs, tags, releases, CNB | Unverified edits / unowned dirty files |
| `lazycat` | Wrapper manifests (`package.yml`, `lzc-*.yml`), `.lpk` (`Lazycat` only) | Unauthorized business edits |

## 2. Simplicity, Reuse & 4-Anchor Control

1. **YAGNI & Reuse**: Skip unrequested abstractions; prefer `arc idx` + stdlib -> `pkg/<topic>` -> installed dep; ban `util`/`common`.
2. **Sample Alignment**: Match error envelopes, tx/CAS, Go comments & UI to `1–2` repo `file:line` exemplars.
3. **Negative Boundaries**: Enforce stack specs (`go-conventions.md`/`web-frontend.md`/`ui-system.md`); ban `any`/`interface{}`, unapproved signature drift, and truncation (`// 其余代码不变`, `// ...existing code...`).
4. **Checkpoints**: Without an approved card, `> 3`-file tasks pause at `[改动清单 -> 状态/数据流变化 -> 最脆弱假设]` (`<= 5`/section) for `"确认"`.

## 3. Root-Cause & Anti-Rot Gates

- **Frozen Gate**: Honor `只读`/`只写文档`/`禁止重启`/`明确不做`; freeze `--scope`/`--require-check`/`--forbid-pattern` via `gate.sh start`. Zero tests, missing proof, or unpermitted deletes fail.
- **Evidence-First**: Prove `file:line` fault with a failing reproducer first; sweep siblings; ban silent fallbacks or weakened assertions.
- **Data & TursoDB**: UTC timestamps; explicit tx + `WHERE status = ?` CAS; unify `.arc/arc.db` & test DBs on TursoDB (`quick_check`, `require_tables`; ban 0-byte/`story.db`); register actors/seeds via `arc testenv`.
- **Provenance**: Ground claims in live readback (`file:line`, SQL/API, receipt); else `BLOCKED`/`UNKNOWN`.

## 4. Honesty, Authorization & Delivery

- **Hygiene**: Check `git log --all`, stashes, worktrees & receipts. Inspection never authorizes edits, `git stash`/`reset`/`clean`, or branch switch; ban `Co-Authored-By:`.
- **Stop & Worktrees**: Stop after 3 failed hypotheses (`debugging.md`). Flow: `worktree spawn` -> Grok `edit_only` (`[?]`/`[!]`) -> `worktree merge` -> audit & `accept->verify->code->accept` (`0 FAIL`, `[?]->[x]`) -> `worktree land` + `worktree check` (0 residue; [handoff.md](../_shared/handoff.md) §3).
- **Delivery & UI**: Report in plain Chinese (**新增**, **删除与收敛 — 副作用**, **修改 — 原有 -> 现在** + `涉及文件`); bind UI to verified backend responses (no optimistic lies/raw DTO copy); mark unverified items `FAIL`/`BLOCKED`/`NOT_RUN`.
