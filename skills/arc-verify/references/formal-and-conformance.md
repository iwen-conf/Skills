# Formal Verification, Model Derivation & Trace Conformance (`TLA+ / Quint / Linearizability`)

Dual-kernel formal assurance playbook for `arc-plan` + `arc-verify`: combine **Quint (`.qnt`)**, **native TLA+/PlusCal (`.tla` + `.cfg`)**, **enhanced R1–R22 Closure Models (`.closure.yaml`)**, and **Wing & Gong Linearizability** so specifications, generated tests, and real runtime traces form one closed verification loop.

## 1. Dual-Kernel Formal Stack & Tooling Matrix

| Layer | Spec Artifact | Checker Engine | What It Proves | Missing Tool Behavior |
|---|---|---|---|---|
| **Native Z3 Key-Logic Proof (L3)** | `docs/01-系统设计/<domain>.smt2` | `z3 -smt2` (`arc verify formal check --tool z3`) | Refutation proofs (`assert (not Inv)` -> `unsat`) for billing, quota, rounding, RBAC/ABAC & CAS predicates across Go/TS/Py/Rust/C++ with parsed `(get-model)` counterexamples | `BLOCKED` (`brew install z3` or `bash scripts/install_verify_provers.sh`) |
| **Quint (AI-Friendly TLA+, L4)** | `docs/01-系统设计/<domain>.qnt` | `quint verify --out-itf=...` (Apalache/simulator) | Type-checked data invariants, conservation math, temporal liveness, standard **ITF JSON counterexamples** | `BLOCKED` (`vp install -g @informalsystems/quint`) |
| **Native TLA+ / PlusCal (L4)** | `docs/01-系统设计/<domain>.tla` + `.cfg` | `tlc` (`TLA2TOOLS_JAR`) / `apalache-mc check` | Exhaustive explicit-state or symbolic SMT verification of `Init /\ [][Next]_vars /\ WF_vars(Next)` | `BLOCKED` (`bash scripts/install_verify_provers.sh` / `apalache-mc`) |
| **Enhanced Business Closure (L4)** | `docs/01-系统设计/<domain>.closure.yaml` | `check_closure.py check` (zero-dep Python stdlib) | R1–R23: data `variables`, safe AST `guard`/`expr` invariants, R21 async/crash interleaving, R22 SCC livelock & `liveness`, R23 `tx_scopes` atomic Action folding | Built-in (`export-tla` / `export-quint` / `export-story`) |
| **API Transitive Closure & Completeness Gate** | `docs/01-系统设计/<domain>.api-closure.yaml` | `arc verify scan-closure` + `arc verify formal gate-closure` (pure Go AST + polyglot) | Fixed-point API call tree + SCC cycles (`R13`), per-layer DB/CAS + multi-hop FKs, `TxManager` atomic vs cross-tx splits (`R20`/`R21`), zero-omission `G1`–`G6` gate | Built-in (marks ambiguous dynamic dispatch `UNRESOLVED_DYNAMIC_EDGE`, never silent skip) |
| **Language-Level Bounded Proof (L3)** | `*.smt2`, `#[kani::proof]`, `__CPROVER_`, `CrossHair` | `z3`, `cargo kani`, `cbmc`, `crosshair check .` | Memory/arithmetic overflow, UB freedom, function-level SMT pre/post-conditions | `BLOCKED` with exact install command |
| **Concurrent Linearizability** | Concurrent op history JSON/JSONL | `arc verify formal linearizability` (pure Go) | Proves sequential linearization witness for `register`, `kv`, `cas-ledger` (non-negative + idempotency), `lock` | Built-in (`BLOCKED` if solver budget exceeded) |

## 2. Closed-Loop Workflow (`Spec -> Model Check -> Derive -> Run -> Trace Validate`)

