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


def test_internal_event_atomic_tx_folding_and_guard_export(tmp_path: Path) -> None:
    """Prove internal events fold into step_atomic_tx in async pending & sync cascade, and export guards to TLA+/Quint."""
    spec_template = """meta:
  name: internal-atomic-settle
  version: 1
model_options:
  interleave_internal: true
  simulate_crash_mid_cascade: true
variables:
  avail: { init: 100, min: 0, max: 100 }
  frozen: { init: 0, min: 0, max: 100 }
actors:
  user: { kind: human }
  system: { kind: system }
events:
  init_order: { source: actor }
  init_ledger: { source: actor }
  init_escrow: { source: actor }
  confirm_order: { source: actor }
  abort_order: { source: timer, after: "5m" }
  ev_settle: { source: internal }
  reconcile_timeout: { source: timer, after: "10m" }
resources: {}
__TX_SCOPES__
requirements:
  REQ-SETTLE: "internal consumer folds ledger + escrow atomically"
entities:
  order:
    states: [open, confirmed, aborted]
    initial: open
    terminal: [confirmed, aborted]
    created_by: { event: init_order, actor: user }
    transitions:
      - { id: T_CONFIRM, from: open, event: confirm_order, actor: user, to: confirmed, kind: normal, emits: [ev_settle], feedback: "confirmed" }
      - { id: T_ORD_ABORT, from: open, event: abort_order, actor: system, to: aborted, kind: exception }
    ignores:
      - { event: init_order, states: ["@others"], reason: "idem" }
      - { event: init_ledger, states: ["@others"], reason: "other" }
      - { event: init_escrow, states: ["@others"], reason: "other" }
      - { event: confirm_order, states: ["@terminal"], reason: "term" }
      - { event: abort_order, states: ["@terminal"], reason: "term" }
      - { event: ev_settle, states: ["@others"], reason: "other" }
      - { event: reconcile_timeout, states: ["@others"], reason: "other" }
    race_policy:
      open: "CAS"
    fields:
      status: { writers: [T_CONFIRM, T_ORD_ABORT], readers: ["@query"] }
  ledger:
    states: [pending, settled, cancelled]
    initial: pending
    terminal: [settled, cancelled]
    created_by: { event: init_ledger, actor: user }
    transitions:
      - { id: T_LEDGER_SETTLE, from: pending, event: ev_settle, actor: system, to: settled, kind: normal, guard: "avail >= 50 and frozen == 0", effects: { avail: "-50" } }
      - { id: T_LEDGER_CANCEL, from: pending, event: reconcile_timeout, actor: system, to: cancelled, kind: exception }
    ignores:
      - { event: init_order, states: ["@others"], reason: "other" }
      - { event: init_ledger, states: ["@others"], reason: "idem" }
      - { event: init_escrow, states: ["@others"], reason: "other" }
      - { event: confirm_order, states: ["@others"], reason: "via ev_settle" }
      - { event: abort_order, states: ["@others"], reason: "other" }
      - { event: ev_settle, states: ["@terminal"], reason: "idem" }
      - { event: reconcile_timeout, states: ["@terminal"], reason: "term" }
    race_policy:
      pending: "CAS"
    fields:
      avail: { writers: [T_LEDGER_SETTLE, T_LEDGER_CANCEL], readers: ["@query"] }
  escrow:
    states: [held, released, refunded]
    initial: held
    terminal: [released, refunded]
    created_by: { event: init_escrow, actor: user }
    transitions:
      - { id: T_ESCROW_RELEASE, from: held, event: ev_settle, actor: system, to: released, kind: normal }
      - { id: T_ESCROW_REFUND, from: held, event: reconcile_timeout, actor: system, to: refunded, kind: exception }
    ignores:
      - { event: init_order, states: ["@others"], reason: "other" }
      - { event: init_ledger, states: ["@others"], reason: "other" }
      - { event: init_escrow, states: ["@others"], reason: "idem" }
      - { event: confirm_order, states: ["@others"], reason: "via ev_settle" }
      - { event: abort_order, states: ["@others"], reason: "other" }
      - { event: ev_settle, states: ["@terminal"], reason: "idem" }
      - { event: reconcile_timeout, states: ["@terminal"], reason: "term" }
    race_policy:
      held: "CAS"
    fields:
      status: { writers: [T_ESCROW_RELEASE, T_ESCROW_REFUND], readers: ["@query"] }
scenarios:
  S1: { type: normal, entity: order, req: [REQ-SETTLE], steps: [T_CONFIRM, T_LEDGER_SETTLE, T_ESCROW_RELEASE] }
  S2: { type: exception, entity: order, req: [REQ-SETTLE], steps: [T_ORD_ABORT] }
  S3: { type: exception, entity: ledger, req: [REQ-SETTLE], steps: [T_LEDGER_CANCEL, T_ESCROW_REFUND] }
invariants:
  - id: INV-INTERNAL-ATOMIC
    desc: "内部事件 ev_settle 在同一 TxManager 内原子更新 ledger 与 escrow，不允许出现单边 settled + held"
    when: { ledger: [settled] }
    then: { escrow: [released] }
waivers: []
"""
    tx_block = """tx_scopes:
  TX_SETTLE:
    manager: "repositories.TxManager"
    atomic_transitions: [T_LEDGER_SETTLE, T_ESCROW_RELEASE]
    tables: [ledger, escrow]
  TX_RECONCILE_TIMEOUT:
    manager: "repositories.TxManager"
    atomic_transitions: [T_LEDGER_CANCEL, T_ESCROW_REFUND]
    tables: [ledger, escrow]
"""
    # 1. Without TX_SETTLE, pending queue splits ev_settle across ledger & escrow -> violates INV-INTERNAL-ATOMIC!
    unbundled = tmp_path / "internal_unbundled.closure.yaml"
    unbundled.write_text(spec_template.replace("__TX_SCOPES__", ""), encoding="utf-8")
    res_bad = run_py(CHECK_CLOSURE, "check", "--json", str(unbundled))
    assert res_bad.returncode == 1
    assert "[ERROR] R14 INV-INTERNAL-ATOMIC" in res_bad.stdout

    # 2. With TX_SETTLE, internal ev_settle folds atomically in async pending queue AND sync cascade -> PASSES!
    bundled = tmp_path / "internal_bundled.closure.yaml"
    bundled.write_text(
        spec_template.replace("__TX_SCOPES__", tx_block), encoding="utf-8"
    )
    res_ok = run_py(CHECK_CLOSURE, "check", "--json", str(bundled))
    assert res_ok.returncode == 0, res_ok.stdout + res_ok.stderr
    assert "ERROR=0 WARN=0" in res_ok.stdout

    sync_bundled = tmp_path / "internal_sync_bundled.closure.yaml"
    sync_bundled.write_text(
        spec_template.replace("__TX_SCOPES__", tx_block)
        .replace("interleave_internal: true", "interleave_internal: false")
        .replace(
            "simulate_crash_mid_cascade: true", "simulate_crash_mid_cascade: false"
        ),
        encoding="utf-8",
    )
    res_sync_ok = run_py(CHECK_CLOSURE, "check", "--json", str(sync_bundled))
    assert res_sync_ok.returncode == 0, res_sync_ok.stdout + res_sync_ok.stderr
    assert "ERROR=0 WARN=0" in res_sync_ok.stdout

    # 3. Exported TLA+ and Quint MUST preserve parseable tr.guard in both Tx_* (bundled) and Step_* (unbundled)!
    tla_bundled = run_py(CHECK_CLOSURE, "export-tla", str(bundled)).stdout
    qnt_bundled = run_py(CHECK_CLOSURE, "export-quint", str(bundled)).stdout
    assert "/\\ avail >= 50 /\\ frozen = 0" in tla_bundled
    assert "avail >= 50 and frozen == 0" in qnt_bundled

    tla_unbundled = run_py(CHECK_CLOSURE, "export-tla", str(unbundled)).stdout
    qnt_unbundled = run_py(CHECK_CLOSURE, "export-quint", str(unbundled)).stdout
    assert "/\\ avail >= 50 /\\ frozen = 0" in tla_unbundled
    assert "avail >= 50 and frozen == 0" in qnt_unbundled


