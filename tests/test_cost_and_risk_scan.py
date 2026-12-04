from __future__ import annotations

import json
import subprocess
import sys
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[1]
SCANNER = REPO_ROOT / "skills" / "arc-audit" / "scripts" / "cost-and-risk-scan.py"


def _init_git_repo(tmp_path: Path) -> None:
    subprocess.run(["git", "init", "-q"], cwd=tmp_path, check=True)
    subprocess.run(
        ["git", "config", "user.email", "test@example.com"], cwd=tmp_path, check=True
    )
    subprocess.run(
        ["git", "config", "user.name", "Test User"], cwd=tmp_path, check=True
    )
    (tmp_path / "README.md").write_text("# demo\n", encoding="utf-8")
    subprocess.run(["git", "add", "README.md"], cwd=tmp_path, check=True)
    subprocess.run(["git", "commit", "-q", "-m", "init"], cwd=tmp_path, check=True)


def _run_scanner(repo: Path, *extra_args: str) -> dict[str, object]:
    proc = subprocess.run(
        [sys.executable, str(SCANNER), str(repo), *extra_args],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        check=False,
    )
    assert proc.returncode == 0, f"scanner failed: {proc.stderr}"
    return json.loads(proc.stdout)


def test_routine_crud_diff_routes_to_mode_2_only(tmp_path: Path) -> None:
    _init_git_repo(tmp_path)

    card = tmp_path / "src" / "components" / "profile_card.tsx"
    card.parent.mkdir(parents=True, exist_ok=True)
    card.write_text(
        "export function ProfileCard({ name }: { name: string }) {\n"
        "  return <section><h2>{name}</h2></section>;\n"
        "}\n",
        encoding="utf-8",
    )

    repo_go = tmp_path / "internal" / "profile" / "repo.go"
    repo_go.parent.mkdir(parents=True, exist_ok=True)
    repo_go.write_text(
        "package profile\n\n"
        'const listSQL = "SELECT id, name FROM profiles LIMIT 20"\n'
        'const getSQL = "SELECT id, name FROM profiles WHERE id = $1"\n',
        encoding="utf-8",
    )

    summary = _run_scanner(tmp_path, "--diff", "--json")
    assert summary["scan_mode"] == "diff"
    assert summary["review_routing"] == "MODE_2_LIVE_ACCEPTANCE_ONLY"
    assert summary["triggered_domains"] == []
    assert summary["finding_count"] == 0
    assert summary["findings"] == []


def test_security_and_cost_bombs_route_to_mode_3_with_exact_locations(
    tmp_path: Path,
) -> None:
    _init_git_repo(tmp_path)

    jwt_go = tmp_path / "internal" / "auth" / "jwt.go"
    jwt_go.parent.mkdir(parents=True, exist_ok=True)
    jwt_go.write_text(
        "package auth\n\n"
        "func VerifyToken(raw string) bool {\n"
        '    return raw != ""\n'
        "}\n",
        encoding="utf-8",
    )

    batch_py = tmp_path / "internal" / "ai" / "batch.py"
    batch_py.parent.mkdir(parents=True, exist_ok=True)
    batch_py.write_text(
        "def run_batch(client, cursor, items):\n"
        "    for item in items:\n"
        '        client.chat.completions.create(model="gpt-4o", messages=[{"role": "user", "content": item}])\n'
        '        cursor.execute("SELECT id, title FROM articles")\n',
        encoding="utf-8",
    )

    poller_ts = tmp_path / "web" / "poller.ts"
    poller_ts.parent.mkdir(parents=True, exist_ok=True)
    poller_ts.write_text(
        "export function startPoll(ids: string[]) {\n"
        '  setInterval(() => fetch("/api/status"), 1000);\n'
        '  return Promise.all(ids.map((id) => fetch("/api/item/" + id)));\n'
        "}\n",
        encoding="utf-8",
    )

    fanout_go = tmp_path / "internal" / "worker" / "fanout.go"
    fanout_go.parent.mkdir(parents=True, exist_ok=True)
    fanout_go.write_text(
        "package worker\n\n"
        'import "time"\n\n'
        "func SyncAll(ids []string) {\n"
        "    _ = time.NewTicker(2 * time.Second)\n"
        "    for _, id := range ids {\n"
        "        go func(v string) {\n"
        "            _ = v\n"
        "        }(id)\n"
        "    }\n"
        "}\n",
        encoding="utf-8",
    )

    summary = _run_scanner(tmp_path, "--diff", "--task-slug", "audit-smoke", "--json")
    assert summary["review_routing"] == "MODE_3_DEEP_SECURITY_COST_AUDIT"
    triggered = summary["triggered_domains"]
    assert isinstance(triggered, list)
    assert "SECURITY_AUTH" in triggered
    assert "COST_FINOPS" in triggered
    sub_audits = summary["required_sub_audits"]
    assert isinstance(sub_audits, list)
    sub_ids = {item["sub_audit"] for item in sub_audits}
    assert {"sec-authz", "finops-bounds"}.issubset(sub_ids)

    findings = summary["findings"]
    assert isinstance(findings, list)
    rules_hit = {item["rule_id"] for item in findings}
    assert {
        "llm_or_paid_api_in_loop",
        "n_plus_one_query_in_loop",
        "unbounded_sql_select",
        "aggressive_polling_or_egress",
        "unbounded_concurrency_fanout",
    }.issubset(rules_hit)

    by_rule_file = {(item["rule_id"], item["file"]): item["line"] for item in findings}
    assert by_rule_file[("llm_or_paid_api_in_loop", "internal/ai/batch.py")] == 3
    assert by_rule_file[("n_plus_one_query_in_loop", "internal/ai/batch.py")] == 4
    assert by_rule_file[("unbounded_sql_select", "internal/ai/batch.py")] == 4
    assert by_rule_file[("aggressive_polling_or_egress", "web/poller.ts")] == 2
    assert by_rule_file[("unbounded_concurrency_fanout", "web/poller.ts")] == 3
    assert (
        by_rule_file[("aggressive_polling_or_egress", "internal/worker/fanout.go")] == 6
    )
    assert (
        by_rule_file[("unbounded_concurrency_fanout", "internal/worker/fanout.go")] == 8
    )

    artifact_dir = tmp_path / ".arc" / "artifacts" / "audit-smoke" / "cost-risk"
    assert (artifact_dir / "cost-risk-summary.json").is_file()
    assert (artifact_dir / "cost-risk-report.md").is_file()
    report_md = (artifact_dir / "cost-risk-report.md").read_text(encoding="utf-8")
    assert "MODE_3_DEEP_SECURITY_COST_AUDIT" in report_md
    assert "internal/ai/batch.py:3" in report_md


