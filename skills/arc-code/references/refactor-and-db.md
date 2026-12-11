# Refactoring, Zero-Downtime DB Migrations, 100x Performance & Safe Codebase Diet

On-demand engineering manual for `arc-code` whenever renaming/moving symbols, refactoring modules, evolving wire/DB/queue contracts, writing SQL/ORM queries and migrations, running extreme `100x` performance campaigns, or executing behavior-preserving codebase diets.

---

## 1. Behavior Baseline & 8-Surface Refactor Protocol

A refactor preserves observable behavior; intended behavior changes belong in a separate step with their own test.

1. **Green Baseline First**: Run tests covering the target area before the first edit. If baseline is red, repair or isolate the failing area first — never refactor over red tests.
2. **Characterization Tests**: Add tests locking current return values, error paths, edge cases, serialized JSON/wire shape, and side effects (DB rows, emitted events) before moving uncovered code.
3. **Full 8-Surface Impact Map (`../../_shared/handoff.md` §1)**: Trace Definition, Production Callers, Writers/Serializers, Readers/JSON tags, API/Client Contracts, DB Schema/FKs, Async Events/Jobs, and Tests/`world_flags` via `arc idx skeleton`, `arc idx impact --prod-only`, and `arc idx search --prod-only`. Mark reflection, string registries, templates, and raw SQL strings `dynamic — confirm at runtime` and cover with tests.
4. **Compilable Atomic Steps**: Never combine a structural move with a behavior change or unrelated reformatting. Prefer language tooling (`gopls rename`, `gofmt -r`, codemods) over tree-wide regex (`sed -i`). Every step compiles and passes affected tests; verify **zero remaining old-symbol references** before declaring done.

---

## 2. Expand -> Migrate -> Contract (3-Phase Compatibility)

Mandatory whenever evolving any shape read by another component: HTTP/RPC routes or DTO fields, DB tables/columns, MQ event schemas, cache keys, or exported shared-package signatures.

| Phase | Action | Required Exit Evidence |
|---|---|---|
| **1. Expand** | Add the new shape beside the old (nullable column, optional field, new endpoint/version, dual-read fallback). Existing consumers continue working unchanged. | Old and new tests both green |
| **2. Migrate** | Switch writers first -> run batched backfill (§3) -> switch readers. Dual-write or read-new-fallback-old during transition window. | Repo search shows zero old-path writers/readers outside compat shim; backfill counts match |
| **3. Contract** | Drop the old column/field/shim in a **separate change** after every internal and external consumer has moved. Dropping persisted data/columns requires explicit approval. | Zero old-path usage in repo + live traffic/metrics confirmation |

*Single-diff exception*: Allowed only when 100% of consumers live in the same repository, deploy atomically together, and no persisted data or external client depends on the old shape.

---

## 3. Zero-Downtime PostgreSQL DDL & Batched Keyset Backfills

1. **Immutable Applied Migrations**: Always add a new migration pair (`up` + `down`); **never edit an already-applied migration**. If irreversible without data loss, document an explicit forward-fix plan and obtain approval.
2. **Separate DDL from Data Backfills**: Never run large table data backfills inside schema migration transactions.
3. **PostgreSQL Non-Blocking Lock Rules**:
   - Create/drop indexes with `CREATE INDEX CONCURRENTLY` / `DROP INDEX CONCURRENTLY` **outside** a transaction block.
   - Add `NOT NULL` / `CHECK` / foreign-key constraints as **`NOT VALID`** first, then run `ALTER TABLE ... VALIDATE CONSTRAINT ...` (avoids long `ACCESS EXCLUSIVE` scans).
   - Always set a bounded `SET lock_timeout = '3s'` (or project SLA) before DDL; never let DDL queue behind long queries and stall the pool.
   - Changing column types or adding volatile defaults on large tables must go through **Expand -> Migrate -> Contract** (§2).
4. **Batched, Idempotent, Resumable Backfills**:
   - Paginate strictly by primary key **keyset** (`WHERE id > $last_id ORDER BY id LIMIT 1000`) — **strictly ban `OFFSET`** on large tables.
   - Make every batch **idempotent** (`WHERE new_col IS NULL` or deterministic upsert), persist a progress checkpoint outside the batch transaction, and throttle between batches on production-sized tables.
   - Verify before/after row counts plus checksum or sampled row comparisons; rehearse rollback (`down` migration / feature-flag revert / point-of-no-return) before deploying.
