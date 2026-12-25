#!/usr/bin/env python3
"""Code + .arc/arc.db wave compiler, parallel worktree orchestrator, and stateless cross-agent handoff CLI.

Python 3 standard library only. Works alongside `arc` (0.6+) and `git`.
Subcommands:
  arc-wave status   [--repo DIR] [--json]
  arc-wave plan     [--repo DIR] [--json] <anchor_or_path>...
  arc-wave handoff  [--repo DIR] --task ID --agent NAME [--note TEXT] [--scope p1,p2|@file]
  arc-wave worktree <spawn|list|merge|land|finish|cleanup|check> [--repo DIR] ...
"""

from __future__ import annotations

import argparse
import contextlib
import datetime as dt
import fnmatch
import json
import os
import re
import shutil
import sqlite3
import subprocess
import sys
from pathlib import Path
from typing import Any

CONTRACT_RE = re.compile(
    r"(?:openapi|swagger).*\.(?:ya?ml|json)$|\.proto$|migrations?/.*\.sql$|schema\.sql$",
    re.IGNORECASE,
)
HUB_NAMES = {
    "main.go",
    "router.go",
    "routes.go",
    "wire.go",
    "wire_gen.go",
    "package.json",
    "pnpm-lock.yaml",
    "go.mod",
    "go.sum",
    "Cargo.toml",
    "index.ts",
    "index.tsx",
    "App.tsx",
    "App.swift",
}
SKIP_DIRS = {
    ".git",
    "node_modules",
    ".arc",
    ".venv",
    ".ai-code-index",
    "vendor",
    "dist",
    "build",
    "__pycache__",
    ".mypy_cache",
    ".pytest_cache",
    ".ruff_cache",
}
GO_IMPORT_SINGLE_RE = re.compile(r'^\s*import\s+(?:[A-Za-z_.\w]*\s+)?"([^"]+)"', re.M)
GO_IMPORT_BLOCK_RE = re.compile(r"^\s*import\s*\((.*?)\)", re.M | re.S)
GO_IMPORT_LINE_RE = re.compile(r'^\s*(?:[A-Za-z_.\w]*\s+)?"([^"]+)"', re.M)
JS_IMPORT_RE = re.compile(
    r'^\s*import\s+(?:[\w*{}\s,]+\s+from\s+)?["\']([^"\']+)["\']|require\(\s*["\']([^"\']+)["\']\s*\)',
    re.M,
)
PY_IMPORT_RE = re.compile(
    r"^\s*(?:from\s+(\.+[\w.]*|[\w.]+)\s+import\b|import\s+([\w.]+))", re.M
)


def utc_now() -> str:
    return dt.datetime.now(dt.timezone.utc).isoformat().replace("+00:00", "Z")


def run_quiet(cmd: list[str], cwd: Path) -> tuple[int, str]:
    try:
        proc = subprocess.run(
            cmd,
            cwd=str(cwd),
            text=True,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            timeout=15,
            check=False,
        )
        return proc.returncode, (proc.stdout or "").strip()
    except Exception:
        return 127, ""


def find_repo_root(start: Path) -> Path:
    cur = start.resolve()
    for candidate in (cur, *cur.parents):
        if (candidate / ".git").exists():
            return candidate
    for candidate in (cur, *cur.parents):
        if (candidate / ".arc").is_dir():
            return candidate
    return cur


def is_arc_active(root: Path) -> bool:
    manifest = root / ".arc" / "arc.json"
    if not manifest.is_file():
        return False
    try:
        data = json.loads(manifest.read_text(encoding="utf-8"))
        return bool(data.get("active", True))
    except Exception:
        return False


def read_arc_db(root: Path, task_id: str | None = None) -> dict[str, Any]:
    db_path = root / ".arc" / "arc.db"
    active = is_arc_active(root)
    info: dict[str, Any] = {
        "present": db_path.is_file(),
        "active": active,
        "tasks": [],
        "pending_outbox": 0,
        "recent_events": [],
        "test_env": {
            "envs": [],
            "actors": [],
            "seeds": [],
        },
    }
    if not db_path.is_file():
        return info
    cred_keys: set[str] = set()
    cred_file = root / ".arc" / "test-credentials.local.json"
    if cred_file.is_file():
        try:
            raw_creds = json.loads(cred_file.read_text(encoding="utf-8"))
            if isinstance(raw_creds, dict):
                cred_keys = {
                    str(k) for k, v in raw_creds.items() if isinstance(v, str) and v
                }
        except Exception:
            cred_keys = set()
    session_actors: set[str] = set()
    sess_file = root / ".arc" / "sessions.local.json"
    if sess_file.is_file():
        try:
            raw_sess = json.loads(sess_file.read_text(encoding="utf-8"))
            if isinstance(raw_sess, dict):
                session_actors = {
                    str(k)
                    for k, v in raw_sess.items()
                    if isinstance(v, dict) and str(v.get("token", "")).strip()
                }
        except Exception:
            session_actors = set()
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
            if "arc_tasks" in tables:
                cols = {r[1] for r in conn.execute("PRAGMA table_info(arc_tasks)")}
                sel = [
                    c
                    for c in ("id", "title", "status", "version", "updated")
                    if c in cols
                ]
                if sel:
                    rows = conn.execute(
                        f"SELECT {', '.join(sel)} FROM arc_tasks "
                        f"ORDER BY CASE WHEN status != 'done' THEN 0 ELSE 1 END, rowid DESC LIMIT 50"
                    ).fetchall()
                    info["tasks"] = [dict(r) for r in rows]
                    if task_id:
                        row = conn.execute(
                            f"SELECT {', '.join(sel)} FROM arc_tasks WHERE id=?",
                            (task_id,),
                        ).fetchone()
                        info["requested_task"] = dict(row) if row else None
            if "arc_outbox" in tables:
                row = conn.execute(
                    "SELECT COUNT(*) FROM arc_outbox WHERE status='pending'"
                ).fetchone()
                info["pending_outbox"] = int(row[0]) if row else 0
            if "arc_events" in tables:
                rows = conn.execute(
                    "SELECT id, aggregate, aggregate_id, kind, created FROM arc_events ORDER BY rowid DESC LIMIT 8"
                ).fetchall()
                info["recent_events"] = [dict(r) for r in rows]
            if "arc_test_envs" in tables:
                rows = conn.execute(
                    "SELECT env_id, kind, base_url, db_engine, db_path, is_default, updated_at FROM arc_test_envs ORDER BY is_default DESC, env_id ASC"
                ).fetchall()
                info["test_env"]["envs"] = [
                    {**dict(r), "is_default": bool(r["is_default"])} for r in rows
                ]
            if "arc_test_actors" in tables:
                rows = conn.execute(
                    "SELECT actor_id, env_id, role, account, credential_key, login_url, updated_at FROM arc_test_actors ORDER BY actor_id ASC"
                ).fetchall()
                info["test_env"]["actors"] = [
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
                        "session_cached": r["actor_id"] in session_actors,
                        "login_url": r["login_url"],
                    }
                    for r in rows
                ]
            if "arc_seed_entities" in tables:
                rows = conn.execute(
                    "SELECT entity_key, env_id, entity_kind, entity_id, owner_actor, source_save_id FROM arc_seed_entities ORDER BY entity_key ASC"
                ).fetchall()
                info["test_env"]["seeds"] = [dict(r) for r in rows]
    except sqlite3.Error as exc:
        info["db_warning"] = str(exc)
    return info


def read_handoffs(root: Path) -> list[dict[str, Any]]:
    hdir = root / ".arc" / "handoff"
    if not hdir.is_dir():
        return []
    packets: list[dict[str, Any]] = []
    for p in sorted(hdir.glob("*.json"), key=lambda x: x.stat().st_mtime, reverse=True)[
        :10
    ]:
        try:
            packets.append(json.loads(p.read_text(encoding="utf-8")))
        except Exception:
            continue
    return packets


def latest_gate_report(root: Path) -> str | None:
    art = root / ".arc" / "artifacts"
    if not art.is_dir():
        return None
    reports = sorted(
        art.glob("*/reports/gate-*.txt"), key=lambda x: x.stat().st_mtime, reverse=True
    )
    return str(reports[0].relative_to(root)) if reports else None


def cmd_status(args: argparse.Namespace) -> int:
    root = find_repo_root(Path(args.repo))
    _, branch = run_quiet(["git", "rev-parse", "--abbrev-ref", "HEAD"], root)
    _, head = run_quiet(["git", "rev-parse", "--short", "HEAD"], root)
    _, status_lines = run_quiet(["git", "status", "--porcelain", "-uall"], root)
    _, wt_raw = run_quiet(["git", "worktree", "list", "--porcelain"], root)
    worktrees = [
        line.split(" ", 1)[1]
        for line in wt_raw.splitlines()
        if line.startswith("worktree ")
    ]
    dirty = [line for line in status_lines.splitlines() if line.strip()]
    dirty_paths = git_dirty_paths(root)
    db_info = read_arc_db(root)
    handoffs = read_handoffs(root)
    primary_root = find_primary_repo_root(root)
    wt_residue = inspect_worktree_residue(primary_root)
    latest_scope = set(handoffs[0].get("write_scope") or []) if handoffs else set()
    unscoped_dirty = [p for p in dirty_paths if p not in latest_scope]
    branch_label = branch or "UNBORN"
    head_label = head or "NONE"
    payload = {
        "repo_root": str(root),
        "git": {
            "branch": branch_label,
            "head": head_label,
            "dirty_count": len(dirty),
            "unscoped_dirty_count": len(unscoped_dirty),
            "dirty": dirty[:30],
        },
        "worktrees": worktrees,
        "worktree_residue": wt_residue,
        "arc_cli": shutil.which("arc") is not None,
        "arc_db": db_info,
        "handoffs": handoffs,
        "latest_gate_report": latest_gate_report(root),
    }
    if args.json:
        print(json.dumps(payload, ensure_ascii=False, indent=2))
        return 0
    print(
        f"Repo: {root} ({branch_label} @ {head_label}, dirty={len(dirty)}, worktrees={len(worktrees)})"
    )
    print(
        f"arc.db: {'active' if db_info['present'] else 'absent'} | pending_outbox={db_info['pending_outbox']}"
    )
    tenv = db_info.get("test_env") or {}
    t_envs = tenv.get("envs") or []
    t_actors = tenv.get("actors") or []
    t_seeds = tenv.get("seeds") or []
    if t_envs or t_actors or t_seeds:
        primary = t_envs[0] if t_envs else {}
        ready_actors = sum(1 for a in t_actors if a.get("credential_ready"))
        print(
            f"TestEnv: {primary.get('env_id', 'default')} "
            f"(engine={primary.get('db_engine', 'turso')} db={primary.get('db_path') or 'none'}, "
            f"actors={ready_actors}/{len(t_actors)} ready, seeds={len(t_seeds)})"
        )
    for t in [x for x in db_info["tasks"] if x.get("status") != "done"][:8]:
        print(
            f"  - {t.get('id')} [{t.get('status')} v{t.get('version', '?')}]: {t.get('title', '')}"
        )
    if handoffs:
        h = handoffs[0]
        print(
            f"Latest Handoff: task={h.get('task_id')} from={h.get('agent')} at={h.get('timestamp')} head={h.get('head')}"
        )
        if h.get("note"):
            print(f"  Note: {h['note']}")
        if h.get("write_scope"):
            print(f"  Scope: {', '.join(h['write_scope'])}")
    if payload["latest_gate_report"]:
        print(f"Latest Gate: {payload['latest_gate_report']}")
    if unscoped_dirty:
        print(
            f"Peer-WIP: {len(unscoped_dirty)} uncommitted path(s) outside declared handoff scope — "
            "inspect git diff before editing overlapping files to avoid reverting another agent's work"
        )
    if wt_residue:
        print(
            f"Worktree-Residue: {len(wt_residue)} unmerged or lingering worktree/branch item(s) — "
            "run `arc-wave worktree merge` / `arc-wave worktree land` before commit/push:"
        )
        for issue in wt_residue[:8]:
            print(f"  - [{issue['kind']}] {issue['detail']}")
    return 0


