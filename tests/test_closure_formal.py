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


def test_tx_scopes_atomic_aggregation_reduces_states_and_exports_atomic_actions(
    tmp_path: Path,
) -> None:
    """Prove tx_scopes folds same-TxManager writes into 1 atomic step (avoiding fake mid-tx crashes) and binds --api-closure."""
    spec_template = """meta:
  name: order-tx-closure
  version: 1
model_options:
  interleave_internal: true
  simulate_crash_mid_cascade: true
variables:
  balance: { init: 100, min: 0, max: 100 }
actors:
  user: { kind: human }
  system: { kind: system }
events:
  open_order: { source: actor }
  open_wallet: { source: actor }
  pay_tx: { source: actor }
  cancel_tx: { source: actor }
  timeout_tx: { source: timer, after: "15m" }
  ev_order_paid: { source: internal }
  reconcile_pts: { source: timer, after: "5m" }
  skip_pts: { source: actor }
resources:
  pay_lock: "order pay lock"
__TX_SCOPES__
code_bindings:
  entities:
    orders: { table: orders, status_column: status }
    wallets: { table: wallets, amount_columns: [balance] }
    loyalty_points: { table: loyalty_points, status_column: status }
  leaf_nodes: [N01_order_repo, N02_wallet_repo, N03_points_repo]
  resolved_dynamic_edges:
    "s.gw.Charge": [StripeGateway.Charge]
requirements:
  REQ-01: "atomic pay and post-commit points"
entities:
  orders:
    states: [pending, paid, cancelled]
    initial: pending
    terminal: [paid, cancelled]
    created_by: { event: open_order, actor: user, acquires: [pay_lock] }
    transitions:
      - { id: T_ORD_PAY, from: pending, event: pay_tx, actor: user, to: paid, kind: normal, releases: [pay_lock], feedback: "paid" }
      - { id: T_ORD_CANCEL, from: pending, event: cancel_tx, actor: user, to: cancelled, kind: exception, releases: [pay_lock], feedback: "cancelled" }
      - { id: T_ORD_TIMEOUT, from: pending, event: timeout_tx, actor: system, to: cancelled, kind: exception, releases: [pay_lock] }
    ignores:
      - { event: open_order, states: ["@others"], reason: "idem" }
      - { event: open_wallet, states: ["@others"], reason: "other" }
      - { event: pay_tx, states: ["@terminal"], reason: "term" }
      - { event: cancel_tx, states: ["@terminal"], reason: "term" }
      - { event: timeout_tx, states: ["@terminal"], reason: "late" }
      - { event: ev_order_paid, states: ["@others"], reason: "other" }
      - { event: reconcile_pts, states: ["@others"], reason: "other" }
      - { event: skip_pts, states: ["@others"], reason: "other" }
    race_policy:
      pending: "CAS status"
    fields:
      status: { writers: [T_ORD_PAY, T_ORD_CANCEL, T_ORD_TIMEOUT], readers: ["@query"] }
  wallets:
    states: [ready, debited, released]
    initial: ready
    terminal: [debited, released]
    created_by: { event: open_wallet, actor: user }
    transitions:
      - { id: T_WAL_PAY, from: ready, event: pay_tx, actor: user, to: debited, kind: normal, effects: { balance: "-50" }, feedback: "debited" }
      - { id: T_WAL_CANCEL, from: ready, event: cancel_tx, actor: user, to: released, kind: exception, feedback: "released" }
      - { id: T_WAL_TIMEOUT, from: ready, event: timeout_tx, actor: system, to: released, kind: exception }
    ignores:
      - { event: open_order, states: ["@others"], reason: "other" }
      - { event: open_wallet, states: ["@others"], reason: "idem" }
      - { event: pay_tx, states: ["@terminal"], reason: "term" }
      - { event: cancel_tx, states: ["@terminal"], reason: "term" }
      - { event: timeout_tx, states: ["@terminal"], reason: "late" }
      - { event: ev_order_paid, states: ["@others"], reason: "other" }
      - { event: reconcile_pts, states: ["@others"], reason: "other" }
      - { event: skip_pts, states: ["@others"], reason: "other" }
    race_policy:
      ready: "CAS balance"
    fields:
      balance: { writers: [T_WAL_PAY, T_WAL_CANCEL, T_WAL_TIMEOUT], readers: ["@query"] }
  loyalty_points:
    states: [waiting, credited, skipped]
    initial: waiting
    terminal: [credited, skipped]
    created_by: { event: ev_order_paid, actor: system }
    transitions:
      - { id: T_PTS_CREDIT, from: waiting, event: reconcile_pts, actor: system, to: credited, kind: normal }
      - { id: T_PTS_SKIP, from: waiting, event: skip_pts, actor: user, to: skipped, kind: exception, feedback: "skipped" }
    ignores:
      - { event: open_order, states: ["@others"], reason: "other" }
      - { event: open_wallet, states: ["@others"], reason: "other" }
      - { event: pay_tx, states: ["@others"], reason: "via post_commit" }
      - { event: cancel_tx, states: ["@others"], reason: "other" }
      - { event: timeout_tx, states: ["@others"], reason: "other" }
      - { event: ev_order_paid, states: ["@others"], reason: "idem" }
      - { event: reconcile_pts, states: ["@terminal"], reason: "term" }
      - { event: skip_pts, states: ["@terminal"], reason: "term" }
    race_policy:
      waiting: "idem points"
    fields:
      status: { writers: [T_PTS_CREDIT, T_PTS_SKIP], readers: ["@query"] }
scenarios:
  S1: { type: normal, entity: orders, req: [REQ-01], steps: [T_ORD_PAY, T_WAL_PAY, T_PTS_CREDIT] }
  S2: { type: exception, entity: orders, req: [REQ-01], steps: [T_ORD_CANCEL, T_WAL_CANCEL] }
  S3: { type: exception, entity: orders, req: [REQ-01], steps: [T_ORD_TIMEOUT, T_WAL_TIMEOUT] }
  S4: { type: exception, entity: loyalty_points, req: [REQ-01], steps: [T_ORD_PAY, T_WAL_PAY, T_PTS_SKIP] }
invariants:
  - id: INV-ATOMIC-PAIR
    desc: "同一原子事务内 orders 与 wallets 绝不出现单边 paid + ready 半途不一致态"
    when: { orders: [paid] }
    then: { wallets: [debited] }
waivers: []
"""
    tx_block = """tx_scopes:
  TX_PAY:
    manager: "repositories.TxManager"
    atomic_transitions: [T_ORD_PAY, T_WAL_PAY]
    tables: [orders, wallets]
    rollback_on: [ErrStateConflict]
    post_commit_emits: [ev_order_paid]
  TX_CANCEL:
    manager: "repositories.TxManager"
    atomic_transitions: [T_ORD_CANCEL, T_WAL_CANCEL]
    tables: [orders, wallets]
  TX_TIMEOUT:
    manager: "repositories.TxManager"
    atomic_transitions: [T_ORD_TIMEOUT, T_WAL_TIMEOUT]
    tables: [orders, wallets]
"""
    # 0. Mixing actor and timer transitions inside one atomic tx_scope must fail R23.
    mixed_tx_block = """tx_scopes:
  TX_BAD:
    manager: "repositories.TxManager"
    atomic_transitions: [T_ORD_PAY, T_ORD_TIMEOUT]
    tables: [orders]
"""
    mixed_spec = tmp_path / "mixed.closure.yaml"
    mixed_spec.write_text(
        spec_template.replace("__TX_SCOPES__", mixed_tx_block), encoding="utf-8"
    )
    mixed_res = run_py(CHECK_CLOSURE, "check", str(mixed_spec))
    assert mixed_res.returncode == 1
    assert "[ERROR] R23 tx_scopes.TX_BAD" in mixed_res.stdout

    unbundled_spec = tmp_path / "unbundled.closure.yaml"
    unbundled_spec.write_text(
        spec_template.replace("__TX_SCOPES__", ""), encoding="utf-8"
    )
    unbundled_res = run_py(CHECK_CLOSURE, "check", "--json", str(unbundled_spec))
    # Without tx_scopes under async crash mode, orders=paid & wallets=ready partial state violates INV-ATOMIC-PAIR!
    assert unbundled_res.returncode == 1
    assert "[ERROR] R14 INV-ATOMIC-PAIR" in unbundled_res.stdout

    atomic_spec = tmp_path / "atomic.closure.yaml"
    atomic_spec.write_text(
        spec_template.replace("__TX_SCOPES__", tx_block), encoding="utf-8"
    )
    api_manifest = tmp_path / "atomic.api-closure.yaml"
    api_manifest.write_text(
        """schema_version: 1
leaf_nodes:
  - node_id: N01_order_repo
    symbol: PGOrderRepo.UpdateStatusCAS
    mutating: true
    state_effects:
      - operation: CAS_UPDATE
        table: orders
  - node_id: N02_wallet_repo
    symbol: PGWalletRepo.DebitCAS
    mutating: true
    state_effects:
      - operation: CAS_UPDATE
        table: wallets
  - node_id: N03_points_repo
    symbol: PGPointsRepo.Credit
    mutating: true
    state_effects:
      - operation: CREATE
        table: loyalty_points
cross_tx_splits:
  - split_id: SPLIT-01
    kind: POST_COMMIT_EVENT
    to_target: ev_order_paid
unresolved_edges:
  - edge_id: UNRES-01
    call_expr: s.gw.Charge
""",
        encoding="utf-8",
    )

    # Run with stdlib YAML fallback (sys.modules['yaml'] = None) + --api-closure to prove zero-dep compatibility!
    code = (
        "import sys; sys.modules['yaml'] = None; "
        f"sys.path.insert(0, {str(CHECK_CLOSURE.parent)!r}); "
        "import check_closure; "
        f"raise SystemExit(check_closure.main(['check', '--json', '--api-closure', {str(api_manifest)!r}, {str(atomic_spec)!r}]))"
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

    # Gate must pass with matching --api-closure and fail if manifest changes!
    gate_ok = run_py(
        CHECK_CLOSURE, "gate", "--api-closure", str(api_manifest), str(atomic_spec)
    )
    assert gate_ok.returncode == 0, gate_ok.stdout + gate_ok.stderr
    api_manifest.write_text(
        api_manifest.read_text(encoding="utf-8") + "\n# mutated\n", encoding="utf-8"
    )
    gate_stale = run_py(
        CHECK_CLOSURE, "gate", "--api-closure", str(api_manifest), str(atomic_spec)
    )
    assert gate_stale.returncode == 1

    # Exporters must fold atomic TX_PAY into single Tx_* / action tx_* with balance effect.
    tla_text = run_py(CHECK_CLOSURE, "export-tla", str(atomic_spec)).stdout
    qnt_text = run_py(CHECK_CLOSURE, "export-quint", str(atomic_spec)).stdout
    assert "Tx_TxPayPayTx ==" in tla_text
    assert "balance' = balance - 50" in tla_text
    assert "Step_TOrdPay ==" not in tla_text
    assert "action tx_tx_pay_pay_tx = all {" in qnt_text
    assert "balance' = balance - 50" in qnt_text
    assert "action step_t_ord_pay" not in qnt_text
