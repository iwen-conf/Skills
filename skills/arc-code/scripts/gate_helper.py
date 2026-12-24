#!/usr/bin/env python3
"""Standalone Python helper engine for skills/arc-code/scripts/gate.sh."""

import errno
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import time

ART = ".arc/artifacts/"
ARC_DIR = ".arc/"
DOCS = (".md", ".mdx", ".markdown", ".rst", ".adoc")
TS = (".ts", ".tsx", ".mts", ".cts")
JS_LIKE = TS + (".js", ".jsx", ".mjs", ".cjs")
BLOB_LIMIT = 4 << 20
HUNK = re.compile(rb"^@@ -[0-9,]+ \+([0-9]+)")
DIFF_OPTS = ["-U0", "--no-color", "--no-ext-diff", "--no-textconv"]
TEST_DIRS = {
    "test",
    "tests",
    "Tests",
    "__tests__",
    "testdata",
    "fixtures",
    "spec",
    "specs",
    "e2e",
    "androidTest",
    "ohosTest",
    ".maestro",
}
TEST_FILE = re.compile(
    r"(?:^test_.*\.py|_test\.(?:go|py|dart)|\.(?:test|spec)\.[cm]?[jt]sx?|_spec\.rb"
    r"|Tests?\.(?:java|kt|kts|swift|cs)|\.test\.ets|^conftest\.py)$"
)
# A red run must fail inside a test; these mean the test never compiled, imported or ran.
BUILD_ERROR = re.compile(
    r"\[build failed\]|\bundefined: |\bcannot find package\b|\bcould not compile\b"
    r"|(?mi:^.*python[0-9.]*: No module named [^\r\n]+$)"
    r"|\berror\[E\d{4}\]|\bTS\d{4}:|Cannot find module|\bModuleNotFoundError:"
    r"|\bImportError:|\bSyntaxError:|\bERROR collecting\b|\berrors? during collection\b"
    r"|\bcannot find symbol\b|\bUnresolved reference\b|error: cannot find '[^']+' in scope"
    r"|(?m:^FAIL[ \t]+[^\r\n]+\[setup failed\]$)"
    r"|(?m:^go: [^\r\n]*no space left on device$)"
)
NO_TESTS = re.compile(
    r"\bno tests ran\b|\bno test files\b|\bNo tests? (?:files )?found\b"
    r"|\bno tests to run\b|^Ran 0 tests\b|\b0 passing\b|^\s*0 pass\b",
    re.M,
)
STUB_LINES = 20
MAX_GO_LINES = 1200
GENERATED_GO = re.compile(rb"^// Code generated .* DO NOT EDIT\.\r?$", re.M)
GO_FUNC_DECL = re.compile(
    r"^func\s+(?:\([^)]*\)\s*)?([A-Za-z_][A-Za-z0-9_]*)\s*(?:\[[^\]]*\])?\s*\("
)
GO_TEST_FUNC = re.compile(r"^(?:Test|Benchmark|Fuzz|Example)(?:[A-Z0-9_]|$)")
PLACEHOLDER = [
    (None, re.compile(p))
    for p in (
        r"\bTODO\b",
        r"\bFIXME\b",
        r"(?<!\.)\bXXX\b",
        r"\bTBD\b",
        r"\bpanic\(\s*\"(?i:not implemented|todo)\"\s*\)",
        r"\bthrow\s+new\s+Error\(\s*[\"'`](?i:not implemented|todo)[\"'`]\s*\)",
        r"\braise\s+NotImplementedError\b",
        r"\b(?:unimplemented|todo)!\s*\(",
        r"(?://|#|/\*|<!--)\s*(?:\.\.\.|\u2026)",
        r"(?i)(?://|#|/\*|<!--)\s*(?:\.\.\.\s*)?(?:existing code|rest of (?:the )?"
        r"(?:code|file|implementation|function|method|class|logic))\b",
        r"(?://|#|/\*|<!--)\s*(?:(?:\.\.\.|\u2026)\s*)?(?:其余|其他|剩余|以下|原有|此处)(?:代码|逻辑|实现|内容|部分|字段)(?:保持)?(?:不变|省略|略)",
        r"(?://|#|/\*|<!--)\s*省略(?:其余|其他|后续|上述|中间)(?:代码|逻辑|实现|内容)",
    )
]
SUPPRESSION = [
    (None, re.compile(p))
    for p in (
        r"//\s*nolint\b",
        r"\beslint-disable",
        r"\boxlint-disable",
        r"@ts-(?:ignore|expect-error|nocheck)\b",
        r"#\s*type:\s*ignore\b",
        r"#\s*noqa\b",
        r"#\s*pyright:\s*ignore\b",
    )
]
TS_ANY_RULES = (
    re.compile(r":\s*any\b(?!\s+[A-Za-z_$])"),
    re.compile(r"\bas\s+any\b(?!\s+[A-Za-z_$])"),
)
JSX_UI_EXTS = (".tsx", ".jsx", ".astro")
GENERATED_WEB_PATH = re.compile(
    r"(?:^|/)(?:generated|__generated__)/|\.gen\.[cm]?[jt]sx?$"
)
STATIC_CLICK_TAGS = {
    "div",
    "span",
    "p",
    "section",
    "article",
    "header",
    "footer",
    "main",
    "aside",
    "li",
    "ul",
    "ol",
    "h1",
    "h2",
    "h3",
    "h4",
    "h5",
    "h6",
    "img",
    "svg",
}
ROLE_FAKE_TAGS = {"div", "span", "p", "section", "article", "li"}
ROLE_FAKE_RE = re.compile(
    r"""\brole\s*=\s*(?:["'](?:button|link|checkbox|radio|textbox)["']|\{\s*["'](?:button|link|checkbox|radio|textbox)["']\s*\})"""
)
BAD_HREF_RE = re.compile(
    r"""\bhref\s*=\s*(?:["'](?:#|javascript:[^"']*)["']|\{\s*["'](?:#|javascript:[^"']*)["']\s*\})"""
)
STOP_PROP_ONLY_RE = re.compile(
    r"""^\{\s*(?:\(\s*[A-Za-z_$][\w$]*(?:\s*:\s*[^)]+)?\s*\)|[A-Za-z_$][\w$]*)\s*=>\s*(?:\{\s*)?[A-Za-z_$][\w$]*\.stopPropagation\(\s*\)\s*;?\s*(?:\}\s*)?\}$"""
)
FRAMER_MOTION_RE = re.compile(r"""(?:from|import)\s+["']framer-motion["']""")
CSS_STYLE_EXTS = (".css", ".scss", ".less")
ZOOM_CHECK_EXTS = (".html", ".astro", ".tsx", ".jsx")
TRANSITION_ALL_CLASS_RE = re.compile(
    r"(?<![A-Za-z0-9_-])transition-all(?![A-Za-z0-9_-])"
)
TRANSITION_ALL_CSS_RE = re.compile(r"\btransition\s*:\s*all\b", re.I)
OUTLINE_NONE_RE = re.compile(
    r"(?<![A-Za-z0-9_-])outline-(?:none|0)(?![A-Za-z0-9_-])|\boutline\s*:\s*(?:none|0)\b"
)
FOCUS_REPLACEMENT_RE = re.compile(
    r"focus-visible:(?!outline-(?:none|0)\b)|focus:ring|focus:outline-(?!none\b|0\b)|ring-offset|focusRing"
)
POS_TABINDEX_RE = re.compile(
    r"""\btabIndex\s*=\s*(?:\{\s*[1-9]\d*\s*\}|["'][1-9]\d*["'])""", re.I
)
ZOOM_DISABLE_RE = re.compile(
    r"\b(?:user-scalable\s*=\s*no|maximum-scale\s*=\s*1(?:\.0+)?(?![0-9.]))", re.I
)
GO_NAMED_IFACE = re.compile(
    r"^\s*type\s+[A-Za-z_][A-Za-z0-9_]*(?:\s*\[[^\]]+\])?\s+interface\s*\{"
)
GO_GROUP_NAMED_IFACE = re.compile(
    r"^\s*[A-Za-z_][A-Za-z0-9_]*(?:\s*\[[^\]]+\])?\s+interface\s*\{"
)
GO_INLINE_IFACE = re.compile(r"\binterface\s*\{")
GO_EMPTY_IFACE = re.compile(r"\binterface\s*\{\s*\}")
GO_TYPE_GROUP_OPEN = re.compile(r"^\s*type\s*\(")
GO_VAR_ANY_DECL = re.compile(r"\bvar\s+any\b")
GO_FUNC_ANY_DECL = re.compile(r"\bfunc\s+any\s*(?:\[|\()")


def strip_js_comments_and_strings(all_lines):
    src = "\n".join(all_lines)
    out = []
    i, n = 0, len(src)
    state = "code"
    while i < n:
        ch = src[i]
        nxt = src[i + 1] if i + 1 < n else ""
        if state == "code":
            if ch == "/" and nxt == "/":
                out.extend((" ", " "))
                i += 2
                state = "line_comment"
            elif ch == "/" and nxt == "*":
                out.extend((" ", " "))
                i += 2
                state = "block_comment"
            elif ch in ('"', "'", "`"):
                out.append(" ")
                i += 1
                state = ch
            else:
                out.append(ch)
                i += 1
        elif state == "line_comment":
            if ch == "\n":
                out.append("\n")
                state = "code"
            else:
                out.append(" ")
            i += 1
        elif state == "block_comment":
            if ch == "*" and nxt == "/":
                out.extend((" ", " "))
                i += 2
                state = "code"
            else:
                out.append("\n" if ch == "\n" else " ")
                i += 1
        else:
            if ch == "\\" and i + 1 < n:
                out.append(" ")
                out.append("\n" if nxt == "\n" else " ")
                i += 2
            elif ch == state:
                out.append(" ")
                i += 1
                state = "code"
            elif ch == "\n" and state != "`":
                out.append("\n")
                i += 1
                state = "code"
            else:
                out.append("\n" if ch == "\n" else " ")
                i += 1
    return "".join(out).split("\n")


