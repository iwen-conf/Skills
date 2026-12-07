#!/usr/bin/env python3
"""Pre-push diff inspector emitting 3 separate Markdown tables (Added / Deleted / Modified).

Python 3 standard library only. Read-only against Git state; never mutates the repo.
Usage:
  python3 ~/.agents/skills/check/scripts/push_summary.py [--repo DIR] [--base REF] [--head REF] [--worktree] [--task SLUG] [--require-stage STAGE] [--json]
"""

from __future__ import annotations

import argparse
import json
import os
import re
import subprocess
import sys
from pathlib import Path
from typing import Any

EMPTY_TREE = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
STAGE_RANKS = {
    "edit_only": 0,
    "commit": 1,
    "push": 2,
    "pr_open": 3,
    "pr_merge": 4,
    "deploy": 5,
}
STATUS_LABEL = {
    "A": "新增",
    "D": "删除",
    "M": "修改",
    "R": "重命名",
    "C": "复制",
    "T": "类型变更",
}
CUE_PATTERNS = (
    re.compile(r"^\s*(#{1,3}\s+\S.+)$"),
    re.compile(r"^\s*(?:async\s+)?def\s+([A-Za-z_][A-Za-z0-9_]*)\s*\("),
    re.compile(r"^\s*class\s+([A-Za-z_][A-Za-z0-9_]*)"),
    re.compile(r"^\s*func\s+(?:\([^)]*\)\s*)?([A-Za-z_][A-Za-z0-9_]*)\s*(?:\[|\()"),
    re.compile(r"^\s*type\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:struct|interface)\b"),
    re.compile(
        r"^\s*export\s+(?:default\s+)?(?:async\s+)?(?:function|const|class|interface|type)\s+([A-Za-z_$][\w$]*)"
    ),
)


def run_git(root: Path, args: list[str]) -> tuple[int, str, str]:
    proc = subprocess.run(
        ["git", "-c", "core.quotepath=false", *args],
        cwd=str(root),
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        check=False,
    )
    return proc.returncode, proc.stdout, proc.stderr


def run_git_bytes(root: Path, args: list[str]) -> tuple[int, bytes, str]:
    proc = subprocess.run(
        ["git", "-c", "core.quotepath=false", *args],
        cwd=str(root),
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        check=False,
    )
    return proc.returncode, proc.stdout, proc.stderr.decode("utf-8", "replace")


def resolve_repo_root(start: Path) -> Path:
    rc, out, err = run_git(start.resolve(), ["rev-parse", "--show-toplevel"])
    if rc != 0 or not out.strip():
        raise RuntimeError(f"not inside a git repository: {err.strip() or start}")
    return Path(out.strip())


def resolve_base_ref(
    root: Path,
    explicit_base: str | None,
    head_ref: str,
    branch: str,
    head_sha: str,
) -> tuple[str, str]:
    if explicit_base:
        rc, sha, err = run_git(root, ["rev-parse", "--verify", explicit_base])
        if rc != 0:
            raise RuntimeError(f"invalid --base ref '{explicit_base}': {err.strip()}")
        return explicit_base, sha.strip()
    rc, upstream, _ = run_git(
        root, ["rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}"]
    )
    if rc == 0 and upstream.strip():
        ref = upstream.strip()
        _, sha, _ = run_git(root, ["rev-parse", ref])
        return ref, sha.strip()
    for cand in ("origin/HEAD", "origin/main", "origin/master", "main", "master"):
        if cand == branch:
            continue
        rc, mb, _ = run_git(root, ["merge-base", head_ref, cand])
        if rc == 0 and mb.strip() and mb.strip() != head_sha:
            return f"merge-base({cand})", mb.strip()
    rc, parent, _ = run_git(root, ["rev-parse", "--verify", f"{head_ref}~1"])
    if rc == 0 and parent.strip():
        return f"{head_ref}~1", parent.strip()
    return "empty-tree", EMPTY_TREE


def parse_name_status_z(raw: bytes) -> list[dict[str, Any]]:
    tokens = raw.split(b"\0")
    rows: list[dict[str, Any]] = []
    i = 0
    while i < len(tokens):
        code_b = tokens[i]
        i += 1
        if not code_b:
            continue
        code = code_b.decode("utf-8", "replace")
        kind = code[0]
        if kind in {"R", "C"}:
            if i + 1 >= len(tokens):
                break
            old_path = os.fsdecode(tokens[i])
            new_path = os.fsdecode(tokens[i + 1])
            i += 2
            rows.append(
                {
                    "status": kind,
                    "label": STATUS_LABEL.get(kind, kind),
                    "path": new_path,
                    "old_path": old_path,
                }
            )
        else:
            if i >= len(tokens):
                break
            path = os.fsdecode(tokens[i])
            i += 1
            rows.append(
                {
                    "status": kind,
                    "label": STATUS_LABEL.get(kind, kind),
                    "path": path,
                    "old_path": None,
                }
            )
    return rows


