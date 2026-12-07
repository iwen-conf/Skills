from __future__ import annotations

import json
import os
import sqlite3
import stat
import subprocess
import sys
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[1]
GATE_SCRIPT = REPO_ROOT / "skills" / "arc-code" / "scripts" / "gate.sh"
SYNC_ENGINE = REPO_ROOT / "scripts" / "sync_engine.py"
ARC_WAVE = REPO_ROOT / "scripts" / "arc-wave.py"
BUNDLE_SCRIPT = REPO_ROOT / "skills" / "arc-audit" / "scripts" / "acceptance_bundle.py"

VALID_PNG_BYTES = (
    b"\x89PNG\r\n\x1a\n"
    b"\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00\x90wS\xde"
    b"\x00\x00\x00\x0cIDATx\x9cc```\x00\x00\x00\x04\x00\x01\xf6\x178U"
    b"\x00\x00\x00\x00IEND\xaeB`\x82"
)


def _run(
    cmd: list[str],
    *,
    cwd: Path | None = None,
    env: dict[str, str] | None = None,
) -> subprocess.CompletedProcess[str]:
    merged_env = os.environ.copy()
    if env:
        merged_env.update(env)
    return subprocess.run(
        cmd,
        cwd=str(cwd) if cwd else None,
        env=merged_env,
        capture_output=True,
        text=True,
        check=False,
    )


def _init_git_repo(repo: Path) -> None:
    repo.mkdir(parents=True, exist_ok=True)
    assert _run(["git", "init", "-q", "-b", "main"], cwd=repo).returncode == 0
    assert _run(["git", "config", "user.name", "Test User"], cwd=repo).returncode == 0
    assert (
        _run(["git", "config", "user.email", "test@example.com"], cwd=repo).returncode
        == 0
    )


def test_gate_sh_enforces_red_first_and_rejects_go_weak_types(tmp_path: Path) -> None:
    repo = tmp_path / "go-gate-repo"
    _init_git_repo(repo)
    (repo / "go.mod").write_text(
        "module github.com/iwen-conf/demo\n\ngo 1.24\n",
        encoding="utf-8",
    )
    (repo / "calc.go").write_text(
        "package demo\n\n"
        "// Add 累加两个整数\n"
        "// 请求体: a, b\n"
        "// 响应体: int\n"
        "func Add(a int, b int) int {\n"
        "\t// 1. 先返回占位结果等待实现\n"
        "\treturn 0\n"
        "}\n",
        encoding="utf-8",
    )
    assert _run(["git", "add", "."], cwd=repo).returncode == 0
    assert _run(["git", "commit", "-q", "-m", "init"], cwd=repo).returncode == 0

    scope = repo / ".arc/fixture-scope.txt"
    scope.parent.mkdir(parents=True, exist_ok=True)
    scope.write_text("*\n")
    start = _run(
        [
            "bash",
            str(GATE_SCRIPT),
            "start",
            "--task",
            "tdd-demo",
            "--scope",
            str(scope),
            "--require-check",
            "tests",
        ],
        cwd=repo,
    )
    assert start.returncode == 0, start.stdout + start.stderr

    (repo / "calc_test.go").write_text(
        "package demo\n\n"
        'import "testing"\n\n'
        "// TestAdd 验证加法输出\n"
        "func TestAdd(t *testing.T) {\n"
        "\tif got := Add(2, 3); got != 5 {\n"
        '\t\tt.Fatalf("got %d want 5", got)\n'
        "\t}\n"
        "}\n",
        encoding="utf-8",
    )

    red = _run(
        [
            "bash",
            str(GATE_SCRIPT),
            "red",
            "--task",
            "tdd-demo",
            "--",
            "go",
            "test",
            "./...",
        ],
        cwd=repo,
    )
    assert red.returncode == 0, red.stdout + red.stderr

    still_red = _run(
        ["bash", str(GATE_SCRIPT), "check", "--task", "tdd-demo", "--require-red"],
        cwd=repo,
    )
    assert still_red.returncode == 1

    # Introduce forbidden Go weak type (`any`) in an iwen module repo -> gate must fail.
    (repo / "calc.go").write_text(
        "package demo\n\n"
        "// Add 累加两个整数\n"
        "// 请求体: a, b\n"
        "// 响应体: int\n"
        "func Add(a any, b int) int {\n"
        "\t// 1. 故意引入弱类型检查门禁拦截\n"
        "\treturn a.(int) + b\n"
        "}\n",
        encoding="utf-8",
    )
    weak_check = _run(
        ["bash", str(GATE_SCRIPT), "check", "--task", "tdd-demo", "--require-red"],
        cwd=repo,
    )
    assert weak_check.returncode == 1
    assert (
        "any" in (weak_check.stdout + weak_check.stderr).lower()
        or "weak" in (weak_check.stdout + weak_check.stderr).lower()
    )

    # Fix with strong types and proper Chinese comments -> gate --require-red must pass.
    (repo / "calc.go").write_text(
        "package demo\n\n"
        "// Add 累加两个整数\n"
        "// 请求体: a, b\n"
        "// 响应体: int\n"
        "func Add(a int, b int) int {\n"
        "\t// 1. 返回强类型求和结果\n"
        "\treturn a + b\n"
        "}\n",
        encoding="utf-8",
    )
    green = _run(
        ["bash", str(GATE_SCRIPT), "check", "--task", "tdd-demo", "--require-red"],
        cwd=repo,
    )
    assert green.returncode == 0, green.stdout + green.stderr


