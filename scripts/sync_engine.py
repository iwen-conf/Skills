#!/usr/bin/env python3
"""Unified sync & validation engine for the 6-skill architecture across all configured and linked hosts."""

from __future__ import annotations

import argparse
import datetime as dt
import json
import os
import py_compile
import re
import shutil
import subprocess
import sys
from pathlib import Path
from typing import TypedDict


class ExternalPin(TypedDict, total=False):
    repo: str
    sha: str
    license: str


class HostSpec(TypedDict, total=False):
    root: str
    mode: str
    optional: bool
    ignore: list[str]
    adapter: str


class HostProfiles(TypedDict, total=False):
    source_root: str
    skills: list[str]
    external_targets: dict[str, str]
    allowed_external: list[str]
    external_pins: dict[str, ExternalPin]
    hosts: dict[str, HostSpec]


LINK_RE = re.compile(
    r"(?:`|\[.*?\]\()(\.\.?/[A-Za-z0-9_./-]+|(?:scripts|references)/[A-Za-z0-9_./-]+|~/.agents/skills/[A-Za-z0-9_./-]+)(?:`|\))"
)
MD_LINK_RE = re.compile(
    r"\[[^\]]*\]\((\.\.?/[A-Za-z0-9_./-]+|(?:scripts|references)/[A-Za-z0-9_./-]+|~/.agents/skills/[A-Za-z0-9_./-]+)(?:#[^)]*)?\)"
)
SHARED_TICK_RE = re.compile(
    r"`((?:\.\./)+_shared/[A-Za-z0-9_./-]+|~/.agents/skills/[A-Za-z0-9_./-]+)`"
)

SHARED_DOCS = (
    "contract.md",
    "handoff.md",
    "ui-system.md",
    "web-frontend.md",
    "debugging.md",
    "api-contract.md",
    "go-conventions.md",
    "android.md",
    "harmonyos.md",
    "apple-native.md",
    "cnb.md",
)

MANAGED_SCRIPTS = (
    "scripts/sync.sh",
    "scripts/sync_engine.py",
    "scripts/install_arc.sh",
    "scripts/arc-wave.py",
    "skills/arc-code/scripts/gate.sh",
    "skills/arc-audit/scripts/acceptance_bundle.py",
    "skills/arc-audit/scripts/cost-and-risk-scan.py",
    "skills/arc-audit/scripts/security-scan.py",
    "skills/arc-plan/scripts/check_closure.py",
    "skills/arc-plan/scripts/closure_formal.py",
    "skills/arc-plan/scripts/docs_scaffold.py",
    "skills/arc-plan/scripts/github_health.py",
    "skills/check/scripts/push_summary.py",
    "tools/arc/smoke.sh",
)


def build_inline_bundle(root: Path, src_dir: Path, name: str, managed: set[str]) -> str:
    """Single source of truth for inline_bundle SKILL.md (Grok): core SKILL.md + contract.md only.

    Stack guides (_shared/*.md) and long playbooks (references/*.md) are symlinked alongside
    SKILL.md so Grok loads them strictly on demand without paying ~55 KB of irrelevant context.
    """
    chunks = [(src_dir / "SKILL.md").read_text(encoding="utf-8").rstrip()]
    if name in managed:
        contract_path = root / "skills" / "_shared" / "contract.md"
        chunks.append(contract_path.read_text(encoding="utf-8").rstrip())
    return "\n\n---\n\n".join(chunks) + "\n"


def check_ref(root: Path, pool: Path, base_dir: Path, ref: str) -> bool:
    if ref.startswith("~/.agents/skills/"):
        sub = ref[len("~/.agents/skills/") :]
        return (root / "skills" / sub).exists() or (pool / sub).exists()
    return (base_dir / ref).exists()


def discover_linked_roots(pool_dir: Path, excluded: set[Path]) -> list[Path]:
    home = Path.home()
    try:
        shared_target = (pool_dir / "_shared").resolve()
    except OSError:
        return []
    found_roots: set[Path] = set()
    for pat in (
        ".*/skills",
        ".*/*/skills",
        ".config/*/skills",
        ".config/*/*/skills",
    ):
        for candidate in home.glob(pat):
            if not candidate.is_dir():
                continue
            if any(
                part.startswith(("skills-backup", "skills.bak"))
                for part in candidate.parts
            ):
                continue
            try:
                resolved = candidate.resolve()
                sh = candidate / "_shared"
                if (
                    resolved in excluded
                    or not sh.is_symlink()
                    or sh.resolve() != shared_target
                ):
                    continue
            except OSError:
                continue
            found_roots.add(candidate)
    return sorted(found_roots)


