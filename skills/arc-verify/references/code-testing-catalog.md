# Code-Level Testing Catalog (34 Techniques & 8 Coverage Metrics)

`arc verify code` provides risk-driven, **full-stack polyglot** code-level verification (unit, coverage, fuzzing, mutation, property-based, concurrency, memory safety, static/security analysis, performance, formal/TLA+/Quint protocol verification, linearizability, deterministic simulation, fault injection, API contract exploration, SQL migration safety, UI A11y/visual, and built-in anti-slop test quality gating). Default mode is **`--max-tier P3 --strict=true`** across **all detected languages** in the repository.

## 1. Master 34-Technique Catalog (7 Structured Dimensions)

Every technique in `arc verify code catalog` defines: **(1) Applicable Languages**, **(2) Trigger & Risk-Promotion Signals**, **(3) Execution Tools**, **(4) Result Metrics**, **(5) Failure Criteria**, **(6) Report Formats**, and **(7) Evidence Storage** (`code_verify_results` table + `.arc/verify/code/<run_id>/<tech_id>/` hashed artifacts).

| # | ID | 技术名称 | English Name | Tier | Rust Flagship Tool | Multi-Lang Tools | Trigger / Risk-Promote Signals | Key Failure Criteria |
|---|---|---|---|---|---|---|---|---|
| 1 | `unit` | 单元测试 | Unit Testing | `P0` | `cargo test` | Go `go test`, TS `vitest`, Py `pytest`, C `ctest` | `always_baseline`, `has_tests` | `exit != 0` or `tests_failed > 0` |
| 2 | `integration` | 集成测试 | Integration Testing | `P0` | `cargo test --tests` | Go `go test`, TS `vitest`, Py `pytest`, C `ctest` | `has_multi_module`, `has_tests` | `exit != 0` or `tests_failed > 0` |
| 3 | `coverage` | 代码覆盖率分析 | Code Coverage | `P0` | `cargo-llvm-cov` | Go `go tool cover`, TS `vitest --coverage`, Py `pytest-cov` | `always_baseline`, `has_tests` | `exit != 0` or below coverage threshold |
| 4 | `fuzz` | 模糊测试 ★ | Fuzz Testing | `P1` | `cargo-fuzz` (Nightly) | Go `go test -fuzz`, Py `atheris`, TS `vp dlx @jazzer.js/core`, C `libFuzzer` | **Promote**: `has_parser_or_untrusted_io`, `has_unsafe_or_ffi` | `crashes > 0` or `exit != 0`; missing target = `BLOCKED` |
| 5 | `property` | 属性测试 ★ | Property-based Testing | `P1` | `proptest` | Go `rapid`, Py `hypothesis`, TS `vp test` (`fast-check`) | **Promote**: `has_codec_or_algebraic_logic`, `has_state_machine_or_protocol` | Counterexample breaks invariant (`tests_failed > 0`) |
| 6 | `mutation` | 变异测试 ★ | Mutation Testing | `P1` | `cargo-mutants` | Go `gremlins`, Py `mutmut`, TS `vp dlx @stryker-mutator/core` | **Promote**: `has_critical_core_logic` | `mutation_score_pct < 80%` or `exit != 0` |
| 7 | `regression` | 回归测试 | Regression Testing | `P0` | `cargo-nextest` (fallback `cargo test`) | Go `go test -count=1`, TS `vp test`, Py `pytest` | `always_baseline`, `has_tests` | `tests_failed > 0` or `exit != 0` |
| 8 | `snapshot` | 快照测试 | Snapshot Testing | `P1` | `insta` | Go golden, TS `vp test`, Py `syrupy` | `has_serialized_outputs` | Unapproved snapshot diff (`exit != 0`) |
| 9 | `differential` | 差分测试 | Differential Testing | `P1` | Custom differential harness | Go `TestDifferential*`, Py `pytest -k differential`, TS `vp test run -t differential` | **Promote**: `has_reference_or_dual_impl`; `has_codec_or_algebraic_logic` | Dual implementations diverge |
| 10 | `metamorphic` | 变形测试 | Metamorphic Testing | `P2` | `proptest` (metamorphic) | Go/Py/TS metamorphic harness | `has_numeric_or_search_transform`, `has_codec_or_algebraic_logic` | Input-output metamorphic relation violated |
| 11 | `boundary` | 边界值测试 | Boundary Value Testing | `P1` | `rstest` | Go table-driven, Py `parametrize`, TS `test.each` | `has_boundary_constraints`, `always_baseline` | Off-by-one / overflow / null boundary failure |
| 12 | `parameterized` | 参数化测试 | Parameterized Testing | `P1` | `rstest` | Go table-driven, Py `parametrize`, TS `it.each` | `has_table_or_matrix_inputs`, `has_tests` | Any input matrix case fails |
| 13 | `combinatorial` | 组合测试 | Combinatorial Testing | `P2` | Pairwise/t-wise generator | Go pairwise, Py `allpairspy`, TS pairwise | `has_feature_or_option_matrix`, `has_boundary_constraints` | Any factor combination conflicts or fails |
| 14 | `concurrency` | 并发测试 | Concurrency Testing | `P2` | `loom` | Go `-race -count=5`, Py/TS concurrent | **Promote**: `has_concurrency` | Deadlock, ordering violation, or race |
| 15 | `data_race` | 数据竞争检测 | Data Race Detection | `P2` | `ThreadSanitizer` (Nightly) | Go `-race`, C/C++ TSan, Swift `--sanitize=thread` | **Promote**: `has_concurrency` | `data_races > 0` (zero tolerance) |
| 16 | `memory_safety` | 内存安全测试 | Memory Safety Testing | `P2` | `Miri` (Nightly) + ASan | C/C++ ASan+UBSan, Go `checkptr=2`, Swift ASan | **Promote**: `has_unsafe_or_ffi` | `ub_errors > 0` (zero tolerance) |
| 17 | `benchmark` | 性能基准测试 | Benchmark Testing | `P3` | `criterion` / `divan` | Go `go test -bench`, Py `pytest-benchmark`, TS `vitest bench` | `has_hot_path_or_perf_budget`, `has_bench_harness` | `bench_regression_pct > 10%` or `exit != 0` |
| 18 | `stress` | 压力测试 | Stress Testing | `P3` | Custom stress harness | Go/Py/TS stress harness | `has_network_or_service_entrypoint`, `has_hot_path_or_perf_budget` | `crashes > 0` or unrecoverable degradation |
| 19 | `soak` | 稳定性测试 | Soak Testing | `P3` | Custom soak harness | Go/Py/TS soak harness | `has_network_or_service_entrypoint` | Memory/FD leak or `crashes > 0` |
| 20 | `static_analysis` | 静态分析 | Static Analysis | `P0` | `clippy` (`-D warnings`) | Go `golangci-lint`/`go vet`, TS `tsc --noEmit`, Py `ruff`, C `clang-tidy` | `always_baseline` | `warnings > 0` or `exit != 0` |
| 21 | `sast` | 安全代码扫描 | SAST | `P1` | `semgrep` / CodeQL | `semgrep`, Go `gosec`, Py `bandit`, CodeQL | **Promote**: `has_security_surface` | `high_vulns > 0` or `exit != 0` |
| 22 | `dependency_audit` | 依赖安全审计 | Dependency Auditing | `P0` | `cargo-audit` / `cargo-deny` | Go `govulncheck`, TS `npm audit`, Py `pip-audit` | `has_dependencies`, `always_baseline` | Known CVE or supply-chain/license policy fail |
| 23 | `formal_verification` | 形式化验证 | Formal Verification | `P3` | `Kani` / `Z3 (.smt2)` | Native **Z3 SMT-LIB2 (`*.smt2`, `arc verify formal check --tool z3`)** across Go/TS/Py/Rust/C++, C/C++ `cbmc`, Py `CrossHair` (Z3) | **Promote**: `has_formal_harness` (`*.smt2` / `#[kani::proof]`) | `proofs_failed > 0` or `sat` counterexample found |
| 24 | `model_based` | 模型测试 | Model-based Testing | `P3` | `proptest-state-machine` | Go `rapid` StateMachine, Py `hypothesis`, TS `fast-check` | `has_state_machine_or_protocol` | Real implementation diverges from state model |
| 25 | `doctest` | 文档测试 | Documentation Testing | `P1` | `cargo test --doc` | Go `Example*` tests, Py `--doctest-modules` | `has_public_api_or_docs` | Doc examples fail to compile or assert |
| 26 | `compatibility` | 兼容性测试 | Compatibility Testing | `P2` | `cargo check` / `cargo-hack` | Go cross-build, TS `tsc`, Py `tox`, Kotlin/Swift/ArkTS | `has_feature_or_option_matrix`, `has_cross_target_or_msrv` | Feature-matrix, MSRV, or target build fails |
| 27 | `protocol_model_check` | 协议与TLA+模型检查 | Protocol & TLA+ Model Checking | `P2` | `arc verify formal check` | `quint verify` (ITF), `tlc` / `apalache-mc`, `check_closure.py` (R1-R22) | **Promote**: `has_formal_spec`, `has_state_machine_or_protocol`, `has_distributed_or_consensus` | Invariant/liveness counterexample or missing spec (`BLOCKED`) |
| 28 | `trace_linearizability` | 轨迹一致性与线性化校核 | Trace Conformance & Linearizability | `P2` | `stateright` / `arc verify formal` | Go `porcupine` / built-in Wing-Gong solver, TS/Py trace validation | **Promote**: `has_distributed_or_consensus` | Non-linearizable history or trace divergence (`FAIL` / `SPECIFICATION_GAP`) |
| 29 | `deterministic_simulation` | 确定性并发与时钟仿真 | Deterministic Simulation Testing (DST) | `P2` | `turmoil` / `madsim` | Go `testing/synctest`, TS fake-timers DST, Py deterministic loop | **Promote**: `has_distributed_or_consensus`, `has_async_timer_or_retry` | Any simulation seed violates invariant or deadlocks |
| 30 | `fault_injection` | 故障注入与崩溃恢复验证 | Fault Injection & Crash Recovery | `P2` | `fail-rs` / crash harness | Go failpoints/toxiproxy, TS/Py mid-tx crash & outbox recovery | **Promote**: `has_persistence_or_tx`, `has_external_rpc_or_mq` | Partial failure leaves double-debit, orphan data, or unrecovered state |
| 31 | `contract_api_explore` | 契约兼容性与状态化API探索 | API Contract & Stateful Exploration | `P1` | `schemathesis` / `buf` / `oasdiff` | OpenAPI / Swagger / Protobuf breaking & stateful fuzz checks | **Promote**: `has_api_contract` | Unapproved breaking change or 5xx/schema violation |
| 32 | `sql_migration_safety` | 数据库迁移可逆与SQL安全 | SQL & Migration Safety Verification | `P1` | `squawk` / `sqlfluff` | PostgreSQL/MySQL DDL lock-hazard lint & Up/Down/Up reversibility | **Promote**: `has_sql_or_migration` | Locking DDL hazard, syntax error, or non-reversible migration |
| 33 | `ui_a11y_visual` | UI无障碍与视觉布局门禁 | UI Accessibility & Visual Layout Gate | `P1` | `playwright` + `@axe-core/playwright` | Kotlin Roborazzi/Compose, Swift XCUITest A11y, ArkTS `hvigorw ohosTest` | **Promote**: `has_ui_components` | Any WCAG A/AA violation, horizontal overflow, or overlap |
| 34 | `test_quality_gate` | 反假绿与测试含金量门禁 | Anti-Slop & Test Quality Gate | `P0` | `arc verify audit-tests` (built-in) | Zero-dep multi-lang scanner (Go/Rust/TS/Py/Kotlin/Swift/ArkTS) | `always_baseline`, `has_tests` | Zero-assertion test, tautology (`assert True`), `.only`, or blanket skip |

