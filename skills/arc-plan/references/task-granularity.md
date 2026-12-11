# 高低模型异构分工、两段式需求架构与四锚点零脑补施工规范

本规范专为**“两段式防抢答（先当需求架构师自动采证追问拍板，再当执行者输出）+ 高级模型规划终验 / 低智力模型（如 Grok Build）按卡零脑补施工”**设计，与 `docs_scaffold.py`（`init --kind task` / `add-leaf` / `check --strict-cards`）、`arc-wave`、`gate.sh` 与 `.arc/arc.db` 闭环配合。

---

## 1. 高低模型异构分工协议（角色与权限矩阵）

| 阶段 | 负责模型层 | 主技能与工具 | 唯一职责与硬产出 | 状态与交付权限上限 |
|---|---|---|---|---|
| **阶段 1A：需求架构师采证与反向追问关卡** | **高级模型**（Claude Opus/Sonnet、Codex High、Gemini Pro/Carbon High） | `arc-plan` + `arc idx` | 1. 自动用 `arc idx` + `AGENTS.md` + `host-env.md` 采集项目上下文与 `1–2` 个同风格基准样本（`file:line`），**免去用户手填项目背景**；<br>2. 识别需求盲区、多端对称面（`小说/小店`、`V1/V2`、`T113/RK3506`）与最脆弱假设；<br>3. 存在业务/契约/兼容分叉时，按第 6 节【说人话铁律】输出 `3–5` 个大白话中文 A/B 拍板问题（点名具体文件/功能/库、讲清改哪与不改哪、禁 AI 官腔黑话、附推荐默认）并**立即硬暂停** | **零文件写入**：严禁在用户拍板前抢答生成代码、叶子卡或 `docs/` 目录树 |
| **阶段 1B：四锚点契约编译、精细拆卡与并行波次划分** | **高级模型** | `arc-plan` + `docs_scaffold.py` + `arc-wave plan` + `arc-audit(design)` | 1. 单兵中型任务（`4–12` 文件）输出四锚点分步执行蓝图；大型/异构战役执行 `docs_scaffold.py bootstrap` 初始化 `00`–`11` 目录，冻结 Wave 0 契约与 `arc testenv`；<br>2. `init --kind task` + `add-leaf --mode parallel\|serial` 产出四层任务树与**四锚点零脑补叶子施工卡**（同波 `PARALLEL-WT` 严格互斥 `write_scope`，共享枢纽置入末波 `SERIAL`）；<br>3. 跑通 `docs_scaffold.py check --repo . --strict-cards --task <NN>` 与 `arc-audit(design)` (`DESIGN GO`)，输出 `arc-wave worktree spawn` 与逐波并行派单提示词 | 创建任务 `[ ]`，冻结契约 `--frozen`，严禁把架构/选型判断甩给低模型 |
| **阶段 2：多 Worktree 并行 Grok 按卡零脑补施工** | **低智力执行模型**（多路 Grok Build 并行） | `arc-wave worktree spawn` + `arc-code` + `gate.sh` + `arc-wave handoff` | 1. 高级模型先跑 `arc-wave worktree spawn` 为同波 `PARALLEL-WT` 叶子在 `.arc/worktrees/<campaign>/<TASK_ID>` 派生独立分支并预冻结 `gate.sh start --delivery-ceiling edit_only`；<br>2. 每路 Grok 仅在分配的单个 worktree 内读取 `00-前置约束.md` + 唯一叶子卡、运行 `<Context-Queries>` 与核对**基准样本 (`file:line`)**，按 `Step 1..N` 完整改码（零 `// 其余代码不变` 截断、零未授权签名变更）并跑通 `gate.sh check`；<br>3. 并行 worktree 内**只把自己的叶子卡顶部改为 `[?]`**（不动共享 `进度跟踪表.md` 防合并冲突；单 worktree 串行模式同步两处）并 `arc-wave handoff` 回交 | 仅允许 `[ ] -> [/] -> [?]`（或熔断 `[!]`）；交付上限锁死 `edit_only`；**严禁自标 `[x]`、严禁改 `--frozen` 契约、严禁 commit/push** |
| **阶段 3：合并 Worktree、自动清理子分支与整体审计改进** | **高级模型** | `arc-wave worktree merge` + `arc-audit(arch-ui + sec-cost)` + `arc-code` | 1. 运行 `arc-wave worktree merge --campaign <slug> --wave W1` 校验各子 worktree 的 `write_scope`/删除红线/`gate.sh` 通关回执后 `--no-ff` 合并到 `arc/<campaign>/integrate`，无冲突聚合 `进度跟踪表.md` 为 `[?]`、归档回执并**默认自动删除已合并子 worktree 与 `arc/<campaign>/<TASK_ID>` 分支**；<br>2. 在集成分支上做整体架构/UI/跨叶一致性审计（`arch-ui` + 触发的 `sec-cost`），并由高级模型直接完成跨叶收口与改进 | 仅合并已过 `gate.sh` 且不越界的分支；未合并或脏 worktree 拒绝删除（保护 WIP） |
| **阶段 4：验收-测试-改进-再验收闭环与零残留落地** | **高级模型**（独立会话） | `arc-audit(accept)` -> `arc-verify` -> `arc-code` -> `arc-audit(accept)` -> `arc-wave worktree land` + `check` | 1. 新会话运行真机实跑 `arc-audit(accept)`（复用 `arc testenv` + `acceptance_bundle.py check` + `cost-and-risk-scan.py --diff`）与 `arc-verify --profile standard\|deep`；<br>2. 发现缺陷留存 `before` 证据 -> `arc-code` 根因改进（`gate.sh check`）-> 再跑真机实跑 `accept` + `verify` 循环，直到 `0 FAIL` 后将叶子卡与 `进度跟踪表.md` 晋升为 `[x]`；<br>3. **强制运行 `arc-wave worktree land --campaign <slug>` 与 `arc-wave worktree check`** 将 `arc/<campaign>/integrate` 合入目标分支并删除集成分支，确保 **0 残留 worktree、0 未合并分支**（`gate.sh` 与 `push_summary.py` 在 `commit`/`push` 阶段硬阻断残留）后 `arc task complete` | **唯一有权**将 L1/L2 叶子从 `[?]` 晋升为 `[x]`、合并落地清空临时 worktree/分支并在用户授权后进入 `check` 提交/推送 |