5. **Static & Plan Verification**: Configure `.sqlfluff` and `.squawk.toml` so `gate.sh check` enforces `lint(sql)` and migration lock safety (`require-concurrent-index-creation`, `require-lock-timeout`). Validate embedded ORM/app SQL via `EXPLAIN` (or PostgreSQL 16+ `EXPLAIN (GENERIC_PLAN)`) against the migrated test DB.

---

## 4. Data-Layer & State Anti-Rot Gates (`code-rot` Families D & E)

Apply on every SQL query, repository method, migration, or stateful transition:

| Gate | Rule (Write-Time Invariant) | Common Failure Mode to Block |
|---|---|---|
| **Soft-Delete Parity** | Decide hard vs soft delete per table; if soft (`deleted_at`), apply the same filter on **every** `SELECT`, `UPDATE`, `COUNT`, `JOIN`, and partial unique index (`WHERE deleted_at IS NULL`). | Ghost rows leaking into reports or blocking re-creation of unique email/slug |
| **Zero N+1 Queries** | Batch (`WHERE id = ANY($1)`) or `JOIN` related reads; never issue DB/RPC queries inside `for`/`range`/`map` loops; index hot `WHERE`/`ORDER BY` predicates before shipping. | Latency cliff under realistic page sizes |
| **Bounded List Queries** | Every list/search query enforces a hard `LIMIT` (and project-standard cursor or `page+page_size` bounds); keep one ORM vs raw-SQL strategy per table so PK generation never fights. | OOM or full-table scan when a caller omits `limit` |
| **Index-Friendly Filters** | Ban leading-wildcard `LIKE '%term%'` / `ILIKE` on hot tables without a trigram (`pg_trgm`) or full-text index; avoid querying hot JSONB paths (`->>`, `@>`) without extracted indexed columns or GIN indexes. | Sequential scans degrading production DB |
| **Empty List != Error** | Empty results for list, search, and dashboard queries return `200 OK` with `[]` — never map empty collections to `404`, `sql.ErrNoRows`, or error UI banners. Reserve `404` for single-resource lookup by ID. | False error alerts on fresh tenants or zero-match filters |
| **Zero Swallowed Errors** | Never discard errors (`_ = fn()`, `if err != nil {}`, `catch {}`, `except: pass`); handle, wrap with context (`fmt.Errorf("<op>: %w", err)`), or propagate. | Silent data corruption or partial writes |
| **Guarded Concurrent Writes** | Wrap multi-row invariants in explicit transactions; guard state transitions with `WHERE status = $expected` (or `SELECT ... FOR UPDATE` in canonical PK order) and assert `RowsAffected() == 1`. | Double-spend, lost update, or `40P01` deadlock |

---

## 5. Extreme Performance Campaign (`make this 100x faster` / 数量级提速剧本)

Order-of-magnitude speedups come from eliminating structural work, never blind micro-tuning of cold paths:

1. **Profile & Baseline First (`无基线不优化`)**: Capture reproducible baseline numbers on realistic data volume before editing (`go test -bench . -benchmem`, `criterion`/`divan`, `pytest-benchmark`, `vitest bench`, SQL `EXPLAIN (ANALYZE, BUFFERS)`, CPU/heap flamegraphs, P50/P99 latency, and RSS; emit `[ARC_CODE_METRIC]` where applicable). Identify the **Amdahl hotspot** — optimizing a 2% helper can never yield `10x–100x`.
2. **5-Rung Structural Leverage Order** (exhaust upper rungs before dropping lower):
   - **Rung 1 — I/O, Query & Round-Trip Elimination**: Collapse N+1 DB/RPC loops into single batched/`JOIN`/pipelined calls; replace `OFFSET` scans with indexed keyset cursors (§3) and covering/partial indexes; push filtering/aggregation to storage; cut chatty serialization and redundant copies.
   - **Rung 2 — Algorithmic & Data-Structure Order**: Reduce `O(N^2)` to `O(N log N)` / `O(N)` / `O(1)` using hash/tree/bitmap indexes, single-pass streaming, or incremental diffs instead of full recomputation.
   - **Rung 3 — Memory Layout, Zero-Copy & Allocation Diet**: Pre-size slices/maps (`make(..., 0, n)`), stream chunks instead of `ReadAll`, reuse buffers on proven hot paths, replace boxed dynamic `any`/reflection with contiguous concrete structs, and keep hot loops columnar/cache-friendly.
   - **Rung 4 — Bounded Parallelism & Work Deduplication**: Overlap independent I/O or shard CPU work via bounded pools (`errgroup.SetLimit`, bounded channels/semaphores, `singleflight` request coalescing — never unbounded goroutine or `Promise.all` fan-out).
   - **Rung 5 — Caching & Precomputation (Last, Explicit Invalidation)**: Add caching or materialized views only with a documented source-of-truth invalidation/TTL/stampede contract; never cache around broken queries or serve stale AuthZ/money/toggle state.