def go_type_block_lines(code_lines):
    in_block = [False] * len(code_lines)
    depth = 0
    for idx, line in enumerate(code_lines):
        if depth == 0 and GO_TYPE_GROUP_OPEN.match(line):
            depth = line.count("(") - line.count(")")
            in_block[idx] = True
            if depth < 0:
                depth = 0
            continue
        if depth > 0:
            in_block[idx] = True
            depth += line.count("(") - line.count(")")
            if depth < 0:
                depth = 0
    return in_block


GO_DYNAMIC_MAP_ALIAS = re.compile(r"\b(?:gin\.H|echo\.Map|fiber\.Map|logrus\.Fields)\b")
GO_TYPE_PARAM_HEAD = re.compile(
    r"^\s*(?:type\s+[A-Za-z_][A-Za-z0-9_]*|func\s+(?:\([^)]*\)\s*)?[A-Za-z_][A-Za-z0-9_]*)\s*\["
)
GO_GROUP_TYPE_PARAM_HEAD = re.compile(r"^\s*(?!map\b)[A-Za-z_][A-Za-z0-9_]*\s*\[")
GO_PARAM_ANY_CLAUSE = re.compile(
    r"^(\s*[A-Za-z_][A-Za-z0-9_]*(?:\s*,\s*[A-Za-z_][A-Za-z0-9_]*)*\s+)(any)(\s*)$"
)
GO_BARE_CTX_WITH_VALUE = re.compile(r"\bcontext\.WithValue\s*\(")
GO_BARE_CTX_VALUE = re.compile(r"(?:\bctx\b|\.Context\(\s*\))\.Value\s*\(")
GO_PRIMITIVE_CTX_KEY = re.compile(
    r'\bcontext\.WithValue\s*\([^,]+,\s*(?:"[^"]*"|`[^`]*`|-?\d+|true|false)\s*,'
)


def is_go_ctxkey_path(path):
    norm = "/" + path.replace("\\", "/").lower()
    return ("/ctxkey/" in norm) or norm.endswith(("/ctxkey.go", "/ctxkey_test.go"))


def mask_go_type_param_constraints(code_line, in_type_block):
    m = GO_TYPE_PARAM_HEAD.match(code_line)
    if m is None and in_type_block:
        m = GO_GROUP_TYPE_PARAM_HEAD.match(code_line)
    if m is None:
        return code_line
    open_idx = m.end() - 1
    depth = 0
    close_idx = -1
    clauses = []
    cstart = open_idx + 1
    for idx in range(open_idx, len(code_line)):
        ch = code_line[idx]
        if ch == "[":
            depth += 1
        elif ch == "]":
            depth -= 1
            if depth == 0:
                clauses.append((cstart, idx))
                close_idx = idx
                break
        elif ch == "," and depth == 1:
            clauses.append((cstart, idx))
            cstart = idx + 1
    if close_idx < 0:
        return code_line
    chars = list(code_line)
    for cs, ce in clauses:
        cm = GO_PARAM_ANY_CLAUSE.match(code_line[cs:ce])
        if cm:
            any_start = cs + cm.start(2)
            for k in range(any_start, any_start + 3):
                chars[k] = " "
    return "".join(chars)


def find_go_weak_type(code_line, in_type_block, raw_line="", path="", iwen_style=True):
    if GO_EMPTY_IFACE.search(code_line):
        return "interface{}"
    dyn_map = GO_DYNAMIC_MAP_ALIAS.search(code_line)
    if dyn_map:
        return dyn_map.group(0) + " dynamic map alias (use named struct DTO)"
    raw_no_comment = raw_line.split("//", 1)[0] if raw_line else ""
    if raw_no_comment and GO_PRIMITIVE_CTX_KEY.search(raw_no_comment):
        return "primitive/string key in context.WithValue (use typed pkg/ctxkey.Key[T])"
    if iwen_style and path and not is_go_ctxkey_path(path):
        if GO_BARE_CTX_WITH_VALUE.search(code_line):
            return "bare context.WithValue outside pkg/ctxkey (use typed ctxkey.Key[T].With)"
        if GO_BARE_CTX_VALUE.search(code_line):
            return (
                "bare ctx.Value(...) outside pkg/ctxkey (use typed ctxkey.Key[T].From)"
            )
    scan_line = mask_go_type_param_constraints(code_line, in_type_block)
    for m in re.finditer(r"\bany\b", scan_line):
        start, end = m.start(), m.end()
        before = scan_line[:start]
        after = scan_line[end:]
        if before.endswith("."):
            continue
        if re.match(r"^\s*:?=(?!=)", after) and not re.search(
            r"^\s*type\b.*=\s*$", before
        ):
            continue
        if GO_VAR_ANY_DECL.search(scan_line[max(0, start - 16) : end]):
            continue
        if GO_FUNC_ANY_DECL.search(
            scan_line[max(0, start - 16) : min(len(scan_line), end + 8)]
        ):
            continue
        return "any"
    if GO_INLINE_IFACE.search(scan_line):
        if GO_NAMED_IFACE.match(scan_line) or (
            in_type_block and GO_GROUP_NAMED_IFACE.match(scan_line)
        ):
            return None
        return "inline interface{...}"
    return None


def strip_go_comments_and_strings(all_lines):
    src = "\n".join(all_lines)
    out = []
    i, n = 0, len(src)
    state = "code"
    while i < n:
        ch = src[i]
        nxt = src[i + 1] if i + 1 < n else ""
        if state == "code":
            if ch == "/" and nxt == "/":
                out.extend((" ", " "))
                i += 2
                state = "line_comment"
                continue
            if ch == "/" and nxt == "*":
                out.extend((" ", " "))
                i += 2
                state = "block_comment"
                continue
            if ch == '"':
                out.append(" ")
                i += 1
                state = "dq"
                continue
            if ch == "'":
                out.append(" ")
                i += 1
                state = "sq"
                continue
            if ch == "`":
                out.append(" ")
                i += 1
                state = "raw_str"
                continue
            out.append(ch)
            i += 1
        elif state == "line_comment":
            if ch == "\n":
                out.append("\n")
                state = "code"
            else:
                out.append(" ")
            i += 1
        elif state == "block_comment":
            if ch == "*" and nxt == "/":
                out.extend((" ", " "))
                i += 2
                state = "code"
            else:
                out.append("\n" if ch == "\n" else " ")
                i += 1
        elif state in ("dq", "sq"):
            quote = '"' if state == "dq" else "'"
            if ch == "\\" and i + 1 < n:
                out.append(" ")
                out.append("\n" if nxt == "\n" else " ")
                i += 2
            elif ch == quote:
                out.append(" ")
                i += 1
                state = "code"
            elif ch == "\n":
                out.append("\n")
                i += 1
                state = "code"
            else:
                out.append(" ")
                i += 1
        elif state == "raw_str":
            if ch == "`":
                out.append(" ")
                i += 1
                state = "code"
            else:
                out.append("\n" if ch == "\n" else " ")
                i += 1
    return "".join(out).split("\n")


def git(root, args, ok=(0,)):
    proc = subprocess.run(
        ["git"] + list(args), cwd=root, stdout=subprocess.PIPE, stderr=subprocess.PIPE
    )
    if proc.returncode not in ok:
        err = proc.stderr.decode("utf-8", "replace").strip()
        sys.stderr.write("gate.sh: git %s failed: %s\n" % (args[0], err))
        sys.exit(2)
    return proc.stdout


def zsplit(data):
    return [os.fsdecode(item) for item in data.split(b"\0") if item]


def read_list(path):
    with open(path, "rb") as fh:
        return zsplit(fh.read())


def write_list(path, items):
    with open(path, "wb") as fh:
        for item in items:
            fh.write(os.fsencode(item) + b"\0")


def file_state(path):
    if os.path.islink(path):
        return "link:" + hashlib.sha256(
            os.fsencode(os.readlink(path))
        ).hexdigest(), None
    if os.path.isdir(path):
        return "dir", None
    if not os.path.isfile(path):
        return "missing", None
    digest = hashlib.sha256()
    data = None
    with open(path, "rb") as fh:
        if os.fstat(fh.fileno()).st_size <= BLOB_LIMIT:
            data = fh.read()
            digest.update(data)
        else:
            for chunk in iter(lambda: fh.read(1 << 20), b""):
                digest.update(chunk)
    return "sha256:" + digest.hexdigest(), data


def load_baseline(path):
    if not path:
        return {}
    try:
        with open(path, encoding="utf-8") as fh:
            data = json.load(fh)
        if not isinstance(data.get("files"), dict) or not isinstance(
            data.get("head"), str
        ):
            raise ValueError("missing head/files")
    except (OSError, ValueError, AttributeError) as exc:
        sys.stderr.write("gate.sh: unreadable baseline %s: %s\n" % (path, exc))
        sys.exit(2)
    return data


