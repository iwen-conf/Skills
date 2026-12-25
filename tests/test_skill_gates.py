"""Regression tests for gate.sh (--frozen, Go legacy boundary, JSX a11y), arc-wave.py, and sync.sh."""

from __future__ import annotations

import json
import os
import shutil
import subprocess
import sys
from pathlib import Path
from typing import Any, cast

REPO_ROOT = Path(__file__).resolve().parents[1]
GATE_SH = REPO_ROOT / "skills" / "arc-code" / "scripts" / "gate.sh"
ARC_WAVE = REPO_ROOT / "scripts" / "arc-wave.py"
SYNC_SH = REPO_ROOT / "scripts" / "sync.sh"


def run_cmd(cwd: Path, *cmd: str) -> subprocess.CompletedProcess[str]:
    # Existing feature fixtures authorize their whole temp repo; scope-negative cases are separate.
    if cmd[:3] == ("bash", str(GATE_SH), "start"):
        scope = cwd / ".arc/fixture-scope.txt"
        scope.parent.mkdir(parents=True, exist_ok=True)
        scope.write_text("*\n")
        cmd = (*cmd, "--scope", str(scope))
    return subprocess.run(
        list(cmd),
        cwd=str(cwd),
        capture_output=True,
        text=True,
        check=False,
    )


def init_git_repo(repo: Path) -> None:
    assert run_cmd(repo, "git", "init", "-b", "main").returncode == 0
    assert run_cmd(repo, "git", "config", "user.name", "Tester").returncode == 0
    assert (
        run_cmd(repo, "git", "config", "user.email", "tester@example.com").returncode
        == 0
    )


def test_gate_frozen_contract_blocks_edits(tmp_path: Path) -> None:
    init_git_repo(tmp_path)
    (tmp_path / "openapi.yaml").write_text("openapi: 3.1.0\n", encoding="utf-8")
    (tmp_path / "app.txt").write_text("hello\n", encoding="utf-8")
    assert run_cmd(tmp_path, "git", "add", ".").returncode == 0
    assert run_cmd(tmp_path, "git", "commit", "-m", "init").returncode == 0

    assert (
        run_cmd(tmp_path, "bash", str(GATE_SH), "start", "--task", "t1").returncode == 0
    )

    # Editing non-frozen file passes with --frozen openapi.yaml.
    (tmp_path / "app.txt").write_text("hello world\n", encoding="utf-8")
    ok = run_cmd(
        tmp_path,
        "bash",
        str(GATE_SH),
        "check",
        "--task",
        "t1",
        "--frozen",
        "openapi.yaml",
    )
    assert ok.returncode == 0, ok.stdout + ok.stderr
    assert "frozen: PASS" in ok.stdout

    # Touching frozen contract fails gate.sh check.
    (tmp_path / "openapi.yaml").write_text("openapi: 3.1.1\n", encoding="utf-8")
    bad = run_cmd(
        tmp_path,
        "bash",
        str(GATE_SH),
        "check",
        "--task",
        "t1",
        "--frozen",
        "openapi.yaml",
    )
    assert bad.returncode == 1
    assert "frozen: FAIL" in bad.stdout
    assert "openapi.yaml" in bad.stdout
    reports = sorted(
        (tmp_path / ".arc" / "artifacts" / "t1" / "reports").glob("gate-*.txt")
    )
    assert reports, "expected gate report receipt"
    assert "frozen=openapi.yaml" in reports[-1].read_text(encoding="utf-8")


def test_gate_detects_nested_iwen_go_module_under_literal_pathspecs(
    tmp_path: Path,
) -> None:
    repo = tmp_path / "monorepo"
    repo.mkdir()
    init_git_repo(repo)
    sub = repo / "tools" / "sub"
    sub.mkdir(parents=True)
    (sub / "go.mod").write_text(
        "module github.com/iwen-conf/sub\n\ngo 1.24\n", encoding="utf-8"
    )
    assert run_cmd(repo, "git", "add", ".").returncode == 0
    assert run_cmd(repo, "git", "commit", "-m", "init").returncode == 0
    assert run_cmd(repo, "bash", str(GATE_SH), "start", "--task", "sub").returncode == 0

    (sub / "svc.go").write_text(
        "package sub\n\n// Run executes work.\nfunc Run() int {\n\treturn 1\n}\n",
        encoding="utf-8",
    )
    res = run_cmd(repo, "bash", str(GATE_SH), "check", "--task", "sub")
    assert res.returncode == 1
    assert "go-comments: FAIL" in res.stdout
    assert "3-part comment" in res.stdout


def test_gate_go_comments_respects_iwen_vs_external_repo_boundary(
    tmp_path: Path,
) -> None:
    # 1. External third-party Go repo: standard GoDoc passes without Chinese headers.
    ext_repo = tmp_path / "ext"
    ext_repo.mkdir()
    init_git_repo(ext_repo)
    (ext_repo / "go.mod").write_text(
        "module example.com/oss\n\ngo 1.24\n", encoding="utf-8"
    )
    assert run_cmd(ext_repo, "git", "add", ".").returncode == 0
    assert run_cmd(ext_repo, "git", "commit", "-m", "init").returncode == 0
    assert (
        run_cmd(
            ext_repo,
            "bash",
            str(GATE_SH),
            "start",
            "--task",
            "ext",
            "--require-check",
            "go-comments",
        ).returncode
        == 0
    )

    (ext_repo / "math.go").write_text(
        "package oss\n\n// Add sums two integers.\nfunc Add(a, b int) int {\n\treturn a + b\n}\n",
        encoding="utf-8",
    )
    ok_ext = run_cmd(ext_repo, "bash", str(GATE_SH), "check", "--task", "ext")
    assert ok_ext.returncode == 0, ok_ext.stdout + ok_ext.stderr
    assert "go-comments: PASS" in ok_ext.stdout

    # Missing GoDoc on exported func still fails in external repo.
    (ext_repo / "math.go").write_text(
        "package oss\n\nfunc Add(a, b int) int {\n\treturn a + b\n}\n",
        encoding="utf-8",
    )
    bad_ext = run_cmd(ext_repo, "bash", str(GATE_SH), "check", "--task", "ext")
    assert bad_ext.returncode == 1
    assert "go-comments: FAIL" in bad_ext.stdout

    # 2. iwen-conf repo: enforces strict 3-part Chinese headers.
    iwen_repo = tmp_path / "iwen"
    iwen_repo.mkdir()
    init_git_repo(iwen_repo)
    (iwen_repo / "go.mod").write_text(
        "module github.com/iwen-conf/demo\n\ngo 1.24\n", encoding="utf-8"
    )
    assert run_cmd(iwen_repo, "git", "add", ".").returncode == 0
    assert run_cmd(iwen_repo, "git", "commit", "-m", "init").returncode == 0
    assert (
        run_cmd(iwen_repo, "bash", str(GATE_SH), "start", "--task", "iwen").returncode
        == 0
    )

    (iwen_repo / "svc.go").write_text(
        "package demo\n\n// Add sums two integers.\nfunc Add(a, b int) int {\n\treturn a + b\n}\n",
        encoding="utf-8",
    )
    bad_iwen = run_cmd(iwen_repo, "bash", str(GATE_SH), "check", "--task", "iwen")
    assert bad_iwen.returncode == 1
    assert "go-comments: FAIL" in bad_iwen.stdout
    assert "3-part comment" in bad_iwen.stdout


