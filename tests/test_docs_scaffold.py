"""Regression tests for skills/arc-plan/scripts/docs_scaffold.py and check_closure.py."""

from __future__ import annotations

import json
import subprocess
import sys
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[1]
DOCS_SCAFFOLD = REPO_ROOT / "skills" / "arc-plan" / "scripts" / "docs_scaffold.py"
CHECK_CLOSURE = REPO_ROOT / "skills" / "arc-plan" / "scripts" / "check_closure.py"


def run_py(script: Path, *args: str) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        [sys.executable, str(script), *args],
        cwd=str(REPO_ROOT),
        capture_output=True,
        text=True,
        check=False,
    )


def test_live_repo_docs_pass_check() -> None:
    res = run_py(DOCS_SCAFFOLD, "check", "--repo", str(REPO_ROOT), "--json")
    assert res.returncode == 0, res.stderr
    payload = json.loads(res.stdout)
    assert payload["ok"] is True
    assert payload["checked_categories"] >= 6
    assert payload["checked_leaves"] >= 11


def test_bootstrap_creates_all_12_categories_and_sub_indexes_idempotently(
    tmp_path: Path,
) -> None:
    res = run_py(DOCS_SCAFFOLD, "bootstrap", "--repo", str(tmp_path), "--json")
    assert res.returncode == 0, res.stderr
    payload = json.loads(res.stdout)
    assert payload["ok"] is True
    assert payload["categories"] == 12

    dirs = sorted(p.name for p in (tmp_path / "docs").iterdir() if p.is_dir())
    assert dirs == [
        "00-产品需求",
        "01-系统设计",
        "02-API记录",
        "03-执行任务",
        "04-性能优化",
        "05-代码治理",
        "06-环境运维",
        "07-测试质量",
        "08-安全审计",
        "09-线上缺陷",
        "10-复盘决策",
        "11-参考备忘",
    ]
    assert (tmp_path / "docs" / "README.md").is_file()
    assert (tmp_path / "docs" / "03-执行任务" / "README.md").is_file()
    assert not (tmp_path / "docs" / "03-执行任务" / "00-任务索引").exists()
    assert (tmp_path / "docs" / "07-测试质量" / "业务流" / "README.md").is_file()

    # Add a custom doc and re-run bootstrap to prove idempotency & zero clobber.
    assert (
        run_py(
            DOCS_SCAFFOLD,
            "init",
            "--repo",
            str(tmp_path),
            "--kind",
            "prd",
            "--title",
            "核心履约需求",
        ).returncode
        == 0
    )
    prd_file = tmp_path / "docs" / "00-产品需求" / "01-核心履约需求.md"
    prd_file.write_text("# 核心履约需求\n自定义正文保留\n", encoding="utf-8")

    res2 = run_py(DOCS_SCAFFOLD, "bootstrap", "--repo", str(tmp_path), "--json")
    assert res2.returncode == 0, res2.stderr
    assert json.loads(res2.stdout)["created_dirs"] == []
    assert "自定义正文保留" in prd_file.read_text(encoding="utf-8")

    chk = run_py(DOCS_SCAFFOLD, "check", "--repo", str(tmp_path), "--json")
    assert chk.returncode == 0, chk.stderr
    assert json.loads(chk.stdout)["checked_categories"] == 12


