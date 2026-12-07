# Arc Lean `docs/` Standard, Templates & Closure Schema

Standard directory architecture, single-source-of-truth (SSOT) boundaries, and reusable templates for `arc-plan` (`docs_scaffold.py` + `check_closure.py`). Designed to eliminate empty boilerplate directories and multi-layer duplicate trackers without losing any planning, design, closure, or execution capability.

---

## 1. On-Demand Directory Taxonomy (`按需建目录，零空壳`)

**Hard Rules**:
1. **Create on demand only**: Create a category directory **only** when authoring its first real document. Strictly forbid scaffolding 12 empty `00`–`11` folders upfront, empty placeholder `README.md`s, loose `docs/*.md` sprawl at root, `最终版`/`新版`/`临时版` suffixes, or copying tool scripts (`check_closure.py`) into `docs/`.
2. **Brownfield compatibility**: Existing repositories that already have `00`–`11` folders or legacy `docs/arc/03-closure-spec.yaml` keep those paths in place without forced migration; only repair broken links or missing index entries.
3. **CLI Scaffolder & Checker**: Prefer `python3 ~/.agents/skills/arc-plan/scripts/docs_scaffold.py init --repo . --kind <kind> --title <中文名>` to allocate the next `NN` number and update indexes atomically, and `docs_scaffold.py check --repo .` to validate indexes, numbering, and links.

| Category Directory | `docs_scaffold.py --kind` | Canonical Files | Owns (Single Source of Truth) |
|---|---|---|---|
| `docs/00-产品需求/` | `prd` | `NN-<主题>.md` | Product PRD, problem statement, core concept, verifiable capabilities, domain vocabulary, verbatim non-goals, open questions |
| `docs/01-系统设计/` | `design` / `closure` / `quint` / `tla` | `NN-<主题>.md`, `<domain>.closure.yaml`, `<domain>.qnt`, `<domain>.tla` + `.cfg` | Architecture boundaries, data/sequence models, `github_health.py` dependency vet record, R1–R22 closure state machine, and TLA+/Quint formal specs |
| `docs/02-API记录/` | `api` | `NN-<模块>.md` | Human-readable API summary/index linking authoritative `openapi.yaml` / `*.proto` / SQL migrations (`~/.agents/skills/_shared/api-contract.md`) |
| `docs/03-执行任务/` | `task` | `NN-<任务名>.md` | **Single-File Execution Plan** for L2 / cross-session / multi-end tasks (L0/L1 single-session work uses inline brief + `.arc/arc.db`, no `03` file unless requested) |
| `docs/07-测试质量/` | `test` | `NN-<主题>.md`, `业务流/` | Persistent Storyline E2E flow catalogs & verification matrices (`arc-verify`) |
| `docs/10-复盘决策/` | `adr` | `NN-<主题>.md` | ADRs, incident postmortems, performance/security/ops runbooks (absorbs legacy low-frequency `04/05/06/08/09/11` categories when standalone docs are needed) |

---

## 2. Zero-Duplication SSOT & Index Rules (`只链接，不复述`)

1. **One fact, one home**:
   - **Why / What** -> `docs/00-产品需求/`
   - **Architecture / Dependency Vet / Closure State Machine** -> `docs/01-系统设计/` (never spawn separate `01-requirements.md` / `02-business-design.md` / `05-loophole-register.md` / `changelog.md` wrapper files around `<domain>.closure.yaml`!)
   - **Wire Schema** -> `openapi.yaml` / `*.proto` / SQL migrations + `docs/02-API记录/` (BE & FE task slices link here; never copy-paste DTO tables)
   - **Cross-Session Plan & BE/FE Slices** -> `docs/03-执行任务/NN-<任务名>.md` (links `00`/`01`/`02` via relative links)
   - **Live Execution CAS State & Test Baseline** -> Unified TursoDB `.arc/arc.db` (`arc task`, `arc-wave`, `arc testenv init|actor|seed`; `0600` credentials in `.arc/test-credentials.local.json`, never inside `docs/`)
   - **Raw Gate / Audit / Test Logs** -> `.arc/artifacts/` (never pollute `docs/` with raw logs)
