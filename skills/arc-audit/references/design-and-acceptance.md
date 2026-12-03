# Pre-Code Design Review & Clean-Context Live Acceptance Playbook

On-demand manual for `arc-audit` Mode 1 (**Pre-Code Design Review**) and Mode 2 (**Post-Code Clean-Context Live Acceptance**).

**Core Principle**: Stop spending review bandwidth on routine static line-by-line diff nitpicking — `gate.sh` and `arc verify` own lint, types, style, and unit tests. Put human and agent judgment where it actually catches fatal bugs:
1. **Before coding (Mode 1)**: Review the design so you do not polish a broken architecture ("避免屎上雕花").
2. **After coding (Mode 2)**: In a clean session with the feature brief + design docs, **actually run the product** locally via Browser Use / Computer Use / CLI+API+DB and deliver screenshots, recordings, and an evidence-backed acceptance report.
3. **High-risk deep static code audit (Mode 3)**: Reserve line-by-line code review for **Security / AuthZ / Money**, **Cost / Billing / FinOps runaway**, destructive data ops, or explicit architecture/host-health audits (`appsec-and-review.md`).

---

## 1. Mode 1 — Pre-Code Design Review (`编码前设计审查`)

### When to Run vs. Skip
- **Run (Mandatory)**: L1/L2 features, cross-module changes, public API / SQL schema changes, stateful workflows, auth/payment/AI-cost surfaces, or any task with a PRD / design doc / RFC.
- **Skip**: Simple L0 changes (`<= 3` files, no public API, schema, auth, money, or cost impact) — go straight to `arc-code` + `gate.sh`.
- **Anti-Self-Grading**: Prefer a fresh session or a **different model family** than the agent that drafted the design doc.

### The 6 Design-Killer Questions

Evaluate every design document / RFC / contract / state model against these 6 checks before writing application code:

| # | Design Check | Failure Signal ("屎上雕花") | Required Evidence / Action |
|---|---|---|---|
| 1 | **Premise & Direction (`大方向校验`)** | Patching around a broken upstream schema/boundary; solving a hypothetical requirement instead of the stated user pain. | State the **single most fragile assumption** (`assumes X; if X fails, Y`). Challenge the premise before tuning details. |
| 2 | **50%-Deletion & Reuse Test (`砍半与复用`)** | Inventing new services/queues/wrappers when existing repo modules or stdlib already cover it. | Run `arc idx skeleton` / `arc idx search --prod-only`; ask what happens if 50% of the proposed layers/tables/endpoints are deleted. |
| 3 | **State, Timeout & Concurrency Closure (`状态与并发闭环`)** | Happy-path-only sequence diagram; ignores duplicate submit, out-of-order webhook, partial write, retry storm, or crash mid-cascade. | For stateful/ledger/async designs, require `<domain>.closure.yaml` (`~/.agents/skills/arc-plan/scripts/check_closure.py`) and/or TLA+/Quint invariants before coding. |
| 4 | **Single Source of Truth (`单一事实源`)** | Derived status/price/count stored in two places without an authoritative owner; FE/BE contract mismatch. | Pin exact source-of-truth owner (table/column/contract) and delete redundant synced copies. |
| 5 | **Early Security & Cost/FinOps Traps (`安全与成本前置排雷`)** | Client-trusted price/role, missing tenant isolation, unbounded LLM/agent loops, N+1 queries, unpaginated exports, or aggressive polling baked into the design. | Flag upfront against `appsec-and-review.md` §§3 & 5; fix in the architecture before a single line of code is written. |
| 6 | **Observable Acceptance Criteria (`可实跑验收标准`)** | Vague goals ("works smoothly", "handles errors") that cannot be run and proved in Mode 2. | Require concrete user journeys, expected UI/API/DB state transitions, and negative/boundary scenarios testable in a real local environment. |

### Mode 1 Output & Verdicts
Write findings under `.arc/artifacts/<slug>/design-review.md` (or return directly for concise reviews) organized by **business risk & architectural consequence** (`当前设计假设 -> 落地后的业务/系统后果 -> 最小结构替代方案`):
- **`DESIGN GO`**: Direction sound, state/security/cost boundaries closed, acceptance criteria runnable -> proceed to `arc-code`.
- **`DESIGN REVISE`**: Core direction workable, but specific contract/state/cost/security gaps must be updated in the design doc before coding.
- **`DESIGN BLOCK`**: Fundamental premise is wrong, severely over-engineered, or introduces unmitigated security/runaway-cost risk -> redesign before any implementation.

---

## 2. Mode 2 — Post-Code Clean-Context Live Acceptance (`开发后新会话真机实跑验收`)

