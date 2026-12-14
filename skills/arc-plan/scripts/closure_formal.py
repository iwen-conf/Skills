#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Formal extensions for check_closure.py (Python stdlib only).

Provides:
1. Zero-dependency YAML subset loader fallback when PyYAML is unavailable.
2. Safe AST expression evaluator for guards, arithmetic invariants, and variable effects.
3. R22 Tarjan SCC livelock & weak-fairness liveness verification.
4. Exporters to TLA+ (.tla + .cfg), Quint (.qnt), and arc-verify 6D Storyline (.story.yaml).
"""

from __future__ import annotations

import ast
import collections
import copy
import json
import re
from typing import Any


# ----------------------------------------------------------------- Zero-dep YAML Fallback
def _strip_comment(line: str) -> str:
    in_single = False
    in_double = False
    escaped = False
    for idx, ch in enumerate(line):
        if escaped:
            escaped = False
            continue
        if ch == "\\" and in_double:
            escaped = True
            continue
        if ch == "'" and not in_double:
            in_single = not in_single
        elif ch == '"' and not in_single:
            in_double = not in_double
        elif ch == "#" and not in_single and not in_double:
            if idx == 0 or line[idx - 1].isspace():
                return line[:idx]
    return line


def _split_top_level(text: str, sep: str = ",") -> list[str]:
    parts: list[str] = []
    cur: list[str] = []
    depth = 0
    in_s = False
    in_d = False
    esc = False
    for ch in text:
        if esc:
            cur.append(ch)
            esc = False
            continue
        if ch == "\\" and in_d:
            cur.append(ch)
            esc = True
            continue
        if ch == "'" and not in_d:
            in_s = not in_s
            cur.append(ch)
            continue
        if ch == '"' and not in_s:
            in_d = not in_d
            cur.append(ch)
            continue
        if not in_s and not in_d:
            if ch in "[{":
                depth += 1
            elif ch in "]}":
                depth -= 1
            elif ch == sep and depth == 0:
                parts.append("".join(cur).strip())
                cur = []
                continue
        cur.append(ch)
    tail = "".join(cur).strip()
    if tail:
        parts.append(tail)
    return parts


def _find_colon(text: str) -> int:
    in_s = False
    in_d = False
    depth = 0
    esc = False
    for i, ch in enumerate(text):
        if esc:
            esc = False
            continue
        if ch == "\\" and in_d:
            esc = True
            continue
        if ch == "'" and not in_d:
            in_s = not in_s
        elif ch == '"' and not in_s:
            in_d = not in_d
        elif not in_s and not in_d:
            if ch in "[{":
                depth += 1
            elif ch in "]}":
                depth -= 1
            elif ch == ":" and depth == 0:
                if i + 1 == len(text) or text[i + 1].isspace():
                    return i
    return -1


def _parse_scalar(raw: str) -> Any:
    s = raw.strip()
    if s == "" or s in ("null", "Null", "NULL", "~"):
        return None
    if s in ("true", "True", "TRUE"):
        return True
    if s in ("false", "False", "FALSE"):
        return False
    if (s.startswith('"') and s.endswith('"')) or (
        s.startswith("'") and s.endswith("'")
    ):
        inner = s[1:-1]
        if s.startswith('"'):
            inner = inner.replace('\\"', '"').replace("\\n", "\n").replace("\\\\", "\\")
        return inner
    if s.startswith("[") and s.endswith("]"):
        body = s[1:-1].strip()
        if not body:
            return []
        return [_parse_scalar(p) for p in _split_top_level(body)]
    if s.startswith("{") and s.endswith("}"):
        body = s[1:-1].strip()
        if not body:
            return {}
        out: dict[str, Any] = {}
        for part in _split_top_level(body):
            ci = _find_colon(part)
            if ci < 0:
                raise ValueError(f"invalid inline mapping item: {part!r}")
            k = str(_parse_scalar(part[:ci]))
            v = _parse_scalar(part[ci + 1 :])
            out[k] = v
        return out
    if re.fullmatch(r"-?\d+", s):
        return int(s)
    if re.fullmatch(r"-?\d+\.\d+", s):
        return float(s)
    return s


def load_yaml_fallback(text: str) -> Any:
    """Parse standard closure YAML subset using Python stdlib only."""
    lines: list[tuple[int, str]] = []
    for raw in text.splitlines():
        cleaned = _strip_comment(raw).rstrip()
        if not cleaned.strip():
            continue
        indent = len(cleaned) - len(cleaned.lstrip(" "))
        lines.append((indent, cleaned.lstrip(" ")))
    if not lines:
        return {}

    def parse_block(idx: int, min_indent: int) -> tuple[Any, int]:
        if idx >= len(lines):
            return None, idx
        cur_indent, content = lines[idx]
        if cur_indent < min_indent:
            return None, idx
        if content == "-" or content.startswith("- "):
            return parse_seq(idx, cur_indent)
        return parse_map(idx, cur_indent)

    def parse_seq(idx: int, seq_indent: int) -> tuple[list[Any], int]:
        out: list[Any] = []
        while idx < len(lines):
            ind, content = lines[idx]
            if ind < seq_indent or not (content == "-" or content.startswith("- ")):
                break
            if ind > seq_indent:
                break
            rest = content[1:].strip()
            idx += 1
            if not rest:
                val, idx = parse_block(idx, seq_indent + 1)
                out.append(val)
                continue
            ci = _find_colon(rest)
            if ci > 0 and not (
                rest.startswith("{")
                or rest.startswith("[")
                or rest.startswith('"')
                or rest.startswith("'")
            ):
                item: dict[str, Any] = {}
                k = str(_parse_scalar(rest[:ci]))
                v_raw = rest[ci + 1 :].strip()
                if v_raw:
                    item[k] = _parse_scalar(v_raw)
                else:
                    item[k], idx = parse_block(idx, seq_indent + 2)
                if idx < len(lines) and lines[idx][0] > seq_indent:
                    extra, idx = parse_map(idx, lines[idx][0])
                    if isinstance(extra, dict):
                        item.update(extra)
                out.append(item)
            else:
                out.append(_parse_scalar(rest))
        return out, idx

    def parse_map(idx: int, map_indent: int) -> tuple[dict[str, Any], int]:
        out: dict[str, Any] = {}
        while idx < len(lines):
            ind, content = lines[idx]
            if ind < map_indent or ind > map_indent:
                break
            if content == "-" or content.startswith("- "):
                break
            ci = _find_colon(content)
            if ci < 0:
                raise ValueError(f"invalid YAML mapping line: {content!r}")
            k = str(_parse_scalar(content[:ci]))
            v_raw = content[ci + 1 :].strip()
            idx += 1
            if v_raw:
                out[k] = _parse_scalar(v_raw)
            else:
                if idx < len(lines) and lines[idx][0] > map_indent:
                    val, idx = parse_block(idx, lines[idx][0])
                    out[k] = val
                elif (
                    idx < len(lines)
                    and lines[idx][0] == map_indent
                    and (lines[idx][1] == "-" or lines[idx][1].startswith("- "))
                ):
                    val, idx = parse_seq(idx, map_indent)
                    out[k] = val
                else:
                    out[k] = None
        return out, idx

    root, _ = parse_block(0, 0)
    return root


# ----------------------------------------------------------------- Safe AST Evaluator
_ALLOWED_NODES = (
    ast.Expression,
    ast.BoolOp,
    ast.And,
    ast.Or,
    ast.BinOp,
    ast.Add,
    ast.Sub,
    ast.Mult,
    ast.FloorDiv,
    ast.Mod,
    ast.UnaryOp,
    ast.Not,
    ast.USub,
    ast.UAdd,
    ast.Compare,
    ast.Eq,
    ast.NotEq,
    ast.Lt,
    ast.LtE,
    ast.Gt,
    ast.GtE,
    ast.In,
    ast.NotIn,
    ast.Constant,
    ast.Name,
    ast.Load,
    ast.List,
    ast.Tuple,
    ast.Set,
)


_EXPR_LITERAL_MAP = {"true": "True", "false": "False", "null": "None"}
_RE_EXPR_WORD = re.compile(r"\b(?:true|false|null)\b")


def _normalize_expr_literals(raw: str) -> str:
    """Normalize &&/|| and bare true/false/null keywords outside quoted strings without mutating identifiers."""
    out: list[str] = []
    buf: list[str] = []
    i = 0
    n = len(raw)

    def _flush_code() -> None:
        if not buf:
            return
        seg = "".join(buf)
        buf.clear()
        seg = seg.replace("&&", " and ").replace("||", " or ")
        seg = _RE_EXPR_WORD.sub(lambda m: _EXPR_LITERAL_MAP[m.group(0)], seg)
        out.append(seg)

    while i < n:
        ch = raw[i]
        if ch in ("'", '"'):
            _flush_code()
            quote = ch
            lit = [ch]
            i += 1
            while i < n:
                c = raw[i]
                lit.append(c)
                if c == "\\" and i + 1 < n:
                    i += 1
                    lit.append(raw[i])
                    i += 1
                    continue
                i += 1
                if c == quote:
                    break
            out.append("".join(lit))
            continue
        buf.append(ch)
        i += 1
    _flush_code()
    return "".join(out)


def parse_safe_expr(expr: str) -> ast.Expression | None:
    """Parse a side-effect-free guard/invariant/effect expression via AST whitelist."""
    raw = (expr or "").strip()
    if not raw:
        return None
    normalized = _normalize_expr_literals(raw)
    try:
        tree = ast.parse(normalized, mode="eval")
    except SyntaxError:
        return None
    for node in ast.walk(tree):
        if not isinstance(node, _ALLOWED_NODES):
            return None
    return tree


def expr_identifiers(tree: ast.Expression) -> set[str]:
    return {
        node.id
        for node in ast.walk(tree)
        if isinstance(node, ast.Name) and node.id not in ("True", "False", "None")
    }


def eval_safe_tree(tree: ast.Expression, env: dict[str, Any]) -> Any:
    def _ev(node: ast.AST) -> Any:
        if isinstance(node, ast.Expression):
            return _ev(node.body)
        if isinstance(node, ast.Constant):
            return node.value
        if isinstance(node, ast.Name):
            if node.id == "True":
                return True
            if node.id == "False":
                return False
            if node.id == "None":
                return None
            if node.id in env:
                return env[node.id]
            return node.id
        if isinstance(node, ast.List):
            return [_ev(x) for x in node.elts]
        if isinstance(node, ast.Tuple):
            return tuple(_ev(x) for x in node.elts)
        if isinstance(node, ast.Set):
            return {_ev(x) for x in node.elts}
        if isinstance(node, ast.UnaryOp):
            val = _ev(node.operand)
            if isinstance(node.op, ast.Not):
                return not bool(val)
            if isinstance(node.op, ast.USub):
                return -val
            if isinstance(node.op, ast.UAdd):
                return +val
        if isinstance(node, ast.BoolOp):
            if isinstance(node.op, ast.And):
                for v in node.values:
                    if not bool(_ev(v)):
                        return False
                return True
            for v in node.values:
                if bool(_ev(v)):
                    return True
            return False
        if isinstance(node, ast.BinOp):
            left = _ev(node.left)
            right = _ev(node.right)
            if isinstance(node.op, ast.Add):
                return left + right
            if isinstance(node.op, ast.Sub):
                return left - right
            if isinstance(node.op, ast.Mult):
                return left * right
            if isinstance(node.op, ast.FloorDiv):
                return left // right
            if isinstance(node.op, ast.Mod):
                return left % right
        if isinstance(node, ast.Compare):
            left = _ev(node.left)
            for op, comp in zip(node.ops, node.comparators):
                right = _ev(comp)
                if isinstance(op, ast.Eq):
                    ok = left == right
                elif isinstance(op, ast.NotEq):
                    ok = left != right
                elif isinstance(op, ast.Lt):
                    ok = left < right
                elif isinstance(op, ast.LtE):
                    ok = left <= right
                elif isinstance(op, ast.Gt):
                    ok = left > right
                elif isinstance(op, ast.GtE):
                    ok = left >= right
                elif isinstance(op, ast.In):
                    ok = left in right
                elif isinstance(op, ast.NotIn):
                    ok = left not in right
                else:
                    ok = False
                if not ok:
                    return False
                left = right
            return True
        raise ValueError(f"unsupported AST node {type(node).__name__}")

    return _ev(tree)


def eval_guard(
    guard_str: str, env: dict[str, Any], known_symbols: set[str]
) -> bool | None:
    """Return True/False if guard references known model symbols; else None (prose guard)."""
    tree = parse_safe_expr(guard_str)
    if tree is None:
        return None
    ids = expr_identifiers(tree)
    if not ids or not (ids & known_symbols):
        return None
    try:
        return bool(eval_safe_tree(tree, env))
    except Exception:
        return None


def apply_var_effects(
    vtuple: tuple[Any, ...],
    var_names: list[str],
    var_specs: dict[str, dict[str, Any]],
    effects: dict[str, Any],
    env: dict[str, Any],
    who: str,
    record_fn: Any,
) -> tuple[Any, ...] | None:
    """Apply variable updates and enforce declared min/max bounds."""
    if not effects or not var_names:
        return vtuple
    vlist = list(vtuple)
    vidx = {n: i for i, n in enumerate(var_names)}
    local_env = dict(env)
    for k, expr in effects.items():
        if k not in vidx:
            continue
        if isinstance(expr, bool):
            new_val: Any = expr
        elif isinstance(expr, (int, float)):
            new_val = expr
        else:
            raw = str(expr).strip()
            if (
                re.fullmatch(r"[+-]\d+", raw)
                and isinstance(vlist[vidx[k]], (int, float))
                and not isinstance(vlist[vidx[k]], bool)
            ):
                new_val = vlist[vidx[k]] + int(raw)
            else:
                m_eq = re.fullmatch(r"=\s*(-?\d+)", raw)
                if m_eq:
                    new_val = int(m_eq.group(1))
                elif raw.lower() in ("true", "false"):
                    new_val = raw.lower() == "true"
                else:
                    tree = parse_safe_expr(raw)
                    if tree is None:
                        new_val = raw
                    else:
                        new_val = eval_safe_tree(tree, local_env)
        spec = var_specs.get(k, {})
        if isinstance(new_val, (int, float)) and not isinstance(new_val, bool):
            vmin = spec.get("min")
            vmax = spec.get("max")
            if vmin is not None and new_val < vmin:
                record_fn(
                    ("R14", f"var:{k}:min"),
                    "R14",
                    "ERROR",
                    k,
                    f"变量「{k}」经 {who} 更新后变为 {new_val}，越过下界 min={vmin}",
                )
                return None
            if vmax is not None and new_val > vmax:
                record_fn(
                    ("R14", f"var:{k}:max"),
                    "R14",
                    "ERROR",
                    k,
                    f"变量「{k}」经 {who} 更新后变为 {new_val}，越过上界 max={vmax}",
                )
                return None
        vlist[vidx[k]] = new_val
        local_env[k] = new_val
    return tuple(vlist)


# ----------------------------------------------------------------- R22 Livelock & Liveness
def check_liveness_and_sccs(
    visited: dict[Any, Any],
    edges: dict[Any, set[Any]],
    complete_fn: Any,
    liveness_rules: list[Any],
    holds_fn: Any,
    record_fn: Any,
    add_fn: Any,
    truncated: bool,
) -> dict[str, int]:
    """Detect non-terminal cyclic SCC traps (livelock) and verify leads_to liveness rules."""
    if truncated:
        if liveness_rules:
            add_fn(
                "R22",
                "WARN",
                "liveness",
                "状态空间截断，R22 强活性与活锁检查未完整执行",
            )
        return {"livelock_sccs": 0, "liveness_violations": 0}

    non_term = [g for g in visited if not complete_fn(g)]
    non_term_set = set(non_term)
    index: dict[Any, int] = {}
    low: dict[Any, int] = {}
    on_stack: set[Any] = set()
    stack: list[Any] = []
    sccs: list[list[Any]] = []
    counter = [0]

    # Iterative Tarjan to avoid Python recursion depth issues on large graphs.
    for start in non_term:
        if start in index:
            continue
        call_stack: list[tuple[Any, list[Any], int]] = [
            (start, [w for w in edges.get(start, ()) if w in non_term_set], 0)
        ]
        index[start] = low[start] = counter[0]
        counter[0] += 1
        stack.append(start)
        on_stack.add(start)
        while call_stack:
            v, nbrs, pos = call_stack[-1]
            if pos < len(nbrs):
                call_stack[-1] = (v, nbrs, pos + 1)
                w = nbrs[pos]
                if w not in index:
                    index[w] = low[w] = counter[0]
                    counter[0] += 1
                    stack.append(w)
                    on_stack.add(w)
                    call_stack.append(
                        (w, [u for u in edges.get(w, ()) if u in non_term_set], 0)
                    )
                elif w in on_stack:
                    low[v] = min(low[v], index[w])
            else:
                call_stack.pop()
                if call_stack:
                    parent = call_stack[-1][0]
                    low[parent] = min(low[parent], low[v])
                if low[v] == index[v]:
                    comp: list[Any] = []
                    while True:
                        w = stack.pop()
                        on_stack.discard(w)
                        comp.append(w)
                        if w == v:
                            break
                    sccs.append(comp)

    livelock_sccs = 0
    for comp in sccs:
        is_cycle = len(comp) > 1 or (comp[0] in edges.get(comp[0], ()))
        if not is_cycle:
            continue
        # Only count cycles where at least one entity has already been created.
        if all(all(s is None for s in g[0]) for g in comp):
            continue
        livelock_sccs += 1
        level = "ERROR" if liveness_rules else "WARN"
        if livelock_sccs <= 3:
            record_fn(
                ("R22", "scc", livelock_sccs),
                "R22",
                level,
                "global",
                f"检测到包含 {len(comp)} 个非终态的可达循环强连通分量（无强公平性假设时可能活锁/无限空转）",
                g=comp[0],
                ev="",
            )

    # Check explicit liveness rules: whenever `when` holds, no reachable cycle may avoid `leads_to`.
    liveness_violations = 0
    for rule in liveness_rules:
        triggered = [g for g in visited if holds_fn(rule.when, g)]
        if not triggered:
            continue
        for comp in sccs:
            is_cycle = len(comp) > 1 or (comp[0] in edges.get(comp[0], ()))
            if not is_cycle:
                continue
            comp_set = set(comp)
            if any(holds_fn(rule.leads_to, g) for g in comp):
                continue
            # Check if any triggered state can reach this cycle without hitting leads_to first.
            seen = {g for g in triggered if not holds_fn(rule.leads_to, g)}
            q = collections.deque(seen)
            hit: Any = None
            while q:
                cur = q.popleft()
                if cur in comp_set:
                    hit = cur
                    break
                for nxt in edges.get(cur, ()):
                    if nxt in seen or holds_fn(rule.leads_to, nxt):
                        continue
                    seen.add(nxt)
                    q.append(nxt)
            if hit is not None:
                liveness_violations += 1
                record_fn(
                    ("R22", rule.id),
                    "R22",
                    "ERROR",
                    rule.id,
                    f"强活性违例（{rule.desc or rule.id}）：触发态可落入永不到达 leads_to 的循环环路",
                    g=hit,
                    ev="",
                )
                break
    return {"livelock_sccs": livelock_sccs, "liveness_violations": liveness_violations}


# ----------------------------------------------------------------- API Closure Parity & Exporters
def _norm_tok(raw: Any) -> str:
    return re.sub(r"[^a-z0-9]+", "_", str(raw or "").strip().lower()).strip("_")


def _singular(word: str) -> str:
    if word.endswith("ies") and len(word) > 3:
        return word[:-3] + "y"
    if word.endswith("ses") and len(word) > 3:
        return word[:-2]
    if word.endswith("s") and len(word) > 2 and not word.endswith("ss"):
        return word[:-1]
    return word


def _table_variants(raw: Any) -> set[str]:
    clean = re.sub(r"^(?:lock|quota):", "", str(raw or "").strip().lower())
    norm = _norm_tok(clean)
    if not norm:
        return set()
    sing = _singular(norm)
    out = {norm, sing, f"{sing}s", f"{sing}es"}
    if norm.endswith("s") and len(norm) > 2 and not norm.endswith("ss"):
        trim_s = norm[:-1]
        out.update({trim_s, f"{trim_s}s"})
    if sing.endswith("y") and len(sing) > 1:
        out.add(f"{sing[:-1]}ies")
    return {x for x in out if x}


_MUTATING_DB_OPS = {
    "CREATE",
    "UPDATE",
    "CAS_UPDATE",
    "SOFT_DELETE",
    "HARD_DELETE",
    "CACHE_LOCK",
    "QUOTA_MUTATE",
}
_EVENT_PREFIXES = ("on_", "ev_", "event_", "step_", "tx_", "handle_", "consume_")
_ARCH_SUFFIXES = (
    "_service",
    "_use_case",
    "_usecase",
    "_workflow",
    "_handler",
    "_controller",
    "_repository",
    "_repo",
    "_consumer",
    "_worker",
)


def _camel_to_snake_tok(raw: Any) -> str:
    s = str(raw or "").strip()
    if not s:
        return ""
    out: list[str] = []
    for i, ch in enumerate(s):
        if i > 0 and "A" <= ch <= "Z":
            prev = s[i - 1]
            next_lower = i + 1 < len(s) and "a" <= s[i + 1] <= "z"
            if (
                ("a" <= prev <= "z")
                or ("0" <= prev <= "9")
                or ("A" <= prev <= "Z" and next_lower)
            ):
                out.append("_")
        out.append(ch)
    return _norm_tok("".join(out))


def _event_action_variants(raw: Any) -> set[str]:
    out: set[str] = set()
    for base in (_norm_tok(raw), _camel_to_snake_tok(raw)):
        if not base:
            continue
        out.add(base)
        for pref in _EVENT_PREFIXES:
            if base.startswith(pref) and len(base) > len(pref):
                out.add(base[len(pref) :])
    return out


def _strip_arch_suffix(name: str) -> str:
    s = _camel_to_snake_tok(name)
    for suf in _ARCH_SUFFIXES:
        if s.endswith(suf) and len(s) > len(suf):
            return s[: -len(suf)]
    return s


def _is_mutating_db_op(op: Any) -> bool:
    return str(op or "").strip().upper() in _MUTATING_DB_OPS


def _is_dynamic_cas_value(raw: Any) -> bool:
    s = str(raw or "").strip().lower()
    if not s or s.startswith(("$", "?", ":", "@", "guard:")):
        return True
    return s.isdigit()


def _expand_cas_from_expr(raw: Any) -> list[str]:
    s = str(raw or "").strip()
    if not s:
        return []
    upper = s.upper()
    for pat in (" IN (", " IN(", "IN (", "IN("):
        idx = upper.find(pat)
        if idx >= 0:
            pidx = s.find("(", idx)
            if pidx >= 0:
                s = s[pidx:].strip()
            break
    if s.startswith("(") and s.endswith(")") and len(s) >= 2:
        s = s[1:-1].strip()
    parts: list[str] = []
    for seg in s.split(","):
        val = seg.strip().strip("'\"")
        if val:
            parts.append(val)
    return parts


def _concrete_cas_from_states(expected_from: Any) -> list[str]:
    out: list[str] = []
    seen: set[str] = set()
    for raw in expected_from or []:
        for part in _expand_cas_from_expr(raw):
            if _is_dynamic_cas_value(part):
                continue
            low = part.strip().lower()
            if low and low not in seen:
                seen.add(low)
                out.append(low)
    return out


def _entity_matches_table(
    ent_name: str, table: str, bound_ents: dict[str, Any]
) -> bool:
    t_set = _table_variants(table)
    if not t_set:
        return False
    eb = bound_ents.get(ent_name)
    if isinstance(eb, dict) and eb.get("table"):
        if _table_variants(eb["table"]) & t_set:
            return True
    return bool(_table_variants(ent_name) & t_set)


def check_api_closure_parity(m: Any, manifest: Any, add: Any) -> None:
    """Validate full G1-G6 parity between *.api-closure.* manifest and .closure.yaml model."""
    if not isinstance(manifest, dict):
        add("R23", "ERROR", "api_closure", "API 业务闭包清单必须是 YAML/JSON 映射对象")
        return

    ents = getattr(m, "ents", {}) or {}
    tx_scopes = getattr(m, "tx_scopes", {}) or {}
    bindings = getattr(m, "code_bindings", {}) or {}
    raw_bound_ents = bindings.get("entities")
    bound_ents: dict[str, Any] = (
        raw_bound_ents if isinstance(raw_bound_ents, dict) else {}
    )
    bound_leaves = {_norm_tok(x) for x in (bindings.get("leaf_nodes") or [])}
    raw_bound_splits = bindings.get("cross_tx_splits")
    bound_splits: dict[str, Any] = (
        raw_bound_splits if isinstance(raw_bound_splits, dict) else {}
    )
    bound_dyn = {
        _norm_tok(k)
        for k, v in (bindings.get("resolved_dynamic_edges") or {}).items()
        if v
    }
    raw_bound_cycles = bindings.get("cycle_terminations")
    bound_cycles: dict[str, Any] = (
        raw_bound_cycles if isinstance(raw_bound_cycles, dict) else {}
    )

    entity_tokens: set[str] = set()
    state_tokens: set[str] = set()
    event_action_tokens: set[str] = set()
    entity_has_exception: set[str] = set()
    cycle_term_transitions: list[tuple[str, str, str]] = []
    cycle_term_by_id: set[str] = set()
    liveness_rule_ids: set[str] = set()

    for ev_name in getattr(m, "events", {}) or getattr(m, "src", {}) or {}:
        event_action_tokens.update(_event_action_variants(ev_name))

    for e_name, ent in ents.items():
        entity_tokens.update(_table_variants(e_name))
        for st in getattr(ent, "states", []) or []:
            st_low = str(st or "").strip().lower()
            if st_low:
                state_tokens.add(st_low)
        created = getattr(ent, "created", None)
        if isinstance(created, dict):
            if created.get("event"):
                event_action_tokens.update(_event_action_variants(created["event"]))
            for em in created.get("emits") or []:
                event_action_tokens.update(_event_action_variants(em))
            for pem in created.get("post_commit_emits") or []:
                event_action_tokens.update(_event_action_variants(pem))
        for tr in getattr(ent, "trans", []) or []:
            event_action_tokens.update(_event_action_variants(getattr(tr, "id", "")))
            event_action_tokens.update(_event_action_variants(getattr(tr, "ev", "")))
            if str(getattr(tr, "kind", "") or "").strip().lower() == "exception":
                entity_has_exception.add(e_name)
            tb = str(
                getattr(tr, "term_by", "") or getattr(tr, "terminates_by", "") or ""
            ).strip()
            if tb:
                cycle_term_transitions.append((e_name, str(tr.id), str(tr.ev)))
                cycle_term_by_id.add(_norm_tok(tr.id))
            for em in getattr(tr, "emits", []) or []:
                event_action_tokens.update(_event_action_variants(em))
            for pem in getattr(tr, "post_commit_emits", []) or []:
                event_action_tokens.update(_event_action_variants(pem))
        for f_name in getattr(ent, "fields", {}) or {}:
            entity_tokens.add(_norm_tok(f"{e_name}.{f_name}"))

    for name in getattr(m, "vars", {}) or {}:
        entity_tokens.update(_table_variants(name))
    for name in getattr(m, "resources", {}) or {}:
        entity_tokens.update(_table_variants(name))
    for sc in tx_scopes.values():
        if isinstance(sc, dict):
            for tbl in sc.get("tables") or []:
                entity_tokens.update(_table_variants(tbl))
            for pem in sc.get("post_commit_emits") or []:
                event_action_tokens.update(_event_action_variants(pem))
    for en, eb in bound_ents.items():
        entity_tokens.update(_table_variants(en))
        if isinstance(eb, dict) and eb.get("table"):
            entity_tokens.update(_table_variants(eb["table"]))
    for lv in getattr(m, "liveness", []) or []:
        lv_id = str(getattr(lv, "id", "") or "").strip()
        if lv_id and getattr(lv, "leads_to", None):
            liveness_rule_ids.add(_norm_tok(lv_id))

    valid_waiver_targets: set[str] = set()
    for w in getattr(m, "waivers", []) or []:
        if not isinstance(w, dict):
            continue
        w_rule = str(w.get("rule") or "").strip()
        w_reason = str(w.get("reason") or "").strip()
        w_target = _norm_tok(w.get("target") or "")
        if (
            w_reason
            and w_target
            and w_rule in {"R23", "G1", "G2", "G3", "G4", "G5", "G6", "CLOSURE_GATE"}
        ):
            valid_waiver_targets.add(w_target)

    def _is_waived(*keys: str) -> bool:
        return any(_norm_tok(k) in valid_waiver_targets for k in keys if k)

    def covers_table(table: str) -> bool:
        return any(tk in entity_tokens for tk in _table_variants(table))

    def covers_event(target: str) -> bool:
        return any(tk in event_action_tokens for tk in _event_action_variants(target))

    def modeled_entities_for_tables(tables: list[Any]) -> list[str]:
        found: set[str] = set()
        for tbl in tables or []:
            tbl_s = str(tbl or "")
            for e_name in ents:
                if _entity_matches_table(e_name, tbl_s, bound_ents):
                    found.add(e_name)
        return sorted(found)

    def tx_scope_covers_entities(
        sc_name: str,
        sc: dict[str, Any],
        modeled_ents: list[str],
        allow_tables_only: bool,
    ) -> bool:
        covered: set[str] = set()
        for e_name, ent in ents.items():
            created = getattr(ent, "created", None)
            if (
                isinstance(created, dict)
                and str(created.get("tx_scope") or "").strip() == sc_name
            ):
                covered.add(e_name)
            for tr in getattr(ent, "trans", []) or []:
                if str(getattr(tr, "tx_scope", "") or "").strip() == sc_name:
                    covered.add(e_name)
        for atid in sc.get("atomic_transitions") or []:
            mem = resolve_atomic_member(m, str(atid))
            mem_ent = getattr(mem, "ent", None) if mem is not None else None
            if mem_ent:
                covered.add(str(mem_ent))
        if allow_tables_only:
            for tbl in sc.get("tables") or []:
                for e_name in ents:
                    if _entity_matches_table(e_name, str(tbl), bound_ents):
                        covered.add(e_name)
        return bool(modeled_ents) and all(e in covered for e in modeled_ents)

    def covers_state_transition(table: str, expected_from: Any, to_state: str) -> bool:
        to_low = str(to_state or "").strip().lower()
        if not to_low or _is_dynamic_cas_value(to_low) or to_low not in state_tokens:
            return False
        concrete_from = _concrete_cas_from_states(expected_from)
        for e_name, ent in ents.items():
            if not _entity_matches_table(e_name, table, bound_ents):
                continue
            from_covered: set[str] = set()
            has_to = False
            for tr in getattr(ent, "trans", []) or []:
                if str(getattr(tr, "to", "") or "").strip().lower() != to_low:
                    continue
                has_to = True
                from_covered.add(str(getattr(tr, "frm", "") or "").strip().lower())
            if not has_to:
                continue
            if not concrete_from or all(ef in from_covered for ef in concrete_from):
                return True
        return False

    def _emit_r23(target: str, msg: str, aliases: tuple[str, ...]) -> None:
        try:
            add("R23", "ERROR", target, msg, "", aliases=aliases)
        except TypeError:
            add("R23", "ERROR", target, msg)

    # G1: Mutating leaf nodes (both non-READ/FOR_UPDATE state_effects tables and emitted_events).
    for leaf in manifest.get("leaf_nodes") or []:
        if not isinstance(leaf, dict) or not leaf.get("mutating"):
            continue
        nid = str(leaf.get("node_id") or "")
        sym = str(leaf.get("symbol") or "")
        if _norm_tok(nid) in bound_leaves or _norm_tok(sym) in bound_leaves:
            continue
        effects = leaf.get("state_effects") or []
        uncovered_tbls = [
            str(e.get("table") or "")
            for e in effects
            if isinstance(e, dict)
            and (
                _is_mutating_db_op(e.get("operation"))
                or str(e.get("operation") or "").upper() == "READ_FOR_UPDATE"
            )
            and not covers_table(str(e.get("table") or ""))
        ]
        emitted = [str(ev or "") for ev in (leaf.get("emitted_events") or []) if ev]
        uncovered_evs = [ev for ev in emitted if not covers_event(ev)]
        has_check = any(
            isinstance(e, dict)
            and (
                _is_mutating_db_op(e.get("operation"))
                or str(e.get("operation") or "").upper() == "READ_FOR_UPDATE"
            )
            for e in effects
        ) or bool(emitted)
        if uncovered_tbls or uncovered_evs or not has_check:
            parts: list[str] = []
            if uncovered_tbls:
                parts.append(f"表 {', '.join(uncovered_tbls)}")
            if uncovered_evs:
                parts.append(f"事件 {', '.join(uncovered_evs)}")
            detail = "、".join(parts) if parts else "变更副作用"
            aliases = tuple(x for x in (nid, sym, *uncovered_tbls, *uncovered_evs) if x)
            _emit_r23(
                f"leaf:{nid or sym}",
                f"API 闭包变更叶子「{sym}」涉及{detail}未在 .closure.yaml 建模或豁免",
                aliases,
            )

    # G2: All mutating DB accesses across ordered_chain and concrete CAS_UPDATE transitions.
    seen_mut_keys: set[str] = set()
    entries = manifest.get("entries") or []
    for entry in entries:
        if not isinstance(entry, dict):
            continue
        for node in entry.get("ordered_chain") or []:
            if not isinstance(node, dict):
                continue
            node_id = str(node.get("node_id") or "")
            for acc in node.get("db_accesses") or []:
                if not isinstance(acc, dict) or not _is_mutating_db_op(
                    acc.get("operation")
                ):
                    continue
                op = str(acc.get("operation") or "")
                tbl = str(acc.get("table") or "")
                to_st = str(acc.get("transition_to") or "")
                mkey = f"{tbl}|{op}|{to_st}"
                if mkey in seen_mut_keys:
                    continue
                seen_mut_keys.add(mkey)
                aliases = tuple(
                    x for x in (tbl, f"{tbl}.{to_st}" if to_st else "", node_id) if x
                )
                if not covers_table(tbl):
                    _emit_r23(
                        f"db:{tbl}",
                        f"API 闭包数据库变更 {op} {tbl} 未在 .closure.yaml 建模",
                        aliases,
                    )
                    continue
                if (
                    op == "CAS_UPDATE"
                    and to_st
                    and not to_st.startswith("$")
                    and not to_st.startswith("?")
                ):
                    exp_from = acc.get("cas_expected_from") or []
                    if not covers_state_transition(tbl, exp_from, to_st):
                        _emit_r23(
                            f"cas:{tbl}.{to_st}",
                            f"代码 CAS 状态跃迁 {tbl} ({exp_from} -> {to_st}) 缺失于 .closure.yaml 状态转移表",
                            aliases,
                        )

    # G3: Rollback branches on TxScopes AND non-TxManager mutating nodes.
    seen_rollback: set[str] = set()
    for ts in manifest.get("tx_scopes") or []:
        if not isinstance(ts, dict):
            continue
        rbs = ts.get("rollback_branches") or []
        sc_id = str(ts.get("scope_id") or "")
        if not rbs or sc_id in seen_rollback:
            continue
        seen_rollback.add(sc_id)
        covered_rb = False
        direct_sc = tx_scopes.get(sc_id)
        if isinstance(direct_sc, dict) and direct_sc.get("rollback_on"):
            covered_rb = True
        else:
            modeled = modeled_entities_for_tables(ts.get("touched_tables") or [])
            if modeled:
                for sc_name, sc in tx_scopes.items():
                    if (
                        isinstance(sc, dict)
                        and sc.get("rollback_on")
                        and tx_scope_covers_entities(sc_name, sc, modeled, True)
                    ):
                        covered_rb = True
                        break
                if not covered_rb and all(e in entity_has_exception for e in modeled):
                    covered_rb = True
        if not covered_rb:
            _emit_r23(
                f"rollback:{sc_id}",
                f"原子事务 {sc_id} 存在异常回滚出口 {rbs}，但 .closure.yaml 缺少对应异常流转或 tx_scopes.rollback_on",
                (sc_id, f"rollback:{sc_id}"),
            )

    for entry in entries:
        if not isinstance(entry, dict):
            continue
        chain = [n for n in (entry.get("ordered_chain") or []) if isinstance(n, dict)]
        node_by_id = {str(n.get("node_id") or ""): n for n in chain}
        for node in chain:
            if str(node.get("tx_scope_id") or "").strip():
                continue
            rbs = node.get("rollback_branches") or []
            if not rbs:
                continue
            mut_tables: list[str] = []
            for acc in node.get("db_accesses") or []:
                if (
                    isinstance(acc, dict)
                    and _is_mutating_db_op(acc.get("operation"))
                    and acc.get("table")
                ):
                    t_s = str(acc["table"])
                    if t_s not in mut_tables:
                        mut_tables.append(t_s)
            for cid in node.get("children") or []:
                child = node_by_id.get(str(cid))
                if not child or str(child.get("tx_scope_id") or "").strip():
                    continue
                for acc in child.get("db_accesses") or []:
                    if (
                        isinstance(acc, dict)
                        and _is_mutating_db_op(acc.get("operation"))
                        and acc.get("table")
                    ):
                        t_s = str(acc["table"])
                        if t_s not in mut_tables:
                            mut_tables.append(t_s)
            if not mut_tables:
                continue
            sym = str(node.get("symbol") or "")
            nid = str(node.get("node_id") or "")
            dedup = f"nontx:{sym}@{node.get('file') or ''}"
            if dedup in seen_rollback:
                continue
            seen_rollback.add(dedup)
            modeled = modeled_entities_for_tables(mut_tables)
            covered_nontx = bool(modeled)
            for e_name in modeled:
                ent = ents[e_name]
                ent_ok = (e_name in entity_has_exception) or bool(
                    getattr(ent, "race", None)
                )
                if not ent_ok:
                    for sc_name, sc in tx_scopes.items():
                        if (
                            isinstance(sc, dict)
                            and sc.get("rollback_on")
                            and tx_scope_covers_entities(sc_name, sc, [e_name], True)
                        ):
                            ent_ok = True
                            break
                if not ent_ok:
                    covered_nontx = False
                    break
            if not covered_nontx:
                aliases = tuple(
                    x
                    for x in (
                        nid,
                        f"rollback:{nid}" if nid else "",
                        sym,
                        f"rollback:{sym}" if sym else "",
                    )
                    if x
                )
                _emit_r23(
                    f"rollback:{sym or nid}",
                    f"非 TxManager 变更节点 {sym}（表 {mut_tables}）存在异常回滚出口 {rbs}，但 .closure.yaml 缺少对应异常流转或 race_policy",
                    aliases,
                )

    # G4: Cross-tx splits target coverage, R21 crash mode, and multi-entity atomic tx_scopes aggregation.
    raw_splits = [
        sp for sp in (manifest.get("cross_tx_splits") or []) if isinstance(sp, dict)
    ]
    non_waived_splits = 0
    for sp in raw_splits:
        sp_id = str(sp.get("split_id") or "")
        to_tgt = str(sp.get("to_target") or "")
        waived_sp = _is_waived(sp_id, to_tgt, f"split:{sp_id or to_tgt}")
        if not waived_sp:
            non_waived_splits += 1
        sb = bound_splits.get(sp_id)
        bound_ev = str(sb.get("event") or "").strip() if isinstance(sb, dict) else ""
        if bound_ev or covers_event(to_tgt):
            continue
        aliases = tuple(x for x in (sp_id, to_tgt) if x)
        _emit_r23(
            f"split:{sp_id or to_tgt or 'cross_tx'}",
            f"跨事务/提交后切分点「{sp_id or to_tgt}」({to_tgt}) 未映射为 .closure.yaml 中的独立事件或 code_bindings.cross_tx_splits",
            aliases,
        )

    m_opts = getattr(m, "model_options", {}) or {}
    if non_waived_splits > 0 and not m_opts.get("simulate_crash_mid_cascade"):
        _emit_r23(
            "model_options.simulate_crash_mid_cascade",
            f"API 闭包存在 {non_waived_splits} 处跨事务/提交后切分点，但 .closure.yaml 未开启 simulate_crash_mid_cascade: true",
            (
                "model_options.simulate_crash_mid_cascade",
                "simulate_crash_mid_cascade",
                "R21_CRASH_MODE",
                *(
                    str(sp.get("split_id") or "")
                    for sp in raw_splits
                    if sp.get("split_id")
                ),
            ),
        )

    if m_opts.get("interleave_internal") or m_opts.get("simulate_crash_mid_cascade"):
        for ts in manifest.get("tx_scopes") or []:
            if not isinstance(ts, dict):
                continue
            touched = ts.get("touched_tables") or []
            if len(touched) < 2:
                continue
            modeled = modeled_entities_for_tables(touched)
            if len(modeled) < 2:
                continue
            sc_id = str(ts.get("scope_id") or "")
            aggregated = any(
                isinstance(sc, dict)
                and tx_scope_covers_entities(sc_name, sc, modeled, False)
                for sc_name, sc in tx_scopes.items()
            )
            if not aggregated:
                _emit_r23(
                    f"tx_scopes:{sc_id}",
                    f"同一原子事务 {sc_id} 同时更新 {len(modeled)} 个已建模实体 ({modeled})，但 .closure.yaml 未将它们归入同一个 tx_scopes 原子域",
                    (sc_id, f"tx_scopes:{sc_id}"),
                )

    # G5: Cycle edges termination coverage (code_bindings.cycle_terminations or matching terminates_by).
    for cy in manifest.get("cycle_edges") or []:
        if not isinstance(cy, dict):
            continue
        cy_id = str(cy.get("cycle_id") or "")
        to_sym = str(cy.get("to_symbol") or "")
        from_nid = str(cy.get("from_node_id") or "")
        to_nid = str(cy.get("to_node_id") or "")
        covered_cycle = False
        for k, bound_id in bound_cycles.items():
            nk = _norm_tok(k)
            if nk in (_norm_tok(cy_id), _norm_tok(to_sym), _camel_to_snake_tok(to_sym)):
                nb = _norm_tok(bound_id)
                if nb and (nb in cycle_term_by_id or nb in liveness_rule_ids):
                    covered_cycle = True
                    break
        if not covered_cycle:
            member_syms = {
                str(s)
                for s in [to_sym, *(cy.get("scc_members") or [])]
                if str(s or "").strip()
            }
            cycle_tables: set[str] = set()
            cycle_events: set[str] = set()
            cycle_domains: set[str] = set()
            for sym in member_syms:
                if "." in sym:
                    recv, meth = sym.rsplit(".", 1)
                    if meth.strip():
                        cycle_events.add(meth.strip())
                    if recv.strip():
                        cycle_domains.add(recv.strip())
                        cycle_domains.add(_strip_arch_suffix(recv.strip()))
                else:
                    cycle_events.add(sym)
            for entry in entries:
                if not isinstance(entry, dict):
                    continue
                for node in entry.get("ordered_chain") or []:
                    if not isinstance(node, dict):
                        continue
                    nid = str(node.get("node_id") or "")
                    nsym = str(node.get("symbol") or "")
                    if nid != from_nid and nid != to_nid and nsym not in member_syms:
                        continue
                    for acc in node.get("db_accesses") or []:
                        if isinstance(acc, dict) and acc.get("table"):
                            cycle_tables.add(str(acc["table"]))
                    for ev in node.get("emitted_events") or []:
                        if ev:
                            cycle_events.add(str(ev))
            for e_name, tr_id, tr_ev in cycle_term_transitions:
                if any(
                    _entity_matches_table(e_name, tbl, bound_ents)
                    for tbl in cycle_tables
                ):
                    covered_cycle = True
                    break
                ent_vars = _table_variants(e_name)
                if any(_table_variants(dom) & ent_vars for dom in cycle_domains):
                    covered_cycle = True
                    break
                tr_toks = _event_action_variants(tr_ev) | _event_action_variants(tr_id)
                if any(_event_action_variants(ev) & tr_toks for ev in cycle_events):
                    covered_cycle = True
                    break
        if not covered_cycle:
            aliases = tuple(x for x in (cy_id, to_sym) if x)
            _emit_r23(
                f"cycle:{cy_id or to_sym}",
                f"业务/事件闭环 {cy_id} ({from_nid} -> {to_sym}) 未在 .closure.yaml 中针对该环路声明 terminates_by (R13) 或 code_bindings.cycle_terminations",
                aliases,
            )

    # G6: Unresolved dynamic dispatch edges.
    for ue in manifest.get("unresolved_edges") or []:
        if not isinstance(ue, dict):
            continue
        eid = str(ue.get("edge_id") or "")
        cexpr = str(ue.get("call_expr") or "")
        if _norm_tok(eid) in bound_dyn or _norm_tok(cexpr) in bound_dyn:
            continue
        aliases = tuple(x for x in (eid, cexpr) if x)
        _emit_r23(
            f"dynamic:{eid or cexpr}",
            f"API 闭包存在未消解动态派发边「{cexpr}」，需在 code_bindings.resolved_dynamic_edges 绑定或写明豁免理由",
            aliases,
        )


def _pascal(name: str) -> str:
    parts = re.split(r"[^A-Za-z0-9]+", name or "DomainModel")
    out = "".join(p.capitalize() for p in parts if p)
    return out if out and out[0].isalpha() else "Model" + out


def _snake(name: str) -> str:
    out = re.sub(r"[^a-z0-9]+", "_", str(name or "scope").lower()).strip("_")
    return out if out and out[0].isalpha() else "tx_" + out


def _format_var_effect_tla(
    vn: str,
    raw: Any,
    ent_names: list[str] | None = None,
    res_names: list[str] | None = None,
    var_names: list[str] | None = None,
) -> str | None:
    if isinstance(raw, bool):
        return f"{vn}' = {'TRUE' if raw else 'FALSE'}"
    if isinstance(raw, int):
        return f"{vn}' = {raw}"
    s = str(raw).strip()
    if re.fullmatch(r"[+-]\d+", s):
        op = "+" if s[0] == "+" else "-"
        return f"{vn}' = {vn} {op} {s[1:]}"
    if re.fullmatch(r"=\s*-?\d+", s):
        return f"{vn}' = {s[1:].strip()}"
    if s.lower() in ("true", "false"):
        return f"{vn}' = {'TRUE' if s.lower() == 'true' else 'FALSE'}"
    tree = parse_safe_expr(s)
    if tree is None:
        return None
    ents = list(ent_names or ())
    ress = list(res_names or ())
    vnames = list(var_names) if var_names is not None else [vn]
    known = set(ents) | set(ress) | set(vnames)
    if not expr_identifiers(tree).issubset(known):
        return None
    compiled = _compile_ast_node(tree, "tla", ents, ress, vnames)
    return f"{vn}' = {compiled}" if compiled is not None else None


def _format_var_effect_quint(
    vn: str,
    raw: Any,
    ent_names: list[str] | None = None,
    res_names: list[str] | None = None,
    var_names: list[str] | None = None,
) -> str | None:
    if isinstance(raw, bool):
        return f"{vn}' = {'true' if raw else 'false'}"
    if isinstance(raw, int):
        return f"{vn}' = {raw}"
    s = str(raw).strip()
    if re.fullmatch(r"[+-]\d+", s):
        op = "+" if s[0] == "+" else "-"
        return f"{vn}' = {vn} {op} {s[1:]}"
    if re.fullmatch(r"=\s*-?\d+", s):
        return f"{vn}' = {s[1:].strip()}"
    if s.lower() in ("true", "false"):
        return f"{vn}' = {s.lower()}"
    tree = parse_safe_expr(s)
    if tree is None:
        return None
    ents = list(ent_names or ())
    ress = list(res_names or ())
    vnames = list(var_names) if var_names is not None else [vn]
    known = set(ents) | set(ress) | set(vnames)
    if not expr_identifiers(tree).issubset(known):
        return None
    compiled = _compile_ast_node(tree, "quint", ents, ress, vnames)
    return f"{vn}' = {compiled}" if compiled is not None else None


def _compile_ast_node(
    tree: ast.AST,
    target: str,
    ent_names: list[str],
    res_names: list[str],
    var_names: list[str],
) -> str | None:
    """Compile a validated safe AST node into a TLA+ or Quint expression."""
    ent_set = set(ent_names)
    res_set = set(res_names)
    var_set = set(var_names)
    is_tla = target == "tla"
    and_op = " /\\ " if is_tla else " and "
    or_op = " \\/ " if is_tla else " or "

    def _c(node: ast.AST) -> str:
        if isinstance(node, ast.Expression):
            return _c(node.body)
        if isinstance(node, ast.Constant):
            val = node.value
            if isinstance(val, bool):
                if is_tla:
                    return "TRUE" if val else "FALSE"
                return "true" if val else "false"
            if isinstance(val, int):
                return str(val)
            if isinstance(val, str):
                return json.dumps(val)
            if val is None:
                return '"NONE"'
            raise ValueError(f"unsupported constant {type(val).__name__}")
        if isinstance(node, ast.Name):
            if node.id == "True":
                return "TRUE" if is_tla else "true"
            if node.id == "False":
                return "FALSE" if is_tla else "false"
            if node.id == "None":
                return '"NONE"'
            if node.id in ent_set:
                return f"st_{node.id}"
            if node.id in res_set:
                return f"res_{node.id}"
            if node.id in var_set:
                return node.id
            raise ValueError(f"unknown identifier {node.id}")
        if isinstance(node, ast.UnaryOp):
            operand = _c(node.operand)
            if isinstance(node.op, ast.Not):
                return f"~({operand})" if is_tla else f"not({operand})"
            if isinstance(node.op, ast.USub):
                return f"-({operand})"
            if isinstance(node.op, ast.UAdd):
                return operand
            raise ValueError(f"unsupported unary op {type(node.op).__name__}")
        if isinstance(node, ast.BoolOp):
            joiner = and_op if isinstance(node.op, ast.And) else or_op
            parts = [
                f"({_c(v)})" if isinstance(v, ast.BoolOp) else _c(v)
                for v in node.values
            ]
            return joiner.join(parts)
        if isinstance(node, ast.BinOp):
            left = _c(node.left)
            right = _c(node.right)
            if isinstance(node.op, ast.Add):
                return f"({left} + {right})"
            if isinstance(node.op, ast.Sub):
                return f"({left} - {right})"
            if isinstance(node.op, ast.Mult):
                return f"({left} * {right})"
            if isinstance(node.op, ast.FloorDiv):
                div_op = "\\div" if is_tla else "/"
                return f"({left} {div_op} {right})"
            if isinstance(node.op, ast.Mod):
                return f"({left} % {right})"
            raise ValueError(f"unsupported binop {type(node.op).__name__}")
        if isinstance(node, ast.Compare):
            parts = []
            left_node = node.left
            for cmp_op, comp in zip(node.ops, node.comparators):
                l_str = _c(left_node)
                if isinstance(cmp_op, (ast.In, ast.NotIn)):
                    if not isinstance(comp, (ast.List, ast.Tuple, ast.Set)):
                        raise ValueError("membership RHS must be collection literal")
                    elts = ", ".join(_c(el) for el in comp.elts)
                    if is_tla:
                        sym = "\\in" if isinstance(cmp_op, ast.In) else "\\notin"
                        parts.append(f"{l_str} {sym} {{{elts}}}")
                    else:
                        expr = f"Set({elts}).contains({l_str})"
                        parts.append(
                            expr if isinstance(cmp_op, ast.In) else f"not({expr})"
                        )
                else:
                    r_str = _c(comp)
                    if isinstance(cmp_op, ast.Eq):
                        sym = "=" if is_tla else "=="
                    elif isinstance(cmp_op, ast.NotEq):
                        sym = "/=" if is_tla else "!="
                    elif isinstance(cmp_op, ast.Lt):
                        sym = "<"
                    elif isinstance(cmp_op, ast.LtE):
                        sym = "<="
                    elif isinstance(cmp_op, ast.Gt):
                        sym = ">"
                    elif isinstance(cmp_op, ast.GtE):
                        sym = ">="
                    else:
                        raise ValueError(f"unsupported compare {type(cmp_op).__name__}")
                    parts.append(f"{l_str} {sym} {r_str}")
                left_node = comp
            return and_op.join(parts)
        raise ValueError(f"unsupported AST node {type(node).__name__}")

    try:
        return _c(tree)
    except ValueError:
        return None


def _compile_guard_expr(
    guard_str: str,
    target: str,
    ent_names: list[str],
    res_names: list[str],
    var_names: list[str],
) -> str | None:
    """Compile a parse_safe_expr guard AST into a TLA+ or Quint boolean precondition."""
    tree = parse_safe_expr(guard_str)
    if tree is None:
        return None
    known = set(ent_names) | set(res_names) | set(var_names)
    ids = expr_identifiers(tree)
    if not ids or not ids.issubset(known):
        return None
    return _compile_ast_node(tree, target, ent_names, res_names, var_names)


def _substitute_ast_vars(node: ast.AST, sym_env: dict[str, ast.AST]) -> ast.AST:
    """Substitute variable Name nodes using pre-accumulated symbolic AST expressions."""
    if not sym_env:
        return copy.deepcopy(node)

    class _Subst(ast.NodeTransformer):
        def visit_Name(self, n: ast.Name) -> ast.AST:
            if n.id in sym_env:
                return copy.deepcopy(sym_env[n.id])
            return n

    return _Subst().visit(copy.deepcopy(node))


_UNSET_CONST = object()


def compile_atomic_bundle_var_updates(
    trs: list[Any],
    target: str,
    ent_names: list[str],
    res_names: list[str],
    var_names: list[str],
) -> tuple[list[tuple[str, str]], list[tuple[str, str]]]:
    """Compose multi-transition variable effects in one atomic bundle into at most one assignment per variable."""
    var_set = set(var_names)
    known = set(ent_names) | set(res_names) | var_set
    sym_env: dict[str, ast.AST] = {}
    pure_deltas: dict[str, int] = {}
    is_pure_delta: dict[str, bool] = {}
    update_count: dict[str, int] = collections.defaultdict(int)
    last_const: dict[str, Any] = {}
    order: list[str] = []
    conflicts: list[tuple[str, str]] = []
    conflict_vars: set[str] = set()

    for tr in trs:
        for vn, raw_eff in (tr.effects or {}).items():
            if vn not in var_set or vn in conflict_vars:
                continue
            if vn not in order:
                order.append(vn)
            kind = ""
            delta_val = 0
            ast_node: ast.AST | None = None
            if isinstance(raw_eff, bool):
                kind = "const"
                ast_node = ast.Constant(value=raw_eff)
            elif isinstance(raw_eff, int):
                kind = "const"
                ast_node = ast.Constant(value=raw_eff)
            else:
                s = str(raw_eff).strip()
                if re.fullmatch(r"[+-]\d+", s):
                    kind = "delta"
                    delta_val = int(s)
                    bin_op: ast.operator = ast.Add() if delta_val >= 0 else ast.Sub()
                    ast_node = ast.BinOp(
                        left=ast.Name(id=vn, ctx=ast.Load()),
                        op=bin_op,
                        right=ast.Constant(value=abs(delta_val)),
                    )
                else:
                    m_eq = re.fullmatch(r"=\s*(-?\d+)", s)
                    if m_eq:
                        kind = "const"
                        ast_node = ast.Constant(value=int(m_eq.group(1)))
                    elif s.lower() in ("true", "false"):
                        kind = "const"
                        ast_node = ast.Constant(value=(s.lower() == "true"))
                    else:
                        tree = parse_safe_expr(s)
                        if tree is None:
                            conflicts.append(
                                (
                                    vn,
                                    f"同一原子事务内变量「{vn}」的效果表达式 {raw_eff!r} 无法静态合并为单一 TLA+/Quint 赋值",
                                )
                            )
                            conflict_vars.add(vn)
                            continue
                        ids = expr_identifiers(tree)
                        if not ids.issubset(known):
                            conflicts.append(
                                (
                                    vn,
                                    f"同一原子事务内变量「{vn}」的效果表达式 {raw_eff!r} 引用了未声明符号 {sorted(ids - known)}",
                                )
                            )
                            conflict_vars.add(vn)
                            continue
                        kind = "expr" if vn in ids else "overwrite_expr"
                        ast_node = tree.body

            if update_count[vn] >= 1 and kind in ("const", "overwrite_expr"):
                same_const = (
                    kind == "const"
                    and isinstance(ast_node, ast.Constant)
                    and last_const.get(vn, _UNSET_CONST) is not _UNSET_CONST
                    and type(last_const[vn]) is type(ast_node.value)
                    and last_const[vn] == ast_node.value
                )
                if not same_const:
                    conflicts.append(
                        (
                            vn,
                            f"同一原子事务内多条流转对变量「{vn}」存在冲突覆盖赋值（{tr.id} 的 {raw_eff!r} 覆盖前序修改）",
                        )
                    )
                    conflict_vars.add(vn)
                    continue

            assert ast_node is not None
            substituted = _substitute_ast_vars(ast_node, sym_env)
            sym_env[vn] = substituted
            update_count[vn] += 1
            if kind == "delta" and is_pure_delta.get(vn, True):
                pure_deltas[vn] = pure_deltas.get(vn, 0) + delta_val
                is_pure_delta[vn] = True
                last_const[vn] = _UNSET_CONST
            else:
                is_pure_delta[vn] = False
                last_const[vn] = (
                    ast_node.value
                    if kind == "const" and isinstance(ast_node, ast.Constant)
                    else _UNSET_CONST
                )

    updates: list[tuple[str, str]] = []
    for vn in order:
        if vn in conflict_vars or update_count[vn] == 0:
            continue
        if is_pure_delta.get(vn, False):
            d = pure_deltas.get(vn, 0)
            if d > 0:
                updates.append((vn, f"{vn}' = {vn} + {d}"))
            elif d < 0:
                updates.append((vn, f"{vn}' = {vn} - {-d}"))
            else:
                updates.append((vn, f"{vn}' = {vn}"))
        else:
            compiled = _compile_ast_node(
                sym_env[vn], target, ent_names, res_names, var_names
            )
            if compiled is None:
                conflicts.append(
                    (
                        vn,
                        f"同一原子事务内变量「{vn}」合并后的 AST 无法编译为 {target} 赋值表达式",
                    )
                )
                continue
            updates.append((vn, f"{vn}' = {compiled}"))
    return updates, conflicts


class CreateBundleMember:
    """Adapter allowing entities.<ent>.created_by to participate in atomic tx_scopes alongside Trans."""

    def __init__(
        self, ent_name: str, initial_state: str, created_spec: dict[str, Any]
    ) -> None:
        self.is_create = True
        self.id = f"{ent_name}.created_by"
        self.ent = ent_name
        self.frm = "NONE"
        self.to = initial_state
        self.ev = str(created_spec.get("event") or "")
        self.actor = str(created_spec.get("actor") or "")
        self.kind = "normal"
        self.guard = str(created_spec.get("guard") or "")
        self.tx_scope = str(created_spec.get("tx_scope") or "")
        self.acq = list(created_spec.get("acq") or [])
        self.rel = list(created_spec.get("rel") or [])
        self.effects = dict(created_spec.get("effects") or {})
        self.emits = list(created_spec.get("emits") or [])
        self.post_commit_emits = list(created_spec.get("post_commit_emits") or [])


def resolve_atomic_member(m: Any, atid: str) -> Any | None:
    """Resolve an atomic_transitions entry to either a Trans or a CreateBundleMember (<ent>.created_by / @create:<ent>)."""
    raw = str(atid or "").strip()
    if not raw:
        return None
    tid_map = getattr(m, "tid", {}) or {}
    if raw in tid_map:
        return tid_map[raw]
    ent_name = ""
    if raw.endswith(".created_by"):
        ent_name = raw[: -len(".created_by")].strip()
    elif raw.startswith("@create:"):
        ent_name = raw[len("@create:") :].strip()
    if ent_name:
        ents = getattr(m, "ents", {}) or {}
        ent = ents.get(ent_name)
        if ent is not None and getattr(ent, "created", None):
            return CreateBundleMember(ent_name, ent.initial, ent.created)
    return None


def _collect_atomic_tx_bundles_ext(
    m: Any,
) -> tuple[list[tuple[str, list[Any]]], set[str], set[str]]:
    bundles: list[tuple[str, list[Any]]] = []
    consumed_tids: set[str] = set()
    consumed_creates: set[str] = set()
    ent_order = {name: i for i, name in enumerate(getattr(m, "ents", {}))}
    for sc_name, sc in (getattr(m, "tx_scopes", {}) or {}).items():
        by_ev: dict[str, list[Any]] = collections.defaultdict(list)
        seen_in_scope: set[tuple[str, str]] = set()
        for atid in sc.get("atomic_transitions") or []:
            tr = resolve_atomic_member(m, str(atid))
            if tr is None:
                continue
            key = (tr.ev, tr.ent)
            if key in seen_in_scope:
                continue
            seen_in_scope.add(key)
            by_ev[tr.ev].append(tr)
        for ev, trs in by_ev.items():
            if len(trs) >= 2:
                trs.sort(key=lambda t: ent_order.get(t.ent, 0))
                bundles.append((f"{sc_name}_{ev}", trs))
                for tr in trs:
                    if getattr(tr, "is_create", False):
                        consumed_creates.add(tr.ent)
                    else:
                        consumed_tids.add(tr.id)
    return bundles, consumed_tids, consumed_creates


def _collect_atomic_tx_bundles(m: Any) -> tuple[list[tuple[str, list[Any]]], set[str]]:
    bundles, consumed_tids, _ = _collect_atomic_tx_bundles_ext(m)
    return bundles, consumed_tids


def _compile_state_cond_map(cond: dict[str, list[str]], target: str) -> str:
    is_tla = target == "tla"
    parts: list[str] = []
    for en, ss in cond.items():
        mapped = ["NONE" if tok == "@none" else str(tok) for tok in ss]
        if not mapped:
            continue
        if len(mapped) == 1:
            op = "=" if is_tla else "=="
            parts.append(f"st_{en} {op} {json.dumps(mapped[0])}")
        else:
            elts = ", ".join(json.dumps(x) for x in mapped)
            if is_tla:
                parts.append(f"st_{en} \\in {{{elts}}}")
            else:
                parts.append(f"Set({elts}).contains(st_{en})")
    if not parts:
        return "TRUE" if is_tla else "true"
    joiner = " /\\ " if is_tla else " and "
    return joiner.join(parts)


def _compile_var_bounds_pred(m: Any, target: str) -> str | None:
    is_tla = target == "tla"
    clauses: list[str] = []
    for vn, spec in (getattr(m, "vars", {}) or {}).items():
        if not isinstance(spec, dict) or isinstance(spec.get("init"), bool):
            continue
        vmin = spec.get("min")
        vmax = spec.get("max")
        if vmin is not None and not isinstance(vmin, bool):
            clauses.append(f"{vn} >= {int(vmin)}")
        if vmax is not None and not isinstance(vmax, bool):
            clauses.append(f"{vn} <= {int(vmax)}")
    if not clauses:
        return None
    return (" /\\ " if is_tla else " and ").join(clauses)


def _compile_invariant_defs(
    m: Any,
    target: str,
    ent_names: list[str],
    res_names: list[str],
    var_names: list[str],
) -> list[tuple[str, str]]:
    is_tla = target == "tla"
    var_specs = getattr(m, "vars", {}) or {}
    init_env: dict[str, Any] = {e: None for e in ent_names}
    for r in res_names:
        init_env[r] = 0
    for v in var_names:
        init_env[v] = var_specs.get(v, {}).get("init", 0)
    out: list[tuple[str, str]] = []
    used_names: set[str] = set()
    for i, iv in enumerate(getattr(m, "invs", []) or []):
        raw_id = getattr(iv, "id", "") or f"INV_{i + 1}"
        base = f"Inv_{_pascal(raw_id)}" if is_tla else f"inv_{_snake(raw_id)}"
        name = base
        suffix = 2
        while name in used_names:
            name = f"{base}_{suffix}"
            suffix += 1
        used_names.add(name)
        expr_tree = getattr(iv, "expr_tree", None)
        if getattr(iv, "expr", "") and expr_tree is not None:
            compiled = _compile_ast_node(
                expr_tree, target, ent_names, res_names, var_names
            )
            if compiled is None:
                continue
            ref_ents = [e for e in ent_names if e in expr_identifiers(expr_tree)]
            mentions_none = any(
                (isinstance(n, ast.Constant) and (n.value is None or n.value == "NONE"))
                or (isinstance(n, ast.Name) and n.id == "None")
                for n in ast.walk(expr_tree)
            )
            if ref_ents and not mentions_none:
                try:
                    holds_at_init = bool(eval_safe_tree(expr_tree, init_env))
                except Exception:
                    holds_at_init = False
                if not holds_at_init:
                    if is_tla:
                        none_guard = " \\/ ".join(f'st_{e} = "NONE"' for e in ref_ents)
                        compiled = f"({none_guard}) \\/ ({compiled})"
                    else:
                        none_guard = " or ".join(f'st_{e} == "NONE"' for e in ref_ents)
                        compiled = f"({none_guard}) or ({compiled})"
            out.append((name, compiled))
        elif getattr(iv, "when", None) and getattr(iv, "then", None):
            w_str = _compile_state_cond_map(iv.when, target)
            t_str = _compile_state_cond_map(iv.then, target)
            if is_tla:
                out.append((name, f"({w_str}) => ({t_str})"))
            else:
                out.append((name, f"not({w_str}) or ({t_str})"))
    return out


def _collect_liveness_defs(m: Any, target: str) -> list[tuple[str, str]]:
    is_tla = target == "tla"
    out: list[tuple[str, str]] = []
    used_names: set[str] = set()
    for i, lv in enumerate(getattr(m, "liveness", []) or []):
        if not getattr(lv, "when", None) or not getattr(lv, "leads_to", None):
            continue
        raw_id = getattr(lv, "id", "") or f"LIVE_{i + 1}"
        base = f"Live_{_pascal(raw_id)}" if is_tla else f"live_{_snake(raw_id)}"
        name = base
        suffix = 2
        while name in used_names:
            name = f"{base}_{suffix}"
            suffix += 1
        used_names.add(name)
        w_str = _compile_state_cond_map(lv.when, target)
        l_str = _compile_state_cond_map(lv.leads_to, target)
        if is_tla:
            out.append((name, f"[](({w_str}) => <>({l_str}))"))
        else:
            out.append((name, f"always(({w_str}) implies eventually({l_str}))"))
    return out


def export_tla_cfg(m: Any) -> str:
    """Generate companion TLC .cfg file matching export_tla(m) specification, invariants, and temporal properties."""
    lines = [
        "SPECIFICATION Spec",
        "INVARIANT SafetyInv",
        "PROPERTY EventuallyComplete",
    ]
    for live_name, _ in _collect_liveness_defs(m, "tla"):
        lines.append(f"PROPERTY {live_name}")
    return "\n".join(lines) + "\n"


def export_tla(m: Any) -> str:
    """Compile closure model into a runnable TLA+ module + companion TLC config comment."""
    mod = _pascal(m.meta.get("name") or next(iter(m.ents), "Domain"))
    ent_names = list(m.ents)
    var_names = list(getattr(m, "vars", {}))
    res_names = list(m.resources)
    all_vars = (
        [f"st_{e}" for e in ent_names]
        + [f"res_{r}" for r in res_names]
        + list(var_names)
    )
    lines = [
        f"---------------------------- MODULE {mod} ----------------------------",
        "EXTENDS Integers, FiniteSets, TLC",
        "",
        "VARIABLES " + ", ".join(all_vars),
        f"vars == <<{', '.join(all_vars)}>>",
        "",
        "Init ==",
    ]
    for e in ent_names:
        lines.append(f'  /\\ st_{e} = "NONE"')
    for r in res_names:
        lines.append(f"  /\\ res_{r} = 0")
    for v, spec in getattr(m, "vars", {}).items():
        init_val = spec.get("init", 0)
        tla_val = (
            "TRUE"
            if init_val is True
            else ("FALSE" if init_val is False else str(init_val))
        )
        lines.append(f"  /\\ {v} = {tla_val}")
    lines.append("")

    actions: list[str] = []
    atomic_bundles, consumed_tids, consumed_creates = _collect_atomic_tx_bundles_ext(m)
    for bundle_name, trs in atomic_bundles:
        act = f"Tx_{_pascal(bundle_name)}"
        actions.append(act)
        touched: set[str] = set()
        res_delta: dict[str, int] = collections.defaultdict(int)
        lines.append(f"{act} ==")
        for tr in trs:
            lines.append(f'  /\\ st_{tr.ent} = "{tr.frm}"')
            if tr.guard:
                g_tla = _compile_guard_expr(
                    tr.guard, "tla", ent_names, res_names, var_names
                )
                if g_tla:
                    lines.append(f"  /\\ {g_tla}")
            lines.append(f'  /\\ st_{tr.ent}\' = "{tr.to}"')
            touched.add(f"st_{tr.ent}")
            for r in tr.acq:
                res_delta[r] += 1
            for r in tr.rel:
                res_delta[r] -= 1
        var_updates, _ = compile_atomic_bundle_var_updates(
            trs, "tla", ent_names, res_names, var_names
        )
        for vn, stmt in var_updates:
            lines.append(f"  /\\ {stmt}")
            touched.add(vn)
        for r, delta in res_delta.items():
            if delta > 0:
                lines.append(f"  /\\ res_{r}' = res_{r} + {delta}")
                touched.add(f"res_{r}")
            elif delta < 0:
                lines.append(
                    f"  /\\ res_{r} >= {-delta} /\\ res_{r}' = res_{r} - {-delta}"
                )
                touched.add(f"res_{r}")
        unchanged = [v for v in all_vars if v not in touched]
        if unchanged:
            lines.append(f"  /\\ UNCHANGED <<{', '.join(unchanged)}>>")
        lines.append("")

    for e in m.ents.values():
        if e.created and e.name not in consumed_creates:
            act = f"Create_{_pascal(e.name)}"
            actions.append(act)
            touched = {f"st_{e.name}"}
            lines.append(f"{act} ==")
            lines.append(f'  /\\ st_{e.name} = "NONE"')
            if e.created.get("guard"):
                g_tla = _compile_guard_expr(
                    e.created["guard"], "tla", ent_names, res_names, var_names
                )
                if g_tla:
                    lines.append(f"  /\\ {g_tla}")
            lines.append(f'  /\\ st_{e.name}\' = "{e.initial}"')
            for r in e.created["acq"]:
                lines.append(f"  /\\ res_{r}' = res_{r} + 1")
                touched.add(f"res_{r}")
            for r in e.created["rel"]:
                lines.append(f"  /\\ res_{r} > 0 /\\ res_{r}' = res_{r} - 1")
                touched.add(f"res_{r}")
            for vn, raw_eff in (e.created.get("effects") or {}).items():
                if vn in var_names:
                    eff_stmt = _format_var_effect_tla(
                        vn, raw_eff, ent_names, res_names, var_names
                    )
                    if eff_stmt:
                        lines.append(f"  /\\ {eff_stmt}")
                        touched.add(vn)
            unchanged = [v for v in all_vars if v not in touched]
            if unchanged:
                lines.append(f"  /\\ UNCHANGED <<{', '.join(unchanged)}>>")
            lines.append("")
        for t in e.trans:
            if t.id in consumed_tids:
                continue
            act = f"Step_{_pascal(t.id)}"
            actions.append(act)
            touched = {f"st_{e.name}"}
            lines.append(f"{act} ==")
            lines.append(f'  /\\ st_{e.name} = "{t.frm}"')
            if t.guard:
                g_tla = _compile_guard_expr(
                    t.guard, "tla", ent_names, res_names, var_names
                )
                if g_tla:
                    lines.append(f"  /\\ {g_tla}")
            lines.append(f'  /\\ st_{e.name}\' = "{t.to}"')
            for r in t.acq:
                lines.append(f"  /\\ res_{r}' = res_{r} + 1")
                touched.add(f"res_{r}")
            for r in t.rel:
                lines.append(f"  /\\ res_{r} > 0 /\\ res_{r}' = res_{r} - 1")
                touched.add(f"res_{r}")
            for vn, raw_eff in (t.effects or {}).items():
                if vn in var_names:
                    eff_stmt = _format_var_effect_tla(
                        vn, raw_eff, ent_names, res_names, var_names
                    )
                    if eff_stmt:
                        lines.append(f"  /\\ {eff_stmt}")
                        touched.add(vn)
            unchanged = [v for v in all_vars if v not in touched]
            if unchanged:
                lines.append(f"  /\\ UNCHANGED <<{', '.join(unchanged)}>>")
            lines.append("")

    lines.append("Next == " + (" \\/ ".join(actions) if actions else "UNCHANGED vars"))
    lines.append("")
    lines.append("Spec == Init /\\ [][Next]_vars /\\ WF_vars(Next)")
    lines.append("")
    term_preds = []
    for e in m.ents.values():
        tset = ", ".join(f'"{s}"' for s in sorted(e.terminal))
        term_preds.append(f'(st_{e.name} = "NONE" \\/ st_{e.name} \\in {{{tset}}})')
    lines.append("Complete == " + " /\\ ".join(term_preds))
    res_zero = " /\\ ".join(f"res_{r} = 0" for r in res_names) or "TRUE"
    lines.append(f"ResourceConservation == Complete => ({res_zero})")
    safety_conjuncts = ["ResourceConservation"]
    bounds_tla = _compile_var_bounds_pred(m, "tla")
    if bounds_tla:
        lines.append(f"VarBoundsInv == {bounds_tla}")
        safety_conjuncts.append("VarBoundsInv")
    for inv_name, inv_body in _compile_invariant_defs(
        m, "tla", ent_names, res_names, var_names
    ):
        lines.append(f"{inv_name} == {inv_body}")
        safety_conjuncts.append(inv_name)
    lines.append("SafetyInv == " + " /\\ ".join(safety_conjuncts))
    lines.append("EventuallyComplete == <>Complete")
    liveness_defs = _collect_liveness_defs(m, "tla")
    for live_name, live_body in liveness_defs:
        lines.append(f"{live_name} == {live_body}")
    lines.append(
        "============================================================================="
    )
    lines.append("\\* Companion TLC .cfg:")
    for cfg_line in export_tla_cfg(m).splitlines():
        lines.append(f"\\* {cfg_line}")
    return "\n".join(lines) + "\n"


def export_quint(m: Any) -> str:
    """Compile closure model into a Quint (.qnt) specification producing ITF JSON traces."""
    mod = _pascal(m.meta.get("name") or next(iter(m.ents), "Domain"))
    ent_names = list(m.ents)
    res_names = list(m.resources)
    var_specs = getattr(m, "vars", {})
    var_names = list(var_specs)
    lines = [f"module {mod} {{"]
    for e in ent_names:
        lines.append(f"  var st_{e}: str")
    for r in res_names:
        lines.append(f"  var res_{r}: int")
    for v, spec in var_specs.items():
        vtype = "bool" if isinstance(spec.get("init"), bool) else "int"
        lines.append(f"  var {v}: {vtype}")
    lines.append("")
    lines.append("  action init = all {")
    init_stmts = [f'    st_{e}\' = "NONE"' for e in ent_names]
    init_stmts += [f"    res_{r}' = 0" for r in res_names]
    for v, spec in var_specs.items():
        iv = spec.get("init", 0)
        qval = "true" if iv is True else ("false" if iv is False else str(iv))
        init_stmts.append(f"    {v}' = {qval}")
    lines.append(",\n".join(init_stmts))
    lines.append("  }")
    lines.append("")

    all_vars = (
        [f"st_{e}" for e in ent_names] + [f"res_{r}" for r in res_names] + var_names
    )
    act_names: list[str] = []
    atomic_bundles, consumed_tids, consumed_creates = _collect_atomic_tx_bundles_ext(m)
    for bundle_name, trs in atomic_bundles:
        an = f"tx_{_snake(bundle_name)}"
        act_names.append(an)
        stmts: list[str] = []
        touched: set[str] = set()
        res_delta: dict[str, int] = collections.defaultdict(int)
        for tr in trs:
            stmts.append(f'    st_{tr.ent} == "{tr.frm}"')
            if tr.guard:
                g_qnt = _compile_guard_expr(
                    tr.guard, "quint", ent_names, res_names, var_names
                )
                if g_qnt:
                    stmts.append(f"    {g_qnt}")
            stmts.append(f'    st_{tr.ent}\' = "{tr.to}"')
            touched.add(f"st_{tr.ent}")
            for r in tr.acq:
                res_delta[r] += 1
            for r in tr.rel:
                res_delta[r] -= 1
        var_updates, _ = compile_atomic_bundle_var_updates(
            trs, "quint", ent_names, res_names, var_names
        )
        for vn, stmt in var_updates:
            stmts.append(f"    {stmt}")
            touched.add(vn)
        for r, delta in res_delta.items():
            if delta > 0:
                stmts.append(f"    res_{r}' = res_{r} + {delta}")
                touched.add(f"res_{r}")
            elif delta < 0:
                stmts.append(f"    res_{r} >= {-delta}")
                stmts.append(f"    res_{r}' = res_{r} - {-delta}")
                touched.add(f"res_{r}")
        for uv in all_vars:
            if uv not in touched:
                stmts.append(f"    {uv}' = {uv}")
        lines.append(f"  action {an} = all {{")
        lines.append(",\n".join(stmts))
        lines.append("  }")

    for e in m.ents.values():
        if e.created and e.name not in consumed_creates:
            an = f"create_{e.name}"
            act_names.append(an)
            stmts = [f'    st_{e.name} == "NONE"']
            if e.created.get("guard"):
                g_qnt = _compile_guard_expr(
                    e.created["guard"], "quint", ent_names, res_names, var_names
                )
                if g_qnt:
                    stmts.append(f"    {g_qnt}")
            stmts.append(f'    st_{e.name}\' = "{e.initial}"')
            touched = {f"st_{e.name}"}
            for r in e.created["acq"]:
                stmts.append(f"    res_{r}' = res_{r} + 1")
                touched.add(f"res_{r}")
            for r in e.created["rel"]:
                stmts.append(f"    res_{r} > 0")
                stmts.append(f"    res_{r}' = res_{r} - 1")
                touched.add(f"res_{r}")
            for vn, raw_eff in (e.created.get("effects") or {}).items():
                if vn in var_specs:
                    eff_stmt = _format_var_effect_quint(
                        vn, raw_eff, ent_names, res_names, var_names
                    )
                    if eff_stmt:
                        stmts.append(f"    {eff_stmt}")
                        touched.add(vn)
            for uv in all_vars:
                if uv not in touched:
                    stmts.append(f"    {uv}' = {uv}")
            lines.append(f"  action {an} = all {{")
            lines.append(",\n".join(stmts))
            lines.append("  }")
        for t in e.trans:
            if t.id in consumed_tids:
                continue
            an = f"step_{t.id.lower()}"
            act_names.append(an)
            stmts = [f'    st_{e.name} == "{t.frm}"']
            if t.guard:
                g_qnt = _compile_guard_expr(
                    t.guard, "quint", ent_names, res_names, var_names
                )
                if g_qnt:
                    stmts.append(f"    {g_qnt}")
            stmts.append(f'    st_{e.name}\' = "{t.to}"')
            touched = {f"st_{e.name}"}
            for r in t.acq:
                stmts.append(f"    res_{r}' = res_{r} + 1")
                touched.add(f"res_{r}")
            for r in t.rel:
                stmts.append(f"    res_{r} > 0")
                stmts.append(f"    res_{r}' = res_{r} - 1")
                touched.add(f"res_{r}")
            for vn, raw_eff in (t.effects or {}).items():
                if vn in var_specs:
                    eff_stmt = _format_var_effect_quint(
                        vn, raw_eff, ent_names, res_names, var_names
                    )
                    if eff_stmt:
                        stmts.append(f"    {eff_stmt}")
                        touched.add(vn)
            for uv in all_vars:
                if uv not in touched:
                    stmts.append(f"    {uv}' = {uv}")
            lines.append(f"  action {an} = all {{")
            lines.append(",\n".join(stmts))
            lines.append("  }")

    lines.append("")
    lines.append("  action step = any {")
    lines.append(",\n".join(f"    {an}" for an in act_names) or "    init")
    lines.append("  }")
    lines.append("")
    term_preds = []
    for e in m.ents.values():
        tset = ", ".join(f'"{s}"' for s in sorted(e.terminal))
        term_preds.append(
            f'(st_{e.name} == "NONE" or Set({tset}).contains(st_{e.name}))'
        )
    lines.append("  val complete = " + " and ".join(term_preds))
    res_zero = " and ".join(f"res_{r} == 0" for r in res_names) or "true"
    safety_conjuncts = [f"(not(complete) or ({res_zero}))"]
    bounds_qnt = _compile_var_bounds_pred(m, "quint")
    if bounds_qnt:
        lines.append(f"  val varBoundsInv = {bounds_qnt}")
        safety_conjuncts.append("varBoundsInv")
    for inv_name, inv_body in _compile_invariant_defs(
        m, "quint", ent_names, res_names, var_names
    ):
        lines.append(f"  val {inv_name} = {inv_body}")
        safety_conjuncts.append(inv_name)
    lines.append("  val safetyInv = " + " and ".join(safety_conjuncts))
    lines.append("  temporal eventuallyComplete = eventually(complete)")
    for live_name, live_body in _collect_liveness_defs(m, "quint"):
        lines.append(f"  temporal {live_name} = {live_body}")
    lines.append("}")
    return "\n".join(lines) + "\n"


_SOFTLOCK_TOKENS = frozenset(
    {
        "COOLING",
        "SUSPENSE",
        "PENDING",
        "FROZEN",
        "LOCKED",
        "HOLD",
        "WAITING",
        "PAUSED",
        "SUSPENDED",
    }
)


def _needs_anti_softlock(status: str, behavior: str) -> bool:
    if behavior == "ASYNC_HOLD_ESCAPE":
        return True
    parts = [p for p in re.split(r"[_\-\s:/]+", str(status or "").upper()) if p]
    return any(p in _SOFTLOCK_TOKENS for p in parts)


def export_story(m: Any) -> str:
    """Export a lint-valid 6-dimension arc-verify Storyline YAML skeleton honoring code_bindings."""
    story_id = re.sub(
        r"[^a-z0-9_]+", "_", str(m.meta.get("name") or "closure_story").lower()
    ).strip("_")
    bindings = getattr(m, "code_bindings", {}) or {}
    ent_bindings = bindings.get("entities") if isinstance(bindings, dict) else {}
    if not isinstance(ent_bindings, dict):
        ent_bindings = {}
    var_specs = getattr(m, "vars", {}) or {}

    first_ent = next(iter(m.ents.values()))
    first_eb = ent_bindings.get(first_ent.name)
    first_tbl = (
        str(first_eb.get("table") or first_ent.name).strip()
        if isinstance(first_eb, dict)
        else first_ent.name
    )

    world_flags: list[tuple[str, str]] = []
    seen_flag_keys: set[str] = set()
    init_flags: list[tuple[str, Any]] = []
    ent_primary_flag: dict[str, str] = {}

    def _add_flag(fk: str, src: str, init_val: Any) -> None:
        if fk in seen_flag_keys:
            return
        seen_flag_keys.add(fk)
        world_flags.append((fk, src))
        init_flags.append((fk, init_val))

    for e in m.ents.values():
        eb = ent_bindings.get(e.name)
        tbl = str(eb.get("table") or e.name).strip() if isinstance(eb, dict) else e.name
        st_col = (
            str(eb.get("status_column") or "status").strip()
            if isinstance(eb, dict)
            else "status"
        )
        pk = f"{tbl}_{st_col.lower()}"
        ent_primary_flag[e.name] = pk
        _add_flag(pk, f"{tbl}.{st_col}", e.initial)
        if isinstance(eb, dict):
            for ac in eb.get("amount_columns") or []:
                ac_s = str(ac).strip()
                if ac_s:
                    ak = f"{tbl}_{ac_s.lower()}"
                    init_v = (
                        var_specs[ac_s].get("init", 0)
                        if ac_s in var_specs and isinstance(var_specs[ac_s], dict)
                        else 0
                    )
                    _add_flag(ak, f"{tbl}.{ac_s}", init_v)
            for vc in eb.get("version_columns") or []:
                vc_s = str(vc).strip()
                if vc_s:
                    vk = f"{tbl}_{vc_s.lower()}"
                    _add_flag(vk, f"{tbl}.{vc_s}", 1)
    for r in m.resources:
        if r.startswith(("lock:", "quota:")):
            rk = re.sub(r"[^a-z0-9_]+", "_", r.lower()).strip("_")
            _add_flag(rk, r, 0)
        else:
            _add_flag(f"res_{r}", f"resource:{r}", 0)
    if isinstance(ent_bindings, dict):
        for en in sorted(ent_bindings):
            if en in m.ents:
                continue
            eb = ent_bindings.get(en)
            if not isinstance(eb, dict):
                continue
            tbl = str(eb.get("table") or en).strip()
            has_cols = False
            st_col = str(eb.get("status_column") or "").strip()
            if st_col:
                _add_flag(f"{tbl}_{st_col.lower()}", f"{tbl}.{st_col}", "INIT")
                has_cols = True
            for ac in eb.get("amount_columns") or []:
                ac_s = str(ac).strip()
                if ac_s:
                    _add_flag(f"{tbl}_{ac_s.lower()}", f"{tbl}.{ac_s}", 0)
                    has_cols = True
            for vc in eb.get("version_columns") or []:
                vc_s = str(vc).strip()
                if vc_s:
                    _add_flag(f"{tbl}_{vc_s.lower()}", f"{tbl}.{vc_s}", 1)
                    has_cols = True
            if not has_cols:
                _add_flag(f"{tbl}_active_count", f"{tbl}.count", 0)
    async_events: list[str] = []
    seen_async: set[str] = set()

    def _add_async(ev_name: Any) -> None:
        ev_s = str(ev_name or "").strip()
        if ev_s and ev_s not in seen_async:
            seen_async.add(ev_s)
            async_events.append(ev_s)

    for e in m.ents.values():
        if isinstance(e.created, dict):
            for ev in e.created.get("emits") or []:
                _add_async(ev)
            for ev in e.created.get("post_commit_emits") or []:
                _add_async(ev)
        for t in e.trans:
            for ev in getattr(t, "emits", []) or []:
                _add_async(ev)
            for ev in getattr(t, "post_commit_emits", []) or []:
                _add_async(ev)
    for sc in (getattr(m, "tx_scopes", {}) or {}).values():
        if isinstance(sc, dict):
            for ev in sc.get("post_commit_emits") or []:
                _add_async(ev)
    for sb in (bindings.get("cross_tx_splits") or {}).values():
        if isinstance(sb, dict) and sb.get("event"):
            _add_async(sb.get("event"))
    for ev_name, ev_src in (getattr(m, "src", {}) or {}).items():
        if str(ev_src or "").strip().lower() == "internal":
            _add_async(ev_name)
    for ev in sorted(async_events):
        ak = "async_" + (re.sub(r"[^a-z0-9_]+", "_", ev.lower()) or "default")
        _add_flag(ak, f"topic:{ev}", "IDLE")

    lines = [
        f"story_id: {story_id}",
        f"focal_entity: {first_tbl}.id",
        "world_flags:",
    ]
    for fk, src in world_flags:
        lines.append(f"  {fk}: {src}")
    lines.append("checkpoints:")
    lines.append("  - save_id: save_01_initial")
    lines.append("    parent: root")
    lines.append("    engine: dir")
    lines.append("    assert_flags:")
    for fk, iv in init_flags:
        lines.append(f"      {fk}: {iv}")
    lines.append("routes:")
    endings: list[str] = []
    for e in m.ents.values():
        pk = ent_primary_flag[e.name]
        if e.created:
            rid = re.sub(r"[^a-z0-9_]+", "_", f"route_create_{e.name}".lower())
            end_id = re.sub(
                r"[^A-Z0-9_]+", "_", f"END_CREATE_{e.name}_{e.initial}".upper()
            )
            if end_id not in endings:
                endings.append(end_id)
            lines.append(f"  - route_id: {rid}")
            lines.append("    load_save: save_01_initial")
            lines.append("    runner_type: fullstack_e2e")
            lines.append(f"    write_scope: [tests/e2e/{rid}_test.go]")
            lines.append(f"    runtime_ns: ns_{rid}")
            lines.append("    sequence:")
            lines.append("      - step: 1")
            lines.append(f"        choice: {e.name}.{e.created['event']}")
            lines.append("        expected_behavior: ALLOW_TRANSITION")
            lines.append(f"        before_state: {{{pk}: NONE}}")
            lines.append(f"        expect_status: {e.initial}")
            lines.append(f"        butterfly_probes: {{{pk}: {e.initial}}}")
            if _needs_anti_softlock(e.initial, "ALLOW_TRANSITION"):
                lines.append("        anti_softlock: bounded_timer_converges")
            lines.append(f"    unlocks_ending: {end_id}")
        for t in e.trans:
            rid = re.sub(r"[^a-z0-9_]+", "_", f"route_{e.name}_{t.id}".lower())
            end_id = re.sub(r"[^A-Z0-9_]+", "_", f"END_{e.name}_{t.to}".upper())
            if end_id not in endings:
                endings.append(end_id)
            ev_src = m.src.get(t.ev, "actor")
            behavior = "ALLOW_TRANSITION"
            if ev_src == "timer":
                behavior = "ASYNC_HOLD_ESCAPE"
            lines.append(f"  - route_id: {rid}")
            lines.append("    load_save: save_01_initial")
            lines.append("    runner_type: fullstack_e2e")
            lines.append(f"    write_scope: [tests/e2e/{rid}_test.go]")
            lines.append(f"    runtime_ns: ns_{rid}")
            lines.append("    sequence:")
            lines.append("      - step: 1")
            lines.append(f"        choice: {e.name}.{t.ev}")
            lines.append(f"        expected_behavior: {behavior}")
            lines.append(f"        before_state: {{{pk}: {t.frm}}}")
            lines.append(f"        expect_status: {t.to}")
            lines.append(f"        butterfly_probes: {{{pk}: {t.to}}}")
            if _needs_anti_softlock(t.to, behavior):
                lines.append("        anti_softlock: timer_converges_to_terminal")
            lines.append(f"    unlocks_ending: {end_id}")
        for state, policy in e.race.items():
            rid = re.sub(r"[^a-z0-9_]+", "_", f"route_race_{e.name}_{state}".lower())
            end_id = re.sub(r"[^A-Z0-9_]+", "_", f"END_RACE_{e.name}_{state}".upper())
            if end_id not in endings:
                endings.append(end_id)
            lines.append(f"  - route_id: {rid}")
            lines.append("    load_save: save_01_initial")
            lines.append("    runner_type: fullstack_e2e")
            lines.append(f"    write_scope: [tests/e2e/{rid}_test.go]")
            lines.append(f"    runtime_ns: ns_{rid}")
            lines.append("    sequence:")
            lines.append("      - step: 1")
            lines.append(f"        choice: {e.name}.concurrent_race_{state}")
            lines.append("        expected_behavior: CONCURRENT_CONTENTION")
            lines.append(f"        before_state: {{{pk}: {state}}}")
            lines.append("        expect_status: SINGLE_WINNER")
            lines.append(f"        butterfly_probes: {{{pk}: RESOLVED}}")
            lines.append("        forbidden_effects: [DOUBLE_TRANSITION, LOST_UPDATE]")
            lines.append(f"    unlocks_ending: {end_id}")
    lines.append("required_endings:")
    for end_id in endings:
        lines.append(f"  - {end_id}")
    return "\n".join(lines) + "\n"