def snapshot(
    root, artdir, head, branch, task, out, scope, required, forbid_file, ceiling
):
    fields = git(
        root,
        ["status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames"],
    ).split(b"\0")
    entries, i = [], 0
    while i < len(fields):
        field = fields[i]
        i += 1
        if len(field) < 4:
            continue
        entry = {
            "xy": field[:2].decode("ascii", "replace"),
            "path": os.fsdecode(field[3:]),
        }
        if "R" in entry["xy"] or "C" in entry["xy"]:
            entry["orig"] = os.fsdecode(fields[i])
            i += 1
        if not (entry["path"] == ".arc" or entry["path"].startswith(ARC_DIR)):
            entries.append(entry)
    files = {}
    for entry in entries:
        for path in (entry["path"], entry.get("orig")):
            if not path or path in files or path == ".arc" or path.startswith(ARC_DIR):
                continue
            state, data = file_state(os.path.join(root, path))
            blob = None
            if data is not None:
                blob = "baseline-blobs/" + state.split(":", 1)[1]
                target = os.path.join(artdir, blob)
                if not os.path.exists(target):
                    os.makedirs(os.path.dirname(target), exist_ok=True)
                    with open(target, "wb") as fh:
                        fh.write(data)
            files[path] = {"hash": state, "blob": blob}
    record = {
        "version": 2,
        "task": task,
        "created_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "head": head,
        "branch": branch or None,
        "status": entries,
        "files": files,
        "scope": read_list(scope),
        "required_checks": read_list(required),
        "forbid_patterns": read_list(forbid_file),
        "delivery_ceiling": ceiling or None,
    }
    tmp = out + ".tmp"
    with open(tmp, "w", encoding="utf-8") as fh:
        json.dump(record, fh, indent=2, sort_keys=True)
        fh.write("\n")
    os.replace(tmp, out)
    print(len(files))


def head(baseline):
    print(load_baseline(baseline)["head"])


def contract(baseline, outdir):
    data = load_baseline(baseline)
    for key in ("scope", "required_checks", "forbid_patterns"):
        values = data.get(key, [])
        if not isinstance(values, list) or any(
            not isinstance(v, str) or not v for v in values
        ):
            raise ValueError("invalid frozen " + key)
        write_list(os.path.join(outdir, "frozen-" + key), values)
    ceiling = data.get("delivery_ceiling")
    if ceiling is not None and (not isinstance(ceiling, str) or not ceiling):
        raise ValueError("invalid frozen delivery_ceiling")
    with open(
        os.path.join(outdir, "frozen-delivery_ceiling"), "w", encoding="utf-8"
    ) as fh:
        if ceiling:
            fh.write(ceiling)


def _glob_to_regex(glob):
    out = ["^"]
    i, n = 0, len(glob)
    while i < n:
        ch = glob[i]
        if ch == "*":
            out.append(".*")
        elif ch == "?":
            out.append(".")
        elif ch == "[":
            j = i + 1
            if j < n and glob[j] in ("!", "^"):
                j += 1
            if j < n and glob[j] == "]":
                j += 1
            while j < n and glob[j] != "]":
                j += 1
            if j >= n:
                out.append(re.escape(ch))
            else:
                body = glob[i + 1 : j].replace("\\", "\\\\")
                if body.startswith("!"):
                    body = "^" + body[1:]
                out.append("[" + body + "]")
                i = j
        else:
            out.append(re.escape(ch))
        i += 1
    out.append("$")
    return re.compile("".join(out))


def _matches_scope_glob(path, glob):
    g = glob[2:] if glob.startswith("./") else glob
    if g.endswith("/"):
        g = g + "*"
    if _glob_to_regex(g).match(path) or _glob_to_regex(g + "/*").match(path):
        return True
    if g.startswith("**/") and len(g) > 3:
        if _glob_to_regex(g[3:]).match(path):
            return True
    return False


def validate_patterns(patterns_file):
    for pat in read_list(patterns_file):
        try:
            re.compile(pat)
        except re.error as exc:
            sys.stderr.write("gate.sh: invalid --forbid-pattern %r: %s\n" % (pat, exc))
            sys.exit(2)


def forbid_patterns(root, changed_file, scope_file, patterns_file):
    raw_pats = read_list(patterns_file)
    compiled = []
    seen = set()
    for pat in raw_pats:
        if pat in seen:
            continue
        seen.add(pat)
        try:
            compiled.append((pat, re.compile(pat)))
        except re.error as exc:
            sys.stderr.write("gate.sh: invalid --forbid-pattern %r: %s\n" % (pat, exc))
            sys.exit(2)
    if not compiled:
        return
    candidates = set(read_list(changed_file))
    scope_globs = read_list(scope_file)
    if scope_globs:
        all_files = zsplit(
            git(root, ["ls-files", "-z", "--cached", "--others", "--exclude-standard"])
        )
        for rel_p in all_files:
            if rel_p == ".arc" or rel_p.startswith(ARC_DIR):
                continue
            if any(_matches_scope_glob(rel_p, g) for g in scope_globs):
                candidates.add(rel_p)
    for rel_p in sorted(candidates):
        if rel_p == ".arc" or rel_p.startswith(ARC_DIR):
            continue
        full = os.path.join(root, rel_p)
        if os.path.islink(full) or not os.path.isfile(full):
            continue
        with open(full, "rb") as fh:
            raw = fh.read()
        if b"\0" in raw[:8000]:
            continue
        label = rel_p.replace("\n", "\\n")
        for lineno, line in enumerate(raw.decode("utf-8", "replace").splitlines(), 1):
            for pat, rx in compiled:
                if rx.search(line):
                    print(
                        "%s:%d: forbidden pattern '%s' matched" % (label, lineno, pat)
                    )


def required_checks(changed, summary, required):
    names = sorted(set(read_list(required)))
    source_exts = JS_LIKE + (
        ".vue",
        ".svelte",
        ".go",
        ".py",
        ".pyi",
        ".rs",
        ".sh",
        ".kt",
        ".kts",
        ".java",
        ".swift",
        ".ets",
        ".c",
        ".cc",
        ".cpp",
        ".h",
        ".rb",
        ".cs",
        ".sql",
        ".toml",
        ".yaml",
        ".yml",
        ".json",
        ".css",
        ".scss",
        ".less",
        ".html",
        ".astro",
        ".proto",
        ".xml",
        ".ini",
        ".cfg",
        ".properties",
    )
    build_files = {
        "go.mod",
        "go.sum",
        "Cargo.lock",
        "Makefile",
        "CMakeLists.txt",
        "gradlew",
        ".env",
    }
    authored = [
        p
        for p in read_list(changed)
        if (p.lower().endswith(source_exts) or os.path.basename(p) in build_files)
        and not is_test_path(p)
    ]
    if authored and not names:
        print("source changes have no declared required checks")
    rows = []
    with open(summary, encoding="utf-8") as fh:
        for line in fh:
            label, sep, verdict = line.strip().partition(": ")
            if sep:
                rows.append((label, verdict))
    for name in names:
        matches = [
            v
            for label, v in rows
            if label == name or ("(" not in name and label.split("(", 1)[0] == name)
        ]
        applicable = [v for v in matches if "no changed " not in v]
        if not applicable or any(v.split("(", 1)[0] != "PASS" for v in applicable):
            print(name + ": required current-run evidence is missing or not PASS")


def changeset(root, base, files, untracked):
    paths = set(
        zsplit(
            git(
                root,
                [
                    "diff",
                    "--name-only",
                    "-z",
                    "--no-renames",
                    "--no-ext-diff",
                    base,
                    "--",
                ],
            )
        )
    )
    paths.update(untracked)
    paths.update(files)
    keep = []
    for path in sorted(paths):
        if path == ".arc" or path.startswith(ARC_DIR):
            continue
        if path in files and file_state(os.path.join(root, path))[0] == files[path].get(
            "hash"
        ):
            continue
        keep.append(path)
    return keep


def added_lines(diff):
    lines, number, in_hunk = [], 0, False
    for raw in diff.split(b"\n"):
        match = HUNK.match(raw)
        if match:
            number, in_hunk = int(match.group(1)), True
        elif raw.startswith(b"diff --git "):
            in_hunk = False
        elif in_hunk and raw.startswith(b"+"):
            lines.append((number, raw[1:]))
            number += 1
    return lines


def path_added_lines(root, base, files, blobdir, untracked, path):
    full = os.path.join(root, path)
    blob = (files.get(path) or {}).get("blob")
    if blob and os.path.isfile(os.path.join(blobdir, blob)):
        diff = git(
            root,
            ["diff", "--no-index"]
            + DIFF_OPTS
            + ["--", os.path.join(blobdir, blob), full],
            ok=(0, 1),
        )
        return added_lines(diff)
    if path in untracked:
        with open(full, "rb") as fh:
            return list(enumerate(fh.read().split(b"\n"), 1))
    return added_lines(git(root, ["diff"] + DIFF_OPTS + [base, "--", path]))


def is_iwen_go_repo(root):
    if os.path.isdir(
        os.path.join(root, "internal", "interface", "restful")
    ) or os.path.isdir(os.path.join(root, "internal", "usecase")):
        return True
    all_files = zsplit(
        git(root, ["ls-files", "-z", "--cached", "--others", "--exclude-standard"])
    )
    req_marker = "请求体".encode("utf-8")
    go_candidates = []
    for rel_p in all_files:
        norm = rel_p.replace("\\", "/")
        if "/vendor/" in ("/" + norm):
            continue
        if norm == "go.mod" or norm.endswith("/go.mod"):
            full_gm = os.path.join(root, rel_p)
            if os.path.isfile(full_gm):
                try:
                    with open(full_gm, "rb") as fh:
                        if b"iwen" in fh.read(4096).lower():
                            return True
                except OSError:
                    pass
        elif norm.endswith(".go") or norm in ("AGENTS.md", "CLAUDE.md"):
            go_candidates.append(rel_p)
    for rel_p in go_candidates:
        full_p = os.path.join(root, rel_p)
        if os.path.isfile(full_p):
            try:
                with open(full_p, "rb") as fh:
                    if req_marker in fh.read(524288):
                        return True
            except OSError:
                pass
    return False