3. **Differential Equivalence & Honest Speedup Ledger**: Prove `fast_impl(x) == reference_impl(x)` across edge, error, AuthZ, and CAS paths via `#9 differential` + `#5 property` tests (`~/.agents/skills/arc-verify/references/code-testing-catalog.md`) and run `arc verify code run --technique benchmark,differential`. Report exact **`Before -> After` latency, throughput (`ops/s`), `allocs/op`, RSS, dataset size, and hardware**; if architecture or hardware caps the measured speedup below `100x` (e.g., `14.8x`), report the exact measured ratio and the structural ceiling honestly rather than exaggerating.

---

## 6. Behavior-Preserving Codebase Diet (`delete half the codebase without breaking anything` / 无损瘦身剧本)

Anchor on `~/.agents/skills/_shared/contract.md` §0: `"without breaking anything"` means **eliminating dead weight and accidental complexity while preserving 100% of live business capabilities, edge-case validation, user data/configs, and regression coverage**. Line reduction is a structural byproduct, never authority to retire a live user-visible feature.

1. **Whole-Repo 8-Surface Reachability & 3-Bucket Triage**: Map all 8 `arc idx` surfaces (`skeleton`, `impact --prod-only`, `search --prod-only`, `ast`, plus CLI/CI workflows, manifests, templates, and dynamic/reflection registries) and classify every deletion candidate before touching code:
   - **Bucket A — Provably Unreachable Dead Code**: Unreferenced functions/types/files, orphaned compat shims with zero callers across prod/CLI/CI/config, and never-shipped migrations or feature flags -> delete directly inside `write_scope`.
   - **Bucket B — Accidental Complexity & Wheel Reinvention**: `yagni` 1-implementation interfaces, ceremonial 1-line pass-through wrappers/getters, duplicated private helpers replaceable by stdlib (`slices`, `maps`, `cmp`, `strings`, `time`) or one shared `pkg/<topic>` primitive, and copy-pasted boilerplate collapsible into table-driven/data-driven logic -> consolidate directly inside `write_scope` without re-asking.
   - **Bucket C — Suspected Legacy External/Business Surface**: Old HTTP/RPC versions, CLI flags, persisted columns, webhook handlers, or sibling-end paths (`小说/小店`, `V1/V2`, `坐席/用户端`) whose external callers cannot be disproved locally -> **STOP and ask 1 plain-human Chinese Yellow-zone question** in colleague-level language (name the concrete feature/route/file, state what breaks if deleted, zero AI/bureaucratic jargon — see `../../arc-plan/references/task-granularity.md` §6) before retiring.
2. **Characterization Lock -> Atomic Prune -> Assertion Migration**:
   - Lock public/boundary behavior with characterization, snapshot, differential, or Storyline baselines **before** deleting code (§1).
   - Prune in compilable atomic slices; migrate valid assertions from deleted private helpers onto surviving public entrypoints (`arc verify audit-tests` blocks zero-assertion shells; delete only tests exclusive to Bucket A dead code or explicitly authorized Bucket C retirements).
   - Record exact authorized file removals via `gate.sh check --allow-delete <path>`, freeze retired legacy wrapper names via `gate.sh --forbid-pattern <regex>` so deleted shims cannot creep back, and report the **Deleted/Consolidated side-effect table + surviving capability runtime proof**.
