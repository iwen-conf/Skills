#!/usr/bin/env python3
"""Scaffold and verify clean-context live acceptance evidence bundles for arc-audit Mode 2."""

from __future__ import annotations

import argparse
import contextlib
import json
import os
import re
import sqlite3
import subprocess
import sys
import time
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, TypedDict

IMAGE_EXTENSIONS = {".png", ".jpg", ".jpeg", ".webp"}
VISUAL_SURFACES = {"web", "desktop", "mobile"}
ALLOWED_SURFACES = {"web", "desktop", "mobile", "api", "cli"}
ALLOWED_REPAIR_MODES = {"readonly", "authorized"}
ALLOWED_VERDICTS = {"PASS", "FAIL", "BLOCKED"}
ALLOWED_CLEANUP = {"CLEAN", "ATTACHED_EXISTING"}
ALLOWED_TEST_REUSE = {
    "REUSED_REGISTERED",
    "ISOLATED_CLONE_FROM_BASELINE",
    "N_A_NONE_REGISTERED",
}

EVIDENCE_PATH_RE = re.compile(r"(?:screenshots|recordings|logs)/[A-Za-z0-9_.\-/]+")
PLACEHOLDER_RE = re.compile(
    r"<(?:fill|describe|path|screenshot|observation)[^>]*>", re.IGNORECASE
)


class SessionMeta(TypedDict):
    task_slug: str
    title: str
    surface: str
    target_url: str
    repair_mode: str
    started_at: str
    started_epoch: float
    git_head: str
    has_registered_test_context: bool
    registered_envs: list[dict[str, Any]]
    registered_actors: list[dict[str, Any]]
    registered_seeds: list[dict[str, Any]]


class CheckedFile(TypedDict):
    path: str
    exists: bool
    size_bytes: int
    is_image: bool
    valid_image_header: bool
    fresh: bool
    issues: list[str]


class CheckSummary(TypedDict):
    task_slug: str
    bundle_dir: str
    surface: str
    repair_mode: str
    overall_verdict: str
    process_cleanup: str
    valid_screenshots: int
    checked_files: list[CheckedFile]
    violations: list[str]
    ok: bool


def utc_now() -> str:
    return datetime.now(timezone.utc).isoformat().replace("+00:00", "Z")


def git_head(root: Path) -> str:
    proc = subprocess.run(
        ["git", "-C", str(root), "rev-parse", "--short", "HEAD"],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        check=False,
    )
    if proc.returncode == 0 and proc.stdout.strip():
        return proc.stdout.strip()
    return "unknown"


def read_registered_test_context(root: Path) -> dict[str, Any]:
    ctx: dict[str, Any] = {
        "has_registered_test_context": False,
        "registered_envs": [],
        "registered_actors": [],
        "registered_seeds": [],
    }
    db_path = root / ".arc" / "arc.db"
    if not db_path.is_file():
        return ctx
    cred_keys: set[str] = set()
    cred_file = root / ".arc" / "test-credentials.local.json"
    if cred_file.is_file():
        try:
            raw_creds = json.loads(cred_file.read_text(encoding="utf-8"))
            if isinstance(raw_creds, dict):
                cred_keys = {
                    str(k) for k, v in raw_creds.items() if isinstance(v, str) and v
                }
        except (OSError, ValueError):
            cred_keys = set()
    try:
        uri = f"{db_path.resolve().as_uri()}?mode=ro"
        with contextlib.closing(sqlite3.connect(uri, uri=True, timeout=2.0)) as conn:
            conn.row_factory = sqlite3.Row
            tables = {
                r[0]
                for r in conn.execute(
                    "SELECT name FROM sqlite_master WHERE type='table'"
                )
            }
            if "arc_test_envs" in tables:
                rows = conn.execute(
                    "SELECT env_id, kind, base_url, db_engine, db_path, is_default FROM arc_test_envs ORDER BY is_default DESC, env_id ASC"
                ).fetchall()
                ctx["registered_envs"] = [
                    {**dict(r), "is_default": bool(r["is_default"])} for r in rows
                ]
            if "arc_test_actors" in tables:
                rows = conn.execute(
                    "SELECT actor_id, env_id, role, account, credential_key, login_url FROM arc_test_actors ORDER BY actor_id ASC"
                ).fetchall()
                ctx["registered_actors"] = [
                    {
                        "actor_id": r["actor_id"],
                        "env_id": r["env_id"],
                        "role": r["role"],
                        "account": r["account"],
                        "credential_key": r["credential_key"],
                        "credential_ready": (
                            r["credential_key"] in cred_keys
                            or bool(os.environ.get(r["credential_key"]))
                        ),
                        "login_url": r["login_url"],
                    }
                    for r in rows
                ]
            if "arc_seed_entities" in tables:
                rows = conn.execute(
                    "SELECT entity_key, env_id, entity_kind, entity_id, owner_actor FROM arc_seed_entities ORDER BY entity_key ASC"
                ).fetchall()
                ctx["registered_seeds"] = [dict(r) for r in rows]
    except sqlite3.Error:
        return ctx
    ctx["has_registered_test_context"] = bool(
        ctx["registered_actors"] or ctx["registered_seeds"]
    )
    return ctx


