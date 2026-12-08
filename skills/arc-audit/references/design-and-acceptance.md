# Pre-Code Design Review & Clean-Context Live Acceptance Playbook

On-demand manual for `arc-audit` **`design`** (Mode 1: Pre-Code Design Review) and **`accept`** (Mode 2: Post-Code Clean-Context Live Acceptance).

**Core Principle**: Stop spending review bandwidth on routine static line-by-line diff nitpicking — `gate.sh` and `arc-verify` own lint, types, automated regression suites, and formal proofs. Put human and agent judgment where it catches fatal real-world bugs:
1. **Before coding (`design`)**: Review the design so you do not polish a broken architecture ("避免屎上雕花").
2. **After coding (`accept`)**: In a clean session reading only the feature brief + design docs, **actually run the product** locally via Browser Use / Computer Use / CLI+API+DB following the mandatory 5-point SOP, and prove every screenshot/log through `acceptance_bundle.py check`.
3. **Domain-dispatched deep audit (`sec-cost`)**: Reserve line-by-line static code review for only the exact high-risk sub-audits (`sec-authz`, `money-cas`, `finops-bounds`, `destructive-ddl`) dispatched by `cost-and-risk-scan.py` (`appsec-and-review.md`).

---

## 1. Sub-Mode `design` — Pre-Code Design Review (`编码前设计审查`)

### When to Run vs. Skip
- **Run (Mandatory)**: L1/L2 features, cross-module changes, public API / SQL schema changes, stateful workflows, auth/payment/AI-cost surfaces, or any task with a PRD / design doc / RFC.
- **Skip**: Simple L0 changes (`<= 3` files, no public API, schema, auth, money, or cost impact) — go straight to `arc-code` + `gate.sh`.
- **Anti-Self-Grading**: Prefer a fresh session or a **different model family** than the agent that drafted the design doc.

### The 7 Design-Killer Questions

Evaluate every design document / RFC / contract / state model / task campaign against these 7 checks before writing application code:

| # | Design Check | Failure Signal ("屎上雕花") | Required Evidence / Action |
|---|---|---|---|
| 1 | **Premise & Direction (`大方向校验`)** | Patching around a broken upstream schema/boundary; solving a hypothetical requirement instead of the stated user pain. | Check **目标 / 允许变化 / 必须保留 / 验收** and latest effective decisions (`contract.md` §0). State the **single most fragile assumption** (`assumes X; if X fails, Y`). Challenge the premise before tuning details. |
| 2 | **Minimal Proposal & Reuse (`最小方案与复用`)** | Inventing new services/queues/wrappers when existing repo modules or stdlib already cover it. | Run `arc idx skeleton` / `arc idx search --prod-only`; remove unnecessary proposed layers while retaining the required outcome. This is not a deletion quota or authority to retire existing features, tables, endpoints, tests or domain references. |
| 3 | **State, Timeout & Concurrency Closure (`状态与并发闭环`)** | Happy-path-only sequence diagram; ignores duplicate submit, out-of-order webhook, partial write, retry storm, or crash mid-cascade. | For stateful/ledger/async designs, require `<domain>.closure.yaml` (`~/.agents/skills/arc-plan/scripts/check_closure.py`) and/or TLA+/Quint invariants before coding. |
| 4 | **Single Source of Truth (`单一事实源`)** | Derived status/price/count stored in two places without an authoritative owner; FE/BE contract mismatch. | Pin exact source-of-truth owner (table/column/contract); migrate readers/writers and verify behavior before removing a redundant copy under the task's authorization. |
| 5 | **Early Security & Cost/FinOps Traps (`安全与成本前置排雷`)** | Client-trusted price/role, missing tenant isolation, unbounded LLM/agent loops, N+1 queries, unpaginated exports, or aggressive polling baked into the design. | Flag upfront against `appsec-and-review.md` §§3 & 5; fix in the architecture before a single line of code is written. |
| 6 | **Observable Acceptance Criteria (`可实跑验收标准`)** | Vague goals ("works smoothly", "handles errors") that cannot be run and proved in `accept`. | Require concrete user journeys, expected UI/API/DB state transitions, and negative/boundary scenarios testable in a real local environment. |
| 7 | **Low-Model Task Granularity & Zero-Inference Readiness (`低模型叶卡细度门禁`)** | Monolithic single-file summary or coarse leaves ("实现订单模块", mixed BE+FE, wildcard `*` scope, placeholder `<symbol>`, missing `file:line` steps) that force Grok/low-tier executors to guess architecture. | Run `python3 ~/.agents/skills/arc-plan/scripts/docs_scaffold.py check --repo . --strict-cards` on `docs/03-执行任务/` task trees; require separate BE/FE leaves (`1–4` cohesive files), verified `<Context-Queries>`, `Step 1..N` surgical blueprints, `--delivery-ceiling edit_only`, and `[!]` circuit-breaker rules — emit `DESIGN REVISE` until every leaf passes. |