def test_guarded_patterns_and_test_files_produce_zero_findings(tmp_path: Path) -> None:
    _init_git_repo(tmp_path)

    safe_py = tmp_path / "src" / "safe_service.py"
    safe_py.parent.mkdir(parents=True, exist_ok=True)
    safe_py.write_text(
        "def single_call(client):\n"
        '    return client.chat.completions.create(model="gpt-4o-mini", max_tokens=256, messages=[])\n\n'
        'COUNT_SQL = "SELECT COUNT(*) FROM articles"\n',
        encoding="utf-8",
    )

    safe_go = tmp_path / "src" / "safe_pool.go"
    safe_go.write_text(
        "package src\n\n"
        "func RunBounded(g Group, items []string) {\n"
        "    g.SetLimit(4)\n"
        "    for _, item := range items {\n"
        "        go func(v string) { _ = v }(item)\n"
        "    }\n"
        "}\n",
        encoding="utf-8",
    )

    safe_ts = tmp_path / "src" / "safe_poll.ts"
    safe_ts.write_text(
        'export const id = setInterval(() => fetch("/health"), 15000);\n',
        encoding="utf-8",
    )

    ignored_test = tmp_path / "tests" / "test_ignore_me.py"
    ignored_test.parent.mkdir(parents=True, exist_ok=True)
    ignored_test.write_text(
        "def test_dummy(client):\n"
        "    for i in range(3):\n"
        '        client.chat.completions.create(model="gpt-4o", messages=[])\n',
        encoding="utf-8",
    )

    summary = _run_scanner(tmp_path, "--diff", "--json")
    scanned_files = summary["scanned_files"]
    assert isinstance(scanned_files, list)
    assert summary["finding_count"] == 0
    assert "tests/test_ignore_me.py" not in scanned_files


def test_denoised_ui_helpers_and_sql_only_sub_audit_dispatch(tmp_path: Path) -> None:
    _init_git_repo(tmp_path)

    # 1. UI design tokens, sort order, delete button, and safe 15s polling MUST stay MODE_2_ONLY.
    (tmp_path / "web").mkdir(parents=True, exist_ok=True)
    (tmp_path / "web" / "design_token.ts").write_text(
        'export const colorToken = "#111827";\n', encoding="utf-8"
    )
    (tmp_path / "web" / "sort_order.ts").write_text(
        "export const orderByName = (a: string, b: string) => a.localeCompare(b);\n",
        encoding="utf-8",
    )
    (tmp_path / "web" / "delete_button.tsx").write_text(
        "export function DeleteButton() { return <button type='button'>Remove</button>; }\n",
        encoding="utf-8",
    )
    (tmp_path / "web" / "safe_clock.ts").write_text(
        "export const timer = setInterval(() => console.log('tick'), 15000);\n",
        encoding="utf-8",
    )

    ui_summary = _run_scanner(tmp_path, "--diff", "--json")
    assert ui_summary["review_routing"] == "MODE_2_LIVE_ACCEPTANCE_ONLY"
    assert ui_summary["triggered_domains"] == []
    assert ui_summary["required_sub_audits"] == []
    assert ui_summary["finding_count"] == 0

    # 2. Adding an unbounded SQL SELECT ONLY dispatches finops-bounds (NOT sec-authz).
    (tmp_path / "internal").mkdir(parents=True, exist_ok=True)
    (tmp_path / "internal" / "catalog_repo.go").write_text(
        'package internal\nconst q = "SELECT id, title FROM articles"\n',
        encoding="utf-8",
    )
    sql_summary = _run_scanner(tmp_path, "--diff", "--json")
    assert sql_summary["review_routing"] == "MODE_3_DEEP_SECURITY_COST_AUDIT"
    sub_audits = sql_summary["required_sub_audits"]
    assert isinstance(sub_audits, list)
    assert [item["sub_audit"] for item in sub_audits] == ["finops-bounds"]