def test_sync_engine_links_hosts_builds_inline_bundle_and_prunes_extra(
    tmp_path: Path,
) -> None:
    fake_home = tmp_path / "home"
    pool_dir = fake_home / ".agents" / "skills"
    codex_dir = fake_home / ".codex" / "skills"
    grok_dir = fake_home / ".grok" / "skills"
    for d in (pool_dir, codex_dir, grok_dir):
        d.mkdir(parents=True, exist_ok=True)
    # Plant an unlisted stray skill that --prune-extra must archive cleanly.
    (pool_dir / "stray-skill").mkdir()
    (pool_dir / "stray-skill" / "SKILL.md").write_text("# stray\n", encoding="utf-8")

    profiles = {
        "source_root": "~/.agents/skills",
        "skills": [
            "arc-plan",
            "arc-code",
            "arc-verify",
            "arc-audit",
            "check",
            "lazycat",
        ],
        "external_targets": {},
        "allowed_external": [],
        "external_pins": {},
        "hosts": {
            "codex": {"root": "~/.codex/skills", "mode": "symlink"},
            "grok": {"root": "~/.grok/skills", "mode": "inline_bundle"},
        },
    }
    profiles_path = tmp_path / "profiles.json"
    profiles_path.write_text(json.dumps(profiles, indent=2), encoding="utf-8")

    env = {"HOME": str(fake_home)}
    sync_res = _run(
        [
            sys.executable,
            str(SYNC_ENGINE),
            "--root",
            str(REPO_ROOT),
            "--profiles",
            str(profiles_path),
            "--prune-extra",
        ],
        env=env,
    )
    assert sync_res.returncode == 0, sync_res.stdout + sync_res.stderr

    assert (codex_dir / "arc-verify").is_symlink()
    assert not (pool_dir / "stray-skill").exists()
    backups = list((fake_home / ".agents").glob("skills-backup-*"))
    assert backups and (backups[0] / "pool" / "stray-skill" / "SKILL.md").is_file()

    grok_verify = (grok_dir / "arc-verify" / "SKILL.md").read_text(encoding="utf-8")
    contract_first_line = (
        (REPO_ROOT / "skills" / "_shared" / "contract.md")
        .read_text(encoding="utf-8")
        .splitlines()[0]
    )
    assert "name: arc-verify" in grok_verify
    assert contract_first_line in grok_verify
    assert (grok_dir / "arc-verify" / "references").is_symlink()
    assert (fake_home / ".local" / "bin" / "arc-wave").is_symlink()

    chk_res = _run(
        [
            sys.executable,
            str(SYNC_ENGINE),
            "--root",
            str(REPO_ROOT),
            "--profiles",
            str(profiles_path),
            "--check",
        ],
        env=env,
    )
    assert chk_res.returncode == 0, chk_res.stdout + chk_res.stderr