---

## 2. 四层任务树结构与原子粒度硬标准

### 2.1 标准目录层级（`docs/03-执行任务/`）

```text
docs/03-执行任务/
  README.md                               # 唯一分类战役索引（按 NN 列出各战役及进度跟踪表入口）
  NN-<战役名称>/
    README.md                             # 战役总入口：模型分工规程、上游链接、任务组索引
    00-前置约束.md                         # 四项意图、明确不做、宿主边界、冻结契约、熔断红线
    进度跟踪表.md                          # 全战役唯一叶子进度表（与每张叶卡顶部状态强一致）
    tasks/
      T01-<业务任务组名称>/
        README.md                         # L1 业务任务组：端到端业务边界、共享契约与工作包索引
        backend/                          # L2 后端工作包（按需创建，不造空端）
          README.md                       # T01-BE 交付边界、拆分理由与子任务索引
          T01-BE-01-<可验证后端结果>.md     # L3 零脑补叶子施工卡
        frontend/                         # L2 前端工作包（与后端强制物理分卡）
          README.md                       # T01-FE 交付边界、UI/视口约束与子任务索引
          T01-FE-01-<可验证前端结果>.md     # L3 零脑补叶子施工卡
        integration/                      # 可选 L2 跨端联调验收包（不放业务实现代码）
          README.md
          T01-INT-01-<跨端验收旅程>.md
```

- 非前后端工作使用准确命名的工作包目录与标签，例如 `tooling/T01-TOOLS-01-...md`、`cli/T01-CLI-01-...md`、`data/T01-DATA-01-...md`、`embedded/T01-EMB-01-...md`。
- 使用脚手架自动化建树，严禁手拼断链：

