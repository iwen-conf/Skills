#!/usr/bin/env python3
"""Sync declared installed hosts while preserving unowned content and recoverable backups."""

from __future__ import annotations

import argparse
import datetime as dt
import json
import os
import re
import shutil
import subprocess
import sys
from collections.abc import Callable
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
    adapter_template: str
    adapter_vars: dict[str, str]
    adapter_target: str


class HostProfiles(TypedDict, total=False):
    source_root: str
    skills: list[str]
    workspace_skills: dict[str, list[str]]
    catalog_root: str
    catalog_skills: dict[str, str]
    external_targets: dict[str, str]
    allowed_external: list[str]
    external_pins: dict[str, ExternalPin]
    hosts: dict[str, HostSpec]


MANAGED_ADAPTER_START = "<!-- ARC:MANAGED:START -->"
MANAGED_ADAPTER_END = "<!-- ARC:MANAGED:END -->"
SKILL_MAX_BYTES = 5200
SKILL_MAX_LINE_BYTES = 650

ENV_SKILL_PREFIX = "${ARC_SKILLS_DIR:-$HOME/.agents/skills}/"
ENV_SKILL_REF_RE = re.compile(
    r"\$\{ARC_SKILLS_DIR:-\$HOME/\.agents/skills\}/([A-Za-z0-9_./-]+)"
)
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
    "merge-and-deploy.md",
    "handoff.md",
    "host-env.md",
    "tech-stack.md",
    "ui-system.md",
    "web-frontend.md",
    "debugging.md",
    "api-contract.md",
    "go-conventions.md",
    "go-examples.md",
    "android.md",
    "harmonyos.md",
    "apple-native.md",
    "cnb.md",
)

MANAGED_SCRIPTS = (
    "scripts/sync.sh",
    "scripts/sync_engine.py",
    "scripts/install_arc.sh",
    "scripts/install_verify_provers.sh",
    "scripts/arc-wave.py",
    "skills/arc-code/scripts/gate.sh",
    "skills/arc-code/scripts/gate_helper.py",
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


def resolve_home() -> Path:
    """Resolve user home honoring ARC_SKILLS_HOME override for sandboxed hosts."""
    raw = os.environ.get("ARC_SKILLS_HOME", "").strip()
    if raw:
        return Path(raw).expanduser()
    return Path.home()


def expand_home_path(raw_path: str) -> Path:
    """Expand leading '~' against resolve_home() instead of hardcoding Path.home()."""
    if raw_path == "~":
        return resolve_home()
    if raw_path.startswith("~/"):
        return resolve_home() / raw_path[2:]
    return Path(raw_path).expanduser()


def resolve_pool_dir(profiles: HostProfiles) -> Path:
    """Resolve managed skills pool honoring ARC_SKILLS_DIR override."""
    override = os.environ.get("ARC_SKILLS_DIR", "").strip()
    if override:
        return expand_home_path(override)
    return expand_home_path(profiles["source_root"])


def resolve_host_path(raw_path: str, host: str) -> Path:
    """Resolve host config paths while honoring PI_CODING_AGENT_DIR and ARC_SKILLS_HOME."""
    pi_dir = os.environ.get("PI_CODING_AGENT_DIR", "").strip()
    if host == "pi" and pi_dir and raw_path.startswith("~/.pi/agent"):
        suffix = raw_path[len("~/.pi/agent") :].lstrip("/")
        base = expand_home_path(pi_dir)
        return base / suffix if suffix else base
    return expand_home_path(raw_path)


MAGPIE_AGENT_ALIASES: dict[str, tuple[str, ...]] = {
    "claude": ("claude",),
    "codex": ("codex",),
    "grok": ("grok",),
    "gemini": ("agy", "antigravity", "gemini"),
    "cursor": ("cursor",),
    "pi": ("pi",),
    "dsh": ("dsh",),
}


def magpie_library_path() -> Path:
    """Path to Magpie Library JSON; ARC_MAGPIE_LIBRARY overrides for sandboxed tests."""
    raw = os.environ.get("ARC_MAGPIE_LIBRARY", "").strip()
    if raw:
        return Path(raw).expanduser()
    return Path.home() / ".config/magpie/library.json"


def load_magpie_library() -> dict[str, object] | None:
    """Return Magpie library.json when skillRouter is on; otherwise None."""
    path = magpie_library_path()
    if not path.is_file():
        return None
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError, TypeError):
        return None
    if not isinstance(data, dict) or not data.get("skillRouter"):
        return None
    return data