def test_gate_web_ui_a11y_blocks_static_div_onclick(tmp_path: Path) -> None:
    init_git_repo(tmp_path)
    (tmp_path / "README.md").write_text("# ui\n", encoding="utf-8")
    assert run_cmd(tmp_path, "git", "add", ".").returncode == 0
    assert run_cmd(tmp_path, "git", "commit", "-m", "init").returncode == 0
    assert (
        run_cmd(tmp_path, "bash", str(GATE_SH), "start", "--task", "ui").returncode == 0
    )

    (tmp_path / "Button.tsx").write_text(
        "export function Bad() {\n  return <div onClick={() => console.log(1)}>Go</div>;\n}\n",
        encoding="utf-8",
    )
    res = run_cmd(tmp_path, "bash", str(GATE_SH), "check", "--task", "ui")
    assert res.returncode == 1
    assert "web-ui-a11y: FAIL" in res.stdout


def test_arc_wave_plan_separates_contracts_and_hubs(tmp_path: Path) -> None:
    init_git_repo(tmp_path)
    (tmp_path / "openapi.yaml").write_text("openapi: 3.1.0\n", encoding="utf-8")
    (tmp_path / "router.go").write_text("package app\n", encoding="utf-8")
    (tmp_path / "a.go").write_text("package app\n", encoding="utf-8")
    (tmp_path / "b.go").write_text("package app\n", encoding="utf-8")
    assert run_cmd(tmp_path, "git", "add", ".").returncode == 0
    assert run_cmd(tmp_path, "git", "commit", "-m", "init").returncode == 0

    res = run_cmd(
        tmp_path,
        sys.executable,
        str(ARC_WAVE),
        "plan",
        "--repo",
        str(tmp_path),
        "--json",
        "openapi.yaml",
        "a.go",
        "b.go",
        "router.go",
    )
    assert res.returncode == 0, res.stderr
    waves = json.loads(res.stdout)["waves"]
    kinds = [w["kind"] for w in waves]
    assert kinds[0] == "contract-freeze"
    assert kinds[-1] == "hub-wiring"


def test_sync_check_passes_on_live_repo() -> None:
    res = run_cmd(REPO_ROOT, "bash", str(SYNC_SH), "--check")
    assert res.returncode == 0, res.stdout + res.stderr
    assert "OK: validated 6 lean skills" in res.stdout


def _read_frontmatter_description(skill_path: Path) -> str:
    lines = skill_path.read_text(encoding="utf-8").splitlines()
    assert len(lines) <= 80, f"{skill_path} exceeds 80-line budget ({len(lines)})"
    for line in lines[1:10]:
        if line.startswith("description:"):
            desc = json.loads(line.split("description:", 1)[1].strip())
            assert isinstance(desc, str)
            assert "<" not in desc and ">" not in desc
            return desc
    raise AssertionError(f"missing frontmatter description in {skill_path}")


def test_high_leverage_playbooks_and_skill_contracts() -> None:
    for skill_md in sorted((REPO_ROOT / "skills").glob("*/SKILL.md")):
        _read_frontmatter_description(skill_md)

    code_skill = REPO_ROOT / "skills" / "arc-code" / "SKILL.md"
    code_desc = _read_frontmatter_description(code_skill)
    code_body = code_skill.read_text(encoding="utf-8")
    assert "100x faster" in code_desc
    assert "delete half the codebase" in code_desc
    assert "references/refactor-and-db.md" in code_body

    verify_skill = REPO_ROOT / "skills" / "arc-verify" / "SKILL.md"
    verify_desc = _read_frontmatter_description(verify_skill)
    verify_body = verify_skill.read_text(encoding="utf-8")
    for token in (
        "历史Bug转属性测试",
        "property test",
        "隐式不变量",
        "implicit invariants",
        "counterexamples",
    ):
        assert token in verify_desc, f"missing {token!r} in arc-verify description"
    assert "references/code-testing-catalog.md" in verify_body
    assert "references/formal-and-conformance.md" in verify_body

    plan_desc = _read_frontmatter_description(
        REPO_ROOT / "skills" / "arc-plan" / "SKILL.md"
    )
    assert "隐式不变量" in plan_desc
    assert "implicit invariants" in plan_desc

    audit_desc = _read_frontmatter_description(
        REPO_ROOT / "skills" / "arc-audit" / "SKILL.md"
    )
    assert "代码瘦身" in audit_desc
    assert "删冗余代码" in audit_desc

    refactor_doc = (
        REPO_ROOT / "skills" / "arc-code" / "references" / "refactor-and-db.md"
    ).read_text(encoding="utf-8")
    for token in (
        "make this 100x faster",
        "Before -> After",
        "differential",
        "delete half the codebase without breaking anything",
        "Bucket A",
        "Bucket B",
        "Bucket C",
        "--allow-delete",
        "--forbid-pattern",
    ):
        assert token in refactor_doc, f"missing {token!r} in refactor-and-db.md"

    catalog_doc = (
        REPO_ROOT / "skills" / "arc-verify" / "references" / "code-testing-catalog.md"
    ).read_text(encoding="utf-8")
    for token in (
        "turn every bug we've ever fixed into a property test",
        "git log",
        "seed",
        "FAIL",
    ):
        assert token in catalog_doc, f"missing {token!r} in code-testing-catalog.md"

    formal_doc = (
        REPO_ROOT / "skills" / "arc-verify" / "references" / "formal-and-conformance.md"
    ).read_text(encoding="utf-8")
    for token in (
        "find all implicit invariants, formally prove them or find counterexamples",
        "PROVED",
        "REFUTED",
        "BLOCKED",
        "SPECIFICATION_GAP",
        "scan-closure",
        "gate-closure",
        "UNRESOLVED_DYNAMIC_EDGE",
    ):
        assert token in formal_doc, f"missing {token!r} in formal-and-conformance.md"
    assert "scan-closure" in verify_body and "gate-closure" in verify_body
    plan_body = (REPO_ROOT / "skills" / "arc-plan" / "SKILL.md").read_text(
        encoding="utf-8"
    )
    assert "scan-closure" in plan_body and "gate-closure" in plan_body

    audit_doc = (
        REPO_ROOT / "skills" / "arc-audit" / "references" / "appsec-and-review.md"
    ).read_text(encoding="utf-8")
    for token in ("Bucket A", "Bucket B", "Bucket C"):
        assert token in audit_doc, f"missing {token!r} in appsec-and-review.md"

    contract_doc = (REPO_ROOT / "skills" / "_shared" / "contract.md").read_text(
        encoding="utf-8"
    )
    for token in (
        "说人话/禁官腔",
        "Cargo.toml",
        "调整已锁定的依赖版本",
        "发现什么 + 具体改哪 + 啥不动",
    ):
        assert token in contract_doc, f"missing {token!r} in contract.md"

    granularity_doc = (
        REPO_ROOT / "skills" / "arc-plan" / "references" / "task-granularity.md"
    ).read_text(encoding="utf-8")
    for token in (
        "说人话”铁律",
        "反例 vs 正例对照",
        "调整已锁定的依赖版本",
        "Cargo.toml",
    ):
        assert token in granularity_doc, f"missing {token!r} in task-granularity.md"


