#!/usr/bin/env python3
"""Diff risk-tier triage & static Cost / FinOps runaway scanner for arc-audit."""

from __future__ import annotations

import argparse
import json
import os
import re
import subprocess
import sys
from dataclasses import asdict, dataclass
from datetime import datetime, timezone
from pathlib import Path
from typing import TypedDict

SKIP_DIRS = {
    ".git",
    ".arc",
    ".venv",
    "venv",
    "node_modules",
    "vendor",
    "dist",
    "build",
    "target",
    ".next",
    ".nuxt",
    ".mypy_cache",
    ".pytest_cache",
    ".ruff_cache",
    "__pycache__",
    "testdata",
    "fixtures",
    "__tests__",
    "tests",
    "test",
}

CODE_EXTENSIONS = {".go", ".ts", ".tsx", ".js", ".jsx", ".py", ".rs", ".sql"}

RISK_DOMAIN_PATTERNS: dict[str, tuple[re.Pattern[str], re.Pattern[str]]] = {
    "SECURITY_AUTH": (
        re.compile(
            r"(^|/)(auth|authn|authz|jwt|oauth|oidc|rbac|acl|perm|permission|secret|crypto|"
            r"cipher|(?:auth|access|refresh|id|csrf|api|session|bearer)[_-]?token|"
            r"session|webhook|hmac|csrf|cors|sso|login|passwd|password|iam|"
            r"\.github/workflows|\.cnb\.yml|dockerfile)(/|$|\.|[_-])",
            re.IGNORECASE,
        ),
        re.compile(
            r"\b(jwt|oauth|rbac|hmac|bcrypt|argon2|scrypt|x509|tls\.Config|"
            r"InsecureSkipVerify|pull_request_target|Authorization|SetCookie|"
            r"verifySignature|VerifyToken|ParseWithClaims|checkPermission|"
            r"sudo|chmod\s+777|eval\(|exec\.Command)\b",
            re.IGNORECASE,
        ),
    ),
    "COST_FINOPS": (
        re.compile(
            r"(^|/)(llm|openai|anthropic|genai|gemini|bedrock|vertex|embedding|ai[_-]|"
            r"billing|stripe|alipay|wechatpay|payment|sms|twilio|ocr|s3|oss|gcs|r2|"
            r"cdn|egress|queue|mq|kafka|sqs|cron|scheduler|worker|poller)(/|$|\.|[_-])",
            re.IGNORECASE,
        ),
        re.compile(
            r"\b(openai|anthropic|genai|bedrock|CreateChatCompletion|chat\.completions|"
            r"messages\.create|responses\.create|generate_content|generateContent|"
            r"embeddings\.create|send_sms|SendSms|sendSms|twilio|stripe\.|"
            r"PutObject|GetObject)\b",
            re.IGNORECASE,
        ),
    ),
    "MONEY_LEDGER": (
        re.compile(
            r"(^|/)(wallet|balance|ledger|(?<!sort[_-])(?<!display[_-])(?<!tab[_-])(?<!z[_-])(?<!byte[_-])order(?!s?[_-]?by)|"
            r"refund|coupon|voucher|price|pricing|discount|quota|credit|invoice|checkout|withdraw|transfer|settlement)(/|$|\.|[_-])",
            re.IGNORECASE,
        ),
        re.compile(
            r"\b(wallet|balance|ledger|refund|coupon|voucher|discount_amount|"
            r"unit_price|total_price|charge_amount|deduct|credit_limit|withdraw|"
            r"settlement|checkout)\b",
            re.IGNORECASE,
        ),
    ),
    "DESTRUCTIVE_DATA": (
        re.compile(
            r"(^|/)(purge|uninstall|destroy|wipe|drop|truncate|migration|migrations)(/|$|\.|[_-])",
            re.IGNORECASE,
        ),
        re.compile(
            r"\b(DROP\s+TABLE|DROP\s+DATABASE|DROP\s+COLUMN|TRUNCATE\s+TABLE|DELETE\s+FROM|"
            r"os\.RemoveAll|shutil\.rmtree|fs\.rmSync|rm\s+-rf)\b",
            re.IGNORECASE,
        ),
    ),
}