def parse_numstat_z(raw: bytes) -> dict[str, tuple[int | None, int | None]]:
    tokens = raw.split(b"\0")
    stats: dict[str, tuple[int | None, int | None]] = {}
    i = 0
    while i < len(tokens):
        rec = tokens[i]
        i += 1
        if not rec:
            continue
        text = rec.decode("utf-8", "replace")
        parts = text.split("\t", 2)
        if len(parts) < 3:
            continue
        added = None if parts[0] == "-" else int(parts[0])
        deleted = None if parts[1] == "-" else int(parts[1])
        path = parts[2]
        if path == "":
            if i + 1 >= len(tokens):
                break
            path = os.fsdecode(tokens[i + 1])
            i += 2
        stats[path] = (added, deleted)
    return stats


def extract_cues_from_lines(lines: list[str]) -> list[str]:
    found: list[str] = []
    for text in lines:
        for pat in CUE_PATTERNS:
            m = pat.match(text)
            if m:
                label = m.group(1).strip()
                if len(label) > 60:
                    label = label[:57] + "..."
                if label not in found and len(found) < 4:
                    found.append(label)
                break
    return found


def extract_diff_cues(raw_diff: str) -> dict[str, dict[str, list[str]]]:
    cues: dict[str, dict[str, list[str]]] = {}
    cur_path: str | None = None
    minus_path: str | None = None
    for line in raw_diff.splitlines():
        if line.startswith("diff --git "):
            cur_path = None
            minus_path = None
            continue
        if line.startswith("--- "):
            raw_minus = line[4:]
            minus_path = raw_minus[2:] if raw_minus.startswith("a/") else None
            continue
        if line.startswith("+++ "):
            raw_plus = line[4:]
            if raw_plus.startswith("b/"):
                cur_path = raw_plus[2:]
            elif raw_plus == "/dev/null":
                cur_path = minus_path
            if cur_path and cur_path not in cues:
                cues[cur_path] = {"added": [], "deleted": []}
            continue
        if cur_path is None or line.startswith("@@ "):
            continue
        if line.startswith("+"):
            bucket, text = "added", line[1:]
        elif line.startswith("-"):
            bucket, text = "deleted", line[1:]
        else:
            continue
        for pat in CUE_PATTERNS:
            m = pat.match(text)
            if m:
                label = m.group(1).strip()
                if len(label) > 60:
                    label = label[:57] + "..."
                if (
                    label not in cues[cur_path][bucket]
                    and len(cues[cur_path][bucket]) < 4
                ):
                    cues[cur_path][bucket].append(label)
                break
    return cues


def inspect_untracked_file(root: Path, rel_path: str) -> dict[str, Any]:
    full = root / rel_path
    added: int | None = 0
    added_cues: list[str] = []
    if full.is_file() and not full.is_symlink():
        raw = full.read_bytes()
        if b"\0" in raw[:8000]:
            added = None
        else:
            lines = raw.decode("utf-8", "replace").splitlines()
            added = len(lines)
            added_cues = extract_cues_from_lines(lines)
    return {
        "path": rel_path,
        "old_path": None,
        "status": "A",
        "label": STATUS_LABEL["A"],
        "added": added,
        "deleted": 0 if added is not None else None,
        "added_cues": added_cues,
        "deleted_cues": [],
    }


def md_escape(text: str) -> str:
    return text.replace("|", "\\|").replace("`", "'").replace("\n", " ").strip()


def format_change_cell(label: str, added: int | None, deleted: int | None) -> str:
    if added is None or deleted is None:
        return f"{label} (binary)"
    return f"{label} (+{added}/-{deleted})"


def summarize_side(
    status: str,
    side: str,
    count: int | None,
    cues: list[str],
    old_path: str | None,
) -> str:
    if side == "added":
        if status == "D" or count == 0:
            return "—"
        prefix = (
            f"新文件（原 `{old_path}` 迁移）"
            if old_path
            else ("新文件" if status == "A" else "")
        )
    else:
        if status == "A" or count == 0:
            return "—"
        prefix = (
            f"移除原路径 `{old_path}`"
            if old_path
            else ("整文件移除（需标明去向）" if status == "D" else "")
        )
    cue_text = "；".join(f"`{md_escape(c)}`" for c in cues)
    if prefix and cue_text:
        return f"{prefix}：{cue_text}"
    if prefix:
        return prefix
    if cue_text:
        return cue_text
    return (
        f"+{count} 行改动"
        if side == "added" and count is not None
        else (f"-{count} 行删改" if count is not None else "二进制变更")
    )


