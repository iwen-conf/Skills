# AppSec Threat Model, Disproof Gate & Code-Rot Review Playbook

On-demand read-only audit manual for `arc-audit` covering security reviews, PR/diff audits, API design reviews, and quantifiable over-engineering / code-rot health checks.

---

## 1. Asset-First Inventory & Sensitive Data Yield (`先盘资产，再深挖`)

Never jump straight to line-by-line nits or theoretical CVEs without mapping the attack surface first:

1. **Prioritize High-Yield Targets**: Obtainable credentials and multi-row sensitive data outrank theoretical RCE/CVE counts. Inspect **config/secrets/debug/pprof surfaces** and **edge modules** (internal admin panels, webhook receivers, legacy/half-finished routes, third-party bridges) *before* well-tested core happy paths.
2. **Minimum Asset Table** (discover via `arc idx skeleton`, `arc idx ast`, `arc idx search --prod-only`):
   - **HTTP / RPC / WebSocket**: method, path, auth middleware, role/tenant scope, handler `file:line`.
   - **Admin / Ops / Cron / MQ**: privileged actions, trust boundary, producer authentication.
   - **Data Stores & Uploads**: tables/buckets containing sensitive columns, signed-URL/ACL rules.
   - **Payments / Quotas / Identity**: login/OTP/reset/OAuth/JWT, order/wallet/coupon amount source of truth.
3. **Sensitive Data Classification**: Tag exposed data (`PII` phone/email/ID, `AUTH` tokens/hashes/keys, `PAY` orders/wallets/refunds, `BIZ` unpaid/internal pricing, `SECRET` DSN/cloud/webhook keys) and yield (`L0` none -> `L3` bulk credentials/PII/financial loss).

---

## 2. Disproof Gate & Verdict Taxonomy (`先反证，零误报`)

A scanner hit, missing header, or suspicious hunk is a **hypothesis**, never a confirmed finding. Before reporting any issue, attempt to **disprove** it by reading inherited middleware, router groups, gateway configs, schema constraints, and callers:

| Verdict | Strict Qualification Criteria |
|---|---|
| `confirmed` | Complete entry -> sink trace citing exact `file:line` **AND** disproof attempt failed (reachable by attacker/unprivileged caller with concrete impact). |
| `likely` | Entry -> sink mostly verified, with one dynamic/runtime hop (`dynamic — confirm at runtime`) that static code alone cannot settle. |
| `design-defect` | Contract/OpenAPI/spec contradicts an applicable rule or itself (e.g., `204 No Content` specifying a response body) with counterexample. |
| `specification-gap` | Required business/security rule, limit, or error behavior is undefined or ambiguous — name decision owner; never invent rules. |
| `evidence-gap` / `manual-gap` | Decisive control lives outside repo (reverse proxy, WAF, IAM, cloud bucket, deployed env) or scanner was unavailable — state exact owner verification step. |
| `false-positive` | Disproof succeeded (already blocked by upstream middleware/type/DB constraint) — do not pad the report. |

**Discipline**: A missing HTTP header, cookie flag, or rate-limit decorator is **not** a standalone high-severity finding unless paired with an accepted invalid request, cross-principal impact, assurance downgrade, or credential disclosure. Always state **both sides** of a boundary disagreement (e.g., proxy path normalization vs app router).

---

## 3. High-Risk Business & Infrastructure Attack Matrix

Check every touched surface against these high-yield defect classes:

| Domain | High-Yield Failure Patterns to Probe | Minimum Proof Required |
|---|---|---|
| **Money & State (`0元购` / TOCTOU)** | Client-supplied `price`/`amount`/`discount`/`quantity` trusted by server (`C31`); non-atomic coupon/quota/balance checks; concurrent webhook-paid vs user-cancel or parallel withdrawal races without `WHERE status = ?` CAS / row lock. | DTO -> handler -> DB write trace showing untrusted field or missing atomic guard |
| **AuthN / AuthZ / Multi-Tenant IDOR** | Missing object-ownership / `tenant_id` predicate on read/update/delete; role/scope checked on primary endpoint but bypassed on **cache, search index, export, batch endpoint, or async worker**; brute-forceable SMS/OTP/login without per-identity + per-IP throttling (`C6`/`C30`); hardcoded backdoors (`C29`). | Two-principal / two-tenant path through the same handler or data copy |
| **Webhooks, Protocols & SSRF** | Webhook lacking HMAC verification, raw-body check, or timestamp replay window; SSRF via user URLs reaching cloud metadata (`169.254.169.254`) or internal services; gRPC/GraphQL missing per-item authz in batches/streams; MQ ack before DB commit; upload trusting client MIME/extension or path traversal. | Handler path + attacker-controlled payload/URL reaching sink |
| **Supply Chain & CI** | `pull_request_target` executing untrusted PR code; shell expression injection (`${{ github.event... }}`) in CI commands; mutable unpinned actions/scripts; secrets leaking into build context or artifacts. | Exact workflow/manifest line + untrusted input reaching privileged step |
| **AI / LLM / MCP Agents** | Indirect prompt injection from retrieved Markdown/issues/web/RAG overriding policy; tool-argument injection into shell/SQL/file sinks; cross-tenant memory bleed; MCP confused-deputy execution without approval bound to the final action. | Concrete untrusted content -> unintended tool call or data disclosure |

---

## 4. API Design Review & Quantifiable Code-Rot Ledger

1. **API Design Review (`endpoint x surface` Matrix)**:
   - Audit every endpoint across 7 columns: *Method & Status*, *JSON Missing/`null`/Empty & Bounds*, *AuthZ & Ownership*, *Resource/Batch Limits*, *Upload Lifecycle*, *Idempotency & Concurrency*, *Backward Compatibility*. Mark each cell `checked`, `N/A (reason)`, or `unverified`.
   - Never classify naming preferences or custom error envelopes as RFC violations.
