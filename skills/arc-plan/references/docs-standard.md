# Arc 精细化 12 类 `docs/` 目录架构、模块切分规范与形式化闭环标准

本规范定义 `arc-plan`（配套 `docs_scaffold.py` 与 `check_closure.py`）的完整 `00`–`11` 十二类精细化文档体系、分类内按模块切分与零重复 SSOT 链接原则，以及 R1–R22 / TLA+ / Quint 形式化闭环标准。面向**高级模型规划与终验、低智力模型（如 Grok Build）按卡执行**的协作模式设计；四层执行任务树与零脑补叶子施工卡细则见 [task-granularity.md](task-granularity.md)。

---

## 1. 完整 12 类 `docs/` 目录体系（`00`–`11`）与初始化规程

**硬规则**：
1. **新项目或规范化 `docs/` 请求一键初始化全量 12 类目录**：执行 `python3 ~/.agents/skills/arc-plan/scripts/docs_scaffold.py bootstrap --repo .`，一次性建立 `docs/README.md`、`docs/00-产品需求/` 至 `docs/11-参考备忘/` 全部 12 类目录与职责边界 `README.md`，以及 `arc-verify` 消费的 `docs/07-测试质量/业务流/README.md`。`docs/03-执行任务/README.md` 即为唯一战役总索引，不再额外新建重复的 `00-任务索引/` 壳目录。
2. **存量仓库兼容（Brownfield）**：已有部分分类目录、历史 `00-任务索引/` 或 `docs/arc/03-closure-spec.yaml` 的仓库保留既有目录与文件不强拆；运行 `bootstrap` 为幂等增量补齐缺失分类与索引，不覆盖已有 `README.md` 条目。
3. **目录卫生铁律**：严禁在 `docs/` 根目录新增散落 `.md` 文件；严禁使用 `最终版` / `新版` / `临时版` 后缀；严禁将 `check_closure.py` 等工具脚本拷贝进 `docs/`；严禁在 `docs/` 存放明文口令/令牌或原始 Gate/测试日志（分别归属 `0600` `.arc/*.local.json` 与 `.arc/artifacts/`）。
4. **CLI 单源模板生成与校验**：新增文档统一由 `python3 ~/.agents/skills/arc-plan/scripts/docs_scaffold.py init --repo . --kind <kind> --title <中文标题> [--domain <slug>]` 生成权威模板骨架，四层任务叶子卡走 `add-leaf`，变更后统一走 `docs_scaffold.py check --repo .`（派单给低智力模型前必跑 `--strict-cards`）。

| 标准分类目录 | `docs_scaffold.py --kind` | 规范文件形态 | 唯一事实源边界（SSOT） |
|---|---|---|---|
| `docs/00-产品需求/` | `prd` | `NN-<业务域>.md` | 按业务域拆分的产品 PRD、用户故事、领域术语表、核心规则、明确不做（`Hold`/`P4`/`只读`）与待确认阻塞项 |
| `docs/01-系统设计/` | `design` / `closure` / `quint` / `tla` | `NN-<子系统>.md`、`<domain>.closure.yaml`、`<domain>.api-closure.yaml`、`<domain>.qnt`、`<domain>.tla` + `.cfg` | 按子系统拆分的架构边界、模块职责、数据/时序模型、`github_health.py` 选型记录、API 递归闭包清单、R1–R23 闭环模型与 TLA+/Quint 形式化规约 |
| `docs/02-API记录/` | `api` | `NN-<模块接口>.md` | 按业务模块拆分的接口契约索引、鉴权/幂等/并发与错误码规范（链接权威 `openapi.yaml` / `*.proto` / SQL migrations） |
| `docs/03-执行任务/` | `task` + `add-leaf` | `NN-<任务名>/{README.md, 00-前置约束.md, 进度跟踪表.md, tasks/T01-...}` | 面向高低模型分工的四层执行任务树与**一叶一卡零脑补施工单**（详规见 [task-granularity.md](task-granularity.md)） |
| `docs/04-性能优化/` | `perf` | `NN-<优化专题>.md` | Amdahl 瓶颈剖析、SQL/索引调优、内存/并发/UI 响应优化方案、等价性证明与 `Before -> After` 实测基线 |
| `docs/05-代码治理/` | `gov` | `NN-<治理专题>.md` | 技术债台账、安全瘦身（Bucket A/B/C 分桶与行为保留基线）、分层重构与废弃接口下线方案 |
| `docs/06-环境运维/` | `ops` | `NN-<运维或迁移>.md` | CI/CD 流水线（CNB 等）、Kiri 容器拓扑、Expand-Migrate-Contract 零停机迁移演练、4 层守护验证与回滚 Runbook |
| `docs/07-测试质量/` | `test` | `NN-<测试专题>.md`、`业务流/` | 测试总体策略、Storyline E2E 6D `业务流/` 目录、34 项多语言验证矩阵与 `arc testenv` 种子基线说明 |
| `docs/08-安全审计/` | `sec` | `NN-<安全或成本>.md` | 鉴权与多租户隔离模型、AppSec 反证威胁分析、资金 CAS 审计、LLM/云成本 FinOps 边界与整改闭环 |
| `docs/09-线上缺陷/` | `bug` | `NN-<缺陷复盘>.md` | 线上故障与历史 Bug 根因档案（症状 -> `file:line` 根因 -> `gate.sh red` 复现 -> 属性测试沉淀 -> 同类扫雷） |
| `docs/10-复盘决策/` | `adr` | `NN-<决策或复盘>.md` | 架构决策记录（ADR）、技术取舍拍板、阶段复盘与防复发自动化门禁 |
| `docs/11-参考备忘/` | `ref` | `NN-<参考主题>.md` | 第三方平台协议规范、硬件/外设资料、外部对接备忘与会议裁决纪要 |