### `design` Output & Verdicts
Write findings under `.arc/artifacts/<slug>/design-review.md` (or return directly for concise reviews) organized by **business risk & architectural consequence** (`当前设计假设 -> 落地后的业务/系统后果 -> 最小结构替代方案`):
- **`DESIGN GO`**: Direction sound, state/security/cost boundaries closed, acceptance criteria runnable -> proceed to `arc-code`.
- **`DESIGN REVISE`**: Core direction workable, but specific contract/state/cost/security gaps must be updated in the design doc before coding.
- **`DESIGN BLOCK`**: Fundamental premise is wrong, severely over-engineered, or introduces unmitigated security/runaway-cost risk -> redesign before any implementation.

---

## 2. Sub-Mode `accept` — Clean-Context Live Acceptance SOP (`开发后新会话真机实跑验收`)

### Step 0: Clean-Context Init, Server Boot & PID Cleanup Guard
1. **Clean Context & Spec-First**: Start from a fresh session (ideally a different model family than the `arc-code` author). Read ONLY the **original request, latest effective user decisions, feature description, PRD/design, frozen contracts, preserved behaviors and acceptance criteria** first — never read the implementation diff before running live acceptance. For an Agent/skill behavior evaluation, give the evaluated Agent the raw request, new skill and original temporary project, without the expected answer, suspected defect or solution diff; judge final files and actual calls independently. Include positive cases for explicitly authorized deletion and behavior-preserving migration, so protection does not become repeated permission requests.
2. **Initialize Evidence Bundle First**:
   ```bash
   python3 ~/.agents/skills/arc-audit/scripts/acceptance_bundle.py init \
     --repo . --task-slug <slug> --surface web|desktop|mobile|api|cli \
     --url "<local_url_or_cmd>" --repair-mode readonly|authorized
   ```
   This creates `.arc/artifacts/<slug>/acceptance/{screenshots,recordings,logs}/`, records `started_epoch` and any registered `arc testenv` environments/actors/seeds from `.arc/arc.db` in `session-meta.json` (blocking stale screenshots and unverified throwaway accounts), and scaffolds `acceptance-report.md` with `NOT_RUN` SOP rows plus a `Registered Test Environment, Accounts & Seed Data` table.
3. **Local Environment Boot, Registered Baseline Reuse & Cleanup**:
   - **Clean prompt context != amnesia of test accounts/data**: Keep the implementation code diff out of initial context so acceptance stays black-box, **while strictly reusing registered `arc testenv` role accounts, `0600` credentials (`arc testenv login` / `arc testenv exec`), and verified non-empty TursoDB seed data** rather than bootstrapping a blank 0-byte DB or registering throwaway dummy accounts every session. For destructive delete/reset scenarios, clone the verified TursoDB baseline into an isolated shard (`ISOLATED_CLONE_FROM_BASELINE`) instead of wiping the shared baseline; otherwise record `Test Account & Seed Reuse: REUSED_REGISTERED`.
   - Check if target port is already listening; if you boot a local dev server/backend, point it at the registered TursoDB baseline (or its cloned shard), redirect stdout/stderr to `.arc/artifacts/<slug>/acceptance/logs/server.log`, record its PID, and **terminate the spawned PID** when acceptance finishes (`Process Cleanup: CLEAN`, or `ATTACHED_EXISTING` if attaching to a user-started process).
   - Run `python3 ~/.agents/skills/arc-audit/scripts/cost-and-risk-scan.py . --diff --task-slug <slug>` in parallel to determine whether any `sec-cost` sub-audits are also required.

### Step 1: Mandatory Per-Surface Live Execution Checklists

Never stop after a single happy-path click. Execute every applicable step for the target surface and save real PNG/JPEG/WebP screenshots or logs under `.arc/artifacts/<slug>/acceptance/`:

