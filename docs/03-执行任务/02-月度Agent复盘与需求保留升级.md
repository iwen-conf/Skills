# 月度 Agent 复盘与需求保留升级

用户裁决日期：2026-12-06。状态与 CAS 版本以 `.arc/arc.db` 为准。

目标：汇总最近一个月本机可读取的各 Agent 会话，区分执行错误、已授权删除、需求变化和外部故障，升级共享技能及 Agent 说明。

设计、审查和原始脱敏证据位于 `.arc/artifacts/monthly-agent-review-20261206/`。共同时间窗：2026-11-05T16:00:00Z 至 2026-12-06T10:55:25Z。

## 授权范围

- `AGENTS.md`
- `docs/03-执行任务/02-月度Agent复盘与需求保留升级.md`
- `docs/03-执行任务/README.md`
- `skills/_shared/contract.md`
- `skills/_shared/handoff.md`
- `skills/_shared/debugging.md`
- `skills/arc-plan/SKILL.md`
- `skills/arc-code/SKILL.md`
- `skills/arc-verify/SKILL.md`
- `skills/arc-audit/SKILL.md`
- `skills/arc-audit/references/design-and-acceptance.md`
- `skills/check/SKILL.md`
- `skills/lazycat/SKILL.md`
- `hosts/CODEX.md`
- `hosts/CLAUDE.md`
- `hosts/GROK.md`
- `hosts/GEMINI.md`
- `skills/arc-code/scripts/gate.sh`
- `scripts/sync_engine.py`
- `scripts/sync.sh`
- `scripts/arc-wave.py`（交接范围根因修复，保留已有Turso/test_context改动）
- `tests/test_intent_preservation.py`
- `tests/test_skill_gates.py`
- `tests/test_turso_pipeline_and_gates.py`

本机允许更新已管理的技能和 ~/.codex/AGENTS.md、~/.claude/AGENTS.md、~/.grok/AGENTS.md、~/.gemini/GEMINI.md 的本次需求保留说明；保持原环境规则和用户设置。不改业务源码，不提交、推送、部署或替换数据库。

## 保留与验收

- 保留58项初始WIP、已授权删除/迁移、仍有效业务与回归、原库行和用户技能内容。
- 范围和必需检查随任务冻结，check不可漏传就消失；未许可删除阻止通过。
- 同步只更新声明且实际安装的宿主；备份不覆盖，失败可恢复。
- Darwin不编译Rust；必需项未执行或零测试不可成为PASS。
- 复用Python行为测试，独立模拟任务验证需求理解；分层说明源码、产物、安装与运行的证据。

## 执行记录

复盘与独立设计审查已完成，R1-R5补充已冻结。月度覆盖、分类、实际升级和验证证据见 `.arc/artifacts/monthly-agent-review-20261206/REPORT.md`。源代码与本机安装已更新；任务状态与版本由账本及当前 revision-bound receipts 决定。

gate 固定 scope / 必需检查并校验精确删除；声明覆盖既有 JS 模块、Vue/Svelte、Python 类型文件及构建配置。未集成 native runner 的改动不能被另一语言 PASS 遮住，普通 runtime 异常不再算 assertion 红证据。sync 保留既有独立第三方内容，缺管理 pool / 安装宿主挂载时诚实失败，独占备份与 no-clobber 移动防止并发覆盖并给出恢复位置。

六技能保留原描述和 semver，将版本放入标准 `metadata.version`、描述使用 JSON 引号，修复原来两份无效 YAML；既有版本读取方及回归同步更新。独立模拟已实际验证合并保留、授权退役和入口迁移；客户升级确认仍保持 BLOCKED。

本机四份全局说明原字节和权限保留，58 项初始 WIP 中43项原字节未动，15项授权重叠文件保留既有规则/引用/断言。`deep` 的 fuzz/property/mutation 缺工具，已记录 BLOCKED；不据局部回归或文档勾选声称完整 P3 通过，不通过改低门禁或清库收尾。

交接补充：最后实跑发现 `arc-wave handoff` 没有显式scope时把全部dirty文件当成写授权，且该CLI的`--scope`是逗号列表而非gate使用的文件。按原升级授权将既有 `scripts/arc-wave.py` 纳入同一任务，范围由23增至24；原基线、HEAD、58项hash及红记录保留，变更理由写入scope_revisions。省略handoff scope只授予空写范围；显式传合同里的逗号列表并核对packet，dirty_files保持完整状态事实。

