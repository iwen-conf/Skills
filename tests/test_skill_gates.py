"""Regression tests for gate.sh (--frozen, Go legacy boundary, JSX a11y), arc-wave.py, and sync.sh."""

from __future__ import annotations

import json
import os
import shutil
import subprocess
import sys
from pathlib import Path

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
    ):
        assert token in formal_doc, f"missing {token!r} in formal-and-conformance.md"

    audit_doc = (
        REPO_ROOT / "skills" / "arc-audit" / "references" / "appsec-and-review.md"
    ).read_text(encoding="utf-8")
    for token in ("Bucket A", "Bucket B", "Bucket C"):
        assert token in audit_doc, f"missing {token!r} in appsec-and-review.md"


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
