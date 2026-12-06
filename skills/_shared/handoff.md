# State Ledger, Code Intelligence (`arc idx`) & Wave Handoff Protocol

Connects `arc` (`0.6.0`), `arc idx`, and `arc-wave` so **Claude Code**, **Codex**, **Grok Build**, **Gemini CLI**, and **Cursor** collaborate without static YAML ceremony or blind full-file scanning.

## 1. Code Intelligence Preflight & Query Ladder (`arc idx`)

```bash
arc capabilities --json
arc idx doctor --format json
```
Rebuild once via `arc idx index --quiet` only if `healthy: false` or `index_stale: true`. Never invoke `ctags`, `zoekt`, or `ast-grep` directly when `arc` is healthy.

| Command | Purpose | When to Use |
|---|---|---|
| `arc idx skeleton <paths...> [--all] [--format ai-md\|json]` | Public types, interfaces, structs, functions, `Scope > Method` chains, top-level `Imports`, SQL tables & line ranges **without bodies** (~80% token savings across Go/TS/TSX/Rust/Python/Kotlin/Swift/ArkTS) | First look at any module/directory before reading full source |
| `arc idx symbol <name> [--kind K] [--lang L] [--exact]` | Exact symbol definitions & signatures | Jump directly to definition |
| `arc idx impact <entity> [--prod-only] [--format ai-md\|json]` | Reverse coupling scan: SQL tables/FKs/status/amount cols, ORM models, HTTP routes, MQ topics & `world_flags` | Before schema/API edits, refactoring, or authoring `*.story.yaml` |
| `arc idx search '<query>' [--prod-only] [--context 3]` | Authority-ranked search (`prod > contract > test > doc`) via Zoekt | Trace production callers, literals, error strings, SQL fragments |
| `arc idx ast --lang <L> '<pattern>' [paths...]` | Structural AST match via ast-grep | Locate risky code shapes or exact call patterns |
| `arc idx files [pattern]` / `arc idx stats` | Candidate file inventory & LOC breakdown | Architecture mapping & hotspot detection |
| `arc idx usage [--days 14] [--zero-hits] [--tail 20]` | Local usage telemetry (`~/.cache/ai-code-index/usage.jsonl`): calls, P50/P95 latency, engines, agents & zero-hit/error queries | Review real query patterns & prioritize future `arc idx` optimizations |

- **Query Ladder**: `skeleton` -> `symbol --exact` -> `impact --prod-only` -> `search --prod-only` -> `ast` -> host fallback (`rg`/`grep` **only** if `arc` fails after 1 repair; label `fallback:<tool>`). Zero hits -> relax exact -> case-insensitive -> substring -> report `not found (queries: ...)` (never invent symbols/columns).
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

## 3. Code + DB Wave Compilation (`arc-wave`)

Never ask an LLM to hand-compute pairwise-disjoint `plan-dag.yaml`:
1. **Wave 0 (Contract Freeze)**: Lock `openapi.yaml`, `*.proto`, and SQL migrations single-threaded; protect them with `gate.sh check --frozen <path>` during downstream coding waves.
2. **Derive Waves**: Run `arc-wave plan <anchor1> <anchor2> ...` to expand symbol/import/test `write_scope` from the live codebase and `.arc/arc.db`:
   - `>= 40%` file overlap -> coalesced into one task unit.
   - Partial overlap -> serialized provider-before-caller across consecutive waves; hub registries (`router.go`, `main.go`, `package.json`, `go.mod`) deferred to a thin wiring step.
   - `0%` overlap -> scheduled in parallel `git worktree` directories.
3. **Mid-Task Agent Switch**: Run `arc-wave handoff --task <ID> --agent <runtime> --note "..."` on exit, and `arc-wave status` on entry in the next agent.
