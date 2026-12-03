"""Regression tests for enhanced formal check_closure.py (R1-R22, AST guards, zero-dep YAML, exporters) and quint/tla scaffold."""

from __future__ import annotations

import json
import subprocess
import sys
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[1]
CHECK_CLOSURE = REPO_ROOT / "skills" / "arc-plan" / "scripts" / "check_closure.py"
CLOSURE_FORMAL = REPO_ROOT / "skills" / "arc-plan" / "scripts" / "closure_formal.py"
DOCS_SCAFFOLD = REPO_ROOT / "skills" / "arc-plan" / "scripts" / "docs_scaffold.py"


def run_py(script: Path, *args: str) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        [sys.executable, str(script), *args],
        cwd=str(REPO_ROOT),
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        check=False,
    )


def test_zero_dep_yaml_fallback_parses_closure_without_pyyaml(tmp_path: Path) -> None:
    res = run_py(
        DOCS_SCAFFOLD,
        "init",
        "--repo",
        str(tmp_path),
        "--kind",
        "closure",
        "--title",
        "零依赖订单模型",
        "--domain",
        "wallet",
    )
    assert res.returncode == 0, res.stderr
    spec = tmp_path / "docs" / "01-系统设计" / "wallet.closure.yaml"

    # Force PyYAML unavailable inside child process to prove stdlib fallback passes R1-R22.
    code = (
        "import sys; sys.modules['yaml'] = None; "
        f"sys.path.insert(0, {str(CHECK_CLOSURE.parent)!r}); "
        "import check_closure; "
        f"raise SystemExit(check_closure.main(['check', '--json', {str(spec)!r}]))"
    )
    proc = subprocess.run(
        [sys.executable, "-c", code],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        check=False,
    )
    assert proc.returncode == 0, proc.stdout + proc.stderr
    assert "ERROR=0 WARN=0" in proc.stdout


def test_closure_catches_arithmetic_invariant_and_overlapping_guards_and_livelock(
    tmp_path: Path,
) -> None:
    bad_spec = tmp_path / "broken_ledger.closure.yaml"
    bad_spec.write_text(
        """meta:
  name: broken-ledger
  version: 1
variables:
  avail: { init: 100, min: 0, max: 100 }
  escrow: { init: 0, min: 0, max: 100 }
actors:
  user: { kind: human }
  system: { kind: system }
events:
  open: { source: actor }
  retry_step: { source: timer, after: "1m" }
  finish: { source: actor }
  abort: { source: actor }
resources:
  lock: "ledger lock"
requirements:
  REQ-01: "ledger flow"
entities:
  tx:
    states: [pending, retrying, done, failed]
    initial: pending
    terminal: [done, failed]
    created_by: { event: open, actor: user, acquires: [lock] }
    transitions:
      - id: T1
        from: pending
        event: retry_step
        actor: system
        to: retrying
        kind: exception
        guard: "avail >= 50"
        effects: { avail: "-50", escrow: "+40" }
      - id: T1B
        from: pending
        event: retry_step
        actor: system
        to: failed
        kind: exception
        guard: "avail >= 10"
        releases: [lock]
      - id: T2
        from: retrying
        event: retry_step
        actor: system
        to: pending
        kind: normal
        effects: { avail: "+50", escrow: "-40" }
      - id: T3
        from: pending
        event: finish
        actor: user
        to: done
        kind: normal
        releases: [lock]
        feedback: "done"
      - id: T4
        from: retrying
        event: abort
        actor: user
        to: failed
        kind: exception
        releases: [lock]
        feedback: "aborted"
    ignores:
      - { event: open, states: ["@others"], reason: "idem" }
      - { event: retry_step, states: ["@terminal"], reason: "terminal" }
      - { event: finish, states: ["@terminal"], reason: "terminal" }
      - { event: abort, states: ["@terminal"], reason: "terminal" }
    race_policy:
      pending: "CAS status"
      retrying: "CAS status"
    fields:
      status: { writers: [T1, T1B, T2, T3, T4], readers: ["@read"] }
scenarios:
  S1: { type: normal, entity: tx, req: [REQ-01], steps: [T3] }
  S2: { type: exception, entity: tx, req: [REQ-01], steps: [T1, T2, T1B] }
  S3: { type: exception, entity: tx, req: [REQ-01], steps: [T1, T4] }
invariants:
  - id: INV-CONSERVE
    desc: "资金守恒 avail + escrow == 100"
    expr: "avail + escrow == 100"
liveness:
  - id: LIVE-1
    desc: "pending 必然最终收敛到终态"
    when: { tx: [pending] }
    leads_to: { tx: [done, failed] }
waivers: []
""",
        encoding="utf-8",
    )
    res = run_py(CHECK_CLOSURE, "check", str(bad_spec))
    assert res.returncode == 1
    assert "[ERROR] R4 " in res.stdout
    assert "[ERROR] R14 INV-CONSERVE" in res.stdout
    assert "[ERROR] R22 " in res.stdout


def test_closure_exporters_and_quint_tla_docs_scaffold(tmp_path: Path) -> None:
    # 1. Scaffold closure, quint, and tla models and validate docs index.
    for kind, title, domain in (
        ("closure", "支付状态机", "pay"),
        ("quint", "支付Quint模型", "pay_proto"),
        ("tla", "支付TLA模型", "pay_tla"),
    ):
        r = run_py(
            DOCS_SCAFFOLD,
            "init",
            "--repo",
            str(tmp_path),
            "--kind",
            kind,
            "--title",
            title,
            "--domain",
            domain,
        )
        assert r.returncode == 0, r.stderr

    assert (tmp_path / "docs" / "01-系统设计" / "pay_proto.qnt").is_file()
    assert (tmp_path / "docs" / "01-系统设计" / "pay_tla.tla").is_file()
    assert (tmp_path / "docs" / "01-系统设计" / "pay_tla.cfg").is_file()
    chk = run_py(DOCS_SCAFFOLD, "check", "--repo", str(tmp_path), "--json")
    assert chk.returncode == 0, chk.stdout + chk.stderr
    assert json.loads(chk.stdout)["ok"] is True

    # 2. Export TLA+, Quint, and Storyline from pay.closure.yaml.
    closure_spec = tmp_path / "docs" / "01-系统设计" / "pay.closure.yaml"
    tla_out = tmp_path / "out.tla"
    qnt_out = tmp_path / "out.qnt"
    story_out = tmp_path / "out.story.yaml"
    assert (
        run_py(
            CHECK_CLOSURE, "export-tla", str(closure_spec), "--out", str(tla_out)
        ).returncode
        == 0
    )
    assert (
        run_py(
            CHECK_CLOSURE, "export-quint", str(closure_spec), "--out", str(qnt_out)
        ).returncode
        == 0
    )
    assert (
        run_py(
            CHECK_CLOSURE, "export-story", str(closure_spec), "--out", str(story_out)
        ).returncode
        == 0
    )
    assert "WF_vars(Next)" in tla_out.read_text(encoding="utf-8")
    assert "temporal eventuallyComplete" in qnt_out.read_text(encoding="utf-8")
    assert "CONCURRENT_CONTENTION" in story_out.read_text(encoding="utf-8")
