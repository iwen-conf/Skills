# Formal Verification, Model Derivation & Trace Conformance (`TLA+ / Quint / Linearizability`)

Dual-kernel formal assurance playbook for `arc-plan` + `arc-verify`: combine **Quint (`.qnt`)**, **native TLA+/PlusCal (`.tla` + `.cfg`)**, **enhanced R1–R22 Closure Models (`.closure.yaml`)**, and **Wing & Gong Linearizability** so specifications, generated tests, and real runtime traces form one closed verification loop.

## 1. Dual-Kernel Formal Stack & Tooling Matrix

| Layer | Spec Artifact | Checker Engine | What It Proves | Missing Tool Behavior |
|---|---|---|---|---|
| **Quint (AI-Friendly TLA+)** | `docs/01-系统设计/<domain>.qnt` | `quint verify --out-itf=...` (Apalache/simulator) | Type-checked data invariants, conservation math, temporal liveness, standard **ITF JSON counterexamples** | `BLOCKED` (`npm i -g @informalsystems/quint`) |
| **Native TLA+ / PlusCal** | `docs/01-系统设计/<domain>.tla` + `.cfg` | `tlc` (`TLA2TOOLS_JAR`) / `apalache-mc check` | Exhaustive explicit-state or symbolic SMT verification of `Init /\ [][Next]_vars /\ WF_vars(Next)` | `BLOCKED` (`brew install tlaps` / `apalache-mc`) |
| **Enhanced Business Closure** | `docs/01-系统设计/<domain>.closure.yaml` | `check_closure.py check` (zero-dep Python stdlib) | R1–R22: data `variables`, safe AST `guard`/`expr` invariants, R21 async/crash interleaving, R22 SCC livelock & `liveness` | Built-in (`export-tla` / `export-quint` / `export-story`) |
| **Language-Level Bounded Proof** | `#[kani::proof]`, `__CPROVER_`, `CrossHair` | `cargo kani`, `cbmc`, `crosshair check .` | Memory/arithmetic overflow, UB freedom, function-level SMT pre/post-conditions | `BLOCKED` with exact install command |
| **Concurrent Linearizability** | Concurrent op history JSON/JSONL | `arc verify formal linearizability` (pure Go) | Proves sequential linearization witness for `register`, `kv`, `cas-ledger` (non-negative + idempotency), `lock` | Built-in (`BLOCKED` if solver budget exceeded) |

## 2. Closed-Loop Workflow (`Spec -> Model Check -> Derive -> Run -> Trace Validate`)

1. **Author & Scaffold**:
   ```bash
   python3 ~/.agents/skills/arc-plan/scripts/docs_scaffold.py init --repo . --kind quint --title "<领域协议>" --domain <slug>
   python3 ~/.agents/skills/arc-plan/scripts/docs_scaffold.py init --repo . --kind tla   --title "<领域协议>" --domain <slug>
   python3 ~/.agents/skills/arc-plan/scripts/check_closure.py export-tla   docs/01-系统设计/<slug>.closure.yaml --out docs/01-系统设计/<slug>.tla
   python3 ~/.agents/skills/arc-plan/scripts/check_closure.py export-quint docs/01-系统设计/<slug>.closure.yaml --out docs/01-系统设计/<slug>.qnt
   ```
2. **Model Check & Persist Immutable Receipt**:
   ```bash
   arc verify formal check --repo . --format ai-md
   ```
   Persists revision-bound receipts into `formal_verify_runs` (linkable via `arc verify task-proof --graph formal --task formal/all`).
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