LLM_CALL_RE = re.compile(
    r"(chat\.completions\.create|responses\.create|messages\.create|"
    r"generate_content|generateContent|CreateChatCompletion|"
    r"embeddings\.create|CreateEmbeddings|invoke_model|InvokeModel)",
)
PAID_API_CALL_RE = re.compile(
    r"(chat\.completions\.create|responses\.create|messages\.create|"
    r"generate_content|generateContent|CreateChatCompletion|"
    r"embeddings\.create|CreateEmbeddings|invoke_model|InvokeModel|"
    r"send_sms|sendSms|SendSms|twilio\.|ocr_recognize|RecognizeGeneral|"
    r"openai\.[A-Za-z_]+\(|anthropic\.[A-Za-z_]+\()",
)
LLM_BUDGET_RE = re.compile(
    r"\b(max_tokens|maxTokens|MaxTokens|max_output_tokens|maxOutputTokens|"
    r"max_completion_tokens|maxCompletionTokens|maxSteps|max_steps|max_turns)\b"
)

DB_CALL_RE = re.compile(
    r"(\.(Query|QueryRow|QueryContext|QueryRowContext|Exec|ExecContext|"
    r"Find|First|Take|Select|Get|Raw|Where)\s*\(|"
    r"\bprisma\.[a-zA-Z0-9_]+\.(findMany|findFirst|findUnique|create|update|delete|upsert)\s*\(|"
    r"\b(cursor|session|conn|tx|db)\.(execute|query|fetchone|fetchall|get|all|run)\s*\()"
)

SQL_SELECT_RE = re.compile(r"\bSELECT\b.+\bFROM\b", re.IGNORECASE)
SQL_BOUND_RE = re.compile(
    r"\b(LIMIT|FETCH\s+FIRST|TOP\s+\d+|ROWNUM|OFFSET)\b", re.IGNORECASE
)
SQL_AGGREGATE_RE = re.compile(
    r"\bSELECT\s+(DISTINCT\s+)?(COUNT|SUM|MAX|MIN|AVG|EXISTS)\s*\(|\bSELECT\s+1\b",
    re.IGNORECASE,
)
SQL_SINGLE_PK_RE = re.compile(
    r"\bWHERE\s+(?:[a-zA-Z0-9_\"`]+\.)?(?:id|uuid|slug|email|code)\s*=\s*(?:[?$:@%'\"]|\w+)"
    r"(?!.*\b(?:OR|IN\s*\(|LIKE)\b)",
    re.IGNORECASE,
)

SET_INTERVAL_MS_RE = re.compile(r"\bsetInterval\s*\(")
INTERVAL_TRAILING_MS_RE = re.compile(r",\s*(\d+(?:_\d+)*)\s*\)")
GO_TICKER_RE = re.compile(r"\btime\.(NewTicker|Tick)\s*\(([^)]+)\)")
PY_SLEEP_RE = re.compile(r"\b(?:time|asyncio)\.sleep\s*\(\s*([0-9]+(?:\.[0-9]+)?)\s*\)")

GO_GOROUTINE_RE = re.compile(r"\bgo\s+func\s*\(")
GO_LIMIT_GUARD_RE = re.compile(
    r"\b(SetLimit|semaphore|NewWeighted|workerPool|WorkerPool)\b|sem\s*<-|<-\s*sem"
)
PROMISE_ALL_RE = re.compile(r"\bPromise\.all\s*\(")
JS_MAP_RE = re.compile(r"\.map\s*\(")
JS_LIMIT_GUARD_RE = re.compile(r"\b(pLimit|p_limit|p-limit|chunk|batch|Semaphore)\b")
IO_HINT_RE = re.compile(
    r"\b(fetch|axios|http|openai|anthropic|prisma|query|client|request|send|post|get)\b",
    re.IGNORECASE,
)
PY_GATHER_COMP_RE = re.compile(r"\basyncio\.gather\s*\(\s*\*\s*[\[(].*\bfor\b")
PY_SEM_GUARD_RE = re.compile(r"\bSemaphore\s*\(")

PY_LOOP_RE = re.compile(r"^\s*(async\s+)?(for|while)\b.*:\s*(#.*)?$")
BRACE_LOOP_RE = re.compile(r"\b(for|while)\b")


@dataclass
class Finding:
    rule_id: str
    severity: str
    category: str
    file: str
    line: int
    snippet: str
    message: str
    remedy: str


class RiskTrigger(TypedDict):
    domain: str
    kind: str
    file: str
    line: int
    evidence: str