def prepare_bun_gate(repo: Path, with_tests: bool = True) -> None:
    init_git_repo(repo)
    (repo / "package.json").write_text(
        json.dumps({"scripts": {"test": "bun test --pass-with-no-tests"}})
    )
    (repo / "value.mjs").write_text("export const value = 1;\n")
    if with_tests:
        (repo / "value.test.mjs").write_text(
            'import { test, expect } from "bun:test";\n'
            'import { writeFileSync } from "node:fs";\n'
            'import { value } from "./value.mjs";\n'
            'test("declared runner executes", () => {\n'
            "  expect(value).toBe(2);\n"
            '  writeFileSync(".arc/bun-executed.txt", "executed");\n'
            "});\n"
        )
    assert run_cmd(repo, "git", "add", ".").returncode == 0
    assert run_cmd(repo, "git", "commit", "-m", "fixture").returncode == 0
    assert (
        run_cmd(
            repo,
            "bash",
            str(GATE_SH),
            "start",
            "--task",
            "bun",
            "--require-check",
            "tests",
        ).returncode
        == 0
    )
    (repo / "value.mjs").write_text("export const value = 2;\n")


def test_gate_runs_declared_bun_script_without_vitest(tmp_path: Path) -> None:
    assert shutil.which("bun"), "actual Bun is required for this regression"
    prepare_bun_gate(tmp_path)
    result = run_cmd(tmp_path, "bash", str(GATE_SH), "check", "--task", "bun")
    assert result.returncode == 0, result.stdout + result.stderr
    assert "tests(js): PASS" in result.stdout
    assert (tmp_path / ".arc/bun-executed.txt").read_text() == "executed"


def test_gate_declared_bun_missing_is_not_pass(tmp_path: Path) -> None:
    prepare_bun_gate(tmp_path)
    environment = dict(os.environ)
    environment["PATH"] = os.pathsep.join(
        path
        for path in os.environ["PATH"].split(os.pathsep)
        if not (Path(path) / "bun").is_file()
    )
    result = subprocess.run(
        ["bash", str(GATE_SH), "check", "--task", "bun"],
        cwd=tmp_path,
        env=environment,
        capture_output=True,
        text=True,
        check=False,
    )
    assert result.returncode == 1, result.stdout + result.stderr
    assert "tests(js): NOT_RUN(bun not installed" in result.stdout
    assert not (tmp_path / ".arc/bun-executed.txt").exists()


def test_gate_declared_bun_zero_tests_is_not_pass(tmp_path: Path) -> None:
    assert shutil.which("bun"), "actual Bun is required for this regression"
    prepare_bun_gate(tmp_path, with_tests=False)
    result = run_cmd(tmp_path, "bash", str(GATE_SH), "check", "--task", "bun")
    assert result.returncode == 1, result.stdout + result.stderr
    assert "tests(js): NOT_RUN" in result.stdout
    assert "tests(js): PASS" not in result.stdout


def test_gate_declared_bun_assertion_failure_stays_fail(tmp_path: Path) -> None:
    assert shutil.which("bun"), "actual Bun is required for this regression"
    prepare_bun_gate(tmp_path)
    (tmp_path / "value.mjs").write_text("export const value = 3;\n")
    result = run_cmd(tmp_path, "bash", str(GATE_SH), "check", "--task", "bun")
    assert result.returncode == 1
    assert "tests(js): FAIL" in result.stdout
    assert not (tmp_path / ".arc/bun-executed.txt").exists()