```bash
# 1) 初始化战役四层任务树
python3 ~/.agents/skills/arc-plan/scripts/docs_scaffold.py init \
  --repo . --kind task --title "<战役名称>"

# 2) 按组、按端追加零脑补叶子卡（--mode parallel|serial，自动建组/工作包 README 并同步写入进度跟踪表.md）
python3 ~/.agents/skills/arc-plan/scripts/docs_scaffold.py add-leaf \
  --repo . --task "01" --group "T01-订单创建与幂等" --end backend \
  --leaf-id "T01-BE-01" --title "创建订单接口与库存CAS扣减" \
  --priority P0 --difficulty D3 --wave W1 --mode parallel \
  --scope "internal/order/service.go,internal/order/repo.go,internal/order/service_test.go" \
  --depends "W0-CONTRACT: openapi.yaml 已冻结" \
  --frozen "openapi.yaml"

# 3) 填实每张叶卡的样本锚点、file:line、签名、Step 1..N 与实测 <Context-Queries> 后，必须过严格派单门禁
python3 ~/.agents/skills/arc-plan/scripts/docs_scaffold.py check \
  --repo . --strict-cards --task "01"
```

### 2.2 原子粒度硬指标（让低智力模型无需猜架构即可一次写对）

1. **一叶一端一可验证结果**：后端（`BE`）与前端（`FE`）**必须**拆为独立工作包和独立叶子卡，链接同一份 `docs/02-API记录/` 契约；禁止在同一张卡里写“后端+前端”混合勾选框。
2. **文件、并行互斥与逻辑体量硬边界**：单张叶子卡的 `write_scope` 原则上控制在 **`1–4` 个高内聚生产文件 + 对应测试文件**（净增改核心逻辑 `<= ~250` 行），且**同波 `PARALLEL-WT` 叶子卡的 `write_scope` 必须两两不相交**（`docs_scaffold.py check --strict-cards` 与 `arc-wave worktree spawn` 双重拦截重叠路径）。
   - 共同维护**单一不变量**的改动（例如同一状态机的 SQL CAS 与服务层事务）留在同一张卡内，不可人为机械拆散导致中间态破坏；
   - 共享注册枢纽（`router.go`、`main.go`、`wire.go`、`App.tsx`、`package.json`）拆到末波独立的 Hub-Wiring 叶子卡（与 `arc-wave plan` 保持一致）。
3. **难度 `D1–D4` 与优先级 `P0–P3` 独立评定（必须附代码证据）**：
   - `D1`：局部复用既有模式，无契约/数据变化，单测路径明确；
   - `D2`：少量模块或清晰接口/页面改动，边界清晰；
   - `D3`：多状态/权限/并发锁/数据迁移/多调用方不变量——**必须拆到最小不可分不变量，并在叶卡内把 SQL CAS 谓词、锁顺序、错误码写死，不留给低模型推断**；
   - `D4`：关键契约或外部行为尚未探明——**严禁直接下发实现卡**，必须先由高级模型完成探测或拆出有界 Spike 证据卡，探明后再细化实现卡。
4. **以下笼统拆法一律判定不合格（`DESIGN REVISE`）**：
   - 泛泛标题：“实现订单模块”、“重构后端服务”、“补全所有测试”、“优化页面体验”；
   - 范围写目录通配符 `*` 或不写具体文件；
   - `<Context-Queries>` 保留 `<symbol>` 等未实测占位符，或缺少 `file:line` 同风格基准样本锚点；
   - 施工步骤只写“实现业务逻辑”而不写精确 `file:line`、函数签名、异常分支与测试函数名。

---

## 3. 零脑补叶子施工卡 8 项必填要素（融合“四锚点”与 `--strict-cards` 机械校验）

高级模型在将任意叶子卡交给 Grok 等低智力模型前，必须填实以下 8 项且消除所有 `<...>` / `TBD` / `TODO` 占位符：