## 2026-12-07 全部留存会话补充

用户将复盘范围扩大到本机目前保留的全部 Agent 会话，并要求判断需求表达、Agent 执行、技能与项目设计各自的问题，重点核查昨天使用 `rsync` 上传的原因。本轮明确偏好 `wcp`；它的具体工具身份和本机安装位置仍待核实，不能静默改成 `scp`。

目标：补齐各存储源的全时间结构覆盖，深读可追溯的代表链路；区别有效用户裁决、执行越界、错误完成声明和外部故障。允许变化：复盘 artifacts，以及 `AGENTS.md`、共享 `contract.md`、本任务记录和 Claude/Grok 两份全局说明中准确匹配的传输模板。必须保留：本轮开始的67项WIP、全部原始会话与数据库、此前月度证据/红记录、其余全局规则和权限。验收：来源和缺口可复核、归因有实际请求/动作/结果支持、传输规则读回与文档 gate 通过；不将候选词次数当错误率。

全存量截止 `2026-12-07T00:18:53Z`，无起始时间限制。本轮根会话从新请求行起及本轮研究子会话不计入历史案例。结果位于 `.arc/artifacts/retained-agent-review-20261207/REPORT.md`；本次文档 gate 使用独立基线 `.arc/artifacts/retained-transfer-docs-20261207/`，不覆盖昨日升级任务的验证状态。

本轮只补共享传输约定，纠正“源码同步用 rsync”被泛化为所有上传的模板。没有新增传输实现或安装工具；业务部署、远端复现和 wcp 性能/协议验证不属于已执行结果。昨日任务仍以账本为准，原 deep 缺工具义务没有被本次文档检查替代。

## 2026-12-07 人机对话协作深度审计与技能提炼升级

用户进一步授权从本机全部活跃 Agent 会话（AGY / Cursor / Claude / Codex / Grok，共 1,221 个可读活跃会话、6,108 个真人回合，另对照 DSH 741 流）独立分析人机对话模式，并提炼升级现有 6 技能与门禁机制以优化协作体验。

- **审计产物**：`.arc/artifacts/human-agent-collab-audit-20261207/REPORT.md` 与 `summary.json`（只读脱敏，零凭据落盘）。
- **允许变化（18 个声明路径）**：`AGENTS.md`、本任务文档、`skills/_shared/{contract,handoff}.md`、`skills/{arc-plan,arc-code,arc-verify,arc-audit,check}/SKILL.md`、`skills/arc-audit/references/design-and-acceptance.md`、`skills/arc-code/scripts/gate.sh`、`skills/check/scripts/push_summary.py`、`scripts/arc-wave.py`、`hosts/{CLAUDE,CODEX,GROK,GEMINI}.md`、`tests/test_intent_preservation.py`。
- **提炼升级与机械防线**：
  1. 固化短句输入 30s 预查与多端对称检查、决策分流（禁抛代码符号给用户抉择，提问必讲业务人话）与合同冲突 `[SUPERSEDED YYYY-MM-DD]` 原地修订；
  2. 固化三区自治梯度（绿区连跑不问继续 / 黄区单次人话确认 / 红区交付上限锁死）与多 Agent 无交接包进场 `Peer-WIP` 防互盖；
  3. 落地三项脚本硬门禁：`gate.sh --forbid-pattern <regex>`（冻结扫描改动与整个声明 `scope` 残留私有包装/禁用常量）、`gate.sh --delivery-ceiling <stage>` + `push_summary.py --task <slug> --require-stage <stage>`（机械拦截 `pr_open` 越权合并 `pr_merge` 或未授权推送）、`arc-wave.py handoff --scope @<scope-file>` 与 `status` 同侪 WIP 警示；
  4. 在 `arc-audit` 固化四层服务验收与三方载荷 SHA256 一致性，禁止前端乐观假状态与 DTO/探针名外露；同步至全部 5 个已安装宿主（含 Grok `inline_bundle`）。
- **保留边界与验证**：使用独立门禁基线 `human-agent-collab-upgrade-20261207`；50 项范围外既有 WIP 原字节 SHA-256 保持不变（`wip-before.json` vs `wip-after-verify.json`），不触动 `.arc/arc.db` 与前序证据，不做提交推送。

<Context-Queries>

```bash
arc idx files gate --format json
arc idx skeleton scripts/sync_engine.py tests/test_skill_gates.py --format ai-md
arc idx search 'gate.sh' --profile code --format json
```

</Context-Queries>