def resolve_task_slug(task_arg: str | None, branch: str) -> str:
    raw = (task_arg or "").strip() or (branch if branch not in ("", "DETACHED") else "")
    slug = re.sub(r"[^A-Za-z0-9._-]+", "-", raw).lstrip(".-")
    return slug or "default"


def read_delivery_ceiling(
    root: Path, task_arg: str | None, branch: str
) -> tuple[str | None, str | None]:
    slug = resolve_task_slug(task_arg, branch)
    baseline_path = root / ".arc" / "artifacts" / slug / "baseline.json"
    if not baseline_path.is_file():
        return None, None
    try:
        data = json.loads(baseline_path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return None, None
    ceiling = data.get("delivery_ceiling")
    if isinstance(ceiling, str) and ceiling in STAGE_RANKS:
        return ceiling, slug
    return None, None


def collect_summary(
    root: Path,
    base_arg: str | None,
    head_ref: str,
    worktree_flag: bool = False,
    task_arg: str | None = None,
) -> dict[str, Any]:
    _, branch_raw, _ = run_git(root, ["rev-parse", "--abbrev-ref", "HEAD"])
    branch = branch_raw.strip() or "DETACHED"
    rc, head_sha, err = run_git(root, ["rev-parse", "--verify", head_ref])
    if rc != 0:
        raise RuntimeError(f"invalid --head ref '{head_ref}': {err.strip()}")
    head_sha = head_sha.strip()
    base_label, base_sha = resolve_base_ref(root, base_arg, head_ref, branch, head_sha)
    _, remote_raw, _ = run_git(root, ["remote", "-v"])
    push_remotes = sorted(
        {
            line.split()[0] + " -> " + line.split()[1]
            for line in remote_raw.splitlines()
            if "(push)" in line and len(line.split()) >= 2
        }
    )
    _, dirty_raw, _ = run_git(root, ["status", "--porcelain", "-uall"])
    dirty_files = [line for line in dirty_raw.splitlines() if line.strip()]

    use_worktree = worktree_flag or (
        base_arg is None and head_sha == base_sha and bool(dirty_files)
    )
    mode = "worktree" if use_worktree else "commit-range"

    commits: list[str] = []
    if not use_worktree:
        log_range = f"{base_sha}..{head_sha}" if base_sha != EMPTY_TREE else head_sha
        _, commits_raw, _ = run_git(root, ["log", "--oneline", log_range])
        commits = [line.strip() for line in commits_raw.splitlines() if line.strip()]
        _, ns_raw, _ = run_git_bytes(
            root, ["diff", "--name-status", "-z", "-M", base_sha, head_sha]
        )
        _, num_raw, _ = run_git_bytes(
            root, ["diff", "--numstat", "-z", "-M", base_sha, head_sha]
        )
        _, patch_raw, _ = run_git(
            root, ["diff", "-U0", "-M", "--no-color", base_sha, head_sha]
        )
    else:
        diff_base = head_sha if worktree_flag else base_sha
        _, ns_raw, _ = run_git_bytes(
            root, ["diff", "--name-status", "-z", "-M", diff_base]
        )
        _, num_raw, _ = run_git_bytes(
            root, ["diff", "--numstat", "-z", "-M", diff_base]
        )
        _, patch_raw, _ = run_git(root, ["diff", "-U0", "-M", "--no-color", diff_base])

    entries = parse_name_status_z(ns_raw)
    numstats = parse_numstat_z(num_raw)
    cues = extract_diff_cues(patch_raw)

    total_added = 0
    total_deleted = 0
    seen_paths: set[str] = set()
    files: list[dict[str, Any]] = []
    for entry in entries:
        path = entry["path"]
        seen_paths.add(path)
        added, deleted = numstats.get(path, (0, 0))
        if added is not None:
            total_added += added
        if deleted is not None:
            total_deleted += deleted
        file_cues = cues.get(path, {"added": [], "deleted": []})
        files.append(
            {
                "path": path,
                "old_path": entry["old_path"],
                "status": entry["status"],
                "label": entry["label"],
                "added": added,
                "deleted": deleted,
                "added_cues": file_cues["added"],
                "deleted_cues": file_cues["deleted"],
            }
        )

    if use_worktree:
        _, untracked_b, _ = run_git_bytes(
            root, ["ls-files", "--others", "--exclude-standard", "-z"]
        )
        for tok in untracked_b.split(b"\0"):
            if not tok:
                continue
            rel_path = os.fsdecode(tok)
            if rel_path in seen_paths:
                continue
            item = inspect_untracked_file(root, rel_path)
            if item["added"] is not None:
                total_added += item["added"]
            files.append(item)
        files.sort(key=lambda x: x["path"])

    ceiling, ceiling_task = read_delivery_ceiling(root, task_arg, branch)
    return {
        "repo_root": str(root),
        "mode": mode,
        "branch": branch,
        "head": head_sha,
        "head_short": head_sha[:8],
        "base_label": base_label,
        "base": base_sha,
        "base_short": base_sha[:8],
        "push_remotes": push_remotes,
        "delivery_ceiling": ceiling,
        "delivery_ceiling_task": ceiling_task,
        "dirty_count": len(dirty_files),
        "commits": commits,
        "totals": {
            "files": len(files),
            "added_files": sum(1 for f in files if f["status"] == "A"),
            "deleted_files": sum(1 for f in files if f["status"] == "D"),
            "modified_files": sum(1 for f in files if f["status"] not in {"A", "D"}),
            "added_lines": total_added,
            "deleted_lines": total_deleted,
        },
        "files": files,
    }


def summarize_modified(item: dict[str, Any]) -> str:
    parts: list[str] = []
    if item["old_path"]:
        parts.append(f"重命名自 `{md_escape(item['old_path'])}`")
    if item["added_cues"]:
        parts.append(
            "新增：" + "；".join(f"`{md_escape(c)}`" for c in item["added_cues"])
        )
    if item["deleted_cues"]:
        parts.append(
            "移除：" + "；".join(f"`{md_escape(c)}`" for c in item["deleted_cues"])
        )
    if parts:
        return " | ".join(parts)
    if item["added"] is None or item["deleted"] is None:
        return "二进制文件修改"
    return f"+{item['added']} / -{item['deleted']} 行调整"


def module_bucket(rel_path: str) -> str:
    parts = Path(rel_path).parts
    if len(parts) <= 1:
        return "(root)"
    if len(parts) >= 2 and parts[0] in {
        "skills",
        "tools",
        "docs",
        "internal",
        "cmd",
        "pkg",
        "src",
        "apps",
    }:
        return "/".join(parts[:2])
    return parts[0]


def render_markdown(data: dict[str, Any]) -> str:
    totals = data["totals"]
    grouped: dict[str, list[dict[str, Any]]] = {}
    for item in data["files"]:
        grouped.setdefault(module_bucket(item["path"]), []).append(item)

    range_desc = (
        f"`worktree` vs `{data['head_short']}`（未提交工作区预检）"
        if data["mode"] == "worktree"
        else f"`{data['base_label']}` `{data['base_short']}..{data['head_short']}`"
    )
    lines = [
        "## Push 预检素材与业务语义三分表规范",
        "",
        f"- **Branch / Range**: `{data['branch']}` ({range_desc})",
        f"- **Push Remote**: {', '.join(f'`{r}`' for r in data['push_remotes']) or '未配置远端'}",
        f"- **底层变更规模**: `{len(data['commits'])}` commits | `{len(grouped)}` 个模块 | `{totals['files']}` files (`+{totals['added_files']}` 新增 / `-{totals['deleted_files']}` 删除 / `~{totals['modified_files']}` 修改)",
    ]
    if data.get("delivery_ceiling"):
        lines.append(
            f"- **Delivery Ceiling**: `{data['delivery_ceiling']}` (task: `{data.get('delivery_ceiling_task') or 'default'}`)"
        )
    if data["dirty_count"] and data["mode"] != "worktree":
        lines.append(
            f"- **工作区提示**: 当前有 `{data['dirty_count']}` 条未提交变更未包含在本次 commit 区间内（可传 `--worktree` 预览）。"
        )
    if data["commits"]:
        lines.extend(["", "### 待推送提交", *(f"- `{c}`" for c in data["commits"])])

    lines.extend(
        [
            "",
            "### 底层变更素材（按模块分组，供 AI 核对不漏项，严禁按文件名/行数机械照抄给用户）",
        ]
    )
    if not grouped:
        lines.append("- （无文件变更）")
    else:
        for mod, items in sorted(grouped.items()):
            lines.append(f"- **{mod}**（{len(items)} 项）：")
            for item in items:
                path_label = (
                    f"`{md_escape(item['old_path'])}` -> `{md_escape(item['path'])}`"
                    if item["old_path"]
                    else f"`{md_escape(item['path'])}`"
                )
                if item["status"] == "A":
                    cue = summarize_side(
                        "A", "added", item["added"], item["added_cues"], None
                    )
                    lines.append(f"  - [新增] {path_label}：{cue}")
                elif item["status"] == "D":
                    cue = (
                        "；".join(f"`{md_escape(c)}`" for c in item["deleted_cues"])
                        or "整文件移除"
                    )
                    lines.append(f"  - [删除] {path_label}：{cue}")
                else:
                    cue = summarize_modified(item)
                    lines.append(f"  - [修改] {path_label}：{cue}")

    lines.extend(
        [
            "",
            "### 面向用户的输出模板（AI 必须按业务功能与业务副作用聚合行，并在每行附带涉及文件路径，严禁按代码文件逐行拆成流水账）",
            "",
            "#### 1. 新增功能（Added — 按业务能力总结）",
            "",
            "| 新增业务功能 | 解决什么问题 / 业务效果 | 涉及文件 | 验证结论 |",
            "|---|---|---|---|",
            "| <按业务能力合并填写，勿按文件名逐行拆散> | <用户/业务可感知的新增效果> | <对应新增/改动文件路径> | <实测验证结果> |",
            "",
            "#### 2. 删除与收敛（Deleted — 重点说明业务副作用）",
            "",
            "| 移除的功能 / 旧行为 | 副作用与影响面（谁受影响 / 兼容性 / 行为变化） | 涉及文件 | 替代与验证 |",
            "|---|---|---|---|",
            "| <被删除的业务能力、旧规则或旧入口> | <说明对调用方、历史数据、使用习惯的副作用与风险边界> | <对应删除/改动文件路径> | <替代方案、兜底与验证> |",
            "",
            "#### 3. 修改调整（Modified — 按原有行为 -> 现在行为总结）",
            "",
            "| 修改的业务功能 | 原有行为 -> 现在行为（业务差异与影响） | 涉及文件 | 验证结论 |",
            "|---|---|---|---|",
            "| <被调整的既有业务能力> | <改动前业务表现 -> 改动后业务表现及兼容边界> | <对应修改文件路径> | <实测验证结果> |",
        ]
    )

    return "\n".join(lines) + "\n"


def main() -> int:
    ap = argparse.ArgumentParser(
        description="Generate pre-push Added/Deleted/Modified 3-table Markdown ledger."
    )
    ap.add_argument(
        "--repo", default=".", help="Repository path (default: current directory)"
    )
    ap.add_argument(
        "--base", default=None, help="Base ref/SHA (default: @{u} or merge-base)"
    )
    ap.add_argument("--head", default="HEAD", help="Target ref/SHA (default: HEAD)")
    ap.add_argument(
        "--worktree",
        action="store_true",
        help="Diff HEAD against live working tree + untracked files",
    )
    ap.add_argument(
        "--task",
        default=None,
        help="Task slug to read frozen delivery_ceiling from .arc/artifacts/<slug>/baseline.json",
    )
    ap.add_argument(
        "--require-stage",
        choices=tuple(STAGE_RANKS.keys()),
        default=None,
        help="Verify frozen delivery_ceiling authorizes this delivery stage",
    )
    ap.add_argument(
        "--json", action="store_true", help="Emit JSON payload instead of Markdown"
    )
    ns = ap.parse_args()
    try:
        root = resolve_repo_root(Path(ns.repo))
        data = collect_summary(
            root, ns.base, ns.head, worktree_flag=ns.worktree, task_arg=ns.task
        )
    except RuntimeError as exc:
        print(f"push_summary: {exc}", file=sys.stderr)
        return 2
    ceiling = data.get("delivery_ceiling")
    if ns.require_stage and ceiling is not None:
        if STAGE_RANKS[ns.require_stage] > STAGE_RANKS[ceiling]:
            print(
                f"push_summary: BLOCKED: task '{data.get('delivery_ceiling_task')}' "
                f"delivery_ceiling is '{ceiling}'; stage '{ns.require_stage}' lacks explicit user authorization",
                file=sys.stderr,
            )
            return 1
    if ns.json:
        print(json.dumps(data, ensure_ascii=False, indent=2))
    else:
        print(render_markdown(data), end="")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
