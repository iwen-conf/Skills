from __future__ import annotations

import json
import os
import subprocess
import sys
import time
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[1]
BUNDLE_SCRIPT = REPO_ROOT / "skills" / "arc-audit" / "scripts" / "acceptance_bundle.py"

# Minimal valid PNG header + IHDR/IDAT payload (>= 64 bytes) for anti-fake magic-byte checks.
VALID_PNG_BYTES = (
    b"\x89PNG\r\n\x1a\n"
    b"\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00\x90wS\xde"
    b"\x00\x00\x00\x0cIDATx\x9cc```\x00\x00\x00\x04\x00\x01\xf6\x178U"
    b"\x00\x00\x00\x00IEND\xaeB`\x82"
)


def _run_bundle(*args: str) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        [sys.executable, str(BUNDLE_SCRIPT), *args],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        check=False,
    )


def _write_valid_png(path: Path) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(VALID_PNG_BYTES)


def test_acceptance_bundle_init_fails_check_until_real_evidence_exists(
    tmp_path: Path,
) -> None:
    init_res = _run_bundle(
        "init",
        "--repo",
        str(tmp_path),
        "--task-slug",
        "checkout-ui",
        "--surface",
        "web",
        "--url",
        "http://localhost:5173",
        "--json",
    )
    assert init_res.returncode == 0, init_res.stderr
    init_data = json.loads(init_res.stdout)
    assert init_data["initialized"] is True

    bundle_dir = tmp_path / ".arc" / "artifacts" / "checkout-ui" / "acceptance"
    assert (bundle_dir / "session-meta.json").is_file()
    assert (bundle_dir / "acceptance-report.md").is_file()

    # Freshly scaffolded template has PENDING verdict, NOT_RUN rows, and missing files -> MUST FAIL.
    chk_res = _run_bundle(
        "check", "--repo", str(tmp_path), "--task-slug", "checkout-ui", "--json"
    )
    assert chk_res.returncode == 1
    chk_data = json.loads(chk_res.stdout)
    assert chk_data["ok"] is False
    violations = chk_data["violations"]
    assert isinstance(violations, list)
    joined = "\n".join(str(v) for v in violations)
    assert "OVERALL_VERDICT" in joined
    assert "Process Cleanup" in joined
    assert "does not exist on disk" in joined


def test_acceptance_bundle_rejects_fake_and_stale_screenshots(
    tmp_path: Path,
) -> None:
    init_res = _run_bundle(
        "init",
        "--repo",
        str(tmp_path),
        "--task-slug",
        "fake-proof",
        "--surface",
        "web",
        "--json",
    )
    assert init_res.returncode == 0, init_res.stderr

    bundle_dir = tmp_path / ".arc" / "artifacts" / "fake-proof" / "acceptance"
    # Write a fake text file pretending to be PNG + a stale PNG predating the session.
    fake_png = bundle_dir / "screenshots" / "01-happy-path.png"
    fake_png.write_bytes(b"not a real png file" * 10)

    stale_png = bundle_dir / "screenshots" / "02-after-reload.png"
    _write_valid_png(stale_png)
    old_ts = time.time() - 3600.0
    os.utime(stale_png, (old_ts, old_ts))

    log_file = bundle_dir / "logs" / "browser-console-network.log"
    log_file.write_text("console_errors=0 network_4xx_5xx=0\n", encoding="utf-8")

    report = (
        "# Live Acceptance Report — fake-proof\n\n"
        "- Task Slug: `fake-proof`\n"
        "- Surface: `web`\n"
        "- Repair Mode: `readonly`\n"
        "- OVERALL_VERDICT: `PASS`\n"
        "- Process Cleanup: `CLEAN`\n\n"
        "## Acceptance Matrix\n\n"
        "| 业务场景 / 验收项 | 结果 | 实际观测结果 | 截图/日志证据路径 |\n"
        "| --- | --- | --- | --- |\n"
        "| Core Journey | PASS | Loaded ok | `screenshots/01-happy-path.png` |\n"
        "| Reload Persistence (F5) | PASS | Persisted | `screenshots/02-after-reload.png` |\n"
        "| Boundary & Rapid-Click | PASS | Guarded | `logs/browser-console-network.log` |\n"
        "| Console & Network | PASS | Zero errors | `logs/browser-console-network.log` |\n"
    )
    (bundle_dir / "acceptance-report.md").write_text(report, encoding="utf-8")

    chk_res = _run_bundle(
        "check", "--repo", str(tmp_path), "--task-slug", "fake-proof", "--json"
    )
    assert chk_res.returncode == 1
    chk_data = json.loads(chk_res.stdout)
    joined = "\n".join(str(v) for v in chk_data["violations"])
    assert "invalid image magic bytes" in joined
    assert "stale artifact" in joined