def check_go_added_comments(path, label, all_lines, added_nums, iwen_style=True):
    hits = []
    norm = "/" + path.replace("\\", "/").lower()
    is_test = norm.endswith("_test.go")
    is_controller = (
        ("/controllers/" in norm)
        or ("/controller/" in norm)
        or norm.endswith("_controller.go")
    )
    total = len(all_lines)
    for lineno in sorted(added_nums):
        idx = lineno - 1
        if idx < 0 or idx >= total:
            continue
        m = GO_FUNC_DECL.match(all_lines[idx])
        if not m:
            continue
        fn_name = m.group(1)
        if fn_name in ("main", "init"):
            continue
        brace_idx = -1
        for j in range(idx, min(total, idx + 40)):
            if "{" in all_lines[j]:
                brace_idx = j
                break
        if brace_idx < 0:
            continue
        sig_text = " ".join(all_lines[idx : brace_idx + 1]).split("{", 1)[0]
        is_non_ctrl_gin = (not is_controller) and (
            ("gin.Context" in sig_text) or ("gin.HandlerFunc" in sig_text)
        )
        comments = []
        k = idx - 1
        while k >= 0 and all_lines[k].strip().startswith("//"):
            comments.append(all_lines[k].strip())
            k -= 1
        comments.reverse()
        if is_test:
            if not GO_TEST_FUNC.match(fn_name):
                continue
            has_test_doc = any(
                re.match(r"^//\s*" + re.escape(fn_name) + r"\s+\S+", c)
                for c in comments
            )
            if not has_test_doc:
                hits.append(
                    "%s:%d: test %s missing '// %s <函数功能>' comment"
                    % (label, lineno, fn_name, fn_name)
                )
        elif not iwen_style:
            if fn_name[0].isupper():
                has_doc = any(
                    re.match(r"^//\s*" + re.escape(fn_name) + r"\s+\S+", c)
                    for c in comments
                )
                if not has_doc:
                    hits.append(
                        "%s:%d: exported func %s missing GoDoc '// %s <summary>' comment"
                        % (label, lineno, fn_name, fn_name)
                    )
        elif is_non_ctrl_gin:
            has_mw_doc = any(
                re.match(r"^//\s*" + re.escape(fn_name) + r"\s+\S+", c)
                for c in comments
            )
            if not has_mw_doc:
                hits.append(
                    "%s:%d: middleware/entry %s missing '// %s <函数功能>' comment"
                    % (label, lineno, fn_name, fn_name)
                )
        else:
            has_title = any(
                re.match(r"^//\s*" + re.escape(fn_name) + r"\s+\S+", c)
                for c in comments
            )
            has_req = any(re.match(r"^//\s*请求体\s*$", c) for c in comments)
            has_resp = any(re.match(r"^//\s*响应体\s*$", c) for c in comments)
            if not (has_title and has_req and has_resp):
                hits.append(
                    "%s:%d: func %s missing 3-part comment (// %s <函数功能> + // 请求体 + // 响应体)"
                    % (label, lineno, fn_name, fn_name)
                )
    return hits


def _extract_attr_expr(attr_text, attr_name):
    m = re.search(r"\b" + re.escape(attr_name) + r"\s*=\s*", attr_text)
    if not m:
        return ""
    pos = m.end()
    if pos >= len(attr_text):
        return ""
    if attr_text[pos] != "{":
        if attr_text[pos] in ('"', "'"):
            q = attr_text[pos]
            end = pos + 1
            while end < len(attr_text):
                if attr_text[end] == "\\" and end + 1 < len(attr_text):
                    end += 2
                elif attr_text[end] == q:
                    return attr_text[pos : end + 1]
                else:
                    end += 1
        return attr_text[pos : pos + 40]
    depth = 0
    quote = None
    i = pos
    while i < len(attr_text):
        ch = attr_text[i]
        if quote is not None:
            if ch == "\\" and i + 1 < len(attr_text):
                i += 2
                continue
            if ch == quote:
                quote = None
        else:
            if ch in ('"', "'", "`"):
                quote = ch
            elif ch == "{":
                depth += 1
            elif ch == "}":
                depth -= 1
                if depth == 0:
                    return attr_text[pos : i + 1]
        i += 1
    return attr_text[pos:]


def extract_jsx_opening_tags(all_lines):
    src = "\n".join(all_lines)
    n = len(src)
    i = 0
    line = 1
    tags = []
    while i < n:
        ch = src[i]
        nxt = src[i + 1] if i + 1 < n else ""
        if ch == "\n":
            line += 1
            i += 1
            continue
        if ch == "/" and nxt == "/":
            nl = src.find("\n", i)
            if nl < 0:
                break
            line += 1
            i = nl + 1
            continue
        if ch == "/" and nxt == "*":
            end = src.find("*/", i + 2)
            if end < 0:
                break
            line += src[i : end + 2].count("\n")
            i = end + 2
            continue
        if src[i : i + 4] == "<!--":
            end = src.find("-->", i + 4)
            if end < 0:
                break
            line += src[i : end + 3].count("\n")
            i = end + 3
            continue
        if ch == "<" and (
            i == 0 or not (src[i - 1].isalnum() or src[i - 1] in ("_", "$"))
        ):
            m = re.match(r"([A-Za-z][A-Za-z0-9_.-]*)(?=[\s/>])", src[i + 1 : i + 40])
            if m:
                tag = m.group(1)
                start_line = line
                j = i + 1 + len(tag)
                cur_line = line
                depth = 0
                quote = None
                limit = min(n, j + 4000)
                closed = False
                aborted = False
                while j < limit:
                    c = src[j]
                    if c == "\n":
                        cur_line += 1
                        j += 1
                        continue
                    if quote is not None:
                        if c == "\\" and j + 1 < limit:
                            if src[j + 1] == "\n":
                                cur_line += 1
                            j += 2
                            continue
                        if c == quote:
                            quote = None
                        j += 1
                        continue
                    if c == "/" and j + 1 < limit and src[j + 1] == "/":
                        nl = src.find("\n", j)
                        if nl < 0 or nl >= limit:
                            aborted = True
                            break
                        cur_line += 1
                        j = nl + 1
                        continue
                    if c == "/" and j + 1 < limit and src[j + 1] == "*":
                        end_c = src.find("*/", j + 2)
                        if end_c < 0 or end_c >= limit:
                            aborted = True
                            break
                        cur_line += src[j : end_c + 2].count("\n")
                        j = end_c + 2
                        continue
                    if c in ('"', "'", "`"):
                        quote = c
                    elif c == "{":
                        depth += 1
                    elif c == "}":
                        if depth > 0:
                            depth -= 1
                    elif depth == 0 and c in (";", "<"):
                        aborted = True
                        break
                    elif c == ">" and depth == 0:
                        attrs = src[i + 1 + len(tag) : j]
                        if attrs.endswith("/"):
                            attrs = attrs[:-1]
                        tags.append((tag, start_line, cur_line, attrs))
                        line = cur_line
                        i = j + 1
                        closed = True
                        break
                    j += 1
                if closed:
                    continue
                if aborted and j < limit and src[j] == "<":
                    line = cur_line
                    i = j
                    continue
        i += 1
    return tags


def check_web_ui_added(path, label, all_lines, added_nums):
    if GENERATED_WEB_PATH.search(path) or is_test_path(path):
        return []
    hits = []
    for tag, sline, eline, attrs in extract_jsx_opening_tags(all_lines):
        if not any(ln in added_nums for ln in range(sline, eline + 1)):
            continue
        if tag in STATIC_CLICK_TAGS and re.search(r"\bonClick\s*=", attrs):
            expr = _extract_attr_expr(attrs, "onClick")
            if not STOP_PROP_ONLY_RE.match(expr):
                hits.append(
                    "%s:%d: static <%s> with onClick (use <button>, <a>/<Link>, or shadcn/ui primitive)"
                    % (label, sline, tag)
                )
        if tag in ROLE_FAKE_TAGS and ROLE_FAKE_RE.search(attrs):
            hits.append(
                "%s:%d: role-faked <%s role=...> (use native semantic HTML tag instead)"
                % (label, sline, tag)
            )
        if tag == "a" and BAD_HREF_RE.search(attrs):
            hits.append(
                "%s:%d: placeholder <a href> (use <button> for actions or a real route)"
                % (label, sline)
            )
        if TRANSITION_ALL_CLASS_RE.search(attrs) or TRANSITION_ALL_CSS_RE.search(attrs):
            hits.append(
                "%s:%d: forbidden transition-all on <%s> (list explicit transform/opacity properties)"
                % (label, sline, tag)
            )
        if OUTLINE_NONE_RE.search(attrs) and not FOCUS_REPLACEMENT_RE.search(attrs):
            hits.append(
                "%s:%d: outline-none without focus-visible replacement on <%s>"
                % (label, sline, tag)
            )
        if POS_TABINDEX_RE.search(attrs):
            hits.append(
                "%s:%d: positive tabIndex on <%s> (use 0 or -1 only)"
                % (label, sline, tag)
            )
        if re.search(
            r"\bonPaste\s*=", attrs
        ) and "preventDefault" in _extract_attr_expr(attrs, "onPaste"):
            hits.append(
                "%s:%d: onPaste blocks user paste on <%s>" % (label, sline, tag)
            )
    return hits


def _extract_pkg_deps(raw_bytes, include_peers=True):
    try:
        data = json.loads(raw_bytes.decode("utf-8", "replace"))
    except (ValueError, UnicodeDecodeError):
        return {}
    if not isinstance(data, dict):
        return {}
    keys = ["dependencies", "devDependencies", "optionalDependencies"]
    if include_peers:
        keys.append("peerDependencies")
    merged = {}
    for key in keys:
        blk = data.get(key)
        if isinstance(blk, dict):
            for k, v in blk.items():
                if isinstance(k, str) and isinstance(v, str):
                    merged[k] = v
    return merged