def test_init_supports_all_15_kinds_and_valid_closure(tmp_path: Path) -> None:
    for kind, title in (
        ("prd", "订单中心改版"),
        ("design", "订单服务架构"),
        ("closure", "订单状态机"),
        ("quint", "订单协议模型"),
        ("tla", "订单TLA规约"),
        ("z3", "订单计费守恒Z3证明"),
        ("api", "订单接口契约"),
        ("task", "订单改版实施"),
        ("perf", "订单查询调优"),
        ("gov", "旧订单包装收敛"),
        ("ops", "订单库零停机迁移"),
        ("test", "订单业务流"),
        ("sec", "订单鉴权与金额审计"),
        ("bug", "超时关单重复释放复盘"),
        ("adr", "采用游标分页"),
        ("ref", "第三方支付回调规格"),
    ):
        res = run_py(
            DOCS_SCAFFOLD,
            "init",
            "--repo",
            str(tmp_path),
            "--kind",
            kind,
            "--title",
            title,
            "--domain",
            "order",
        )
        assert res.returncode == 0, f"{kind} failed: {res.stderr}"

    dirs = sorted(p.name for p in (tmp_path / "docs").iterdir() if p.is_dir())
    assert len(dirs) == 12

    # Default --kind task uses 4-tier tree layout; explicit --layout single increments to 02.
    assert (
        tmp_path / "docs" / "03-执行任务" / "01-订单改版实施" / "README.md"
    ).is_file()
    assert (
        tmp_path / "docs" / "03-执行任务" / "01-订单改版实施" / "00-前置约束.md"
    ).is_file()
    assert (
        tmp_path / "docs" / "03-执行任务" / "01-订单改版实施" / "进度跟踪表.md"
    ).is_file()
    res_single = run_py(
        DOCS_SCAFFOLD,
        "init",
        "--repo",
        str(tmp_path),
        "--kind",
        "task",
        "--layout",
        "single",
        "--title",
        "小步补丁说明",
    )
    assert res_single.returncode == 0, res_single.stderr
    assert (tmp_path / "docs" / "03-执行任务" / "02-小步补丁说明.md").is_file()

    # Second PRD increments NN to 02 without overwriting 01.
    res2 = run_py(
        DOCS_SCAFFOLD,
        "init",
        "--repo",
        str(tmp_path),
        "--kind",
        "prd",
        "--title",
        "售后退款规则",
    )
    assert res2.returncode == 0, res2.stderr
    assert (tmp_path / "docs" / "00-产品需求" / "02-售后退款规则.md").is_file()

    # Validate generated docs index & links.
    chk = run_py(DOCS_SCAFFOLD, "check", "--repo", str(tmp_path))
    assert chk.returncode == 0, chk.stderr

    # Validate generated closure spec passes R1-R22 check_closure.py with 0 errors/warnings.
    closure_path = tmp_path / "docs" / "01-系统设计" / "order.closure.yaml"
    cl = run_py(CHECK_CLOSURE, "check", str(closure_path))
    assert cl.returncode == 0, cl.stdout + cl.stderr
    assert "ERROR=0 WARN=0" in cl.stdout


