"""Behavior checks for declared changes, preserved files, and safe skill updates."""

from __future__ import annotations

import importlib.util
import json
import os
import subprocess
import sys
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[1]
GATE = ROOT / "skills/arc-code/scripts/gate.sh"


def run(root: Path, *args: str) -> subprocess.CompletedProcess[str]:
    return subprocess.run(args, cwd=root, text=True, capture_output=True, check=False)


def fixture_repo(root: Path, files: dict[str, str]) -> Path:
    root.mkdir(parents=True, exist_ok=True)
    assert run(root, "git", "init", "-q").returncode == 0
    assert run(root, "git", "config", "user.name", "Fixture").returncode == 0
    assert (
        run(root, "git", "config", "user.email", "fixture@example.invalid").returncode
        == 0
    )
    for name, text in files.items():
        path = root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text)
    assert run(root, "git", "add", ".").returncode == 0
    assert run(root, "git", "commit", "-qm", "baseline").returncode == 0
    return root


def scope_file(root: Path, *patterns: str) -> Path:
    path = root / ".arc/scope.txt"
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text("\n".join(patterns) + "\n")
    return path


def start(root: Path, *args: str) -> None:
    result = run(root, "bash", str(GATE), "start", "--task", "intent", *args)
    assert result.returncode == 0, result.stdout + result.stderr


def check(root: Path, *args: str) -> subprocess.CompletedProcess[str]:
    return run(root, "bash", str(GATE), "check", "--task", "intent", *args)


def test_changed_files_without_declared_scope_cannot_pass(tmp_path: Path) -> None:
    repo = fixture_repo(tmp_path, {"notes.txt": "original\n"})
    start(repo)
    (repo / "notes.txt").write_text("changed\n")
    result = check(repo)
    assert result.returncode == 1, result.stdout + result.stderr


def test_write_scope_does_not_authorize_deleting_customer_content(
    tmp_path: Path,
) -> None:
    repo = fixture_repo(tmp_path, {"customer.txt": "keep this history\n"})
    start(repo)
    scope = scope_file(repo, "customer.txt")
    (repo / "customer.txt").unlink()
    result = check(repo, "--scope", str(scope))
    assert result.returncode == 1, result.stdout + result.stderr


def test_explicit_exact_file_deletion_is_supported(tmp_path: Path) -> None:
    repo = fixture_repo(
        tmp_path, {"obsolete.txt": "authorized retirement\n", "keep.txt": "keep\n"}
    )
    scope = scope_file(repo, "obsolete.txt")
    start(repo, "--scope", str(scope))
    (repo / "obsolete.txt").unlink()
    result = check(repo, "--allow-delete", "obsolete.txt")
    assert result.returncode == 0, result.stdout + result.stderr
    assert (repo / "keep.txt").read_text() == "keep\n"


def test_baseline_scope_survives_omitted_check_flags(tmp_path: Path) -> None:
    repo = fixture_repo(tmp_path, {"allowed.txt": "old\n", "other.txt": "user work\n"})
    scope = scope_file(repo, "allowed.txt")
    start(repo, "--scope", str(scope))
    (repo / "other.txt").write_text("unexpected\n")
    assert check(repo).returncode == 1


def test_handoff_never_turns_dirty_files_into_write_permission(tmp_path: Path) -> None:
    repo = fixture_repo(tmp_path, {"app.py": "value = 1\n", "user.txt": "original\n"})
    (repo / "app.py").write_text("value = 2\n")
    (repo / "user.txt").write_text("other task's work\n")
    command = (
        sys.executable,
        str(ROOT / "scripts/arc-wave.py"),
        "handoff",
        "--task",
        "intent",
        "--agent",
        "codex",
    )
    default = run(repo, *command)
    assert default.returncode == 0, default.stdout + default.stderr
    default_packet = json.loads(default.stdout)["packet"]
    assert set(default_packet["dirty_files"]) == {"app.py", "user.txt"}
    assert default_packet["write_scope"] == []
    declared = run(repo, *command, "--scope", "app.py")
    assert declared.returncode == 0, declared.stdout + declared.stderr
    assert json.loads(declared.stdout)["packet"]["write_scope"] == ["app.py"]
    assert (repo / "user.txt").read_text() == "other task's work\n"


def test_check_scope_cannot_widen_the_frozen_scope(tmp_path: Path) -> None:
    repo = fixture_repo(tmp_path, {"allowed.txt": "old\n", "other.txt": "keep\n"})
    start(repo, "--scope", str(scope_file(repo, "allowed.txt")))
    (repo / "other.txt").write_text("changed\n")
    wider = scope_file(repo, "*")
    assert check(repo, "--scope", str(wider)).returncode == 1


def test_required_tests_survive_omitted_check_flags(tmp_path: Path) -> None:
    repo = fixture_repo(tmp_path, {"README.md": "# baseline\n"})
    start(repo, "--scope", str(scope_file(repo, "*")), "--require-check", "tests")
    (repo / "app.kt").write_text("fun unfinished( {\n")
    result = check(repo)
    assert result.returncode == 1, result.stdout + result.stderr