class SubAuditDispatch(TypedDict):
    sub_audit: str
    domain: str
    scope_title: str
    commands: list[str]
    playbook_ref: str
    focus: str


class ScanSummary(TypedDict):
    project_path: str
    generated_at: str
    scan_mode: str
    diff_base: str | None
    scanned_file_count: int
    scanned_files: list[str]
    review_routing: str
    recommendation: str
    triggered_domains: list[str]
    required_sub_audits: list[SubAuditDispatch]
    risk_triggers: list[RiskTrigger]
    finding_count: int
    severity_counts: dict[str, int]
    findings: list[dict[str, object]]


SUB_AUDIT_CATALOG: dict[str, SubAuditDispatch] = {
    "SECURITY_AUTH": {
        "sub_audit": "sec-authz",
        "domain": "SECURITY_AUTH",
        "scope_title": "Security, AuthN/AuthZ, Secrets & Webhook Audit",
        "commands": [
            "python3 ~/.agents/skills/arc-audit/scripts/security-scan.py . --mode quick --task-slug <slug>"
        ],
        "playbook_ref": "references/appsec-and-review.md §§1-3",
        "focus": "Verify tenant/object ownership (IDOR), privileged role gates, webhook HMAC/replay, SSRF, and secrets.",
    },
    "MONEY_LEDGER": {
        "sub_audit": "money-cas",
        "domain": "MONEY_LEDGER",
        "scope_title": "Money, Pricing & Concurrent CAS/Idempotency Audit",
        "commands": [],
        "playbook_ref": "references/appsec-and-review.md §3 (Money & State)",
        "focus": "Verify server-side price/amount source of truth, WHERE status = ? CAS / row locks, and idempotency keys.",
    },
    "COST_FINOPS": {
        "sub_audit": "finops-bounds",
        "domain": "COST_FINOPS",
        "scope_title": "Cost, Billing & FinOps Runaway Bounds Audit",
        "commands": [],
        "playbook_ref": "references/appsec-and-review.md §5",
        "focus": "Verify LLM max_tokens/maxSteps & spend caps, loop batching (N+1), SQL LIMIT/indexes, >=5s backoff, and concurrency semaphores.",
    },
    "DESTRUCTIVE_DATA": {
        "sub_audit": "destructive-ddl",
        "domain": "DESTRUCTIVE_DATA",
        "scope_title": "Destructive Data Ops & Zero-Downtime DDL Audit",
        "commands": [],
        "playbook_ref": "skills/arc-code/references/refactor-and-db.md & _shared/debugging.md §2",
        "focus": "Verify Expand-Migrate-Contract zero-downtime DDL, WHERE predicate scoping, non-atomic deletion safety, and rollback path.",
    },
}


def utc_now() -> str:
    return datetime.now(timezone.utc).isoformat().replace("+00:00", "Z")


def is_test_or_ignored_path(rel_path: str) -> bool:
    parts = Path(rel_path).parts
    if any(part in SKIP_DIRS for part in parts):
        return True
    name = Path(rel_path).name.lower()
    if (
        name.endswith("_test.go")
        or name.startswith("test_")
        or name.endswith("_test.py")
        or ".test." in name
        or ".spec." in name
        or name.endswith("_test.rs")
    ):
        return True
    return False


def is_comment_line(line: str, ext: str) -> bool:
    stripped = line.strip()
    if not stripped:
        return True
    if ext == ".py":
        return stripped.startswith("#")
    if ext == ".sql":
        return stripped.startswith("--") or stripped.startswith("/*")
    return (
        stripped.startswith("//")
        or stripped.startswith("/*")
        or stripped.startswith("*")
    )


def strip_inline_comment(line: str, ext: str) -> str:
    if ext == ".py":
        return re.sub(r"#.*$", "", line)
    if ext == ".sql":
        return re.sub(r"--.*$", "", line)
    return re.sub(r"//.*$", "", line)


def parse_go_duration_ms(expr: str) -> float | None:
    expr = expr.strip()
    m_mult = re.search(
        r"(\d+(?:\.\d+)?)\s*\*\s*time\.(Nanosecond|Microsecond|Millisecond|Second|Minute|Hour)",
        expr,
    )
    if m_mult:
        val = float(m_mult.group(1))
        unit = m_mult.group(2)
        return (
            val
            * {
                "Nanosecond": 1e-6,
                "Microsecond": 1e-3,
                "Millisecond": 1.0,
                "Second": 1000.0,
                "Minute": 60_000.0,
                "Hour": 3_600_000.0,
            }[unit]
        )
    m_unit = re.fullmatch(
        r"time\.(Nanosecond|Microsecond|Millisecond|Second|Minute|Hour)", expr
    )
    if m_unit:
        return {
            "Nanosecond": 1e-6,
            "Microsecond": 1e-3,
            "Millisecond": 1.0,
            "Second": 1000.0,
            "Minute": 60_000.0,
            "Hour": 3_600_000.0,
        }[m_unit.group(1)]
    return None