def test_hierarchical_task_tree_add_leaf_and_status_sync_check(tmp_path: Path) -> None:
    assert (
        run_py(
            DOCS_SCAFFOLD,
            "init",
            "--repo",
            str(tmp_path),
            "--kind",
            "task",
            "--title",
            "订单中心改版",
        ).returncode
        == 0
    )

    be = run_py(
        DOCS_SCAFFOLD,
        "add-leaf",
        "--repo",
        str(tmp_path),
        "--task",
        "01",
        "--group",
        "T01-订单创建与幂等",
        "--end",
        "backend",
        "--leaf-id",
        "T01-BE-01",
        "--title",
        "创建订单接口与库存CAS扣减",
        "--priority",
        "P0",
        "--difficulty",
        "D3",
        "--wave",
        "W1",
        "--scope",
        "internal/order/service.go,internal/order/service_test.go",
        "--depends",
        "W0-CONTRACT: openapi.yaml 已冻结",
        "--frozen",
        "openapi.yaml",
    )
    assert be.returncode == 0, be.stderr

    fe = run_py(
        DOCS_SCAFFOLD,
        "add-leaf",
        "--repo",
        str(tmp_path),
        "--task",
        "01-订单中心改版",
        "--group",
        "T01-订单创建与幂等",
        "--end",
        "frontend",
        "--leaf-id",
        "T01-FE-01",
        "--title",
        "下单表单幂等提交与防重态",
        "--priority",
        "P1",
        "--difficulty",
        "D2",
        "--wave",
        "W2",
        "--scope",
        "web/src/pages/OrderCreate.tsx,web/src/pages/OrderCreate.test.tsx",
        "--depends",
        "T01-BE-01 契约就绪",
    )
    assert fe.returncode == 0, fe.stderr

    task_dir = tmp_path / "docs" / "03-执行任务" / "01-订单中心改版"
    be_card = (
        task_dir
        / "tasks"
        / "T01-订单创建与幂等"
        / "backend"
        / "T01-BE-01-创建订单接口与库存CAS扣减.md"
    )
    fe_card = (
        task_dir
        / "tasks"
        / "T01-订单创建与幂等"
        / "frontend"
        / "T01-FE-01-下单表单幂等提交与防重态.md"
    )
    assert be_card.is_file()
    assert fe_card.is_file()
    be_text = be_card.read_text(encoding="utf-8")
    assert "arc task ensure --id TASK-01-T01-BE-01" in be_text
    assert "--scope @.arc/scope-TASK-01-T01-BE-01.txt" in be_text
    assert "PARALLEL-WT" in be_text
    assert "同风格基准样本对齐（Sample Anchor）" in be_text
    assert "// 其余代码不变" in be_text
    assert (task_dir / "tasks" / "T01-订单创建与幂等" / "README.md").is_file()
    assert (
        task_dir / "tasks" / "T01-订单创建与幂等" / "backend" / "README.md"
    ).is_file()
    assert (
        task_dir / "tasks" / "T01-订单创建与幂等" / "frontend" / "README.md"
    ).is_file()

    ok = run_py(DOCS_SCAFFOLD, "check", "--repo", str(tmp_path), "--json")
    assert ok.returncode == 0, ok.stdout + ok.stderr
    assert json.loads(ok.stdout)["checked_leaves"] == 2

    # Updating only leaf card status without syncing 进度跟踪表.md must fail check.
    be_card.write_text(
        be_card.read_text(encoding="utf-8").replace("状态：`[ ]`", "状态：`[?]`", 1),
        encoding="utf-8",
    )
    mismatch = run_py(DOCS_SCAFFOLD, "check", "--repo", str(tmp_path), "--json")
    assert mismatch.returncode == 1
    err_text = "\n".join(json.loads(mismatch.stdout)["errors"])
    assert "disagrees with 进度跟踪表.md" in err_text

    # Syncing 进度跟踪表.md resolves the error cleanly.
    tracker = task_dir / "进度跟踪表.md"
    tracker.write_text(
        tracker.read_text(encoding="utf-8").replace(
            "| `[ ]` | T01-BE-01 |", "| `[?]` | T01-BE-01 |", 1
        ),
        encoding="utf-8",
    )
    synced = run_py(DOCS_SCAFFOLD, "check", "--repo", str(tmp_path))
    assert synced.returncode == 0, synced.stderr