def test_source_changes_require_a_check_declaration(tmp_path: Path) -> None:
    repo = fixture_repo(tmp_path, {"README.md": "# baseline\n"})
    start(repo, "--scope", str(scope_file(repo, "*")))
    (repo / "app.py").write_text("def add(a, b):\n    return a + b\n")
    assert check(repo).returncode == 1


@pytest.mark.parametrize("suffix", ["mjs", "cjs", "mts", "cts", "vue", "svelte", "pyi"])
def test_module_source_requires_a_check_declaration(
    tmp_path: Path, suffix: str
) -> None:
    repo = fixture_repo(tmp_path, {"README.md": "# fixture\n"})
    start(repo, "--scope", str(scope_file(repo, "*")))
    code = (
        "def value() -> int: ...\n" if suffix == "pyi" else "export const value = 1;\n"
    )
    (repo / f"app.{suffix}").write_text(code)
    result = check(repo)
    assert result.returncode == 1, result.stdout + result.stderr


def test_python_pass_does_not_cover_unhandled_native_source(tmp_path: Path) -> None:
    repo = fixture_repo(
        tmp_path,
        {
            "app.py": "def add(a, b):\n    return a + b\n",
            "test_app.py": "from app import add\n\ndef test_add():\n    assert add(2, 3) == 5\n",
            "app.kt": "fun value() = 1\n",
        },
    )
    start(repo, "--scope", str(scope_file(repo, "*")), "--require-check", "tests")
    (repo / "app.py").write_text(
        "def add(a, b):\n    result = a + b\n    return result\n"
    )
    (repo / "app.kt").write_text("fun unfinished( {\n")
    result = check(repo)
    assert result.returncode == 1, result.stdout + result.stderr
    assert "tests(python): PASS" in result.stdout
    assert "required-checks: FAIL" in result.stdout


def test_unknown_required_check_cannot_pass(tmp_path: Path) -> None:
    repo = fixture_repo(tmp_path, {"notes.txt": "before\n"})
    start(
        repo, "--scope", str(scope_file(repo, "*")), "--require-check", "unknown-check"
    )
    (repo / "notes.txt").write_text("after\n")
    result = check(repo)
    assert result.returncode == 1, result.stdout + result.stderr
    assert "unknown-check: required current-run evidence is missing" in result.stdout


def test_exact_required_test_label_accepts_its_current_run(tmp_path: Path) -> None:
    repo = fixture_repo(
        tmp_path,
        {
            "app.py": "def add(a, b):\n    return a + b\n",
            "test_app.py": "from app import add\n\ndef test_add():\n    assert add(2, 3) == 5\n",
        },
    )
    start(
        repo, "--scope", str(scope_file(repo, "*")), "--require-check", "tests(python)"
    )
    (repo / "app.py").write_text(
        "def add(a, b):\n    result = a + b\n    return result\n"
    )
    result = check(repo)
    assert result.returncode == 0, result.stdout + result.stderr


def test_one_passing_stack_cannot_hide_another_required_stack(tmp_path: Path) -> None:
    repo = fixture_repo(
        tmp_path,
        {
            "app.py": "def add(a, b):\n    return a + b\n",
            "test_app.py": "from app import add\n\ndef test_add():\n    assert add(2, 3) == 5\n",
            "frontend/package.json": '{"name":"fixture","private":true}\n',
            "frontend/app.ts": "export const value = 1;\n",
        },
    )
    start(repo, "--scope", str(scope_file(repo, "*")), "--require-check", "tests")
    (repo / "app.py").write_text(
        "def add(a, b):\n    result = a + b\n    return result\n"
    )
    (repo / "frontend/app.ts").write_text("export const value = 2;\n")
    result = check(repo)
    assert result.returncode == 1, result.stdout + result.stderr
    assert "tests(python): PASS" in result.stdout
    js_verdict = next(
        line for line in result.stdout.splitlines() if line.startswith("tests(js")
    )
    assert ": NOT_RUN" in js_verdict
    assert "required-checks: FAIL" in result.stdout


def test_required_tests_reject_zero_collected_tests(tmp_path: Path) -> None:
    repo = fixture_repo(
        tmp_path,
        {
            "app.py": "def add(a, b):\n    return a + b\n",
            "test_app.py": "# no tests yet\n",
        },
    )
    start(repo, "--scope", str(scope_file(repo, "*")), "--require-check", "tests")
    (repo / "app.py").write_text("def add(a, b):\n    return a + b + 1\n")
    assert check(repo).returncode == 1


def test_required_tests_run_against_current_code(tmp_path: Path) -> None:
    repo = fixture_repo(
        tmp_path,
        {
            "app.py": "def add(a, b):\n    return a + b\n",
            "test_app.py": "from app import add\n\ndef test_add():\n    assert add(2, 3) == 5\n",
        },
    )
    start(repo, "--scope", str(scope_file(repo, "*")), "--require-check", "tests")
    (repo / "app.py").write_text("def add(a, b):\n    return a + b + 1\n")
    assert check(repo).returncode == 1
    (repo / "app.py").write_text(
        "def add(a, b):\n    result = a + b\n    return result\n"
    )
    result = check(repo)
    assert result.returncode == 0, result.stdout + result.stderr