def compute_loop_lines(lines: list[str], ext: str) -> set[int]:
    loop_lines: set[int] = set()
    if ext == ".sql":
        return loop_lines

    if ext == ".py":
        stack: list[int] = []
        for idx, raw in enumerate(lines, start=1):
            stripped = raw.strip()
            if not stripped or stripped.startswith("#"):
                continue
            indent = len(raw) - len(raw.lstrip(" \t"))
            while stack and indent <= stack[-1]:
                stack.pop()
            if stack:
                loop_lines.add(idx)
            if PY_LOOP_RE.match(raw):
                stack.append(indent)
        return loop_lines

    brace_depth = 0
    loop_depths: list[int] = []
    pending_loop = False
    for idx, raw in enumerate(lines, start=1):
        code = strip_inline_comment(raw, ext)
        stripped = code.strip()
        if not stripped:
            continue

        opens = code.count("{")
        closes = code.count("}")

        if loop_depths:
            loop_lines.add(idx)

        starts_loop = bool(BRACE_LOOP_RE.search(stripped)) and not stripped.startswith(
            ("import ", "type ", "func ")
        )
        if starts_loop and re.match(r"^(for|while)\b", stripped):
            if opens > 0:
                loop_depths.append(brace_depth + 1)
                pending_loop = False
            else:
                pending_loop = True
        elif pending_loop and opens > 0:
            loop_depths.append(brace_depth + 1)
            pending_loop = False

        brace_depth = max(0, brace_depth + opens - closes)
        while loop_depths and brace_depth < loop_depths[-1]:
            loop_depths.pop()

    return loop_lines