def test_acceptance_bundle_passes_valid_web_sop_and_enforces_repair_before_after(
    tmp_path: Path,
) -> None:
    init_res = _run_bundle(
        "init",
        "--repo",
        str(tmp_path),
        "--task-slug",
        "web-ok",
        "--surface",
        "web",
        "--repair-mode",
        "authorized",
        "--json",
    )
    assert init_res.returncode == 0, init_res.stderr

    bundle_dir = tmp_path / ".arc" / "artifacts" / "web-ok" / "acceptance"
    _write_valid_png(bundle_dir / "screenshots" / "01-happy-path.png")
    _write_valid_png(bundle_dir / "screenshots" / "02-after-reload.png")
    _write_valid_png(bundle_dir / "screenshots" / "defect-01-before.png")
    _write_valid_png(bundle_dir / "screenshots" / "defect-01-after.png")
    (bundle_dir / "logs" / "browser-console-network.log").write_text(
        "console_errors=0 network_errors=0\n", encoding="utf-8"
    )

    # First test missing After Evidence on FIXED defect -> MUST FAIL.
    bad_repair_report = (
        "# Live Acceptance Report — web-ok\n\n"
        "- Task Slug: `web-ok`\n"
        "- Surface: `web`\n"
        "- Repair Mode: `authorized`\n"
        "- OVERALL_VERDICT: `PASS`\n"
        "- Process Cleanup: `CLEAN`\n\n"
        "## Acceptance Matrix\n\n"
        "| 业务场景 / 验收项 | 结果 | 实际观测结果 | 截图/日志证据路径 |\n"
        "| --- | --- | --- | --- |\n"
        "| Core User Journey | PASS | Created item | `screenshots/01-happy-path.png` |\n"
        "| Reload Persistence (F5) | PASS | Item persisted | `screenshots/02-after-reload.png` |\n"
        "| Boundary & Rapid-Click Idempotency | PASS | Single submit | `screenshots/02-after-reload.png` |\n"
        "| Console & Network Zero Errors | PASS | 0 errors | `logs/browser-console-network.log` |\n\n"
        "## Defects & Authorized Repair\n\n"
        "| ID | Severity | Status | Business Impact | Before Evidence | After Evidence |\n"
        "| --- | --- | --- | --- | --- | --- |\n"
        "| D1 | HIGH | FIXED | Double submit created 2 rows | `screenshots/defect-01-before.png` | none |\n"
    )
    (bundle_dir / "acceptance-report.md").write_text(
        bad_repair_report, encoding="utf-8"
    )
    bad_res = _run_bundle(
        "check", "--repo", str(tmp_path), "--task-slug", "web-ok", "--json"
    )
    assert bad_res.returncode == 1
    bad_data = json.loads(bad_res.stdout)
    assert any(
        "Before Evidence and After Evidence" in str(v) for v in bad_data["violations"]
    )

    # Now attach real after screenshot -> MUST PASS.
    good_report = bad_repair_report.replace(
        "| none |", "| `screenshots/defect-01-after.png` |"
    )
    (bundle_dir / "acceptance-report.md").write_text(good_report, encoding="utf-8")
    ok_res = _run_bundle(
        "check", "--repo", str(tmp_path), "--task-slug", "web-ok", "--json"
    )
    assert ok_res.returncode == 0, ok_res.stdout + ok_res.stderr
    ok_data = json.loads(ok_res.stdout)
    assert ok_data["ok"] is True
    assert ok_data["valid_screenshots"] == 4