2. **Minimalist Indexes**: Only non-empty category folders carry a `README.md` (`# <分类名>` + one `- [NN 标题](NN-标题.md)：一句话定位` line per entry in `NN` order). Update both the category `README.md` and `docs/README.md` in the same pass.
3. **Sub-Card Escalation Threshold**: Keep `docs/03-执行任务/NN-<任务名>.md` as **one cohesive file** by default. Only split into `docs/03-执行任务/NN-<任务名>/` leaf cards when a campaign exceeds `10` leaves or `~300` lines — and still forbid `00-任务索引/` and intermediate `tasks/T01/backend/README.md` wrapper files.

---

## 3. Concise PRD Template (`docs/00-产品需求/NN-<名称>.md`)

Use repository domain terms discovered via `arc idx search` / `arc idx symbol` (one canonical name per concept). Never put implementation task lists inside a PRD.

```markdown
# <项目或需求名称>

## 定位与解决的问题
1～3 句话说明具体用途与要解决的核心问题（禁止空泛套话）。

## 核心概念
单一核心抽象或隐喻。

## 核心功能
1. 可由用户验证的核心能力（3～6 条，按真实范围增减）。

## 主要对象与业务流程
- **主要对象**：沿用仓库已有实体命名。
- **主流程**：输入 -> 核心处理 -> 持久化/事件 -> 可观测结果。

## 约束与明确不做
- 平台/兼容/运行面约束；原样记录用户提出的 `Hold` / `P4` / `明确不做` / `只读` 等范围锁。

## 待确认问题
1. <仅列影响 Schema / 公开接口 / 权限的阻塞问题，最多 3 条> —— 推荐默认：<默认值与理由>

## 事实依据
1. 用户原话 / 既有文档 / `file:line`
```

---

## 4. Single-File Execution Plan Template (`docs/03-执行任务/NN-<任务名>.md`)

Replaces 5 nested directories while preserving **100% of execution rigor** (pre-constraints, non-goals, `P0–P3` priority, `D1–D4` difficulty, separate BE/FE slices, verified `<Context-Queries>`, status lifecycle, and executable acceptance):

- **Status Markers**: `[ ]` planned | `[/]` active | `[?]` code done, awaiting verification/integration | `[x]` `gate.sh check` + reachable runtime proof passed | `[!]` blocked (name blocker & owner) | `[-]` dropped (name reason & restart trigger).
- **Difficulty (`D1–D4`, independent of `P0–P3`)**: `D1` local pattern reuse | `D2` small multi-module or clear API/UI change | `D3` multi-state / concurrency / permission / migration invariant | `D4` key contract or external behavior unsettled (bounded spike/proof slice first).
- **End Separation**: Backend (`T01-BE-01`) and Frontend (`T01-FE-01`) **must** be separate slices linking the same API contract; add `T01-INT-01` only for separate cross-end acceptance.

```markdown
# <任务名称>

## 前置约束与不做范围
- **上游链接**：[需求](../00-产品需求/NN-需求.md) | [设计](../01-系统设计/NN-设计.md) | [接口](../02-API记录/NN-接口.md)
- **明确不做**：<原样保留 Hold / P4 / 只读 / 禁止项>
- **目标面与基线**：环境/分支 `<surface>` | 基线 `HEAD <sha>` | 调研时间 `YYYY-MM-DD`
- **完成定义**：代码路径 + `gate.sh check` PASS + 目标面真实可达验证（文档勾选不等于完成）。

## 分端与波次进度表
| 状态 | 编号 | 所属端 | 优先级 | 难度 | write_scope | 上游依赖与就绪条件 | 验收命令与证据 |
|---|---|---|---|---|---|---|---|
| [ ] | T01-BE-01 | 后端 | P0 | D2（接口与持久化） | `internal/...` | 无 | `go test ./...` |
| [ ] | T01-FE-01 | 前端 | P1 | D1（复用表单组件） | `src/...` | T01-BE-01 契约冻结可先做 UI；真实联调前维持 `[?]` | `vp check && pnpm test` |

## 切片规格

### T01-BE-01 <可验证后端结果>
- **业务目标与行为差异**：具体业务结果、`原有行为 -> 目标行为`、空/错态行为，以及**涉及文件**（路径/符号/路由/表）。
- **删除/收敛副作用（如有）**：若移除旧接口/旧字段/旧规则，写明受影响调用方、兼容期与兜底方案。
- **<Context-Queries>**：`arc idx symbol <Sym> --format ai-md`（编写前实测有命中，严禁占位符）。
- **不要做**：禁止兼容垫片、吞错兜底、修改 `write_scope` 外文件或改弱断言。
- **验收标准**：可执行命令与期望结果 / `Given-When-Then`。
```

