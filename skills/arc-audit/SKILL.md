---
name: arc-audit
metadata:
  version: 5.8.0
description: "4-submode review with locked output contract: design (pre-code & 4-anchor card check), accept (clean-context Browser/GUI live acceptance), sec-cost (Security/Money/FinOps/DDL), and arch-ui (architecture, UI anti-slop & safe diet). Triggers: 看一下这个项目, 项目评估, 设计审查, 实跑验收, 代码评审, 安全扫描, 成本审查, 代码瘦身, 删冗余代码, 架构核查, 环境体检."
---

# arc-audit

Skip Copilot-style diff nitpicking (`gate.sh` and `arc-verify` own lint, types, regression suites, and formal proofs). Start with `arc prime --repo .` (`../_shared/contract.md` §00) and route every request to **4 explicit sub-modes**. Read-only by default (writes `.arc/artifacts/`); mutate source **only** on authorized repair inside `accept`.

## Protocol (4 Explicit Sub-Modes)

1. **`design` — Pre-Code Design & Card Readiness (`编码前设计审查`)**:
   - Load `../_shared/contract.md` §§0,2 and `references/design-and-acceptance.md` §1 (L1/L2 mandatory; skip L0; prefer fresh session/different model family).
   - Run the 7 Design-Killer Questions: premise/intent, minimal layers (`arc idx`), closure (`"${ARC_SKILLS_DIR:-$HOME/.agents/skills}/arc-plan/scripts/check_closure.py"`/TLA+/Quint), SSOT, early security/FinOps, runnable criteria, and `python3 "${ARC_SKILLS_DIR:-$HOME/.agents/skills}/arc-plan/scripts/docs_scaffold.py" check --repo . --strict-cards`.
   - Emit `DESIGN GO | DESIGN REVISE | DESIGN BLOCK`. Simplification never authorizes removing existing business behavior.
2. **`accept` — Clean-Context Live Acceptance (`开发后真机终验`)**:
   - Load `references/design-and-acceptance.md` §2 (5-point per-surface SOP, 3-way payload SHA256 parity, 4-layer daemon proof, PID cleanup, and convergence loop).
   - Read only brief, PRD/design, `00-前置约束.md`, `[?]` criteria, and frozen contracts first (not the diff), inheriting `arc testenv` actors/seeds (`arc testenv status --repo .`).
   - Run `acceptance_bundle.py init` and `cost-and-risk-scan.py . --diff` in parallel (`"${ARC_SKILLS_DIR:-$HOME/.agents/skills}/arc-audit/scripts/"`), test live (`ego-browser`/emulator/CLI/API/DB), and gate with `acceptance_bundle.py check`.
   - Sole authority to promote `[?] -> [x]` after live `PASS` (authorized repair: `before` proof -> `arc-code` + `gate.sh check` -> re-`accept` with `after` proof).
3. **`sec-cost` — Domain-Dispatched High-Risk Audit (`高危分域深审`)**:
   - Triggered by `cost-and-risk-scan.py` `required_sub_audits` or explicit requests. Load `references/appsec-and-review.md` and run **only** dispatched sub-audits:
   - **`sec-authz`**: `python3 "${ARC_SKILLS_DIR:-$HOME/.agents/skills}/arc-audit/scripts/security-scan.py" . --mode quick --task-slug <slug>` + Asset-First/Disproof Gate.
   - **`money-cas`**: server-side price/amount SSOT, `WHERE status = ?` CAS/locks, idempotency.
   - **`finops-bounds`**: LLM `max_tokens`/`maxSteps`, N+1/batching, SQL `LIMIT`/indexes, `>= 5s` backoff, concurrency caps.
   - **`destructive-ddl`**: zero-downtime DDL (`../arc-code/references/refactor-and-db.md`), `WHERE` bounds, deletion safety.
4. **`arch-ui` — Project Review, Architecture, UI & Safe Diet (`架构/UI/瘦身/体检`)**:
   - Triggers: `看一下这个项目`, `代码瘦身`, `删冗余代码`, `架构核查`, `页面太乱`, `环境体检`.
   - Audit `../_shared/contract.md`, `../_shared/tech-stack.md`, touched stack specs, 3-bucket safe diet (`Bucket A/B/C`, `references/appsec-and-review.md` §4.3), `docs_scaffold.py check`, and host health (never revive uninstalled hosts or print secrets).

## Audit Output Contract

Write all reports in **plain human Chinese** (colleague-level prose, zero AI jargon; keep `file:line` in evidence columns) in 3 sections:
1. **已证实代码事实 (`file:line`)**
2. **过期文档 / 未部署制品偏差**
3. **P0 / P1 / P2 可执行改造清单**（`原有行为 -> 目标行为` + 副作用 + `涉及文件`）
Ban fabricated evidence; mark unexecuted checks `BLOCKED` or `NOT_RUN`.
