# Root-Cause Debugging & Conditional Diff Audit (`Waza Hunt + Audit Baseline`)

Applied by `arc-code` on bugs/regressions and by `arc-audit` on deep/risk-tier diff reviews alongside `contract.md`.

## 1. Root-Cause Debugging & Regression Protocol (`arc-code` Bug/Regression Mode)

- **Testable 1-Sentence Hypothesis First**: Before editing source, state `"Root cause is [X at file:line] because [evidence]."` covering **every** observed symptom (partial coverage is a symptom guess, not a root cause).
- **Hard Stops**: Same symptom recurring after a fix, or **3 failed hypotheses in a row** -> stop speculative edits, preserve the failing state and collect new discriminating evidence within the existing authorization. Surface what was checked, ruled out and unknown. Ask only when the next probe needs unavailable customer/device facts, a consequential decision or new permission; do not stop authorized investigation merely to ask “continue?”. Never "just try this" or restart `> 2` times without new evidence.
- **Preservation Before Repair**: Re-read the four intent fields in `contract.md` §0 and inspect prior commits/worktrees/receipts. Do not delete a ledger, recreate a blank test DB, replace customer configuration, relax assertions, or disable a gate to unblock an unrelated failure. Missing modules/tools and zero-test output are harness failures, not an assertion proving the reported bug. Migrate valid regressions with their behavior; retire only assertions tied to a verified, authorized retirement.
- **Repair Evidence Follows the Actual Surface**: UI event wiring needs an actual interaction; package/installer/upgrade fixes need payload identity, installation and the reported upgrade path. If the customer/board is unreachable, deliver the authorized diagnostic work with version, stage, address/status and exception/trace evidence, and keep the unexecuted runtime requirement `BLOCKED` / `NOT_RUN`. A passed helper test or installed APK cannot certify that upgrade.
- **Probe Strategy by Bug Class**:
  - *Async / lifecycle / event-order / focus / timer*: Instrument with a yes/no runtime probe before writing a fix (remove temporary logs before handoff; gate persistent diagnostics behind debug flags).
  - *Visual / compositor / paint*: Trace stacking contexts and paint layers in DevTools first before adding logs.
  - *Performance / memory*: Measure baseline wall-clock, profile Amdahl hotspots, or RSS first, follow the 5-rung structural leverage order in `~/.agents/skills/arc-code/references/refactor-and-db.md` §5, and prove differential equivalence plus exact `Before -> After` numbers ("feels faster" is not evidence).
  - *System / tooling / external failures*: Measure/diagnose the lower layer (OS, runtime, compiler, network, auth) before switching tools or blaming UI.
- **Bug-to-Property Promotion (`修一处锁一类`)**: Whenever a root cause breaks a parser/codec, conservation/rounding, pagination/ordering, idempotency/retry, or state-transition invariant, pair the deterministic point reproducer with a **seed-pinned property test** (`~/.agents/skills/arc-verify/references/code-testing-catalog.md` §6) so the whole defect class stays locked.
- **Bisect Mode (`以前是好的`)**: Run `git status --short --branch -uall` first; NEVER `git bisect` inside a dirty worktree (use a detached temporary worktree and remove it after `git bisect reset`). Inspect `git diff <last-good>..HEAD -- <suspect>` before running full bisect.
- **Scope Blast Sibling Sweep (`举一反三`)**: After fixing a root-cause pattern, query the repo (`arc idx search` / `arc idx ast`, excluding generated/vendor dirs) for the same bug shape, classify every match (`same bug` / `safe` / `unsure`), and report `checked N / fixed M / left K`.
- **5-Rung Runtime Evidence Ladder**: (1) source trace `file:line` -> (2) deterministic repro -> (3) runtime logs/DB/cache state -> (4) narrow build/test -> (5) real runtime/visual check (compile-only is NEVER proof for UI, native, or generated-artifact fixes).
- **Top Recurring Failure Patterns**:
  - *Stale verifier / tool cache*: Confirm reported paths exist in the current repo rather than deleted temp worktrees before acting.
  - *Generated / bundle rebuild drift*: Inspect built outputs (`dist`, app archives, generated files), not just source diffs.
  - *Guard lifetime race*: Trace auth/permission guards across cold launch, warm launch, deep link, and relaunch paths.
  - *Non-atomic user file replacement*: Write to a sibling temp file with a signal cleanup trap and atomically rename only when complete — never truncate existing user files in place.
  - *Subprocess pipe backpressure*: Drain stdout/stderr streams while running before `wait()`, and test with output exceeding typical pipe buffers.
  - *CLI dry-run vs executor predicate drift*: Share one predicate function for preview/dry-run/size calculations and actual execution.
  - *Snapshot rebuild dropping carried fields*: Audit rebuild/mapping paths so default-initialized fields are explicitly carried forward and unit-tested.

## 2. Conditional Diff & Architecture Audit Traps (`arc-audit` Deep/Risk Review)

- **Risk Tiers Follow Paths, Not Diff Size**: Changes touching CI workflows, release/signing, auth, billing, installers, privilege, or deletion sinks always require deep audit and explicit revert/verification evidence regardless of line count.
- **Duplicated Derivations**: Flag classification, ordering, threshold, count, or eligibility rules computed independently in two places (summary vs list, preview vs executor); require one shared pure function or constant.
- **Destructive Matcher Breadth**: Flag prefix wildcards, fallback regex, or display-name matching feeding delete/purge sinks; require exact IDs or canonical symlink-resolved paths enforced inside the deletion primitive itself.
- **Test Surface Fidelity**: Flag tests that pin helpers production never reaches, assert literal command strings instead of shipped entrypoints, or build inputs blind to transformed/untagged production shapes.
- **Never-Shipped Migrations**: Flag migration scaffolding or backward-compat carry-forward logic for keys/schemas that have never shipped in a published tag.
- **Dependency & Security PR Hygiene**: Diff full manifest files for bot reserialization artifacts (escaped CJK or reordered keys), verify actual build reachability before repeating scanner severity, and check `git log -S'<pin>'` before bumping a pinned dependency.
- **Deletion & Simplification Audit (`删除必审副作用`)**: When removing/consolidating code, configs, or rules, search whole-repo callers (including CI, docs, manifests, and dynamic lookups) before claiming dead code, classify the removal via the 3-bucket safe diet triage (`Bucket A` provably dead / `Bucket B` accidental complexity / `Bucket C` suspected business surface requiring Yellow-zone confirmation per `~/.agents/skills/arc-code/references/refactor-and-db.md` §6 & `~/.agents/skills/arc-audit/references/appsec-and-review.md` §4.3) and (`folded into X` / `redundant with Y` / `behavior removed`), and link it to authorized retirement or verified behavior preservation. State **business side effects, affected callers/users, compatibility impact, fallback path, and exact `涉及文件`**. A full-file merge selection, backup, low line count, test rewrite or path scope is insufficient evidence that existing business behavior may disappear.