def check_external_pins(profiles: HostProfiles, errors: list[str]) -> None:
    pins = profiles.get("external_pins", {})
    for skill_name, spec in sorted(pins.items()):
        repo_str = spec.get("repo", "")
        expected_sha = spec.get("sha", "").strip().lower()
        if not repo_str or not expected_sha:
            continue
        repo_path = Path(repo_str).expanduser()
        if not (repo_path / ".git").exists():
            continue
        proc = subprocess.run(
            ["git", "-C", str(repo_path), "rev-parse", "HEAD"],
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
            check=False,
        )
        if proc.returncode != 0:
            errors.append(
                f"external pin '{skill_name}': failed to read git HEAD in {repo_path}: {proc.stderr.strip()}"
            )
            continue
        actual_sha = proc.stdout.strip().lower()
        if not actual_sha.startswith(expected_sha):
            errors.append(
                f"external pin '{skill_name}': repo {repo_path} is at {actual_sha[:12]}, expected prefix {expected_sha}"
            )


def check_all(root: Path, profiles: HostProfiles) -> int:
    pool = Path(profiles["source_root"]).expanduser()
    expected = set(profiles["skills"])
    errors: list[str] = []

    skill_files = sorted(root.glob("skills/*/SKILL.md"))
    found = {sf.parent.name for sf in skill_files}
    if found != expected:
        errors.append(
            f"expected exactly 6 skills {sorted(expected)}, found {sorted(found)}"
        )

    for sf in skill_files:
        text = sf.read_text(encoding="utf-8")
        lines = text.splitlines()
        if len(lines) > 80:
            errors.append(
                f"{sf.relative_to(root)}: exceeds 80-line budget ({len(lines)} lines)"
            )
        if not (
            lines
            and lines[0].strip() == "---"
            and "---" in [ln.strip() for ln in lines[1:10]]
        ):
            errors.append(f"{sf.relative_to(root)}: invalid YAML frontmatter")
        else:
            end_fm = [i for i, ln in enumerate(lines[1:10], 1) if ln.strip() == "---"][
                0
            ]
            fm_body = "\n".join(lines[1:end_fm])
            desc_m = re.search(r"^description:\s*(.+)$", fm_body, re.M)
            if desc_m and ("<" in desc_m.group(1) or ">" in desc_m.group(1)):
                errors.append(
                    f"{sf.relative_to(root)}: frontmatter description contains '<' or '>'"
                )
        name_m = re.search(r"^name:\s*([a-z0-9-]+)\s*$", text, re.M)
        if not name_m or name_m.group(1) != sf.parent.name:
            errors.append(
                f"{sf.relative_to(root)}: name mismatch for '{sf.parent.name}'"
            )
        if not re.search(r"^version:\s*\d+\.\d+\.\d+\s*$", text, re.M):
            errors.append(f"{sf.relative_to(root)}: missing semver version")
        oai = sf.parent / "agents" / "openai.yaml"
        if not oai.is_file():
            errors.append(f"{sf.relative_to(root)}: missing agents/openai.yaml")
        else:
            sd = re.search(
                r'^\s*short_description:\s*"([^"]*)"\s*$',
                oai.read_text(encoding="utf-8"),
                re.M,
            )
            if not sd or not (25 <= len(sd.group(1)) <= 64):
                got = len(sd.group(1)) if sd else 0
                errors.append(
                    f"{oai.relative_to(root)}: short_description length {got} must be 25..64"
                )
        for rel_ref in set(LINK_RE.findall(text)):
            if not check_ref(root, pool, sf.parent, rel_ref):
                errors.append(
                    f"{sf.relative_to(root)}: broken relative reference '{rel_ref}'"
                )

    for shared_doc in SHARED_DOCS:
        if not (root / "skills" / "_shared" / shared_doc).is_file():
            errors.append(f"missing shared spec: skills/_shared/{shared_doc}")

    for aux_md in sorted(
        [*root.glob("skills/*/references/*.md"), *root.glob("skills/_shared/*.md")]
    ):
        in_fence = False
        for raw_line in aux_md.read_text(encoding="utf-8").splitlines():
            if raw_line.lstrip().startswith(("```", "~~~")):
                in_fence = not in_fence
                continue
            if in_fence:
                continue
            refs = set(MD_LINK_RE.findall(raw_line)) | set(
                SHARED_TICK_RE.findall(raw_line)
            )
            for ref in refs:
                if not check_ref(root, pool, aux_md.parent, ref):
                    errors.append(
                        f"{aux_md.relative_to(root)}: broken reference '{ref}'"
                    )

    for sc in MANAGED_SCRIPTS:
        sp = root / sc
        if not sp.is_file() or not os.access(sp, os.X_OK):
            errors.append(f"missing or non-executable script: {sc}")
            continue
        if sp.suffix == ".py":
            try:
                py_compile.compile(str(sp), doraise=True)
            except py_compile.PyCompileError as exc:
                errors.append(f"python syntax error in {sc}: {exc.msg}")
        elif sp.suffix == ".sh":
            res = subprocess.run(
                ["bash", "-n", str(sp)],
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                text=True,
                check=False,
            )
            if res.returncode != 0:
                errors.append(f"bash syntax error in {sc}: {res.stderr.strip()}")

    check_external_pins(profiles, errors)

    extra_checked = 0
    if pool.is_dir():
        configured_roots = {pool.resolve()}
        for host, hspec in profiles["hosts"].items():
            hroot = Path(hspec["root"]).expanduser()
            if not hroot.is_dir() and not hroot.parent.is_dir():
                continue
            configured_roots.add(hroot.resolve())
            ignore = set(hspec.get("ignore", []))
            if not (hroot / "_shared" / "contract.md").is_file():
                errors.append(f"{host}: _shared/contract.md unreachable in {hroot}")
            if not (hroot / "_shared" / "web-frontend.md").is_file():
                errors.append(f"{host}: _shared/web-frontend.md unreachable in {hroot}")
            for name in sorted(expected):
                sdir = hroot / name
                if not (sdir / "SKILL.md").is_file():
                    errors.append(f"{host}: missing installed skill '{name}'")
                    continue
                if hspec.get("mode") == "inline_bundle":
                    expected_bundle = build_inline_bundle(
                        root, root / "skills" / name, name, expected
                    )
                    actual_bundle = (sdir / "SKILL.md").read_text(encoding="utf-8")
                    if actual_bundle != expected_bundle:
                        errors.append(
                            f"{host}/{name}: inline_bundle SKILL.md out of sync with repository (run scripts/sync.sh)"
                        )
                for rel_ref in set(
                    LINK_RE.findall((sdir / "SKILL.md").read_text(encoding="utf-8"))
                ):
                    if not check_ref(root, pool, sdir, rel_ref):
                        errors.append(
                            f"{host}/{name}: broken installed path '{rel_ref}'"
                        )
            if hroot.is_dir():
                retired = [
                    p.name
                    for p in hroot.iterdir()
                    if not p.name.startswith(".")
                    and p.name not in ignore
                    and (
                        p.name.startswith("arc:") or (p.is_symlink() and not p.exists())
                    )
                ]
                if retired:
                    errors.append(
                        f"{host}: retired or broken skills still mounted: {retired}"
                    )

        for eroot in discover_linked_roots(pool, configured_roots):
            extra_checked += 1
            if not (eroot / "_shared" / "web-frontend.md").is_file():
                errors.append(f"{eroot}: _shared/web-frontend.md unreachable")
            for name in sorted(expected):
                if not (eroot / name / "SKILL.md").is_file():
                    errors.append(f"{eroot}: missing installed skill '{name}'")
            retired = [
                p.name
                for p in eroot.iterdir()
                if not p.name.startswith(".")
                and (p.name.startswith("arc:") or (p.is_symlink() and not p.exists()))
            ]
            if retired:
                errors.append(
                    f"{eroot}: retired or broken skills still mounted: {retired}"
                )

    if errors:
        print("\n".join(f"FAIL: {e}" for e in errors), file=sys.stderr)
        return 1
    print(
        f"OK: validated 6 lean skills, openai.yaml bounds, {len(SHARED_DOCS)} shared stack specs, "
        f"{len(MANAGED_SCRIPTS)} scripts, host mounts, and {extra_checked} linked agent roots."
    )
    return 0


