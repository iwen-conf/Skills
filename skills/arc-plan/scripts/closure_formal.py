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


def check_api_closure_parity(m: Any, manifest: Any, add: Any) -> None:
    """Validate that mutating leaves, cross-tx splits, and unresolved edges from *.api-closure.yaml are modeled or waived."""
    if not isinstance(manifest, dict):
        add("R23", "ERROR", "api_closure", "API 业务闭包清单必须是 YAML/JSON 映射对象")
        return
    entity_tokens: set[str] = set()
    for name in getattr(m, "ents", {}):
        entity_tokens.update(_table_variants(name))
    for name in getattr(m, "vars", {}):
        entity_tokens.update(_table_variants(name))
    for name in getattr(m, "resources", {}):
        entity_tokens.update(_table_variants(name))
    for sc in (getattr(m, "tx_scopes", {}) or {}).values():
        if isinstance(sc, dict):
            for tbl in sc.get("tables") or []:
                entity_tokens.update(_table_variants(tbl))
    bindings = getattr(m, "code_bindings", {}) or {}
    bound_ents = bindings.get("entities") or {}
    if isinstance(bound_ents, dict):
        for en, eb in bound_ents.items():
            entity_tokens.update(_table_variants(en))
            if isinstance(eb, dict) and eb.get("table"):
                entity_tokens.update(_table_variants(eb["table"]))
    bound_leaves = {_norm_tok(x) for x in (bindings.get("leaf_nodes") or [])}
    bound_dyn = {
        _norm_tok(k)
        for k, v in (bindings.get("resolved_dynamic_edges") or {}).items()
        if v
    }

    def covers_table(table: str) -> bool:
        return any(tk in entity_tokens for tk in _table_variants(table))

    def _emit_r23(target: str, msg: str, aliases: tuple[str, ...]) -> None:
        try:
            add("R23", "ERROR", target, msg, "", aliases=aliases)
        except TypeError:
            add("R23", "ERROR", target, msg)

    for leaf in manifest.get("leaf_nodes") or []:
        if not isinstance(leaf, dict) or not leaf.get("mutating"):
            continue
        nid = str(leaf.get("node_id") or "")
        sym = str(leaf.get("symbol") or "")
        effects = leaf.get("state_effects") or []
        uncovered = [
            str(e.get("table") or "")
            for e in effects
            if isinstance(e, dict)
            and str(e.get("operation") or "") != "READ"
            and not covers_table(str(e.get("table") or ""))
        ]
        if uncovered:
            aliases = tuple(x for x in (nid, sym, *uncovered) if x)
            _emit_r23(
                f"leaf:{nid or sym}",
                f"API 闭包变更叶子「{sym}」涉及表 {', '.join(uncovered)} 未在 .closure.yaml 建模或豁免",
                aliases,
            )
            continue
        if _norm_tok(nid) in bound_leaves or _norm_tok(sym) in bound_leaves:
            continue

    raw_splits = [
        sp for sp in (manifest.get("cross_tx_splits") or []) if isinstance(sp, dict)
    ]
    if raw_splits and not getattr(m, "model_options", {}).get(
        "simulate_crash_mid_cascade"
    ):
        for sp in raw_splits:
            sp_id = str(sp.get("split_id") or "")
            to_tgt = str(sp.get("to_target") or "")
            aliases = tuple(
                x
                for x in (
                    sp_id,
                    to_tgt,
                    "model_options.simulate_crash_mid_cascade",
                    "simulate_crash_mid_cascade",
                    "R21_CRASH_MODE",
                )
                if x
            )
            _emit_r23(
                f"split:{sp_id or to_tgt or 'cross_tx'}",
                f"API 闭包存在跨事务/提交后切分点「{sp_id or to_tgt}」，但 .closure.yaml 未开启 simulate_crash_mid_cascade: true",
                aliases,
            )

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


def _collect_atomic_tx_bundles(m: Any) -> tuple[list[tuple[str, list[Any]]], set[str]]:
    bundles: list[tuple[str, list[Any]]] = []
    consumed_tids: set[str] = set()
    tid_map = getattr(m, "tid", {}) or {}
    ent_order = {name: i for i, name in enumerate(getattr(m, "ents", {}))}
    for sc_name, sc in (getattr(m, "tx_scopes", {}) or {}).items():
        by_ev: dict[str, list[Any]] = collections.defaultdict(list)
        for atid in sc.get("atomic_transitions") or []:
            tr = tid_map.get(atid)
            if tr is not None:
                by_ev[tr.ev].append(tr)
        for ev, trs in by_ev.items():
            if len(trs) >= 2:
                trs.sort(key=lambda t: ent_order.get(t.ent, 0))
                bundles.append((f"{sc_name}_{ev}", trs))
                for tr in trs:
                    consumed_tids.add(tr.id)
    return bundles, consumed_tids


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
    atomic_bundles, consumed_tids = _collect_atomic_tx_bundles(m)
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
        if e.created:
            act = f"Create_{_pascal(e.name)}"
            actions.append(act)
            touched = {f"st_{e.name}"}
            lines.append(f"{act} ==")
            lines.append(f'  /\\ st_{e.name} = "NONE"')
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
    lines.append("SafetyInv == ResourceConservation")
    lines.append("EventuallyComplete == <>Complete")
    lines.append(
        "============================================================================="
    )
    lines.append("\\* Companion TLC .cfg:")
    lines.append("\\* SPECIFICATION Spec")
    lines.append("\\* INVARIANT SafetyInv")
    lines.append("\\* PROPERTY EventuallyComplete")
    return "\n".join(lines) + "\n"