def magpie_library_skill_names(library: dict[str, object]) -> set[str]:
    """Every skill Magpie Library currently hosts, regardless of agent ticks."""
    names: set[str] = set()
    skills = library.get("skills")
    if not isinstance(skills, list):
        return names
    for skill in skills:
        if isinstance(skill, dict):
            name = skill.get("name")
            if isinstance(name, str) and name:
                names.add(name)
    return names


def magpie_ticked_skills(host: str, library: dict[str, object]) -> set[str]:
    """Skill names Magpie Library ticks for a sync.sh host (Gemini maps to agy/antigravity)."""
    aliases = MAGPIE_AGENT_ALIASES.get(host, (host,))
    names: set[str] = set()
    skills = library.get("skills")
    if not isinstance(skills, list):
        return names
    for skill in skills:
        if not isinstance(skill, dict):
            continue
        name = skill.get("name")
        agents = skill.get("agents") or []
        if isinstance(name, str) and isinstance(agents, list):
            if any(agent in aliases for agent in agents):
                names.add(name)
    return names


def host_uses_magpie_router(hroot: Path, library: dict[str, object] | None) -> bool:
    """True when Magpie skillRouter is on and this host dir has magpie-skills."""
    if library is None:
        return False
    return (hroot / "magpie-skills" / "SKILL.md").is_file()


TEMPLATE_VAR_RE = re.compile(r"\{\{([a-zA-Z0-9_]+)\}\}")


def render_host_adapter(root: Path, hspec: HostSpec) -> tuple[str | None, list[str]]:
    """Render a declared host adapter from its shared base template and host vars."""
    template_rel = hspec.get("adapter_template", "").strip()
    if not template_rel:
        return None, []
    template_path = root / template_rel
    if not template_path.is_file():
        return None, [f"missing adapter template: {template_rel}"]
    template_text = template_path.read_text(encoding="utf-8")
    vars_map = hspec.get("adapter_vars", {})
    missing: set[str] = set()

    def _replace(match: re.Match[str]) -> str:
        key = match.group(1)
        if key not in vars_map:
            missing.add(key)
            return match.group(0)
        return str(vars_map[key])

    rendered = TEMPLATE_VAR_RE.sub(_replace, template_text).rstrip() + "\n"
    if missing:
        return None, [
            f"adapter template {template_rel} missing vars: {sorted(missing)}"
        ]
    return rendered, []


def render_declared_adapters(root: Path, profiles: HostProfiles) -> list[Path]:
    """Compile templated hosts/*.md adapters in-place only when content changed."""
    written: list[Path] = []
    for host, hspec in sorted(profiles.get("hosts", {}).items()):
        adapter_rel = hspec.get("adapter", "").strip()
        if not adapter_rel or not hspec.get("adapter_template", "").strip():
            continue
        rendered, render_errors = render_host_adapter(root, hspec)
        if render_errors:
            raise ValueError(f"{host}: {'; '.join(render_errors)}")
        assert rendered is not None
        dst = root / adapter_rel
        if dst.is_file() and dst.read_text(encoding="utf-8") == rendered:
            continue
        dst.parent.mkdir(parents=True, exist_ok=True)
        dst.write_text(rendered, encoding="utf-8")
        written.append(dst)
    return written


def format_managed_adapter_block(adapter_path: Path) -> str:
    """Wrap a host adapter file in deterministic managed markers."""
    body = adapter_path.read_text(encoding="utf-8").strip()
    return f"{MANAGED_ADAPTER_START}\n{body}\n{MANAGED_ADAPTER_END}"


def merge_managed_adapter_text(existing: str, block: str) -> str:
    """Insert or update the managed adapter block while preserving all user-authored text."""
    start_idx = existing.find(MANAGED_ADAPTER_START)
    end_idx = existing.find(MANAGED_ADAPTER_END)
    if 0 <= start_idx < end_idx:
        prefix = existing[:start_idx]
        suffix = existing[end_idx + len(MANAGED_ADAPTER_END) :]
        merged = f"{prefix}{block}{suffix}"
        return merged.rstrip() + "\n"
    if not existing.strip():
        return block + "\n"
    return existing.rstrip() + "\n\n" + block + "\n"


