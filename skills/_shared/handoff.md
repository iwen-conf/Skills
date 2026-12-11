# State Ledger, Code Intelligence (`arc idx`) & Wave Handoff Protocol

Connects `arc` (`0.6.0`), `arc prime`, `arc idx`, and `arc-wave` so **Claude Code**, **Codex**, **Grok Build**, **Gemini CLI**, **Pi**, and **Cursor** collaborate without static YAML ceremony, `.arc/artifacts/` archaeology, or blind full-file scanning.

## 1. One-Shot Bootstrap (`arc prime`) & Code Intelligence Ladder (`arc idx`)

```bash
arc prime --repo .          # alias: arc guide — live Git/index/.arc/arc.db status + exact positional command ladder
arc capabilities --json
arc idx doctor --format json
```
Rebuild once via `arc idx index --repo . --quiet` only if `healthy: false` or `index_stale: true`. Never invoke `ctags`, `zoekt`, or `ast-grep` directly when `arc` is healthy. All query/pattern/path targets below are **POSITIONAL** (never pass `--query`; run `arc idx <cmd> --help` for examples & sibling routing).

| Command | Purpose | When to Use |
|---|---|---|
| `arc idx skeleton <paths...> [--repo DIR] [--path SUB] [--all] [--format ai-md\|json]` | Public types, interfaces, structs, functions, `Scope > Method` chains, top-level `Imports`, SQL tables & line ranges **without bodies** (~80% token savings across Go/TS/TSX/Rust/Python/Kotlin/Swift/ArkTS) | First look at any module/directory before reading full source |
| `arc idx symbol <name> [--repo DIR] [--path SUB] [--kind K] [--lang L] [--exact]` | Exact symbol definitions & signatures | Jump directly to definition |
| `arc idx impact <entity> [--repo DIR] [--path SUB] [--prod-only] [--format ai-md\|json]` | Reverse coupling scan: SQL tables/FKs/status/amount cols, ORM models, HTTP routes, MQ topics & `world_flags` | Before schema/API edits, refactoring, or authoring `*.story.yaml` |
| `arc idx search '<query>' [--repo DIR] [--path SUB] [--prod-only] [--context 3]` | Authority-ranked search (`prod > contract > test > doc`) via Zoekt | Trace production callers, literals, error strings, SQL fragments |
| `arc idx ast --lang <L> '<pattern>' [paths...] [--repo DIR] [--path SUB]` | Structural AST match via ast-grep | Locate risky code shapes or exact call patterns |
| `arc idx files [pattern] [--repo DIR] [--path SUB] [--format plain\|json\|ai-md]` / `arc idx stats [--repo DIR] [--path SUB]` | Candidate file inventory & LOC breakdown (`--repo` targets another repo root; `--path` scopes to a subdir, file, or nested/sibling repo) | Architecture mapping & hotspot detection |
| `arc idx usage [--days 14] [--repo DIR] [--zero-hits] [--tail 20]` | Local usage telemetry (`~/.cache/ai-code-index/usage.jsonl`): calls, P50/P95 latency, engines, agents & zero-hit/error queries (including `exit=2` flag errors) | Review real query patterns & prioritize future `arc idx` optimizations |