---

## 2. 分类内细粒度模块切分与零重复 SSOT 链接原则（`拆细模块，只链不抄`）

**划分细致不等于复制粘贴**。每份事实只在一个主目录落盘，跨目录一律使用相对链接：

1. **按业务域/子系统细切，禁止巨型混合文档**：
   - `docs/00-产品需求/`：每个独立业务域或大型需求单独成文（如 `01-订单履约.md`、`02-退款售后.md`、`03-权限与多租户.md`），禁止把多个无关子系统混写在一篇空泛总览里，也不得把代码实现清单写进 PRD。
   - `docs/01-系统设计/`：按核心子系统与领域模型拆分（如 `01-订单服务架构.md`、`02-库存扣减与CAS并发模型.md`、`order.closure.yaml`）；严禁围绕单个 `.closure.yaml` 再造冗余壳文档。
   - `docs/02-API记录/`：按业务模块拆分接口索引（如 `01-订单接口契约.md`、`02-支付回调契约.md`），锚定仓库权威 `openapi.yaml` / `*.proto` / SQL migrations，前后端叶子任务卡统一链接同一章节，绝不重复抄写大段 DTO 表。
   - `docs/03-执行任务/`：默认使用四层目录树 + 一叶一卡零脑补施工单（详规见 [task-granularity.md](task-granularity.md)），仅极小单切片草稿允许显式传 `--layout single`。
   - `docs/04`–`11`：性能优化、代码瘦身、环境运维、测试质量、安全/成本审计、线上缺陷、ADR 决策与参考备忘严格各归其位，禁止全堆进 `10-复盘决策/`。
2. **动态状态归 TursoDB，原始日志归 `.arc/artifacts/`**：
   - 实时任务 CAS 状态（`arc task ensure|transition|complete`）、波次交接包（`.arc/handoff/`）与测试环境基线（`arc testenv`）统一存于 `.arc/arc.db`（明文凭据仅存 `0600` `.arc/*.local.json`）；
   - Gate / Audit / 测试原始日志与截图统一存于 `.arc/artifacts/`。
3. **精准两级索引同步**：
   - 每个 `DD-*` 分类目录维护唯一 `README.md`（按 `NN` 顺序每项一行 `- [NN 标题](目标)：一句话定位`）；
   - `docs/README.md` 索引全部活跃分类目录；新增或重命名文档必须在同一次编辑中同步更新分类 `README.md` 与 `docs/README.md`，并以 `docs_scaffold.py check --repo .` 验证零断链。

---

## 3. 各分类文档必填质量清单（模板由 `docs_scaffold.py init` 单源生成）

> 避免在参考文档中重复抄写与 `docs_scaffold.py` 相同的空模板骨架（零漂移 SSOT）：新建文档一律运行 `docs_scaffold.py init --repo . --kind <kind> --title <标题>` 生成骨架，并按以下要素填实仓库真实证据：

