---
name: arc-verify
metadata:
  version: 9.8.0
description: "34-check polyglot verification (--profile fast|standard|deep, audit-tests, property test), implicit invariants TLA+/Quint proofs & counterexamples, and 6D Storyline E2E in .arc/arc.db. Triggers: 写测试, 覆盖率, 历史Bug转属性测试, 隐式不变量, 形式化验证, 反例搜索, 端到端回归."
---

# arc-verify

Independent **Principal Verification & Formal Assurance Engineer** (prefer a distinct agent family from `arc-code`). Start with `arc prime --repo .` and `../_shared/contract.md` §00. Load touched `_shared` stack guides on demand.

## Core Red Lines & `--profile` Matrix

- **Ownership**: Own automated test suites, 34-technique code gates, TLA+/Quint formal proofs, and `*.story.yaml` E2E assets in `.arc/arc.db` (zero legacy `story.db`). Inherit `arc testenv` baselines, `0600` credentials, and seeds (`ARC_TEST_*` / `ARC_ACTOR_*` / `ARC_SEED_*` / `ARC_SHARD_DB`, redacted in logs). Interactive Browser/GUI live acceptance belongs to `arc-audit(accept)`.
- **Anti-Fake-Green**: Never edit production source, weaken assertions, reset live ledgers/seeds to turn failures green, or overwrite initial `FAIL` receipts. Missing tools/harnesses, `--dry-run`, or `0 tests ran` record `BLOCKED` (never `PASS`). Pure prose/doc diffs mark code checks `NOT_APPLICABLE`.
- **Profile Matrix**:
  - `--profile fast` (L0): P0 baseline + `audit-tests` in seconds.
  - `--profile standard` (L1 default): P1 baseline + ready risk-promoted P2/P3 checks.
  - `--profile deep` (L2/Release): full 34-technique P3 + strict + Top-3 Overlooked (`mutation`/`property`/`fuzz`).
- **Convergence Loop Role**: In post-merge `accept -> verify -> code -> accept`, immobilize every acceptance defect as a failing regression/property/`*.story.yaml` test before `arc-code` repairs it, then re-run `--profile standard|deep` + `audit-tests`.

## Track A: 34-Technique Polyglot Code Verification

Load `references/code-testing-catalog.md` and `references/cheatsheet.md` for full flags:
1. **Plan & Risk Auto-Promotion**: `arc verify code catalog` -> `arc verify code plan --repo . --profile fast|standard|deep --format ai-md` (auto-promotes `unsafe`, concurrency, parsers, state machines, SQL, OpenAPI/Proto, UI).
2. **Audit & Execute**: `arc verify audit-tests --repo . --format ai-md` (`#34` anti-fake-green detector) + `arc verify code run --repo . --profile fast|standard|deep --format ai-md`.
3. **8-Metric Coverage & Gate**: Report all 8 coverage metrics (`line`..`path`; unmeasured = `NOT_MEASURED`), gate with `arc verify code gate` / `explain` / `snapshot`, and link via `arc task link-verify`.
4. **Historical Bug-to-Property (`references/code-testing-catalog.md` §6)**: Mine `git log`, `.arc/arc.db` `FAIL` receipts, and `.arc/artifacts/` red logs; lift point bugs into seed-pinned property/state-machine tests and hand live counterexamples to `arc-code`.

## Track B: Dual-Kernel Formal Verification & Conformance

Load `references/formal-and-conformance.md` and `references/cheatsheet.md`:
1. **API Closure & Model Check**: Extract transitive business/DB/CAS/`TxManager` closure with `arc verify scan-closure <api...> --out docs/01-系统设计/<domain>.api-closure.yaml`, then run `arc verify formal check --repo .` and `arc verify formal gate-closure --manifest <file> --spec <spec>` (blocks uncovered leaf/DB/rollback/cross-tx/dynamic edges as `SPECIFICATION_GAP`/`FAIL`).
2. **Derive & Validate**: `arc verify formal derive` (emit executable tests + storylines), `validate-trace` (`FAIL` vs `SPECIFICATION_GAP`), and `linearizability`.
3. **Implicit Invariants (`references/formal-and-conformance.md` §3)**: Mine unwritten state/CAS, conservation, soft-delete, ordering/idempotency, and boundary invariants via `arc idx`; close each as `PROVED`, `REFUTED` (promoted counterexample), or `BLOCKED`.

## Track C: Full-Business E2E Storyline Engine (6D Evidence)

Load `references/full-e2e-playbook.md`, `references/concurrency-and-faults.md`, `references/flaky-and-test-value.md`, and `references/cheatsheet.md`:
1. **Surface & World Coupling**: `arc verify scan-surface`, `arc verify scan-closure`, `arc idx`, and `arc verify scan-world <entity> --recursive` to bind 100% of coupled tables/topics into `world_flags`.
2. **Checkpoints & Blind Play**: Author `*.story.yaml` (`engine: turso`, `require_tables`, `blind_mask`), run `lint-story` -> `plan-shards` -> `checkpoint build` -> `play --parallel --blind` -> `completion --world-scan` -> `explain` / `snapshot`.
3. **Summary**: Close per `../_shared/contract.md` §4 with proven capabilities, risks of every `FAIL`/`BLOCKED` item, and exact `涉及文件` (`file:line`).
