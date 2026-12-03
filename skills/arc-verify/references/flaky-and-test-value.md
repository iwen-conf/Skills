# Flaky Test Isolation, Release GO/NO-GO & Test-Value Discipline

On-demand verification standards for `arc-verify` to prevent false greens, retry-masked concurrency bugs, and zero-value mirror tests.

---

## 1. Flaky Test Isolation & Quarantine Protocol (`绝不重试刷绿`)

Strictly ban `retry until green`, blanket retry wrappers, inflated `sleep`/timeouts, deleting failing tests, or treating "CI no longer runs it" as `PASS`.

1. **Preserve First Failure**: Keep the initial `FAIL` receipt and every rerun record (candidate SHA, tool versions, environment, seed, and data diff).
2. **Bounded Classification (`<= 3` Runs)**: Execute at most 3 controlled reruns on the **same candidate/config** with independently verified clean initial state (reconstruct side effects before each replay; unknown state -> `BLOCKED`). Mixed outcomes under identical conditions -> verdict `FLAKY`.
3. **Single-Factor Stress Reproduction (`<= 50` Runs)**: Run up to 50 bounded iterations (stopping once 3 failures are captured), varying **one factor at a time**: parallelism, CPU load, test execution order, RNG seed, or `-race`/TSan. If not reproduced in 50 runs, verdict stays `FLAKY` from history (never silently promoted to `PASS`).
4. **Parent-Commit Placebo Control**: Run the same reproducer against a known-good parent commit to separate **product race**, **test defect**, and **environment instability**. Control runs are diagnostic only — they never settle a business claim.
5. **Fix & Proof Threshold**:
   - *Confirmed test defect* (sleep/wall-clock coupling, order dependence, shared port/DB fixture, unseeded randomness, missing async completion oracle, leaked goroutine/timer): fix the test in `arc-verify` and prove stability with **zero failures across `>= 2x` the iterations that reproduced it (minimum `20` consecutive clean runs)**.
   - *Confirmed product race / defect*: retain `FAIL` receipt and deliver a scoped repair packet to `arc-code`.
6. **Quarantine Policy**: Quarantining a flaky test requires explicit user approval recording owner, root-cause hypothesis, repair condition, and lost coverage. A quarantined required claim remains `FLAKY` or `NOT_RUN` and **continues blocking release** until fixed or covered by a formal risk waiver.

---

## 2. Release GO/NO-GO & Waiver Contract

- **Fixed Required Claim Set**: Derive required claims from change impact before running tests; never shrink the set after a failure without a contract/scope change.
- **Strict GO Gate**: Release is **`GO`** only when **100% of required claims** are `PASS` and all project gates pass. Any required `FAIL`, `BLOCKED`, `NOT_RUN`, or `FLAKY` claim forces **`NO-GO`** — high unit-test counts, coverage percentages, or passing low-risk tests never offset a failing required claim.
- **Waiver Boundaries**: Waivers belong strictly to the human risk owner (agents **never** self-approve waivers), must be time-bounded with compensating controls and detection/rollback triggers, and stay separate from the immutable original verdict. **Money, data-integrity, and authorization invariants cannot be waived by an availability error budget.**

---

## 3. Test Value & Anti-Mirror Audit (`有效测试三问`)

A test earns its place only by failing on a realistic defect in a business expectation. Every test must answer all three questions:
1. **Which business rule?** (rule ID, contract section, requirement, or bug report)
2. **Where does the expected value come from?** (contract, hand-derived literal, independent model/reconciliation — **never** the code under test or its current output)
3. **Which realistic defect breaks which assertion?** (e.g., removing idempotency key check -> second debit row written -> `count == 1` fails)

### Zero-Value Mirror Patterns to Reject or Replace

| Anti-Pattern | Why It Proves Nothing | Required Replacement |
|---|---|---|
| Expected value computed by calling the same formula/helper under test | Shares the exact same bug | Independent literal or contract-derived oracle |
| Snapshot/golden files auto-updated (`-u`) whenever output shifts | Asserts "whatever code happens to output now" | Assert contracted fields; review every snapshot diff as behavior change |
| Mocking the unit under test, or mocking the DB/broker whose isolation semantics are claimed | Tests the mock, not persistence/transactions | Real migrated test DB/shard (`checkpoint`), else `BLOCKED` |
| Asserting mock call counts/order instead of observable outcomes | Breaks on valid refactor; passes on wrong result | Assert response, persisted DB state, emitted event, and absence of forbidden effects |
| Status-code-only (`200 OK`), `is not None`, or assertion-less smoke tests | Executes code without verifying invariants | Verify identity, exact minor-unit values, state transitions, and side effects |
| Testing unreachable private helpers instead of public/boundary entry points | Misses router/middleware/DI wiring bugs | Test through controller, usecase `Contract`, consumer, or UI component |
| Bare `toThrow()` / `pytest.raises(Exception)` without type/code check | Any accidental crash passes the test | Assert contracted error type, domain code, and zero partial state mutation |
| Constants or fixture setup echoed straight back | Structurally impossible to fail | Delete; replace with behavioral boundary test |
| Sleeps/timeouts/retries bumped until CI turns green | Masks real race conditions | Apply Flaky Isolation Protocol (§1) |
| Repeating identical input permutations across unit, integration, and E2E layers | Slow suite with zero extra defect coverage | Test input matrix at unit layer; use E2E to prove cross-layer wiring & journeys |