def test_strict_cards_blocks_placeholders_and_passes_zero_inference_card(
    tmp_path: Path,
) -> None:
    assert (
        run_py(
            DOCS_SCAFFOLD,
            "init",
            "--repo",
            str(tmp_path),
            "--kind",
            "task",
            "--title",
            "支付幂等改造",
        ).returncode
        == 0
    )
    assert (
        run_py(
            DOCS_SCAFFOLD,
            "add-leaf",
            "--repo",
            str(tmp_path),
            "--task",
            "01",
            "--group",
            "T01-支付回调",
            "--end",
            "backend",
            "--leaf-id",
            "T01-BE-01",
            "--title",
            "回调签名校验与幂等落库",
            "--scope",
            "internal/pay/webhook.go,internal/pay/webhook_test.go",
        ).returncode
        == 0
    )

    # Freshly scaffolded card contains template placeholders and must fail --strict-cards.
    strict_fail = run_py(
        DOCS_SCAFFOLD,
        "check",
        "--repo",
        str(tmp_path),
        "--task",
        "01",
        "--strict-cards",
        "--json",
    )
    assert strict_fail.returncode == 1
    errs = "\n".join(json.loads(strict_fail.stdout)["errors"])
    assert "unfilled placeholder" in errs

    # Populate card to zero-inference execution grade for Grok Build.
    card_path = (
        tmp_path
        / "docs"
        / "03-执行任务"
        / "01-支付幂等改造"
        / "tasks"
        / "T01-支付回调"
        / "backend"
        / "T01-BE-01-回调签名校验与幂等落库.md"
    )
    card_path.write_text(
        "# T01-BE-01 回调签名校验与幂等落库\n\n"
        "状态：`[ ]`\n\n"
        "| 属性 | 内容 |\n"
        "|---|---|\n"
        "| 上级工作包 | [T01-BE 工作包（backend）](README.md) |\n"
        "| 战役约束与总表 | [00-前置约束.md](../../../00-前置约束.md) / [进度跟踪表.md](../../../进度跟踪表.md) |\n"
        "| 所属端 / 执行波次 | `backend` / `W1` |\n"
        "| 模型分工 | 规划与终验：高级模型 \\| 按卡施工：Grok（状态上限 `[?]`） |\n"
        "| 优先级 / 难度 | `P0` / `D3`（证据：`internal/pay/webhook.go:42` 缺少幂等键与 CAS） |\n"
        "| 唯一允许写入 `write_scope` | `internal/pay/webhook.go`, `internal/pay/webhook_test.go` |\n"
        "| 冻结只读契约 `--frozen` | `openapi.yaml` |\n\n"
        "## 1. 四项意图、行为差异与保留边界\n"
        "- **目标**：对同一 `event_id` 重复支付回调执行幂等忽略并拒绝无效签名。\n"
        "- **原有行为 -> 目标行为**：原有重复回调会二次入账 -> 目标行为使用 `WHERE status = 'pending'` CAS 与唯一键去重。\n"
        "- **必须保留**：保留既有退款回调路由与 `TestWebhookRefund` 断言。\n"
        "- **删除/收敛副作用**：无删除。\n\n"
        "## 2. 开工门禁冻结命令\n"
        "```bash\n"
        "bash ~/.agents/skills/arc-code/scripts/gate.sh start --task pay-t01-be-01 --scope .arc/scope.txt --require-check tests --delivery-ceiling edit_only\n"
        "```\n\n"
        "## 3. 预验证上下文检索\n"
        "<Context-Queries>\n"
        "```bash\n"
        "arc idx skeleton internal/pay/webhook.go --format ai-md\n"
        "arc idx symbol HandleWebhook --exact --format ai-md\n"
        "```\n"
        "</Context-Queries>\n\n"
        "## 4. 逐步施工清单\n"
        "- [ ] Step 1：修改 `internal/pay/webhook.go:42-88` `HandleWebhook`，先校验 HMAC 签名，失败返回 HTTP 401。\n"
        "- [ ] Step 2：在事务内执行 `UPDATE payments SET status='paid' WHERE id=$1 AND status='pending'`，受影响 0 行按幂等已处理返回 200。\n"
        "- [ ] Step 3：在 `internal/pay/webhook_test.go` 新增 `TestHandleWebhookIdempotentReplay` 与 `TestHandleWebhookBadSig`。\n\n"
        "## 5. 熔断回交红线\n"
        "若现场表结构与本卡不符或连续 2 次修复失败，立即停止修改，标 `[!]` 并 `arc-wave handoff`。\n\n"
        "## 6. 门禁与交接\n"
        "```bash\n"
        "go test ./internal/pay/...\n"
        "bash ~/.agents/skills/arc-code/scripts/gate.sh check --task pay-t01-be-01 --frozen openapi.yaml\n"
        "arc-wave handoff --task pay-t01-be-01 --agent grok --scope 'internal/pay/webhook.go,internal/pay/webhook_test.go' --note 'T01-BE-01 完成，待高级模型验收'\n"
        "```\n",
        encoding="utf-8",
    )

    strict_pass = run_py(
        DOCS_SCAFFOLD,
        "check",
        "--repo",
        str(tmp_path),
        "--task",
        "01",
        "--strict-cards",
        "--json",
    )
    assert strict_pass.returncode == 0, strict_pass.stdout + strict_pass.stderr
    assert json.loads(strict_pass.stdout)["ok"] is True

    # Adding a second active leaf in the SAME wave W1 sharing internal/pay/webhook.go must fail --strict-cards.
    assert (
        run_py(
            DOCS_SCAFFOLD,
            "add-leaf",
            "--repo",
            str(tmp_path),
            "--task",
            "01",
            "--group",
            "T01-支付回调",
            "--end",
            "backend",
            "--leaf-id",
            "T01-BE-02",
            "--title",
            "回调指标埋点",
            "--wave",
            "W1",
            "--scope",
            "internal/pay/webhook.go,internal/pay/metrics.go",
        ).returncode
        == 0
    )
    card2_path = (
        tmp_path
        / "docs"
        / "03-执行任务"
        / "01-支付幂等改造"
        / "tasks"
        / "T01-支付回调"
        / "backend"
        / "T01-BE-02-回调指标埋点.md"
    )
    card2_body = (
        "# T01-BE-02 回调指标埋点\n\n"
        "状态：`[ ]`\n\n"
        "| 属性 | 内容 |\n"
        "|---|---|\n"
        "| 上级工作包 | [T01-BE 工作包（backend）](README.md) |\n"
        "| 所属端 / 执行波次 | `backend` / `{wave}` |\n"
        "| 唯一允许写入 `write_scope` | `internal/pay/webhook.go`, `internal/pay/metrics.go` |\n\n"
        "## 开工门禁\n"
        "```bash\n"
        "bash ~/.agents/skills/arc-code/scripts/gate.sh start --task TASK-01-T01-BE-02 --scope .arc/scope-TASK-01-T01-BE-02.txt --delivery-ceiling edit_only\n"
        "```\n"
        "<Context-Queries>\n```bash\narc idx skeleton internal/pay/metrics.go --format ai-md\n```\n</Context-Queries>\n"
        "- [ ] Step 1：在 `internal/pay/metrics.go:10` 新增回调计数器。\n"
        "- [ ] Step 2：在 `internal/pay/webhook.go:90` 记录计数并补测。\n"
        "熔断：冲突标 `[!]`。\n"
        "```bash\n"
        "bash ~/.agents/skills/arc-code/scripts/gate.sh check --task TASK-01-T01-BE-02\n"
        "arc-wave handoff --task TASK-01-T01-BE-02 --agent grok --scope @.arc/scope-TASK-01-T01-BE-02.txt --note 'done'\n"
        "```\n"
    )
    card2_path.write_text(card2_body.format(wave="W1"), encoding="utf-8")
    overlap_fail = run_py(
        DOCS_SCAFFOLD,
        "check",
        "--repo",
        str(tmp_path),
        "--task",
        "01",
        "--strict-cards",
        "--json",
    )
    assert overlap_fail.returncode == 1
    assert "overlapping write_scope" in "\n".join(
        json.loads(overlap_fail.stdout)["errors"]
    )

    # Serializing T01-BE-02 into W2 resolves the same-wave collision cleanly.
    card2_path.write_text(card2_body.format(wave="W2"), encoding="utf-8")
    overlap_fixed = run_py(
        DOCS_SCAFFOLD,
        "check",
        "--repo",
        str(tmp_path),
        "--task",
        "01",
        "--strict-cards",
        "--json",
    )
    assert overlap_fixed.returncode == 0, overlap_fixed.stdout + overlap_fixed.stderr