def test_arc_wave_worktree_parallel_spawn_merge_tracker_sync_and_cleanup(
    tmp_path: Path,
) -> None:
    docs_scaffold = REPO_ROOT / "skills" / "arc-plan" / "scripts" / "docs_scaffold.py"
    init_git_repo(tmp_path)
    (tmp_path / "pyproject.toml").write_text(
        '[tool.pytest.ini_options]\ntestpaths = ["."]\n', encoding="utf-8"
    )
    (tmp_path / "be.py").write_text(
        "def calc(x: int) -> int:\n    return x + 1\n", encoding="utf-8"
    )
    (tmp_path / "test_be.py").write_text(
        "from be import calc\n\n\ndef test_calc() -> None:\n    assert calc(1) == 2\n",
        encoding="utf-8",
    )
    (tmp_path / "fe.py").write_text(
        'def label() -> str:\n    return "old"\n', encoding="utf-8"
    )
    (tmp_path / "test_fe.py").write_text(
        'from fe import label\n\n\ndef test_label() -> None:\n    assert label() == "old"\n',
        encoding="utf-8",
    )

    assert (
        run_cmd(
            tmp_path,
            sys.executable,
            str(docs_scaffold),
            "init",
            "--repo",
            str(tmp_path),
            "--kind",
            "task",
            "--title",
            "并行订单战役",
        ).returncode
        == 0
    )
    assert (
        run_cmd(
            tmp_path,
            sys.executable,
            str(docs_scaffold),
            "add-leaf",
            "--repo",
            str(tmp_path),
            "--task",
            "01",
            "--group",
            "T01-订单核心",
            "--end",
            "backend",
            "--leaf-id",
            "T01-BE-01",
            "--title",
            "后端逻辑更新",
            "--wave",
            "W1",
            "--scope",
            "be.py,test_be.py",
        ).returncode
        == 0
    )
    assert (
        run_cmd(
            tmp_path,
            sys.executable,
            str(docs_scaffold),
            "add-leaf",
            "--repo",
            str(tmp_path),
            "--task",
            "01",
            "--group",
            "T01-订单核心",
            "--end",
            "frontend",
            "--leaf-id",
            "T01-FE-01",
            "--title",
            "前端展示更新",
            "--wave",
            "W1",
            "--scope",
            "fe.py,test_fe.py",
        ).returncode
        == 0
    )
    assert run_cmd(tmp_path, "git", "add", ".").returncode == 0
    assert run_cmd(tmp_path, "git", "commit", "-m", "baseline").returncode == 0

    spawn = run_cmd(
        tmp_path,
        sys.executable,
        str(ARC_WAVE),
        "worktree",
        "spawn",
        "--repo",
        str(tmp_path),
        "--campaign",
        "order-v1",
        "--from-task-dir",
        "01",
        "--wave",
        "W1",
        "--json",
    )
    assert spawn.returncode == 0, spawn.stdout + spawn.stderr
    spawn_data = json.loads(spawn.stdout)
    assert spawn_data["integration_branch"] == "arc/order-v1/integrate"
    assert len(spawn_data["spawned"]) == 2
    assert (
        run_cmd(tmp_path, "git", "rev-parse", "--abbrev-ref", "HEAD").stdout.strip()
        == "main"
    )
    assert run_cmd(tmp_path, "git", "status", "--porcelain").stdout.strip() == ""

    wt_be = tmp_path / ".arc" / "worktrees" / "order-v1" / "TASK-01-T01-BE-01"
    wt_fe = tmp_path / ".arc" / "worktrees" / "order-v1" / "TASK-01-T01-FE-01"
    assert (
        wt_be / ".arc" / "artifacts" / "TASK-01-T01-BE-01" / "baseline.json"
    ).is_file()
    assert (
        wt_fe / ".arc" / "artifacts" / "TASK-01-T01-FE-01" / "baseline.json"
    ).is_file()

    # Simulate parallel Grok-1 and Grok-2 edits & gate checks inside isolated worktrees.
    (wt_be / "be.py").write_text(
        "def calc(x: int) -> int:\n    return x + 10\n", encoding="utf-8"
    )
    (wt_be / "test_be.py").write_text(
        "from be import calc\n\n\ndef test_calc() -> None:\n    assert calc(1) == 11\n",
        encoding="utf-8",
    )
    (wt_fe / "fe.py").write_text(
        'def label() -> str:\n    return "ready"\n', encoding="utf-8"
    )
    (wt_fe / "test_fe.py").write_text(
        'from fe import label\n\n\ndef test_label() -> None:\n    assert label() == "ready"\n',
        encoding="utf-8",
    )

    chk_be = run_cmd(
        wt_be, "bash", str(GATE_SH), "check", "--task", "TASK-01-T01-BE-01"
    )
    assert chk_be.returncode == 0, chk_be.stdout + chk_be.stderr
    chk_fe = run_cmd(
        wt_fe, "bash", str(GATE_SH), "check", "--task", "TASK-01-T01-FE-01"
    )
    assert chk_fe.returncode == 0, chk_fe.stdout + chk_fe.stderr

    # Merge both parallel worktrees into integration branch (auto-deletes merged leaf worktrees & leaf branches by default).
    merged = run_cmd(
        tmp_path,
        sys.executable,
        str(ARC_WAVE),
        "worktree",
        "merge",
        "--repo",
        str(tmp_path),
        "--campaign",
        "order-v1",
        "--wave",
        "W1",
        "--json",
    )
    assert merged.returncode == 0, merged.stdout + merged.stderr
    merge_data = json.loads(merged.stdout)
    assert set(merge_data["merged"]) == {"TASK-01-T01-BE-01", "TASK-01-T01-FE-01"}
    assert set(merge_data["cleaned_worktrees"]) == {
        "TASK-01-T01-BE-01",
        "TASK-01-T01-FE-01",
    }
    assert not wt_be.exists()
    assert not wt_fe.exists()

    # Leaf branches must already be deleted even while primary checkout remained on main.
    leaf_branches = run_cmd(
        tmp_path, "git", "branch", "--list", "arc/order-v1/TASK-*"
    ).stdout.strip()
    assert leaf_branches == "", f"stray leaf branches remained: {leaf_branches}"

    # Before landing arc/order-v1/integrate into main, worktree check & push_summary MUST block delivery.
    push_summary = REPO_ROOT / "skills" / "check" / "scripts" / "push_summary.py"
    pre_check = run_cmd(
        tmp_path,
        sys.executable,
        str(ARC_WAVE),
        "worktree",
        "check",
        "--repo",
        str(tmp_path),
        "--json",
    )
    assert pre_check.returncode == 1
    pre_check_data = json.loads(pre_check.stdout)
    assert any(
        item["kind"] == "unmerged_branch" and item["target"] == "arc/order-v1/integrate"
        for item in pre_check_data["issues"]
    )
    pre_push = run_cmd(
        tmp_path,
        sys.executable,
        str(push_summary),
        "--repo",
        str(tmp_path),
        "--require-stage",
        "push",
    )
    assert pre_push.returncode == 1
    assert "BLOCKED" in pre_push.stderr
    assert "arc/order-v1/integrate" in pre_push.stderr

    # Land arc/order-v1/integrate back into main and delete the integration branch (zero residue).
    landed = run_cmd(
        tmp_path,
        sys.executable,
        str(ARC_WAVE),
        "worktree",
        "land",
        "--repo",
        str(tmp_path),
        "--campaign",
        "order-v1",
        "--json",
    )
    assert landed.returncode == 0, landed.stdout + landed.stderr
    landed_data = json.loads(landed.stdout)
    assert landed_data["target_branch"] == "main"
    assert landed_data["deleted_integration_branch"] is True

    # Main branch now holds both changes, archived receipts, synced [?] tracker, zero arc/* branches, and 1 worktree.
    assert (
        run_cmd(tmp_path, "git", "rev-parse", "--abbrev-ref", "HEAD").stdout.strip()
        == "main"
    )
    assert "return x + 10" in (tmp_path / "be.py").read_text(encoding="utf-8")
    assert '"ready"' in (tmp_path / "fe.py").read_text(encoding="utf-8")
    tracker_text = (
        tmp_path / "docs" / "03-执行任务" / "01-并行订单战役" / "进度跟踪表.md"
    ).read_text(encoding="utf-8")
    assert "| `[?]` | T01-BE-01 |" in tracker_text
    assert "| `[?]` | T01-FE-01 |" in tracker_text
    assert (
        run_cmd(
            tmp_path,
            sys.executable,
            str(docs_scaffold),
            "check",
            "--repo",
            str(tmp_path),
        ).returncode
        == 0
    )
    assert list(
        (tmp_path / ".arc" / "artifacts" / "TASK-01-T01-BE-01" / "reports").glob(
            "gate-*.txt"
        )
    )
    assert run_cmd(tmp_path, "git", "branch", "--list", "arc/*").stdout.strip() == ""
    post_check = run_cmd(
        tmp_path,
        sys.executable,
        str(ARC_WAVE),
        "worktree",
        "check",
        "--repo",
        str(tmp_path),
    )
    assert post_check.returncode == 0, post_check.stdout + post_check.stderr
    post_push = run_cmd(
        tmp_path,
        sys.executable,
        str(push_summary),
        "--repo",
        str(tmp_path),
        "--require-stage",
        "push",
    )
    assert post_push.returncode == 0, post_push.stdout + post_push.stderr