SEMVER_FLOOR_RE = re.compile(r"^(?:[\^~]|>=|=|\s)*(\d+)\.(\d+)\.(\d+)(?![0-9])")
PRERELEASE_TAG_RE = re.compile(r"-(?:beta|alpha|rc|canary|next)(?:\.|[0-9]|$)", re.I)
LEGACY_LINT_CONFIGS = (
    ".eslintrc",
    ".eslintrc.js",
    ".eslintrc.cjs",
    ".eslintrc.json",
    ".eslintrc.yml",
    ".eslintrc.yaml",
    "eslint.config.js",
    "eslint.config.mjs",
    "eslint.config.cjs",
    "eslint.config.ts",
    ".prettierrc",
    ".prettierrc.js",
    ".prettierrc.cjs",
    ".prettierrc.json",
    "prettier.config.js",
    "prettier.config.mjs",
    "prettier.config.cjs",
)


def check_web_manifest_added(
    root, base, files, blobdir, untracked, path, label, raw_bytes, raw_lines, added_nums
):
    if os.path.basename(path) != "package.json" or is_test_path(path) or not added_nums:
        return []
    cur_deps = _extract_pkg_deps(raw_bytes, include_peers=False)
    if not cur_deps:
        return []
    all_cur_deps = _extract_pkg_deps(raw_bytes, include_peers=True)
    base_bytes = b""
    blob = (files.get(path) or {}).get("blob")
    if blob and os.path.isfile(os.path.join(blobdir, blob)):
        try:
            with open(os.path.join(blobdir, blob), "rb") as fh:
                base_bytes = fh.read()
        except OSError:
            base_bytes = b""
    elif path not in untracked:
        base_bytes = git(root, ["show", "%s:%s" % (base, path)], ok=(0, 128))
    baseline_deps = (
        set(_extract_pkg_deps(base_bytes, include_peers=True).keys())
        if base_bytes
        else set()
    )
    pkg_dir = os.path.dirname(os.path.join(root, path))
    has_legacy_lint = bool(
        baseline_deps & {"eslint", "prettier", "typescript-eslint"}
        or any(
            os.path.exists(os.path.join(pkg_dir, cfg)) for cfg in LEGACY_LINT_CONFIGS
        )
    )
    uses_vp = "vite-plus" in all_cur_deps
    dep_lines = {}
    for lineno in sorted(added_nums):
        if 1 <= lineno <= len(raw_lines):
            m = re.match(r'^\s*"([^"]+)"\s*:\s*"([^"]*)"', raw_lines[lineno - 1])
            if m and m.group(1) in cur_deps and cur_deps[m.group(1)] == m.group(2):
                dep_lines[m.group(1)] = (lineno, m.group(2))
    hits = []
    for dep_name, (lineno, spec) in dep_lines.items():
        clean_spec = spec.strip()
        if "||" not in clean_spec and not clean_spec.startswith(
            ("workspace:", "catalog:", "file:", "link:")
        ):
            sm = SEMVER_FLOOR_RE.match(clean_spec)
            if sm:
                ver = (int(sm.group(1)), int(sm.group(2)), int(sm.group(3)))
                if (dep_name == "orval" or dep_name.startswith("@orval/")) and ver < (
                    8,
                    53,
                    0,
                ):
                    hits.append(
                        "%s:%d: %s '%s' is below 8.53.0 RCE security floor (require >= 8.53.0)"
                        % (label, lineno, dep_name, spec)
                    )
                elif dep_name == "astro" and ver < (7, 4, 14):
                    hits.append(
                        "%s:%d: astro '%s' is below 7.4.14 security floor (require >= 7.4.14)"
                        % (label, lineno, spec)
                    )
        is_new = dep_name not in baseline_deps
        if dep_name == "antd" or dep_name.startswith(("@ant-design/", "@mui/")):
            if is_new or uses_vp:
                hits.append(
                    "%s:%d: forbidden UI library '%s' (use shadcn/ui Base UI per web-frontend.md)"
                    % (label, lineno, dep_name)
                )
        elif dep_name in (
            "eslint",
            "prettier",
            "typescript-eslint",
        ) or dep_name.startswith(
            ("@eslint/", "eslint-plugin-", "eslint-config-", "@typescript-eslint/")
        ):
            if uses_vp or (is_new and not has_legacy_lint):
                hits.append(
                    "%s:%d: forbidden '%s' dependency (use Vite+ 'vp check' Oxlint/Oxfmt exclusively)"
                    % (label, lineno, dep_name)
                )
        elif dep_name == "framer-motion" and (is_new or uses_vp):
            hits.append(
                "%s:%d: forbidden legacy 'framer-motion' dependency (use 'motion')"
                % (label, lineno)
            )
        if is_new and PRERELEASE_TAG_RE.search(clean_spec):
            hits.append(
                "%s:%d: forbidden pre-release version '%s' for '%s' (ban beta/rc dependencies)"
                % (label, lineno, spec, dep_name)
            )
    return hits


def analyze(root, base, baseline, outdir):
    files = load_baseline(baseline).get("files", {})
    blobdir = os.path.dirname(baseline) if baseline else ""
    untracked = set(
        zsplit(git(root, ["ls-files", "--others", "--exclude-standard", "-z"]))
    )
    changed = changeset(root, base, files, untracked)
    write_list(os.path.join(outdir, "changed"), changed)
    write_list(
        os.path.join(outdir, "deleted"),
        [p for p in changed if not os.path.lexists(os.path.join(root, p))],
    )
    found = {
        "placeholders": [],
        "suppressions": [],
        "go_file_lines": [],
        "go_comments": [],
        "web_ui_a11y": [],
    }
    iwen_style = None
    for path in changed:
        full = os.path.join(root, path)
        if (
            os.path.islink(full)
            or not os.path.isfile(full)
            or path.lower().endswith(DOCS)
        ):
            continue
        with open(full, "rb") as fh:
            head_bytes = fh.read(8000)
            if b"\0" in head_bytes:
                continue
        ext = os.path.splitext(path)[1].lower()
        label = path.replace("\n", "\\n")
        lines = path_added_lines(root, base, files, blobdir, untracked, path)
        added_nums = {num for num, _ in lines}
        go_code_lines = None
        go_type_blocks = None
        ts_code_lines = None
        web_ui_lines = None
        css_code_lines = None
        if os.path.basename(path) == "package.json":
            with open(full, "rb") as fh:
                pkg_raw = fh.read()
            pkg_lines = pkg_raw.decode("utf-8", "replace").splitlines()
            found["web_ui_a11y"].extend(
                check_web_manifest_added(
                    root,
                    base,
                    files,
                    blobdir,
                    untracked,
                    path,
                    label,
                    pkg_raw,
                    pkg_lines,
                    added_nums,
                )
            )
        if (
            ext == ".go"
            and "/vendor/" not in ("/" + path)
            and not GENERATED_GO.search(head_bytes)
        ):
            with open(full, "rb") as fh:
                raw_all = fh.read()
            line_count = raw_all.count(b"\n") + (
                1 if raw_all and not raw_all.endswith(b"\n") else 0
            )
            if line_count > MAX_GO_LINES:
                found["go_file_lines"].append(
                    "%s: %d lines (exceeds %d-line Go file limit)"
                    % (label, line_count, MAX_GO_LINES)
                )
            if iwen_style is None:
                iwen_style = is_iwen_go_repo(root)
            all_lines = raw_all.decode("utf-8", "replace").splitlines()
            found["go_comments"].extend(
                check_go_added_comments(path, label, all_lines, added_nums, iwen_style)
            )
            go_code_lines = strip_go_comments_and_strings(all_lines)
            go_type_blocks = go_type_block_lines(go_code_lines)
        elif ext in TS or ext in JSX_UI_EXTS or ext in CSS_STYLE_EXTS:
            with open(full, "rb") as fh:
                raw_lines = fh.read().decode("utf-8", "replace").splitlines()
            if ext in TS:
                ts_code_lines = strip_js_comments_and_strings(raw_lines)
            if ext in JSX_UI_EXTS:
                web_ui_lines = raw_lines
                found["web_ui_a11y"].extend(
                    check_web_ui_added(path, label, web_ui_lines, added_nums)
                )
            if (
                ext in CSS_STYLE_EXTS
                and not GENERATED_WEB_PATH.search(path)
                and not is_test_path(path)
            ):
                css_code_lines = strip_js_comments_and_strings(raw_lines)
        is_web_script = ext in (
            JS_LIKE + (".astro",)
        ) and not GENERATED_WEB_PATH.search(path)
        is_zoom_surface = (
            ext in ZOOM_CHECK_EXTS
            and not GENERATED_WEB_PATH.search(path)
            and not is_test_path(path)
        )
        for number, raw in lines:
            text = raw.decode("utf-8", "replace")
            for key, rules in (
                ("placeholders", PLACEHOLDER),
                ("suppressions", SUPPRESSION),
            ):
                for exts, rule in rules:
                    if exts and ext not in exts:
                        continue
                    match = rule.search(text)
                    if match:
                        found[key].append(
                            "%s:%d: %s" % (label, number, match.group(0).strip()[:60])
                        )
                        break
            if is_web_script and not text.lstrip().startswith(
                ("//", "/*", "*", "<!--")
            ):
                fm = FRAMER_MOTION_RE.search(text)
                if fm and "//" not in text[: fm.start()]:
                    found["web_ui_a11y"].append(
                        "%s:%d: legacy framer-motion import (import from 'motion/react')"
                        % (label, number)
                    )
            if is_zoom_surface and not text.lstrip().startswith(
                ("//", "/*", "*", "<!--")
            ):
                if ZOOM_DISABLE_RE.search(text):
                    found["web_ui_a11y"].append(
                        "%s:%d: zoom-disabling viewport meta (user-scalable=no / maximum-scale=1)"
                        % (label, number)
                    )
            if css_code_lines is not None and 1 <= number <= len(css_code_lines):
                if TRANSITION_ALL_CSS_RE.search(css_code_lines[number - 1]):
                    found["web_ui_a11y"].append(
                        "%s:%d: forbidden transition: all (list explicit transform/opacity properties)"
                        % (label, number)
                    )
            if ts_code_lines is not None and 1 <= number <= len(ts_code_lines):
                ts_line = ts_code_lines[number - 1]
                for ts_rule in TS_ANY_RULES:
                    match = ts_rule.search(ts_line)
                    if match:
                        found["suppressions"].append(
                            "%s:%d: %s" % (label, number, match.group(0).strip()[:60])
                        )
                        break
            if go_code_lines is not None and 1 <= number <= len(go_code_lines):
                weak_hit = find_go_weak_type(
                    go_code_lines[number - 1],
                    go_type_blocks[number - 1],
                    text,
                    path,
                    bool(iwen_style),
                )
                if weak_hit is not None:
                    found["suppressions"].append(
                        "%s:%d: forbidden Go weak/dynamic type (%s)"
                        % (label, number, weak_hit)
                    )
    for key in found:
        with open(os.path.join(outdir, key), "wb") as fh:
            for line in found[key]:
                fh.write(line.encode("utf-8", "surrogateescape") + b"\n")