- **Query Ladder**: `skeleton` -> `symbol --exact` -> `impact --prod-only` -> `search --prod-only` -> `ast`. Fallback only to `rg` / `fd` when doctor confirms an unavailable engine, index corruption survives an index repair, or the target is outside every repository; report the actual reason and `fallback:<tool>`. Zero hits -> relax exact -> case-insensitive -> substring -> report `not found (queries: ...)` with the searched branches/roots (never invent symbols/columns or generalize one branch's miss).
- **8-Row Impact Checklist** (mandatory before changing public signatures, schemas, DTOs, or contracts):
  1. Definition (`symbol`) | 2. Production callers (`search --prod-only` + `ast`) | 3. Constructors / writers / serializers | 4. Readers / deserializers / JSON tags | 5. API contract & client consumers | 6. DB schema / migrations / foreign keys (`impact`) | 7. Async events / queues / cron jobs (`impact`) | 8. Tests & storyline `world_flags`.

## 2. Real `arc` Task State Machine & CAS

`arc_tasks` transitions strictly follow optimistic concurrency (`--expected-version <N>`):

```text
draft -> ready -> running <-> verifying -> done
            ^        |           |          |
            +--- blocked <-------+     reopened -> ready / running
```

- Claim / start: `arc task transition --id <ID> --to running --expected-version <N>`
- Post-edit sync: `arc update --changed-only` and `arc change collect --task <ID>`
- Ready for independent check: `arc task transition --id <ID> --to verifying --expected-version <N+1>`
- Finalize: `arc index flush --repo .` -> `arc task complete --id <ID> --expected-version <N+2>`

Preserve the existing task's **目标 / 允许变化 / 必须保留 / 验收**, latest effective user decisions, exact authorized deletions and delivery stage alongside `write_scope`. Start `gate.sh` with `--scope <file>` and applicable `--require-check <family>`; check inherits these declarations. A contract change must follow effective user authorization and retain the original HEAD/hashes, failures and decision trail; never overwrite a baseline to hide scope drift. On handoff, put this compact intent summary, remaining requirements and the exact last failing command in the existing task document and `arc-wave handoff --note`; use `test_context` only for non-secret environment metadata. Private conversation retrieval can locate prior work, but cannot replace current Git/ledger facts.

## 3. Code + DB Wave Compilation (`arc-wave`)

Never ask an LLM to hand-compute pairwise-disjoint `plan-dag.yaml`:
1. **Wave 0 (Contract Freeze)**: Lock `openapi.yaml`, `*.proto`, and SQL migrations single-threaded; protect them with `gate.sh check --frozen <path>` during downstream coding waves.
2. **Derive Waves**: Run `arc-wave plan <anchor1> <anchor2> ...` to expand symbol/import/test `write_scope` from the live codebase and `.arc/arc.db`:
   - `>= 40%` file overlap -> coalesced into one task unit.
   - Partial overlap -> serialized provider-before-caller across consecutive waves; hub registries (`router.go`, `main.go`, `package.json`, `go.mod`) deferred to a thin wiring step.
   - `0%` overlap -> scheduled in parallel `git worktree` directories.
3. **Parallel Worktree Orchestration, Mid-Task Handoff & Peer-WIP Ingress**: Run `arc-wave handoff --task <ID> --agent <runtime> --scope '<path1,path2>'` (or `--scope @<scope_file>` reusing `gate.sh`'s scope file) `--note "..."` on exit, and `arc-wave status` on entry in the next agent. Omission grants an empty write scope; `dirty_files` is state evidence, never write permission. Read back the packet's HEAD, exact scope and remaining checks before handing it over, preserving an existing task's authorization without asking again. In **High-Planner / Parallel Grok Worktrees / High-Acceptor** campaigns:
   - (a) **Plan & Spawn**: High-capability planner runs `docs_scaffold.py check --repo . --strict-cards --task <NN>` + `arc-wave worktree spawn --repo . --campaign <slug> --from-task-dir <NN> --wave W1`, creating integration branch `arc/<slug>/integrate` and isolated per-leaf worktrees (`.arc/worktrees/<slug>/<TASK_ID>`) with pre-frozen `gate.sh start --delivery-ceiling edit_only`;
   - (b) **Parallel Grok Execution**: Multiple Grok instances run simultaneously in their assigned worktrees, following `Step 1..N` inside `write_scope`, flipping **only** their own leaf card to `[?]` (leaving shared `进度跟踪表.md` untouched for conflict-free merge) and running `gate.sh check` + `arc-wave handoff --scope @.arc/scope-<ID>.txt` (circuit-break to `[!]` on mismatch / 2–3 failed fixes);
   - (c) **Merge & Auto-Delete Leaf Worktrees/Branches**: High-capability model runs `arc-wave worktree merge --repo . --campaign <slug> --wave W1`, which verifies every worktree's scope, zero unauthorized deletes, and `gate.sh check` PASS receipt, merges all leaves `--no-ff` into `arc/<slug>/integrate`, aggregates `[?]` rows into `进度跟踪表.md`, archives gate reports, and **automatically deletes** merged clean leaf worktrees & `arc/<slug>/<TASK_ID>` branches (`cleanup` refuses to delete unmerged or dirty worktrees);
   - (d) **Holistic Audit & Closed-Loop Convergence**: After all waves merge and temporary leaf worktrees are deleted, high-capability model runs holistic `arc-audit(arch-ui + sec-cost)` + `arc-code` refinement on `arc/<slug>/integrate`, followed by the **`accept` (`arc-audit`) -> `verify` (`arc-verify` regression tests) -> `improve` (`arc-code`) -> re-`accept`** loop until a full `0 FAIL` pass promotes `[?] -> [x]` + `arc task complete`;
   - (e) **Land Into Target Branch & Zero-Residue Gate (`严禁残留`)**: Run `arc-wave worktree land --repo . --campaign <slug>` (alias `finish`) to merge `arc/<slug>/integrate` back into `base_branch` (`main` / feature branch) and delete `arc/<slug>/integrate`, followed by `arc-wave worktree check --repo .` (`0` stray worktrees, `0` unmerged/lingering `arc/*` branches; `gate.sh` and `push_summary.py --require-stage` hard-block commit/push if any residue remains).
   When entering a dirty worktree **without** a fresh handoff packet (or when `arc-wave status` reports `Peer-WIP`), inspect `git diff` before editing overlapping files so you never revert another Agent's recent fix; if files mutate mid-turn from a concurrent Agent, pause overlapping edits and confirm.

## 4. Unified TursoDB Ledger & Cross-Session Test Baseline (`arc testenv`)

All task state, verification/formal/storyline receipts, and registered test baselines live in one TursoDB ledger (`.arc/arc.db`, WAL-truncated on close, git-excluded via `.git/info/exclude` + `.arc/.gitignore`):

- **Bootstrap & Verify Baseline**: `arc testenv init --repo . --env <id> --kind isolated|sync --url <base_url> --db-engine turso --db-path <rel_db> [--seed-cmd "..."] [--require-table t1,t2]` — validates non-empty TursoDB via `PRAGMA quick_check` and required table row counts (rejects 0-byte empty DBs).
- **Persist Role Accounts & `0600` Credentials**: `arc testenv actor set --repo . --env <id> --id <actor> --role <role> --account <user> [--password ... | --password-stdin] [--login-url /api/login | --login-cmd "..."]` — stores non-secret metadata in `.arc/arc.db` and secrets exclusively in git-excluded `0600` `.arc/test-credentials.local.json` / `.arc/sessions.local.json`.
- **Register Seed Business Entities**: `arc testenv seed set --repo . --env <id> --key <key> --kind <kind> --entity-id <id> [--owner <actor>]`.
- **Inspect, Refresh Auth & Run**: `arc testenv status --repo . [--verify-db]`, `arc testenv login --repo . --actor <id>`, and `arc testenv exec --repo . [--actor <id>] -- <cmd...>` inject `ARC_TEST_*`, `ARC_ACTOR_*`, `ARC_SEED_*`, and `ARC_CURRENT_*` automatically.
- **Automatic Handoff Propagation**: `arc-wave status` prints `TestEnv:` readiness and `arc-wave handoff` embeds non-secret `test_context` (with `credential_ready` / `session_cached` booleans only—never plaintext secrets) into `.arc/handoff/<task>.json`, so `arc-verify` and clean-context `arc-audit` (`accept`) inherit the exact registered accounts and seeded TursoDB baseline.