1. **元数据与模型分工表**：明确 `状态：` `` `[ ]` ``、`所属端 / 波次`、`优先级 / 难度（附 file:line 证据）`、`目标环境与多端对称面`、`前置依赖与就绪条件`、`唯一允许写入 write_scope`、`冻结只读契约 --frozen`。
2. **四项意图、行为差异与保留边界**：写清 `目标`、`原有行为 -> 目标行为`、`必须保留的不变量与既有断言`、`删除/收敛副作用（无删除则显式写“无删除”）`。
3. **开工门禁与账本冻结命令（分步关卡 + `@scope` 单源范围文件）**：可直接复制执行的 `arc-wave status`、`arc task ensure --id TASK-<NN>-<LEAF_ID>`、`cat <<'EOF' > .arc/scope-<ID>.txt` 与 `gate.sh start --task <ID> --scope .arc/scope-<ID>.txt --require-check tests [--forbid-pattern ...] --delivery-ceiling edit_only`。
4. **已实测命中的 `<Context-Queries>`**：高级模型派单前亲自运行过且确认命中目标的 `arc idx skeleton / symbol --exact / impact --prod-only / search --prod-only` 命令。
5. **接口、数据结构、基准样本对齐（锚点 1）与既有复用锚点**：精准锚定 `docs/02-API记录/` 与 `.closure.yaml` 章节，写死函数/结构体/DTO 签名、错误码、SQL CAS 谓词；点名 **`1–2` 个同风格基准样本文件（`file:line`，对齐错误信封/事务 CAS/三段式 Go 注释/UI 布局）** 及**必须复用的仓内既有函数/组件（`file:line`）**。
6. **逐步施工清单（`Step 1..N`）**：至少 2 步且每步精确到 **`文件:行号区间` + `符号名` + `具体逻辑/校验/返回值` + `空态/错态/越权/并发分支` + `需同步的调用点`**。
7. **负向边界（锚点 2）与低模型熔断回交红线（锚点 4）**：明确禁改范围外/`--frozen` 文件、**严禁擅改未在 `Step 1..N` 点名的上下游函数入参签名与返回值结构**、**严禁用 `// 其余代码不变` / `...existing code...` 截断省略任何代码**、禁垫片/吞错/乐观假状态/弱断言；明确**触发即停条件**（事实不符、需跨 scope、或连续 2～3 次修复失败 -> 立即停手同步标 `[!]` 并 `arc-wave handoff`）。
8. **输出契约（锚点 3）、必跑测试、门禁校验与交接指令**：精确点名必补测试文件与测试函数名（正常路径 + 异常/鉴权/边界）、精确测试命令、`gate.sh check --task <ID> [--frozen ...]`、状态同步至 `[?]` 与复用同一份范围文件的 `arc-wave handoff --task <ID> --agent grok --scope @.arc/scope-<ID>.txt` 命令；同一波次并行叶卡的 `write_scope` 必须互不相交。

---

## 4. 标准低模型派单提示词模板（高级模型规划完后直接输出给用户）

完成 `docs_scaffold.py check --repo . --strict-cards --task <NN>` 与 `arc-audit(design)` 后，高级模型先派生并行 worktree，再按波次输出开箱即用的派单指令粘贴给多路 Grok Build 并行执行，最后统一合并并删除 worktree 进入整体审计与验收测试循环：

```bash
# 1) 高级模型为当前波次并行叶卡派生隔离 worktree（不切换主工作区，自动预冻结 gate.sh start --delivery-ceiling edit_only）
arc-wave worktree spawn --repo . --campaign <campaign> --from-task-dir <NN> --wave W1

# 2) 多路 Grok Build 分别在各自的 .arc/worktrees/<campaign>/<TASK_ID> 并行施工并跑通 gate.sh check 后，统一合并、聚合进度表并默认自动删除已合并子 worktree 与子分支
arc-wave worktree merge --repo . --campaign <campaign> --wave W1

# 3) 全部波次合并并通过整体审计 + 验收-测试-改进-再验收 (0 FAIL) 后，强制合入目标分支、删除 integrate 分支并校验 0 残留
arc-wave worktree land --repo . --campaign <campaign>
arc-wave worktree check --repo .
```