def sibling_tests_for(rel_file: Path, root: Path) -> list[str]:
    parent = root / rel_file.parent
    if not parent.is_dir():
        return []
    stem = rel_file.stem
    targets = {
        f"{stem}_test.go",
        f"test_{stem}.py",
        f"{stem}_test.py",
        f"{stem}.test.ts",
        f"{stem}.test.tsx",
        f"{stem}.spec.ts",
    }
    return sorted(
        str(c.relative_to(root))
        for c in parent.iterdir()
        if c.is_file() and c.name in targets
    )


def resolve_anchor_files(anchor: str, root: Path) -> list[str]:
    resolved_root = root.resolve()
    cand_path = Path(anchor).expanduser()
    if not cand_path.is_absolute():
        cwd_cand = Path.cwd() / cand_path
        root_cand = resolved_root / cand_path
        cand_path = cwd_cand if cwd_cand.exists() else root_cand
    p: Path | None = None
    try:
        cand_resolved = cand_path.resolve()
        cand_resolved.relative_to(resolved_root)
        p = cand_resolved
    except (OSError, ValueError):
        p = None
    files: set[str] = set()
    if p is not None and p.is_file():
        rel = p.relative_to(resolved_root)
        return sorted({str(rel), *sibling_tests_for(rel, resolved_root)})
    if p is not None and p.is_dir():
        return sorted(
            str(f.relative_to(resolved_root))
            for f in p.rglob("*")
            if f.is_file()
            and not any(
                part in SKIP_DIRS or part.startswith(".")
                for part in f.relative_to(resolved_root).parts
            )
        )
    if shutil.which("arc"):
        rc, out = run_quiet(["arc", "idx", "files", anchor], resolved_root)
        if rc == 0 and out:
            for line in out.splitlines():
                cand = resolved_root / line.strip()
                if cand.is_file():
                    rel = cand.relative_to(resolved_root)
                    files.update({str(rel), *sibling_tests_for(rel, resolved_root)})
    if not files:
        rc, out = run_quiet(["git", "grep", "-l", "-F", anchor], resolved_root)
        if rc == 0 and out:
            for line in out.splitlines()[:15]:
                cand = resolved_root / line.strip()
                if cand.is_file():
                    rel = cand.relative_to(resolved_root)
                    files.update({str(rel), *sibling_tests_for(rel, resolved_root)})
    if not files:
        for cand in sorted(resolved_root.rglob("*")):
            if not cand.is_file() or cand.stat().st_size > 256_000:
                continue
            if any(
                pt.startswith(".") or pt in SKIP_DIRS
                for pt in cand.relative_to(resolved_root).parts
            ):
                continue
            if anchor in cand.read_text(encoding="utf-8", errors="ignore"):
                rel = cand.relative_to(resolved_root)
                files.update({str(rel), *sibling_tests_for(rel, resolved_root)})
                if len(files) >= 15:
                    break
    return sorted(files) or [anchor]


def resolve_py_import(raw_mod: str, file_dir: Path) -> str:
    if raw_mod.startswith("."):
        dots = len(raw_mod) - len(raw_mod.lstrip("."))
        tail = raw_mod[dots:].replace(".", "/").strip("/")
        base = file_dir
        for _ in range(max(0, dots - 1)):
            if base == Path(".") or base == base.parent:
                break
            base = base.parent
        joined = (base / tail).as_posix() if tail else base.as_posix()
        return "" if joined == "." else joined.strip("/")
    return raw_mod.replace(".", "/").strip("/")


def extract_local_imports(files: list[str], root: Path) -> set[str]:
    tokens: set[str] = set()
    for rel in files:
        fp = root / rel
        if not fp.is_file() or fp.stat().st_size > 512_000:
            continue
        txt = fp.read_text(encoding="utf-8", errors="ignore")
        ext = fp.suffix.lower()
        file_dir = Path(rel).parent
        if ext == ".go":
            for m in GO_IMPORT_SINGLE_RE.findall(txt):
                val = m.strip().strip("/")
                if val:
                    tokens.add(val)
            for block in GO_IMPORT_BLOCK_RE.findall(txt):
                for m in GO_IMPORT_LINE_RE.findall(block):
                    val = m.strip().strip("/")
                    if val:
                        tokens.add(val)
        elif ext in {".py", ".pyi"}:
            for from_mod, imp_mod in PY_IMPORT_RE.findall(txt):
                raw_mod = (from_mod or imp_mod).strip()
                resolved = resolve_py_import(raw_mod, file_dir)
                if resolved:
                    tokens.add(resolved)
        else:
            for m1, m2 in JS_IMPORT_RE.findall(txt):
                raw = (m1 or m2).strip()
                if raw.startswith("."):
                    norm = os.path.normpath((file_dir / raw).as_posix()).lstrip("./")
                    if norm and norm != ".":
                        tokens.add(norm)
                elif raw:
                    tokens.add(raw.strip("/"))
    return {tok for tok in tokens if tok}


def cmd_plan(args: argparse.Namespace) -> int:
    root = find_repo_root(Path(args.repo))
    raw_units: list[dict[str, Any]] = []
    for idx, anchor in enumerate(args.anchors):
        matched = resolve_anchor_files(anchor, root)
        contracts = [f for f in matched if CONTRACT_RE.search(f)]
        hubs = [f for f in matched if Path(f).name in HUB_NAMES and f not in contracts]
        exclusive = [f for f in matched if f not in contracts and f not in hubs]
        raw_units.append(
            {
                "id": f"U{idx + 1}",
                "anchors": [anchor],
                "contracts": contracts,
                "exclusive": exclusive
                or ([anchor] if not contracts and not hubs else []),
                "hubs": hubs,
            }
        )

    units: list[dict[str, Any]] = []
    for item in raw_units:
        s_item = set(item["exclusive"])
        merged = False
        for ex in units:
            s_ex = set(ex["exclusive"])
            if (
                s_item
                and s_ex
                and (len(s_item & s_ex) / max(1, min(len(s_item), len(s_ex)))) >= 0.4
            ):
                ex["anchors"].extend(item["anchors"])
                ex["contracts"] = sorted(set(ex["contracts"]) | set(item["contracts"]))
                ex["exclusive"] = sorted(s_ex | s_item)
                ex["hubs"] = sorted(set(ex["hubs"]) | set(item["hubs"]))
                merged = True
                break
        if not merged:
            units.append(item)

    deps: dict[str, set[str]] = {u["id"]: set() for u in units}
    unit_dirs = {
        u["id"]: {str(Path(f).parent) for f in u["exclusive"] if "/" in f}
        for u in units
    }
    unit_imports = {u["id"]: extract_local_imports(u["exclusive"], root) for u in units}
    for caller in units:
        for provider in units:
            if caller["id"] != provider["id"] and any(
                d
                and d != "."
                and any(
                    imp == d or imp.endswith("/" + d) or d.endswith("/" + imp)
                    for imp in unit_imports[caller["id"]]
                )
                for d in unit_dirs[provider["id"]]
            ):
                deps[caller["id"]].add(provider["id"])

    waves: list[dict[str, Any]] = []
    all_contracts = sorted({f for u in units for f in u["contracts"]})
    if all_contracts:
        waves.append(
            {
                "wave": 0,
                "kind": "contract-freeze",
                "parallel": False,
                "tasks": [{"id": "W0-CONTRACT", "write_scope": all_contracts}],
            }
        )

    remaining = [u for u in units if u["exclusive"]]
    placed: set[str] = set()
    scope_owners: dict[str, str] = {}
    wave_num = 1 if all_contracts else 0
    while remaining:
        batch: list[dict[str, Any]] = []
        used: set[str] = set()
        nxt: list[dict[str, Any]] = []
        for u in remaining:
            overlap_owners = {
                scope_owners[f] for f in u["exclusive"] if f in scope_owners
            }
            if overlap_owners:
                deps[u["id"]].update(overlap_owners)
            if not (deps[u["id"]] - placed) and not (set(u["exclusive"]) & used):
                batch.append(u)
                used |= set(u["exclusive"])
            else:
                nxt.append(u)
        if not batch:
            batch.append(nxt.pop(0))
        for u in batch:
            for f in u["exclusive"]:
                scope_owners[f] = u["id"]
        waves.append(
            {
                "wave": wave_num,
                "kind": "implementation",
                "parallel": len(batch) > 1,
                "tasks": [
                    {
                        "id": u["id"],
                        "anchors": u["anchors"],
                        "write_scope": u["exclusive"],
                        "depends_on": sorted(deps[u["id"]]),
                    }
                    for u in batch
                ],
            }
        )
        placed.update(u["id"] for u in batch)
        remaining = nxt
        wave_num += 1

    all_hubs = sorted({f for u in units for f in u["hubs"]})
    if all_hubs:
        waves.append(
            {
                "wave": wave_num,
                "kind": "hub-wiring",
                "parallel": False,
                "tasks": [{"id": f"W{wave_num}-WIRE", "write_scope": all_hubs}],
            }
        )

    if args.json:
        print(
            json.dumps(
                {"repo_root": str(root), "waves": waves}, ensure_ascii=False, indent=2
            )
        )
    else:
        for w in waves:
            print(
                f"Wave {w['wave']} [{w['kind']} | {'PARALLEL worktrees' if w['parallel'] else 'SERIAL'}]:"
            )
            for t in w["tasks"]:
                print(f"  - {t['id']}: scope={t['write_scope']}")
    return 0