def export_quint(m: Any) -> str:
    """Compile closure model into a Quint (.qnt) specification producing ITF JSON traces."""
    mod = _pascal(m.meta.get("name") or next(iter(m.ents), "Domain"))
    ent_names = list(m.ents)
    res_names = list(m.resources)
    var_specs = getattr(m, "vars", {})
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
        [f"st_{e}" for e in ent_names]
        + [f"res_{r}" for r in res_names]
        + list(var_specs)
    )
    act_names: list[str] = []
    atomic_bundles, consumed_tids = _collect_atomic_tx_bundles(m)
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
                    tr.guard, "quint", ent_names, res_names, list(var_specs)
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
            trs, "quint", ent_names, res_names, list(var_specs)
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
        if e.created:
            an = f"create_{e.name}"
            act_names.append(an)
            stmts = [f'    st_{e.name} == "NONE"', f'    st_{e.name}\' = "{e.initial}"']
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
                        vn, raw_eff, ent_names, res_names, list(var_specs)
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
                    t.guard, "quint", ent_names, res_names, list(var_specs)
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
                        vn, raw_eff, ent_names, res_names, list(var_specs)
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
    lines.append(f"  val safetyInv = not(complete) or ({res_zero})")
    lines.append("  temporal eventuallyComplete = eventually(complete)")
    lines.append("}")
    return "\n".join(lines) + "\n"


def export_story(m: Any) -> str:
    """Export a lint-valid 6-dimension arc-verify Storyline YAML skeleton from closure model."""
    story_id = re.sub(
        r"[^a-z0-9_]+", "_", str(m.meta.get("name") or "closure_story").lower()
    ).strip("_")
    first_ent = next(iter(m.ents.values()))
    lines = [
        f"story_id: {story_id}",
        f"focal_entity: {first_ent.name}.id",
        "world_flags:",
    ]
    for e in m.ents.values():
        lines.append(f"  {e.name}_status: {e.name}.status")
    for r in m.resources:
        lines.append(f"  res_{r}: resource:{r}")
    lines.append("checkpoints:")
    lines.append("  - save_id: save_01_initial")
    lines.append("    parent: root")
    lines.append("    engine: dir")
    lines.append("    assert_flags:")
    for e in m.ents.values():
        lines.append(f"      {e.name}_status: {e.initial}")
    lines.append("routes:")
    endings: list[str] = []
    for e in m.ents.values():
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
            lines.append(f"    write_scope: [tests/e2e/{story_id}_test.go]")
            lines.append(f"    runtime_ns: ns_{rid}")
            lines.append("    sequence:")
            lines.append("      - step: 1")
            lines.append(f"        choice: {e.name}.{t.ev}")
            lines.append(f"        expected_behavior: {behavior}")
            lines.append(f"        before_state: {{{e.name}_status: {t.frm}}}")
            lines.append(f"        expect_status: {t.to}")
            lines.append(f"        butterfly_probes: {{{e.name}_status: {t.to}}}")
            if behavior == "ASYNC_HOLD_ESCAPE":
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
            lines.append(f"    write_scope: [tests/e2e/{story_id}_race_test.go]")
            lines.append(f"    runtime_ns: ns_{rid}")
            lines.append("    sequence:")
            lines.append("      - step: 1")
            lines.append(f"        choice: {e.name}.concurrent_race_{state}")
            lines.append("        expected_behavior: CONCURRENT_CONTENTION")
            lines.append(f"        before_state: {{{e.name}_status: {state}}}")
            lines.append("        expect_status: SINGLE_WINNER")
            lines.append(f"        butterfly_probes: {{{e.name}_status: RESOLVED}}")
            lines.append(f"        forbidden_effects: [DOUBLE_TRANSITION, LOST_UPDATE]")
            lines.append(f"    unlocks_ending: {end_id}")
    lines.append("required_endings:")
    for end_id in endings:
        lines.append(f"  - {end_id}")
    return "\n".join(lines) + "\n"