def scan_file_cost_hazards(
    path: Path, rel_path: str, allowed_lines: set[int] | None = None
) -> list[Finding]:
    ext = path.suffix.lower()
    if ext not in CODE_EXTENSIONS or is_test_or_ignored_path(rel_path):
        return []
    try:
        text = path.read_text(encoding="utf-8", errors="replace")
    except OSError:
        return []

    lines = text.splitlines()
    loop_lines = compute_loop_lines(lines, ext)
    findings: list[Finding] = []
    has_go_limit = bool(GO_LIMIT_GUARD_RE.search(text))
    has_js_limit = bool(JS_LIMIT_GUARD_RE.search(text))
    has_py_sem = bool(PY_SEM_GUARD_RE.search(text))

    def line_selected(line_no: int, window_end: int | None = None) -> bool:
        if allowed_lines is None:
            return True
        hi = window_end if window_end is not None else line_no
        return any(ln in allowed_lines for ln in range(max(1, line_no - 1), hi + 2))

    for idx, raw in enumerate(lines, start=1):
        if is_comment_line(raw, ext):
            continue
        code = strip_inline_comment(raw, ext)
        snippet = raw.strip()[:140]
        window_hi = min(len(lines), idx + 12)
        window_text = "\n".join(lines[idx - 1 : window_hi])

        # 1. LLM / paid API calls inside loops or missing explicit budget cap
        if PAID_API_CALL_RE.search(code) and line_selected(idx):
            if idx in loop_lines:
                findings.append(
                    Finding(
                        rule_id="llm_or_paid_api_in_loop",
                        severity="high",
                        category="COST_FINOPS",
                        file=rel_path,
                        line=idx,
                        snippet=snippet,
                        message="LLM or paid external API call executes inside a loop without batching or spend cap.",
                        remedy="Batch requests, cap iterations/tokens, and enforce per-request budget + circuit breaker.",
                    )
                )
            elif LLM_CALL_RE.search(code) and not LLM_BUDGET_RE.search(window_text):
                findings.append(
                    Finding(
                        rule_id="llm_or_paid_api_in_loop",
                        severity="medium",
                        category="COST_FINOPS",
                        file=rel_path,
                        line=idx,
                        snippet=snippet,
                        message="LLM generation call has no explicit max_tokens / max_output_tokens / maxSteps budget cap.",
                        remedy="Set an explicit token and step ceiling (e.g. max_tokens / max_output_tokens / maxSteps) and timeout.",
                    )
                )

        # 2. N+1 database/ORM query inside a loop
        if idx in loop_lines and DB_CALL_RE.search(code) and line_selected(idx):
            findings.append(
                Finding(
                    rule_id="n_plus_one_query_in_loop",
                    severity="high",
                    category="COST_FINOPS",
                    file=rel_path,
                    line=idx,
                    snippet=snippet,
                    message="Database/ORM query executes inside a loop (N+1 IOPS and latency amplification risk).",
                    remedy="Batch with IN/ANY/JOIN or bulk upsert outside the loop.",
                )
            )

        # 3. Unbounded SQL SELECT missing LIMIT
        if SQL_SELECT_RE.search(code) and line_selected(idx, min(len(lines), idx + 4)):
            stmt_window = " ".join(lines[idx - 1 : min(len(lines), idx + 5)])
            if (
                not SQL_BOUND_RE.search(stmt_window)
                and not SQL_AGGREGATE_RE.search(stmt_window)
                and not SQL_SINGLE_PK_RE.search(stmt_window)
            ):
                findings.append(
                    Finding(
                        rule_id="unbounded_sql_select",
                        severity="medium",
                        category="COST_FINOPS",
                        file=rel_path,
                        line=idx,
                        snippet=snippet,
                        message="SQL SELECT has no LIMIT/pagination guard and may scan unbounded rows.",
                        remedy="Add keyset/LIMIT pagination or verify the query is strictly single-row by primary key.",
                    )
                )

        # 4. Aggressive polling / tight ticker / tight sleep loop
        if ext in {".ts", ".tsx", ".js", ".jsx"} and SET_INTERVAL_MS_RE.search(code):
            poll_window = " ".join(lines[idx - 1 : min(len(lines), idx + 8)])
            m_ms = INTERVAL_TRAILING_MS_RE.search(poll_window)
            if m_ms and line_selected(idx, min(len(lines), idx + 8)):
                ms_val = int(m_ms.group(1).replace("_", ""))
                if ms_val < 5000:
                    findings.append(
                        Finding(
                            rule_id="aggressive_polling_or_egress",
                            severity="medium",
                            category="COST_FINOPS",
                            file=rel_path,
                            line=idx,
                            snippet=snippet,
                            message=f"setInterval polls every {ms_val}ms (< 5000ms), risking API/egress/DB load storms.",
                            remedy="Increase interval >= 5000ms, pause when tab hidden, or switch to SSE/WebSocket push.",
                        )
                    )
        elif ext == ".go":
            m_tick = GO_TICKER_RE.search(code)
            if m_tick and line_selected(idx):
                go_ms = parse_go_duration_ms(m_tick.group(2))
                if go_ms is not None and go_ms < 5000:
                    findings.append(
                        Finding(
                            rule_id="aggressive_polling_or_egress",
                            severity="medium",
                            category="COST_FINOPS",
                            file=rel_path,
                            line=idx,
                            snippet=snippet,
                            message=f"time.{m_tick.group(1)} fires every {int(go_ms)}ms (< 5000ms), risking polling/egress storms.",
                            remedy="Use backoff or event-driven triggers, or raise ticker interval >= 5s with jitter.",
                        )
                    )
        elif ext == ".py" and idx in loop_lines:
            m_sleep = PY_SLEEP_RE.search(code)
            if m_sleep and line_selected(idx):
                sec_val = float(m_sleep.group(1))
                if sec_val < 5.0:
                    findings.append(
                        Finding(
                            rule_id="aggressive_polling_or_egress",
                            severity="medium",
                            category="COST_FINOPS",
                            file=rel_path,
                            line=idx,
                            snippet=snippet,
                            message=f"Loop sleeps only {sec_val}s (< 5s), risking tight polling and quota exhaustion.",
                            remedy="Use exponential backoff, event subscriptions, or >= 5s interval with jitter.",
                        )
                    )

        # 5. Unbounded concurrency fan-out
        if ext == ".go" and idx in loop_lines and GO_GOROUTINE_RE.search(code):
            if not has_go_limit and line_selected(idx):
                findings.append(
                    Finding(
                        rule_id="unbounded_concurrency_fanout",
                        severity="high",
                        category="COST_FINOPS",
                        file=rel_path,
                        line=idx,
                        snippet=snippet,
                        message="Loop spawns unbounded goroutines without errgroup.SetLimit or semaphore cap.",
                        remedy="Bound concurrency via errgroup.SetLimit(n) or a buffered semaphore channel.",
                    )
                )
        elif ext in {".ts", ".tsx", ".js", ".jsx"} and PROMISE_ALL_RE.search(code):
            fan_window = "\n".join(lines[idx - 1 : min(len(lines), idx + 5)])
            if (
                JS_MAP_RE.search(fan_window)
                and IO_HINT_RE.search(fan_window)
                and not has_js_limit
                and line_selected(idx, min(len(lines), idx + 5))
            ):
                findings.append(
                    Finding(
                        rule_id="unbounded_concurrency_fanout",
                        severity="high",
                        category="COST_FINOPS",
                        file=rel_path,
                        line=idx,
                        snippet=snippet,
                        message="Promise.all(...map(...)) fans out unbounded network/DB/API calls.",
                        remedy="Chunk batches or bound concurrency (e.g. concurrency queue / p-limit).",
                    )
                )
        elif ext == ".py" and PY_GATHER_COMP_RE.search(code):
            if not has_py_sem and line_selected(idx):
                findings.append(
                    Finding(
                        rule_id="unbounded_concurrency_fanout",
                        severity="high",
                        category="COST_FINOPS",
                        file=rel_path,
                        line=idx,
                        snippet=snippet,
                        message="asyncio.gather fans out unbounded tasks without asyncio.Semaphore.",
                        remedy="Guard concurrent I/O coroutines with asyncio.Semaphore(limit).",
                    )
                )

    return findings