def git_dirty_paths(root: Path) -> list[str]:
    try:
        proc = subprocess.run(
            ["git", "status", "--porcelain=v1", "-z", "-uall"],
            cwd=str(root),
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            timeout=15,
            check=False,
        )
    except Exception:
        return []
    if proc.returncode != 0:
        return []
    fields = proc.stdout.split(b"\0")
    paths: list[str] = []
    i = 0
    while i < len(fields):
        rec = fields[i]
        i += 1
        if len(rec) < 4:
            continue
        xy = rec[:2].decode("ascii", "replace")
        path = os.fsdecode(rec[3:])
        if "R" in xy or "C" in xy:
            i += 1
        if path == ".arc" or path.startswith(".arc/"):
            continue
        paths.append(path)
    return paths


def parse_handoff_scope(raw: str, cwd: Path) -> list[str]:
    text = (raw or "").strip()
    if not text:
        return []
    if text.startswith("@"):
        scope_path = Path(text[1:])
        if not scope_path.is_absolute():
            scope_path = cwd / scope_path
        if not scope_path.is_file():
            raise SystemExit(f"arc-wave: scope file not found: {scope_path}")
        entries: list[str] = []
        for raw_line in scope_path.read_text(encoding="utf-8").splitlines():
            line = raw_line.rstrip("\r")
            if " #" in line:
                line = line.split(" #", 1)[0]
            line = line.strip()
            if not line or line.startswith("#"):
                continue
            entries.append(line[2:] if line.startswith("./") else line)
        return entries
    return [s.strip() for s in text.split(",") if s.strip()]