```markdown
请在隔离工作树 `.arc/worktrees/<campaign>/<TASK_ID>` 内使用 `arc-code` 严格执行以下单张叶子施工卡（不要读取或修改其他无关任务）：

- 前置约束：`docs/03-执行任务/<NN-战役名>/00-前置约束.md`
- 本次指派叶子卡：`docs/03-执行任务/<NN-战役名>/tasks/<T01-组名>/<end>/<T01-BE-01-标题>.md`

执行纪律（必须逐条遵守）：
1. 先运行叶子卡第 3 节 `<Context-Queries>`，读取第 4 节指定的【同风格基准样本 file:line】，核对已预冻结的 `gate.sh` 范围（`--delivery-ceiling edit_only`）；
2. 严格按第 5 节 `Step 1..N` 施工清单在 `write_scope` 内改码并补齐第 7 节指定测试；严禁改动范围外或 `--frozen` 文件，严禁擅改未授权的上下游函数入参签名与返回值格式，严禁使用 `// 其余代码不变` 省略截断内容，严禁自行发明额外抽象或放宽断言；
3. 跑通测试与 `gate.sh check` 后，并行 worktree 内**仅将本张叶子卡顶部状态改为 `[?]`**（勿修改共享 `进度跟踪表.md`，由 `arc-wave worktree merge` 无冲突聚合；单 worktree 串行模式同步两处；禁止自标 `[x]`、禁止 `git commit` / `git push`），执行卡内 `arc-wave handoff` 交回高级模型合并与终验；
4. 若发现现场代码/表结构与本卡不符、需改范围外文件，或同一错误修复 2～3 次仍失败，立刻停止试探，将本卡标为 `[!]` 并附精确报错行号，立即 `arc-wave handoff` 回交。
```

---

## 5. 用户侧“指哪打哪”三大开箱即用对话提示词（免手贴项目上下文版）

> **核心升级点**：网上的通用元提示词模板要求你每次手动填写 `[项目定位] / [技术栈] / [参考代码]`；而在你的本机工程体系下（已有 `arc idx`、`AGENTS.md`、`_shared/host-env.md`），**应当把“查仓库上下文与找基准样本”甩给 AI 自动完成**，你只需输入一句话粗糙想法（Raw Idea），并在 AI 抛出 A/B 选项后用 `1A 2B 3A，确认` 一秒拍板。

### 5.1 模板一：复杂新需求 / 跨模块改造（两段式“需求架构师 -> 零歧义编译”）

适用于启动中大型功能、多端联动（Go/Rust 后端 + Web `vp+bun` + Android / 板端固件）或拆 Grok 施工卡前：

```markdown
使用 `arc-plan` 进入【阶段 A：需求架构师模式】。
硬禁令：**当前回合绝对禁止修改任何代码、禁止初始化 docs/ 目录树或直接输出成品方案！**

我的初步想法：
[一句话大白话写你想做什么，如：给订单导出加一个异步任务队列，防止大商户导出卡死，并且只读模式下能降级]

