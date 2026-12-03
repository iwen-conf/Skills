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

## 3. Anti-Fake-Green Discipline (`arc verify audit-tests` / `#34 test_quality_gate`)

Always executed at `TierP0` (`always_baseline`) across all detected languages (`Go`, `Rust`, `TypeScript`, `Python`, `Kotlin`, `Swift`, `ArkTS`):
- Fails immediately on **zero-assertion test functions**, **tautological assertions** (`assert True`, `expect(true).toBe(true)`, `assert!(true)`), **`.only()` focus leaks**, and **unconditional first-line `t.Skip()`**.
- Records `BLOCKED` if zero test files exist in the repository.
