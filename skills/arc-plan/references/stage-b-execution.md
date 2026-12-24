# Stage B Execution Playbook (`arc-plan`)

Load this playbook **only after** the user confirms Stage A decisions (or when all product/schema/API/authz/compat choices are already deterministic).

## 1. L1-Lite Single-Session Tasks (`4–12` Files)

Compile a structured **4-Anchor Execution Prompt** containing:
1. **任务目标与四项意图**: 目标 / 允许变化 / 必须保留 / 验收。
2. **项目锚点与样本对齐 (`file:line`)**: `1–2` 个仓内基准样本（错误封装、事务/CAS、注释风格、UI 布局）。
3. **分步执行关卡**: 明确文件清单、状态/数据流变化与最脆弱假设。
4. **输出契约与绝对禁止事项**: 禁越界、禁擅改未授权签名/返回结构、禁 `// 其余代码不变` 截断。

## 2. L1/L2 Multi-Leaf Campaigns (`00`–`11` Docs, Formal Closure & Parallel Worktrees)

Load `docs-standard.md` and `task-granularity.md` before authoring cards:

1. **Bootstrap `00`–`11` Docs Tree**:
   ```bash
   python3 "${ARC_SKILLS_DIR:-$HOME/.agents/skills}/arc-plan/scripts/docs_scaffold.py" bootstrap --repo .
   ```
   Preserves brownfield files and creates `00`–`11` + `07-测试质量/业务流/`. Split specs by module via `docs_scaffold.py init` (zero-duplication SSOT links; never copy scripts into `docs/`).
2. **Wave 0 Contract Freeze & `arc testenv`**:
   - Freeze OpenAPI/Proto/SQL contracts per [api-contract.md](../../_shared/api-contract.md).
   - Register reusable TursoDB baselines, role actors (`0600` `.arc/*.local.json`), and seed entities via `arc testenv` ([handoff.md](../../_shared/handoff.md) §4).
3. **Stateful Closure & Formal Modeling Gate**:
   - Extract the transitive business/DB/CAS/`TxManager` closure manifest:
     ```bash
     arc verify scan-closure <api...> --out docs/01-系统设计/<domain>.api-closure.yaml
     ```
   - Model atomic `tx_scopes` vs cross-tx/post-commit splits in `<domain>.closure.yaml` / `.qnt` / `.tla` (mine 5-surface implicit invariants per [formal-and-conformance.md](../../arc-verify/references/formal-and-conformance.md) §3 when requested).
   - Pass both static and formal completeness gates:
     ```bash
     python3 "${ARC_SKILLS_DIR:-$HOME/.agents/skills}/arc-plan/scripts/check_closure.py" gate <spec> [--api-closure <manifest>]
     arc verify formal gate-closure --manifest <manifest> --spec <spec>
     arc verify formal check --repo .
     ```
4. **Build 4-Tier Zero-Inference Leaf Cards (`docs/03-执行任务/NN-<任务名>/`)**:
   - Run `docs_scaffold.py init --kind task` and `docs_scaffold.py add-leaf --mode parallel|serial`.
   - Enforce strict BE/FE/INT separation, disjoint same-wave `PARALLEL-WT` `write_scope` (`1–4` cohesive files), verified `<Context-Queries>`, canonical `file:line` sample anchor, `Step 1..N` surgical edits, `--delivery-ceiling edit_only`, `[!]` circuit-breaker, and `[?]` executor ceiling.
   - Pass strict card check and design review (`DESIGN GO`):
     ```bash
     python3 "${ARC_SKILLS_DIR:-$HOME/.agents/skills}/arc-plan/scripts/docs_scaffold.py" check --repo . --strict-cards --task <NN>
     ```
5. **Dispatch & Convergence Schedule**:
   - Register `arc-wave plan` + `arc task create`.
   - Emit `arc-wave worktree spawn` + per-worktree Grok dispatch prompts.
   - Schedule post-merge `arc-wave worktree merge --delete-worktrees` -> holistic `arc-audit(arch-ui + sec-cost)` -> `accept -> verify -> code -> accept` convergence -> `arc-wave worktree land` + `arc-wave worktree check`.