def pytests(root, changed, out):
    def is_test(name):
        return name.startswith("test_") or name.endswith("_test.py")

    paths = [p for p in read_list(changed) if p.endswith(".py")]
    selected = {
        p
        for p in paths
        if is_test(os.path.basename(p))
        and os.path.isfile(os.path.join(root, p))
        and not in_artifacts(root, root, p)
    }
    wanted = set()
    for path in paths:
        name = os.path.basename(path)
        if not is_test(name) and name not in ("__init__.py", "conftest.py"):
            wanted.update(("test_" + name, name[:-3] + "_test.py"))
    if wanted:
        for path in zsplit(
            git(root, ["ls-files", "-z", "--cached", "--others", "--exclude-standard"])
        ):
            if (
                os.path.basename(path) in wanted
                and os.path.isfile(os.path.join(root, path))
                and not in_artifacts(root, root, path)
            ):
                selected.add(path)
    write_list(out, sorted(selected))


def is_test_path(path):
    parts = path.split("/")
    return any(part in TEST_DIRS for part in parts[:-1]) or bool(
        TEST_FILE.search(parts[-1])
    )


def in_artifacts(root, cwd, path):
    actual = os.path.realpath(os.path.join(cwd, path.split("::", 1)[0]))
    artifacts = os.path.realpath(os.path.join(root, ART))
    return actual == artifacts or actual.startswith(artifacts + os.sep)


def red_inputs(root, cwd, argv):
    """Check explicit execution inputs; this does not trace imports or shell scripts."""
    cwd = os.path.realpath(os.path.join(root, cwd))
    args, issues, opaque = list(argv), [], ""
    search_path = os.environ.get("PATH", "")
    selectors = {
        "-run",
        "-bench",
        "-count",
        "-timeout",
        "-parallel",
        "-shuffle",
        "-tags",
        "-vet",
        "-cpu",
        "-coverpkg",
        "-k",
        "--maxfail",
        "--tb",
        "--color",
        "--capture",
    }
    source_suffixes = (
        ".py",
        ".pyi",
        ".go",
        ".sh",
        ".bash",
        ".js",
        ".jsx",
        ".mjs",
        ".cjs",
        ".ts",
        ".tsx",
        ".rb",
        ".rs",
        ".java",
        ".kt",
        ".swift",
        ".cs",
    )
    while args and os.path.basename(args[0]) == "env":
        args.pop(0)
        while args:
            option, separator, value = args[0].partition("=")
            if option in ("-C", "--chdir"):
                args.pop(0)
                value = value if separator else (args.pop(0) if args else "")
                cwd = os.path.realpath(os.path.join(cwd, value))
            elif args[0] == "--":
                args.pop(0)
                break
            elif re.match(r"^[A-Za-z_][A-Za-z0-9_]*=", args[0]):
                if option == "PATH":
                    search_path = value
                args.pop(0)
            elif args[0] in ("-i", "--ignore-environment"):
                search_path = os.defpath
                args.pop(0)
            elif option in ("-u", "--unset"):
                args.pop(0)
                if not separator and args:
                    value = args.pop(0)
                if value == "PATH":
                    search_path = os.defpath
            elif option in ("-S", "--split-string"):
                return [
                    "env split-string is an unverified command; pass separate argv entries"
                ], opaque
            else:
                break
    if not args:
        return ["test command has no executable after env"], opaque
    program = os.path.basename(args[0])
    if sys.platform == "darwin" and program == "cargo":
        issues.append(
            "local Rust compilation is forbidden; run the test on the remote build host"
        )
    python_command = bool(re.fullmatch(r"python[0-9.]*", program))
    shell_command = program in ("sh", "bash", "zsh", "ksh")
    pytest_command = (
        program in ("pytest", "py.test")
        or python_command
        and any(args[n : n + 2] == ["-m", "pytest"] for n in range(1, len(args)))
    )
    outputs = set()
    if pytest_command:
        outputs = {
            "--junitxml",
            "--junit-xml",
            "--log-file",
            "--basetemp",
            "--html",
            "--cov-report",
        }
    elif program == "go":
        outputs = {
            "-o",
            "-coverprofile",
            "-cpuprofile",
            "-memprofile",
            "-blockprofile",
            "-mutexprofile",
            "-trace",
            "-outputdir",
        }
    resolved_search = os.pathsep.join(
        os.path.join(cwd, path) for path in search_path.split(os.pathsep)
    )
    executable = (
        args[0] if os.sep in args[0] else shutil.which(args[0], path=resolved_search)
    )
    if executable and in_artifacts(root, cwd, executable):
        issues.append("artifact executable: " + args[0])
    i, script_pending = 1, python_command or shell_command
    while i < len(args):
        arg = args[i]
        option, separator, value = arg.partition("=")
        if program in ("go", "make", "gmake") and option in ("-C", "--directory"):
            if not separator and i + 1 < len(args):
                i += 1
                value = args[i]
            cwd = os.path.realpath(os.path.join(cwd, value))
        elif (
            program in ("go", "make", "gmake") and arg.startswith("-C") and len(arg) > 2
        ):
            cwd = os.path.realpath(os.path.join(cwd, arg[2:]))
        elif program == "go" and option in ("-overlay", "-exec"):
            issues.append("unverified Go source/exec indirection: " + option)
        elif pytest_command and option in ("-o", "--override-ini"):
            if not separator and i + 1 < len(args):
                i += 1
                value = args[i]
            key, _, setting = value.partition("=")
            if key in ("testpaths", "pythonpath"):
                for path in setting.split():
                    if in_artifacts(root, cwd, path):
                        issues.append("artifact pytest " + key + ": " + path)
        elif option in outputs or option in selectors or option == "-m":
            if python_command and option == "-m":
                script_pending = False
            if not separator and i + 1 < len(args):
                i += 1
        elif (shell_command and option in ("-o", "-O")) or (
            python_command and option in ("-W", "-X")
        ):
            if not separator and i + 1 < len(args):
                i += 1
        elif (shell_command and arg.startswith("-") and "c" in arg[1:]) or (
            python_command and option == "-c"
        ):
            opaque = "inline commands cannot establish an owning test source; use a test file"
            break
        elif not arg.startswith("-"):
            path = arg.split("::", 1)[0]
            full = os.path.join(cwd, path)
            entry = script_pending and os.path.isfile(full)
            if entry:
                script_pending = False
            if in_artifacts(root, cwd, path) and (
                entry
                or pytest_command
                or os.path.isdir(full)
                or path.endswith(source_suffixes)
                or is_test_path(path)
                or i == 1
            ):
                issues.append("artifact test input: " + arg)
        i += 1
    if in_artifacts(root, cwd, "."):
        issues.append("artifact working directory: " + cwd)
    return issues, opaque


def zero_tests_reported(text):
    positive = re.search(
        r"[1-9][0-9]* (?:passed|failed|passing|pass|fail)\b|^--- FAIL:|^Ran [1-9][0-9]* tests?\b"
        r"|All tests passed|\+[1-9][0-9]*:"
        r"|^ok\s+[^\n]*(?<!\[no tests to run\])$",
        text,
        re.M,
    )
    return bool(NO_TESTS.search(text) and not positive)


def zero_tests(log):
    with open(log, encoding="utf-8", errors="replace") as fh:
        print(int(zero_tests_reported(fh.read())))


def js_bun_test(manifest):
    with open(manifest, encoding="utf-8") as fh:
        script = json.load(fh).get("scripts", {}).get("test", "")
    print(int(bool(re.match(r"^\s*bun\s+test(?:\s|$)", script))))


def package_has_jsdom(manifest):
    try:
        with open(manifest, encoding="utf-8") as fh:
            data = json.load(fh)
    except (OSError, ValueError):
        print(0)
        return
    deps = {}
    for key in (
        "dependencies",
        "devDependencies",
        "optionalDependencies",
        "peerDependencies",
    ):
        block = data.get(key)
        if isinstance(block, dict):
            deps.update(block)
    print(int("jsdom" in deps))


