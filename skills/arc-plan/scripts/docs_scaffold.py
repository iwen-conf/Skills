#!/usr/bin/env python3
"""On-demand docs scaffolder and integrity checker for arc-plan (docs-standard.md).

Python 3 standard library only. Creates only the requested category directory and
single-source template file (never empty 00-11 boilerplate or copied tool scripts).

Usage:
  python3 ~/.agents/skills/arc-plan/scripts/docs_scaffold.py init --repo . --kind prd|design|closure|api|task|test|adr --title <标题> [--domain <slug>] [--summary <摘要>]
  python3 ~/.agents/skills/arc-plan/scripts/docs_scaffold.py check --repo . [--json]
"""

from __future__ import annotations

import argparse
import datetime as dt
import json
import os
import re
import subprocess
import sys
import tempfile
from pathlib import Path
from typing import Any

CATEGORIES: dict[str, tuple[str, str]] = {
    "prd": ("00-产品需求", "产品需求"),
    "design": ("01-系统设计", "系统设计"),
    "closure": ("01-系统设计", "系统设计"),
    "quint": ("01-系统设计", "系统设计"),
    "tla": ("01-系统设计", "系统设计"),
    "api": ("02-API记录", "API记录"),
    "task": ("03-执行任务", "执行任务"),
    "test": ("07-测试质量", "测试质量"),
    "adr": ("10-复盘决策", "复盘决策"),
}
BANNED_SUFFIXES = ("最终版", "新版", "临时版")
SKIP_CHECK_DIRS = {"archive", "examples"}
NUM_PREFIX_RE = re.compile(r"^(\d{2})-(.+)$")
LINK_RE = re.compile(r"!?\[[^\]]*\]\(([^)\s]+)\)")
INDEX_ENTRY_RE = re.compile(r"^\s*-\s+\[([^\]]+)\]\(([^)]+)\)(.*)$")