def git_run(root: Path, args: list[str]) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        ["git", "-C", str(root), *args],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        check=False,
    )


def parse_unified_diff(diff_text: str) -> dict[str, dict[int, str]]:
    """Return {rel_path: {new_line_no: added_line_text}} for added/modified lines."""
    changes: dict[str, dict[int, str]] = {}
    current_file: str | None = None
    current_line = 0
    hunk_re = re.compile(r"^@@ -\d+(?:,\d+)? \+(\d+)(?:,\d+)? @@")

    for raw in diff_text.splitlines():
        if raw.startswith("+++ b/"):
            current_file = raw[6:].strip()
            changes.setdefault(current_file, {})
            continue
        if raw.startswith("+++ /dev/null"):
            current_file = None
            continue
        if current_file is None:
            continue
        m_hunk = hunk_re.match(raw)
        if m_hunk:
            current_line = int(m_hunk.group(1))
            continue
        if raw.startswith("+") and not raw.startswith("+++"):
            changes[current_file][current_line] = raw[1:]
            current_line += 1
        elif not raw.startswith("-"):
            current_line += 1
    return changes


def collect_diff_targets(root: Path, base_ref: str) -> dict[str, dict[int, str]]:
    merged: dict[str, dict[int, str]] = {}
    has_head = git_run(root, ["rev-parse", "--verify", base_ref]).returncode == 0
    if has_head:
        res = git_run(root, ["diff", "--unified=0", "--no-color", base_ref])
        if res.returncode == 0 and res.stdout:
            merged.update(parse_unified_diff(res.stdout))
    else:
        res = git_run(root, ["diff", "--cached", "--unified=0", "--no-color"])
        if res.returncode == 0 and res.stdout:
            merged.update(parse_unified_diff(res.stdout))

    if base_ref == "HEAD":
        untracked = git_run(root, ["ls-files", "--others", "--exclude-standard"])
        if untracked.returncode == 0:
            for rel_str in untracked.stdout.splitlines():
                rel_str = rel_str.strip()
                if not rel_str or rel_str in merged:
                    continue
                fp = root / rel_str
                if not fp.is_file() or is_test_or_ignored_path(rel_str):
                    continue
                try:
                    lines = fp.read_text(
                        encoding="utf-8", errors="replace"
                    ).splitlines()
                except OSError:
                    continue
                merged[rel_str] = {i: line for i, line in enumerate(lines, start=1)}
    return merged