★ = Top-3 most commonly overlooked techniques (`mutation`, `property`, `fuzz`).

---

## 2. Eight Code Coverage Metrics (`CoverageBreakdown`)

Never collapse coverage into a single unlabeled percentage. `arc verify code` tracks all 8 metrics separately and marks unmeasured dimensions explicitly as `NOT_MEASURED` inside `unsupported_metrics`:

| Metric ID | English Name | 中文名称 | What It Measures | Rust Support (`cargo-llvm-cov`) |
|---|---|---|---|---|
| `line` | Line Coverage | 行覆盖率 | Executable source lines hit at least once | Stable (`lines.percent`) |
| `statement` | Statement Coverage | 语句覆盖率 | Syntactic statements / LLVM regions executed | Stable approximation (`regions.percent`) |
| `function` | Function Coverage | 函数覆盖率 | Defined functions/methods invoked | Stable (`functions.percent`) |
| `branch` | Branch Coverage | 分支覆盖率 | True/false & match control-flow outcomes | Nightly (`cargo +nightly llvm-cov --branch`) |
| `condition` | Condition Coverage | 条件覆盖率 | Atomic boolean sub-expressions hit T/F | Nightly `--branch` / `--mcdc` + property tests |
| `decision` | Decision Coverage | 决策覆盖率 | Overall `if`/`while`/`match` predicate outcomes | Nightly `--branch` |
| `mcdc` | MC/DC Coverage | 修正条件/判定覆盖率 | Each atomic condition independently toggles outcome | Nightly (`-C instrument-coverage=mcdc`) |
| `path` | Path Coverage | 路径覆盖率 | Distinct end-to-end execution paths traversed | Approximated via `proptest` / `kani` symbolic paths |