1. **Extract Transitive API Closure & Author Spec**:
   ```bash
   arc verify scan-closure "POST /api/v1/orders/:id/pay" --repo . --domain <slug> --out docs/01-系统设计/<slug>.api-closure.yaml
   python3 ~/.agents/skills/arc-plan/scripts/docs_scaffold.py init --repo . --kind z3    --title "<关键逻辑证明>" --domain <slug>
   python3 ~/.agents/skills/arc-plan/scripts/docs_scaffold.py init --repo . --kind quint --title "<领域协议>" --domain <slug>
   python3 ~/.agents/skills/arc-plan/scripts/docs_scaffold.py init --repo . --kind tla   --title "<领域协议>" --domain <slug>
   python3 ~/.agents/skills/arc-plan/scripts/check_closure.py export-tla   docs/01-系统设计/<slug>.closure.yaml --out docs/01-系统设计/<slug>.tla
   python3 ~/.agents/skills/arc-plan/scripts/check_closure.py export-quint docs/01-系统设计/<slug>.closure.yaml --out docs/01-系统设计/<slug>.qnt
   ```
   - **State-Space Control (`tx_scopes` Atomic Aggregation)**: Fold deterministic multi-table mutations inside the same `TxManager` atomic closure into one `tx_scopes.<id>.atomic_transitions` step (exported as a single TLA+ `Tx_<Scope>` / Quint `action tx_<scope>` action), and expand separate interleaved steps **only** at `CrossTxSplits` (`POST_COMMIT_EVENT`, `OUTBOX_OR_MQ`, `CROSS_TX_CALL`, `ASYNC_GOROUTINE`, `EXTERNAL_RPC`) with `model_options: { interleave_internal: true, simulate_crash_mid_cascade: true }`.
2. **Model Check, Zero-Omission Completeness Gate & Immutable Receipt**:
   ```bash
   arc verify formal gate-closure --manifest docs/01-系统设计/<slug>.api-closure.yaml \
     --spec docs/01-系统设计/<slug>.closure.yaml [--story docs/07-测试质量/<slug>.story.yaml] --format ai-md
   arc verify formal check --repo . --format ai-md
   ```
   - `arc verify formal check` automatically invokes `gate-closure` whenever `--api-closure` is passed or a sibling `<slug>.api-closure.(yaml|yml|json)` exists next to `<slug>.(closure.yaml|qnt|tla)`, persisting receipts into `formal_verify_runs` (linkable via `arc verify task-proof --graph formal --task formal/all`).
   - **Mandatory `G1`–`G6` Completeness Checks (Zero Fake-Green)**:
     - `G1` (`UNCOVERED_LEAF_STATE`): every mutating/event-emitting leaf business node must be modeled or bound in `code_bindings.leaf_nodes` / `waivers`.
     - `G2` (`UNCOVERED_DB_MUTATION` / `UNCOVERED_CAS_TRANSITION`): every mutated table/lock/quota and concrete `WHERE status/version` CAS transition must exist in the formal spec.
     - `G3` (`UNCOVERED_ROLLBACK_BRANCH`): every mutating `TxScope` rollback/error exit must map to an `exception` transition, `race_policy`, or `tx_scopes.rollback_on`.
     - `G4` (`UNCOVERED_CROSS_TX_SPLIT` / `UNAGGREGATED_ATOMIC_TX`): every cross-tx / post-commit split must be modeled as a distinct interleaved event/action with `simulate_crash_mid_cascade: true` (`FAIL` if disabled), and multi-table atomic `TxManager` scopes under async mode must be grouped in `tx_scopes`.
     - `G5` (`UNCOVERED_CYCLE_TERMINATION`): every Tarjan SCC `CYCLE_BACK_EDGE` must declare `terminates_by` (`R13`) or temporal `liveness`/`eventually`.
     - `G6` (`UNRESOLVED_DYNAMIC_EDGE` / `UNBOUND_STORY_WORLD_FLAG`): every ambiguous multi-impl/dynamic dispatch must be explicitly closed via `code_bindings.resolved_dynamic_edges`, runtime `[ARC_STEP_EVIDENCE]` trace, or a non-empty `waivers` reason (and 100% of recursive `world_flags` bound when `--story` is supplied).
3. **Derive Executable Tests & 6D Storyline Skeleton**:
   ```bash
   arc verify formal derive --spec docs/01-系统设计/<slug>.closure.yaml \
     --out-story docs/07-测试质量/<slug>.story.yaml \
     --out-test internal/<slug>/<slug>_model_based_test.go --lang go
   ```
   Supports `--lang go` (`rapid`), `rust` (`proptest`), `typescript` (`fast-check`), and `python` (`hypothesis`).
4. **Validate Implementation Traces Against the Formal Spec**:
   ```bash
   arc verify formal validate-trace --spec docs/01-系统设计/<slug>.closure.yaml --story <story_id> --format ai-md
   arc verify formal validate-trace --spec trace.itf.json --trace-file runtime-evidence.jsonl --format ai-md
   ```
   - `FAIL`: real code jumped to a forbidden state, mutated an ignored event, or breached an invariant -> deliver repair packet to `arc-code`.
   - `SPECIFICATION_GAP`: real code executed an event or state absent from the formal model -> route to `arc-plan` before changing tests.