def sync_managed_adapter(
    adapter_src: Path,
    adapter_dst: Path,
    host: str,
    move_to_backup: Callable[[Path, str], None],
) -> None:
    """Sync managed host instructions without clobbering user customizations or symlinks."""
    block = format_managed_adapter_block(adapter_src)
    existing = ""
    if adapter_dst.is_symlink():
        move_to_backup(adapter_dst, host)
    elif adapter_dst.is_file():
        existing = adapter_dst.read_text(encoding="utf-8")
    elif adapter_dst.exists():
        move_to_backup(adapter_dst, host)
    merged = merge_managed_adapter_text(existing, block)
    if adapter_dst.is_file() and existing == merged:
        return
    adapter_dst.parent.mkdir(parents=True, exist_ok=True)
    adapter_dst.write_text(merged, encoding="utf-8")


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


def extract_skill_refs(text: str) -> set[str]:
    refs = set(LINK_RE.findall(text))
    for sub in ENV_SKILL_REF_RE.findall(text):
        refs.add(f"{ENV_SKILL_PREFIX}{sub}")
    return refs


def check_ref(root: Path, pool: Path, base_dir: Path, ref: str) -> bool:
    if ref.startswith("~/.agents/skills/"):
        sub = ref[len("~/.agents/skills/") :]
        return (root / "skills" / sub).exists() or (pool / sub).exists()
    if ref.startswith(ENV_SKILL_PREFIX):
        sub = ref[len(ENV_SKILL_PREFIX) :]
        return (root / "skills" / sub).exists() or (pool / sub).exists()
    return (base_dir / ref).exists()


def discover_linked_roots(pool_dir: Path, excluded: set[Path]) -> list[Path]:
    home = resolve_home()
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


def installed_hosts(profiles: HostProfiles) -> list[tuple[str, HostSpec]]:
    """Directory remnants are not proof that an agent is still installed."""
    active = []
    for host, spec in profiles["hosts"].items():
        commands = ("gemini", "agy") if host == "gemini" else (host,)
        if any(shutil.which(command) for command in commands):
            active.append((host, spec))
    return active


def workspace_host_targets(
    ws_root: Path, active_hosts: list[tuple[str, HostSpec]]
) -> list[tuple[str, Path, str]]:
    """Map installed hosts to deduplicated workspace-local skill discovery directories."""
    mapping: dict[str, tuple[str, Path, str]] = {
        "gemini": ("agents", ws_root / ".agents" / "skills", "symlink"),
        "codex": ("agents", ws_root / ".agents" / "skills", "symlink"),
        "pi": ("agents", ws_root / ".agents" / "skills", "symlink"),
        "claude": ("claude", ws_root / ".claude" / "skills", "symlink"),
        "cursor": ("cursor", ws_root / ".cursor" / "skills", "symlink"),
        "grok": ("grok", ws_root / ".grok" / "skills", "inline_bundle"),
    }
    targets: list[tuple[str, Path, str]] = []
    seen_paths: set[Path] = set()
    for host, _ in active_hosts:
        item = mapping.get(host)
        if not item:
            continue
        label, target_path, mode = item
        if target_path in seen_paths:
            continue
        seen_paths.add(target_path)
        targets.append((label, target_path, mode))
    return targets