def test_required_go_tests_reject_no_test_files(tmp_path: Path) -> None:
    repo = fixture_repo(
        tmp_path,
        {
            "go.mod": "module example.com/fixture\n\ngo 1.24\n",
            "calc.go": "package fixture\n\n// Add adds two integers.\nfunc Add(a, b int) int { return a + b }\n",
        },
    )
    start(repo, "--scope", str(scope_file(repo, "*")), "--require-check", "tests")
    (repo / "calc.go").write_text(
        "package fixture\n\n// Add adds two integers.\nfunc Add(a, b int) int { return a + b + 1 }\n"
    )
    result = check(repo)
    assert result.returncode == 1, result.stdout + result.stderr


def test_missing_pytest_module_is_not_assertion_evidence(tmp_path: Path) -> None:
    repo = fixture_repo(
        tmp_path / "repo", {"test_app.py": "def test_add():\n    assert 2 + 3 == 5\n"}
    )
    start(repo)
    runner = tmp_path / "runner/python3"
    runner.parent.mkdir()
    runner.write_text(
        "#!/bin/sh\nprintf '%s\\n' 'python3: No module named pytest' >&2\nexit 1\n"
    )
    runner.chmod(0o755)
    result = run(
        repo,
        "bash",
        str(GATE),
        "red",
        "--task",
        "intent",
        "--",
        str(runner),
        "-m",
        "pytest",
        "test_app.py",
    )
    assert result.returncode == 0, result.stdout + result.stderr
    records = list((repo / ".arc/artifacts/intent/red").glob("*.json"))
    assert records and json.loads(records[0].read_text())["kind"] == "build"
    assert check(repo, "--require-red").returncode == 1


def test_runtime_exception_is_preserved_without_becoming_assertion_evidence(
    tmp_path: Path,
) -> None:
    repo = fixture_repo(tmp_path, {"README.md": "# fixture\n"})
    start(repo, "--scope", str(scope_file(repo, "*")))
    (repo / "test_upstream.py").write_text(
        'def test_upstream():\n    raise ConnectionError("upstream unavailable")\n'
    )
    result = run(
        repo,
        "bash",
        str(GATE),
        "red",
        "--task",
        "intent",
        "--",
        "pytest",
        "-q",
        "test_upstream.py",
    )
    assert result.returncode == 0, result.stdout + result.stderr
    records = list((repo / ".arc/artifacts/intent/red").glob("*.json"))
    assert records and json.loads(records[0].read_text())["kind"] == "runtime"
    assert check(repo, "--require-red").returncode == 1


@pytest.mark.skipif(sys.platform != "darwin", reason="macOS Rust boundary")
def test_local_rust_compilation_checks_do_not_launch_cargo(
    tmp_path: Path, monkeypatch
) -> None:
    repo = fixture_repo(
        tmp_path / "repo",
        {
            "Cargo.toml": '[package]\nname="fixture"\nversion="0.1.0"\nedition="2021"\n',
            "src/lib.rs": "pub fn value() -> i32 { 1 }\n",
        },
    )
    start(repo, "--scope", str(scope_file(repo, "*")), "--require-check", "tests")
    marker = tmp_path / "cargo-ran"
    runner = tmp_path / "bin/cargo"
    runner.parent.mkdir()
    runner.write_text(
        '#!/bin/sh\ncase "$1" in fmt) exit 0;; esac\n'
        "printf ran > '" + str(marker) + "'\nexit 0\n"
    )
    runner.chmod(0o755)
    monkeypatch.setenv("PATH", str(runner.parent) + os.pathsep + os.environ["PATH"])
    (repo / "src/lib.rs").write_text("pub fn value() -> i32 { 2 }\n")
    assert check(repo).returncode == 1
    direct = run(
        repo, "bash", str(GATE), "red", "--task", "intent", "--", "cargo", "test"
    )
    assert direct.returncode != 0
    wrapped = run(
        repo,
        "bash",
        str(GATE),
        "red",
        "--task",
        "intent",
        "--",
        "env",
        "ARC_FIXTURE=1",
        "cargo",
        "test",
    )
    assert wrapped.returncode != 0
    assert not marker.exists()


