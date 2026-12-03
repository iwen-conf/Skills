# Refactoring, Zero-Downtime DB Migrations & Data-Layer Anti-Rot

On-demand engineering manual for `arc-code` whenever renaming/moving symbols, refactoring modules, evolving wire/DB/queue contracts, or writing SQL/ORM queries and migrations.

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