def test_arc_wave_worktree_rejects_overlap_and_blocks_unverified_or_out_of_scope_merge(
    tmp_path: Path,
) -> None:
    init_git_repo(tmp_path)
    (tmp_path / "a.py").write_text("x = 1\n", encoding="utf-8")
    (tmp_path / "b.py").write_text("y = 1\n", encoding="utf-8")
    assert run_cmd(tmp_path, "git", "add", ".").returncode == 0
    assert run_cmd(tmp_path, "git", "commit", "-m", "init").returncode == 0

    # Overlapping write_scope in the same parallel wave must be rejected before spawning.
    overlap = run_cmd(
        tmp_path,
        sys.executable,
        str(ARC_WAVE),
        "worktree",
        "spawn",
        "--repo",
        str(tmp_path),
        "--campaign",
        "bad-camp",
        "--leaf",
        "TASK-A:a.py",
        "--leaf",
        "TASK-B:a.py,b.py",
    )
    assert overlap.returncode == 1
    assert "overlapping write_scope 'a.py'" in overlap.stderr

    # Spawn a valid leaf, touch an out-of-scope file without running gate.sh check -> merge must fail.
    ok_spawn = run_cmd(
        tmp_path,
        sys.executable,
        str(ARC_WAVE),
        "worktree",
        "spawn",
        "--repo",
        str(tmp_path),
        "--campaign",
        "guard-camp",
        "--leaf",
        "TASK-A:a.py",
    )
    assert ok_spawn.returncode == 0, ok_spawn.stdout + ok_spawn.stderr
    wt_a = tmp_path / ".arc" / "worktrees" / "guard-camp" / "TASK-A"
    (wt_a / "a.py").write_text("x = 2\n", encoding="utf-8")
    (wt_a / "b.py").write_text("y = 999\n", encoding="utf-8")

    bad_merge = run_cmd(
        tmp_path,
        sys.executable,
        str(ARC_WAVE),
        "worktree",
        "merge",
        "--repo",
        str(tmp_path),
        "--campaign",
        "guard-camp",
        "--delete-worktrees",
    )
    assert bad_merge.returncode == 1
    assert "out-of-scope file 'b.py'" in bad_merge.stderr
    assert "missing passing gate.sh check receipt" in bad_merge.stderr

    # Cleanup must refuse to delete an unmerged/dirty worktree (protects WIP).
    cl = run_cmd(
        tmp_path,
        sys.executable,
        str(ARC_WAVE),
        "worktree",
        "cleanup",
        "--repo",
        str(tmp_path),
        "--campaign",
        "guard-camp",
        "--json",
    )
    assert cl.returncode == 0, cl.stdout + cl.stderr
    cl_data = json.loads(cl.stdout)
    assert cl_data["cleaned_worktrees"] == []
    assert (
        cl_data["skipped_cleanup"]
        and cl_data["skipped_cleanup"][0]["task_id"] == "TASK-A"
    )
    assert wt_a.is_dir()

    # Land MUST refuse while TASK-A has dirty/unmerged edits, preserving wt_a intact.
    bad_land = run_cmd(
        tmp_path,
        sys.executable,
        str(ARC_WAVE),
        "worktree",
        "land",
        "--repo",
        str(tmp_path),
        "--campaign",
        "guard-camp",
    )
    assert bad_land.returncode == 1
    assert "uncommitted file" in bad_land.stderr
    assert (wt_a / "a.py").read_text(encoding="utf-8") == "x = 2\n"

    # Primary gate.sh check with --delivery-ceiling push AND push_summary.py MUST both fail on residue.
    assert (
        run_cmd(
            tmp_path,
            "bash",
            str(GATE_SH),
            "start",
            "--task",
            "ship-guard",
            "--delivery-ceiling",
            "push",
        ).returncode
        == 0
    )
    gate_res = run_cmd(tmp_path, "bash", str(GATE_SH), "check", "--task", "ship-guard")
    assert gate_res.returncode == 1
    assert "worktrees: FAIL" in gate_res.stdout
    assert "dirty_worktree" in gate_res.stdout

    push_summary = REPO_ROOT / "skills" / "check" / "scripts" / "push_summary.py"
    for stage in ("commit", "push"):
        ps = run_cmd(
            tmp_path,
            sys.executable,
            str(push_summary),
            "--repo",
            str(tmp_path),
            "--require-stage",
            stage,
        )
        assert ps.returncode == 1
        assert "BLOCKED" in ps.stderr
        assert "dirty_worktree" in ps.stderr