def sync_fixture(tmp_path: Path, monkeypatch: pytest.MonkeyPatch):
    home = tmp_path / "home"
    home.mkdir()
    monkeypatch.setenv("HOME", str(home))
    spec = importlib.util.spec_from_file_location(
        "fixture_sync", ROOT / "scripts/sync_engine.py"
    )
    assert spec and spec.loader
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    monkeypatch.setattr(module, "check_all", lambda root, profiles: 0)
    monkeypatch.setattr(module, "discover_linked_roots", lambda pool, excluded: [])
    source = tmp_path / "source"
    (source / "skills/_shared").mkdir(parents=True)
    (source / "skills/_shared/contract.md").write_text("# Keep existing user content\n")
    (source / "skills/arc-code").mkdir()
    (source / "skills/arc-code/SKILL.md").write_text(
        '---\nname: arc-code\nmetadata:\n  version: 1.0.0\ndescription: "fixture"\n---\n'
    )
    (source / "scripts").mkdir()
    (source / "scripts/arc-wave.py").write_text("# fixture\n")
    pool = home / ".agents/skills"
    codex = home / ".codex/skills"
    grok = home / ".grok/skills"
    for path in (pool, codex, grok):
        path.mkdir(parents=True)
    profiles = {
        "source_root": str(pool),
        "skills": ["arc-code"],
        "allowed_external": [],
        "hosts": {
            "codex": {"root": str(codex), "mode": "symlink"},
            "grok": {"root": str(grok), "mode": "inline_bundle"},
        },
    }
    return module, source, profiles, home, pool, codex, grok


def backup_contents(home: Path) -> list[str]:
    return [
        path.read_text()
        for path in (home / ".agents").glob("skills-backup-*/**/keep.txt")
        if path.is_file()
    ]


def test_same_named_backups_preserve_every_original(
    tmp_path: Path, monkeypatch
) -> None:
    module, source, profiles, home, pool, codex, _ = sync_fixture(tmp_path, monkeypatch)
    for directory, text in (
        (pool / "_shared", "pool data"),
        (codex / "_shared", "host data"),
    ):
        directory.mkdir()
        (directory / "keep.txt").write_text(text)
    module.sync_all(source, profiles, False)
    assert sorted(backup_contents(home)) == ["host data", "pool data"]


def test_replaced_plain_file_is_backed_up(tmp_path: Path, monkeypatch) -> None:
    module, source, profiles, home, pool, _, _ = sync_fixture(tmp_path, monkeypatch)
    (pool / "arc-code").write_text("user's local settings")
    module.sync_all(source, profiles, False)
    originals = list((home / ".agents").glob("skills-backup-*/**/arc-code*"))
    assert any(
        path.is_file() and path.read_text() == "user's local settings"
        for path in originals
    )


def test_grok_inline_update_preserves_local_files(tmp_path: Path, monkeypatch) -> None:
    module, source, profiles, home, _, _, grok = sync_fixture(tmp_path, monkeypatch)
    old = grok / "arc-code"
    old.mkdir()
    (old / "keep.txt").write_text("local additions")
    module.sync_all(source, profiles, False)
    assert backup_contents(home) == ["local additions"]
    assert (grok / "arc-code/SKILL.md").is_file()


def test_dangling_links_with_same_name_are_not_overwritten(
    tmp_path: Path, monkeypatch
) -> None:
    module, source, profiles, home, pool, codex, _ = sync_fixture(tmp_path, monkeypatch)
    (pool / "_shared").symlink_to("missing-pool")
    (codex / "_shared").symlink_to("missing-host")
    module.sync_all(source, profiles, False)
    saved = [
        path.readlink().as_posix()
        for path in (home / ".agents").glob("skills-backup-*/**/_shared*")
        if path.is_symlink()
    ]
    assert sorted(saved) == ["missing-host", "missing-pool"]


def test_unconfigured_host_is_not_revived(tmp_path: Path, monkeypatch) -> None:
    module, source, profiles, home, pool, _, _ = sync_fixture(tmp_path, monkeypatch)
    extra = home / ".retired-agent/skills"
    extra.mkdir(parents=True)
    (extra / "_shared").symlink_to(pool / "_shared")
    monkeypatch.setattr(module, "discover_linked_roots", lambda pool, excluded: [extra])
    module.sync_all(source, profiles, False)
    assert not (extra / "arc-code").exists()


def test_standalone_external_skill_survives_normal_sync(
    tmp_path: Path, monkeypatch
) -> None:
    module, source, profiles, _, _, codex, _ = sync_fixture(tmp_path, monkeypatch)
    profiles["allowed_external"] = ["agent-browser"]
    local = codex / "agent-browser"
    local.mkdir()
    (local / "SKILL.md").write_text("standalone user skill")
    module.sync_all(source, profiles, False)
    assert (local / "SKILL.md").read_text() == "standalone user skill"


def test_external_allowlist_does_not_replace_a_host_own_install(
    tmp_path: Path, monkeypatch
) -> None:
    module, source, profiles, _, pool, codex, grok = sync_fixture(tmp_path, monkeypatch)
    profiles["allowed_external"] = ["agent-browser"]
    shared = pool / "agent-browser"
    shared.mkdir()
    (shared / "SKILL.md").write_text("pool version")
    for host in (codex, grok):
        local = host / "agent-browser"
        local.mkdir()
        (local / "SKILL.md").write_text("host own version")
        (local / "keep.txt").write_text("host settings")
    module.sync_all(source, profiles, False)
    for host in (codex, grok):
        assert (host / "agent-browser/SKILL.md").read_text() == "host own version"
        assert (host / "agent-browser/keep.txt").read_text() == "host settings"