def test_check_catches_broken_links_unindexed_duplicates_and_banned_suffix(
    tmp_path: Path,
) -> None:
    assert (
        run_py(
            DOCS_SCAFFOLD,
            "init",
            "--repo",
            str(tmp_path),
            "--kind",
            "prd",
            "--title",
            "首期需求",
        ).returncode
        == 0
    )
    # Reject banned suffix at init time.
    bad_init = run_py(
        DOCS_SCAFFOLD,
        "init",
        "--repo",
        str(tmp_path),
        "--kind",
        "prd",
        "--title",
        "需求最终版",
    )
    assert bad_init.returncode == 2

    prd_dir = tmp_path / "docs" / "00-产品需求"
    (prd_dir / "01-重复编号.md").write_text("# 重复\n", encoding="utf-8")
    (prd_dir / "02-草稿新版.md").write_text("# 新版\n", encoding="utf-8")
    readme = prd_dir / "README.md"
    readme.write_text(
        readme.read_text(encoding="utf-8") + "- [失效链接](99-不存在.md)\n",
        encoding="utf-8",
    )
    chk = run_py(DOCS_SCAFFOLD, "check", "--repo", str(tmp_path), "--json")
    assert chk.returncode == 1
    errors = "\n".join(json.loads(chk.stdout)["errors"])
    assert "broken link '99-不存在.md'" in errors
    assert "duplicate prefix '01-'" in errors
    assert "forbidden suffix '新版'" in errors
    assert "missing from docs/00-产品需求/README.md" in errors