def test_turso_testenv_arc_wave_and_acceptance_bundle_end_to_end(
    tmp_path: Path,
) -> None:
    arc_bin = tmp_path / "bin" / "arc"
    arc_bin.parent.mkdir(parents=True, exist_ok=True)
    build = _run(
        ["go", "-C", str(REPO_ROOT / "tools" / "arc"), "build", "-o", str(arc_bin), "."]
    )
    assert build.returncode == 0, build.stdout + build.stderr

    repo = tmp_path / "demo-app"
    _init_git_repo(repo)
    (repo / "README.md").write_text("# Demo App\n", encoding="utf-8")
    assert _run(["git", "add", "README.md"], cwd=repo).returncode == 0
    assert _run(["git", "commit", "-q", "-m", "init"], cwd=repo).returncode == 0

    # Create a real non-empty TursoDB/SQLite baseline database file.
    app_db = repo / "data" / "app.db"
    app_db.parent.mkdir(parents=True, exist_ok=True)
    conn = sqlite3.connect(str(app_db))
    conn.execute("CREATE TABLE users(id TEXT PRIMARY KEY, email TEXT NOT NULL)")
    conn.execute("CREATE TABLE orders(id TEXT PRIMARY KEY, owner TEXT NOT NULL)")
    conn.execute("INSERT INTO users(id, email) VALUES('u-1', 'buyer@example.com')")
    conn.execute("INSERT INTO orders(id, owner) VALUES('ord-1001', 'buyer')")
    conn.commit()
    conn.close()

    init_env = _run(
        [
            str(arc_bin),
            "testenv",
            "init",
            "--repo",
            str(repo),
            "--env",
            "local",
            "--url",
            "http://127.0.0.1:4173",
            "--db-engine",
            "turso",
            "--db-path",
            "data/app.db",
            "--require-table",
            "users,orders",
        ]
    )
    assert init_env.returncode == 0, init_env.stdout + init_env.stderr
    env_payload = json.loads(init_env.stdout)
    assert env_payload["db_engine"] == "turso"
    assert env_payload["db_health"]["integrity_ok"] is True

    # Ensure .arc/ metadata is excluded from git status cleanly.
    git_status = _run(["git", "status", "--short"], cwd=repo)
    assert ".arc/" not in git_status.stdout

    secret_pwd = "SuperSecret!Pass2026"
    actor_res = _run(
        [
            str(arc_bin),
            "testenv",
            "actor",
            "set",
            "--repo",
            str(repo),
            "--env",
            "local",
            "--id",
            "buyer",
            "--role",
            "buyer",
            "--account",
            "buyer@example.com",
            "--password",
            secret_pwd,
            "--login-url",
            "/api/login",
        ]
    )
    assert actor_res.returncode == 0, actor_res.stdout + actor_res.stderr

    cred_file = repo / ".arc" / "test-credentials.local.json"
    assert cred_file.is_file()
    assert stat.S_IMODE(cred_file.stat().st_mode) == 0o600
    assert secret_pwd not in (repo / ".arc" / "arc.db").read_bytes().decode(
        "latin-1", errors="ignore"
    )

    seed_res = _run(
        [
            str(arc_bin),
            "testenv",
            "seed",
            "set",
            "--repo",
            str(repo),
            "--env",
            "local",
            "--key",
            "demo_order",
            "--kind",
            "order",
            "--entity-id",
            "ord-1001",
            "--owner",
            "buyer",
        ]
    )
    assert seed_res.returncode == 0, seed_res.stdout + seed_res.stderr

    # Verify arc-wave status & handoff propagate testenv context without leaking secrets.
    wave_status = _run([sys.executable, str(ARC_WAVE), "status"], cwd=repo)
    assert wave_status.returncode == 0, wave_status.stdout + wave_status.stderr
    assert "TestEnv: local" in wave_status.stdout
    assert "engine=turso" in wave_status.stdout
    assert "actors=1/1 ready" in wave_status.stdout
    assert "seeds=1" in wave_status.stdout
    assert secret_pwd not in wave_status.stdout

    task_res = _run(
        [
            str(arc_bin),
            "task",
            "create",
            "--repo",
            str(repo),
            "--title",
            "Checkout verification",
        ]
    )
    assert task_res.returncode == 0, task_res.stdout + task_res.stderr
    task_id = json.loads(task_res.stdout)["id"]

    handoff_res = _run(
        [
            sys.executable,
            str(ARC_WAVE),
            "handoff",
            "--task",
            task_id,
            "--agent",
            "codex",
            "--note",
            "reuse seeded buyer account",
        ],
        cwd=repo,
    )
    assert handoff_res.returncode == 0, handoff_res.stdout + handoff_res.stderr
    handoff_doc = json.loads(
        (repo / ".arc" / "handoff" / f"{task_id}.json").read_text(encoding="utf-8")
    )
    assert handoff_doc["test_context"]["actors"][0]["actor_id"] == "buyer"
    assert handoff_doc["test_context"]["actors"][0]["credential_ready"] is True
    assert handoff_doc["test_context"]["seeds"][0]["entity_key"] == "demo_order"
    assert secret_pwd not in json.dumps(handoff_doc)

    # Verify acceptance_bundle inherits registered context and enforces reuse confirmation.
    b_init = _run(
        [
            sys.executable,
            str(BUNDLE_SCRIPT),
            "init",
            "--repo",
            str(repo),
            "--task-slug",
            "checkout-reuse",
            "--surface",
            "web",
            "--json",
        ]
    )
    assert b_init.returncode == 0, b_init.stdout + b_init.stderr
    bundle_dir = repo / ".arc" / "artifacts" / "checkout-reuse" / "acceptance"
    meta = json.loads((bundle_dir / "session-meta.json").read_text(encoding="utf-8"))
    assert meta["has_registered_test_context"] is True
    assert meta["registered_actors"][0]["account"] == "buyer@example.com"

    report_path = bundle_dir / "acceptance-report.md"
    scaffold_md = report_path.read_text(encoding="utf-8")
    assert "buyer@example.com" in scaffold_md
    assert "ord-1001" in scaffold_md

    for shot in ("01-happy-path.png", "02-after-reload.png"):
        (bundle_dir / "screenshots" / shot).write_bytes(VALID_PNG_BYTES)
    (bundle_dir / "logs" / "browser-console-network.log").write_text(
        "console_errors=0 network_4xx_5xx=0\n",
        encoding="utf-8",
    )

    def _build_report(reuse_val: str) -> str:
        return (
            "# Live Acceptance Report — checkout-reuse\n\n"
            "- Task Slug: `checkout-reuse`\n"
            "- Surface: `web`\n"
            "- Repair Mode: `readonly`\n"
            "- OVERALL_VERDICT: `PASS`\n"
            "- Process Cleanup: `CLEAN`\n"
            f"- Test Account & Seed Reuse: `{reuse_val}`\n\n"
            "## Acceptance Matrix\n\n"
            "| 业务场景 / 验收项 | 结果 | 实际观测结果 | 截图/日志证据路径 |\n"
            "| --- | --- | --- | --- |\n"
            "| Core Journey | PASS | Buyer logged in | `screenshots/01-happy-path.png` |\n"
            "| Reload Persistence (F5) | PASS | Order ord-1001 persisted | `screenshots/02-after-reload.png` |\n"
            "| Boundary & Rapid-Click | PASS | Guarded | `logs/browser-console-network.log` |\n"
            "| Console & Network | PASS | Zero errors | `logs/browser-console-network.log` |\n"
        )

    # PENDING reuse must fail when registered actors/seeds exist.
    report_path.write_text(_build_report("PENDING"), encoding="utf-8")
    chk_fail = _run(
        [
            sys.executable,
            str(BUNDLE_SCRIPT),
            "check",
            "--repo",
            str(repo),
            "--task-slug",
            "checkout-reuse",
            "--json",
        ]
    )
    assert chk_fail.returncode == 1
    assert "Test Account & Seed Reuse" in chk_fail.stdout

    # Confirming REUSED_REGISTERED must pass cleanly.
    report_path.write_text(_build_report("REUSED_REGISTERED"), encoding="utf-8")
    chk_ok = _run(
        [
            sys.executable,
            str(BUNDLE_SCRIPT),
            "check",
            "--repo",
            str(repo),
            "--task-slug",
            "checkout-reuse",
            "--json",
        ]
    )
    assert chk_ok.returncode == 0, chk_ok.stdout + chk_ok.stderr
    assert json.loads(chk_ok.stdout)["ok"] is True