@pytest.mark.parametrize("missing_pool", [False, True])
def test_missing_declared_installed_host_cannot_pass_validation(
    tmp_path: Path, monkeypatch, missing_pool: bool
) -> None:
    module, _, profiles, home, _, _, _ = sync_fixture(tmp_path, monkeypatch)
    spec = importlib.util.spec_from_file_location(
        "check_sync", ROOT / "scripts/sync_engine.py"
    )
    assert spec and spec.loader
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    profiles["skills"] = [
        "arc-plan",
        "arc-code",
        "arc-verify",
        "arc-audit",
        "check",
        "lazycat",
    ]
    profiles["hosts"] = {
        "codex": {"root": str(home / ".missing/skills"), "mode": "symlink"}
    }
    if missing_pool:
        profiles["source_root"] = str(home / ".missing-pool/skills")
    monkeypatch.setattr(
        module, "installed_hosts", lambda profiles: list(profiles["hosts"].items())
    )
    assert module.check_all(ROOT, profiles) == 1


def test_skill_validator_rejects_invalid_yaml_description(
    tmp_path: Path, monkeypatch
) -> None:
    _, source, profiles, _, _, _, _ = sync_fixture(tmp_path, monkeypatch)
    spec = importlib.util.spec_from_file_location(
        "validate_sync", ROOT / "scripts/sync_engine.py"
    )
    assert spec and spec.loader
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    module.shutil.copytree(ROOT / "skills", source / "skills", dirs_exist_ok=True)
    profiles["skills"] = [
        "arc-plan",
        "arc-code",
        "arc-verify",
        "arc-audit",
        "check",
        "lazycat",
    ]
    profiles["hosts"] = {}
    monkeypatch.setattr(module, "MANAGED_SCRIPTS", ())
    assert module.check_all(source, profiles) == 0
    skill = source / "skills/arc-code/SKILL.md"
    lines = skill.read_text().splitlines()
    lines = [
        "description: invalid: unquoted colon"
        if line.startswith("description:")
        else line
        for line in lines
    ]
    skill.write_text("\n".join(lines) + "\n")
    assert module.check_all(source, profiles) == 1


def test_concurrent_backup_collision_preserves_both_files_and_refuses_success(
    tmp_path: Path, monkeypatch
) -> None:
    module, source, profiles, _, pool, _, _ = sync_fixture(tmp_path, monkeypatch)
    original = pool / "arc-code"
    original.write_text("original local skill")
    collision = []
    real_move, real_run = module.shutil.move, module.subprocess.run

    def inject(src, dst):
        if Path(src) == original:
            target = Path(dst)
            target.write_text("concurrent older backup")
            collision.append(target)

    def move(src, dst, *args, **kwargs):
        inject(src, dst)
        return real_move(src, dst, *args, **kwargs)

    def command(args, *pargs, **kwargs):
        if Path(args[0]).name == "mv":
            inject(args[-2], args[-1])
        return real_run(args, *pargs, **kwargs)

    monkeypatch.setattr(module.shutil, "move", move)
    monkeypatch.setattr(module.subprocess, "run", command)
    with pytest.raises(FileExistsError):
        module.sync_all(source, profiles, False)
    assert original.read_text() == "original local skill"
    assert collision and collision[0].read_text() == "concurrent older backup"


@pytest.mark.parametrize("target_kind", ["directory", "directory-link"])
def test_concurrent_backup_directory_or_link_cannot_succeed(
    tmp_path: Path, monkeypatch, capsys, target_kind: str
) -> None:
    module, source, profiles, home, pool, _, _ = sync_fixture(tmp_path, monkeypatch)
    original = pool / "arc-code"
    original.write_text("original local skill")
    outside = home / "user-directory"
    outside.mkdir()
    (outside / "keep.txt").write_text("unrelated content")
    real_move, real_run = module.shutil.move, module.subprocess.run
    collision = []

    def inject(src, dst):
        if Path(src) != original:
            return
        target = Path(dst)
        if target_kind == "directory":
            target.mkdir()
            (target / "keep.txt").write_text("older backup")
        else:
            target.symlink_to(outside, target_is_directory=True)
        collision.append(target)

    def move(src, dst, *args, **kwargs):
        inject(src, dst)
        return real_move(src, dst, *args, **kwargs)

    def command(args, *pargs, **kwargs):
        if Path(args[0]).name == "mv":
            inject(args[-2], args[-1])
        return real_run(args, *pargs, **kwargs)

    monkeypatch.setattr(module.shutil, "move", move)
    monkeypatch.setattr(module.subprocess, "run", command)
    with pytest.raises(FileExistsError):
        module.sync_all(source, profiles, False)
    assert (outside / "keep.txt").read_text() == "unrelated content"
    assert not (outside / "arc-code").exists()
    recovery = original if original.exists() else collision[0] / "arc-code"
    assert recovery.read_text() == "original local skill"
    assert str(recovery) in capsys.readouterr().out