def check_external_pins(profiles: HostProfiles, errors: list[str]) -> None:
    pins = profiles.get("external_pins", {})
    for skill_name, spec in sorted(pins.items()):
        repo_str = spec.get("repo", "")
        expected_sha = spec.get("sha", "").strip().lower()
        if not repo_str or not expected_sha:
            continue
        repo_path = expand_home_path(repo_str)
        if not (repo_path / ".git").exists():
            continue
        proc = subprocess.run(
            ["git", "-C", str(repo_path), "rev-parse", "HEAD"],
            capture_output=True,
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
    pool = resolve_pool_dir(profiles)
    global_skills = set(profiles["skills"])
    workspace_skills_map = profiles.get("workspace_skills", {})
    workspace_skill_names = set(workspace_skills_map.keys())
    expected_repo_skills = global_skills | workspace_skill_names
    workspace_only = workspace_skill_names - global_skills
    allowed_ext = set(profiles.get("allowed_external", []))
    catalog_skills_map = profiles.get("catalog_skills", {})
    catalog_only = set(catalog_skills_map.keys()) - global_skills - allowed_ext
    non_global_skills = workspace_only | catalog_only
    errors: list[str] = []

    skill_files = sorted(root.glob("skills/*/SKILL.md"))
    found = {sf.parent.name for sf in skill_files}
    if found != expected_repo_skills:
        errors.append(
            f"expected exactly {len(expected_repo_skills)} skills "
            f"{sorted(expected_repo_skills)}, found {sorted(found)}"
        )

    for sf in skill_files:
        text = sf.read_text(encoding="utf-8")
        lines = text.splitlines()
        fm_body = ""
        end_fm: int | None = None
        if len(lines) > 80:
            errors.append(
                f"{sf.relative_to(root)}: exceeds 80-line budget ({len(lines)} lines)"
            )
        byte_len = len(text.encode("utf-8"))
        if byte_len > SKILL_MAX_BYTES:
            errors.append(
                f"{sf.relative_to(root)}: exceeds {SKILL_MAX_BYTES}-byte budget ({byte_len} bytes)"
            )
        if not (
            lines
            and lines[0].strip() == "---"
            and "---" in [ln.strip() for ln in lines[1:10]]
        ):
            errors.append(f"{sf.relative_to(root)}: invalid YAML frontmatter")
        else:
            end_fm = next(
                i for i, ln in enumerate(lines[1:10], 1) if ln.strip() == "---"
            )
            fm_body = "\n".join(lines[1:end_fm])
            desc_m = re.search(r"^description:\s*(.+)$", fm_body, re.MULTILINE)
            try:
                description = json.loads(desc_m.group(1)) if desc_m else None
            except json.JSONDecodeError:
                description = None
            if not isinstance(description, str):
                errors.append(
                    f"{sf.relative_to(root)}: description must be a JSON-quoted YAML string"
                )
            elif "<" in description or ">" in description:
                errors.append(
                    f"{sf.relative_to(root)}: frontmatter description contains '<' or '>'"
                )
        for line_no, raw_line in enumerate(lines, 1):
            if (
                end_fm is not None
                and line_no <= end_fm
                and raw_line.lstrip().startswith("description:")
            ):
                continue
            line_bytes = len(raw_line.encode("utf-8"))
            if line_bytes > SKILL_MAX_LINE_BYTES:
                errors.append(
                    f"{sf.relative_to(root)}:{line_no}: line exceeds {SKILL_MAX_LINE_BYTES}-byte budget ({line_bytes} bytes)"
                )
        name_m = re.search(r"^name:\s*([a-z0-9-]+)\s*$", fm_body, re.MULTILINE)
        if not name_m or name_m.group(1) != sf.parent.name:
            errors.append(
                f"{sf.relative_to(root)}: name mismatch for '{sf.parent.name}'"
            )
        if not re.search(
            r"^(?:version:|metadata:\s*\n  version:)\s*\d+\.\d+\.\d+\s*$",
            fm_body,
            re.MULTILINE,
        ):
            errors.append(f"{sf.relative_to(root)}: missing semver version")
        oai = sf.parent / "agents" / "openai.yaml"
        if not oai.is_file():
            errors.append(f"{sf.relative_to(root)}: missing agents/openai.yaml")
        else:
            sd = re.search(
                r'^\s*short_description:\s*"([^"]*)"\s*$',
                oai.read_text(encoding="utf-8"),
                re.MULTILINE,
            )
            if not sd or not (25 <= len(sd.group(1)) <= 64):
                got = len(sd.group(1)) if sd else 0
                errors.append(
                    f"{oai.relative_to(root)}: short_description length {got} must be 25..64"
                )
        for rel_ref in extract_skill_refs(text):
            if not check_ref(root, pool, sf.parent, rel_ref):
                errors.append(
                    f"{sf.relative_to(root)}: broken relative reference '{rel_ref}'"
                )

    for shared_doc in SHARED_DOCS:
        if not (root / "skills" / "_shared" / shared_doc).is_file():
            errors.append(f"missing shared spec: skills/_shared/{shared_doc}")

    for host_name, hspec in sorted(profiles.get("hosts", {}).items()):
        adapter_rel = hspec.get("adapter", "").strip()
        if adapter_rel and not (root / adapter_rel).is_file():
            errors.append(f"missing declared host adapter: {adapter_rel}")
        if adapter_rel and hspec.get("adapter_template", "").strip():
            expected_adapter, render_errors = render_host_adapter(root, hspec)
            for err in render_errors:
                errors.append(f"{host_name}: {err}")
            if expected_adapter is not None and (root / adapter_rel).is_file():
                actual_adapter = (root / adapter_rel).read_text(encoding="utf-8")
                if actual_adapter != expected_adapter:
                    errors.append(
                        f"{host_name}: {adapter_rel} out of sync with template "
                        f"{hspec['adapter_template']} (run scripts/sync.sh)"
                    )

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
                compile(sp.read_text(encoding="utf-8"), str(sp), "exec")
            except SyntaxError as exc:
                errors.append(f"python syntax error in {sc}: {exc}")
        elif sp.suffix == ".sh":
            res = subprocess.run(
                ["bash", "-n", str(sp)],
                capture_output=True,
                text=True,
                check=False,
            )
            if res.returncode != 0:
                errors.append(f"bash syntax error in {sc}: {res.stderr.strip()}")

    check_external_pins(profiles, errors)

    extra_checked = 0
    active_hosts = installed_hosts(profiles)
    magpie_library = load_magpie_library()
    if not pool.is_dir():
        errors.append(f"managed skills pool is missing: {pool}")
    if pool.is_dir():
        magpie_names = (
            magpie_library_skill_names(magpie_library)
            if magpie_library is not None
            else set()
        )
        for wname in sorted(non_global_skills):
            wentry = pool / wname
            if wentry.exists() or wentry.is_symlink():
                if wname in magpie_names:
                    continue
                errors.append(
                    f"pool: non-global skill '{wname}' still mounted globally in {pool}"
                )
        configured_roots = {pool.resolve()}
        active_pool_skills = {
            name
            for name in (global_skills | allowed_ext)
            if (pool / name / "SKILL.md").is_file()
        }
        for host, hspec in active_hosts:
            hroot = resolve_host_path(hspec["root"], host)
            ignore = set(hspec.get("ignore", []))
            mode = hspec.get("mode", "symlink")
            magpie_router = host_uses_magpie_router(hroot, magpie_library)
            magpie_ticks = (
                magpie_ticked_skills(host, magpie_library)
                if magpie_library is not None
                else set()
            )

            adapter_rel = hspec.get("adapter", "").strip()
            adapter_target_raw = hspec.get("adapter_target", "").strip()
            if adapter_rel and adapter_target_raw:
                adapter_src = root / adapter_rel
                adapter_dst = resolve_host_path(adapter_target_raw, host)
                if not adapter_dst.is_file() or adapter_dst.is_symlink():
                    errors.append(
                        f"{host}: managed host instructions missing at {adapter_dst} (run scripts/sync.sh)"
                    )
                elif adapter_src.is_file():
                    expected_block = format_managed_adapter_block(adapter_src)
                    if expected_block not in adapter_dst.read_text(encoding="utf-8"):
                        errors.append(
                            f"{host}: managed host instructions out of sync in {adapter_dst} (run scripts/sync.sh)"
                        )

            if mode == "shared_pool":
                if magpie_router:
                    configured_roots.add(hroot.resolve())
                    for name in sorted(global_skills):
                        if name not in magpie_ticks:
                            errors.append(
                                f"{host}: Magpie skill router is on, but library did not tick '{name}'"
                            )
                    continue
                if hroot.is_dir():
                    configured_roots.add(hroot.resolve())
                    conflict_names = (
                        active_pool_skills | non_global_skills | {"_shared"}
                    ) - ignore
                    dupes = sorted(
                        p.name
                        for p in hroot.iterdir()
                        if not p.name.startswith(".") and p.name in conflict_names
                    )
                    if dupes:
                        errors.append(
                            f"{host}: duplicate skill(s) {dupes} in {hroot} conflict with shared pool {pool} (run scripts/sync.sh)"
                        )
                for name in sorted(global_skills):
                    if not (pool / name / "SKILL.md").is_file():
                        errors.append(
                            f"{host}: missing shared-pool skill '{name}' in {pool}"
                        )
                continue

            if not hroot.is_dir():
                errors.append(
                    f"{host}: declared installed host skill root is missing: {hroot}"
                )
                continue
            configured_roots.add(hroot.resolve())
            if not (hroot / "_shared" / "contract.md").is_file():
                errors.append(f"{host}: _shared/contract.md unreachable in {hroot}")
            if not (hroot / "_shared" / "tech-stack.md").is_file():
                errors.append(f"{host}: _shared/tech-stack.md unreachable in {hroot}")
            if not (hroot / "_shared" / "web-frontend.md").is_file():
                errors.append(f"{host}: _shared/web-frontend.md unreachable in {hroot}")
            for wname in sorted(non_global_skills):
                wentry = hroot / wname
                if wentry.exists() or wentry.is_symlink():
                    if magpie_router and wname in magpie_names:
                        continue
                    errors.append(
                        f"{host}: non-global skill '{wname}' still mounted globally in {hroot}"
                    )
            for name in sorted(global_skills):
                if magpie_router:
                    if name not in magpie_ticks:
                        errors.append(
                            f"{host}: Magpie skill router is on, but library did not tick '{name}'"
                        )
                    continue
                sdir = hroot / name
                if not (sdir / "SKILL.md").is_file():
                    errors.append(f"{host}: missing installed skill '{name}'")
                    continue
                if mode == "inline_bundle":
                    expected_bundle = build_inline_bundle(
                        root, root / "skills" / name, name, expected_repo_skills
                    )
                    actual_bundle = (sdir / "SKILL.md").read_text(encoding="utf-8")
                    if actual_bundle != expected_bundle:
                        errors.append(
                            f"{host}/{name}: inline_bundle SKILL.md out of sync with repository (run scripts/sync.sh)"
                        )
                for rel_ref in extract_skill_refs(
                    (sdir / "SKILL.md").read_text(encoding="utf-8")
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
                    and (p.name in global_skills and p.is_symlink() and not p.exists())
                ]
                if retired:
                    errors.append(
                        f"{host}: retired or broken skills still mounted: {retired}"
                    )

        extra_checked = len(discover_linked_roots(pool, configured_roots))

    for wname, ws_paths in sorted(workspace_skills_map.items()):
        for ws_str in ws_paths:
            ws_root = expand_home_path(ws_str)
            if not ws_root.is_dir():
                continue
            for label, ws_sroot, mode in workspace_host_targets(ws_root, active_hosts):
                if not (ws_sroot / "_shared" / "contract.md").is_file():
                    errors.append(
                        f"workspace {ws_root} ({label}): _shared/contract.md unreachable in {ws_sroot}"
                    )
                sdir = ws_sroot / wname
                if not (sdir / "SKILL.md").is_file():
                    errors.append(
                        f"workspace {ws_root} ({label}): missing mounted skill '{wname}'"
                    )
                    continue
                if mode == "inline_bundle":
                    expected_bundle = build_inline_bundle(
                        root, root / "skills" / wname, wname, expected_repo_skills
                    )
                    actual_bundle = (sdir / "SKILL.md").read_text(encoding="utf-8")
                    if actual_bundle != expected_bundle:
                        errors.append(
                            f"workspace {ws_root} ({label})/{wname}: inline_bundle SKILL.md out of sync with repository (run scripts/sync.sh)"
                        )
                for rel_ref in extract_skill_refs(
                    (sdir / "SKILL.md").read_text(encoding="utf-8")
                ):
                    if not check_ref(root, ws_sroot, sdir, rel_ref):
                        errors.append(
                            f"workspace {ws_root} ({label})/{wname}: broken mounted path '{rel_ref}'"
                        )

    if catalog_skills_map:
        catalog_dir = expand_home_path(
            profiles.get("catalog_root", "~/.agents/catalog")
        )
        for cname, ctarget_str in sorted(catalog_skills_map.items()):
            ctarget = expand_home_path(ctarget_str)
            if (ctarget / "SKILL.md").is_file() and not (
                catalog_dir / cname / "SKILL.md"
            ).is_file():
                errors.append(f"catalog: missing skill '{cname}' in {catalog_dir}")

    if errors:
        print("\n".join(f"FAIL: {e}" for e in errors), file=sys.stderr)
        return 1
    print(
        f"OK: validated {len(expected_repo_skills)} lean skills, openai.yaml bounds, {len(SHARED_DOCS)} shared stack specs, "
        f"{len(MANAGED_SCRIPTS)} scripts, installed host mounts; {extra_checked} unmanaged roots left unchanged."
    )
    return 0


def sync_all(root: Path, profiles: HostProfiles, prune_extra: bool) -> int:
    render_declared_adapters(root, profiles)
    pool = resolve_pool_dir(profiles)
    home_dir = resolve_home()
    bin_dir = home_dir / ".local" / "bin"
    pool.mkdir(parents=True, exist_ok=True)
    bin_dir.mkdir(parents=True, exist_ok=True)

    stamp = dt.datetime.now().strftime("%Y%m%d-%H%M%S")
    backup_base = home_dir / ".agents" / f"skills-backup-{stamp}-{os.getpid()}"
    backup_root = backup_base
    backup_index = 1
    while True:
        try:
            backup_root.mkdir(mode=0o700, parents=True)
            break
        except FileExistsError:
            backup_root = backup_base.with_name(f"{backup_base.name}.{backup_index}")
            backup_index += 1
    archived = False

    managed_global = set(profiles["skills"])
    workspace_skills_map = profiles.get("workspace_skills", {})
    workspace_skill_names = set(workspace_skills_map.keys())
    all_repo_skills = managed_global | workspace_skill_names
    workspace_only = workspace_skill_names - managed_global
    allowed_ext = set(profiles.get("allowed_external", []))
    catalog_skills_map = profiles.get("catalog_skills", {})
    catalog_only = set(catalog_skills_map.keys()) - managed_global - allowed_ext
    non_global_skills = workspace_only | catalog_only
    keep_in_pool = managed_global | allowed_ext | {"_shared"}

    def move_to_backup(entry: Path, bucket: str) -> None:
        nonlocal archived
        dest = backup_root / bucket
        dest.mkdir(parents=True, exist_ok=True)
        target = dest / entry.name
        index = 1
        while target.exists() or target.is_symlink():
            target = dest / f"{entry.name}.{index}"
            index += 1
        source = entry.lstat()
        flags = ["-n", "-h"] if sys.platform == "darwin" else ["-n", "-T"]
        result = subprocess.run(
            ["/bin/mv", *flags, str(entry), str(target)],
            capture_output=True,
            text=True,
            check=False,
        )
        if result.returncode != 0:
            print(f"Backup failed; recover original at {entry}; candidate {target}")
            raise OSError(result.stderr.strip() or "backup move failed")
        if entry.exists() or entry.is_symlink():
            print(
                f"Backup collision; recover original at {entry}; existing backup {target}"
            )
            raise FileExistsError(f"backup destination appeared concurrently: {target}")
        saved = target.lstat()
        if (saved.st_dev, saved.st_ino) != (source.st_dev, source.st_ino):
            recovery = target / entry.name if target.is_dir() else target
            print(f"Backup destination changed; recover original at {recovery}")
            raise FileExistsError(f"backup object changed during move: {target}")
        archived = True
        print(f"Preserved original at {target}")

    def force_symlink(src: Path, dst: Path) -> None:
        if dst.is_symlink() and dst.resolve() == src.resolve():
            return
        if dst.exists() or dst.is_symlink():
            move_to_backup(dst, "replaced")
        dst.symlink_to(src)

    def should_archive(
        entry: Path, allowed: set[str], stale_ext: set[str] | None = None
    ) -> bool:
        return prune_extra and (
            entry.name not in allowed
            or entry.name.startswith("arc:")
            or (entry.is_symlink() and not entry.exists())
            or bool(stale_ext and entry.name in stale_ext)
        )

    # 1. Link declared external targets if present on disk
    for ext_name, ext_path_str in profiles.get("external_targets", {}).items():
        ext_path = expand_home_path(ext_path_str)
        if (
            ext_name in allowed_ext
            and (ext_path / "SKILL.md").is_file()
            and not (pool / ext_name).exists()
        ):
            force_symlink(ext_path, pool / ext_name)

    # 2. Archive non-global skills moved out of global pool (and unlisted extras on --prune-extra)
    for entry in sorted(pool.iterdir()):
        if entry.name.startswith("."):
            continue
        if entry.name in non_global_skills or should_archive(entry, keep_in_pool):
            move_to_backup(entry, "pool")

    # 3. Link _shared and the global core skills into ~/.agents/skills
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
    active_hosts = installed_hosts(profiles)
    synced_hosts: list[str] = []
    for host, hspec in active_hosts:
        hroot = resolve_host_path(hspec["root"], host)
        synced_hosts.append(host)
        ignore = set(hspec.get("ignore", []))
        mode = hspec.get("mode", "symlink")

        adapter_rel = hspec.get("adapter", "").strip()
        adapter_target_raw = hspec.get("adapter_target", "").strip()
        if adapter_rel and adapter_target_raw and (root / adapter_rel).is_file():
            sync_managed_adapter(
                root / adapter_rel,
                resolve_host_path(adapter_target_raw, host),
                host,
                move_to_backup,
            )

        if mode == "shared_pool":
            # Hosts like Pi scan ~/.agents/skills directly and emit duplicate warnings if
            # the same skill also exists under ~/.pi/agent/skills. Archive only conflicting
            # managed skills while leaving user-owned host skills untouched.
            if hroot.is_dir():
                configured_roots.add(hroot.resolve())
                conflict_names = (
                    set(all_active) | non_global_skills | {"_shared"}
                ) - ignore
                for entry in sorted(hroot.iterdir()):
                    if entry.name.startswith(".") or entry.name in ignore:
                        continue
                    if entry.name in conflict_names or (
                        entry.is_symlink() and not entry.exists()
                    ):
                        move_to_backup(entry, host)
            continue

        hroot.mkdir(parents=True, exist_ok=True)
        configured_roots.add(hroot.resolve())

        for entry in sorted(hroot.iterdir()):
            if entry.name.startswith(".") or entry.name in ignore:
                continue
            if entry.name in non_global_skills or should_archive(
                entry, set(all_active) | {"_shared"}, stale_ext
            ):
                move_to_backup(entry, host)

        force_symlink(pool / "_shared", hroot / "_shared")

        if mode == "inline_bundle":
            for name in all_active:
                src_dir = pool / name
                dest_dir = hroot / name
                if name not in managed_global and (
                    dest_dir.exists() or dest_dir.is_symlink()
                ):
                    continue
                bundle = build_inline_bundle(root, src_dir, name, all_repo_skills)
                if dest_dir.exists() or dest_dir.is_symlink():
                    move_to_backup(dest_dir, host)
                dest_dir.mkdir(parents=True, exist_ok=True)
                (dest_dir / "SKILL.md").write_text(
                    bundle,
                    encoding="utf-8",
                )
                for sub in ("scripts", "references", "agents"):
                    if (src_dir / sub).is_dir():
                        force_symlink(src_dir / sub, dest_dir / sub)
        else:
            for name in all_active:
                dest_dir = hroot / name
                if name not in managed_global and (
                    dest_dir.exists() or dest_dir.is_symlink()
                ):
                    continue
                force_symlink(pool / name, dest_dir)

    # 4b. Sync workspace-scoped skills strictly into their declared workspace roots
    workspace_mounts: list[str] = []
    for wname, ws_paths in sorted(workspace_skills_map.items()):
        src_dir = root / "skills" / wname
        for ws_str in ws_paths:
            ws_root = expand_home_path(ws_str)
            if not ws_root.is_dir():
                continue
            workspace_mounts.append(f"{wname}->{ws_root}")
            ws_bucket_prefix = f"ws_{ws_root.name}"
            for label, ws_sroot, mode in workspace_host_targets(ws_root, active_hosts):
                ws_sroot.mkdir(parents=True, exist_ok=True)
                force_symlink(root / "skills" / "_shared", ws_sroot / "_shared")
                dest_dir = ws_sroot / wname
                if mode == "inline_bundle":
                    bundle = build_inline_bundle(root, src_dir, wname, all_repo_skills)
                    if dest_dir.exists() or dest_dir.is_symlink():
                        move_to_backup(dest_dir, f"{ws_bucket_prefix}_{label}")
                    dest_dir.mkdir(parents=True, exist_ok=True)
                    (dest_dir / "SKILL.md").write_text(bundle, encoding="utf-8")
                    for sub in ("scripts", "references", "agents"):
                        if (src_dir / sub).is_dir():
                            force_symlink(src_dir / sub, dest_dir / sub)
                else:
                    force_symlink(src_dir, dest_dir)

    # 4c. Link on-demand catalog skills (not globally auto-discovered; opt-in per project via .agents/skills.json)
    catalog_linked: list[str] = []
    if catalog_skills_map:
        catalog_dir = expand_home_path(
            profiles.get("catalog_root", "~/.agents/catalog")
        )
        catalog_dir.mkdir(parents=True, exist_ok=True)
        for cname, ctarget_str in sorted(catalog_skills_map.items()):
            ctarget = expand_home_path(ctarget_str)
            if (ctarget / "SKILL.md").is_file():
                force_symlink(ctarget, catalog_dir / cname)
                catalog_linked.append(cname)

    # Existing third-party links inherit pool updates without recreating their host directories.
    unmanaged = len(discover_linked_roots(pool, configured_roots))

    if not archived:
        try:
            backup_root.rmdir()
        except OSError:
            pass

    force_symlink(root / "scripts" / "arc-wave.py", bin_dir / "arc-wave")
    ws_summary = (
        f", workspace-scoped ({', '.join(workspace_mounts)})"
        if workspace_mounts
        else ""
    )
    cat_summary = (
        f", on-demand catalog ({', '.join(catalog_linked)})" if catalog_linked else ""
    )
    print(
        f"Synced {len(profiles['skills'])} global core skills + {len(active_ext)} external tool skills "
        f"({', '.join(active_ext) or 'none'}) across {len(synced_hosts)} configured hosts "
        f"({', '.join(synced_hosts)}){ws_summary}{cat_summary}; {unmanaged} unmanaged roots left unchanged."
    )
    if archived:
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