---

## 3. L1–L4 Verification Pyramid, Four-Stage Rollout & Risk Promotion

- **L1 常规覆盖 (`P0`)**: `#1 unit`, `#2 integration`, `#34 test_quality_gate` (`arc verify audit-tests`).
- **L2 广泛使用 (`P1`)**: `#4 fuzz`, `#5 property`, `#9 differential` (plus `#6 mutation`; TS unified on `vp test` / `vp dlx`).
- **L3 针对关键逻辑 (`#23 formal_verification`)**: Native **Z3 SMT-LIB2 (`*.smt2`, `arc verify formal check --tool z3`)** for billing, quota, RBAC/ABAC & CAS boolean/arithmetic proofs across Go/TS/Py/Rust/C++, alongside `Kani`, `CBMC`, and `CrossHair`.
- **L4 针对关键架构和状态模型 (`#27 protocol_model_check`)**: **TLA+ + TLC** (`tlc` / `TLA2TOOLS_JAR`), `Apalache`, `Quint` (`.qnt`), `.closure.yaml` (`gate-closure`), and `linearizability` (install local `z3` + `tlc` via `bash scripts/install_verify_provers.sh`).

1. **P0 (Essential Baseline)**: `unit`, `integration`, `regression`, `coverage`, `static_analysis`, `dependency_audit`, `test_quality_gate`.
2. **P1 (Deep Defect Discovery & Contracts)**: `property`, `fuzz`, `differential`, `mutation`, `boundary`, `parameterized`, `snapshot`, `sast`, `doctest`, `contract_api_explore`, `sql_migration_safety`, `ui_a11y_visual`.
3. **P2 (Formal, Concurrency, Simulation & Fault Tolerance)**: `concurrency`, `data_race`, `memory_safety`, `metamorphic`, `combinatorial`, `compatibility`, `protocol_model_check`, `trace_linearizability`, `deterministic_simulation`, `fault_injection`.
4. **P3 (Full-Spectrum Aggressive Default)**: `benchmark`, `stress`, `soak`, `model_based`, `formal_verification` (CLI defaults to `--max-tier P3 --strict=true` across all detected repo languages).