def test_inline_failure_reports_the_actual_recovery_directory(
    tmp_path: Path, monkeypatch, capsys
) -> None:
    module, source, profiles, home, _, _, grok = sync_fixture(tmp_path, monkeypatch)
    old = grok / "arc-code"
    old.mkdir()
    (old / "keep.txt").write_text("recoverable settings")
    real_write = Path.write_text

    def write(path, *args, **kwargs):
        if path == grok / "arc-code/SKILL.md":
            raise PermissionError("simulated write failure")
        return real_write(path, *args, **kwargs)

    monkeypatch.setattr(Path, "write_text", write)
    with pytest.raises(PermissionError):
        module.sync_all(source, profiles, False)
    saved = next((home / ".agents").glob("skills-backup-*/**/keep.txt"))
    assert saved.read_text() == "recoverable settings"
    assert str(saved.parent) in capsys.readouterr().out


def test_first_sync_with_custom_pool_creates_the_backup_parent(
    tmp_path: Path, monkeypatch
) -> None:
    module, source, profiles, home, pool, _, _ = sync_fixture(tmp_path, monkeypatch)
    pool.rmdir()
    pool.parent.rmdir()
    profiles["source_root"] = str(home / "custom-managed/skills")
    result = module.sync_all(source, profiles, False)
    assert result == 0
    assert (home / "custom-managed/skills/arc-code/SKILL.md").is_file()


def test_explicit_prune_archives_unlisted_content(tmp_path: Path, monkeypatch) -> None:
    module, source, profiles, home, pool, _, _ = sync_fixture(tmp_path, monkeypatch)
    extra = pool / "user-extra"
    extra.mkdir()
    (extra / "keep.txt").write_text("retired with authorization")
    module.sync_all(source, profiles, True)
    assert not extra.exists()
    assert backup_contents(home) == ["retired with authorization"]


def test_failed_inline_write_and_rerun_keep_the_original(
    tmp_path: Path, monkeypatch
) -> None:
    module, source, profiles, home, _, _, grok = sync_fixture(tmp_path, monkeypatch)
    old = grok / "arc-code"
    old.mkdir()
    (old / "keep.txt").write_text("must survive failure")
    original_write = Path.write_text

    def fail_inline(path: Path, *args, **kwargs):
        if path == grok / "arc-code/SKILL.md":
            raise PermissionError("simulated write failure")
        return original_write(path, *args, **kwargs)

    with monkeypatch.context() as failure:
        failure.setattr(Path, "write_text", fail_inline)
        with pytest.raises(PermissionError):
            module.sync_all(source, profiles, False)
    assert "must survive failure" in backup_contents(home)
    module.sync_all(source, profiles, False)
    assert "must survive failure" in backup_contents(home)
    assert (grok / "arc-code/SKILL.md").is_file()


def test_forbid_pattern_blocks_leftover_wrapper_in_scope_until_migrated(
    tmp_path: Path,
) -> None:
    repo = fixture_repo(
        tmp_path,
        {
            "ui/header.tsx": "export const Header = () => <LibHeader />;\n",
            "ui/keyboard.tsx": "export const Keyboard = () => <PrivateKeyboard />;\n",
            "README.md": "docs\n",
        },
    )
    scope = scope_file(repo, "ui/")
    start(
        repo,
        "--scope",
        str(scope),
        "--forbid-pattern",
        "PrivateKeyboard",
    )
    # Editing only header.tsx leaves untouched ui/keyboard.tsx matching the forbidden wrapper.
    (repo / "ui/header.tsx").write_text(
        "export const Header = () => <LibHeader title='ok' />;\n"
    )
    blocked = check(repo, "--require-check", "forbid-patterns")
    assert blocked.returncode == 1, blocked.stdout + blocked.stderr
    assert "forbid-patterns: FAIL" in blocked.stdout
    assert "ui/keyboard.tsx:1" in blocked.stdout

    # Once migrated to the designated UI library component, the frozen forbid check passes.
    (repo / "ui/keyboard.tsx").write_text(
        "export const Keyboard = () => <LibKeyboard />;\n"
    )
    passed = check(repo, "--require-check", "forbid-patterns")
    assert passed.returncode == 0, passed.stdout + passed.stderr
    assert "forbid-patterns: PASS" in passed.stdout


def test_delivery_ceiling_blocks_unapproved_pr_merge_or_push(tmp_path: Path) -> None:
    repo = fixture_repo(tmp_path, {"README.md": "baseline\n"})
    scope = scope_file(repo, "README.md")
    res_start = run(
        repo,
        "bash",
        str(GATE),
        "start",
        "--task",
        "pr-task",
        "--scope",
        str(scope),
        "--delivery-ceiling",
        "pr_open",
    )
    assert res_start.returncode == 0, res_start.stdout + res_start.stderr
    (repo / "README.md").write_text("ready for PR review\n")

    push_summary = str(ROOT / "skills/check/scripts/push_summary.py")
    allowed = run(
        repo,
        sys.executable,
        push_summary,
        "--repo",
        str(repo),
        "--worktree",
        "--task",
        "pr-task",
        "--require-stage",
        "pr_open",
    )
    assert allowed.returncode == 0, allowed.stdout + allowed.stderr
    assert "Delivery Ceiling" in allowed.stdout
    assert "`pr_open`" in allowed.stdout

    blocked = run(
        repo,
        sys.executable,
        push_summary,
        "--repo",
        str(repo),
        "--worktree",
        "--task",
        "pr-task",
        "--require-stage",
        "pr_merge",
    )
    assert blocked.returncode == 1, blocked.stdout + blocked.stderr
    assert "BLOCKED" in blocked.stderr
    assert "pr_open" in blocked.stderr


