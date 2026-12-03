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
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        check=False,
    )


def test_live_repo_docs_pass_check() -> None:
    res = run_py(DOCS_SCAFFOLD, "check", "--repo", str(REPO_ROOT), "--json")
    assert res.returncode == 0, res.stderr
    payload = json.loads(res.stdout)
    assert payload["ok"] is True
    assert payload["checked_categories"] >= 6


def test_on_demand_init_creates_only_requested_categories_and_valid_closure(
    tmp_path: Path,
) -> None:
    for kind, title in (
        ("prd", "订单中心改版"),
        ("design", "订单服务架构"),
        ("closure", "订单状态机"),
        ("api", "订单接口契约"),
        ("task", "订单改版实施"),
        ("test", "订单业务流"),
        ("adr", "采用游标分页"),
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
        assert res.returncode == 0, res.stderr

    dirs = sorted(p.name for p in (tmp_path / "docs").iterdir() if p.is_dir())
    assert dirs == [
        "00-产品需求",
        "01-系统设计",
        "02-API记录",
        "03-执行任务",
        "07-测试质量",
        "10-复盘决策",
    ]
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

    # Validate generated closure spec passes R1-R20 check_closure.py with 0 errors/warnings.
    closure_path = tmp_path / "docs" / "01-系统设计" / "order.closure.yaml"
    cl = run_py(CHECK_CLOSURE, "check", str(closure_path))
    assert cl.returncode == 0, cl.stdout + cl.stderr
    assert "ERROR=0 WARN=0" in cl.stdout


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