def default_matrix_rows(surface: str) -> list[tuple[str, str]]:
    if surface == "web":
        return [
            (
                "Core User Journey (主流程)",
                "screenshots/01-happy-path.png",
            ),
            (
                "Reload Persistence (F5 刷新持久化)",
                "screenshots/02-after-reload.png",
            ),
            (
                "Boundary & Rapid-Click Idempotency (边界值与连点防抖)",
                "screenshots/03-boundary-check.png",
            ),
            (
                "Console & Network Zero Errors (零静默报错日志)",
                "logs/browser-console-network.log",
            ),
            (
                "Responsive Desktop/Mobile Viewports (桌面与窄屏无遮挡)",
                "screenshots/04-mobile-viewport.png",
            ),
        ]
    if surface == "desktop":
        return [
            (
                "A11y Tree Snapshot & Primary Flow (无障碍树与主交互)",
                "screenshots/01-desktop-flow.png",
            ),
            (
                "Window Resize & Disk State Readback (窗口缩放与落盘状态回读)",
                "screenshots/02-desktop-after.png",
            ),
        ]
    if surface == "mobile":
        return [
            (
                "Core Tap & Navigation Journey (模拟器/真机主路径)",
                "screenshots/01-mobile-flow.png",
            ),
            (
                "Background Resume & Rotation Layout (切后台恢复与布局检查)",
                "screenshots/02-mobile-resume.png",
            ),
        ]
    return [
        (
            "Happy Path & Independent Readback (主流程与数据库/文件回读)",
            "logs/01-happy-readback.log",
        ),
        (
            "Invalid Input & AuthZ Rejection (4xx 边界与越权拦截)",
            "logs/02-negative-authz.log",
        ),
        (
            "Duplicate / Idempotent Replay (重复调用幂等性)",
            "logs/03-idempotency.log",
        ),
    ]