def test_handoff_accepts_at_scope_file_matching_gate_syntax(tmp_path: Path) -> None:
    repo = fixture_repo(tmp_path, {"a.py": "x = 1\n", "b.py": "y = 2\n"})
    (repo / "a.py").write_text("x = 2\n")
    (repo / "b.py").write_text("y = 3\n")
    sf = repo / ".arc/scope.txt"
    sf.parent.mkdir(parents=True, exist_ok=True)
    sf.write_text("# declared scope\n./a.py # inline comment\n\n")

    arc_wave = str(ROOT / "scripts/arc-wave.py")
    res = run(
        repo,
        sys.executable,
        arc_wave,
        "handoff",
        "--task",
        "t1",
        "--agent",
        "agy",
        "--scope",
        "@.arc/scope.txt",
    )
    assert res.returncode == 0, res.stdout + res.stderr
    packet = json.loads(res.stdout)["packet"]
    assert packet["write_scope"] == ["a.py"]
    assert set(packet["dirty_files"]) == {"a.py", "b.py"}

    status = run(repo, sys.executable, arc_wave, "status")
    assert status.returncode == 0, status.stdout + status.stderr
    assert "Peer-WIP:" in status.stdout
    assert "1 uncommitted path(s)" in status.stdout


def test_workspace_scoped_skill_is_archived_from_global_and_mounted_in_workspace(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    _, source, profiles, home, pool, codex, grok = sync_fixture(tmp_path, monkeypatch)
    spec = importlib.util.spec_from_file_location(
        "workspace_sync", ROOT / "scripts/sync_engine.py"
    )
    assert spec and spec.loader
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)

    monkeypatch.setattr(module, "MANAGED_SCRIPTS", ())
    monkeypatch.setattr(module, "discover_linked_roots", lambda pool_dir, excluded: [])

    for doc in module.SHARED_DOCS:
        doc_path = source / "skills/_shared" / doc
        if not doc_path.exists():
            doc_path.write_text(f"# {doc}\n", encoding="utf-8")

    (source / "skills/arc-code/agents").mkdir(parents=True, exist_ok=True)
    (source / "skills/arc-code/agents/openai.yaml").write_text(
        'display_name: "Arc Code"\n'
        'short_description: "Implement features, repairs, refactors, and gated UI code."\n',
        encoding="utf-8",
    )

    lazycat_src = source / "skills/lazycat"
    (lazycat_src / "agents").mkdir(parents=True, exist_ok=True)
    (lazycat_src / "references").mkdir(parents=True, exist_ok=True)
    (lazycat_src / "SKILL.md").write_text(
        "---\n"
        "name: lazycat\n"
        "metadata:\n"
        "  version: 2.3.0\n"
        'description: "Lazycat fixture"\n'
        "---\n\n"
        "Read `../_shared/contract.md` and `references/cheatsheet.md`.\n",
        encoding="utf-8",
    )
    (lazycat_src / "agents/openai.yaml").write_text(
        'display_name: "Lazycat Microserver"\n'
        'short_description: "Lazycat intake, porting, copy-image, and LPK release gates."\n',
        encoding="utf-8",
    )
    (lazycat_src / "references/cheatsheet.md").write_text(
        "# Lazycat cheatsheet\n", encoding="utf-8"
    )

    claude = home / ".claude/skills"
    cursor = home / ".cursor/skills"
    gemini = home / ".gemini/config/skills"
    lazycat_ws = home / "Documents/Code/Lazycat"
    for directory in (claude, cursor, gemini, lazycat_ws):
        directory.mkdir(parents=True, exist_ok=True)

    (pool / "lazycat").symlink_to(lazycat_src)
    (codex / "lazycat").symlink_to(pool / "lazycat")
    (grok / "lazycat").mkdir()
    (grok / "lazycat/keep.txt").write_text("global grok local file", encoding="utf-8")

    profiles["skills"] = ["arc-code"]
    profiles["workspace_skills"] = {"lazycat": [str(lazycat_ws)]}
    profiles["hosts"] = {
        "claude": {"root": str(claude), "mode": "symlink"},
        "codex": {"root": str(codex), "mode": "symlink"},
        "cursor": {"root": str(cursor), "mode": "symlink"},
        "gemini": {"root": str(gemini), "mode": "symlink"},
        "grok": {"root": str(grok), "mode": "inline_bundle"},
    }
    monkeypatch.setattr(
        module, "installed_hosts", lambda prof: list(prof["hosts"].items())
    )

    assert module.sync_all(source, profiles, False) == 0

    for global_root in (pool, claude, codex, cursor, gemini, grok):
        entry = global_root / "lazycat"
        assert not entry.exists() and not entry.is_symlink(), f"still global: {entry}"
    assert "global grok local file" in backup_contents(home)

    for rel_root in (
        ".agents/skills",
        ".claude/skills",
        ".cursor/skills",
        ".grok/skills",
    ):
        ws_root = lazycat_ws / rel_root
        assert (ws_root / "lazycat/SKILL.md").is_file()
        assert (ws_root / "_shared/contract.md").is_file()
        assert (ws_root / "lazycat/references/cheatsheet.md").is_file()

    grok_ws_skill = (lazycat_ws / ".grok/skills/lazycat/SKILL.md").read_text(
        encoding="utf-8"
    )
    assert "# Keep existing user content" in grok_ws_skill

    assert module.check_all(source, profiles) == 0

    (codex / "lazycat").symlink_to(lazycat_src)
    assert module.check_all(source, profiles) == 1