- **`00-产品需求`（`prd`）**：使用 `arc idx` 发现的仓内规范实体术语表（禁混用旧称）；每条能力写明 `角色 -> 动作 -> 持久化/事件 -> 可观测结果`；列出异常/空态/越权预期；原样保留 `Hold`/`P4`/`只读`/`明确不做`；阻塞问题不超过 3 条且附推荐默认。
- **`01-系统设计`（`design`）**：写明模块边界与单向依赖、通过 `arc idx` 实查的既有可复用 helper/组件（`file:line`）、核心数据模型/索引/CAS 谓词、`github_health.py` 依赖选型表、删除副作用及单一最脆弱假设（`assumes X; if X fails, Y`）。
- **`02-API记录`（`api`）**：锚定仓库权威 `openapi.yaml` / `*.proto` / SQL migrations，列出 Method/Path、Auth Scope、幂等与 CAS 约束、DTO 名称与错误码（`400/401/403/409`），供前后端叶子卡统一引用。
- **`04`–`11` 专项文档（`perf` / `gov` / `ops` / `test` / `sec` / `bug` / `adr` / `ref`）**：均须带 `HEAD` 基线与实测/实查证据（`perf` 含 `Before -> After`、`gov` 含 Bucket A/B/C 分桶与保留基线、`ops` 含 Expand-Migrate-Contract 与回滚预案、`test` 含 6D 业务流与 `arc testenv`、`sec` 含分域反证、`bug` 含 `gate.sh red` 复现与属性测试沉淀、`adr` 含退出条件）。

---

## 4. R1–R23 形式化业务闭环、API 递归闭包对账与 TLA+/Quint 模型（`docs/01-系统设计/`）

直接运行 `python3 ~/.agents/skills/arc-plan/scripts/check_closure.py check <spec> [--api-closure <domain>.api-closure.yaml]`、`gate <spec>` 与 `arc verify formal check --repo .` 校验，并通过 `check_closure.py export-tla|export-quint|export-story <spec> --out <file>` 导出。支持可选形式化字段：`variables`（有界整数/布尔）、迁移 `effects`、可求值 AST `guard` 谓词、算术 `invariants[].expr`、`liveness`（`when -> leads_to`，R22 SCC 活锁检查）、`model_options: { interleave_internal: true, simulate_crash_mid_cascade: true }`（R21）、`tx_scopes`（R23：将同一 `TxManager` 原子域内的确定性多表写入聚合为单个原子 Action 导出到 TLA+/Quint，仅在 `post_commit_emits` / 跨事务切分点展开交错与崩溃点）与 `code_bindings`。严禁将 Python 校验脚本拷贝进 `docs/`。

- **API 入口全链路闭包提取与零遗漏对账**：凡涉及有状态 HTTP/gRPC API、资金/库存 CAS 或跨事务异步联动的模块，先跑 `arc verify scan-closure <api-or-handler...> --out docs/01-系统设计/<domain>.api-closure.yaml` 递归到底提取有序业务链、逐层 DB 读写/CAS、多跳外键耦合表与 `TxManager` 边界，再跑 `arc verify formal gate-closure --manifest docs/01-系统设计/<domain>.api-closure.yaml --spec docs/01-系统设计/<domain>.closure.yaml` 完成 `G1`–`G6` 零遗漏对账（细则单源见 [formal-and-conformance.md](../../arc-verify/references/formal-and-conformance.md) §2–§3；`<domain>.api-closure.yaml` 与已索引的同域 `.closure.yaml`/`.qnt`/`.tla` 配对自动通过 `docs_scaffold.py check`）。

- **存量隐式不变量挖掘建模（`隐式不变量` / `find all implicit invariants`）**：对既有代码库建模时，使用 `arc idx skeleton`、`arc idx impact --prod-only`、`arc idx ast` 与 `arc idx search --prod-only` 系统扫描 5 类隐式假设面——(1) 状态机与 CAS 守卫（`WHERE status = ?`、终态不可逆、成对资源 `acquires`/`releases`），(2) 守恒与非负（`available + frozen == total`、`balance >= 0`），(3) 跨存储 / 软删除 / Outbox 一致性，(4) 重复/乱序事件与级联中途崩溃，(5) 边界与多租户隔离前提——将全部挖掘出的假设编码进 `invariants:` / `.qnt` / `.tla`，交由 `arc-verify`（参见 [formal-and-conformance.md](../../arc-verify/references/formal-and-conformance.md) §3）闭环裁定为 `PROVED`、`REFUTED`（可执行反例）或 `BLOCKED`。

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