def render_report_template(meta: SessionMeta) -> str:
    rows = default_matrix_rows(meta["surface"])
    reuse_default = (
        "PENDING" if meta.get("has_registered_test_context") else "N_A_NONE_REGISTERED"
    )
    lines = [
        f"# Live Acceptance Report — {meta['title']}",
        "",
        f"- Task Slug: `{meta['task_slug']}`",
        f"- Surface: `{meta['surface']}`",
        f"- Target URL / Command: `{meta['target_url'] or 'local'}`",
        f"- Git HEAD: `{meta['git_head']}`",
        f"- Started At: `{meta['started_at']}`",
        f"- Repair Mode: `{meta['repair_mode']}`",
        f"- Test Account & Seed Reuse: `{reuse_default}`",
        "- OVERALL_VERDICT: `PENDING`",
        "- Process Cleanup: `PENDING`",
        "",
    ]
    if (
        meta.get("registered_envs")
        or meta.get("registered_actors")
        or meta.get("registered_seeds")
    ):
        lines.extend(["## Registered Test Environment, Accounts & Seed Data", ""])
        for env in meta.get("registered_envs", []):
            lines.append(
                f"- Env `{env.get('env_id', 'default')}` ({env.get('kind', 'isolated')}): "
                f"url=`{env.get('base_url') or 'local'}`, engine=`{env.get('db_engine', 'turso')}`, "
                f"db=`{env.get('db_path') or 'none'}`"
            )
        for actor in meta.get("registered_actors", []):
            lines.append(
                f"- Actor `{actor.get('actor_id')}` (role=`{actor.get('role')}`): "
                f"account=`{actor.get('account')}`, credential_ready=`{actor.get('credential_ready')}`"
            )
        for seed in meta.get("registered_seeds", []):
            lines.append(
                f"- Seed `{seed.get('entity_key')}` ({seed.get('entity_kind')}): "
                f"id=`{seed.get('entity_id')}`, owner=`{seed.get('owner_actor') or 'shared'}`"
            )
        lines.append("")
    lines.extend(
        [
            "## Acceptance Matrix",
            "",
            "| 业务场景 / 验收项 | 结果 (PASS/FAIL/BLOCKED/NOT_RUN) | 实际观测结果 | 截图/日志证据路径 |",
            "| --- | --- | --- | --- |",
        ]
    )
    for label, sample_path in rows:
        lines.append(f"| {label} | NOT_RUN | <observation> | `{sample_path}` |")

    lines.extend(
        [
            "",
            "## Defects & Authorized Repair",
            "",
            "| ID | Severity | Status | Business Impact & Root Cause | Before Evidence | After Evidence |",
            "| --- | --- | --- | --- | --- | --- |",
            "",
            "## Risk Triage Routing",
            "",
            "- `cost-and-risk-scan.py --diff`: pending",
            "",
        ]
    )
    return "\n".join(lines)


def verify_image_magic(path: Path) -> bool:
    ext = path.suffix.lower()
    try:
        header = path.read_bytes()[:16]
    except OSError:
        return False
    if ext == ".png":
        return header.startswith(b"\x89PNG\r\n\x1a\n")
    if ext in {".jpg", ".jpeg"}:
        return header.startswith(b"\xff\xd8\xff")
    if ext == ".webp":
        return len(header) >= 12 and header[:4] == b"RIFF" and header[8:12] == b"WEBP"
    return True


def extract_field(text: str, field_name: str) -> str:
    pat = re.compile(
        rf"^\s*-\s*{re.escape(field_name)}\s*:\s*`?([A-Za-z0-9_\-]+)`?",
        re.MULTILINE,
    )
    m = pat.search(text)
    return m.group(1).strip() if m else ""


def parse_markdown_section_rows(text: str, heading_prefix: str) -> list[list[str]]:
    in_section = False
    rows: list[list[str]] = []
    for raw in text.splitlines():
        stripped = raw.strip()
        if stripped.startswith("## "):
            if in_section:
                break
            if stripped.startswith(heading_prefix):
                in_section = True
            continue
        if not in_section or not stripped.startswith("|"):
            continue
        cells = [c.strip() for c in stripped.strip("|").split("|")]
        if not cells:
            continue
        if all(
            set(c.replace("-", "").replace(":", "").strip()) == set() for c in cells
        ):
            continue
        rows.append(cells)
    # Skip header row if present
    return rows[1:] if len(rows) >= 1 else []