def atomic_write(path: Path, content: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.parent / f".{path.name}.tmp.{os.getpid()}"
    try:
        tmp.write_text(content, encoding="utf-8")
        os.replace(tmp, path)
    finally:
        if tmp.exists():
            tmp.unlink()


def sanitize_filename(title: str) -> str:
    cleaned = re.sub(r"[\\/:*?\"<>|\s]+", "-", title.strip()).strip("-")
    if not cleaned:
        raise ValueError("title must contain visible characters")
    for bad in BANNED_SUFFIXES:
        if bad in cleaned:
            raise ValueError(f"title contains forbidden suffix '{bad}'")
    return cleaned


def sanitize_slug(raw: str, allow_default: bool = True) -> str:
    slug = re.sub(r"[^A-Za-z0-9_-]+", "_", raw.strip().lower()).strip("_")
    if slug:
        return slug
    if allow_default:
        return "domain"
    raise ValueError(
        "--kind closure with non-ASCII title requires --domain <ascii_slug>"
    )


def resolve_repo_root(raw: str) -> Path:
    cand = Path(raw).resolve()
    if (cand / ".git").exists():
        return cand
    tmp_root = Path(tempfile.gettempdir()).resolve()
    try:
        cand.relative_to(tmp_root)
        return cand
    except ValueError:
        pass
    proc = subprocess.run(
        ["git", "rev-parse", "--show-toplevel"],
        cwd=str(cand if cand.is_dir() else cand.parent),
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        check=False,
    )
    if proc.returncode == 0 and proc.stdout.strip():
        return Path(proc.stdout.strip()).resolve()
    return cand


def current_head_short(repo: Path) -> str:
    proc = subprocess.run(
        ["git", "rev-parse", "--short", "HEAD"],
        cwd=str(repo),
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        check=False,
    )
    return (
        proc.stdout.strip()
        if proc.returncode == 0 and proc.stdout.strip()
        else "UNBORN"
    )


def next_number(cat_dir: Path) -> str:
    highest = 0
    if cat_dir.is_dir():
        for entry in cat_dir.iterdir():
            if entry.name.startswith(".") or entry.name == "README.md":
                continue
            m = NUM_PREFIX_RE.match(entry.name)
            if m:
                highest = max(highest, int(m.group(1)))
    return f"{highest + 1:02d}"


def build_template(kind: str, title: str, domain: str, repo: Path) -> str:
    today = dt.date.today().isoformat()
    head = current_head_short(repo)
    if kind == "prd":
        return (
            f"# {title}\n\n"
            "## 定位与解决的问题\n"
            "<1～3 句话说明具体用途与要解决的核心问题>\n\n"
            "## 核心概念\n"
            "<单一核心抽象或隐喻>\n\n"
            "## 核心功能\n"
            "1. <可由用户验证的核心能力>\n\n"
            "## 主要对象与业务流程\n"
            "- **主要对象**：<沿用仓库已有实体命名>\n"
            "- **主流程**：<输入 -> 核心处理 -> 持久化/事件 -> 可观测结果>\n\n"
            "## 约束与明确不做\n"
            "- <平台/兼容/运行面约束与原样保留的明确不做范围>\n\n"
            "## 待确认问题\n"
            "1. <阻塞问题> —— 推荐默认：<默认值与理由>\n\n"
            "## 事实依据\n"
            "1. <用户原话 / 既有文档 / file:line>\n"
        )
    if kind == "design":
        return (
            f"# {title}\n\n"
            f"- 日期：{today}\n"
            "- 上游需求：<相对链接至 ../00-产品需求/NN-需求.md>\n\n"
            "## 架构边界与依赖方向\n"
            "<说明模块边界、核心数据流与外部依赖约束>\n\n"
            "## 数据与状态模型\n"
            "<表结构、关键不变量；复杂状态机请使用同目录 `<domain>.closure.yaml` 并以 `check_closure.py` 校验>\n\n"
            "## 依赖选型记录\n"
            "| 候选库 | License | 活跃度 / CVE (`github_health.py`) | 选型结论与退出成本 |\n"
            "|---|---|---|---|\n"
            "| <候选库> | <License> | <实测输出> | <采用/放弃与理由> |\n\n"
            "## 风险、删除副作用与最脆弱假设\n"
            "- **删除/收敛副作用（如有）**：<若移除旧能力/旧配置，说明受影响方、兼容边界与涉及文件>\n"
            "- **最脆弱假设**：假设 `<X>`；若 `<X>` 不成立，则 `<Y>`。\n"
        )
    if kind == "closure":
        return (
            "meta:\n"
            f"  name: {domain}-closure\n"
            f"  title: {title}\n"
            "  version: 1\n"
            "actors:\n"
            "  user:\n"
            "    kind: human\n"
            "  system:\n"
            "    kind: system\n"
            "events:\n"
            f"  create_{domain}:\n"
            "    source: actor\n"
            f"  confirm_{domain}:\n"
            "    source: actor\n"
            f"  cancel_{domain}:\n"
            "    source: actor\n"
            f"  timeout_{domain}:\n"
            "    source: timer\n"
            '    after: "30m"\n'
            "resources:\n"
            f"  {domain}_lock: 资源占用示例（按真实业务替换）\n"
            "requirements:\n"
            "  REQ-01: 主流程正常完结\n"
            "  REQ-02: 取消与超时异常收敛\n"
            "entities:\n"
            f"  {domain}:\n"
            "    states:\n"
            "      - pending\n"
            "      - completed\n"
            "      - cancelled\n"
            "    initial: pending\n"
            "    terminal:\n"
            "      - completed\n"
            "      - cancelled\n"
            "    created_by:\n"
            f"      event: create_{domain}\n"
            "      actor: user\n"
            "      acquires:\n"
            f"        - {domain}_lock\n"
            "    transitions:\n"
            "      - id: T1\n"
            "        from: pending\n"
            f"        event: confirm_{domain}\n"
            "        actor: user\n"
            "        to: completed\n"
            "        kind: normal\n"
            "        releases:\n"
            f"          - {domain}_lock\n"
            "        feedback: 界面展示已完成状态\n"
            "      - id: T2\n"
            "        from: pending\n"
            f"        event: cancel_{domain}\n"
            "        actor: user\n"
            "        to: cancelled\n"
            "        kind: exception\n"
            "        releases:\n"
            f"          - {domain}_lock\n"
            "        feedback: 界面展示已取消并释放占用\n"
            "      - id: T3\n"
            "        from: pending\n"
            f"        event: timeout_{domain}\n"
            "        actor: system\n"
            "        to: cancelled\n"
            "        kind: exception\n"
            "        releases:\n"
            f"          - {domain}_lock\n"
            "    ignores:\n"
            f"      - event: create_{domain}\n"
            "        states:\n"
            '          - "@others"\n'
            "        reason: 幂等键去重，已创建实体忽略重复创建\n"
            f"      - event: confirm_{domain}\n"
            "        states:\n"
            '          - "@terminal"\n'
            "        reason: 终态幂等拒绝，返回当前终态\n"
            f"      - event: cancel_{domain}\n"
            "        states:\n"
            '          - "@terminal"\n'
            "        reason: 终态幂等忽略，防止重复取消\n"
            f"      - event: timeout_{domain}\n"
            "        states:\n"
            '          - "@terminal"\n'
            "        reason: 迟到定时任务空操作\n"
            "    race_policy:\n"
            "      pending: 数据库 WHERE status='pending' CAS 裁决，败者返回状态冲突\n"
            "    fields:\n"
            "      status:\n"
            "        writers:\n"
            "          - T1\n"
            "          - T2\n"
            "          - T3\n"
            "        readers:\n"
            '          - "@查询详情"\n'
            "scenarios:\n"
            "  S1_happy:\n"
            "    type: normal\n"
            f"    entity: {domain}\n"
            "    req:\n"
            "      - REQ-01\n"
            "    steps:\n"
            "      - T1\n"
            "  S2_cancel:\n"
            "    type: exception\n"
            f"    entity: {domain}\n"
            "    req:\n"
            "      - REQ-02\n"
            "    steps:\n"
            "      - T2\n"
            "  S3_timeout:\n"
            "    type: exception\n"
            f"    entity: {domain}\n"
            "    req:\n"
            "      - REQ-02\n"
            "    steps:\n"
            "      - T3\n"
            "invariants:\n"
            "  - id: INV-1\n"
            "    desc: 终态不回退\n"
            "    when:\n"
            f"      {domain}:\n"
            "        - completed\n"
            "        - cancelled\n"
            "    then:\n"
            f"      {domain}:\n"
            "        - completed\n"
            "        - cancelled\n"
            "waivers: []\n"
        )
    if kind == "quint":
        mod = (
            "".join(p.capitalize() for p in re.split(r"[^A-Za-z0-9]+", domain) if p)
            or "Domain"
        )
        return (
            f"// {title} — Quint formal specification (compiles to TLA+/Apalache & ITF JSON traces)\n"
            f"module {mod} {{\n"
            "  var status: str\n"
            "  var balance: int\n"
            "  var escrow: int\n\n"
            "  action init = all {\n"
            '    status\' = "pending",\n'
            "    balance' = 100,\n"
            "    escrow' = 0,\n"
            "  }\n\n"
            "  action reserve = all {\n"
            '    status == "pending",\n'
            "    balance >= 50,\n"
            '    status\' = "reserved",\n'
            "    balance' = balance - 50,\n"
            "    escrow' = escrow + 50,\n"
            "  }\n\n"
            "  action settle = all {\n"
            '    status == "reserved",\n'
            '    status\' = "completed",\n'
            "    balance' = balance,\n"
            "    escrow' = escrow,\n"
            "  }\n\n"
            "  action cancel = all {\n"
            '    status == "reserved",\n'
            '    status\' = "cancelled",\n'
            "    balance' = balance + escrow,\n"
            "    escrow' = 0,\n"
            "  }\n\n"
            "  action step = any { reserve, settle, cancel }\n\n"
            "  val conservationInv = balance >= 0 and escrow >= 0 and (balance + escrow == 100)\n"
            '  temporal eventuallySettled = eventually(status == "completed" or status == "cancelled")\n'
            "}\n"
        )
    if kind == "tla":
        mod = (
            "".join(p.capitalize() for p in re.split(r"[^A-Za-z0-9]+", domain) if p)
            or "Domain"
        )
        return (
            f"---------------------------- MODULE {mod} ----------------------------\n"
            f"\\* {title} — TLA+ formal specification (verify with TLC / Apalache)\n"
            "EXTENDS Integers, TLC\n\n"
            "VARIABLES status, balance, escrow\n"
            "vars == <<status, balance, escrow>>\n\n"
            'Init == status = "pending" /\\ balance = 100 /\\ escrow = 0\n\n'
            "Reserve ==\n"
            '  /\\ status = "pending" /\\ balance >= 50\n'
            "  /\\ status' = \"reserved\" /\\ balance' = balance - 50 /\\ escrow' = escrow + 50\n\n"
            "Settle ==\n"
            '  /\\ status = "reserved"\n'
            '  /\\ status\' = "completed" /\\ UNCHANGED <<balance, escrow>>\n\n'
            "Cancel ==\n"
            '  /\\ status = "reserved"\n'
            "  /\\ status' = \"cancelled\" /\\ balance' = balance + escrow /\\ escrow' = 0\n\n"
            "Next == Reserve \\/ Settle \\/ Cancel\n"
            "Spec == Init /\\ [][Next]_vars /\\ WF_vars(Next)\n\n"
            "ConservationInv == balance >= 0 /\\ escrow >= 0 /\\ balance + escrow = 100\n"
            'EventuallyTerminal == <>(status \\in {"completed", "cancelled"})\n'
            "=============================================================================\n"
        )
    if kind == "api":
        return (
            f"# {title}\n\n"
            "- 权威契约文件：<链接至 `openapi.yaml` / `*.proto` / SQL migration>\n"
            "- 规范基准：`skills/_shared/api-contract.md`（禁止在任务文档复制粘贴字段表）\n\n"
            "## 端点与契约索引\n"
            "| Method & Path | Auth Scope | 幂等 / 并发约束 | 请求 / 响应 DTO | 错误码 |\n"
            "|---|---|---|---|---|\n"
            "| `<METHOD /path>` | `<scope>` | `<Idempotency-Key / CAS>` | `<Req / Resp>` | `<400/403/409>` |\n"
        )
    if kind == "task":
        return (
            f"# {title}\n\n"
            "## 前置约束与不做范围\n"
            "- **上游链接**：<相对链接至 `../00-产品需求/`、`../01-系统设计/`、`../02-API记录/`>\n"
            "- **明确不做**：<原样保留 Hold / P4 / 只读 / 明确不做项>\n"
            f"- **目标面与基线**：目标面 `<surface>` | 基线 `HEAD {head}` | 调研日期 `{today}`\n"
            "- **完成定义**：代码路径 + `gate.sh check` PASS + 目标面真实可达验证（文档勾选不等于完成）。\n\n"
            "## 分端与波次进度表\n"
            "| 状态 | 编号 | 所属端 | 优先级 | 难度 | write_scope | 上游依赖与就绪条件 | 验收命令与证据 |\n"
            "|---|---|---|---|---|---|---|---|\n"
            "| [ ] | T01-BE-01 | 后端 | P0 | D2（接口与持久化） | `<backend paths>` | 无 | `<backend test cmd>` |\n"
            "| [ ] | T01-FE-01 | 前端 | P1 | D1（复用组件） | `<frontend paths>` | T01-BE-01 契约就绪 | `<frontend test cmd>` |\n\n"
            "## 切片规格\n\n"
            "### T01-BE-01 <可验证后端结果>\n"
            "- **业务目标与行为差异**：<原有行为 -> 目标行为、空/错态及涉及文件/符号/路由/表>\n"
            "- **删除/收敛副作用（如有）**：<若移除旧逻辑，说明受影响方与兼容兜底>\n"
            "- **<Context-Queries>**：`arc idx search <symbol> --format ai-md`\n"
            "- **不要做**：禁止兼容垫片、吞错兜底、修改 `write_scope` 外文件或改弱断言。\n"
            "- **验收标准**：<可执行命令与预期结果>\n\n"
            "### T01-FE-01 <可验证前端结果>\n"
            "- **业务目标与行为差异**：<页面/交互/状态展示变化及涉及文件，链接同一 API 契约>\n"
            "- **<Context-Queries>**：`arc idx files <page> --format ai-md`\n"
            "- **不要做**：禁止手写 `fetch`/`useEffect` 拉取数据、静态 `div onClick` 或伪造兜底数据。\n"
            "- **验收标准**：<可执行命令 + 375/768/1280 视口截图验证>\n"
        )
    if kind == "test":
        return (
            f"# {title}\n\n"
            f"- 日期：{today}\n"
            "- 执行引擎：`arc verify`（原始日志与快照保存在 `.arc/artifacts/` 与 `.arc/arc.db`）\n\n"
            "## 业务流与验证矩阵\n"
            "| 流编号 | 核心实体 | 覆盖轨道 (`ALLOW` / `REJECT` / `HARD_BLOCK` / `ASYNC` / `RACE`) | Story / 测试入口 | 状态 |\n"
            "|---|---|---|---|---|\n"
            "| FLOW-001 | `<entity>` | `<tracks>` | `<path/to/story.yaml>` | `[ ]` |\n"
        )
    return (
        f"# {title}\n\n"
        f"- 日期：{today}\n"
        "- 状态：已采纳\n\n"
        "## 背景与约束\n"
        "<触发本次决策或复盘的事实证据>\n\n"
        "## 决策与取舍\n"
        "<选定方案、备选方案及放弃理由>\n\n"
        "## 后续门禁与回滚条件\n"
        "<防复发自动化门禁或退出触发条件>\n"
    )


def ensure_index_entry(
    readme_path: Path, heading: str, link_label: str, link_target: str, summary: str
) -> None:
    entry_line = f"- [{link_label}]({link_target})" + (
        f"：{summary}" if summary else ""
    )
    if not readme_path.exists():
        atomic_write(readme_path, f"# {heading}\n\n{entry_line}\n")
        return
    text = readme_path.read_text(encoding="utf-8")
    if f"({link_target})" in text:
        return
    lines = text.splitlines()
    if not lines:
        atomic_write(readme_path, f"# {heading}\n\n{entry_line}\n")
        return
    # Insert keeping numbered entries sorted when possible.
    item_lines = [(idx, ln) for idx, ln in enumerate(lines) if INDEX_ENTRY_RE.match(ln)]
    if not item_lines:
        suffix = "\n" if text.endswith("\n") else "\n\n"
        atomic_write(readme_path, text + suffix + entry_line + "\n")
        return
    insert_at = item_lines[-1][0] + 1
    for idx, ln in item_lines:
        m = INDEX_ENTRY_RE.match(ln)
        if m and m.group(2) > link_target:
            insert_at = idx
            break
    lines.insert(insert_at, entry_line)
    atomic_write(readme_path, "\n".join(lines).rstrip() + "\n")


def cmd_init(args: argparse.Namespace) -> int:
    repo = resolve_repo_root(args.repo)
    docs_root = repo / "docs"
    cat_dirname, cat_heading = CATEGORIES[args.kind]
    safe_title = sanitize_filename(args.title)
    domain_slug = sanitize_slug(
        args.domain or args.title,
        allow_default=(args.kind not in ("closure", "quint", "tla")),
    )

    if args.kind == "closure":
        legacy_closure = docs_root / "arc" / "03-closure-spec.yaml"
        if legacy_closure.is_file():
            target = legacy_closure.parent / f"{domain_slug}.closure.yaml"
            cat_dir = legacy_closure.parent
            cat_heading = "Arc 业务闭环"
            link_label = f"{domain_slug} 业务闭环模型（{args.title}）"
            rel_cat = "arc"
        else:
            cat_dir = docs_root / cat_dirname
            target = cat_dir / f"{domain_slug}.closure.yaml"
            link_label = f"{domain_slug}.closure.yaml（{args.title}）"
            rel_cat = cat_dirname
    elif args.kind in ("quint", "tla"):
        ext = "qnt" if args.kind == "quint" else "tla"
        cat_dir = docs_root / cat_dirname
        target = cat_dir / f"{domain_slug}.{ext}"
        link_label = f"{domain_slug}.{ext}（{args.title}）"
        rel_cat = cat_dirname
    else:
        cat_dir = docs_root / cat_dirname
        nn = next_number(cat_dir)
        target = cat_dir / f"{nn}-{safe_title}.md"
        link_label = f"{nn} {args.title}"
        rel_cat = cat_dirname

    if target.exists():
        print(f"EXISTS: {target.relative_to(repo)} (kept intact)")
        return 0

    content = build_template(args.kind, args.title, domain_slug, repo)
    atomic_write(target, content)
    if args.kind == "tla":
        cfg_path = cat_dir / f"{domain_slug}.cfg"
        if not cfg_path.exists():
            atomic_write(
                cfg_path,
                "SPECIFICATION Spec\nINVARIANT ConservationInv\nPROPERTY EventuallyTerminal\n",
            )
            ensure_index_entry(
                cat_dir / "README.md",
                cat_heading,
                f"{domain_slug}.cfg（{args.title} TLC 配置）",
                cfg_path.name,
                "TLC 模型检查配置",
            )
    ensure_index_entry(
        cat_dir / "README.md",
        cat_heading,
        link_label,
        target.name,
        args.summary or "",
    )
    ensure_index_entry(
        docs_root / "README.md",
        "项目文档索引",
        cat_dirname if rel_cat == cat_dirname else rel_cat,
        f"{rel_cat}/README.md",
        cat_heading,
    )
    print(f"CREATED: {target.relative_to(repo)}")
    print(f"INDEXED: {(cat_dir / 'README.md').relative_to(repo)}")
    return 0


def extract_markdown_links(md_path: Path) -> list[tuple[int, str]]:
    links: list[tuple[int, str]] = []
    in_fence = False
    for lineno, line in enumerate(
        md_path.read_text(encoding="utf-8", errors="replace").splitlines(), 1
    ):
        stripped = line.lstrip()
        if stripped.startswith("```") or stripped.startswith("~~~"):
            in_fence = not in_fence
            continue
        if in_fence:
            continue
        cleaned_line = re.sub(r"`[^`]+`", "", line)
        for raw_target in LINK_RE.findall(cleaned_line):
            target = raw_target.strip().strip("<>")
            if not target or target.startswith("#"):
                continue
            if re.match(r"^[A-Za-z][A-Za-z0-9+.-]*://", target) or target.startswith(
                "mailto:"
            ):
                continue
            path_part = target.split("#", 1)[0].split("?", 1)[0]
            if path_part:
                links.append((lineno, path_part))
    return links


def check_docs(repo: Path) -> dict[str, Any]:
    docs_root = repo / "docs"
    docs_root_resolved = docs_root.resolve()
    errors: list[str] = []
    checked_cats = 0
    checked_links = 0

    if not docs_root.is_dir():
        return {
            "ok": True,
            "docs_present": False,
            "checked_categories": 0,
            "checked_links": 0,
            "errors": [],
        }

    root_readme = docs_root / "README.md"
    if root_readme.is_file():
        for lineno, target in extract_markdown_links(root_readme):
            checked_links += 1
            if not (root_readme.parent / target).exists():
                errors.append(f"docs/README.md:{lineno}: broken link '{target}'")

    for entry in sorted(docs_root.iterdir()):
        if entry.name.startswith(".") or entry.name in SKIP_CHECK_DIRS:
            continue
        if entry.is_dir() and re.match(r"^\d{2}-", entry.name):
            checked_cats += 1
            children = [
                c
                for c in sorted(entry.iterdir())
                if not c.name.startswith(".")
                and c.name != "README.md"
                and c.name != "evidence"
            ]
            readme = entry / "README.md"
            if children and not readme.is_file():
                errors.append(
                    f"docs/{entry.name}: non-empty category missing README.md"
                )
            indexed_targets: set[str] = set()
            if readme.is_file():
                for lineno, target in extract_markdown_links(readme):
                    checked_links += 1
                    resolved = readme.parent / target
                    if not resolved.exists():
                        errors.append(
                            f"docs/{entry.name}/README.md:{lineno}: broken link '{target}'"
                        )
                    else:
                        indexed_targets.add(target.split("/", 1)[0])
            # Validate unindexed entries & duplicate NN prefixes.
            nn_bases: dict[str, set[str]] = {}
            for child in children:
                base_name = child.stem if child.is_file() else child.name
                m = NUM_PREFIX_RE.match(base_name)
                if m:
                    nn_bases.setdefault(m.group(1), set()).add(base_name)
                for bad in BANNED_SUFFIXES:
                    if bad in child.name:
                        errors.append(
                            f"docs/{entry.name}/{child.name}: forbidden suffix '{bad}'"
                        )
                if readme.is_file():
                    paired_md = entry / f"{child.name}.md"
                    paired_dir = entry / child.stem
                    is_indexed = (
                        child.name in indexed_targets
                        or (child.is_dir() and paired_md.name in indexed_targets)
                        or (
                            child.is_file()
                            and paired_dir.is_dir()
                            and paired_dir.name in indexed_targets
                        )
                    )
                    if not is_indexed:
                        errors.append(
                            f"docs/{entry.name}/{child.name}: missing from docs/{entry.name}/README.md"
                        )
            for nn, bases in sorted(nn_bases.items()):
                if len(bases) > 1:
                    errors.append(
                        f"docs/{entry.name}: duplicate prefix '{nn}-' across {sorted(bases)}"
                    )
            # Check intra-docs relative links inside top-level category documents.
            for child in children:
                if not (child.is_file() and child.suffix == ".md"):
                    continue
                for lineno, target in extract_markdown_links(child):
                    resolved = (child.parent / target).resolve()
                    try:
                        resolved.relative_to(docs_root_resolved)
                    except ValueError:
                        continue
                    checked_links += 1
                    if not resolved.exists():
                        errors.append(
                            f"docs/{entry.name}/{child.name}:{lineno}: broken intra-docs link '{target}'"
                        )
            # Flag copied checker scripts inside active docs.
            for copied in entry.rglob("check_closure.py"):
                errors.append(
                    f"{copied.relative_to(repo)}: copied check_closure.py inside docs/ (run global script instead)"
                )

    return {
        "ok": not errors,
        "docs_present": True,
        "checked_categories": checked_cats,
        "checked_links": checked_links,
        "errors": errors,
    }


def cmd_check(args: argparse.Namespace) -> int:
    repo = resolve_repo_root(args.repo)
    result = check_docs(repo)
    if args.json:
        print(json.dumps(result, ensure_ascii=False, indent=2))
    elif result["ok"]:
        print(
            f"OK: validated {result['checked_categories']} docs categories and {result['checked_links']} index links."
        )
    else:
        for err in result["errors"]:
            print(f"FAIL: {err}", file=sys.stderr)
    return 0 if result["ok"] else 1


def main() -> int:
    ap = argparse.ArgumentParser(
        description="On-demand docs scaffolder and checker for arc-plan."
    )
    sub = ap.add_subparsers(dest="cmd", required=True)

    p_init = sub.add_parser(
        "init", help="Create one on-demand standard doc and update indexes"
    )
    p_init.add_argument("--repo", default=".", help="Repository root path")
    p_init.add_argument("--kind", required=True, choices=sorted(CATEGORIES))
    p_init.add_argument(
        "--title", required=True, help="Chinese or concise document title"
    )
    p_init.add_argument(
        "--domain", default="", help="ASCII domain slug (used for closure YAML)"
    )
    p_init.add_argument(
        "--summary", default="", help="Optional one-line README index description"
    )

    p_chk = sub.add_parser(
        "check", help="Validate docs/ indexes, links, numbering, and hygiene"
    )
    p_chk.add_argument("--repo", default=".", help="Repository root path")
    p_chk.add_argument("--json", action="store_true", help="Emit JSON output")

    ns = ap.parse_args()
    try:
        if ns.cmd == "init":
            return cmd_init(ns)
        return cmd_check(ns)
    except ValueError as exc:
        print(f"docs_scaffold: {exc}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
