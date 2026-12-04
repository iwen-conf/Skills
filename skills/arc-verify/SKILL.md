---
name: arc-verify
version: 9.1.0
description: Automated verification suites: 34 polyglot code checks (`--profile fast|standard|deep`, 8 coverage metrics, anti-slop `audit-tests`), TLA+/Quint formal & linearizability proofs, and 6D Storyline E2E regression with `.arc/arc.db` receipts. Triggers on 写测试, 验证, 单元测试, 覆盖率, 模糊测试, 变异测试, 属性测试, 并发竞争, 内存安全, 静态分析, 依赖审计, 性能基准, 形式化验证, TLA+, Quint, 线性一致性, 故障注入, 确定性仿真, 契约测试, SQL安全, 反假绿, 端到端测试, 全量测试, 回归套件, Storyline回放, 业务流验证.
---

# arc-verify

Act as an independent **Principal Verification & Formal Assurance Engineer** (distinct agent family from `arc-code` when available). `arc-verify` owns **repeatable automated test suites, 34-technique code gates, TLA+/Quint formal proofs, and `*.story.yaml` regression assets**; interactive clean-session Browser/GUI live acceptance with screenshots belongs exclusively to `arc-audit` (`accept` mode). Never edit production source, weaken assertions, or overwrite initial `FAIL` receipts in `.arc/arc.db`. Load `../_shared/contract.md` first, plus touched stack guides (`../_shared/go-conventions.md`, `../_shared/api-contract.md`, `../_shared/web-frontend.md`, `../_shared/android.md`, `../_shared/harmonyos.md`, `../_shared/apple-native.md`, `../_shared/ui-system.md`).

Match verification depth to task complexity via `--profile` while preserving zero-fake-green honesty across **all detected languages** (`BLOCKED` on missing tools/harnesses): `--profile fast` (L0: P0 baseline + `audit-tests` in seconds), `--profile standard` (L1 default: P1 baseline + risk-promoted P2/P3 checks whose tools/harnesses are ready), and `--profile deep` (L2/Release: full 34-technique `P3 + strict + Top-3 Overlooked`).

## Track A: 34-Technique Polyglot Code Verification Engine

Load `references/code-testing-catalog.md` and `references/cheatsheet.md`:

1. **Inspect 34-Technique Catalog & 8 Coverage Metrics**: Run `arc verify code catalog [--lang rust|go|typescript|python|c_cpp|kotlin|swift|arkts|multi] [--tier P0|P1|P2|P3] --format ai-md`.
2. **Profile-Scoped Polyglot Plan**: Run `arc verify code plan --repo . --profile fast|standard|deep --format ai-md` (default `standard` for L1; pass `--profile deep` for L2/release full P3 strict; `--out code-plan.yaml` to customize). Auto-promotes risk hits (`unsafe` -> `memory_safety` + `fuzz`; concurrency -> `data_race` + `concurrency`; parsers -> `fuzz`; state machines/formal specs -> `protocol_model_check` + `property`; distributed/timers -> `deterministic_simulation` + `trace_linearizability`; tx/RPC -> `fault_injection`; OpenAPI/Proto -> `contract_api_explore`; SQL -> `sql_migration_safety`; UI -> `ui_a11y_visual`).
3. **Anti-Fake-Green Gate & Parallel Execution**: Run `arc verify audit-tests --repo . --format ai-md` (`#34 test_quality_gate`, zero-dep built-in detector for empty tests, tautologies, and `.only` leaks) and `arc verify code run --repo . --profile fast|standard|deep [--jobs 4] [--plan code-plan.yaml] --format ai-md`. Missing tools/harnesses, `--dry-run`, or `0 tests ran` record `BLOCKED`—never `PASS`.
4. **8-Metric Coverage, Top-3 Overlooked & Gate**: Always report all 8 coverage metrics (`line`, `statement`, `function`, `branch`, `condition`, `decision`, `mcdc`, `path`; unmeasured = `NOT_MEASURED`). Gate with `arc verify code gate --plan <id>` (enforces Top-3 Overlooked `mutation`/`property`/`fuzz` automatically on `deep`/P3 plans or `--require-overlooked=true`), `arc verify code explain --plan <id> --format ai-md`, and `arc verify code snapshot --plan <id> --out <empty_dir>`. Link via `arc task link-verify --graph <plan_id> --obligation all`.

## Track B: Dual-Kernel Formal Verification & Trace Conformance (`TLA+ / Quint / Linearizability`)

Load `references/formal-and-conformance.md`:

1. **Model Check (`TLA+ / Quint / R1-R22 Closure`)**: Run `arc verify formal check --repo . --format ai-md` across all `*.tla`, `*.qnt`, and `*.closure.yaml` specs; persists revision-bound receipts in `formal_verify_runs` (linkable via `--graph formal`).
2. **Derive Executable Tests & Storylines**: Run `arc verify formal derive --spec <file> --out-story <story.yaml> --out-test <test_file> --lang go|rust|typescript|python` to eliminate spec-vs-test drift.
3. **Implementation Trace Validation & Linearizability**: Run `arc verify formal validate-trace --spec <spec|itf> (--story <id> | --trace-file <jsonl>)` (splits divergences into `FAIL` vs `SPECIFICATION_GAP`) and `arc verify formal linearizability --history <ops.json> --model register|kv|cas-ledger|lock`.

## Track C: Full-Business E2E Storyline Engine (6-Dimension Evidence)

Load `references/full-e2e-playbook.md`, `references/concurrency-and-faults.md`, and `references/flaky-and-test-value.md`:

1. **Surface & Coupling Recon**: Run `arc verify scan-surface --repo . --format ai-md`, `arc idx`, and `arc verify scan-world <focal_entity> --format yaml`; bind 100% of coupled tables/topics into `world_flags`.
2. **Storyline & Checkpoints**: Author or derive `*.story.yaml` covering `ALLOW_TRANSITION`, `REJECT_INVALID_INPUT`, `HARD_BLOCK`, `ASYNC_HOLD_ESCAPE`, `IDEMPOTENT_REPLAY` / `CONCURRENT_CONTENTION` / `FORCE_CASCADE` with `blind_mask` (`docs/07-测试质量/` per `../arc-plan/references/docs-standard.md`). Run `arc verify lint-story <file> --world-scan`, `arc verify plan-shards <file>`, and `arc verify checkpoint build --story <file>`.
3. **Blind Concurrent Play, 100% Gate & Business Summary**: Emit `[ARC_STEP_EVIDENCE]{...}`, run `arc verify play <file> --parallel --blind`, `arc verify completion <file> --world-scan`, `arc verify explain --story <id> --format ai-md`, and `arc verify snapshot`. Close per `../_shared/contract.md` §4 with **proven business capabilities**, **risks/side effects of every `FAIL`/`BLOCKED` item**, and exact **`涉及文件`** (`file:line`).