def cmd_init(args: argparse.Namespace) -> int:
    root = Path(args.repo).expanduser().resolve()
    if not root.is_dir():
        print(f"error: repository path does not exist: {root}", file=sys.stderr)
        return 2

    bundle_dir = root / ".arc" / "artifacts" / args.task_slug / "acceptance"
    for sub in ("screenshots", "recordings", "logs"):
        (bundle_dir / sub).mkdir(parents=True, exist_ok=True)

    test_ctx = read_registered_test_context(root)
    default_url = args.url or ""
    if not default_url and test_ctx["registered_envs"]:
        default_url = str(test_ctx["registered_envs"][0].get("base_url") or "")
    meta: SessionMeta = {
        "task_slug": args.task_slug,
        "title": args.title or args.task_slug,
        "surface": args.surface,
        "target_url": default_url,
        "repair_mode": args.repair_mode,
        "started_at": utc_now(),
        "started_epoch": time.time(),
        "git_head": git_head(root),
        "has_registered_test_context": bool(test_ctx["has_registered_test_context"]),
        "registered_envs": test_ctx["registered_envs"],
        "registered_actors": test_ctx["registered_actors"],
        "registered_seeds": test_ctx["registered_seeds"],
    }
    meta_path = bundle_dir / "session-meta.json"
    meta_path.write_text(
        json.dumps(meta, indent=2, ensure_ascii=False) + "\n", encoding="utf-8"
    )

    report_path = bundle_dir / "acceptance-report.md"
    if args.force or not report_path.exists():
        report_path.write_text(render_report_template(meta), encoding="utf-8")

    payload = {
        "initialized": True,
        "bundle_dir": str(bundle_dir),
        "meta_path": str(meta_path),
        "report_path": str(report_path),
        "meta": meta,
    }
    if args.json:
        print(json.dumps(payload, indent=2, ensure_ascii=False))
    else:
        print(f"Initialized acceptance bundle at {bundle_dir}")
        print(f"  meta:   {meta_path}")
        print(f"  report: {report_path}")
    return 0