def collect_project_files(root: Path) -> list[str]:
    files: list[str] = []
    for current, dirs, filenames in os.walk(root):
        dirs[:] = sorted(
            d for d in dirs if d not in SKIP_DIRS and not d.startswith(".")
        )
        for fname in sorted(filenames):
            fp = Path(current) / fname
            rel_str = fp.relative_to(root).as_posix()
            if fp.suffix.lower() in CODE_EXTENSIONS and not is_test_or_ignored_path(
                rel_str
            ):
                files.append(rel_str)
    return files


def classify_risk_triggers(
    rel_path: str, added_lines: dict[int, str] | None
) -> list[RiskTrigger]:
    triggers: list[RiskTrigger] = []
    if is_test_or_ignored_path(rel_path):
        return triggers

    for domain, (path_re, content_re) in RISK_DOMAIN_PATTERNS.items():
        if path_re.search(rel_path):
            triggers.append(
                {
                    "domain": domain,
                    "kind": "path",
                    "file": rel_path,
                    "line": 1,
                    "evidence": f"high-risk path match: {rel_path}",
                }
            )
            continue
        if added_lines:
            for line_no, text in sorted(added_lines.items()):
                m = content_re.search(text)
                if m:
                    triggers.append(
                        {
                            "domain": domain,
                            "kind": "hunk",
                            "file": rel_path,
                            "line": line_no,
                            "evidence": f"matched '{m.group(0)}' in {rel_path}:{line_no}",
                        }
                    )
                    break
    return triggers


def run_scan(root: Path, diff_ref: str | None) -> ScanSummary:
    triggers: list[RiskTrigger] = []
    findings: list[Finding] = []
    scanned_files: list[str] = []

    if diff_ref is not None:
        mode = "diff"
        diff_map = collect_diff_targets(root, diff_ref)
        for rel_path in sorted(diff_map.keys()):
            if is_test_or_ignored_path(rel_path):
                continue
            fp = root / rel_path
            if not fp.is_file():
                continue
            scanned_files.append(rel_path)
            added = diff_map[rel_path]
            triggers.extend(classify_risk_triggers(rel_path, added))
            allowed = set(added.keys()) if added else None
            findings.extend(scan_file_cost_hazards(fp, rel_path, allowed_lines=allowed))
    else:
        mode = "project"
        for rel_path in collect_project_files(root):
            fp = root / rel_path
            scanned_files.append(rel_path)
            try:
                lines = fp.read_text(encoding="utf-8", errors="replace").splitlines()
            except OSError:
                continue
            line_map = {i: line for i, line in enumerate(lines, start=1)}
            triggers.extend(classify_risk_triggers(rel_path, line_map))
            findings.extend(scan_file_cost_hazards(fp, rel_path, allowed_lines=None))

    triggered_domains = sorted({str(item["domain"]) for item in triggers})
    if findings and "COST_FINOPS" not in triggered_domains:
        triggered_domains.append("COST_FINOPS")
        triggered_domains.sort()

    required_sub_audits: list[SubAuditDispatch] = [
        SUB_AUDIT_CATALOG[d] for d in triggered_domains if d in SUB_AUDIT_CATALOG
    ]

    if triggered_domains or findings:
        routing = "MODE_3_DEEP_SECURITY_COST_AUDIT"
        sub_ids = ", ".join(item["sub_audit"] for item in required_sub_audits)
        recommendation = (
            "Targeted high-risk signals detected "
            f"({', '.join(triggered_domains)}). Run ONLY the dispatched Mode 3 sub-audit(s): "
            f"[{sub_ids}] alongside Mode 2 live acceptance."
        )
    else:
        routing = "MODE_2_LIVE_ACCEPTANCE_ONLY"
        recommendation = (
            "No security, money, destructive data, or cost/FinOps risk signals detected. "
            "Skip traditional line-by-line static code review and run Mode 2 clean-context live acceptance "
            "(Browser Use / Computer Use / CLI+API+DB with screenshots and structured report)."
        )

    severity_counts: dict[str, int] = {}
    for item in findings:
        severity_counts[item.severity] = severity_counts.get(item.severity, 0) + 1

    return {
        "project_path": str(root),
        "generated_at": utc_now(),
        "scan_mode": mode,
        "diff_base": diff_ref,
        "scanned_file_count": len(scanned_files),
        "scanned_files": scanned_files,
        "review_routing": routing,
        "recommendation": recommendation,
        "triggered_domains": triggered_domains,
        "required_sub_audits": required_sub_audits,
        "risk_triggers": triggers,
        "finding_count": len(findings),
        "severity_counts": severity_counts,
        "findings": [asdict(item) for item in findings],
    }