#### A. Web Frontend / Full-Stack (`agent-browser` preferred CLI, `chrome-devtools` MCP, or Playwright)
1. **Core User Journey (`01-happy-path.png`)**: Navigate real local URL, interact through real controls (no mocked APIs), verify visible UI outcome, confirm zero raw developer tokens (`CreateDeviceRequest`, probe IDs, raw debug keys) in user copy and no optimistic switch/toggle state contradicting backend status, and capture screenshot.
2. **Hard Reload Persistence (`02-after-reload.png`)**: Trigger real browser reload (`F5` / `page.reload()`) and verify newly created/mutated state survives reload from backend/DB rather than vanishing from client memory.
3. **Boundary, Validation & Rapid-Click Idempotency (`03-boundary-check.png`)**: Test empty/invalid/oversized input and rapid double-click on mutating CTA -> confirm clear error feedback and zero duplicate records.
4. **Zero Silent Runtime Errors (`logs/browser-console-network.log`)**: Inspect Console `error` / uncaught `pageerror` and Network `>= 400` responses; record exact counts (must be `0` unexpected errors).
5. **Responsive Desktop & Narrow Viewport (`04-mobile-viewport.png`)**: Capture desktop (`1280x800`) and narrow (`375x812`) viewports verifying zero horizontal overflow, zero sticky-header occlusion, and clickable hit targets.

#### B. Native Desktop / GUI (`cua-driver` CLI/MCP on macOS / Windows / Linux)
1. **A11y Tree Snapshot & Primary Flow (`01-desktop-flow.png`)**: Launch/attach to the real app, snapshot the accessibility tree, drive real menu/dialog/keyboard actions via element tokens (fall back to pixel coords only when tokens are absent), and capture screenshots.
2. **Window Resize, Refocus & Disk Readback (`02-desktop-after.png`)**: Resize/reopen window and verify persisted local files/SQLite/preferences on disk match the UI state.

#### C. Mobile (`redroid` / `avdslim` / iOS Simulator / DevEco)
1. **Real Device/Emulator Journey (`01-mobile-flow.png`)**: Drive real taps, scroll, navigation, and form inputs with live screenshots and logcat/crash checks.
2. **Background Resume & Rotation (`02-mobile-resume.png`)**: Background/resume app and verify state durability and safe-area layout.

#### D. Backend API / CLI / Worker / DB / Packaged Daemon Upgrades
1. **Happy Path & Independent Readback (`logs/01-happy-readback.log`)**: Execute real HTTP/CLI calls against live local service/DB and independently query DB rows/files/outbox to confirm persistence.
2. **Invalid Input & AuthZ Rejection (`logs/02-negative-authz.log`)**: Verify `4xx` validation errors and `401/403` cross-tenant/unprivileged rejections produce zero unintended DB mutations.
3. **Duplicate / Idempotent Replay (`logs/03-idempotency.log`)**: Replay mutating calls with identical payload/idempotency key and confirm single logical effect.
4. **4-Layer Daemon Proof & 3-Way Payload Parity (`logs/04-payload-daemon-parity.log`, mandatory for services/APK/LPK/firmware/installer upgrades)**: Never accept `systemctl is-active`, `ps`, or `exit 0` alone as business acceptance. Verify all four layers separately: (a) **3-Way Payload Hash Parity** (`source script/binary SHA256 == archive/APK/LPK inner payload SHA256 == installed target SHA256`, marking unreachable target hardware `BLOCKED`), (b) **Storage Health** (`PRAGMA quick_check` + WAL & non-empty table readback on runtime DB), (c) **Real Business IO/Query Readback** (non-idle business flow), and (d) **UI/Peripheral/Endpoint Reachability** (or explicit `BLOCKED` on headless SSH).

### Step 2: Mandatory Anti-Fake Evidence Gate (`acceptance_bundle.py check`)