def evaluate_bundle(root: Path, task_slug: str, allow_non_pass: bool) -> CheckSummary:
    bundle_dir = root / ".arc" / "artifacts" / task_slug / "acceptance"
    meta_path = bundle_dir / "session-meta.json"
    report_path = bundle_dir / "acceptance-report.md"
    violations: list[str] = []
    checked_files: list[CheckedFile] = []

    surface = "web"
    repair_mode = "readonly"
    started_epoch = 0.0
    has_registered_test_ctx = False
    if not meta_path.is_file():
        violations.append(f"missing session metadata: {meta_path}")
    else:
        try:
            raw_meta = json.loads(meta_path.read_text(encoding="utf-8"))
            if isinstance(raw_meta, dict):
                surface = str(raw_meta.get("surface", "web")).lower()
                repair_mode = str(raw_meta.get("repair_mode", "readonly")).lower()
                started_epoch = float(raw_meta.get("started_epoch", 0.0))
                has_registered_test_ctx = bool(
                    raw_meta.get("has_registered_test_context", False)
                )
        except (OSError, ValueError, TypeError) as exc:
            violations.append(f"invalid session-meta.json: {exc}")
    if not has_registered_test_ctx:
        live_ctx = read_registered_test_context(root)
        has_registered_test_ctx = bool(live_ctx["has_registered_test_context"])

    if not report_path.is_file():
        violations.append(f"missing acceptance report: {report_path}")
        return {
            "task_slug": task_slug,
            "bundle_dir": str(bundle_dir),
            "surface": surface,
            "repair_mode": repair_mode,
            "overall_verdict": "",
            "process_cleanup": "",
            "valid_screenshots": 0,
            "checked_files": checked_files,
            "violations": violations,
            "ok": False,
        }

    report_text = report_path.read_text(encoding="utf-8", errors="replace")
    overall_verdict = extract_field(report_text, "OVERALL_VERDICT").upper()
    process_cleanup = extract_field(report_text, "Process Cleanup").upper()
    report_repair = extract_field(report_text, "Repair Mode").lower()
    if report_repair in ALLOWED_REPAIR_MODES:
        repair_mode = report_repair

    if overall_verdict not in ALLOWED_VERDICTS:
        violations.append(
            f"OVERALL_VERDICT must be PASS|FAIL|BLOCKED (got {overall_verdict or 'missing'})"
        )
    elif overall_verdict != "PASS" and not allow_non_pass:
        violations.append(
            f"OVERALL_VERDICT is {overall_verdict} (pass --allow-non-pass only when validating a failure/blocked report bundle)"
        )

    if process_cleanup not in ALLOWED_CLEANUP:
        violations.append(
            f"Process Cleanup must be CLEAN|ATTACHED_EXISTING (got {process_cleanup or 'missing'})"
        )

    test_reuse = extract_field(report_text, "Test Account & Seed Reuse").upper()
    if overall_verdict == "PASS" and has_registered_test_ctx:
        if test_reuse not in {"REUSED_REGISTERED", "ISOLATED_CLONE_FROM_BASELINE"}:
            violations.append(
                "registered test accounts/seeds exist in .arc/arc.db: "
                f"Test Account & Seed Reuse must be REUSED_REGISTERED or ISOLATED_CLONE_FROM_BASELINE (got {test_reuse or 'missing'})"
            )

    if PLACEHOLDER_RE.search(report_text):
        violations.append(
            "acceptance-report.md still contains unresolved template placeholders"
        )

    # Parse Acceptance Matrix rows
    matrix_rows = parse_markdown_section_rows(report_text, "## Acceptance Matrix")
    if not matrix_rows:
        violations.append("Acceptance Matrix has zero scenario rows")

    pass_scenarios: list[str] = []
    for row_idx, cells in enumerate(matrix_rows, start=1):
        if len(cells) < 4:
            violations.append(
                f"Acceptance Matrix row {row_idx} has fewer than 4 columns"
            )
            continue
        scenario, verdict_cell, obs_cell, _ = (
            cells[0],
            cells[1].upper(),
            cells[2],
            cells[3],
        )
        if overall_verdict == "PASS":
            if verdict_cell != "PASS":
                violations.append(
                    f"OVERALL_VERDICT is PASS but matrix row '{scenario}' has status '{verdict_cell}'"
                )
            if not obs_cell or obs_cell.startswith("<"):
                violations.append(
                    f"matrix row '{scenario}' is missing actual observation text"
                )
        if verdict_cell == "PASS":
            pass_scenarios.append(f"{scenario} {obs_cell}".lower())

    # Validate every referenced evidence file
    referenced_paths = sorted(set(EVIDENCE_PATH_RE.findall(report_text)))
    valid_screenshots = 0
    valid_file_set: set[str] = set()
    bundle_resolved = bundle_dir.resolve()

    for rel_str in referenced_paths:
        target = (bundle_dir / rel_str).resolve()
        file_issues: list[str] = []
        exists = False
        size_bytes = 0
        ext = target.suffix.lower()
        is_img = ext in IMAGE_EXTENSIONS
        valid_header = not is_img
        fresh = False

        try:
            target.relative_to(bundle_resolved)
        except ValueError:
            file_issues.append("path escapes acceptance bundle directory")

        if not file_issues and target.is_file():
            exists = True
            stat = target.stat()
            size_bytes = stat.st_size
            if size_bytes == 0:
                file_issues.append("file is empty (0 bytes)")
            if is_img:
                if size_bytes < 64:
                    file_issues.append(f"image too small ({size_bytes} bytes < 64)")
                valid_header = verify_image_magic(target)
                if not valid_header:
                    file_issues.append(
                        "invalid image magic bytes (not a real PNG/JPEG/WebP)"
                    )
            if started_epoch > 0.0:
                fresh = stat.st_mtime >= (started_epoch - 5.0)
                if not fresh:
                    file_issues.append(
                        "file mtime predates this acceptance session (stale artifact)"
                    )
            else:
                fresh = True
        elif not file_issues:
            file_issues.append("referenced evidence file does not exist on disk")

        checked_files.append(
            {
                "path": rel_str,
                "exists": exists,
                "size_bytes": size_bytes,
                "is_image": is_img,
                "valid_image_header": valid_header,
                "fresh": fresh,
                "issues": file_issues,
            }
        )
        if file_issues:
            violations.append(f"evidence '{rel_str}': {'; '.join(file_issues)}")
        else:
            valid_file_set.add(rel_str)
            if is_img:
                valid_screenshots += 1

    if (
        overall_verdict == "PASS"
        and surface in VISUAL_SURFACES
        and valid_screenshots < 2
    ):
        violations.append(
            f"visual surface '{surface}' requires >= 2 valid fresh screenshots for PASS (found {valid_screenshots})"
        )

    if overall_verdict == "PASS" and surface == "web":
        combined_web = "\n".join(pass_scenarios) + "\n" + report_text.lower()
        if not any(tok in combined_web for tok in ("reload", "f5", "刷新")):
            violations.append(
                "web acceptance PASS requires explicit reload/F5 persistence check"
            )
        if not any(
            tok in combined_web
            for tok in ("boundary", "idempot", "rapid", "边界", "防抖", "幂等")
        ):
            violations.append(
                "web acceptance PASS requires explicit boundary/rapid-click idempotency check"
            )
        if not any(
            tok in combined_web for tok in ("console", "network", "零静默", "报错")
        ):
            violations.append(
                "web acceptance PASS requires explicit console/network error check"
            )

    # Check Authorized Repair before/after proof for FIXED defects
    defect_rows = parse_markdown_section_rows(
        report_text, "## Defects & Authorized Repair"
    )
    for idx, cells in enumerate(defect_rows, start=1):
        if len(cells) < 6:
            continue
        defect_id, status_cell, before_cell, after_cell = (
            cells[0],
            cells[2].upper(),
            cells[4],
            cells[5],
        )
        if status_cell == "FIXED":
            before_refs = [
                p for p in EVIDENCE_PATH_RE.findall(before_cell) if p in valid_file_set
            ]
            after_refs = [
                p for p in EVIDENCE_PATH_RE.findall(after_cell) if p in valid_file_set
            ]
            if not before_refs or not after_refs:
                violations.append(
                    f"FIXED defect '{defect_id or idx}' requires valid verified Before Evidence and After Evidence files"
                )

    return {
        "task_slug": task_slug,
        "bundle_dir": str(bundle_dir),
        "surface": surface,
        "repair_mode": repair_mode,
        "overall_verdict": overall_verdict,
        "process_cleanup": process_cleanup,
        "valid_screenshots": valid_screenshots,
        "checked_files": checked_files,
        "violations": violations,
        "ok": len(violations) == 0,
    }