def test_arc_prime_mental_model_and_pi_shared_pool_sync(tmp_path: Path) -> None:
    # 1. Verify arc prime mental model, positional ladder, and anti-fallback rules in skills & PI adapter.
    contract_doc = (REPO_ROOT / "skills" / "_shared" / "contract.md").read_text(
        encoding="utf-8"
    )
    for token in (
        "arc prime --repo .",
        "POSITIONAL",
        "arc idx files [pattern]",
        "arc idx skeleton <path...>",
        ".arc/artifacts/",
    ):
        assert token in contract_doc, f"missing {token!r} in contract.md"

    plan_doc = (REPO_ROOT / "skills" / "arc-plan" / "SKILL.md").read_text(
        encoding="utf-8"
    )
    for token in (
        "arc prime --repo .",
        "../_shared/handoff.md",
        "Defer heavy Stage-B scaffolding playbooks",
    ):
        assert token in plan_doc, f"missing {token!r} in arc-plan/SKILL.md"

    pi_adapter = (REPO_ROOT / "hosts" / "PI.md").read_text(encoding="utf-8")
    for token in (
        "ARC_AGENT=pi",
        "arc prime --repo .",
        "POSITIONAL",
        "arc idx skeleton",
    ):
        assert token in pi_adapter, f"missing {token!r} in hosts/PI.md"

    # 2. Verify sync_engine.py handles Pi shared_pool deduplication + non-destructive ~/.pi/agent/AGENTS.md block sync.
    fake_home = tmp_path / "home"
    fake_bin = tmp_path / "bin"
    fake_bin.mkdir(parents=True)
    pi_bin = fake_bin / "pi"
    pi_bin.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
    pi_bin.chmod(0o755)

    pi_agent_dir = fake_home / ".pi" / "agent"
    pi_skills_dir = pi_agent_dir / "skills"
    (pi_skills_dir / "arc-plan").mkdir(parents=True)
    (pi_skills_dir / "arc-plan" / "SKILL.md").write_text(
        "stale dupe\n", encoding="utf-8"
    )
    (pi_skills_dir / "custom-pi-skill").mkdir(parents=True)
    (pi_skills_dir / "custom-pi-skill" / "SKILL.md").write_text(
        "user owned\n", encoding="utf-8"
    )
    pi_agents_md = pi_agent_dir / "AGENTS.md"
    pi_agents_md.write_text("# My Personal Pi Rules\nKeep concise.\n", encoding="utf-8")

    ws_lazycat = tmp_path / "ws-lazycat"
    ws_lazycat.mkdir(parents=True)
    profiles_path = tmp_path / "profiles.json"
    profiles_data = json.loads(
        (REPO_ROOT / "hosts" / "host_profiles.json").read_text(encoding="utf-8")
    )
    profiles_data["workspace_skills"] = {"lazycat": [str(ws_lazycat)]}
    profiles_data["catalog_skills"] = {}
    profiles_data["external_targets"] = {}
    profiles_data["external_pins"] = {}
    profiles_path.write_text(json.dumps(profiles_data), encoding="utf-8")

    env = {
        **os.environ,
        "HOME": str(fake_home),
        "PATH": f"{fake_bin}{os.pathsep}/usr/bin{os.pathsep}/bin",
        "PI_CODING_AGENT_DIR": "",
    }
    sync_script = REPO_ROOT / "scripts" / "sync_engine.py"
    sync_res = subprocess.run(
        [
            sys.executable,
            str(sync_script),
            "--root",
            str(REPO_ROOT),
            "--profiles",
            str(profiles_path),
        ],
        cwd=str(REPO_ROOT),
        env=env,
        capture_output=True,
        text=True,
        check=False,
    )
    assert sync_res.returncode == 0, sync_res.stdout + sync_res.stderr

    # Conflicting arc-plan in ~/.pi/agent/skills was archived; custom-pi-skill and shared ~/.agents/skills remain intact.
    assert not (pi_skills_dir / "arc-plan").exists()
    assert (pi_skills_dir / "custom-pi-skill" / "SKILL.md").is_file()
    assert (fake_home / ".agents" / "skills" / "arc-plan" / "SKILL.md").is_file()

    # Pre-existing user AGENTS.md content is preserved alongside the managed block, and --check passes.
    merged_md = pi_agents_md.read_text(encoding="utf-8")
    assert "# My Personal Pi Rules\nKeep concise." in merged_md
    assert "<!-- ARC:MANAGED:START -->" in merged_md
    assert "arc prime --repo ." in merged_md
    assert "<!-- ARC:MANAGED:END -->" in merged_md

    chk_res = subprocess.run(
        [
            sys.executable,
            str(sync_script),
            "--root",
            str(REPO_ROOT),
            "--profiles",
            str(profiles_path),
            "--check",
        ],
        cwd=str(REPO_ROOT),
        env=env,
        capture_output=True,
        text=True,
        check=False,
    )
    assert chk_res.returncode == 0, chk_res.stdout + chk_res.stderr


def test_sync_engine_honors_arc_skills_home_and_dir_overrides(tmp_path: Path) -> None:
    real_home = tmp_path / "real-home"
    override_home = tmp_path / "override-home"
    override_pool = tmp_path / "custom-pool"
    fake_bin = tmp_path / "bin"
    for d in (real_home, override_home, fake_bin):
        d.mkdir(parents=True)
    # Plant a stale non-global lazycat in real_home that must NOT be read when ARC_SKILLS_HOME overrides it.
    (real_home / ".agents" / "skills" / "lazycat").mkdir(parents=True)
    codex_bin = fake_bin / "codex"
    codex_bin.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
    codex_bin.chmod(0o755)

    profiles_data = json.loads(
        (REPO_ROOT / "hosts" / "host_profiles.json").read_text(encoding="utf-8")
    )
    profiles_data["workspace_skills"] = {"lazycat": [str(tmp_path / "ws-lazycat")]}
    (tmp_path / "ws-lazycat").mkdir()
    profiles_data["catalog_skills"] = {}
    profiles_data["external_targets"] = {}
    profiles_data["external_pins"] = {}
    profiles_path = tmp_path / "profiles.json"
    profiles_path.write_text(json.dumps(profiles_data), encoding="utf-8")

    env = {
        **os.environ,
        "HOME": str(real_home),
        "ARC_SKILLS_HOME": str(override_home),
        "ARC_SKILLS_DIR": str(override_pool),
        "PATH": f"{fake_bin}{os.pathsep}/usr/bin{os.pathsep}/bin",
    }
    sync_script = REPO_ROOT / "scripts" / "sync_engine.py"
    sync_res = subprocess.run(
        [
            sys.executable,
            str(sync_script),
            "--root",
            str(REPO_ROOT),
            "--profiles",
            str(profiles_path),
        ],
        cwd=str(REPO_ROOT),
        env=env,
        capture_output=True,
        text=True,
        check=False,
    )
    assert sync_res.returncode == 0, sync_res.stdout + sync_res.stderr
    assert (override_pool / "arc-plan" / "SKILL.md").is_file()
    assert (override_home / ".codex" / "skills" / "arc-plan" / "SKILL.md").is_file()
    assert not (real_home / ".codex").exists()

    chk_res = subprocess.run(
        [
            sys.executable,
            str(sync_script),
            "--root",
            str(REPO_ROOT),
            "--profiles",
            str(profiles_path),
            "--check",
        ],
        cwd=str(REPO_ROOT),
        env=env,
        capture_output=True,
        text=True,
        check=False,
    )
    assert chk_res.returncode == 0, chk_res.stdout + chk_res.stderr


def test_sync_engine_enforces_skill_byte_line_budgets_and_adapter_templates(
    tmp_path: Path,
) -> None:
    import importlib.util

    spec = importlib.util.spec_from_file_location(
        "sync_engine_gate_test", REPO_ROOT / "scripts" / "sync_engine.py"
    )
    assert spec and spec.loader
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)

    fake_root = tmp_path / "repo"
    shutil.copytree(REPO_ROOT / "skills", fake_root / "skills")
    shutil.copytree(REPO_ROOT / "hosts", fake_root / "hosts")
    (fake_root / "AGENTS.md").write_text("# agents\n", encoding="utf-8")

    pool = tmp_path / "pool"
    pool.mkdir()
    profiles = json.loads(
        (fake_root / "hosts" / "host_profiles.json").read_text(encoding="utf-8")
    )
    profiles["source_root"] = str(pool)
    profiles["workspace_skills"] = {"lazycat": []}
    profiles["catalog_skills"] = {}
    profiles["external_targets"] = {}
    profiles["external_pins"] = {}

    engine = cast(Any, module)
    orig_scripts = engine.MANAGED_SCRIPTS
    orig_installed = engine.installed_hosts
    try:
        engine.MANAGED_SCRIPTS = ()
        engine.installed_hosts = lambda _p: []
        assert engine.check_all(fake_root, profiles) == 0

        # 1. Single body line > 650 bytes must fail check_all.
        skill_md = fake_root / "skills" / "arc-plan" / "SKILL.md"
        original_skill = skill_md.read_text(encoding="utf-8")
        skill_md.write_text(
            original_skill + "\n" + ("a" * 660) + "\n", encoding="utf-8"
        )
        assert engine.check_all(fake_root, profiles) == 1

        # 2. Total file size > 5200 bytes (even with short lines) must fail check_all.
        filler = "\n".join("b" * 100 for _ in range(55))
        skill_md.write_text(original_skill + "\n" + filler + "\n", encoding="utf-8")
        assert engine.check_all(fake_root, profiles) == 1
        skill_md.write_text(original_skill, encoding="utf-8")

        # 3. Adapter drift from template must fail check_all and be fixed by render_declared_adapters.
        claude_md = fake_root / "hosts" / "CLAUDE.md"
        claude_md.write_text("# drifted\n", encoding="utf-8")
        assert engine.check_all(fake_root, profiles) == 1
        engine.render_declared_adapters(fake_root, profiles)
        assert engine.check_all(fake_root, profiles) == 0
    finally:
        engine.MANAGED_SCRIPTS = orig_scripts
        engine.installed_hosts = orig_installed