def test_api_closure_parity_rejects_substring_unmodeled_derived_table(
    tmp_path: Path,
) -> None:
    """Prove check_api_closure_parity rejects order_refunds & user_wallets when only orders & users are modeled."""
    spec = tmp_path / "strict_tables.closure.yaml"
    spec.write_text(
        """meta:
  name: strict-table-parity
  version: 1
actors:
  user: { kind: human }
events:
  create_order: { source: actor }
  pay_order: { source: actor }
  cancel_order: { source: actor }
  register_user: { source: actor }
  verify_user: { source: actor }
  ban_user: { source: actor }
resources: {}
requirements:
  REQ-1: "orders and users only"
entities:
  orders:
    states: [pending, paid, cancelled]
    initial: pending
    terminal: [paid, cancelled]
    created_by: { event: create_order, actor: user }
    transitions:
      - { id: T1, from: pending, event: pay_order, actor: user, to: paid, kind: normal, feedback: "ok" }
      - { id: T2, from: pending, event: cancel_order, actor: user, to: cancelled, kind: exception, feedback: "cancel" }
    ignores:
      - { event: create_order, states: ["@others"], reason: "idem" }
      - { event: pay_order, states: ["@terminal"], reason: "term" }
      - { event: cancel_order, states: ["@terminal"], reason: "term" }
      - { event: register_user, states: ["@others"], reason: "other" }
      - { event: verify_user, states: ["@others"], reason: "other" }
      - { event: ban_user, states: ["@others"], reason: "other" }
    race_policy:
      pending: "CAS"
    fields:
      status: { writers: [T1, T2], readers: ["@query"] }
  users:
    states: [new, verified, banned]
    initial: new
    terminal: [verified, banned]
    created_by: { event: register_user, actor: user }
    transitions:
      - { id: U1, from: new, event: verify_user, actor: user, to: verified, kind: normal, feedback: "ok" }
      - { id: U2, from: new, event: ban_user, actor: user, to: banned, kind: exception, feedback: "ban" }
    ignores:
      - { event: register_user, states: ["@others"], reason: "idem" }
      - { event: verify_user, states: ["@terminal"], reason: "term" }
      - { event: ban_user, states: ["@terminal"], reason: "term" }
      - { event: create_order, states: ["@others"], reason: "other" }
      - { event: pay_order, states: ["@others"], reason: "other" }
      - { event: cancel_order, states: ["@others"], reason: "other" }
    race_policy:
      new: "CAS"
    fields:
      status: { writers: [U1, U2], readers: ["@query"] }
scenarios:
  S1: { type: normal, entity: orders, req: [REQ-1], steps: [T1] }
  S2: { type: exception, entity: orders, req: [REQ-1], steps: [T2] }
  S3: { type: normal, entity: users, req: [REQ-1], steps: [U1] }
  S4: { type: exception, entity: users, req: [REQ-1], steps: [U2] }
invariants:
  - { id: INV-1, desc: "terminal", when: { orders: [paid] }, then: { orders: [paid] } }
waivers: []
""",
        encoding="utf-8",
    )
    manifest = tmp_path / "strict_tables.api-closure.yaml"
    manifest.write_text(
        """schema_version: 1
leaf_nodes:
  - node_id: N01_refund
    symbol: RefundRepo.Create
    mutating: true
    state_effects:
      - operation: CREATE
        table: order_refunds
  - node_id: N02_wallet
    symbol: WalletRepo.Debit
    mutating: true
    state_effects:
      - operation: UPDATE
        table: user_wallets
""",
        encoding="utf-8",
    )
    res = run_py(CHECK_CLOSURE, "check", "--api-closure", str(manifest), str(spec))
    assert res.returncode == 1
    assert "order_refunds" in res.stdout
    assert "user_wallets" in res.stdout