def cmd_handoff(args: argparse.Namespace) -> int:
    root = find_repo_root(Path(args.repo))
    hdir = root / ".arc" / "handoff"
    hdir.mkdir(parents=True, exist_ok=True)
    _, branch = run_quiet(["git", "rev-parse", "--abbrev-ref", "HEAD"], root)
    _, head = run_quiet(["git", "rev-parse", "HEAD"], root)
    dirty = git_dirty_paths(root)
    db_info = read_arc_db(root, task_id=args.task)
    task_row = db_info.get("requested_task") or next(
        (t for t in db_info["tasks"] if t.get("id") == args.task), None
    )
    scope = parse_handoff_scope(args.scope or "", Path.cwd())
    packet = {
        "task_id": args.task,
        "agent": args.agent,
        "timestamp": utc_now(),
        "branch": branch or "UNBORN",
        "head": head or "NONE",
        "arc_task": task_row,
        "write_scope": scope,
        "dirty_files": dirty,
        "test_context": db_info.get("test_env")
        or {"envs": [], "actors": [], "seeds": []},
        "latest_gate_report": latest_gate_report(root),
        "note": args.note or "",
    }
    out_path = hdir / f"{re.sub(r'[^A-Za-z0-9._-]+', '_', args.task)}.json"
    out_path.write_text(
        json.dumps(packet, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )
    if (
        shutil.which("arc")
        and is_arc_active(root)
        and (root / ".arc" / "arc.db").is_file()
    ):
        run_quiet(["arc", "update", "--changed-only", "--repo", str(root)], root)
    print(
        json.dumps(
            {"saved": str(out_path.relative_to(root)), "packet": packet},
            ensure_ascii=False,
            indent=2,
        )
    )
    return 0


CAMPAIGN_RE = re.compile(r"^[A-Za-z0-9._-]{1,64}$")
TASK_ID_SAFE_RE = re.compile(r"^[A-Za-z0-9._-]{1,128}$")
WT_LEAF_FILE_RE = re.compile(r"^(T\d{2}-[A-Z0-9]+-\d{2})-.+\.md$")
WT_CARD_STATUS_RE = re.compile(r"状态：\s*`?(\[[ x/?!-]\])`?")
WT_NUM_PREFIX_RE = re.compile(r"^(\d{2})-(.+)$")


def run_cmd_full(cmd: list[str], cwd: Path, timeout: int = 30) -> tuple[int, str, str]:
    try:
        proc = subprocess.run(
            cmd,
            cwd=str(cwd),
            text=True,
            capture_output=True,
            timeout=timeout,
            check=False,
        )
        return proc.returncode, (proc.stdout or "").strip(), (proc.stderr or "").strip()
    except (OSError, subprocess.SubprocessError) as exc:
        return 127, "", str(exc)


def find_primary_repo_root(start: Path) -> Path:
    root = find_repo_root(start)
    rc, gdir_raw = run_quiet(["git", "rev-parse", "--git-common-dir"], root)
    if rc == 0 and gdir_raw:
        gdir = Path(gdir_raw)
        if not gdir.is_absolute():
            gdir = (root / gdir).resolve()
        else:
            gdir = gdir.resolve()
        if gdir.name == ".git":
            return gdir.parent.resolve()
    return root


def ensure_arc_ignored(repo_dir: Path) -> None:
    arc_dir = repo_dir / ".arc"
    arc_dir.mkdir(parents=True, exist_ok=True)
    gi = arc_dir / ".gitignore"
    if not gi.exists():
        gi.write_text("*\n", encoding="utf-8")


def locate_gate_script(primary_root: Path) -> Path | None:
    candidates = [
        primary_root / "skills" / "arc-code" / "scripts" / "gate.sh",
        Path(__file__).resolve().parents[1]
        / "skills"
        / "arc-code"
        / "scripts"
        / "gate.sh",
        Path.home() / ".agents" / "skills" / "arc-code" / "scripts" / "gate.sh",
    ]
    for cand in candidates:
        if cand.is_file():
            return cand.resolve()
    return None


def scope_matches_path(rel_path: str, patterns: list[str]) -> bool:
    norm = rel_path.strip().lstrip("./")
    for raw_pat in patterns:
        pat = raw_pat.strip().lstrip("./")
        if not pat:
            continue
        if pat in ("*", "**"):
            return True
        if pat.endswith("/"):
            if norm.startswith(pat):
                return True
        elif norm == pat or norm.startswith(pat + "/") or fnmatch.fnmatch(norm, pat):
            return True
    return False


def parse_leaf_card_metadata(
    leaf_path: Path, primary_root: Path, nn_prefix: str
) -> dict[str, Any]:
    lm = WT_LEAF_FILE_RE.match(leaf_path.name)
    leaf_id = lm.group(1) if lm else leaf_path.stem
    text = leaf_path.read_text(encoding="utf-8", errors="replace")
    sm = WT_CARD_STATUS_RE.search(text)
    status = sm.group(1) if sm else "[ ]"
    task_id = f"TASK-{nn_prefix}-{leaf_id}"
    wave = ""
    write_scope: list[str] = []
    frozen: list[str] = []
    for line in text.splitlines():
        if "|" not in line:
            continue
        cells = [c.strip() for c in line.strip().strip("|").split("|")]
        if len(cells) < 2:
            continue
        key, val = cells[0], cells[1]
        if "账本任务" in key:
            m_tid = re.search(r"`([A-Za-z0-9._-]+)`", val)
            if m_tid:
                task_id = m_tid.group(1)
        elif "执行波次" in key or "波次" in key:
            m_w = re.search(r"\b(W\d+[A-Za-z0-9_-]*)\b", val)
            if m_w:
                wave = m_w.group(1)
        elif "write_scope" in key:
            cleaned = val.replace("`", "")
            write_scope = [
                p.strip().lstrip("./")
                for p in cleaned.split(",")
                if p.strip() and p.strip() not in ("*", "**", "无", "-")
            ]
        elif "--frozen" in key or "冻结只读契约" in key:
            cleaned = val.replace("`", "")
            frozen = [
                p.strip().lstrip("./")
                for p in cleaned.split(",")
                if p.strip() and p.strip() not in ("无", "-")
            ]
    return {
        "task_id": task_id,
        "leaf_id": leaf_id,
        "wave": wave or "W1",
        "status": status,
        "write_scope": write_scope,
        "frozen": frozen,
        "leaf_card_rel": leaf_path.relative_to(primary_root).as_posix(),
    }


def resolve_task_dir_for_wave(primary_root: Path, task_dir_arg: str) -> Path:
    cand = Path(task_dir_arg)
    if not cand.is_absolute():
        cand = primary_root / cand
    if cand.is_dir():
        return cand.resolve()
    task_root = primary_root / "docs" / "03-执行任务"
    if task_root.is_dir():
        matches = sorted(
            d
            for d in task_root.iterdir()
            if d.is_dir()
            and not d.name.startswith(".")
            and d.name != "00-任务索引"
            and (d.name == task_dir_arg or d.name.startswith(f"{task_dir_arg}-"))
        )
        if len(matches) == 1:
            return matches[0].resolve()
        if len(matches) > 1:
            raise ValueError(
                f"ambiguous --from-task-dir '{task_dir_arg}': {[m.name for m in matches]}"
            )
    raise ValueError(f"task directory not found: '{task_dir_arg}'")


def load_wave_leaves_from_task_dir(
    primary_root: Path, task_dir_arg: str, wave_filter: str
) -> tuple[Path, list[dict[str, Any]]]:
    task_dir = resolve_task_dir_for_wave(primary_root, task_dir_arg)
    nn_m = WT_NUM_PREFIX_RE.match(task_dir.name)
    nn_prefix = nn_m.group(1) if nn_m else "01"
    tasks_root = task_dir / "tasks"
    if not tasks_root.is_dir():
        return task_dir, []
    leaves: list[dict[str, Any]] = []
    for leaf_path in sorted(tasks_root.rglob("*.md")):
        if not WT_LEAF_FILE_RE.match(leaf_path.name):
            continue
        if any(
            p == "evidence" or p.startswith(".")
            for p in leaf_path.relative_to(tasks_root).parts
        ):
            continue
        meta = parse_leaf_card_metadata(leaf_path, primary_root, nn_prefix)
        if meta["status"] not in ("[ ]", "[/]"):
            continue
        if wave_filter and meta["wave"] != wave_filter:
            continue
        leaves.append(meta)
    return task_dir, leaves


def gate_receipt_passed(wt_path: Path, task_id: str) -> tuple[bool, str]:
    rdir = wt_path / ".arc" / "artifacts" / task_id / "reports"
    if not rdir.is_dir():
        return False, "no gate.sh reports directory"
    reports = sorted(rdir.glob("gate-*.txt"), key=lambda p: p.stat().st_mtime)
    if not reports:
        return False, "no gate-*.txt receipt found"
    latest = reports[-1]
    text = latest.read_text(encoding="utf-8", errors="replace")
    if (
        "# summary: 0 FAIL," in text
        and "scope: PASS" in text
        and "deletions: PASS" in text
        and "required-checks: PASS" in text
    ):
        return True, str(latest.relative_to(wt_path))
    summary = next(
        (ln.strip() for ln in text.splitlines() if ln.startswith("# summary:")),
        "unknown summary",
    )
    return False, f"{latest.name}: {summary}"


def manifest_path_for(primary_root: Path, campaign: str) -> Path:
    return primary_root / ".arc" / "worktrees" / campaign / "manifest.json"


def load_campaign_manifest(primary_root: Path, campaign: str) -> dict[str, Any]:
    mp = manifest_path_for(primary_root, campaign)
    if not mp.is_file():
        return {}
    return json.loads(mp.read_text(encoding="utf-8"))


def save_campaign_manifest(
    primary_root: Path, campaign: str, manifest: dict[str, Any]
) -> Path:
    mp = manifest_path_for(primary_root, campaign)
    mp.parent.mkdir(parents=True, exist_ok=True)
    mp.write_text(
        json.dumps(manifest, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )
    return mp


def parse_git_worktree_list(primary_root: Path) -> list[dict[str, Any]]:
    rc, raw, _ = run_cmd_full(["git", "worktree", "list", "--porcelain"], primary_root)
    if rc != 0 or not raw:
        return []
    entries: list[dict[str, Any]] = []
    cur: dict[str, Any] | None = None
    for line in raw.splitlines():
        if line.startswith("worktree "):
            if cur is not None:
                entries.append(cur)
            cur = {
                "path": Path(line.split(" ", 1)[1].strip()),
                "head": "",
                "branch": "",
                "detached": False,
                "prunable": False,
            }
        elif cur is None:
            continue
        elif line.startswith("HEAD "):
            cur["head"] = line.split(" ", 1)[1].strip()
        elif line.startswith("branch "):
            ref = line.split(" ", 1)[1].strip()
            cur["branch"] = (
                ref[len("refs/heads/") :] if ref.startswith("refs/heads/") else ref
            )
        elif line == "detached":
            cur["detached"] = True
        elif line.startswith("prunable"):
            cur["prunable"] = True
    if cur is not None:
        entries.append(cur)
    return entries


def inspect_worktree_residue(
    primary_root: Path, target_ref: str = "HEAD"
) -> list[dict[str, str]]:
    issues: list[dict[str, str]] = []
    primary_resolved = primary_root.resolve()
    rc_t, target_sha, _ = run_cmd_full(
        ["git", "rev-parse", "--verify", f"{target_ref}^{{commit}}"], primary_root
    )
    if rc_t != 0:
        target_sha = ""
    if target_ref == "HEAD":
        _, target_sym = run_quiet(
            ["git", "rev-parse", "--abbrev-ref", "HEAD"], primary_root
        )
        target_label = target_sym or "HEAD"
    else:
        target_label = target_ref

    for wt in parse_git_worktree_list(primary_root):
        wt_p: Path = wt["path"]
        try:
            wt_resolved = wt_p.resolve()
        except OSError:
            wt_resolved = wt_p
        if wt_resolved == primary_resolved:
            continue
        wt_branch = str(wt.get("branch") or "DETACHED")
        wt_head = str(wt.get("head") or "")
        if wt.get("prunable") or not wt_p.is_dir():
            issues.append(
                {
                    "kind": "stale_worktree",
                    "target": str(wt_p),
                    "detail": f"stale unpruned worktree registration '{wt_p}' ({wt_branch}); run 'git worktree prune'",
                }
            )
            continue
        dirty = git_dirty_paths(wt_p)
        if dirty:
            issues.append(
                {
                    "kind": "dirty_worktree",
                    "target": str(wt_p),
                    "detail": f"linked worktree '{wt_p}' ({wt_branch}) has {len(dirty)} uncommitted file(s): {dirty[:5]}",
                }
            )
        if wt_head and target_sha:
            rc_anc, _, _ = run_cmd_full(
                ["git", "merge-base", "--is-ancestor", wt_head, target_sha],
                primary_root,
            )
            if rc_anc != 0:
                issues.append(
                    {
                        "kind": "unmerged_worktree",
                        "target": str(wt_p),
                        "detail": (
                            f"linked worktree '{wt_p}' ({wt_branch} @ {wt_head[:8]}) "
                            f"has unmerged commit(s) NOT in '{target_label}'"
                        ),
                    }
                )
        issues.append(
            {
                "kind": "lingering_worktree",
                "target": str(wt_p),
                "detail": (
                    f"linked worktree '{wt_p}' ({wt_branch}) still exists on disk; "
                    "merge into target branch and remove worktree before delivery"
                ),
            }
        )

    # Scan all temporary arc/* campaign branches plus branches tracked in .arc/worktrees/*/manifest.json.
    tracked_branches: dict[str, str] = {}
    rc_refs, refs_raw, _ = run_cmd_full(
        [
            "git",
            "for-each-ref",
            "--format=%(refname:short)\t%(objectname)",
            "refs/heads/arc/",
        ],
        primary_root,
    )
    if rc_refs == 0 and refs_raw:
        for ln in refs_raw.splitlines():
            parts = ln.split("\t", 1)
            if len(parts) == 2 and parts[0].strip():
                tracked_branches[parts[0].strip()] = parts[1].strip()

    wt_root = primary_root / ".arc" / "worktrees"
    if wt_root.is_dir():
        for mp in sorted(wt_root.glob("*/manifest.json")):
            try:
                mdata = json.loads(mp.read_text(encoding="utf-8"))
            except Exception:
                continue
            cand_branches = [str(mdata.get("integration_branch") or "")]
            cand_branches.extend(
                str(e.get("branch") or "") for e in (mdata.get("worktrees") or [])
            )
            for br in cand_branches:
                if not br or br == target_label or br in tracked_branches:
                    continue
                rc_br, br_sha, _ = run_cmd_full(
                    ["git", "rev-parse", "--verify", f"refs/heads/{br}"], primary_root
                )
                if rc_br == 0 and br_sha:
                    tracked_branches[br] = br_sha

    for br, br_sha in sorted(tracked_branches.items()):
        if br == target_label:
            continue
        if target_sha:
            rc_anc, _, _ = run_cmd_full(
                ["git", "merge-base", "--is-ancestor", br, target_sha], primary_root
            )
            if rc_anc != 0:
                issues.append(
                    {
                        "kind": "unmerged_branch",
                        "target": br,
                        "detail": (
                            f"temporary branch '{br}' (@ {br_sha[:8]}) has unmerged commit(s) "
                            f"NOT in '{target_label}'; run 'arc-wave worktree land' to merge and delete it"
                        ),
                    }
                )
                continue
        issues.append(
            {
                "kind": "lingering_branch",
                "target": br,
                "detail": (
                    f"merged temporary branch '{br}' still exists; "
                    f"run 'arc-wave worktree land' or 'git branch -d {br}'"
                ),
            }
        )
    return issues


def resolve_spawn_base_branch(
    primary_root: Path, args: argparse.Namespace, existing: dict[str, Any]
) -> str:
    if getattr(args, "target_branch", ""):
        return str(args.target_branch).strip()
    if existing.get("base_branch"):
        return str(existing["base_branch"])
    if args.base == "HEAD":
        rc, sym, _ = run_cmd_full(
            ["git", "symbolic-ref", "--quiet", "--short", "HEAD"], primary_root
        )
        return sym if rc == 0 and sym else ""
    rc_br, _, _ = run_cmd_full(
        ["git", "show-ref", "--verify", "--quiet", f"refs/heads/{args.base}"],
        primary_root,
    )
    return args.base if rc_br == 0 else ""


def _copy_secret_file_0600(src: Path, dst: Path) -> bool:
    if not src.is_file():
        return False
    raw = src.read_bytes()
    dst.parent.mkdir(parents=True, exist_ok=True)
    tmp = dst.with_name(f"{dst.name}.tmp.{os.getpid()}")
    with contextlib.suppress(FileNotFoundError):
        tmp.unlink()
    fd = os.open(str(tmp), os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    try:
        os.write(fd, raw)
        os.fsync(fd)
    except Exception:
        os.close(fd)
        with contextlib.suppress(FileNotFoundError):
            tmp.unlink()
        raise
    os.close(fd)
    os.replace(tmp, dst)
    os.chmod(dst, 0o600)
    return True


def _snapshot_sqlite_or_copy(src: Path, dst: Path) -> bool:
    if not src.is_file():
        return False
    dst.parent.mkdir(parents=True, exist_ok=True)
    for cand in (dst, Path(f"{dst}-wal"), Path(f"{dst}-shm")):
        with contextlib.suppress(FileNotFoundError):
            cand.unlink()
    try:
        src_uri = f"{src.resolve().as_uri()}?mode=ro"
        with (
            contextlib.closing(
                sqlite3.connect(src_uri, uri=True, timeout=5.0)
            ) as src_conn,
            contextlib.closing(sqlite3.connect(str(dst), timeout=5.0)) as dst_conn,
        ):
            src_conn.backup(dst_conn)
        return True
    except sqlite3.Error:
        shutil.copy2(src, dst)
        return True


def _safe_rel_inside_root(root: Path, raw_rel: str) -> Path | None:
    cleaned = (raw_rel or "").strip()
    if not cleaned or cleaned == ".":
        return None
    rel_p = Path(cleaned)
    if rel_p.is_absolute():
        return None
    try:
        resolved = (root / rel_p).resolve()
        norm_rel = resolved.relative_to(root.resolve())
    except (OSError, ValueError):
        return None
    return norm_rel if str(norm_rel) not in ("", ".") else None


def sync_worktree_testenv(primary_root: Path, wt_path: Path) -> dict[str, Any]:
    primary_arc = primary_root / ".arc"
    wt_arc = wt_path / ".arc"
    wt_arc.mkdir(parents=True, exist_ok=True)

    manifest_src = primary_arc / "arc.json"
    if manifest_src.is_file():
        shutil.copy2(manifest_src, wt_arc / "arc.json")

    arc_db_synced = _snapshot_sqlite_or_copy(primary_arc / "arc.db", wt_arc / "arc.db")
    creds_synced = _copy_secret_file_0600(
        primary_arc / "test-credentials.local.json",
        wt_arc / "test-credentials.local.json",
    )
    sessions_synced = _copy_secret_file_0600(
        primary_arc / "sessions.local.json",
        wt_arc / "sessions.local.json",
    )

    baseline_dbs: list[str] = []
    primary_tenv = (read_arc_db(primary_root).get("test_env") or {}).get("envs") or []
    for env_row in primary_tenv:
        rel_db = _safe_rel_inside_root(primary_root, str(env_row.get("db_path") or ""))
        if rel_db is None:
            continue
        src_db = primary_root / rel_db
        dst_db = wt_path / rel_db
        if not src_db.is_file() or dst_db.exists():
            continue
        rel_posix = rel_db.as_posix()
        is_ignored = rel_posix.startswith(".arc/") or (
            run_quiet(["git", "check-ignore", "-q", rel_posix], wt_path)[0] == 0
        )
        if is_ignored and _snapshot_sqlite_or_copy(src_db, dst_db):
            baseline_dbs.append(rel_posix)

    wt_tenv = read_arc_db(wt_path).get("test_env") or {}
    wt_actors = wt_tenv.get("actors") or []
    wt_seeds = wt_tenv.get("seeds") or []
    return {
        "arc_db_synced": arc_db_synced,
        "credentials_synced": creds_synced,
        "sessions_synced": sessions_synced,
        "baseline_dbs": baseline_dbs,
        "actors_total": len(wt_actors),
        "actors_ready": sum(1 for a in wt_actors if a.get("credential_ready")),
        "seeds_total": len(wt_seeds),
    }


def cmd_worktree_spawn(args: argparse.Namespace) -> int:
    primary_root = find_primary_repo_root(Path(args.repo))
    campaign = args.campaign.strip()
    if not CAMPAIGN_RE.match(campaign):
        print(f"arc-wave: invalid --campaign '{campaign}'", file=sys.stderr)
        return 2

    leaves: list[dict[str, Any]] = []
    task_dir_rel = ""
    if args.from_task_dir:
        try:
            task_dir, loaded = load_wave_leaves_from_task_dir(
                primary_root, args.from_task_dir, args.wave or ""
            )
            task_dir_rel = task_dir.relative_to(primary_root).as_posix()
            leaves.extend(loaded)
        except ValueError as exc:
            print(f"arc-wave: {exc}", file=sys.stderr)
            return 2

    for spec in args.leaf or []:
        if ":" not in spec:
            print(
                f"arc-wave: --leaf '{spec}' must use format TASK_ID:path1,path2",
                file=sys.stderr,
            )
            return 2
        tid, raw_scope = spec.split(":", 1)
        tid = tid.strip()
        scope = [
            p.strip().lstrip("./")
            for p in raw_scope.split(",")
            if p.strip() and p.strip() not in ("*", "**")
        ]
        leaves.append(
            {
                "task_id": tid,
                "leaf_id": tid,
                "wave": args.wave or "W1",
                "status": "[ ]",
                "write_scope": scope,
                "frozen": [],
                "leaf_card_rel": "",
            }
        )

    if not leaves:
        print(
            "arc-wave: no eligible parallel leaves found to spawn",
            file=sys.stderr,
        )
        return 2

    existing = load_campaign_manifest(primary_root, campaign)
    base_branch = resolve_spawn_base_branch(primary_root, args, existing)
    integration_branch = (
        args.integration_branch
        or existing.get("integration_branch")
        or f"arc/{campaign}/integrate"
    )
    active_entries: list[dict[str, Any]] = list(existing.get("worktrees") or [])

    # Validate concrete non-empty scopes and pairwise-disjointness across active + incoming leaves.
    scope_owners: dict[str, str] = {}
    for entry in active_entries:
        if entry.get("status") == "spawned":
            for p in entry.get("write_scope") or []:
                scope_owners[p] = str(entry.get("task_id"))

    seen_ids = {
        str(e.get("task_id")) for e in active_entries if e.get("status") == "spawned"
    }
    for leaf in leaves:
        tid = str(leaf["task_id"])
        if not TASK_ID_SAFE_RE.match(tid):
            print(f"arc-wave: invalid task id '{tid}'", file=sys.stderr)
            return 2
        if tid in seen_ids:
            print(
                f"arc-wave: duplicate active task id '{tid}' in campaign '{campaign}'",
                file=sys.stderr,
            )
            return 1
        seen_ids.add(tid)
        if not leaf["write_scope"]:
            print(
                f"arc-wave: leaf '{tid}' has empty or wildcard write_scope",
                file=sys.stderr,
            )
            return 1
        for p in leaf["write_scope"]:
            if p in ("*", "**") or not p:
                print(
                    f"arc-wave: leaf '{tid}' write_scope cannot contain wildcard '{p}'",
                    file=sys.stderr,
                )
                return 1
            if p in scope_owners:
                print(
                    f"arc-wave: overlapping write_scope '{p}' between {scope_owners[p]} and {tid}; "
                    "serialize into separate waves before spawning parallel worktrees",
                    file=sys.stderr,
                )
                return 1
            scope_owners[p] = tid

    ensure_arc_ignored(primary_root)

    # Create campaign integration branch at --base without switching the primary worktree checkout.
    rc_ref, _, _ = run_cmd_full(
        ["git", "show-ref", "--verify", "--quiet", f"refs/heads/{integration_branch}"],
        primary_root,
    )
    if rc_ref != 0:
        rc_br, _, err_br = run_cmd_full(
            ["git", "branch", integration_branch, args.base], primary_root
        )
        if rc_br != 0:
            print(
                f"arc-wave: failed to create integration branch '{integration_branch}': {err_br}",
                file=sys.stderr,
            )
            return 1

    gate_sh = locate_gate_script(primary_root)
    spawned_now: list[dict[str, Any]] = []
    wt_campaign_dir = primary_root / ".arc" / "worktrees" / campaign
    wt_campaign_dir.mkdir(parents=True, exist_ok=True)

    for leaf in leaves:
        tid = str(leaf["task_id"])
        leaf_branch = f"arc/{campaign}/{tid}"
        wt_path = wt_campaign_dir / tid
        rc_wt, _, err_wt = run_cmd_full(
            [
                "git",
                "worktree",
                "add",
                "-b",
                leaf_branch,
                str(wt_path),
                integration_branch,
            ],
            primary_root,
        )
        if rc_wt != 0:
            print(
                f"arc-wave: git worktree add failed for '{tid}': {err_wt}",
                file=sys.stderr,
            )
            return 1
        ensure_arc_ignored(wt_path)
        testenv_sync = sync_worktree_testenv(primary_root, wt_path)

        scope_entries = list(leaf["write_scope"])
        leaf_card_rel = str(leaf.get("leaf_card_rel") or "")
        if (
            leaf_card_rel
            and (wt_path / leaf_card_rel).is_file()
            and leaf_card_rel not in scope_entries
        ):
            scope_entries.append(leaf_card_rel)
        scope_file = wt_path / ".arc" / f"scope-{tid}.txt"
        scope_file.write_text("\n".join(scope_entries) + "\n", encoding="utf-8")

        gate_started = False
        if gate_sh is not None:
            rc_gs, _, err_gs = run_cmd_full(
                [
                    "bash",
                    str(gate_sh),
                    "start",
                    "--task",
                    tid,
                    "--scope",
                    f".arc/scope-{tid}.txt",
                    "--require-check",
                    "tests",
                    "--delivery-ceiling",
                    "edit_only",
                ],
                wt_path,
            )
            if rc_gs != 0:
                print(
                    f"arc-wave: gate.sh start failed in worktree '{tid}': {err_gs}",
                    file=sys.stderr,
                )
                return 1
            gate_started = True

        record = {
            "task_id": tid,
            "leaf_id": leaf["leaf_id"],
            "wave": leaf["wave"],
            "branch": leaf_branch,
            "worktree_path": str(wt_path),
            "write_scope": list(leaf["write_scope"]),
            "frozen": list(leaf.get("frozen") or []),
            "leaf_card_rel": leaf_card_rel,
            "gate_started": gate_started,
            "testenv": testenv_sync,
            "status": "spawned",
            "spawned_at": utc_now(),
        }
        active_entries.append(record)
        spawned_now.append(record)

    manifest = {
        "campaign": campaign,
        "status": "active",
        "base_branch": base_branch,
        "integration_branch": integration_branch,
        "task_dir_rel": task_dir_rel or existing.get("task_dir_rel", ""),
        "updated_at": utc_now(),
        "worktrees": active_entries,
    }
    save_campaign_manifest(primary_root, campaign, manifest)

    payload = {
        "ok": True,
        "campaign": campaign,
        "integration_branch": integration_branch,
        "spawned": spawned_now,
    }
    if args.json:
        print(json.dumps(payload, ensure_ascii=False, indent=2))
    else:
        print(
            f"Spawned {len(spawned_now)} parallel worktree(s) for campaign '{campaign}' "
            f"(integration branch: {integration_branch}):"
        )
        for item in spawned_now:
            print(
                f"  - [{item['wave']}] {item['task_id']} -> {item['worktree_path']} "
                f"(branch={item['branch']}, scope={item['write_scope']})"
            )
    return 0


def cmd_worktree_list(args: argparse.Namespace) -> int:
    primary_root = find_primary_repo_root(Path(args.repo))
    wt_root = primary_root / ".arc" / "worktrees"
    campaigns: list[dict[str, Any]] = []
    if wt_root.is_dir():
        for mp in sorted(wt_root.glob("*/manifest.json")):
            data = json.loads(mp.read_text(encoding="utf-8"))
            if args.campaign and data.get("campaign") != args.campaign:
                continue
            enriched: list[dict[str, Any]] = []
            for item in data.get("worktrees") or []:
                wt_p = Path(item["worktree_path"])
                exists = wt_p.is_dir()
                dirty = git_dirty_paths(wt_p) if exists else []
                gate_ok, gate_detail = (
                    gate_receipt_passed(wt_p, item["task_id"])
                    if exists
                    else (False, "worktree absent")
                )
                enriched.append(
                    {
                        **item,
                        "exists": exists,
                        "dirty_count": len(dirty),
                        "gate_pass": gate_ok,
                        "gate_detail": gate_detail,
                    }
                )
            campaigns.append({**data, "worktrees": enriched})

    if args.json:
        print(json.dumps({"campaigns": campaigns}, ensure_ascii=False, indent=2))
    elif not campaigns:
        print("No arc-wave worktree campaigns found.")
    else:
        for camp in campaigns:
            print(
                f"Campaign: {camp['campaign']} (integration={camp['integration_branch']})"
            )
            for wt in camp["worktrees"]:
                print(
                    f"  - [{wt['wave']}] {wt['task_id']} status={wt['status']} "
                    f"exists={wt['exists']} dirty={wt['dirty_count']} gate_pass={wt['gate_pass']}"
                )
    return 0


def _cleanup_merged_entries(
    primary_root: Path,
    manifest: dict[str, Any],
    target_ids: set[str] | None = None,
) -> tuple[list[str], list[dict[str, str]]]:
    integration_branch = str(manifest["integration_branch"])
    cleaned: list[str] = []
    skipped: list[dict[str, str]] = []

    for item in manifest.get("worktrees") or []:
        tid = str(item["task_id"])
        if target_ids is not None and tid not in target_ids:
            continue
        if item.get("status") == "merged_and_cleaned":
            continue
        wt_p = Path(item["worktree_path"])
        leaf_branch = str(item["branch"])
        rc_ref, _, _ = run_cmd_full(
            ["git", "show-ref", "--verify", "--quiet", f"refs/heads/{leaf_branch}"],
            primary_root,
        )
        branch_exists = rc_ref == 0
        if not wt_p.exists() and not branch_exists:
            item["status"] = "merged_and_cleaned"
            cleaned.append(tid)
            continue

        if wt_p.exists():
            dirty = git_dirty_paths(wt_p)
            if dirty:
                skipped.append(
                    {
                        "task_id": tid,
                        "reason": f"worktree still has {len(dirty)} uncommitted path(s): {dirty[:5]}",
                    }
                )
                continue

        if branch_exists:
            rc_anc, _, _ = run_cmd_full(
                [
                    "git",
                    "merge-base",
                    "--is-ancestor",
                    leaf_branch,
                    integration_branch,
                ],
                primary_root,
            )
            if rc_anc != 0:
                skipped.append(
                    {
                        "task_id": tid,
                        "reason": f"branch '{leaf_branch}' is not merged into '{integration_branch}'",
                    }
                )
                continue

        if wt_p.exists():
            # Archive gate receipts from child worktree into primary .arc/artifacts before deleting .arc/.
            src_art = wt_p / ".arc" / "artifacts" / tid
            if src_art.is_dir():
                dst_art = primary_root / ".arc" / "artifacts" / tid
                shutil.copytree(src_art, dst_art, dirs_exist_ok=True)
            wt_arc = wt_p / ".arc"
            if wt_arc.exists():
                shutil.rmtree(wt_arc)

            rc_rm, _, err_rm = run_cmd_full(
                ["git", "worktree", "remove", str(wt_p)], primary_root
            )
            if rc_rm != 0:
                skipped.append(
                    {
                        "task_id": tid,
                        "reason": f"git worktree remove refused: {err_rm}",
                    }
                )
                continue

        if branch_exists:
            # merge-base --is-ancestor against integration_branch already passed above;
            # git branch -D is required when primary HEAD is still on main (not integration_branch).
            rc_bd, _, err_bd = run_cmd_full(
                ["git", "branch", "-D", leaf_branch], primary_root
            )
            if rc_bd != 0:
                skipped.append(
                    {
                        "task_id": tid,
                        "reason": f"failed to delete merged branch '{leaf_branch}': {err_bd}",
                    }
                )
                continue

        item["status"] = "merged_and_cleaned"
        item["cleaned_at"] = utc_now()
        cleaned.append(tid)

    run_cmd_full(["git", "worktree", "prune"], primary_root)
    return cleaned, skipped


def _sync_tracker_and_cards_to_review(
    integ_wt: Path, task_dir_rel: str, merged_items: list[dict[str, Any]]
) -> list[str]:
    if not task_dir_rel:
        return []
    task_dir = integ_wt / task_dir_rel
    tracker_path = task_dir / "进度跟踪表.md"
    if not tracker_path.is_file():
        return []

    updated_paths: list[str] = []
    tracker_text = tracker_path.read_text(encoding="utf-8", errors="replace")
    tracker_lines = tracker_text.splitlines()
    tracker_changed = False

    for item in merged_items:
        card_rel = str(item.get("leaf_card_rel") or "")
        if not card_rel:
            continue
        card_path = integ_wt / card_rel
        if not card_path.is_file():
            continue
        card_text = card_path.read_text(encoding="utf-8", errors="replace")
        sm = WT_CARD_STATUS_RE.search(card_text)
        target_status = sm.group(1) if sm else "[?]"
        if target_status in ("[ ]", "[/]"):
            target_status = "[?]"
            card_text = WT_CARD_STATUS_RE.sub("状态：`[?]`", card_text, count=1)
            card_path.write_text(card_text, encoding="utf-8")
            updated_paths.append(card_rel)

        rel_from_task = card_path.relative_to(task_dir).as_posix()
        for idx, ln in enumerate(tracker_lines):
            if f"({rel_from_task})" in ln:
                new_ln = re.sub(
                    r"^(\|\s*)`?\[[ x/?!-]\]`?(\s*\|)",
                    rf"\1`{target_status}`\2",
                    ln,
                    count=1,
                )
                if new_ln != ln:
                    tracker_lines[idx] = new_ln
                    tracker_changed = True
                break

    if tracker_changed:
        tracker_path.write_text("\n".join(tracker_lines) + "\n", encoding="utf-8")
        updated_paths.append(tracker_path.relative_to(integ_wt).as_posix())
    return updated_paths


def cmd_worktree_merge(args: argparse.Namespace) -> int:
    primary_root = find_primary_repo_root(Path(args.repo))
    campaign = args.campaign.strip()
    manifest = load_campaign_manifest(primary_root, campaign)
    if not manifest:
        print(f"arc-wave: campaign '{campaign}' not found", file=sys.stderr)
        return 1

    integration_branch = str(manifest["integration_branch"])
    targets = [
        item
        for item in manifest.get("worktrees") or []
        if item.get("status") == "spawned"
        and (not args.wave or item.get("wave") == args.wave)
    ]
    if not targets:
        print(
            f"arc-wave: no spawned worktrees to merge for campaign '{campaign}'",
            file=sys.stderr,
        )
        return 1

    allowed_deletes = {p.strip().lstrip("./") for p in (args.allow_delete or [])}
    preflight_errors: list[str] = []
    worktree_dirty_map: dict[str, list[str]] = {}

    # 1. Fail-closed preflight across ALL target worktrees before mutating any branch.
    for item in targets:
        tid = str(item["task_id"])
        wt_p = Path(item["worktree_path"])
        if not wt_p.is_dir():
            preflight_errors.append(f"{tid}: worktree directory missing ({wt_p})")
            continue
        leaf_card_rel = str(item.get("leaf_card_rel") or "")
        if leaf_card_rel and (wt_p / leaf_card_rel).is_file():
            sm = WT_CARD_STATUS_RE.search(
                (wt_p / leaf_card_rel).read_text(encoding="utf-8", errors="replace")
            )
            if sm and sm.group(1) == "[!]":
                preflight_errors.append(
                    f"{tid}: leaf card is circuit-broken [!] — resolve blocker before merge"
                )

        dirty = git_dirty_paths(wt_p)
        worktree_dirty_map[tid] = dirty
        rc_diff, committed_out, _ = run_cmd_full(
            ["git", "diff", "--name-only", f"{integration_branch}..HEAD"], wt_p
        )
        committed_paths = (
            [ln.strip() for ln in committed_out.splitlines() if ln.strip()]
            if rc_diff == 0
            else []
        )
        all_changed = sorted(set(dirty) | set(committed_paths))
        if not all_changed:
            preflight_errors.append(f"{tid}: no changes recorded in worktree")
            continue

        allowed_scope = list(item.get("write_scope") or [])
        if leaf_card_rel:
            allowed_scope.append(leaf_card_rel)
        frozen_scope = list(item.get("frozen") or [])

        for p in all_changed:
            if frozen_scope and scope_matches_path(p, frozen_scope):
                preflight_errors.append(f"{tid}: modified frozen contract '{p}'")
            elif not scope_matches_path(p, allowed_scope):
                preflight_errors.append(
                    f"{tid}: out-of-scope file '{p}' (allowed={allowed_scope})"
                )

        _, del_out, _ = run_cmd_full(
            ["git", "diff", "--name-only", "--diff-filter=D", integration_branch], wt_p
        )
        for dp in [ln.strip() for ln in del_out.splitlines() if ln.strip()]:
            if dp not in allowed_deletes:
                preflight_errors.append(
                    f"{tid}: unauthorized file deletion '{dp}' (pass --allow-delete {dp} if authorized)"
                )

        gate_ok, gate_detail = gate_receipt_passed(wt_p, tid)
        if not gate_ok:
            preflight_errors.append(
                f"{tid}: missing passing gate.sh check receipt ({gate_detail})"
            )

    if preflight_errors:
        for err in preflight_errors:
            print(f"FAIL: {err}", file=sys.stderr)
        return 1

    # 2. Commit each verified leaf branch cleanly.
    for item in targets:
        tid = str(item["task_id"])
        wt_p = Path(item["worktree_path"])
        leaf_card_rel = str(item.get("leaf_card_rel") or "")
        dirty = list(worktree_dirty_map[tid])
        if leaf_card_rel and (wt_p / leaf_card_rel).is_file():
            cpath = wt_p / leaf_card_rel
            ctext = cpath.read_text(encoding="utf-8", errors="replace")
            sm = WT_CARD_STATUS_RE.search(ctext)
            if sm and sm.group(1) in ("[ ]", "[/]"):
                cpath.write_text(
                    WT_CARD_STATUS_RE.sub("状态：`[?]`", ctext, count=1),
                    encoding="utf-8",
                )
                if leaf_card_rel not in dirty:
                    dirty.append(leaf_card_rel)
        if dirty:
            rc_add, _, err_add = run_cmd_full(["git", "add", "-A", "--", *dirty], wt_p)
            if rc_add != 0:
                print(f"arc-wave: git add failed in {tid}: {err_add}", file=sys.stderr)
                return 1
            rc_cm, _, err_cm = run_cmd_full(
                ["git", "commit", "-m", f"arc({campaign}): {tid} verified leaf [?]"],
                wt_p,
            )
            if rc_cm != 0:
                print(
                    f"arc-wave: git commit failed in {tid}: {err_cm}", file=sys.stderr
                )
                return 1

    # 3. Merge all verified leaf branches into integration_branch without disturbing primary checkout.
    _, primary_branch = run_quiet(
        ["git", "rev-parse", "--abbrev-ref", "HEAD"], primary_root
    )
    use_primary = primary_branch == integration_branch and not git_dirty_paths(
        primary_root
    )
    temp_integ_wt = primary_root / ".arc" / "worktrees" / campaign / "_integrate"
    integ_wt = primary_root if use_primary else temp_integ_wt
    merged_ids: list[str] = []

    try:
        if not use_primary:
            if temp_integ_wt.exists():
                run_cmd_full(
                    ["git", "worktree", "remove", str(temp_integ_wt)], primary_root
                )
            rc_iw, _, err_iw = run_cmd_full(
                ["git", "worktree", "add", str(temp_integ_wt), integration_branch],
                primary_root,
            )
            if rc_iw != 0:
                print(
                    f"arc-wave: failed to open integration worktree: {err_iw}",
                    file=sys.stderr,
                )
                return 1

        for item in targets:
            tid = str(item["task_id"])
            leaf_branch = str(item["branch"])
            rc_mg, out_mg, err_mg = run_cmd_full(
                [
                    "git",
                    "merge",
                    "--no-ff",
                    "-m",
                    f"arc({campaign}): merge {tid} ({item['wave']})",
                    leaf_branch,
                ],
                integ_wt,
            )
            if rc_mg != 0:
                run_cmd_full(["git", "merge", "--abort"], integ_wt)
                print(
                    f"arc-wave: merge conflict merging '{leaf_branch}' into '{integration_branch}': "
                    f"{err_mg or out_mg}",
                    file=sys.stderr,
                )
                return 1
            item["status"] = "merged"
            item["merged_at"] = utc_now()
            merged_ids.append(tid)

        # 4. Aggregate leaf statuses into central 进度跟踪表.md conflict-free on integration branch.
        synced_docs = _sync_tracker_and_cards_to_review(
            integ_wt, str(manifest.get("task_dir_rel") or ""), targets
        )
        if synced_docs:
            run_cmd_full(["git", "add", "--", *synced_docs], integ_wt)
            run_cmd_full(
                [
                    "git",
                    "commit",
                    "-m",
                    f"arc({campaign}): sync 进度跟踪表 [?] ({args.wave or 'all'})",
                ],
                integ_wt,
            )

        _, integ_head = run_quiet(["git", "rev-parse", "--short", "HEAD"], integ_wt)
    finally:
        if not use_primary and temp_integ_wt.exists():
            run_cmd_full(
                ["git", "worktree", "remove", str(temp_integ_wt)], primary_root
            )
            run_cmd_full(["git", "worktree", "prune"], primary_root)

    cleaned: list[str] = []
    skipped: list[dict[str, str]] = []
    should_clean = not getattr(args, "keep_worktrees", False)
    if should_clean:
        cleaned, skipped = _cleanup_merged_entries(
            primary_root, manifest, target_ids=set(merged_ids)
        )

    manifest["updated_at"] = utc_now()
    manifest["integration_head"] = integ_head
    save_campaign_manifest(primary_root, campaign, manifest)

    if should_clean and skipped:
        for sk in skipped:
            print(
                f"FAIL: could not clean merged worktree {sk['task_id']}: {sk['reason']}",
                file=sys.stderr,
            )
        return 1

    landed_payload: dict[str, Any] | None = None
    if getattr(args, "land", False):
        rc_land, landed_payload = _land_campaign_into_target(
            primary_root, campaign, getattr(args, "into", "") or ""
        )
        if rc_land != 0:
            return rc_land

    payload: dict[str, Any] = {
        "ok": True,
        "campaign": campaign,
        "integration_branch": integration_branch,
        "integration_head": integ_head,
        "merged": merged_ids,
        "cleaned_worktrees": cleaned,
        "skipped_cleanup": skipped,
    }
    if landed_payload is not None:
        payload["landed"] = landed_payload
    if args.json:
        print(json.dumps(payload, ensure_ascii=False, indent=2))
    else:
        print(
            f"Merged {len(merged_ids)} leaf worktree(s) into {integration_branch} @ {integ_head}; "
            f"cleaned={len(cleaned)}, skipped={len(skipped)}."
        )
        if landed_payload is not None:
            print(
                f"Landed {integration_branch} into {landed_payload['target_branch']} "
                f"@ {landed_payload['target_head']} and deleted integration branch."
            )
    return 0


def _land_campaign_into_target(
    primary_root: Path, campaign: str, into_branch: str = ""
) -> tuple[int, dict[str, Any]]:
    manifest = load_campaign_manifest(primary_root, campaign)
    if not manifest:
        print(f"arc-wave: campaign '{campaign}' not found", file=sys.stderr)
        return 1, {}

    integration_branch = str(manifest["integration_branch"])
    _, primary_branch = run_quiet(
        ["git", "rev-parse", "--abbrev-ref", "HEAD"], primary_root
    )
    target_branch = (
        into_branch.strip()
        or str(manifest.get("base_branch") or "").strip()
        or (
            primary_branch
            if primary_branch not in ("", "HEAD", integration_branch)
            else ""
        )
    )
    if not target_branch or target_branch == integration_branch:
        print(
            f"arc-wave: cannot determine target branch for landing '{integration_branch}'; pass --into <branch>",
            file=sys.stderr,
        )
        return 1, {}

    rc_tb, _, _ = run_cmd_full(
        ["git", "show-ref", "--verify", "--quiet", f"refs/heads/{target_branch}"],
        primary_root,
    )
    if rc_tb != 0:
        print(
            f"arc-wave: target branch '{target_branch}' does not exist locally",
            file=sys.stderr,
        )
        return 1, {}

    # 1. Fail-closed: refuse to land while any leaf worktree is unmerged, dirty, or circuit-broken.
    blockers: list[str] = []
    for item in manifest.get("worktrees") or []:
        tid = str(item["task_id"])
        wt_p = Path(item["worktree_path"])
        leaf_branch = str(item["branch"])
        if wt_p.is_dir():
            dirty = git_dirty_paths(wt_p)
            if dirty:
                blockers.append(
                    f"{tid}: worktree still has {len(dirty)} uncommitted file(s): {dirty[:5]}"
                )
        rc_lr, _, _ = run_cmd_full(
            ["git", "show-ref", "--verify", "--quiet", f"refs/heads/{leaf_branch}"],
            primary_root,
        )
        if rc_lr == 0:
            rc_anc, _, _ = run_cmd_full(
                [
                    "git",
                    "merge-base",
                    "--is-ancestor",
                    leaf_branch,
                    integration_branch,
                ],
                primary_root,
            )
            if rc_anc != 0:
                blockers.append(
                    f"{tid}: branch '{leaf_branch}' is NOT merged into '{integration_branch}'; run 'arc-wave worktree merge' first"
                )
        elif item.get("status") == "spawned":
            blockers.append(
                f"{tid}: status is still 'spawned' (unmerged); run 'arc-wave worktree merge' first"
            )
    if blockers:
        for b in blockers:
            print(f"FAIL: refusing to land '{campaign}': {b}", file=sys.stderr)
        return 1, {}

    cleaned_leaves, skipped_leaves = _cleanup_merged_entries(primary_root, manifest)
    if skipped_leaves:
        for sk in skipped_leaves:
            print(
                f"FAIL: refusing to land '{campaign}': could not clean {sk['task_id']}: {sk['reason']}",
                file=sys.stderr,
            )
        return 1, {}

    # 2. Ensure integration_branch is not dirty or checked out in any linked worktree.
    primary_resolved = primary_root.resolve()
    for wt in parse_git_worktree_list(primary_root):
        if str(wt.get("branch") or "") != integration_branch:
            continue
        integ_wt_p: Path = wt["path"]
        try:
            wt_resolved = integ_wt_p.resolve()
        except OSError:
            wt_resolved = integ_wt_p
        dirty_int = git_dirty_paths(integ_wt_p) if integ_wt_p.is_dir() else []
        if dirty_int:
            print(
                f"FAIL: integration worktree '{integ_wt_p}' ({integration_branch}) has {len(dirty_int)} uncommitted file(s): {dirty_int[:5]}",
                file=sys.stderr,
            )
            return 1, {}
        if wt_resolved == primary_resolved:
            rc_co, _, err_co = run_cmd_full(
                ["git", "checkout", target_branch], primary_root
            )
            if rc_co != 0:
                print(
                    f"arc-wave: failed to switch primary worktree from '{integration_branch}' to '{target_branch}': {err_co}",
                    file=sys.stderr,
                )
                return 1, {}
            primary_branch = target_branch
        else:
            src_art = integ_wt_p / ".arc" / "artifacts"
            if src_art.is_dir():
                shutil.copytree(
                    src_art, primary_root / ".arc" / "artifacts", dirs_exist_ok=True
                )
            wt_arc = integ_wt_p / ".arc"
            if wt_arc.exists():
                shutil.rmtree(wt_arc)
            rc_rm, _, err_rm = run_cmd_full(
                ["git", "worktree", "remove", str(integ_wt_p)], primary_root
            )
            if rc_rm != 0:
                print(
                    f"arc-wave: failed to remove integration worktree '{integ_wt_p}': {err_rm}",
                    file=sys.stderr,
                )
                return 1, {}

    # 3. Merge integration_branch into target_branch and delete integration_branch.
    rc_ib, _, _ = run_cmd_full(
        ["git", "show-ref", "--verify", "--quiet", f"refs/heads/{integration_branch}"],
        primary_root,
    )
    if rc_ib == 0:
        rc_already, _, _ = run_cmd_full(
            [
                "git",
                "merge-base",
                "--is-ancestor",
                integration_branch,
                target_branch,
            ],
            primary_root,
        )
        if rc_already != 0:
            _, primary_branch = run_quiet(
                ["git", "rev-parse", "--abbrev-ref", "HEAD"], primary_root
            )
            use_primary = primary_branch == target_branch
            temp_land_wt = primary_root / ".arc" / "worktrees" / campaign / "_land"
            land_wt = primary_root if use_primary else temp_land_wt
            if use_primary:
                primary_dirty = git_dirty_paths(primary_root)
                if primary_dirty:
                    print(
                        f"FAIL: primary worktree on '{target_branch}' has {len(primary_dirty)} uncommitted file(s); "
                        "commit or clean before landing integration branch",
                        file=sys.stderr,
                    )
                    return 1, {}
            try:
                if not use_primary:
                    if temp_land_wt.exists():
                        run_cmd_full(
                            ["git", "worktree", "remove", str(temp_land_wt)],
                            primary_root,
                        )
                    rc_lw, _, err_lw = run_cmd_full(
                        ["git", "worktree", "add", str(temp_land_wt), target_branch],
                        primary_root,
                    )
                    if rc_lw != 0:
                        print(
                            f"arc-wave: failed to open landing worktree for '{target_branch}': {err_lw}",
                            file=sys.stderr,
                        )
                        return 1, {}
                rc_mg, out_mg, err_mg = run_cmd_full(
                    [
                        "git",
                        "merge",
                        "--no-ff",
                        "-m",
                        f"arc({campaign}): land {integration_branch} into {target_branch}",
                        integration_branch,
                    ],
                    land_wt,
                )
                if rc_mg != 0:
                    run_cmd_full(["git", "merge", "--abort"], land_wt)
                    print(
                        f"arc-wave: merge conflict landing '{integration_branch}' into '{target_branch}': "
                        f"{err_mg or out_mg}",
                        file=sys.stderr,
                    )
                    return 1, {}
            finally:
                if not use_primary and temp_land_wt.exists():
                    run_cmd_full(
                        ["git", "worktree", "remove", str(temp_land_wt)], primary_root
                    )
                    run_cmd_full(["git", "worktree", "prune"], primary_root)

        rc_ver, _, _ = run_cmd_full(
            [
                "git",
                "merge-base",
                "--is-ancestor",
                integration_branch,
                target_branch,
            ],
            primary_root,
        )
        if rc_ver != 0:
            print(
                f"FAIL: '{integration_branch}' is still not an ancestor of '{target_branch}' after merge",
                file=sys.stderr,
            )
            return 1, {}
        rc_del, _, err_del = run_cmd_full(
            ["git", "branch", "-D", integration_branch], primary_root
        )
        if rc_del != 0:
            print(
                f"arc-wave: failed to delete merged integration branch '{integration_branch}': {err_del}",
                file=sys.stderr,
            )
            return 1, {}

    run_cmd_full(["git", "worktree", "prune"], primary_root)
    _, target_head = run_quiet(
        ["git", "rev-parse", "--short", target_branch], primary_root
    )

    manifest["status"] = "landed_and_cleaned"
    manifest["landed_into"] = target_branch
    manifest["landed_head"] = target_head
    manifest["landed_at"] = utc_now()
    manifest["updated_at"] = utc_now()
    save_campaign_manifest(primary_root, campaign, manifest)

    return 0, {
        "ok": True,
        "campaign": campaign,
        "integration_branch": integration_branch,
        "target_branch": target_branch,
        "target_head": target_head,
        "cleaned_leaves": cleaned_leaves,
        "deleted_integration_branch": True,
    }


def cmd_worktree_land(args: argparse.Namespace) -> int:
    primary_root = find_primary_repo_root(Path(args.repo))
    campaign = args.campaign.strip()
    rc, payload = _land_campaign_into_target(primary_root, campaign, args.into or "")
    if rc != 0:
        return rc
    if args.json:
        print(json.dumps(payload, ensure_ascii=False, indent=2))
    else:
        print(
            f"Landed campaign '{campaign}' ({payload['integration_branch']}) into "
            f"{payload['target_branch']} @ {payload['target_head']} with zero remaining worktrees/branches."
        )
    return 0


def cmd_worktree_check(args: argparse.Namespace) -> int:
    primary_root = find_primary_repo_root(Path(args.repo))
    issues = inspect_worktree_residue(primary_root, args.target)
    payload = {
        "ok": len(issues) == 0,
        "repo_root": str(primary_root),
        "target": args.target,
        "issues": issues,
    }
    if args.json:
        print(json.dumps(payload, ensure_ascii=False, indent=2))
    elif not issues:
        print(f"OK: zero stray worktrees or unmerged branches against {args.target}.")
    else:
        for item in issues:
            print(f"FAIL [{item['kind']}]: {item['detail']}", file=sys.stderr)
    return 0 if not issues else 1


def cmd_worktree_cleanup(args: argparse.Namespace) -> int:
    primary_root = find_primary_repo_root(Path(args.repo))
    campaign = args.campaign.strip()
    manifest = load_campaign_manifest(primary_root, campaign)
    if not manifest:
        print(f"arc-wave: campaign '{campaign}' not found", file=sys.stderr)
        return 1
    cleaned, skipped = _cleanup_merged_entries(primary_root, manifest)
    manifest["updated_at"] = utc_now()
    save_campaign_manifest(primary_root, campaign, manifest)
    payload = {
        "ok": True,
        "campaign": campaign,
        "cleaned_worktrees": cleaned,
        "skipped_cleanup": skipped,
    }
    if args.json:
        print(json.dumps(payload, ensure_ascii=False, indent=2))
    else:
        print(
            f"Cleanup for '{campaign}': cleaned={len(cleaned)}, skipped={len(skipped)}."
        )
        for item in skipped:
            print(f"  SKIP {item['task_id']}: {item['reason']}")
    return 0


def main() -> int:
    ap = argparse.ArgumentParser(prog="arc-wave")
    sub = ap.add_subparsers(dest="sub", required=True)
    p_st = sub.add_parser("status")
    p_st.add_argument("--repo", default=".")
    p_st.add_argument("--json", action="store_true")
    p_pl = sub.add_parser("plan")
    p_pl.add_argument("--repo", default=".")
    p_pl.add_argument("--json", action="store_true")
    p_pl.add_argument("anchors", nargs="+")
    p_ho = sub.add_parser("handoff")
    p_ho.add_argument("--repo", default=".")
    p_ho.add_argument("--task", required=True)
    p_ho.add_argument("--agent", required=True)
    p_ho.add_argument("--note", default="")
    p_ho.add_argument(
        "--scope",
        default="",
        help="declared comma-separated paths/globs or @<scope-file>; omission grants no source writes",
    )

    p_wt = sub.add_parser(
        "worktree",
        help="Orchestrate parallel git worktrees for Grok/low-tier leaf execution, merge into one integration branch, and safely prune worktrees",
    )
    wt_sub = p_wt.add_subparsers(dest="wt_action", required=True)

    p_wt_sp = wt_sub.add_parser(
        "spawn",
        help="Spawn pairwise-disjoint isolated worktrees for a parallel wave on an integration branch",
    )
    p_wt_sp.add_argument("--repo", default=".")
    p_wt_sp.add_argument("--campaign", required=True)
    p_wt_sp.add_argument("--base", default="HEAD")
    p_wt_sp.add_argument("--target-branch", default="")
    p_wt_sp.add_argument("--integration-branch", default="")
    p_wt_sp.add_argument("--wave", default="")
    p_wt_sp.add_argument("--from-task-dir", default="")
    p_wt_sp.add_argument("--leaf", action="append", default=[])
    p_wt_sp.add_argument("--json", action="store_true")

    p_wt_ls = wt_sub.add_parser("list", help="Inspect active worktree campaigns")
    p_wt_ls.add_argument("--repo", default=".")
    p_wt_ls.add_argument("--campaign", default="")
    p_wt_ls.add_argument("--json", action="store_true")

    p_wt_mg = wt_sub.add_parser(
        "merge",
        help="Verify scope & gate receipts, merge parallel worktrees into one integration branch, sync 进度跟踪表.md, and delete merged worktrees/branches by default",
    )
    p_wt_mg.add_argument("--repo", default=".")
    p_wt_mg.add_argument("--campaign", required=True)
    p_wt_mg.add_argument("--wave", default="")
    p_wt_mg.add_argument("--allow-delete", action="append", default=[])
    p_wt_mg.add_argument(
        "--delete-worktrees",
        action="store_true",
        help="Delete merged worktrees & leaf branches (now default behavior)",
    )
    p_wt_mg.add_argument(
        "--keep-worktrees",
        action="store_true",
        help="Keep merged leaf worktrees on disk for debugging instead of auto-removing",
    )
    p_wt_mg.add_argument(
        "--land",
        action="store_true",
        help="Also land integration branch into base_branch and delete integration branch",
    )
    p_wt_mg.add_argument("--into", default="")
    p_wt_mg.add_argument("--json", action="store_true")

    for land_name in ("land", "finish"):
        p_wt_ld = wt_sub.add_parser(
            land_name,
            help="Land campaign integration branch into target branch and delete integration branch & all remaining temporary worktrees",
        )
        p_wt_ld.add_argument("--repo", default=".")
        p_wt_ld.add_argument("--campaign", required=True)
        p_wt_ld.add_argument("--into", default="")
        p_wt_ld.add_argument("--json", action="store_true")

    p_wt_cl = wt_sub.add_parser(
        "cleanup",
        help="Safely remove merged & clean temporary leaf worktrees and branches",
    )
    p_wt_cl.add_argument("--repo", default=".")
    p_wt_cl.add_argument("--campaign", required=True)
    p_wt_cl.add_argument("--json", action="store_true")

    p_wt_ck = wt_sub.add_parser(
        "check",
        help="Fail-closed audit verifying zero stray worktrees and zero unmerged/lingering arc/* branches",
    )
    p_wt_ck.add_argument("--repo", default=".")
    p_wt_ck.add_argument("--target", default="HEAD")
    p_wt_ck.add_argument("--json", action="store_true")

    ns = ap.parse_args()
    if ns.sub == "worktree":
        return {
            "spawn": cmd_worktree_spawn,
            "list": cmd_worktree_list,
            "merge": cmd_worktree_merge,
            "land": cmd_worktree_land,
            "finish": cmd_worktree_land,
            "cleanup": cmd_worktree_cleanup,
            "check": cmd_worktree_check,
        }[ns.wt_action](ns)
    return {"status": cmd_status, "plan": cmd_plan, "handoff": cmd_handoff}[ns.sub](ns)


if __name__ == "__main__":
    raise SystemExit(main())