### Clean-Context Blind-Test Discipline (`新会话盲测原则`)
1. **Start Clean**: Run in a **new session** (or clean verifier subagent, ideally a different model family than the `arc-code` author).
2. **Spec-First, Not Diff-First**: Read ONLY the **feature description, PRD, design docs, frozen contracts, and acceptance criteria** before running the app. Do **not** read the implementation diff first — reading code first biases the reviewer into excusing bugs that match the author's flawed mental model.
3. **Real Local Environment**: Start or attach to the real local build/dev server/binary/database (never accept mock-only unit tests as live acceptance). Run `~/.agents/skills/arc-audit/scripts/cost-and-risk-scan.py . --diff` in parallel to check whether Mode 3 deep security/cost audit is also triggered.

### Execution Channels by Product Surface

| Surface | Live Execution Tooling | What to Actually Exercise & Capture |
|---|---|---|
| **Web Frontend / Full-Stack** | **Browser Use**: `agent-browser` (preferred CLI), `chrome-devtools` MCP, or Playwright against real local URL | Real click/type/form/auth flows, empty/loading/error/boundary states, responsive viewports, zero uncaught console errors, zero unexpected 4xx/5xx network responses, reload persistence, screenshots + trace/recording. |
| **Native Desktop / GUI (macOS / Windows / Linux)** | **Computer Use**: `cua-driver` CLI/MCP driving the real running application | Accessibility tree snapshots, real menu/dialog/keyboard/window interactions, visual layout verification, persisted file/DB readback, before/after window screenshots. |
| **Mobile (Android / iOS / HarmonyOS)** | Real local emulator/simulator (`redroid`/`avdslim`, iOS Simulator, DevEco) + screenshot/UI dump | Real tap/scroll/navigation/rotation/background-resume journeys + screenshots and logcat/crash checks. |
| **Backend API / CLI / Worker / DB** | Real local server/CLI + `arc verify` (6D Storyline E2E & `arc verify code run`) | Real HTTP/CLI calls against live DB/queue, state readback (DB rows, files, side effects), idempotency/duplicate-request checks, exact stdout/stderr & status logs. |

### Mandatory Evidence Bundle (`.arc/artifacts/<slug>/acceptance/`)

Every Mode 2 acceptance run MUST leave verifiable runtime proof (never claim "looks good" without executing and capturing evidence per `~/.agents/skills/_shared/contract.md` §3):
1. `screenshots/` (or `recordings/`): Timestamped PNG screenshots / screen recordings covering each key user journey, boundary case, and **every discovered failure**.
2. `logs/`: Console errors, network failures, server/CLI outputs, and `cost-and-risk-scan.py` triage output.
3. `acceptance-report.md`:
   - **Environment & Revision**: Exact `git rev-parse HEAD`, dirty status, local URL/command, and tooling used (`agent-browser` / `cua-driver` / `arc verify`).
   - **Acceptance Matrix**: Table of `| 业务场景 / 验收项 | 结果 (PASS/FAIL/BLOCKED) | 实际观测结果 | 截图/日志证据路径 |`.
   - **Defects Found**: Ranked `CRITICAL > HIGH > MEDIUM` with user-visible impact, exact step-by-step live reproducer, and screenshot/log link.
   - **Risk Triage Routing**: Explicit statement from `cost-and-risk-scan.py --diff` on whether Mode 3 Security/Cost deep audit was skipped (`MODE_2_LIVE_ACCEPTANCE_ONLY`) or triggered (`MODE_3_DEEP_SECURITY_COST_AUDIT`).
   - **Honesty Rule**: If the local app fails to boot or GUI/browser tooling is unavailable in the current environment, mark affected items `BLOCKED` with the exact failing command — never downgrade to static reading and call it `PASS`.

### Optional Authorized Repair Loop (`可选：发现问题直接修`)

- **Default Mode (`只验收不改代码`)**: `arc-audit` is read-only for source files and only writes acceptance evidence under `.arc/artifacts/<slug>/acceptance/`.
- **Authorized Repair Mode**: **ONLY** when the user explicitly authorizes fixing discovered issues (e.g., *"验收并把发现的问题直接修掉"* / *"fix any bugs you find"*):
  1. **Capture `before` proof first**: Save the failing screenshot/recording/log before touching any source file.
  2. **Root-Cause Repair via `arc-code`**: Locate the exact root cause (`file:line`), apply the minimal fix within `write_scope`, and pass `~/.agents/skills/arc-code/scripts/gate.sh check` + relevant regression tests (per `~/.agents/skills/_shared/debugging.md`).
  3. **Re-Run Live Acceptance (`after` proof)**: Rebuild/restart the real local app if needed, re-execute the exact failing user journey via Browser Use / Computer Use / CLI, and save `after` screenshots/logs.
  4. **Close the Loop**: Report each fixed defect with **业务影响 -> 根因 (`file:line`) -> 修复内容 -> 修复前后实跑证据 (`before` / `after`)**. Never mark a defect fixed based solely on unit tests without re-running the live acceptance path.