def test_same_tx_scope_multi_transition_same_variable_merges_in_python_tla_quint_and_blocks_conflict(
    tmp_path: Path,
) -> None:
    """Prove same-tx_scope multi-transition updates on one variable refresh env in Python, merge cleanly in TLA+/Quint, and block conflicts in R23."""
    base_spec = """meta:
  name: multi-var-merge
  version: 1
model_options:
  interleave_internal: true
  simulate_crash_mid_cascade: true
variables:
  avail: { init: 100, min: 0, max: 100 }
  fee_pool: { init: 0, min: 0, max: 100 }
actors:
  user: { kind: human }
  system: { kind: system }
events:
  open_main: { source: actor }
  open_sub: { source: actor }
  settle_tx: { source: actor }
  cancel_tx: { source: timer, after: "10m" }
resources: {}
tx_scopes:
  TX_SETTLE:
    manager: "repositories.TxManager"
    atomic_transitions: [T_MAIN_SETTLE, T_SUB_SETTLE]
    tables: [main_order, sub_order]
  TX_CANCEL:
    manager: "repositories.TxManager"
    atomic_transitions: [T_MAIN_CANCEL, T_SUB_CANCEL]
    tables: [main_order, sub_order]
requirements:
  REQ-MERGE: "same tx modifies avail & fee_pool twice atomically"
entities:
  main_order:
    states: [pending, settled, cancelled]
    initial: pending
    terminal: [settled, cancelled]
    created_by: { event: open_main, actor: user }
    transitions:
      - { id: T_MAIN_SETTLE, from: pending, event: settle_tx, actor: user, to: settled, kind: normal, effects: { avail: "-50", fee_pool: "+3" }, feedback: "settled" }
      - { id: T_MAIN_CANCEL, from: pending, event: cancel_tx, actor: system, to: cancelled, kind: exception }
    ignores:
      - { event: open_main, states: ["@others"], reason: "idem" }
      - { event: open_sub, states: ["@others"], reason: "other" }
      - { event: settle_tx, states: ["@terminal"], reason: "term" }
      - { event: cancel_tx, states: ["@terminal"], reason: "term" }
    race_policy:
      pending: "CAS"
    fields:
      avail: { writers: [T_MAIN_SETTLE, T_MAIN_CANCEL], readers: ["@query"] }
  sub_order:
    states: [pending, settled, cancelled]
    initial: pending
    terminal: [settled, cancelled]
    created_by: { event: open_sub, actor: user }
    transitions:
      - { id: T_SUB_SETTLE, from: pending, event: settle_tx, actor: user, to: settled, kind: normal, effects: { avail: "__SUB_AVAIL__", fee_pool: "+2" }, feedback: "sub settled" }
      - { id: T_SUB_CANCEL, from: pending, event: cancel_tx, actor: system, to: cancelled, kind: exception }
    ignores:
      - { event: open_main, states: ["@others"], reason: "other" }
      - { event: open_sub, states: ["@others"], reason: "idem" }
      - { event: settle_tx, states: ["@terminal"], reason: "term" }
      - { event: cancel_tx, states: ["@terminal"], reason: "term" }
    race_policy:
      pending: "CAS"
    fields:
      fee_pool: { writers: [T_SUB_SETTLE, T_SUB_CANCEL], readers: ["@query"] }
scenarios:
  S1: { type: normal, entity: main_order, req: [REQ-MERGE], steps: [T_MAIN_SETTLE, T_SUB_SETTLE] }
  S2: { type: exception, entity: main_order, req: [REQ-MERGE], steps: [T_MAIN_CANCEL, T_SUB_CANCEL] }
invariants:
  - id: INV-MERGED-AVAIL
    desc: "同一原子事务依次扣减 50 和 avail - 5 后 avail 必须等于 45（禁止读旧 env 覆盖成 95），fee_pool 等于 5"
    expr: "main_order != 'settled' or (avail == 45 and fee_pool == 5)"
waivers: []
"""
    good_spec = tmp_path / "merged.closure.yaml"
    good_spec.write_text(
        base_spec.replace("__SUB_AVAIL__", "avail - 5"), encoding="utf-8"
    )
    res_ok = run_py(CHECK_CLOSURE, "check", "--json", str(good_spec))
    assert res_ok.returncode == 0, res_ok.stdout + res_ok.stderr
    assert "ERROR=0 WARN=0" in res_ok.stdout

    tla_text = run_py(CHECK_CLOSURE, "export-tla", str(good_spec)).stdout
    qnt_text = run_py(CHECK_CLOSURE, "export-quint", str(good_spec)).stdout
    assert "avail' = ((avail - 50) - 5)" in tla_text
    assert "fee_pool' = fee_pool + 5" in tla_text
    tx_tla_block = tla_text.split("Tx_TxSettleSettleTx ==")[1].split("Create_")[0]
    assert tx_tla_block.count("avail'") == 1
    assert tx_tla_block.count("fee_pool'") == 1

    assert "avail' = ((avail - 50) - 5)" in qnt_text
    assert "fee_pool' = fee_pool + 5" in qnt_text
    tx_qnt_block = qnt_text.split("action tx_tx_settle_settle_tx = all {")[1].split(
        "}"
    )[0]
    assert tx_qnt_block.count("avail'") == 1
    assert tx_qnt_block.count("fee_pool'") == 1

    # Conflicting constant overwrite (`avail: "= 0"` after `avail: "-50"`) must fail R23!
    conflict_spec = tmp_path / "conflict.closure.yaml"
    conflict_spec.write_text(
        base_spec.replace("__SUB_AVAIL__", "= 0"), encoding="utf-8"
    )
    res_bad = run_py(CHECK_CLOSURE, "check", str(conflict_spec))
    assert res_bad.returncode == 1
    assert "[ERROR] R23 tx_scopes.TX_SETTLE_settle_tx.avail" in res_bad.stdout