Before presenting any verdict to the user, run:
```bash
python3 ~/.agents/skills/arc-audit/scripts/acceptance_bundle.py check --repo . --task-slug <slug>
```
(Pass `--allow-non-pass` when verifying the evidence structure of an honest `FAIL` or `BLOCKED` report.)
The validator rejects:
- `OVERALL_VERDICT: PENDING` or any `NOT_RUN` / `FAIL` / `BLOCKED` row inside a `PASS` report;
- `Process Cleanup: PENDING` (unaccounted background servers) or `Test Account & Seed Reuse: PENDING` when `.arc/arc.db` has registered `arc testenv` actors/seeds (`REUSED_REGISTERED` or `ISOLATED_CLONE_FROM_BASELINE` required for `PASS`);
- Missing, 0-byte, non-image magic-byte, or stale (`mtime < started_epoch - 5s`) screenshots;
- Visual `PASS` reports with `< 2` valid fresh screenshots, or Web `PASS` reports missing reload persistence, boundary/idempotency, or console/network error checks;
- `FIXED` defects lacking both verified `before` and `after` evidence files.

**Honesty Rule & High-Model `[?] -> [x]` Promotion Authority**: If the local app fails to boot or GUI/browser tooling is unavailable in the host environment, mark affected items `BLOCKED` with the exact failing command — never downgrade to static reading and call it `PASS`. For hierarchical `docs/03-执行任务/` campaigns executed by lower-capability models (Grok Build, etc.), high-capability `accept` is the **sole authority** that promotes `[?]` leaf cards and `进度跟踪表.md` rows to `[x]` (after `acceptance_bundle.py check` passes alongside `arc-verify`); failed leaves receive exact failing evidence and stay `[?]` or revert to `[!]` for re-dispatch.

### Step 3: Post-Merge Holistic Audit & Closed-Loop `Accept -> Test -> Improve -> Re-Accept` Cycle (`合并删树后整体审计改进 + 循环验收测试改进`)

- **Default Mode (`Repair Mode: readonly`)**: Mutate zero source files; write only under `.arc/artifacts/<slug>/acceptance/`.
- **Post-Worktree-Merge Holistic Audit & Refinement (`合并 Worktree 并删除临时树后的整体审计改进`)**:
  1. Confirm all wave worktrees are merged into `arc/<slug>/integrate` and temporary worktrees are deleted via `arc-wave worktree merge --delete-worktrees` (and `cleanup`).
  2. On `arc/<slug>/integrate`, run `gate.sh check --strict`, `docs_scaffold.py check --repo .`, and `cost-and-risk-scan.py . --diff`, then audit cross-leaf coherence (`arch-ui`: duplicate private helpers written by parallel Grok workers, error-envelope drift, UI anti-slop, contract seams) plus any triggered `sec-cost` sub-audits, refining cross-leaf issues via `arc-code` before entering the acceptance loop.
- **Closed-Loop Convergence Mode (`循环：验收 -> 测试 -> 改进 -> 再验收`, active on authorized campaigns / *"验收并直接修"*)**:
  1. **验收 (`accept`)**: Execute the live per-surface SOP (saving `before` failing screenshots/logs such as `screenshots/defect-01-before.png` on any defect). If **zero** defects occur and `arc-verify` is green -> pass `acceptance_bundle.py check`, promote all `[?]` leaf cards & `进度跟踪表.md` rows to `[x]`, and exit the loop.
  2. **测试 (`arc-verify`)**: For every acceptance defect discovered, **first** lock an automated regression reproducer (`gate.sh red`, seed-pinned property test, or `*.story.yaml` check) and run `arc verify code run --profile standard|deep` + `arc verify audit-tests` so the bug cannot recur silently.
  3. **改进 (`arc-code`)**: Trace exact root cause (`file:line`), apply the minimal fix (either directly on `arc/<slug>/integrate` for coupled fixes, or by spawning a remediation wave `WR1` via `arc-wave worktree spawn` -> parallel Grok -> `merge --delete-worktrees` for independent defects), and pass `gate.sh check --strict` + the new regression test.
  4. **再验收 (`re-accept`)**: Rebuild/restart the local app, re-execute the full failing & regression user journeys, save `after` proof (`screenshots/defect-01-after.png`), clean up spawned PIDs, and pass `acceptance_bundle.py check`. **Any source edit in step 3 mandates another full pass of step 1 (`验收`) + step 2 (`测试`)** until a complete pass finishes with `0 FAIL` (circuit-break and escalate to the user if the same defect fails to converge after **3 rounds**).
  5. **Close the Loop**: Report each fixed defect with **业务影响 -> 根因 (`file:line`) -> 固化回归测试 -> 修复内容 -> `before` / `after` 实跑证据**.
