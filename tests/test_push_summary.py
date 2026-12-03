"""Regression tests for skills/check/scripts/push_summary.py."""

from __future__ import annotations

import json
import subprocess
import sys
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[1]
PUSH_SUMMARY = REPO_ROOT / "skills" / "check" / "scripts" / "push_summary.py"


def git(cwd: Path, *args: str) -> None:
    res = subprocess.run(
        ["git", *args],
        cwd=str(cwd),
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        check=False,
    )
    assert res.returncode == 0, f"git {args} failed: {res.stderr}"


def test_push_summary_emits_three_separate_tables_with_utf8_paths(
    tmp_path: Path,
) -> None:
    git(tmp_path, "init", "-b", "main")
    git(tmp_path, "config", "user.name", "Tester")
    git(tmp_path, "config", "user.email", "tester@example.com")

    (tmp_path / "keep.py").write_text("def old_fn():\n    return 1\n", encoding="utf-8")
    (tmp_path / "remove_me.md").write_text("# 废弃说明\n", encoding="utf-8")
    (tmp_path / "rename_old.txt").write_text("line1\nline2\nline3\n", encoding="utf-8")
    git(tmp_path, "add", ".")
    git(tmp_path, "commit", "-m", "initial")

    (tmp_path / "keep.py").write_text("def new_fn():\n    return 2\n", encoding="utf-8")
    (tmp_path / "remove_me.md").unlink()
    (tmp_path / "rename_old.txt").rename(tmp_path / "rename_new.txt")
    (tmp_path / "中文新增.md").write_text("# 新增章节\n内容\n", encoding="utf-8")
    git(tmp_path, "add", "-A")
    git(tmp_path, "commit", "-m", "add delete modify rename")

    res_md = subprocess.run(
        [
            sys.executable,
            str(PUSH_SUMMARY),
            "--repo",
            str(tmp_path),
            "--base",
            "HEAD~1",
        ],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        check=False,
    )
    assert res_md.returncode == 0, res_md.stderr
    out = res_md.stdout
    assert "### 底层变更素材（按模块分组" in out
    assert "#### 1. 新增功能（Added — 按业务能力总结）" in out
    assert "#### 2. 删除与收敛（Deleted — 重点说明业务副作用）" in out
    assert "#### 3. 修改调整（Modified — 按原有行为 -> 现在行为总结）" in out
    assert "| 新增业务功能 |" in out
    assert "| 涉及文件 |" in out
    assert "副作用与影响面" in out
    assert "原有行为 -> 现在行为" in out
    assert "[新增] `中文新增.md`" in out
    assert "[删除] `remove_me.md`" in out
    assert "[修改] `rename_old.txt` -> `rename_new.txt`" in out

    res_json = subprocess.run(
        [
            sys.executable,
            str(PUSH_SUMMARY),
            "--repo",
            str(tmp_path),
            "--base",
            "HEAD~1",
            "--json",
        ],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        check=False,
    )
    assert res_json.returncode == 0, res_json.stderr
    data = json.loads(res_json.stdout)
    assert data["totals"]["added_files"] == 1
    assert data["totals"]["deleted_files"] == 1
    assert data["totals"]["modified_files"] == 2


def test_push_summary_handles_local_main_spaces_and_worktree_preview(
    tmp_path: Path,
) -> None:
    git(tmp_path, "init", "-b", "main")
    git(tmp_path, "config", "user.name", "Tester")
    git(tmp_path, "config", "user.email", "tester@example.com")

    (tmp_path / "file with space.py").write_text(
        "def alpha():\n    return 1\n", encoding="utf-8"
    )
    git(tmp_path, "add", ".")
    git(tmp_path, "commit", "-m", "c1")

    (tmp_path / "file with space.py").write_text(
        "def alpha():\n    return 2\n", encoding="utf-8"
    )
    git(tmp_path, "add", ".")
    git(tmp_path, "commit", "-m", "c2")

    # Local-only main branch without remote must compare against HEAD~1, not self (0 files).
    res_local = subprocess.run(
        [sys.executable, str(PUSH_SUMMARY), "--repo", str(tmp_path), "--json"],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        check=False,
    )
    assert res_local.returncode == 0, res_local.stderr
    local_data = json.loads(res_local.stdout)
    assert local_data["totals"]["modified_files"] == 1
    assert local_data["files"][0]["path"] == "file with space.py"

    # Uncommitted edits + untracked file with --worktree emit live 3-table preview.
    (tmp_path / "file with space.py").write_text(
        "def alpha():\n    return 3\n", encoding="utf-8"
    )
    (tmp_path / "新增 草稿.md").write_text("# 草稿\n", encoding="utf-8")
    res_wt = subprocess.run(
        [
            sys.executable,
            str(PUSH_SUMMARY),
            "--repo",
            str(tmp_path),
            "--worktree",
            "--json",
        ],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        check=False,
    )
    assert res_wt.returncode == 0, res_wt.stderr
    wt_data = json.loads(res_wt.stdout)
    assert wt_data["mode"] == "worktree"
    assert wt_data["totals"]["added_files"] == 1
    assert wt_data["totals"]["modified_files"] == 1
    paths = {item["path"] for item in wt_data["files"]}
    assert "新增 草稿.md" in paths
    assert "file with space.py" in paths