def test_r13_catches_post_commit_emits_cross_tx_loop_and_r23_waiver_passes_cleanly(
    tmp_path: Path,
) -> None:
    """Prove R13 catches post_commit_emits cross-tx event loops and R23 waivers do not emit false [WARN] W."""
    loop_template = """meta:
  name: post-commit-loop
  version: 1
model_options:
  interleave_internal: true
  simulate_crash_mid_cascade: true
actors:
  user: { kind: human }
  system: { kind: system }
events:
  start_job: { source: actor }
  ev_a: { source: internal }
  ev_b: { source: internal }
  abort_job: { source: timer, after: "5m" }
resources: {}
tx_scopes:
  TX_A:
    manager: "TxManager"
    atomic_transitions: [T_A]
    tables: [job]
    post_commit_emits: [ev_b]
requirements:
  REQ-LOOP: "cross-tx event loop must declare terminates_by"
entities:
  job:
    states: [init, step_a, step_b, failed]
    initial: init
    terminal: [failed]
    created_by: { event: start_job, actor: user, emits: [ev_a] }
    transitions:
      - { id: T_A, from: init, event: ev_a, actor: system, to: step_a, kind: normal, tx_scope: TX_A }
      - { id: T_B, from: step_a, event: ev_b, actor: system, to: step_b, kind: normal, post_commit_emits: [ev_a]__TERM_BY__ }
      - { id: T_A2, from: step_b, event: ev_a, actor: system, to: step_a, kind: normal, tx_scope: TX_A }
      - { id: T_FAIL_INIT, from: init, event: abort_job, actor: system, to: failed, kind: exception }
      - { id: T_FAIL_A, from: step_a, event: abort_job, actor: system, to: failed, kind: exception }
      - { id: T_FAIL_B, from: step_b, event: abort_job, actor: system, to: failed, kind: exception }
    ignores:
      - { event: start_job, states: ["@others"], reason: "idem" }
      - { event: ev_a, states: ["@others"], reason: "idem" }
      - { event: ev_b, states: ["@others"], reason: "idem" }
      - { event: abort_job, states: ["@terminal"], reason: "term" }
    race_policy:
      init: "CAS"
      step_a: "CAS"
      step_b: "CAS"
    fields:
      status: { writers: [T_A, T_B, T_A2, T_FAIL_INIT, T_FAIL_A, T_FAIL_B], readers: ["@query"] }
scenarios:
  S1: { type: exception, entity: job, req: [REQ-LOOP], steps: [T_A, T_B, T_A2, T_FAIL_A] }
  S2: { type: exception, entity: job, req: [REQ-LOOP], steps: [T_FAIL_INIT] }
  S3: { type: exception, entity: job, req: [REQ-LOOP], steps: [T_A, T_B, T_FAIL_B] }
invariants:
  - { id: INV-1, desc: "terminal", when: { job: [failed] }, then: { job: [failed] } }
waivers: []
"""
    loop_bad = tmp_path / "loop_bad.closure.yaml"
    loop_bad.write_text(loop_template.replace("__TERM_BY__", ""), encoding="utf-8")
    res_loop_bad = run_py(CHECK_CLOSURE, "check", str(loop_bad))
    assert res_loop_bad.returncode == 1
    assert "[ERROR] R13 ev_a|ev_b" in res_loop_bad.stdout

    loop_good = tmp_path / "loop_good.closure.yaml"
    loop_good.write_text(
        loop_template.replace("__TERM_BY__", ', terminates_by: "max_retries <= 3"'),
        encoding="utf-8",
    )
    res_loop_good = run_py(CHECK_CLOSURE, "check", str(loop_good))
    assert "[ERROR] R13" not in res_loop_good.stdout

    # Part 2: Valid R23 waivers on --api-closure leaf + dynamic edge must pass with ERROR=0 WARN=0 已豁免=2!
    waiver_spec = tmp_path / "r23_waiver.closure.yaml"
    waiver_spec.write_text(
        """meta:
  name: r23-waiver-check
  version: 1
model_options:
  interleave_internal: true
  simulate_crash_mid_cascade: true
actors:
  user: { kind: human }
  system: { kind: system }
events:
  create_order: { source: actor }
  pay_order: { source: actor }
  cancel_order: { source: actor }
  timeout_order: { source: timer, after: "15m" }
resources: {}
requirements:
  REQ-1: "order pay"
entities:
  orders:
    states: [pending, paid, cancelled]
    initial: pending
    terminal: [paid, cancelled]
    created_by: { event: create_order, actor: user }
    transitions:
      - { id: T1, from: pending, event: pay_order, actor: user, to: paid, kind: normal, feedback: "ok" }
      - { id: T2, from: pending, event: cancel_order, actor: user, to: cancelled, kind: exception, feedback: "cancel" }
      - { id: T3, from: pending, event: timeout_order, actor: system, to: cancelled, kind: exception }
    ignores:
      - { event: create_order, states: ["@others"], reason: "idem" }
      - { event: pay_order, states: ["@terminal"], reason: "term" }
      - { event: cancel_order, states: ["@terminal"], reason: "term" }
      - { event: timeout_order, states: ["@terminal"], reason: "late" }
    race_policy:
      pending: "CAS"
    fields:
      status: { writers: [T1, T2, T3], readers: ["@query"] }
scenarios:
  S1: { type: normal, entity: orders, req: [REQ-1], steps: [T1] }
  S2: { type: exception, entity: orders, req: [REQ-1], steps: [T2] }
  S3: { type: exception, entity: orders, req: [REQ-1], steps: [T3] }
invariants:
  - { id: INV-1, desc: "terminal", when: { orders: [paid, cancelled] }, then: { orders: [paid, cancelled] } }
waivers:
  - { rule: R23, target: N01_audit, reason: "append-only audit log outside domain state machine" }
  - { rule: R23, target: UNRES-01, reason: "external gateway mocked in contract test" }
""",
        encoding="utf-8",
    )
    waiver_manifest = tmp_path / "r23_waiver.api-closure.yaml"
    waiver_manifest.write_text(
        """schema_version: 1
leaf_nodes:
  - node_id: N01_audit
    symbol: AuditRepo.Insert
    mutating: true
    state_effects:
      - operation: CREATE
        table: audit_logs
unresolved_edges:
  - edge_id: UNRES-01
    call_expr: s.gw.Charge
""",
        encoding="utf-8",
    )
    res_waive = run_py(
        CHECK_CLOSURE, "check", "--api-closure", str(waiver_manifest), str(waiver_spec)
    )
    assert res_waive.returncode == 0, res_waive.stdout + res_waive.stderr
    assert "ERROR=0 WARN=0" in res_waive.stdout
    assert "已豁免=2" in res_waive.stdout
    assert "[WARN] W" not in res_waive.stdout