**Automatic Risk Promotion**: Even when running at `--max-tier P0`, `arc verify code plan` scans real code lines (`File:Line`) and forcibly promotes matching high-risk checks to `REQUIRED` (`EffectivePriority: P0`):
- `unsafe` / FFI detected (`has_unsafe_or_ffi`) -> promotes `memory_safety` (Miri/ASan) & `fuzz`
- Locks/atomics/spawns (`has_concurrency`) -> promotes `data_race` (TSan/Go `-race`) & `concurrency` (`loom`)
- Untrusted input parsers (`has_parser_or_untrusted_io`) -> promotes `fuzz`
- Codecs / dual-impl / state machines (`has_reference_or_dual_impl`, `has_codec_or_algebraic_logic`, `has_state_machine_or_protocol`) -> promotes `differential` & `property`
- Auth / crypto / SQL / exec surfaces (`has_security_surface`) -> promotes `sast`
- Existing `*.smt2`, `#[kani::proof]`, or formal contracts (`has_formal_harness`) -> promotes `formal_verification`

---

## 4. Top-3 Most Overlooked Techniques (Deep Focus)

1. **Mutation Testing (`cargo-mutants` / `gremlins` / `stryker`)**: Exposes tests with 100% line coverage that fail to assert behavior by inverting conditions, mutating operators, or dropping return values.
   ```bash
   cargo mutants --in-place=false --output "$ARC_CODE_ARTIFACT_DIR"
   ```
2. **Property-based Testing (`proptest` / `rapid` / `hypothesis` / `fast-check`)**: Replaces brittle hand-picked constants with universally quantified invariants (`decode(encode(x)) == x`, ledger conservation, idempotency, ordering) plus automatic counterexample shrinking.
   ```bash
   cargo test --workspace -- proptest
   ```