def _sha256_file(path):
    h = hashlib.sha256()
    with open(path, "rb") as fh:
        for chunk in iter(lambda: fh.read(1024 * 1024), b""):
            h.update(chunk)
    return h.hexdigest()


def _receipt_files(payload):
    raw = payload.get("files")
    out = {}
    if isinstance(raw, dict):
        for path, spec in raw.items():
            if isinstance(spec, str):
                out[path] = spec.strip().lower()
            elif isinstance(spec, dict):
                digest = spec.get("sha256") or spec.get("sha") or spec.get("hash") or ""
                out[path] = str(digest).strip().lower()
    elif isinstance(raw, list):
        for item in raw:
            if not isinstance(item, dict):
                continue
            path = item.get("path") or item.get("file") or ""
            digest = item.get("sha256") or item.get("sha") or item.get("hash") or ""
            if path:
                out[path] = str(digest).strip().lower()
    return out


def remote_rust_receipt(receipt_path, root, crate, kind, changed_path):
    result = {
        "verdict": "FAIL",
        "detail": "",
        "host": "",
        "digest": "",
        "tests_passed": 0,
    }
    try:
        with open(receipt_path, encoding="utf-8") as fh:
            payload = json.load(fh)
    except (OSError, ValueError) as exc:
        result["detail"] = "invalid remote rust receipt: %s" % exc
        json.dump(result, sys.stdout)
        return
    if not isinstance(payload, dict):
        result["detail"] = "remote rust receipt must be a JSON object"
        json.dump(result, sys.stdout)
        return
    command = payload.get("command") or payload.get("cmd") or ""
    if not isinstance(command, str) or not command.strip():
        result["detail"] = "remote rust receipt missing command"
        json.dump(result, sys.stdout)
        return
    if kind == "lint":
        if "cargo check" not in command and "cargo clippy" not in command:
            result["detail"] = (
                "lint receipt command must contain cargo check or cargo clippy"
            )
            json.dump(result, sys.stdout)
            return
    elif "cargo test" not in command:
        result["detail"] = "tests receipt command must contain cargo test"
        json.dump(result, sys.stdout)
        return
    try:
        exit_code = int(payload.get("exit_code"))
    except (TypeError, ValueError):
        result["detail"] = "remote rust receipt missing exit_code"
        json.dump(result, sys.stdout)
        return
    if exit_code != 0:
        result["detail"] = "remote rust receipt exit_code=%s" % exit_code
        json.dump(result, sys.stdout)
        return
    raw_tests_passed = payload.get("tests_passed", 0 if kind == "lint" else None)
    try:
        tests_passed = int(raw_tests_passed)
    except (TypeError, ValueError):
        result["detail"] = "remote rust receipt missing tests_passed"
        json.dump(result, sys.stdout)
        return
    if kind != "lint" and tests_passed <= 0:
        result["detail"] = "remote rust receipt tests_passed=%s" % tests_passed
        json.dump(result, sys.stdout)
        return
    if kind == "lint" and tests_passed < 0:
        result["detail"] = "remote rust receipt tests_passed=%s" % tests_passed
        json.dump(result, sys.stdout)
        return
    files = _receipt_files(payload)
    if not files:
        result["detail"] = "remote rust receipt missing files"
        json.dump(result, sys.stdout)
        return
    changed = []
    if os.path.isfile(changed_path):
        with open(changed_path, "rb") as fh:
            changed = [
                p.decode("utf-8", "replace") for p in fh.read().split(b"\0") if p
            ]
    crate_rel = "." if crate in ("", ".") else crate.replace("\\", "/").strip("/")
    required = []
    for path in changed:
        norm = path.replace("\\", "/").lstrip("./")
        base = os.path.basename(norm)
        if norm.endswith(".rs") or base in ("Cargo.toml", "Cargo.lock"):
            required.append(norm)
    listed = {}
    for path, digest in files.items():
        if not isinstance(path, str) or not path or os.path.isabs(path):
            result["detail"] = "remote rust receipt has unsafe path %r" % path
            json.dump(result, sys.stdout)
            return
        norm = path.replace("\\", "/").lstrip("./")
        if norm == ".." or norm.startswith("../"):
            result["detail"] = "remote rust receipt path escapes repository: %s" % path
            json.dump(result, sys.stdout)
            return
        if (
            crate_rel != "."
            and not norm.startswith(crate_rel + "/")
            and os.path.isfile(os.path.join(root, crate_rel, norm))
        ):
            norm = crate_rel + "/" + norm
        listed[norm] = digest
    missing = [path for path in required if path not in listed]
    if missing:
        result["detail"] = "remote rust receipt missing changed files: %s" % ", ".join(
            missing
        )
        json.dump(result, sys.stdout)
        return
    digest_h = hashlib.sha256()
    for path, want in sorted(listed.items()):
        full = os.path.join(root, path)
        if not os.path.isfile(full):
            result["detail"] = (
                "remote rust receipt file missing from worktree: %s" % path
            )
            json.dump(result, sys.stdout)
            return
        got = _sha256_file(full)
        if got != want:
            result["detail"] = "remote rust receipt sha256 mismatch: %s" % path
            json.dump(result, sys.stdout)
            return
        digest_h.update(path.encode("utf-8"))
        digest_h.update(b":")
        digest_h.update(got.encode("ascii"))
        digest_h.update(b"\n")
    host = payload.get("host") or payload.get("remote") or "remote"
    detail_msg = (
        "remote %s check/clippy ok digest=%s" % (host, digest_h.hexdigest()[:12])
        if kind == "lint"
        else "remote %s tests_passed=%s digest=%s"
        % (host, tests_passed, digest_h.hexdigest()[:12])
    )
    result.update(
        {
            "verdict": "PASS",
            "detail": detail_msg,
            "host": str(host),
            "digest": digest_h.hexdigest()[:12],
            "tests_passed": tests_passed,
        }
    )
    json.dump(result, sys.stdout)


def red_kind(text):
    if zero_tests_reported(text):
        return "none"
    filtered = "\n".join(
        line
        for line in text.splitlines()
        if not line.lstrip().startswith(("=== RUN", "--- FAIL:", "--- PASS:"))
    )
    if BUILD_ERROR.search(filtered):
        return "build"
    if re.search(
        r"\b(?:AssertionError|AssertionFailedError|AssertFailedException)\b"
        r"|(?m:^\s*E\s+assert\b|^--- FAIL:\s+(?:Test|Example|Fuzz)\w*|^FAIL:\s+test\w*)",
        text,
    ):
        return "assertion"
    return "runtime"


def red_evidence(artdir, root, record):
    issues, opaque = red_inputs(root, record["cwd"], record["argv"])
    warning = ""
    try:
        log = record["log"]
        if os.path.basename(log) != log:
            raise ValueError("red log path is not an archive filename")
        with open(os.path.join(artdir, "red", log), "rb") as fh:
            raw = fh.read()
        if (
            record.get("log_sha256")
            and record["log_sha256"] != hashlib.sha256(raw).hexdigest()
        ):
            raise ValueError("red log hash differs from its recorded bytes")
        actual_kind = red_kind(raw.decode("utf-8", "replace"))
    except (OSError, ValueError, KeyError) as exc:
        issues.append("unreadable red evidence: " + str(exc))
        actual_kind = "none"
    asserted = record.get("kind") == "assertion" and actual_kind == "assertion"
    if asserted and opaque:
        issues.append(opaque)
    elif record.get("kind") == "assertion" and not asserted:
        warning = "%s: archived output is %s, not assertion evidence" % (
            record.get("log", "red log"),
            actual_kind,
        )
    return asserted and not issues, issues, warning


def replay_kind(log):
    with open(log, "rb") as fh:
        print(red_kind(fh.read().decode("utf-8", "replace")))


def archive_red_log(source, destination):
    try:
        os.replace(source, destination)
    except OSError as exc:
        if exc.errno != errno.EXDEV:
            raise
        temporary = None
        try:
            with tempfile.NamedTemporaryFile(
                dir=os.path.dirname(destination), prefix=".red-log-", delete=False
            ) as out:
                temporary = out.name
                with open(source, "rb") as original:
                    shutil.copyfileobj(original, out)
                out.flush()
                os.fsync(out.fileno())
            os.replace(temporary, destination)
            os.unlink(source)
        finally:
            if temporary and os.path.exists(temporary):
                os.unlink(temporary)


def red_records(artdir):
    reddir = os.path.join(artdir, "red")
    records = []
    if os.path.isdir(reddir):
        for name in sorted(os.listdir(reddir)):
            if name.startswith("red-") and name.endswith(".json"):
                with open(os.path.join(reddir, name), encoding="utf-8") as fh:
                    records.append(json.load(fh))
    return records


def redprep(root, base, baseline, artdir, allow_file, out, cwd, argv_file):
    files = load_baseline(baseline).get("files", {})
    blobdir = os.path.dirname(baseline)
    untracked = set(
        zsplit(git(root, ["ls-files", "--others", "--exclude-standard", "-z"]))
    )
    changed = changeset(root, base, files, untracked)
    real_root = os.path.realpath(root)
    allow = {
        os.path.relpath(os.path.realpath(p), real_root) for p in read_list(allow_file)
    }
    first = not any(
        red_evidence(artdir, root, record)[0] for record in red_records(artdir)
    )
    blocked = [
        p
        for p in changed
        if first
        and p not in allow
        and not is_test_path(p)
        and not p.lower().endswith(DOCS)
    ]
    allowed = {}
    for path in sorted(allow & set(changed)):
        if os.path.isfile(os.path.join(root, path)):
            lines = path_added_lines(root, base, files, blobdir, untracked, path)
            allowed[path] = sum(1 for _, raw in lines if raw.strip())
    tests = {
        p: file_state(os.path.join(root, p))[0] for p in changed if is_test_path(p)
    }
    issues, opaque = red_inputs(root, cwd, read_list(argv_file))
    with open(out, "w", encoding="utf-8") as fh:
        json.dump({"allowed": allowed, "tests": tests, "unverified": opaque}, fh)
    write_list(out + ".blocked", blocked)
    with open(out + ".inputs", "w", encoding="utf-8") as fh:
        fh.write("".join(issue + "\n" for issue in issues))