def render_markdown(summary: ScanSummary) -> str:
    sub_ids = [item["sub_audit"] for item in summary["required_sub_audits"]]
    lines = [
        "# Cost & Risk Triage Report",
        "",
        f"- Project: `{summary['project_path']}`",
        f"- Generated: `{summary['generated_at']}`",
        f"- Scan Mode: `{summary['scan_mode']}`"
        + (f" (`--diff {summary['diff_base']}`)" if summary["diff_base"] else ""),
        f"- Scanned Files: `{summary['scanned_file_count']}`",
        f"- Review Routing: **`{summary['review_routing']}`**",
        f"- Triggered Domains: `{', '.join(summary['triggered_domains']) or 'none'}`",
        f"- Dispatched Sub-Audits: `{', '.join(sub_ids) or 'none'}`",
        f"- Static Cost/FinOps Findings: `{summary['finding_count']}`",
        "",
        f"> {summary['recommendation']}",
        "",
        "## Dispatched Mode 3 Sub-Audits",
        "",
    ]
    sub_audits = summary["required_sub_audits"]
    if sub_audits:
        lines.extend(
            [
                "| Sub-Audit | Domain | Playbook | Focus |",
                "| --- | --- | --- | --- |",
            ]
        )
        for sa in sub_audits:
            lines.append(
                f"| `{sa['sub_audit']}` | `{sa['domain']}` | `{sa['playbook_ref']}` | {sa['focus']} |"
            )
    else:
        lines.append("None — proceed directly to Mode 2 live acceptance.")

    lines.extend(["", "## Risk-Tier Triggers", ""])
    triggers = summary["risk_triggers"]
    if triggers:
        lines.extend(
            ["| Domain | Kind | Location | Evidence |", "| --- | --- | --- | --- |"]
        )
        for t in triggers:
            lines.append(
                f"| `{t['domain']}` | `{t['kind']}` | `{t['file']}:{t['line']}` | {t['evidence']} |"
            )
    else:
        lines.append("None — routine change suitable for Mode 2 live acceptance only.")

    lines.extend(["", "## Static Cost & FinOps Hazards", ""])
    findings = summary["findings"]
    if findings:
        lines.extend(
            [
                "| Severity | Rule | Location | Hazard | Remedy |",
                "| --- | --- | --- | --- | --- |",
            ]
        )
        for f in findings:
            lines.append(
                f"| `{f['severity']}` | `{f['rule_id']}` | `{f['file']}:{f['line']}` | {f['message']} | {f['remedy']} |"
            )
    else:
        lines.append("No static cost/FinOps hazards detected in checked scope.")

    return "\n".join(lines) + "\n"


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Triage diffs between Mode 2 live acceptance and Mode 3 deep security/cost audit, and detect static Cost/FinOps hazards."
    )
    parser.add_argument(
        "project_path",
        nargs="?",
        default=".",
        help="Path to the project repository (default: current directory).",
    )
    parser.add_argument(
        "--diff",
        nargs="?",
        const="HEAD",
        default=None,
        metavar="BASE_REF",
        help="Scan only files/hunks changed against BASE_REF (defaults to HEAD + untracked files when passed without value).",
    )
    parser.add_argument(
        "--task-slug",
        default=None,
        help="When provided, persist JSON and Markdown reports under .arc/artifacts/<slug>/cost-risk/.",
    )
    parser.add_argument(
        "--json",
        action="store_true",
        help="Print structured JSON summary to stdout instead of Markdown.",
    )
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv if argv is not None else sys.argv[1:])
    root = Path(args.project_path).expanduser().resolve()
    if not root.is_dir():
        print(f"error: project path does not exist: {root}", file=sys.stderr)
        return 2

    summary = run_scan(root, args.diff)
    markdown = render_markdown(summary)

    if args.task_slug:
        out_dir = root / ".arc" / "artifacts" / args.task_slug / "cost-risk"
        out_dir.mkdir(parents=True, exist_ok=True)
        (out_dir / "cost-risk-summary.json").write_text(
            json.dumps(summary, indent=2, ensure_ascii=False) + "\n", encoding="utf-8"
        )
        (out_dir / "cost-risk-report.md").write_text(markdown, encoding="utf-8")

    if args.json:
        print(json.dumps(summary, indent=2, ensure_ascii=False))
    else:
        print(markdown, end="")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