def test_magpie_router_ticks_count_as_installed(tmp_path: Path) -> None:
    import importlib.util

    spec = importlib.util.spec_from_file_location(
        "sync_engine_magpie_test", REPO_ROOT / "scripts" / "sync_engine.py"
    )
    assert spec and spec.loader
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    engine = cast(Any, module)

    library = {
        "skillRouter": True,
        "skills": [
            {"name": "arc-plan", "agents": ["agy", "claude"]},
            {"name": "arc-code", "agents": ["claude"]},
        ],
    }
    assert engine.magpie_ticked_skills("gemini", library) == {"arc-plan"}
    assert engine.magpie_ticked_skills("claude", library) == {"arc-plan", "arc-code"}
    assert engine.magpie_ticked_skills("grok", library) == set()

    magpie_json = tmp_path / "library.json"
    magpie_json.write_text(json.dumps(library), encoding="utf-8")
    fake_host = tmp_path / "claude-skills"
    (fake_host / "magpie-skills").mkdir(parents=True)
    (fake_host / "magpie-skills" / "SKILL.md").write_text("# magpie-skills\n")
    env_library = os.environ.get("ARC_MAGPIE_LIBRARY")
    os.environ["ARC_MAGPIE_LIBRARY"] = str(magpie_json)
    try:
        loaded = engine.load_magpie_library()
        assert loaded is not None
        assert engine.host_uses_magpie_router(fake_host, loaded) is True
    finally:
        if env_library is None:
            os.environ.pop("ARC_MAGPIE_LIBRARY", None)
        else:
            os.environ["ARC_MAGPIE_LIBRARY"] = env_library


def test_gate_helper_is_standalone_and_sync_check_leaves_no_pycache() -> None:
    gate_text = GATE_SH.read_text(encoding="utf-8")
    assert "PY_HELPER" not in gate_text
    assert "gate_helper.py" in gate_text
    assert "PYTHONDONTWRITEBYTECODE=1" in gate_text
    helper_path = REPO_ROOT / "skills" / "arc-code" / "scripts" / "gate_helper.py"
    assert helper_path.is_file() and os.access(helper_path, os.X_OK)
    assert not list((REPO_ROOT / "skills").rglob("__pycache__"))


def test_tech_stack_docs_and_web_manifest_security_floors(tmp_path: Path) -> None:
    tech_stack = (REPO_ROOT / "skills" / "_shared" / "tech-stack.md").read_text(
        encoding="utf-8"
    )
    web_frontend = (REPO_ROOT / "skills" / "_shared" / "web-frontend.md").read_text(
        encoding="utf-8"
    )
    for doc_text in (tech_stack, web_frontend):
        for token in (
            "TypeScript 6.0",
            "8.53.0",
            "7.4.14",
            "Base UI",
            "ego-browser",
            "minimumReleaseAge = 259200",
            "ignoreScripts = true",
        ):
            assert token in doc_text, f"missing {token!r} in shared tech-stack spec"
    assert "vp dlx skills add shadcn/ui" in web_frontend
    assert "vp dlx motion-ai" in web_frontend

    init_git_repo(tmp_path)
    (tmp_path / "package.json").write_text(
        '{\n  "name": "demo-web",\n  "private": true\n}\n',
        encoding="utf-8",
    )
    assert run_cmd(tmp_path, "git", "add", ".").returncode == 0
    assert run_cmd(tmp_path, "git", "commit", "-m", "init").returncode == 0
    assert (
        run_cmd(
            tmp_path,
            "bash",
            str(GATE_SH),
            "start",
            "--task",
            "web-deps",
            "--require-check",
            "web-ui-a11y",
        ).returncode
        == 0
    )

    # 1. Vulnerable Orval (<8.53.0), Astro (<7.4.14), banned antd, and banned eslint/prettier must fail.
    (tmp_path / "package.json").write_text(
        "{\n"
        '  "name": "demo-web",\n'
        '  "private": true,\n'
        '  "dependencies": {\n'
        '    "antd": "^5.22.0",\n'
        '    "astro": "^7.4.12"\n'
        "  },\n"
        '  "devDependencies": {\n'
        '    "orval": "^8.52.1",\n'
        '    "eslint": "^9.18.0",\n'
        '    "prettier": "^3.4.0",\n'
        '    "zod": "4.1.0-beta.1"\n'
        "  }\n"
        "}\n",
        encoding="utf-8",
    )
    bad = run_cmd(tmp_path, "bash", str(GATE_SH), "check", "--task", "web-deps")
    assert bad.returncode == 1
    assert "web-ui-a11y: FAIL" in bad.stdout
    for expected in (
        "below 8.53.0 RCE security floor",
        "below 7.4.14 security floor",
        "forbidden UI library 'antd'",
        "forbidden 'eslint' dependency",
        "forbidden 'prettier' dependency",
        "forbidden pre-release version",
    ):
        assert expected in bad.stdout, f"missing {expected!r} in:\n{bad.stdout}"

    # 2. Compliant 2026.12 Vite+ stack passes web-ui-a11y cleanly.
    (tmp_path / "package.json").write_text(
        "{\n"
        '  "name": "demo-web",\n'
        '  "private": true,\n'
        '  "dependencies": {\n'
        '    "react": "^19.3.0",\n'
        '    "astro": "^7.5.2",\n'
        '    "zod": "^4.0.0"\n'
        "  },\n"
        '  "devDependencies": {\n'
        '    "vite-plus": "^1.12.0",\n'
        '    "typescript": "~6.0.3",\n'
        '    "orval": "^8.53.0"\n'
        "  }\n"
        "}\n",
        encoding="utf-8",
    )
    ok = run_cmd(tmp_path, "bash", str(GATE_SH), "check", "--task", "web-deps")
    assert ok.returncode == 0, ok.stdout + ok.stderr
    assert "web-ui-a11y: PASS" in ok.stdout