5. **Prove Concurrent History Linearizability**:
   ```bash
   arc verify formal linearizability --history ops.json --model cas-ledger --format ai-md
   ```
   Emit `{id, client_id, op, key, target_key, amount, idem_key, ok, balance_after, invoke_ns, return_ns}` from barrier-synchronized concurrent tests to detect double-spend, lost updates, stale reads, and mutual-exclusion breaches.

## 3. Implicit-Invariant Mining, Formal Proof & Counterexample Playbook (`find all implicit invariants, formally prove them or find counterexamples`)

Systematically extract undocumented assumptions hidden inside existing production code and settle every one with either a bounded/model proof or a reproducible counterexample:

1. **Mine Unwritten Assumptions Across 5 Code Surfaces (`arc idx` First)**:
   Query `arc idx skeleton`, `arc idx impact --prod-only`, `arc idx ast`, and `arc idx search --prod-only` to inventory implicit invariants (`INV-01 ... INV-N`, citing exact `file:line`):
   - **State & Lifecycle Guards**: Enum/`status` transitions, `WHERE status = ?` CAS guards, unreachable `default`/`match` branches, terminal finality, and paired lock/quota `acquires`/`releases` (`R16`).
   - **Conservation & Numeric Bounds**: Wallet/ledger/inventory/quota conservation (`available + frozen == total`, `balance >= 0`), minor-unit overflow/rounding bounds, and uniqueness/cardinality rules.
   - **Cross-Store & Derived-State Parity**: Denormalized counters/summaries vs source rows, soft-delete (`deleted_at IS NULL`) parity across queries/indexes, and DB commit vs outbox/cache/search consistency (`R21` mid-cascade crash).
   - **Temporal, Ordering & Concurrency**: Duplicate/out-of-order RPC/MQ/webhook arrival (`R17`/`R20`), retry idempotency, lease/TTL expiry vs in-flight writes, and linearizability under concurrent actors.
   - **Boundary & Security Preconditions**: Sorted/non-empty slice assumptions, index bounds, and tenant/ownership predicates silently assumed enforced by upstream callers (`~/.agents/skills/arc-audit/references/appsec-and-review.md` §2 Disproof Gate).
2. **Select the Exact Prover / Refuter Kernel**:
   - *Multi-step state, async, crash, or concurrency invariants* -> encode in `<domain>.closure.yaml` (`check_closure.py gate` with `interleave_internal: true`, `simulate_crash_mid_cascade: true`), Quint (`.qnt` -> `quint verify --out-itf=counterexample.itf.json`), Native TLA+ (`.tla` -> `tlc` / `apalache-mc`), and `arc verify formal linearizability`.
   - *Function, arithmetic, memory, or algebraic invariants* -> encode as bounded SMT/model proofs (`cargo kani`, `cbmc`, Python `crosshair check`) paired with high-iteration stateful/property falsification (`proptest`, `rapid`, `hypothesis`, `fast-check`).
3. **Strict 3-Verdict Closure Ledger (Zero Prose "Looks Safe")**:
   Every mined invariant must close with an auditable verdict:
   - **`PROVED` (bounded/model)**: Record the exact prover tool, state/unwind bounds, explicit environmental assumptions, and immutable `.arc/arc.db` `formal_verify_runs` receipt.
   - **`REFUTED` (counterexample)**: Emit the minimal executable trace (ITF JSON, TLC state trace, Z3 witness, concurrent history, or shrunk property seed) mapped to exact `file:line`, and split into **`FAIL` (real code bug: promote trace into a deterministic test via `arc verify formal derive` or pinned property seed and hand a repair packet to `arc-code`)** vs **`SPECIFICATION_GAP` (unmodeled precondition: confirm domain rule or tighten boundary validation)**.
   - **`BLOCKED` (missing prover)**: When external provers (`quint`, `tlc`, `apalache-mc`, `kani`, `cbmc`, `crosshair`) are absent — or on macOS where Rust/`cargo kani` compilation must run only on the authorized remote SSH host `192.168.0.60` — run built-in `check_closure.py`, `linearizability`, and property falsification locally, and report unexecuted formal proof obligations as `BLOCKED` with exact install/host instructions (never claim `"formally proved"` from code reading or random tests alone).

## 4. Anti-Fake-Green Discipline (`arc verify audit-tests` / `#34 test_quality_gate`)

Always executed at `TierP0` (`always_baseline`) across all detected languages (`Go`, `Rust`, `TypeScript`, `Python`, `Kotlin`, `Swift`, `ArkTS`):
- Fails immediately on **zero-assertion test functions**, **tautological assertions** (`assert True`, `expect(true).toBe(true)`, `assert!(true)`), **`.only()` focus leaks**, and **unconditional first-line `t.Skip()`**.
- Records `BLOCKED` if zero test files exist in the repository.