def cmd_check(args: argparse.Namespace) -> int:
    root = Path(args.repo).expanduser().resolve()
    summary = evaluate_bundle(root, args.task_slug, args.allow_non_pass)
    if args.json:
        print(json.dumps(summary, indent=2, ensure_ascii=False))
    else:
        status = "PASS" if summary["ok"] else "FAIL"
        print(
            f"Acceptance Bundle Check ({summary['task_slug']} / {summary['surface']}): {status} "
            f"[verdict={summary['overall_verdict'] or 'missing'}, cleanup={summary['process_cleanup'] or 'missing'}, "
            f"valid_screenshots={summary['valid_screenshots']}]"
        )
        for v in summary["violations"]:
            print(f"  - FAIL: {v}")
    return 0 if summary["ok"] else 1


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Scaffold and validate arc-audit Mode 2 live acceptance evidence bundles."
    )
    sub = parser.add_subparsers(dest="command", required=True)

    p_init = sub.add_parser(
        "init", help="Initialize .arc/artifacts/<slug>/acceptance/ bundle."
    )
    p_init.add_argument("--repo", default=".", help="Repository root path.")
    p_init.add_argument("--task-slug", required=True, help="Task or acceptance slug.")
    p_init.add_argument(
        "--surface",
        default="web",
        choices=sorted(ALLOWED_SURFACES),
        help="Target product surface (default: web).",
    )
    p_init.add_argument(
        "--title", default="", help="Human-readable feature/acceptance title."
    )
    p_init.add_argument("--url", default="", help="Local URL or command under test.")
    p_init.add_argument(
        "--repair-mode",
        default="readonly",
        choices=sorted(ALLOWED_REPAIR_MODES),
        help="Whether user authorized fixing discovered defects (default: readonly).",
    )
    p_init.add_argument(
        "--force", action="store_true", help="Overwrite existing acceptance-report.md."
    )
    p_init.add_argument("--json", action="store_true", help="Emit JSON output.")

    p_check = sub.add_parser(
        "check", help="Validate acceptance report and screenshot/log provenance."
    )
    p_check.add_argument("--repo", default=".", help="Repository root path.")
    p_check.add_argument("--task-slug", required=True, help="Task or acceptance slug.")
    p_check.add_argument(
        "--allow-non-pass",
        action="store_true",
        help="Allow validating an honest FAIL or BLOCKED report bundle.",
    )
    p_check.add_argument("--json", action="store_true", help="Emit JSON output.")

    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv if argv is not None else sys.argv[1:])
    if args.command == "init":
        return cmd_init(args)
    return cmd_check(args)


if __name__ == "__main__":
    raise SystemExit(main())