def test_arc_wave_worktree_spawn_syncs_testenv_credentials_0600_and_baseline_db(
    tmp_path: Path,
) -> None:
    import sqlite3
    import stat

    init_git_repo(tmp_path)
    (tmp_path / "a.py").write_text("x = 1\n", encoding="utf-8")
    (tmp_path / "b.py").write_text("y = 1\n", encoding="utf-8")
    assert run_cmd(tmp_path, "git", "add", ".").returncode == 0
    assert run_cmd(tmp_path, "git", "commit", "-m", "init").returncode == 0

    # Prepare registered arc testenv in primary .arc/ (arc.json, arc.db, 0600 credentials & sessions, seeded baseline DB).
    arc_dir = tmp_path / ".arc"
    (arc_dir / "verify").mkdir(parents=True, exist_ok=True)
    (arc_dir / "arc.json").write_text(
        json.dumps({"active": True, "version": "0.6.0"}) + "\n",
        encoding="utf-8",
    )

    baseline_rel = ".arc/verify/baseline.turso.db"
    with sqlite3.connect(str(tmp_path / baseline_rel)) as bconn:
        bconn.execute("CREATE TABLE orders (id TEXT PRIMARY KEY, amount INT NOT NULL)")
        bconn.execute("INSERT INTO orders(id, amount) VALUES ('ORD-9001', 3200)")
        bconn.commit()

    with sqlite3.connect(str(arc_dir / "arc.db")) as conn:
        conn.execute(
            "CREATE TABLE arc_test_envs ("
            "env_id TEXT PRIMARY KEY, kind TEXT, base_url TEXT, db_engine TEXT, "
            "db_path TEXT, is_default INT, updated_at TEXT)"
        )
        conn.execute(
            "CREATE TABLE arc_test_actors ("
            "actor_id TEXT PRIMARY KEY, env_id TEXT, role TEXT, account TEXT, "
            "credential_key TEXT, login_url TEXT, updated_at TEXT)"
        )
        conn.execute(
            "CREATE TABLE arc_seed_entities ("
            "entity_key TEXT PRIMARY KEY, env_id TEXT, entity_kind TEXT, "
            "entity_id TEXT, owner_actor TEXT, source_save_id TEXT)"
        )
        conn.execute(
            "INSERT INTO arc_test_envs VALUES "
            "('default', 'isolated', '', 'turso', ?, 1, '2026-12-24T00:00:00Z')",
            (baseline_rel,),
        )
        conn.execute(
            "INSERT INTO arc_test_actors VALUES "
            "('buyer_a', 'default', 'buyer', 'buyer_a_acct', 'ARC_CRED_BUYER_A', '/api/login', '2026-12-24T00:00:00Z')"
        )
        conn.execute(
            "INSERT INTO arc_test_actors VALUES "
            "('admin', 'default', 'admin', 'admin_acct', 'ARC_CRED_ADMIN', '/api/login', '2026-12-24T00:00:00Z')"
        )
        conn.execute(
            "INSERT INTO arc_seed_entities VALUES "
            "('order_paid_01', 'default', 'order', 'ORD-9001', 'buyer_a', '')"
        )
        conn.commit()

    creds_payload = {
        "ARC_CRED_BUYER_A": "BuyerPass#2026!",
        "ARC_CRED_ADMIN": "AdminPass#2026!",
    }
    creds_path = arc_dir / "test-credentials.local.json"
    creds_path.write_text(json.dumps(creds_payload, indent=2) + "\n", encoding="utf-8")
    creds_path.chmod(0o600)

    sess_payload = {
        "buyer_a": {
            "actor_id": "buyer_a",
            "env_id": "default",
            "token": "tok_buyer_shared_01",
            "auth_header": "Authorization",
            "auth_prefix": "Bearer ",
        }
    }
    sess_path = arc_dir / "sessions.local.json"
    sess_path.write_text(json.dumps(sess_payload, indent=2) + "\n", encoding="utf-8")
    sess_path.chmod(0o600)

    spawn = run_cmd(
        tmp_path,
        sys.executable,
        str(ARC_WAVE),
        "worktree",
        "spawn",
        "--repo",
        str(tmp_path),
        "--campaign",
        "auth-sync",
        "--leaf",
        "TASK-A:a.py",
        "--leaf",
        "TASK-B:b.py",
        "--json",
    )
    assert spawn.returncode == 0, spawn.stdout + spawn.stderr
    assert "BuyerPass#2026!" not in spawn.stdout
    assert "tok_buyer_shared_01" not in spawn.stdout
    spawn_data = json.loads(spawn.stdout)
    assert len(spawn_data["spawned"]) == 2

    for entry in spawn_data["spawned"]:
        tenv_meta = entry["testenv"]
        assert tenv_meta["arc_db_synced"] is True
        assert tenv_meta["credentials_synced"] is True
        assert tenv_meta["sessions_synced"] is True
        assert tenv_meta["baseline_dbs"] == [baseline_rel]
        assert tenv_meta["actors_total"] == 2
        assert tenv_meta["actors_ready"] == 2
        assert tenv_meta["seeds_total"] == 1

        wt_dir = Path(entry["worktree_path"])
        wt_creds = wt_dir / ".arc" / "test-credentials.local.json"
        wt_sess = wt_dir / ".arc" / "sessions.local.json"
        wt_base_db = wt_dir / baseline_rel
        assert wt_creds.is_file()
        assert wt_sess.is_file()
        assert wt_base_db.is_file()
        assert stat.S_IMODE(wt_creds.stat().st_mode) == 0o600
        assert stat.S_IMODE(wt_sess.stat().st_mode) == 0o600
        assert json.loads(wt_creds.read_text(encoding="utf-8")) == creds_payload

        # Verify arc-wave status inside each child worktree reports all actors ready and clean git tree.
        st_res = run_cmd(
            wt_dir,
            sys.executable,
            str(ARC_WAVE),
            "status",
            "--repo",
            str(wt_dir),
            "--json",
        )
        assert st_res.returncode == 0, st_res.stdout + st_res.stderr
        st_json = json.loads(st_res.stdout)
        assert st_json["git"]["dirty_count"] == 0
        actors = st_json["arc_db"]["test_env"]["actors"]
        assert len(actors) == 2
        assert all(a["credential_ready"] for a in actors)

    # Mutating one child worktree's cloned baseline DB must not mutate primary_root's baseline DB.
    wt_a = tmp_path / ".arc" / "worktrees" / "auth-sync" / "TASK-A"
    with sqlite3.connect(str(wt_a / baseline_rel)) as a_conn:
        a_conn.execute("DELETE FROM orders")
        a_conn.commit()
    with sqlite3.connect(str(tmp_path / baseline_rel)) as p_conn:
        remaining = p_conn.execute("SELECT COUNT(*) FROM orders").fetchone()[0]
    assert remaining == 1