def test_closure_requires_domain_for_chinese_title_and_checks_intra_docs_links(
    tmp_path: Path,
) -> None:
    # Non-ASCII closure title without --domain fails instead of colliding on domain.closure.yaml.
    missing_domain = run_py(
        DOCS_SCAFFOLD,
        "init",
        "--repo",
        str(tmp_path),
        "--kind",
        "closure",
        "--title",
        "订单状态机",
    )
    assert missing_domain.returncode == 2
    assert "--domain" in missing_domain.stderr

    assert (
        run_py(
            DOCS_SCAFFOLD,
            "init",
            "--repo",
            str(tmp_path),
            "--kind",
            "task",
            "--layout",
            "single",
            "--title",
            "订单实施",
        ).returncode
        == 0
    )
    # Inline backtick example link in README must NOT trigger a false positive.
    task_readme = tmp_path / "docs" / "03-执行任务" / "README.md"
    task_readme.write_text(
        task_readme.read_text(encoding="utf-8")
        + "\n示例格式：`[示例](not-a-real-file.md)`\n",
        encoding="utf-8",
    )
    assert run_py(DOCS_SCAFFOLD, "check", "--repo", str(tmp_path)).returncode == 0

    # Broken real intra-docs link inside task body must fail check.
    task_doc = tmp_path / "docs" / "03-执行任务" / "01-订单实施.md"
    task_doc.write_text(
        task_doc.read_text(encoding="utf-8")
        + "\n上游：[不存在](../00-产品需求/99-不存在.md)\n",
        encoding="utf-8",
    )
    bad = run_py(DOCS_SCAFFOLD, "check", "--repo", str(tmp_path), "--json")
    assert bad.returncode == 1
    errors = "\n".join(json.loads(bad.stdout)["errors"])
    assert "broken intra-docs link '../00-产品需求/99-不存在.md'" in errors


def test_api_closure_companion_manifest_passes_when_paired_and_fails_when_orphan(
    tmp_path: Path,
) -> None:
    assert (
        run_py(
            DOCS_SCAFFOLD,
            "init",
            "--repo",
            str(tmp_path),
            "--kind",
            "closure",
            "--title",
            "支付闭环",
            "--domain",
            "pay",
        ).returncode
        == 0
    )
    design_dir = tmp_path / "docs" / "01-系统设计"
    (design_dir / "pay.api-closure.yaml").write_text(
        "schema_version: 1\ndomain: pay\n", encoding="utf-8"
    )
    ok = run_py(DOCS_SCAFFOLD, "check", "--repo", str(tmp_path), "--json")
    assert ok.returncode == 0, ok.stdout + ok.stderr

    # Orphan .api-closure.yaml with no indexed companion spec must still fail check.
    (design_dir / "orphan.api-closure.yaml").write_text(
        "schema_version: 1\ndomain: orphan\n", encoding="utf-8"
    )
    bad = run_py(DOCS_SCAFFOLD, "check", "--repo", str(tmp_path), "--json")
    assert bad.returncode == 1
    assert "orphan.api-closure.yaml" in bad.stdout


def test_tla_companion_cfg_passes_when_tla_indexed_and_fails_when_orphan(
    tmp_path: Path,
) -> None:
    assert (
        run_py(
            DOCS_SCAFFOLD,
            "init",
            "--repo",
            str(tmp_path),
            "--kind",
            "tla",
            "--title",
            "支付规约",
            "--domain",
            "pay",
        ).returncode
        == 0
    )
    design_dir = tmp_path / "docs" / "01-系统设计"
    (design_dir / "pay.cfg").write_text(
        "SPECIFICATION Spec\nINVARIANT SafetyInv\n", encoding="utf-8"
    )
    ok = run_py(DOCS_SCAFFOLD, "check", "--repo", str(tmp_path), "--json")
    assert ok.returncode == 0, ok.stdout + ok.stderr

    (design_dir / "orphan.cfg").write_text(
        "SPECIFICATION Spec\nINVARIANT SafetyInv\n", encoding="utf-8"
    )
    bad = run_py(DOCS_SCAFFOLD, "check", "--repo", str(tmp_path), "--json")
    assert bad.returncode == 1
    assert "orphan.cfg" in bad.stdout