def sync_all(root: Path, profiles: HostProfiles, prune_extra: bool) -> int:
    pool = Path(profiles["source_root"]).expanduser()
    bin_dir = Path.home() / ".local" / "bin"
    pool.mkdir(parents=True, exist_ok=True)
    bin_dir.mkdir(parents=True, exist_ok=True)

    stamp = dt.datetime.now().strftime("%Y%m%d-%H%M%S")
    backup_root = Path.home() / ".agents" / f"skills-backup-{stamp}-{os.getpid()}"

    managed = set(profiles["skills"])
    allowed_ext = set(profiles.get("allowed_external", []))
    keep_in_pool = managed | allowed_ext | {"_shared"}

    def move_to_backup(entry: Path, bucket: str) -> None:
        dest = backup_root / bucket
        dest.mkdir(parents=True, exist_ok=True)
        target = dest / entry.name
        if target.exists():
            if target.is_dir() and not target.is_symlink():
                shutil.rmtree(target)
            else:
                target.unlink()
        shutil.move(str(entry), str(target))

    def force_symlink(src: Path, dst: Path) -> None:
        if dst.is_symlink() or dst.is_file():
            dst.unlink()
        elif dst.is_dir():
            move_to_backup(dst, "replaced")
        dst.symlink_to(src)

    def should_archive(
        entry: Path, allowed: set[str], stale_ext: set[str] | None = None
    ) -> bool:
        if entry.name.startswith("arc:") or (entry.is_symlink() and not entry.exists()):
            return True
        if stale_ext and entry.name in stale_ext:
            return True
        return prune_extra and entry.name not in allowed

    # 1. Link declared external targets if present on disk
    for ext_name, ext_path_str in profiles.get("external_targets", {}).items():
        ext_path = Path(ext_path_str).expanduser()
        if (
            ext_name in allowed_ext
            and (ext_path / "SKILL.md").is_file()
            and not (pool / ext_name).exists()
        ):
            force_symlink(ext_path, pool / ext_name)

    # 2. Archive retired skills (or unlisted extras when --prune-extra is set)
    for entry in sorted(pool.iterdir()):
        if entry.name.startswith("."):
            continue
        if should_archive(entry, keep_in_pool):
            move_to_backup(entry, "pool")

    # 3. Link _shared and the 6 core skills into ~/.agents/skills
    force_symlink(root / "skills" / "_shared", pool / "_shared")
    for name in profiles["skills"]:
        force_symlink(root / "skills" / name, pool / name)

    active_ext = sorted(
        name for name in allowed_ext if (pool / name / "SKILL.md").is_file()
    )
    stale_ext = allowed_ext - set(active_ext)
    all_active = [*profiles["skills"], *active_ext]

    # 4. Sync configured hosts cleanly
    configured_roots = {pool.resolve()}
    synced_hosts: list[str] = []
    for host, hspec in profiles["hosts"].items():
        hroot = Path(hspec["root"]).expanduser()
        if (host == "gemini" or hspec.get("optional")) and not hroot.parent.is_dir():
            continue
        hroot.mkdir(parents=True, exist_ok=True)
        configured_roots.add(hroot.resolve())
        synced_hosts.append(host)
        ignore = set(hspec.get("ignore", []))

        for entry in sorted(hroot.iterdir()):
            if entry.name.startswith(".") or entry.name in ignore:
                continue
            if should_archive(entry, set(all_active) | {"_shared"}, stale_ext):
                move_to_backup(entry, host)

        force_symlink(pool / "_shared", hroot / "_shared")

        if hspec.get("mode") == "inline_bundle":
            for name in all_active:
                src_dir = pool / name
                dest_dir = hroot / name
                if dest_dir.is_symlink():
                    dest_dir.unlink()
                elif dest_dir.is_dir():
                    shutil.rmtree(dest_dir)
                dest_dir.mkdir(parents=True, exist_ok=True)
                (dest_dir / "SKILL.md").write_text(
                    build_inline_bundle(root, src_dir, name, managed),
                    encoding="utf-8",
                )
                for sub in ("scripts", "references", "agents"):
                    if (src_dir / sub).is_dir():
                        force_symlink(src_dir / sub, dest_dir / sub)
        else:
            for name in all_active:
                force_symlink(pool / name, hroot / name)

    # 5. Sync all other existing local agent skill roots already linked to pool/_shared
    home = Path.home()
    extra_synced = 0
    for eroot in discover_linked_roots(pool, configured_roots):
        extra_synced += 1
        bucket = eroot.relative_to(home).as_posix().replace("/", "_")
        for entry in sorted(eroot.iterdir()):
            if entry.name.startswith("."):
                continue
            if should_archive(entry, set(all_active) | {"_shared"}, stale_ext):
                move_to_backup(entry, bucket)
        force_symlink(pool / "_shared", eroot / "_shared")
        for name in all_active:
            force_symlink(pool / name, eroot / name)

    force_symlink(root / "scripts" / "arc-wave.py", bin_dir / "arc-wave")
    print(
        f"Synced 6 core skills + {len(active_ext)} external tool skills "
        f"({', '.join(active_ext) or 'none'}) across {len(synced_hosts)} configured hosts "
        f"({', '.join(synced_hosts)}) and {extra_synced} additional linked agent roots."
    )
    if backup_root.exists():
        print(f"Archived retired/extra skills safely to {backup_root}")
    return check_all(root, profiles)


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Sync and validate 6-skill architecture."
    )
    parser.add_argument("--root", required=True, help="Repository root path.")
    parser.add_argument(
        "--profiles", required=True, help="Path to hosts/host_profiles.json."
    )
    parser.add_argument(
        "--check", action="store_true", help="Run validation checks only."
    )
    parser.add_argument(
        "--prune-extra",
        action="store_true",
        help="Archive unlisted/extra skills into ~/.agents/skills-backup-<ts>.",
    )
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv if argv is not None else sys.argv[1:])
    root = Path(args.root).resolve()
    profiles: HostProfiles = json.loads(Path(args.profiles).read_text(encoding="utf-8"))
    if args.check:
        return check_all(root, profiles)
    return sync_all(root, profiles, args.prune_extra)


if __name__ == "__main__":
    raise SystemExit(main())