请自动通过 `arc idx`、`AGENTS.md` 与 `_shared/host-env.md` 采集本仓上下文，严格按以下 3 节输出后**立即暂停**：
1. **自动锚点与基准样本对齐**：列出你将复用的仓内模块、最匹配的 1~2 个同风格基准样本文件（`file:line`）及涉及的多端对称面/宿主红线（如 `.60` Rust / 远端 PG / `vp+bun`）。
2. **盲区冲突与最脆弱假设**：指出我想法中与现有表结构/状态机/并发锁/只读容灾冲突或遗漏的边界，点名 1 条最脆弱假设（`假设 X；若 X 不成立则 Y`）。
3. **3~5 个“说人话”关键拍板问题（附 A/B 选项与推荐默认）**：严格按【同事当面聊天的大白话】写（遵循第 6 节说人话铁律）：先说清“发现了什么 + 具体改哪（直接点名 `Cargo.toml`/`package.json` 里的第三方库、具体页面/按钮/配置，不塞内部函数/结构体名）+ 哪些不动”，再用直白中文讲清选 A/B 各自具体做什么和有什么直接好处/代价（严禁“调整已锁定的依赖版本 / 兼容回归 / 依赖风险另行处理”这类 AI 官腔黑话）。问完立刻停下等我回复（如 `1A 2B 3A`），收到确认后再编译【四锚点执行提示词 / 四层零脑补叶子卡】。
```

### 5.2 模板二：单会话中型改造（`4~12` 文件高模型单兵直做，轻量分步关卡）

适用于无需拆 12 类 `docs/` 四层树、由单个高级模型（Claude / Codex / Gemini）直接操刀的中型重构或故障自愈（如 `ntbms_t113` 守护/只读降级、Go 服务事务改造）：

```markdown
使用 `arc-code` 处理以下改造，严格启用【四锚点分步关卡】：

需求目标：[一句话描述目标与必须保留的既有行为]

第 1 步（当前回合只做这一步，做完立刻停下等我回复“确认”）：
- 用 `arc idx` 定位 1~2 个【同风格基准样本 `file:line`】（对齐错误处理、事务/CAS、注释与日志规范）；
- 严格按【基准样本与复用项 → 计划新建/修改文件清单 → 核心状态/数据流变化（原有行为 -> 目标行为） → 核心风险点与回滚保护】四节输出，每节列表不超过 5 条。

第 2 步（等我回复“确认”后执行）：
- 用 `gate.sh start --delivery-ceiling edit_only` 锁死上述文件范围；
- 严禁擅改未在清单中声明的上下游函数入参签名与返回值格式，严禁用 `// 其余代码不变` 或 `...` 省略截断任何代码或脚本；
- 跑通对应单测/远端编译（Rust 走 `.60`）与 `gate.sh check`，按【新增 / 删除副作用 / 原有->现在行为 + 涉及文件】汇报。
```

### 5.3 模板三：极短评审 / 查漏补缺（“看一下这个项目 / 评估需求 / 补齐测试”）

适用于你高频使用的项目体检（如 `Authgebra`、`iClassPro`、`mobile A1`）、PDF 需求评估、以及把“未覆盖测试表”转化为全链路实跑闭环：

```markdown
使用 `arc-audit`（或 `arc-verify`）对 [目标目录 / 仓库 / 需求文档 / 未覆盖清单] 做深度核查。
硬禁令：只读不改码；禁止把过期 README 当现状，禁止把主观产品畅想与代码实锤缺陷混写成长文。