---

## 5. R1–R22 Formal Business Closure & TLA+/Quint Models (`docs/01-系统设计/`)

Validate directly via `python3 ~/.agents/skills/arc-plan/scripts/check_closure.py check <spec>`, `gate <spec>`, and `arc verify formal check --repo .`. Export directly via `check_closure.py export-tla|export-quint|export-story <spec> --out <file>`. Optional formal fields: `variables` (bounded ints/bools), transition `effects`, evaluable AST `guard` predicates, arithmetic `invariants[].expr`, `liveness` (`when -> leads_to`, R22 SCC livelock check), and `model_options: { interleave_internal: true, simulate_crash_mid_cascade: true }` (R21). Do **not** copy Python checker scripts into `docs/`.

- **Brownfield Implicit-Invariant Mining (`隐式不变量挖掘建模`)**: When modeling an existing codebase (`find all implicit invariants`), query `arc idx skeleton`, `arc idx impact --prod-only`, `arc idx ast`, and `arc idx search --prod-only` across 5 unwritten assumption surfaces — (1) state & CAS guards (`WHERE status = ?`, terminal finality, paired resource `acquires`/`releases`), (2) conservation & non-negativity (`available + frozen == total`, `balance >= 0`), (3) cross-store / soft-delete / outbox parity, (4) duplicate/out-of-order events & crash mid-cascade, and (5) boundary & tenant-isolation preconditions — and encode every mined assumption into `invariants:` / `.qnt` / `.tla` so `arc-verify` (`~/.agents/skills/arc-verify/references/formal-and-conformance.md` §3) closes it as `PROVED`, `REFUTED` (counterexample), or `BLOCKED`.

```yaml
meta:
  name: <domain-closure>
  version: 1
actors:
  user: { kind: human }          # human | system | external (R7: every actor must be used)
  system: { kind: system }
events:
  create_item: { source: actor } # actor | external | timer | internal (R5: all consumed)
  confirm_item: { source: actor }
  cancel_item: { source: actor }
  timeout_item: { source: timer, after: "30m" } # timer requires `after`
resources:
  item_lock: "占用资源说明"       # R16: balance returns to 0 at every terminal state
requirements:
  REQ-01: "主流程完结"            # R12: 100% covered by scenarios
  REQ-02: "异常取消与超时收敛"
entities:
  order:
    states: [pending, completed, cancelled]
    initial: pending             # R1: single initial state
    terminal: [completed, cancelled] # R1: >=1 terminal, zero outgoing edges
    created_by: { event: create_item, actor: user, acquires: [item_lock] }
    transitions:
      - { id: T1, from: pending, event: confirm_item, actor: user, to: completed, kind: normal, releases: [item_lock], feedback: "展示已完成状态" }
      - { id: T2, from: pending, event: cancel_item, actor: user, to: cancelled, kind: exception, releases: [item_lock], feedback: "展示已取消" }
      - { id: T3, from: pending, event: timeout_item, actor: system, to: cancelled, kind: exception, releases: [item_lock] }
    ignores:                     # R17: explicit late/duplicate handling (@terminal / @others)
      - { event: create_item, states: ["@others"], reason: "幂等键去重" }
      - { event: confirm_item, states: ["@terminal"], reason: "终态幂等拒绝" }
      - { event: cancel_item, states: ["@terminal"], reason: "终态幂等忽略" }
      - { event: timeout_item, states: ["@terminal"], reason: "迟到定时任务空操作" }
    race_policy:                 # R20: required whenever >=2 root events share a non-terminal state
      pending: "数据库 WHERE status='pending' CAS 裁决，败者返回状态冲突"
    fields:                      # R9: every field has writers & readers (trans IDs or @external)
      status: { writers: [T1, T2, T3], readers: ["@查询详情"] }
scenarios:                       # R10/R11: cover 100% transitions + >=1 exception per entity
  S1_happy: { type: normal, entity: order, req: [REQ-01], steps: [T1] }
  S2_cancel: { type: exception, entity: order, req: [REQ-02], steps: [T2] }
  S3_timeout: { type: exception, entity: order, req: [REQ-02], steps: [T3] }
invariants:                      # R14: checked across all reachable global states
  - { id: INV-1, desc: "终态不回退", when: { order: [completed, cancelled] }, then: { order: [completed, cancelled] } }
waivers: []                      # optional: [{ rule, target, reason }]
```