3. **Fuzz Testing (`cargo-fuzz` / `go test -fuzz` / `libFuzzer`)**: Continuously mutates byte streams against parsers, decoders, serialization, and untrusted boundaries to uncover panics, OOMs, and UB.
   ```bash
   cargo +nightly fuzz run fuzz_target_1 -- -max_total_time=30
   ```

---

## 5. Custom Harness Protocol (`[ARC_CODE_METRIC]`)

Custom stress, soak, differential, metamorphic, or benchmark harnesses can emit a single-line JSON prefixed with `[ARC_CODE_METRIC]` so `arc verify code run` stores deterministic metrics alongside native tool parsing:

```text
[ARC_CODE_METRIC]{"tests_passed":120,"tests_failed":0,"mutants_caught":45,"mutants_missed":3,"mutation_score_pct":93.8,"bench_regression_pct":1.2,"rss_growth_pct":0.4}
```

Uninstalled tools, missing test harnesses, `--dry-run`, or `0 tests ran` always record `BLOCKED` with the missing prerequisite and install hint—never `PASS`. All historical `FAIL` receipts in `code_verify_results` remain immutable.

---

## 6. Historical Bug-to-Property Mining Playbook (`turn every bug we've ever fixed into a property test`)

Turn past fixes from brittle single-input regressions into universal invariant nets across the entire input and action space:

1. **Mine Real Bug Provenance (Zero Invented History)**:
   - Extract real fix commits via `git log --no-merges --grep='fix\|bug\|regress\|panic\|race\|overflow\|cve\|修复\|报错\|回归' -i --oneline`, inspect `.arc/arc.db` historical `FAIL` receipts and `.arc/artifacts/` red records, and collect existing `TestBug*` / point-regression tests.
   - Read `git show <sha>` to extract `(broken input space, violated invariant, root-cause mechanism)` at `file:line`, then resolve the live symbol via `arc idx symbol` / `arc idx search --prod-only` (follow moved capabilities to their current public entrypoint; skip only features explicitly retired with authorization).
2. **Lift Point Fixes to Universal Property Families (`单点复现 -> 全域不变量`)**:

| Historical Bug Archetype | Universal Property Law to Encode | Polyglot Harness (`#5 property` / `#24 model_based`) |
|---|---|---|
| Parser, codec, UTF-8, escaping, boundary slice/index panic | **Round-Trip & Total-Function Safety**: `decode(encode(x)) == x`; arbitrary/malformed inputs return typed errors with zero panic/UB/OOM | `proptest`, `rapid`, `hypothesis`, `fast-check` |
| Money, fee split, tax/rounding, inventory, quota, keyset pagination | **Conservation & Monotonicity**: `sum(parts) == total`, `balance >= 0`, cursor pages cover the exact set with zero duplicates or gaps | `proptest`, `rapid`, `hypothesis`, `fast-check` |
| Duplicate webhook/MQ, retry loop, outbox replay, cache refresh | **Idempotency & Commutativity**: `f(f(s, e), e) == f(s, e)`; valid reorderings/replays converge to identical persisted state | Stateful/sequence generators + TursoDB shard |
| Fast-path optimization (`100x faster`), SQL rewrite, refactored rule | **Differential & Metamorphic Oracle**: `fast_path(x) == reference_model(x)`; tightening filter predicates strictly subsets output | `#9 differential` + `#10 metamorphic` + `#5 property` |
| Multi-step status race, lock/lease expiry, AuthZ/tenant boundary | **Stateful Action-Sequence Machine**: random command sequences preserve state invariants & cross-tenant isolation at every step | `proptest-state-machine`, `rapid.StateMachine`, `RuleBasedStateMachine`, `fc.commands` |

3. **Deterministic Seed Pinning, Anti-Mirror Gate & New-Bug Escalation**:
   - **Pin every original historical bug input as a deterministic seed** (explicit regression corpus/table executed alongside random generation) so CI deterministically replays 100% of past bugs before shrinking random inputs.
   - Audit every generated property against `~/.agents/skills/arc-verify/references/flaky-and-test-value.md` §3 (oracle must be an independent invariant/reference model — never calling the function under test against itself) and run `arc verify audit-tests` + `arc verify code run --repo . --technique property --format ai-md`.
   - **Strict `arc-verify` Ownership Boundary**: If property shrinking uncovers a **new live defect in production code**, preserve the `FAIL` receipt and minimal shrunk counterexample in `.arc/arc.db` and deliver a scoped repair packet to `arc-code` — never narrow/clamp generators around broken inputs or edit production source inside `arc-verify`.