请严格按以下【输出契约】三节呈现（每条必附精确 `file:line` 或命令实证，未验证项如实标 `BLOCKED/NOT_RUN`）：
1. **代码实锤现状与文档偏差**（不超过 6 条）：区分「已证实的线上/主干能力」、「过期文档或环境配置错配（如测试地址/只读路径/Mock 假绿）」。
2. **P0 / P1 / P2 阻塞缺陷与风险矩阵**（表格：`级别 | 问题与触发路径 | 业务/资金/稳定性后果 | 精确 file:line`）。
3. **下一步最小闭环行动单**：给出可直接复制进入下一轮 `arc-plan` 或 `arc-verify` 的大白话拍板选项（A：先补高危测试门禁；B：拆四锚点修复施工卡）。
```

---

## 6. 用户侧输出“说人话”铁律（反 AI 官腔 / 反翻译腔，全技能通用）

所有面向用户输出的**提问、A/B 选项、风险提醒、评审结论、验收汇报与推送总结**，都必须像**靠谱同事面对面沟通**一样直白、具体、10 秒看懂；凡是用户读完还要在脑子里“二次翻译”才猜得出你想改什么的句子，一律视为不合格。

### 6.1 三条硬规则

1. **严禁 AI 官腔、公文腔与空洞抽象词**：
   - 拉黑词汇（示例）：`调整已锁定的依赖版本`、`兼容回归`、`依赖风险另行处理`、`契约收敛`、`行为等价性迁移`、`持久化状态演进`、`外部集成契约失效风险`。
   - 替换原则：把抽象名词换成**人话动词 + 具体对象**（例如直接说“把 `Cargo.toml` 里有漏洞的几个第三方库升到安全版本”“改完后把可能报错的地方一起修好测通”“先把旧接口留着，别让旧版 App 直接挂掉”）。
2. **“禁抛内部代码符号” ≠ “把具体东西藏起来”**：
   - **禁止**把用户不关心的内部代码标识符（如 `handleUpdateOrderStatus()`、`SyncWorkerState`、`tx_manager.go:142`、`ERR_CODE_4012`）塞进题干或选项里让人猜；代码定位 `file:line` 放进专门的引用或 `涉及文件` 列。
   - **必须**直接点名用户一眼就懂的工程/产品对象：如 `Cargo.toml` / `package.json` / `go.mod` 里的第三方依赖库、具体页面/按钮/菜单、具体接口路径、某张业务表或某个配置文件。不要为了避开符号把“升级 `Cargo.toml` 里的依赖库”强拗成“调整已锁定的依赖版本”。
3. **A/B 拍板问题三要素（每题让用户 10 秒秒拍板）**：
   - **题干**：一句话说清 **【发现了什么具体事】+【具体要动哪里】+【哪些东西保证不动】**；
   - **选项 A（推荐） / B**：各自用大白话写清 **【选了具体会干嘛】+【有什么直接好处、代价或影响】**；
   - **汇报与三分表同理**：直接写清“改之前怎样 → 改之后怎样”“删了这个会影响谁、什么功能会失效”，不堆砌空洞套话。

### 6.2 反例 vs 正例对照（每次提问前对照自检）

| 场景 | ❌ AI 官腔（不是人话，严禁输出） | ✅ 说人话（同事当面直说，推荐写法） |
|---|---|---|
| **升级依赖库修漏洞** | `3. 是否允许为安全修复调整已锁定的依赖版本？`<br>`A（推荐）：允许必要的安全升级和兼容回归，保留产品版本 2.4.0 与生产配置。`<br>`B：本轮保持依赖版本，只修业务缺陷，依赖风险另行处理。` | `3. 扫出 Cargo.toml 里有几个第三方库带已知安全漏洞，这次要不要顺手把它们升到安全版本？（软件版本还是 2.4.0，线上配置都不动）`<br>`A（推荐）：顺手升到安全版本；如果升级后有不兼容报错，这次一并改好测通。`<br>`B：这次先不动 Cargo.toml 里的依赖库版本，只修功能 Bug，安全漏洞留到下次单独升。` |
| **老接口兼容取舍** | `是否在契约收敛阶段保留历史接口向后兼容垫片以降低调用方迁移成本？`<br>`A：保留兼容层。B：执行强收敛。` | `旧版 App 还在调老接口 /v1/orders，这次改造要不要先留着老接口别删，等大家都升到新版 App 再下掉？`<br>`A（推荐）：先留着老接口，新老一起跑，避免旧版 App 直接报错。`<br>`B：直接删掉老接口、只留新版，旧版 App 必须升级后才能用。` |
| **代码瘦身删疑似旧功能（Bucket C）** | `是否允许移除疑似低频历史业务入口并承担外部集成契约失效风险？`<br>`A：保留入口。B：执行清理。` | `仓库里有个很老的“导出 CSV 旧入口”（页面上早没按钮连它了，但不确定有没有外部脚本还在直接调），这次代码瘦身要不要一起删掉？`<br>`A（推荐）：先留着不删，只清掉确认没人用的死代码，防止把外部定时脚本搞挂。`<br>`B：确认没人用了，直接连这个旧入口一起删干净。` |