2. **Diff Public-Symbol & Deletion Side-Effect Review**:
   - Frame every review finding around **business impact & side effects** (`原有保障 -> 破坏/删除后产生的业务副作用`), citing exact **`涉及文件 (file:line)`** and minimal remedy — never nitpicky code-mechanics prose detached from user/data/caller impact.
   - For every modified/removed/renamed public symbol (exported func/type, route, JSON tag, DB column, config key, event), verify all 8 `arc idx` impact surfaces (`~/.agents/skills/_shared/handoff.md` §1). Any remaining caller outside the diff referencing a removed/changed symbol is a `HIGH` (`confirmed`) finding.
3. **Over-Engineering, Code-Rot & 3-Bucket Safe Diet Ledger (`code-rot` Family G / `delete half the codebase without breaking anything`)**:
   - Classify every candidate before proposing deletion or consolidation (aligned with `~/.agents/skills/arc-code/references/refactor-and-db.md` §6 so safe diet never violates `~/.agents/skills/_shared/contract.md` §0):
     - **`Bucket A` (Provably Unreachable Dead Code)**: Zero prod/CLI/CI/config/dynamic callers or never-shipped migrations/flags -> safe to delete inside `write_scope`.
     - **`Bucket B` (Accidental Complexity & Wheel Reinvention)**: `yagni` 1-impl interfaces/pass-through wrappers, duplicated private helpers replaceable by `stdlib`/`native`/one shared `pkg/<topic>` primitive, or verbose boilerplate collapsible into table-driven logic -> behavior-preserving consolidation with assertions migrated to surviving entrypoints.
     - **`Bucket C` (Suspected Legacy Business/External Surface)**: Old routes/versions, CLI flags, DB columns, webhooks, or sibling-end paths whose external callers cannot be disproved locally -> **never auto-delete**; surface in 1 plain-human Chinese Yellow-zone question in colleague-level language naming the concrete feature/route/file and who breaks if deleted (zero AI/bureaucratic jargon; see `../../arc-plan/references/task-granularity.md` §6).
   - Tag avoidable complexity on one line per finding: `file:line: <tag> <what>. <minimal replacement>.` using tags:
     - `yagni` — interface with 1 implementation, factory with 1 product, or pass-through wrapper with 1 caller (unless required by an architectural boundary/test seam)
     - `stdlib` — hand-rolled helper duplicating standard library (`slices`, `maps`, `strings`, `time`, etc.)
     - `native` — third-party dependency duplicating a built-in browser/CSS/DB/SDK feature
     - `delete` / `shrink` — unread flags/options, orphaned imports/helpers, or verbose indirection replaceable with direct logic
   - Close health/debt/diet reviews with a concrete reduction estimate: `net: -<N> lines, -<M> deps possible` (split by `Bucket A / Bucket B / Bucket C (needs approval)`) plus a coverage table listing unchecked scope (never claim "safe" — state `"no findings in checked scope"`).

---

## 5. Cost, Billing & FinOps Runaway Audit Matrix (`成本与资源失控深审`)

Run `~/.agents/skills/arc-audit/scripts/cost-and-risk-scan.py . --diff --task-slug <slug>` first to triage whether a diff routes to `MODE_2_LIVE_ACCEPTANCE_ONLY` or dispatches targeted `required_sub_audits` (`sec-authz`, `money-cas`, `finops-bounds`, `destructive-ddl`). Execute **only** the dispatched sub-audit(s): when `finops-bounds` triggers, audit the touched paths against these runaway-cost failure classes (applying the §2 Disproof Gate so only reachable, unguarded hazards are reported — skip `security-scan.py` unless `sec-authz` also triggered):

| Cost Domain | High-Yield Runaway Patterns to Probe | Minimum Proof Required |
|---|---|---|
| **LLM, Agent & Paid External APIs** | LLM / embedding / SMS / OCR / payment / map API calls inside `for`/`while` loops without batching; generation or agentic loops missing `max_tokens` / `max_output_tokens` / `maxSteps` / wall-clock timeout; unbounded prompt/RAG context growth; missing per-user/per-tenant spend quota, rate limit, or idempotency key on paid actions. | Entry -> loop/call trace showing missing token/step/rate ceiling (`file:line`) |
| **Database IOPS, Scans & N+1** | N+1 `.Query`/`.Exec`/`prisma.*` inside loops; `SELECT ... FROM` on growing tables missing `LIMIT`/keyset pagination or index coverage; full-table `COUNT(*)` / export endpoints callable repeatedly without bounds; large JSON/BLOB columns fetched in list views. | Query callsite + loop or missing bound/index (`file:line`) |
| **Cloud Egress, Storage & Polling Storms** | Frontend `setInterval` `< 5s` or Go `time.NewTicker` / Python sleep loops `< 5s` without jitter, backoff, or visibility pause; uncached large S3/OSS/CDN downloads or public presigned URLs lacking expiry/size limits; verbose debug/payload logging in hot paths inflating log ingestion bills. | Timer/handler/logger callsite + missing cache/backoff/cap (`file:line`) |
| **Serverless, Workers & Queue Amplification** | Unbounded goroutine (`go func` without `SetLimit`/semaphore), `Promise.all(...map(...))`, or `asyncio.gather` fan-out over network/DB calls; poison-message infinite retries without DLQ / max-retry cap / exponential backoff; recursive webhook or cron overlap spawning cascading executions. | Fan-out/consumer/retry config showing missing concurrency or retry cap (`file:line`) |