def test_catalog_skills_demoted_from_global_and_hot_shared_docs_stay_lean(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    _, source, profiles, home, pool, codex, grok = sync_fixture(tmp_path, monkeypatch)
    spec = importlib.util.spec_from_file_location(
        "catalog_sync", ROOT / "scripts/sync_engine.py"
    )
    assert spec and spec.loader
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)

    monkeypatch.setattr(module, "MANAGED_SCRIPTS", ())
    monkeypatch.setattr(module, "discover_linked_roots", lambda pool_dir, excluded: [])

    for doc in module.SHARED_DOCS:
        doc_path = source / "skills/_shared" / doc
        if not doc_path.exists():
            doc_path.write_text(f"# {doc}\n", encoding="utf-8")

    (source / "skills/arc-code/agents").mkdir(parents=True, exist_ok=True)
    (source / "skills/arc-code/agents/openai.yaml").write_text(
        'display_name: "Arc Code"\n'
        'short_description: "Implement features, repairs, refactors, and gated UI code."\n',
        encoding="utf-8",
    )

    ext_lanhu = tmp_path / "ext/lanhu-design"
    ext_lanhu.mkdir(parents=True)
    (ext_lanhu / "SKILL.md").write_text(
        '---\nname: lanhu-design\ndescription: "Lanhu fixture"\n---\n',
        encoding="utf-8",
    )

    for ext_name in ("rex", "apple-design"):
        ext_dir = pool / ext_name
        ext_dir.mkdir(parents=True, exist_ok=True)
        (ext_dir / "SKILL.md").write_text(
            f'---\nname: {ext_name}\ndescription: "{ext_name} fixture"\n---\n',
            encoding="utf-8",
        )

    (pool / "lanhu-design").symlink_to(ext_lanhu)
    (codex / "lanhu-design").symlink_to(pool / "lanhu-design")
    (grok / "lanhu-design").mkdir()
    (grok / "lanhu-design/keep.txt").write_text(
        "global lanhu local file", encoding="utf-8"
    )

    catalog_root = home / ".agents/catalog"
    profiles["skills"] = ["arc-code"]
    profiles["allowed_external"] = ["rex", "apple-design"]
    profiles["catalog_root"] = str(catalog_root)
    profiles["catalog_skills"] = {"lanhu-design": str(ext_lanhu)}
    monkeypatch.setattr(
        module, "installed_hosts", lambda prof: list(prof["hosts"].items())
    )

    assert module.sync_all(source, profiles, False) == 0

    for global_root in (pool, codex, grok):
        entry = global_root / "lanhu-design"
        assert not entry.exists() and not entry.is_symlink(), f"still global: {entry}"
    assert "global lanhu local file" in backup_contents(home)
    assert (catalog_root / "lanhu-design/SKILL.md").is_file()

    for global_host in (codex, grok):
        assert (global_host / "rex/SKILL.md").is_file()
        assert (global_host / "apple-design/SKILL.md").is_file()

    assert module.check_all(source, profiles) == 0

    (codex / "lanhu-design").symlink_to(ext_lanhu)
    assert module.check_all(source, profiles) == 1

    contract_path = ROOT / "skills/_shared/contract.md"
    contract_text = contract_path.read_text(encoding="utf-8")
    assert contract_text.splitlines()[0] == "# Core Engineering Contract"
    assert len(contract_text.encode("utf-8")) <= 5800
    for heading in ("## 0.", "## 1.", "## 2.", "## 3.", "## 4."):
        assert heading in contract_text
    assert (ROOT / "skills/_shared/merge-and-deploy.md").is_file()

    go_path = ROOT / "skills/_shared/go-conventions.md"
    go_text = go_path.read_text(encoding="utf-8")
    assert len(go_text.encode("utf-8")) <= 5800
    for heading in ("## 0.", "## 1.", "## 2.", "## 3.", "## 4.", "## 5."):
        assert heading in go_text
    assert (ROOT / "skills/_shared/go-examples.md").is_file()
    assert (ROOT / "skills/_shared/host-env.md").is_file()