def redrecord(artdir, state_file, cwd, rc, log, argv_file):
    with open(state_file, encoding="utf-8") as fh:
        state = json.load(fh)
    with open(log, "rb") as fh:
        raw = fh.read()
    kind = red_kind(raw.decode("utf-8", "replace"))
    if kind == "none":
        print("none -")
        return
    if kind == "assertion" and state.get("unverified"):
        print("unverified " + state["unverified"])
        return
    reddir = os.path.join(artdir, "red")
    os.makedirs(reddir, exist_ok=True)
    number = 1 + sum(
        1
        for name in os.listdir(reddir)
        if name.startswith("red-") and name.endswith(".json")
    )
    stem = os.path.join(reddir, "red-%03d" % number)
    try:
        archive_red_log(log, stem + ".log")
    except OSError as exc:
        sys.stderr.write("gate.sh: cannot archive red log: %s\n" % exc)
        sys.exit(2)
    record = {
        "version": 1,
        "created_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "cwd": cwd,
        "argv": read_list(argv_file),
        "exit": int(rc),
        "kind": kind,
        "log": os.path.basename(stem) + ".log",
        "log_sha256": hashlib.sha256(raw).hexdigest(),
        "allowed": state["allowed"],
        "tests": state["tests"],
    }
    with open(stem + ".json", "w", encoding="utf-8") as fh:
        json.dump(record, fh, indent=2, sort_keys=True)
        fh.write("\n")
    print(kind + " " + stem + ".json")


def redplan(artdir, root, outdir):
    records = red_records(artdir)
    commands, blocked, warnings, asserted = [], [], [], 0
    for record in records:
        valid, issues, warning = red_evidence(artdir, root, record)
        blocked.extend(issues)
        asserted += int(valid)
        if warning:
            warnings.append(warning)
        key = (record["cwd"], tuple(record["argv"]))
        if key not in commands:
            commands.append(key)
    for i, (cwd, argv) in enumerate(commands, 1):
        write_list(os.path.join(outdir, "redargv.%d" % i), argv)
        with open(os.path.join(outdir, "redcwd.%d" % i), "w", encoding="utf-8") as fh:
            fh.write(cwd)
    latest = {}
    for record in records:
        latest.update(record.get("tests", {}))
        for path, count in sorted(record.get("allowed", {}).items()):
            if count > STUB_LINES:
                warnings.append(
                    "%s: %d lines added before red; a stub is a signature returning a zero value"
                    % (path, count)
                )
    for path, state in sorted(latest.items()):
        if file_state(os.path.join(root, path))[0] != state:
            warnings.append(
                "%s: changed after its last red run; confirm no assertion was weakened"
                % path
            )
    with open(os.path.join(outdir, "redwarn"), "w", encoding="utf-8") as fh:
        fh.write("".join(item + "\n" for item in warnings))
    with open(os.path.join(outdir, "redblocked"), "w", encoding="utf-8") as fh:
        fh.write("".join(item + "\n" for item in blocked))
    print(len(records), asserted, len(commands))


def worktree_residue(root, out):
    issues = []
    primary = os.path.realpath(root)
    head_p = subprocess.run(
        ["git", "rev-parse", "--verify", "HEAD^{commit}"],
        cwd=root,
        stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL,
    )
    head_sha = (
        head_p.stdout.decode("utf-8", "replace").strip()
        if head_p.returncode == 0
        else ""
    )
    br_p = subprocess.run(
        ["git", "rev-parse", "--abbrev-ref", "HEAD"],
        cwd=root,
        stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL,
    )
    target_label = (
        br_p.stdout.decode("utf-8", "replace").strip()
        if br_p.returncode == 0
        else "HEAD"
    )
    wt_p = subprocess.run(
        ["git", "worktree", "list", "--porcelain"],
        cwd=root,
        stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL,
    )
    entries = []
    cur = None
    if wt_p.returncode == 0:
        for ln in wt_p.stdout.decode("utf-8", "replace").splitlines():
            if ln.startswith("worktree "):
                if cur is not None:
                    entries.append(cur)
                cur = {
                    "path": ln.split(" ", 1)[1].strip(),
                    "head": "",
                    "branch": "",
                    "prunable": False,
                }
            elif cur is None:
                continue
            elif ln.startswith("HEAD "):
                cur["head"] = ln.split(" ", 1)[1].strip()
            elif ln.startswith("branch "):
                ref = ln.split(" ", 1)[1].strip()
                cur["branch"] = ref[11:] if ref.startswith("refs/heads/") else ref
            elif ln.startswith("prunable"):
                cur["prunable"] = True
        if cur is not None:
            entries.append(cur)
    for wt in entries:
        wp = wt["path"]
        if os.path.realpath(wp) == primary:
            continue
        wb = wt["branch"] or "DETACHED"
        if wt["prunable"] or not os.path.isdir(wp):
            issues.append("stale_worktree: %s (%s)" % (wp, wb))
            continue
        st = subprocess.run(
            ["git", "status", "--porcelain=v1", "-z", "-uall"],
            cwd=wp,
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL,
        )
        dirty = []
        if st.returncode == 0:
            flds = st.stdout.split(b"\0")
            idx = 0
            while idx < len(flds):
                rec = flds[idx]
                idx += 1
                if len(rec) < 4:
                    continue
                xy = rec[:2].decode("ascii", "replace")
                rp = os.fsdecode(rec[3:])
                if "R" in xy or "C" in xy:
                    idx += 1
                if rp == ".arc" or rp.startswith(ARC_DIR):
                    continue
                dirty.append(rp)
        if dirty:
            issues.append(
                "dirty_worktree: %s (%s) has %d uncommitted file(s): %s"
                % (wp, wb, len(dirty), ", ".join(dirty[:5]))
            )
        if wt["head"] and head_sha:
            anc = subprocess.run(
                ["git", "merge-base", "--is-ancestor", wt["head"], head_sha],
                cwd=root,
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
            )
            if anc.returncode != 0:
                issues.append(
                    "unmerged_worktree: %s (%s @ %s) not merged into %s"
                    % (wp, wb, wt["head"][:8], target_label)
                )
        issues.append("lingering_worktree: %s (%s) still exists on disk" % (wp, wb))

    tracked = {}
    refs_p = subprocess.run(
        [
            "git",
            "for-each-ref",
            "--format=%(refname:short)\t%(objectname)",
            "refs/heads/arc/",
        ],
        cwd=root,
        stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL,
    )
    if refs_p.returncode == 0:
        for ln in refs_p.stdout.decode("utf-8", "replace").splitlines():
            parts = ln.split("\t", 1)
            if len(parts) == 2 and parts[0].strip():
                tracked[parts[0].strip()] = parts[1].strip()
    wt_root = os.path.join(root, ".arc", "worktrees")
    if os.path.isdir(wt_root):
        for name in sorted(os.listdir(wt_root)):
            mp = os.path.join(wt_root, name, "manifest.json")
            if not os.path.isfile(mp):
                continue
            try:
                with open(mp, encoding="utf-8") as fh:
                    mdata = json.load(fh)
            except (OSError, ValueError):
                continue
            cands = [mdata.get("integration_branch") or ""] + [
                e.get("branch") or "" for e in (mdata.get("worktrees") or [])
            ]
            for br in cands:
                if not br or br == target_label or br in tracked:
                    continue
                rp = subprocess.run(
                    ["git", "rev-parse", "--verify", "refs/heads/" + br],
                    cwd=root,
                    stdout=subprocess.PIPE,
                    stderr=subprocess.DEVNULL,
                )
                if rp.returncode == 0 and rp.stdout.strip():
                    tracked[br] = rp.stdout.decode("utf-8", "replace").strip()
    for br, sha in sorted(tracked.items()):
        if br == target_label:
            continue
        if head_sha:
            anc = subprocess.run(
                ["git", "merge-base", "--is-ancestor", br, head_sha],
                cwd=root,
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
            )
            if anc.returncode != 0:
                issues.append(
                    "unmerged_branch: %s (@ %s) not merged into %s"
                    % (br, sha[:8], target_label)
                )
                continue
        issues.append("lingering_branch: merged temporary branch %s not deleted" % br)
    with open(out, "w", encoding="utf-8") as fh:
        for line in issues:
            fh.write(line + "\n")


COMMANDS = {
    "snapshot": snapshot,
    "head": head,
    "contract": contract,
    "required-checks": required_checks,
    "validate-patterns": validate_patterns,
    "forbid-patterns": forbid_patterns,
    "worktree-residue": worktree_residue,
    "analyze": analyze,
    "pytests": pytests,
    "zero-tests": zero_tests,
    "js-bun-test": js_bun_test,
    "package-has-jsdom": package_has_jsdom,
    "remote-rust-receipt": remote_rust_receipt,
    "redprep": redprep,
    "redrecord": redrecord,
    "redplan": redplan,
    "replay-kind": replay_kind,
}


def main(argv=None):
    args = sys.argv[1:] if argv is None else list(argv)
    COMMANDS[args[0]](*args[1:])


if __name__ == "__main__":
    main()