def test_round3_deep_var_effects_single_tx_post_commit_and_standalone_r23_waiver(
    tmp_path: Path,
) -> None:
    """Prove = N & AST single-transition effects, nullable_* identifiers, single-tx post_commit_emits dynamic reachability, and standalone R23 waivers."""
    spec = tmp_path / "deep_effects.closure.yaml"
    spec.write_text(
        """meta:
  name: deep-effects-single-tx
  version: 1
model_options:
  interleave_internal: true
  simulate_crash_mid_cascade: true
variables:
  nullable_pool: { init: 100, min: 0, max: 100 }
  flag_done: { init: 0, min: 0, max: 1 }
actors:
  user: { kind: human }
  system: { kind: system }
events:
  open_job: { source: actor }
  start_job: { source: actor }
  ev_next: { source: internal }
  reset_job: { source: timer, after: "5m" }
resources: {}
tx_scopes:
  TX_ONE:
    manager: "TxManager"
    atomic_transitions: [T_STEP1]
    tables: [job]
    post_commit_emits: [ev_next]
requirements:
  REQ-DEEP: "single-tx post_commit_emits and AST/=N effects"
entities:
  job:
    states: [init, step1, done_step2, aborted]
    initial: init
    terminal: [done_step2, aborted]
    created_by: { event: open_job, actor: user }
    transitions:
      - { id: T_STEP1, from: init, event: start_job, actor: user, to: step1, kind: normal, tx_scope: TX_ONE, effects: { nullable_pool: "nullable_pool - 15" }, feedback: "started" }
      - { id: T_STEP2, from: step1, event: ev_next, actor: system, to: done_step2, kind: normal, effects: { nullable_pool: "= 0", flag_done: "= 1" } }
      - { id: T_ABORT_INIT, from: init, event: reset_job, actor: system, to: aborted, kind: exception }
      - { id: T_ABORT_S1, from: step1, event: reset_job, actor: system, to: aborted, kind: exception }
    ignores:
      - { event: open_job, states: ["@others"], reason: "idem" }
      - { event: start_job, states: ["@others"], reason: "idem" }
      - { event: ev_next, states: ["@others"], reason: "idem" }
      - { event: reset_job, states: ["@terminal"], reason: "term" }
    race_policy:
      init: "CAS"
      step1: "CAS"
    fields:
      status: { writers: [T_STEP1, T_STEP2, T_ABORT_INIT, T_ABORT_S1], readers: ["@query"] }
scenarios:
  S1: { type: normal, entity: job, req: [REQ-DEEP], steps: [T_STEP1, T_STEP2] }
  S2: { type: exception, entity: job, req: [REQ-DEEP], steps: [T_ABORT_INIT] }
  S3: { type: exception, entity: job, req: [REQ-DEEP], steps: [T_STEP1, T_ABORT_S1] }
invariants:
  - id: INV-POOL-RESET
    desc: "done_step2 时 nullable_pool 必为整数 0 且 flag_done 为 1"
    expr: "job != 'done_step2' or (nullable_pool == 0 and flag_done == 1)"
waivers:
  - { rule: R23, target: N01_audit, reason: "audit log outside domain model" }
""",
        encoding="utf-8",
    )

    # 1. Standalone check (WITHOUT --api-closure) must pass ERROR=0 WARN=0 (no false [WARN] W for R23 API-closure waiver)
    res_standalone = run_py(CHECK_CLOSURE, "check", "--json", str(spec))
    assert res_standalone.returncode == 0, res_standalone.stdout + res_standalone.stderr
    assert "ERROR=0 WARN=0" in res_standalone.stdout
    assert "[WARN] W" not in res_standalone.stdout

    # 2. Prove dynamic model_check actually reached done_step2 via single-tx TX_ONE.post_commit_emits=[ev_next]:
    #    add an invariant forbidding done_step2 -> MUST fail with R14 counterexample!
    probe_spec = tmp_path / "deep_reach_probe.closure.yaml"
    probe_spec.write_text(
        spec.read_text(encoding="utf-8").replace(
            "expr: \"job != 'done_step2' or (nullable_pool == 0 and flag_done == 1)\"",
            "expr: \"job != 'done_step2'\"",
        ),
        encoding="utf-8",
    )
    res_probe = run_py(CHECK_CLOSURE, "check", str(probe_spec))
    assert res_probe.returncode == 1
    assert "[ERROR] R14 INV-POOL-RESET" in res_probe.stdout

    # 3. Exported TLA+ and Quint single-transition Step_* must compile AST effect "nullable_pool - 15" & "= 0"
    tla_text = run_py(CHECK_CLOSURE, "export-tla", str(spec)).stdout
    qnt_text = run_py(CHECK_CLOSURE, "export-quint", str(spec)).stdout
    assert "nullable_pool' = (nullable_pool - 15)" in tla_text
    assert "nullable_pool' = 0" in tla_text
    assert "nullable_pool' = (nullable_pool - 15)" in qnt_text
    assert "nullable_pool' = 0" in qnt_text

    # 4. With --api-closure, a typo'd R23 waiver (N99_nonexistent) must still emit [WARN] W!
    manifest = tmp_path / "deep.api-closure.yaml"
    manifest.write_text(
        """schema_version: 1
leaf_nodes:
  - node_id: N01_audit
    symbol: AuditRepo.Insert
    mutating: true
    state_effects:
      - operation: CREATE
        table: audit_logs
""",
        encoding="utf-8",
    )
    typo_spec = tmp_path / "deep_typo_waiver.closure.yaml"
    typo_spec.write_text(
        spec.read_text(encoding="utf-8")
        + '  - { rule: R23, target: N99_nonexistent, reason: "typo target" }\n',
        encoding="utf-8",
    )
    res_typo = run_py(
        CHECK_CLOSURE, "check", "--api-closure", str(manifest), str(typo_spec)
    )
    assert "[WARN] W R23:N99_nonexistent" in res_typo.stdout
