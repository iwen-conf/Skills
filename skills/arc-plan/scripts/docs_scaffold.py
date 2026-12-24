#!/usr/bin/env python3
"""Fine-grained 00-11 docs scaffolder, zero-inference leaf-card builder, and integrity checker.

Python 3 standard library only. Supports 12-category `docs/` bootstrap, fine-grained module
docs across all 15 kinds, 4-tier `03-执行任务/` task trees & leaf cards reusing `gate.sh` /
`arc-wave` `@<scope-file>` & `.arc/arc.db` `arc task ensure`, and `--strict-cards` gates.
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
import textwrap
from pathlib import Path
from typing import Any

ORDERED_CATEGORY_SPECS: tuple[tuple[str, str, str], ...] = (
    (
        "00-产品需求",
        "产品需求",
        "产品 PRD、用户故事、业务规则、领域术语表与明确不做边界",
    ),
    (
        "01-系统设计",
        "系统设计",
        "架构边界、子系统职责划分、数据/时序模型、开源依赖选型与 R1–R22 / TLA+ / Quint 形式化规约",
    ),
    (
        "02-API记录",
        "API记录",
        "按业务模块拆分的接口契约索引、鉴权/幂等/错误码规范（锚定 openapi.yaml / *.proto / SQL）",
    ),
    (
        "03-执行任务",
        "执行任务",
        "面向高低模型分工的四层任务树（00-前置约束、进度跟踪表与一叶一卡零脑补施工单）",
    ),
    (
        "04-性能优化",
        "性能优化",
        "Amdahl 热点剖析、SQL/索引调优、内存/并发/渲染优化方案与 Before -> After 实测基线",
    ),
    (
        "05-代码治理",
        "代码治理",
        "技术债台账、Bucket A/B/C 安全代码瘦身、分层重构与废弃接口收敛计划",
    ),
    (
        "06-环境运维",
        "环境运维",
        "CI/CD 流水线、Kiri 容器拓扑、Expand-Migrate-Contract 零停机迁移与发布/回滚 Runbook",
    ),
    (
        "07-测试质量",
        "测试质量",
        "测试总体策略、业务流/ Storyline E2E 6D 目录、34 项多语言验证矩阵与测试种子基线",
    ),
    (
        "08-安全审计",
        "安全审计",
        "鉴权与多租户隔离模型、AppSec 反证威胁分析、资金 CAS 审计与成本 FinOps 边界",
    ),
    (
        "09-线上缺陷",
        "线上缺陷",
        "生产故障与历史缺陷根因档案（file:line 根因、失败复现、属性测试沉淀与同类扫雷）",
    ),
    (
        "10-复盘决策",
        "复盘决策",
        "架构决策记录（ADR）、关键技术取舍、阶段复盘与防复发自动化门禁",
    ),
    (
        "11-参考备忘",
        "参考备忘",
        "外部协议规范、硬件/外设资料、第三方对接备忘与会议裁决纪要",
    ),
)

_CAT_BY_DIR: dict[str, tuple[str, str]] = {
    dirname: (heading, desc) for dirname, heading, desc in ORDERED_CATEGORY_SPECS
}
CATEGORY_DESC_BY_DIR: dict[str, str] = {
    dirname: desc for dirname, _, desc in ORDERED_CATEGORY_SPECS
}
KIND_TO_DIR: dict[str, str] = {
    "prd": "00-产品需求",
    "design": "01-系统设计",
    "closure": "01-系统设计",
    "quint": "01-系统设计",
    "tla": "01-系统设计",
    "z3": "01-系统设计",
    "api": "02-API记录",
    "task": "03-执行任务",
    "perf": "04-性能优化",
    "gov": "05-代码治理",
    "ops": "06-环境运维",
    "test": "07-测试质量",
    "sec": "08-安全审计",
    "bug": "09-线上缺陷",
    "adr": "10-复盘决策",
    "ref": "11-参考备忘",
}
CATEGORIES: dict[str, tuple[str, str]] = {
    kind: (dirname, _CAT_BY_DIR[dirname][0]) for kind, dirname in KIND_TO_DIR.items()
}

END_TAG_MAP: dict[str, str] = {
    "backend": "BE",
    "frontend": "FE",
    "integration": "INT",
    "tooling": "TOOLS",
    "cli": "CLI",
    "data": "DATA",
    "mobile": "MOB",
    "desktop": "DESK",
    "infra": "OPS",
}

BANNED_SUFFIXES = ("最终版", "新版", "临时版")
SKIP_CHECK_DIRS = {"archive", "examples", "dbqual"}
NUM_PREFIX_RE = re.compile(r"^(\d{2})-(.+)$")
GROUP_NAME_RE = re.compile(r"^(T\d{2})-(.+)$")
LEAF_ID_RE = re.compile(r"^(T\d{2})-([A-Z0-9]+)-(\d{2})$")
LEAF_FILE_RE = re.compile(r"^(T\d{2}-[A-Z0-9]+-\d{2})-.+\.md$")
ARC_TASK_ID_RE = re.compile(r"^[A-Za-z0-9_-]{1,128}$")
CARD_STATUS_RE = re.compile(r"状态：\s*`?(\[[ x/?!-]\])`?")
TRACKER_STATUS_RE = re.compile(r"`?(\[[ x/?!-]\])`?")
LINK_RE = re.compile(r"!?\[[^\]]*\]\(([^)\s]+)\)")
INDEX_ENTRY_RE = re.compile(r"^\s*-\s+\[([^\]]+)\]\(([^)]+)\)(.*)$")
CONTEXT_QUERIES_RE = re.compile(r"<Context-Queries>(.*?)</Context-Queries>", re.DOTALL)
PLACEHOLDER_ANGLE_RE = re.compile(
    r"<(?:"
    r"[^\n<>]*[\u4e00-\u9fff][^\n<>]*"
    r"|(?:T[O]DO|T[B]D|F[I]XME|symbol|slug|surface|scope|ID|csv_scope|cmd|path|paths|file|files|domain|entity|tracks|X|Y|METHOD|Req|Resp|backend\s+paths|frontend\s+paths|exact\s+[^\n<>]+|path/to/[^\n<>]+|task-[^\n<>]+|ARC_TASK_[^\n<>]+)"
    r")>",
    re.IGNORECASE,
)
STANDALONE_PENDING_RE = re.compile(r"\b(?:T[B]D|T[O]DO|F[I]XME)\b")
STEP_ITEM_RE = re.compile(
    r"(?:^|\n)\s*-\s*\[[ x/?!-]\]\s*(?:Step|步骤)\s*\d+", re.IGNORECASE
)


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


def normalize_end(raw: str) -> tuple[str, str]:
    slug = re.sub(r"[^A-Za-z0-9_-]+", "-", raw.strip().lower()).strip("-")
    if not slug:
        raise ValueError("--end must contain ASCII letters or digits")
    tag = END_TAG_MAP.get(slug) or re.sub(r"[^A-Z0-9]+", "", slug.upper()) or "GEN"
    return slug, tag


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
        capture_output=True,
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
        capture_output=True,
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


def build_category_readme(heading: str, desc: str) -> str:
    return f"# {heading}\n\n> 唯一事实源边界：{desc}\n"


def ensure_index_entry(
    readme_path: Path,
    heading: str,
    link_label: str,
    link_target: str,
    summary: str,
    header_desc: str = "",
) -> None:
    entry_line = f"- [{link_label}]({link_target})" + (
        f"：{summary}" if summary else ""
    )
    if not readme_path.exists():
        head = (
            build_category_readme(heading, header_desc)
            if header_desc
            else f"# {heading}\n"
        )
        atomic_write(readme_path, f"{head}\n{entry_line}\n")
        return
    text = readme_path.read_text(encoding="utf-8")
    if f"({link_target})" in text:
        return
    lines = text.splitlines()
    if not lines:
        head = (
            build_category_readme(heading, header_desc)
            if header_desc
            else f"# {heading}\n"
        )
        atomic_write(readme_path, f"{head}\n{entry_line}\n")
        return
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


def append_table_row_idempotent(
    md_path: Path, marker: str, row: str, fallback_section: str = ""
) -> None:
    text = md_path.read_text(encoding="utf-8")
    if marker in text:
        return
    lines = text.splitlines()
    insert_at = len(lines)
    if fallback_section:
        sec_idx = next(
            (i for i, ln in enumerate(lines) if ln.strip() == fallback_section.strip()),
            None,
        )
        if sec_idx is not None:
            table_end = None
            for i in range(sec_idx + 1, len(lines)):
                stripped = lines[i].strip()
                if stripped.startswith("## "):
                    break
                if stripped.startswith("|"):
                    table_end = i + 1
            if table_end is not None:
                insert_at = table_end
    else:
        for i in range(len(lines) - 1, -1, -1):
            if lines[i].strip().startswith("|"):
                insert_at = i + 1
                break
    lines.insert(insert_at, row)
    atomic_write(md_path, "\n".join(lines).rstrip() + "\n")


def ensure_business_flow_dir(test_cat_dir: Path) -> Path:
    flow_readme = test_cat_dir / "业务流" / "README.md"
    if not flow_readme.exists():
        atomic_write(
            flow_readme,
            "# 核心业务流目录（Storyline E2E）\n\n"
            "> 归属 `arc-verify`：记录跨端 6D 业务流清单、`*.story.yaml` 入口与 `world_flags` 耦合表。\n",
        )
    ensure_index_entry(
        test_cat_dir / "README.md",
        "测试质量",
        "业务流",
        "业务流/README.md",
        "Storyline E2E 6D 业务流总目录",
        header_desc=CATEGORY_DESC_BY_DIR["07-测试质量"],
    )
    return flow_readme


def _doc_header(title: str, today: str, head: str, extra: str = "") -> str:
    body = f"# {title}\n\n- 日期：{today} | 基线：`HEAD {head}`\n"
    if extra:
        body += extra.rstrip() + "\n"
    return body + "\n"


def _build_closure_yaml(title: str, domain: str) -> str:
    return textwrap.dedent(
        f"""\
        meta:
          name: {domain}-closure
          title: {title}
          version: 1
        actors:
          user:
            kind: human
          system:
            kind: system
        events:
          create_{domain}:
            source: actor
          confirm_{domain}:
            source: actor
          cancel_{domain}:
            source: actor
          timeout_{domain}:
            source: timer
            after: "30m"
        resources:
          {domain}_lock: 资源占用示例（按真实业务替换）
        requirements:
          REQ-01: 主流程正常完结
          REQ-02: 取消与超时异常收敛
        entities:
          {domain}:
            states:
              - pending
              - completed
              - cancelled
            initial: pending
            terminal:
              - completed
              - cancelled
            created_by:
              event: create_{domain}
              actor: user
              acquires:
                - {domain}_lock
            transitions:
              - id: T1
                from: pending
                event: confirm_{domain}
                actor: user
                to: completed
                kind: normal
                releases:
                  - {domain}_lock
                feedback: 界面展示已完成状态
              - id: T2
                from: pending
                event: cancel_{domain}
                actor: user
                to: cancelled
                kind: exception
                releases:
                  - {domain}_lock
                feedback: 界面展示已取消并释放占用
              - id: T3
                from: pending
                event: timeout_{domain}
                actor: system
                to: cancelled
                kind: exception
                releases:
                  - {domain}_lock
            ignores:
              - event: create_{domain}
                states:
                  - "@others"
                reason: 幂等键去重，已创建实体忽略重复创建
              - event: confirm_{domain}
                states:
                  - "@terminal"
                reason: 终态幂等拒绝，返回当前终态
              - event: cancel_{domain}
                states:
                  - "@terminal"
                reason: 终态幂等忽略，防止重复取消
              - event: timeout_{domain}
                states:
                  - "@terminal"
                reason: 迟到定时任务空操作
            race_policy:
              pending: 数据库 WHERE status='pending' CAS 裁决，败者返回状态冲突
            fields:
              status:
                writers:
                  - T1
                  - T2
                  - T3
                readers:
                  - "@查询详情"
        scenarios:
          S1_happy:
            type: normal
            entity: {domain}
            req:
              - REQ-01
            steps:
              - T1
          S2_cancel:
            type: exception
            entity: {domain}
            req:
              - REQ-02
            steps:
              - T2
          S3_timeout:
            type: exception
            entity: {domain}
            req:
              - REQ-02
            steps:
              - T3
        invariants:
          - id: INV-1
            desc: 终态不回退
            when:
              {domain}:
                - completed
                - cancelled
            then:
              {domain}:
                - completed
                - cancelled
        waivers: []
        """
    )


def _build_formal_spec(kind: str, title: str, domain: str) -> str:
    mod = (
        "".join(p.capitalize() for p in re.split(r"[^A-Za-z0-9]+", domain) if p)
        or "Domain"
    )
    if kind == "z3":
        return textwrap.dedent(
            f"""\
            ; {title} — Z3 SMT-LIB2 refutation proof (verify via: arc verify formal check --tool z3)
            ; 反证法约定：先声明公理与前置条件，再断言 (not 目标不变量)；z3 输出 unsat 即无反例得证，输出 sat 则给出反例模型。
            (set-logic QF_LIA)
            (declare-const total Int)
            (declare-const debit Int)
            (declare-const balance_after Int)

            ; 业务前置条件与更新规则
            (assert (>= total 0))
            (assert (and (>= debit 0) (<= debit total)))
            (assert (= balance_after (- total debit)))

            ; 反证目标：断言违反守恒或余额为负的反例可达（期望结果 unsat）
            (assert (not (and (>= balance_after 0) (= (+ balance_after debit) total))))
            (check-sat)
            (get-model)
            """
        )
    if kind == "quint":
        return textwrap.dedent(
            f"""\
            // {title} — Quint formal specification (compiles to TLA+/Apalache & ITF JSON traces)
            module {mod} {{
              var status: str
              var balance: int
              var escrow: int

              action init = all {{
                status' = "pending",
                balance' = 100,
                escrow' = 0,
              }}

              action reserve = all {{
                status == "pending",
                balance >= 50,
                status' = "reserved",
                balance' = balance - 50,
                escrow' = escrow + 50,
              }}

              action settle = all {{
                status == "reserved",
                status' = "completed",
                balance' = balance,
                escrow' = escrow,
              }}

              action cancel = all {{
                status == "reserved",
                status' = "cancelled",
                balance' = balance + escrow,
                escrow' = 0,
              }}

              action step = any {{ reserve, settle, cancel }}

              val conservationInv = balance >= 0 and escrow >= 0 and (balance + escrow == 100)
              temporal eventuallySettled = eventually(status == "completed" or status == "cancelled")
            }}
            """
        )
    return textwrap.dedent(
        f"""\
        ---------------------------- MODULE {mod} ----------------------------
        \\* {title} — TLA+ formal specification (verify with TLC / Apalache)
        EXTENDS Integers, TLC

        VARIABLES status, balance, escrow
        vars == <<status, balance, escrow>>

        Init == status = "pending" /\\ balance = 100 /\\ escrow = 0

        Reserve ==
          /\\ status = "pending" /\\ balance >= 50
          /\\ status' = "reserved" /\\ balance' = balance - 50 /\\ escrow' = escrow + 50

        Settle ==
          /\\ status = "reserved"
          /\\ status' = "completed" /\\ UNCHANGED <<balance, escrow>>

        Cancel ==
          /\\ status = "reserved"
          /\\ status' = "cancelled" /\\ balance' = balance + escrow /\\ escrow' = 0

        Next == Reserve \\/ Settle \\/ Cancel
        Spec == Init /\\ [][Next]_vars /\\ WF_vars(Next)

        ConservationInv == balance >= 0 /\\ escrow >= 0 /\\ balance + escrow = 100
        EventuallyTerminal == <>(status \\in {{"completed", "cancelled"}})
        =============================================================================
        """
    )


MARKDOWN_TEMPLATES: dict[str, tuple[str, str]] = {
    "prd": (
        "",
        """\
        ## 定位与解决的问题
        <1～3 句话说明该业务域/需求的具体用途与核心痛点>

        ## 核心概念与领域术语表
        | 规范术语 | 含义与对应仓内实体/表 | 禁止混用的旧称 |
        |---|---|---|
        | <术语> | <实体或表名> | <旧称或无> |

        ## 核心功能与可验证业务结果
        1. **<能力 1>**：<触发角色 -> 核心动作 -> 持久化/事件 -> 可观测结果>

        ## 业务规则与边界状态
        - **正常路径**：<主流程规则>
        - **异常/空态/权限边界**：<越权、空数据、重复提交、并发冲突的预期表现>

        ## 约束与明确不做
        - <平台/兼容/运行面约束；原样记录 Hold / P4 / 明确不做 / 只读等范围锁>

        ## 待确认问题
        1. <仅列影响公开接口/Schema/权限/用户可见行为的阻塞问题，最多 3 条> —— 推荐默认：<默认值与理由>

        ## 事实依据
        1. <用户原话 / 既有文档 / file:line>
        """,
    ),
    "design": (
        (
            "- 上游需求：<相对链接至 ../00-产品需求/NN-需求.md>\n"
            "- 对应接口：<相对链接至 ../02-API记录/NN-接口.md>"
        ),
        """\
        ## 架构边界、子系统划分与依赖方向
        <说明各模块职责、单一事实源归属、禁止跨层反向依赖规则及涉及目录>

        ## 既有复用锚点（`arc idx` 实查）
        - <复用仓内既有包/函数/UI 组件，附精确 file:line，禁止重复造轮子>

        ## 数据模型、状态机与核心不变量
        <表结构、索引、CAS 谓词与核心不变量；复杂状态/账本/并发锁必须配套同目录 `<domain>.closure.yaml` 并经 `check_closure.py gate` 校验>

        ## 关键时序与异常收敛
        <主链路、重试幂等、超时取消、局部失败回滚或补偿策略>

        ## 依赖选型记录
        | 候选库 | License | 活跃度 / CVE (`github_health.py`) | 选型结论与退出成本 |
        |---|---|---|---|
        | <候选库> | <License> | <实测输出> | <采用/放弃与理由> |

        ## 风险、删除副作用与最脆弱假设
        - **删除/收敛副作用（如有）**：<若移除旧能力/旧配置，说明受影响方、兼容边界与涉及文件>
        - **最脆弱假设**：假设 `<X>`；若 `<X>` 不成立，则 `<Y>`。
        """,
    ),
    "api": (
        (
            "- 权威契约文件：<链接至 `openapi.yaml` / `*.proto` / SQL migration>\n"
            "- 规范基准：`skills/_shared/api-contract.md`（前后端叶子卡统一链接本文件章节，禁止复制大段 DTO）"
        ),
        """\
        ## 端点与契约索引
        | Method & Path | Auth Scope | 幂等 / 并发约束 | 请求 / 响应 DTO | 错误码 |
        |---|---|---|---|---|
        | `<METHOD /path>` | `<scope>` | `<Idempotency-Key / CAS>` | `<Req / Resp>` | `<400/403/409>` |

        ## 错误码与兼容约定
        - <统一错误信封、状态冲突 `409`、鉴权拒绝 `401/403` 及向后兼容边界>
        """,
    ),
    "task": (
        (
            "- 上游链接：<相对链接至 `../00-产品需求/`、`../01-系统设计/`、`../02-API记录/`>\n"
            "- 模型分工：高级模型负责规划与终验；执行模型按单切片施工至 `[?]` 后交接，严禁自标 `[x]`。"
        ),
        """\
        ## 前置约束与不做范围
        - **明确不做**：<原样保留 Hold / P4 / 只读 / 明确不做项>
        - **目标面**：<surface>
        - **完成定义**：代码路径 + `gate.sh check` PASS + 高级模型目标面真实可达验收（文档勾选不等于完成）。

        ## 分端与波次进度表
        | 状态 | 编号 | 波次 | 所属端 | 优先级 | 难度 | write_scope | 上游依赖与就绪条件 | 验收命令与证据 |
        |---|---|---|---|---|---|---|---|---|
        | `[ ]` | T01-BE-01 | W1 | 后端 | P0 | D2 | `<backend paths>` | 无 | `<exact test cmd>` |

        ## 切片规格

        ### T01-BE-01 <可验证后端结果>
        - **四项意图与行为差异**：<目标、`原有行为 -> 目标行为`、必须保留逻辑及涉及文件/符号>
        - **删除/收敛副作用（如有）**：<无删除，或精确列出 `--allow-delete` 路径与调用方迁移>
        - **<Context-Queries>**：`arc idx symbol <symbol> --format ai-md`
        - **逐步施工清单**：
          - [ ] Step 1：<文件:行号 + 精确改动动作>
          - [ ] Step 2：<异常/空态/并发边界处理与测试补齐>
        - **不要做与熔断红线**：禁止越界改 `write_scope` 外或 `--frozen` 文件；遇代码事实不符或 2～3 次修复不过立即标 `[!]` 并 `arc-wave handoff`。
        - **门禁与验收命令**：`gate.sh start --delivery-ceiling edit_only` -> `<exact test cmd>` -> `gate.sh check` -> `arc-wave handoff --scope @.arc/scope-<slug>.txt`
        """,
    ),
    "perf": (
        "",
        """\
        ## Amdahl 瓶颈剖析与基线测量
        - **复现压测命令**：<可执行 benchmark / profile 命令>
        - **Before 基线指标**：P50 / P95 / P99、吞吐、Alloc/Op、RSS、SQL 慢查询计数

        ## 5 级结构杠杆优化方案
        1. <I/O 与 N+1 消除 -> 算法复杂度 -> 零拷贝/内存布局 -> 有界并发 -> 失效安全缓存>

        ## 等价性证明与 After 实测对照
        | 指标 | Before | After | 提升倍数 | 涉及文件 |
        |---|---|---|---|---|
        | <指标> | <旧值> | <新值> | <倍数> | <file:line> |
        """,
    ),
    "gov": (
        "",
        """\
        ## 治理目标与行为保留基线
        - **锁定的特征测试/差分基线**：<验证命令与覆盖业务路径>
        - **禁止误删的活业务与数据**：<明确保留边界>

        ## 三桶分级清单（Bucket A / B / C）
        | 桶级 | 目标符号/文件 | 判定证据（`arc idx impact`） | 处置策略与 `--allow-delete` / `--forbid-pattern` |
        |---|---|---|---|
        | Bucket A（死代码） | <path> | <0 引用证据> | <清理方案> |
        | Bucket B（偶然复杂度） | <path> | <重复/单实现包装证据> | <收敛至共享包或 stdlib> |
        | Bucket C（疑似历史外部面） | <path> | <外部调用不确定> | <黄区业务人话确认前不动> |

        ## 删除副作用与调用方迁移记录
        - <原有行为 -> 现在行为与全部迁移调用点>
        """,
    ),
    "ops": (
        "",
        """\
        ## 运行面与部署拓扑
        - **容器/构建宿主约束**：<本机 Kiri / 远端 SSH `.60` Rust / SSH tunnel 远端 PG>
        - **涉及脚本与配置**：<精确路径>

        ## 变更与零停机迁移步骤（Expand-Migrate-Contract）
        1. **Expand**：<兼容新增结构>
        2. **Migrate**：<回填与双写验证>
        3. **Contract**：<确认无旧流量后清理>

        ## 健康检查、三方载荷一致与回滚预案
        - **健康检查与 4 层守护验证**：<进程 + DB quick_check + 真实业务 IO + 端可达性>
        - **回滚触发条件与回滚命令**：<具体命令与恢复验证>
        """,
    ),
    "test": (
        (
            "- 执行引擎：`arc verify`（原始日志与快照保存在 `.arc/artifacts/` 与 `.arc/arc.db`）\n"
            "- 测试基线：`arc testenv status --repo .`（复用已登记账号与非空 TursoDB 种子，禁 0 字节库）"
        ),
        """\
        ## 业务流与验证矩阵
        | 流编号 | 核心实体 | 覆盖轨道 (`ALLOW` / `REJECT` / `HARD_BLOCK` / `ASYNC` / `RACE`) | Story / 测试入口 | 状态 |
        |---|---|---|---|---|
        | FLOW-001 | `<entity>` | `<tracks>` | `<path/to/story.yaml>` | `[ ]` |
        """,
    ),
    "sec": (
        "",
        """\
        ## 资产边界、鉴权与多租户隔离模型
        - **高危资产与入口**：<AuthN/AuthZ/IDOR/Webhook/SSRF/资金/LLM 成本入口及 file:line>

        ## 分域威胁与反证门禁（`sec-authz` / `money-cas` / `finops-bounds` / `destructive-ddl`）
        | 分域 | 风险点 (`file:line`) | 攻击/失控路径 | 业务与成本后果 | 修复与防复发门禁 |
        |---|---|---|---|---|
        | <分域> | <file:line> | <复现步骤> | <后果> | <修复方案> |
        """,
    ),
    "bug": (
        "",
        """\
        ## 故障现象与复现证据
        - **影响面与业务症状**：<真实报错与受影响用户/端>
        - **最小失败复现（`gate.sh red`）**：<精确复现命令与失败输出>

        ## 根因定位与同类扫雷（Scope Blast）
        - **根因位置**：<精确 `file:line` 与违反的不变量>
        - **同类扫雷结果**：checked N / fixed M / left K（列明细路径）

        ## 修复方案与属性测试沉淀
        - **根因修复**：<原有行为 -> 修复后行为与涉及文件>
        - **防复发属性测试**：<seed-pinned property test 文件与断言不变量>
        """,
    ),
    "adr": (
        "- 状态：已采纳",
        """\
        ## 背景与约束
        <触发本次决策或复盘的事实证据>

        ## 决策与取舍
        <选定方案、备选方案及放弃理由>

        ## 后续门禁与回滚条件
        <防复发自动化门禁或退出触发条件>
        """,
    ),
    "ref": (
        "- 来源与可信度：<官方文档链接 / 协议版本 / 会议日期>",
        """\
        ## 核心规格与约束摘要
        - <对本仓库工程落地有直接约束的关键参数、协议字段或外部限制>

        ## 仓内关联文档
        - <相关需求/设计/接口文档的相对链接>
        """,
    ),
}


def build_template(kind: str, title: str, domain: str, repo: Path) -> str:
    if kind == "closure":
        return _build_closure_yaml(title, domain)
    if kind in ("quint", "tla", "z3"):
        return _build_formal_spec(kind, title, domain)
    today = dt.date.today().isoformat()
    head = current_head_short(repo)
    extra, body = MARKDOWN_TEMPLATES[kind]
    return _doc_header(title, today, head, extra) + textwrap.dedent(body)


def build_task_tree_entry(title: str, today: str, head: str) -> str:
    return textwrap.dedent(
        f"""\
        # {title}

        本文是本次跨会话执行战役的唯一总入口，采用**高低模型异构分工**四层任务树。

        ## 高低模型分工与执行规程

        1. **高级模型（规划与终验层）**：负责编写并维护 `00-前置约束.md`、拆分业务任务组/分端工作包与零脑补叶子任务卡，派单前必须通过 `docs_scaffold.py check --repo . --strict-cards`，并在低模型回交 `[?]` 后执行 `arc-verify` 与新会话 `arc-audit(accept)` 裁决 `[?] -> [x]`。
        2. **低智力执行模型（如 Grok Build，按卡施工层）**：每次仅打开指派的 1 张叶子任务卡与 [00-前置约束.md](00-前置约束.md)；先跑卡内 `<Context-Queries>` 与 `gate.sh start --delivery-ceiling edit_only`，严格按 `Step 1..N` 施工清单落地并通过 `gate.sh check`。
        3. **状态权限硬边界**：执行模型最多将叶子卡与 [进度跟踪表.md](进度跟踪表.md) 同步更新为 `[?]` 并执行 `arc-wave handoff --scope @.arc/scope-<id>.txt`；严禁自标 `[x]`、严禁修改 `--frozen` 契约或扩大 `write_scope`；遇代码事实不符或连续 2～3 次修复不过立即熔断标 `[!]` 回交。

        ## 关键导航与上游事实源

        - **前置约束与红线**：[00-前置约束.md](00-前置约束.md)
        - **中央叶子进度表**：[进度跟踪表.md](进度跟踪表.md)
        - **上游需求（PRD）**：<相对链接至 ../../00-产品需求/NN-需求.md>
        - **上游系统设计**：<相对链接至 ../../01-系统设计/NN-设计.md>
        - **共享接口契约**：<相对链接至 ../../02-API记录/NN-接口.md>
        - **基线信息**：`HEAD {head}` | 调研日期 `{today}`

        ## 任务组索引

        | 编号 | 业务任务组 | 说明与跨端边界 |
        |---|---|---|
        """
    )


def build_task_preconstraints(title: str, today: str, head: str) -> str:
    return textwrap.dedent(
        f"""\
        # {title} — 前置约束与红线

        - 调研日期：`{today}` | 代码基线：`HEAD {head}`

        ## 1. 四项意图锁定（`contract.md` §0）
        - **目标**：<本次战役要交付的可验证业务能力，附用户原话或 PRD 章节>
        - **允许变化**：<明确允许改动的子系统/目录/契约范围>
        - **必须保留**：<既有活业务、数据库存量、测试断言、配置、WIP 与多端对称逻辑>
        - **验收**：<高级模型独立 `arc-verify` + 新会话 `arc-audit(accept)` 的可执行验收口径>

        ## 2. 明确不做与红线禁区（Hold / P4 / 只读）
        1. <原样复制用户提出的 Hold / P4 / 明确不做 / 只读 / 禁止重启项>
        2. 禁止低智力执行模型顺手重构无关代码、新增未规划依赖或修改冻结契约。

        ## 3. 目标运行面、分支与宿主环境硬边界
        - **目标分支与运行面**：<分支名 / 环境 / 多端对称面（如 V1/V2、用户端/管理端）>
        - **本机环境铁律**：容器只用 Kiri；Rust 禁 Mac 本机编译（一律 SSH `.60`）；JS/Web 一律 `vp` + `bun`；PG 只经 SSH tunnel 连远端；TursoDB 统一 `.arc/arc.db`。

        ## 4. 冻结契约（`--frozen`）与 TursoDB 测试基线（`arc testenv`）
        - **Wave 0 冻结契约**：<openapi.yaml / *.proto / migrations/*.sql 路径，施工波次只读保护>
        - **已登记测试基线**：<`arc testenv status` 环境 ID、角色账号 ID 与非空种子实体 ID>

        ## 5. 难度（D1–D4）与跨端依赖评估
        | 业务目标 | 核心难点与代码证据 | 拆分决定（BE / FE / INT） | 上游就绪条件 |
        |---|---|---|---|
        | <业务目标> | <具体模块/状态/并发难点与 file:line> | <按端拆细至 1–4 文件/叶> | <契约或前置叶 ID> |

        ## 6. 完成定义与高低模型状态权限
        - `` `[ ]` `` 已规划未开始 | `` `[/]` `` 执行中 | `` `[?]` `` **执行模型上限**：代码与本地 `gate.sh check` PASS，待高级模型独立验证与真机验收 | `` `[x]` `` **仅高级模型可标**：`arc-verify` + `arc-audit(accept)` 实跑通过 | `` `[!]` `` 触发熔断阻塞（写明阻塞项与负责人） | `` `[-]` `` 已取消。
        - 叶子卡顶部 `状态：` 与 [进度跟踪表.md](进度跟踪表.md) 必须在同一次修改中同步。

        ## 7. 低智力模型熔断回交条件（触发即停，严禁自行发挥）
        1. 实际代码符号、表结构或接口字段与叶子卡描述不符；
        2. 完成目标需要修改 `write_scope` 之外或 `--frozen` 保护的文件；
        3. 同一错误连续 **2～3 次**修复后测试或门禁仍失败。
        触发任一条即刻停止猜测性修改，将当前叶子卡与 `进度跟踪表.md` 标为 `[!]`，记录精确命令与报错行号，执行 `arc-wave handoff` 交回高级模型重新裁决。
        """
    )


def build_task_tracker(title: str) -> str:
    return textwrap.dedent(
        f"""\
        # {title} — 进度跟踪表

        > 状态图例：`[ ]` 未开始 | `[/]` 施工中 | `[?]` 施工与本地 `gate.sh` 通过（**低模型状态上限，多 Worktree 并行时仅改各自叶卡，由 `arc-wave worktree merge` 汇总回写本表**） | `[x]` **仅高级模型终验循环 0 错通过后可标** | `[!]` 熔断阻塞回交 | `[-]` 已取消。

        | 状态 | 编号 | 波次与模式 | 所属端 | 优先级 | 难度 | 子任务卡 | write_scope | 前置依赖与就绪条件 | 验收命令与交接证据 |
        |---|---|---|---|---|---|---|---|---|---|
        """
    )


def build_group_readme(group_code: str, group_title: str) -> str:
    return textwrap.dedent(
        f"""\
        # {group_code} {group_title}

        上级：[战役总入口](../../README.md) | [前置约束](../../00-前置约束.md) | [进度跟踪表](../../进度跟踪表.md)

        ## 业务目标与范围
        <说明本业务任务组交付的端到端业务闭环，以及明确不在本组范围的相邻模块>

        ## 跨端共享契约锚点
        - <共享 `docs/02-API记录/NN-xxx.md` 具体章节与冻结 `openapi.yaml` / `.closure.yaml` 路径>

        ## 工作包索引

        | 编号 | 工作包 | 职责与交付边界 | 并行/依赖条件 |
        |---|---|---|---|

        ## 拆分理由与整组验收标准
        1. 后端与前端严格分包分卡，共享同一契约；单叶聚焦单一可验证不变量（`1–4` 个内聚文件），同波次叶卡 `write_scope` 零重叠。
        2. 高级模型汇总所有子叶 `[?]` 后执行跨端真机验收，全部达标方可升 `[x]`。
        """
    )


def build_package_readme(
    group_code: str, group_title: str, end_slug: str, end_tag: str
) -> str:
    return textwrap.dedent(
        f"""\
        # {group_code}-{end_tag} 工作包（{end_slug}）

        上级：[{group_code} {group_title}](../README.md) | [进度跟踪表](../../../进度跟踪表.md)

        ## 交付边界
        - **本端负责**：<允许改动的目录、核心行为与验证面>
        - **不由本端实现**：<另一端实现、无关重构与冻结契约>

        ## 难度与拆分理由
        - <说明核心复杂度证据（`file:line`）及为何按当前叶子边界拆分>

        ## 共享契约与依赖
        - <接口契约章节链接及上游就绪条件>

        ## 子任务索引

        | 编号 | 波次 | 优先级 | 难度 | 子任务卡 | write_scope | 前置依赖 |
        |---|---|---|---|---|---|---|
        """
    )


def build_leaf_card(
    leaf_id: str,
    title: str,
    group_code: str,
    end_slug: str,
    end_tag: str,
    priority: str,
    difficulty: str,
    wave: str,
    mode: str,
    scope_csv: str,
    depends: str,
    frozen_csv: str,
    arc_task_id: str,
) -> str:
    scope_items = [s.strip() for s in scope_csv.split(",") if s.strip()]
    scope_display = (
        ", ".join(f"`{p}`" for p in scope_items)
        if scope_items
        else "<精确文件路径1, 精确文件路径2（严禁通配 *）>"
    )
    scope_heredoc_lines = "\n".join(scope_items) if scope_items else "<path/to/file>"
    scope_file = f".arc/scope-{arc_task_id}.txt"
    frozen_items = [s.strip() for s in frozen_csv.split(",") if s.strip()]
    frozen_display = ", ".join(f"`{p}`" for p in frozen_items) if frozen_items else "无"
    frozen_flag = (
        " " + " ".join(f"--frozen {p}" for p in frozen_items) if frozen_items else ""
    )
    dep_display = depends.strip() or "无"
    mode_label = (
        "PARALLEL-WT（独立 Worktree 并行）"
        if mode == "parallel"
        else "SERIAL（串行执行）"
    )
    tracker_sync_note = (
        "并行 Worktree 内仅将本卡顶部改为 `[?]`，禁止修改共享 `进度跟踪表.md`（由 `arc-wave worktree merge` 合入集成分支后统一零冲突同步）"
        if mode == "parallel"
        else "同步本卡顶部与 `进度跟踪表.md` 状态为 `[?]`（待高级模型终验）"
    )
    return (
        f"# {leaf_id} {title}\n\n"
        "状态：`[ ]`\n\n"
        "| 属性 | 内容 |\n"
        "|---|---|\n"
        f"| 上级工作包 | [{group_code}-{end_tag} 工作包（{end_slug}）](README.md) |\n"
        "| 战役约束与总表 | [00-前置约束.md](../../../00-前置约束.md) / [进度跟踪表.md](../../../进度跟踪表.md) |\n"
        f"| 所属端 / 执行波次 | `{end_slug}` / `{wave}`（{mode_label}） |\n"
        f"| 账本任务 ID（`.arc/arc.db`） | `{arc_task_id}` |\n"
        "| 模型分工 | 规划与终验：高级模型 \\| 按卡施工：Grok 等低智力模型（状态上限 `[?]`） |\n"
        f"| 优先级 / 难度 | `{priority}` / `{difficulty}`（证据：<精确 file:line 复杂度依据>） |\n"
        "| 目标环境与对称面 | <分支 / 构建宿主 / 多端对称面说明> |\n"
        f"| 前置依赖与就绪条件 | {dep_display} |\n"
        "| 下游影响 | <消费本产物的下游叶子 ID 或无> |\n"
        f"| 唯一允许写入 `write_scope` | {scope_display} |\n"
        f"| 冻结只读契约 `--frozen` | {frozen_display} |\n\n"
        "## 1. 四项意图、行为差异与保留边界\n\n"
        "- **目标**：<一句话独立可验证结果，引用 PRD 或设计章节>\n"
        "- **原有行为 -> 目标行为**：<精确说明改动前后的接口/函数/UI 状态变化>\n"
        "- **必须保留的不变量与既有测试**：<点名不得破坏的既有逻辑、数据列与测试断言>\n"
        "- **删除/收敛副作用**：<无删除（禁止擅自删文件或旧接口）；或精确列出 `--allow-delete` 路径与调用方迁移>\n\n"
        "## 2. 开工门禁冻结命令（执行模型首步必跑）\n\n"
        "```bash\n"
        "arc-wave status\n"
        f'if [ -f .arc/arc.db ]; then arc task ensure --id {arc_task_id} --title "{leaf_id} {title}"; fi\n'
        f"cat <<'EOF' > {scope_file}\n"
        f"{scope_heredoc_lines}\n"
        "EOF\n"
        "bash ~/.agents/skills/arc-code/scripts/gate.sh start \\\n"
        f"  --task {arc_task_id} \\\n"
        f"  --scope {scope_file} \\\n"
        "  --require-check tests \\\n"
        "  --delivery-ceiling edit_only\n"
        "```\n\n"
        "## 3. 预验证上下文检索（`<Context-Queries>`）\n\n"
        "> 高级模型派单前必须实跑并确认有命中，严禁保留占位符；执行模型开工先原样执行以下查询，再读取编辑文件。\n\n"
        "<Context-Queries>\n\n"
        "```bash\n"
        "arc idx skeleton <已确认文件路径> --format ai-md\n"
        "arc idx symbol <symbol> --exact --format ai-md\n"
        "```\n\n"
        "</Context-Queries>\n\n"
        "## 4. 接口、数据结构、样本对齐与既有复用锚点\n\n"
        "- **权威契约章节**：<链接至 `docs/02-API记录/` 或 `.closure.yaml` 具体章节；无接口则写明原因>\n"
        "- **精确签名与数据约束**：<函数/类型/DTO 签名、错误码、SQL `WHERE status = ?` CAS 谓词或 UI 组件 Props>\n"
        "- **同风格基准样本对齐（Sample Anchor）**：<点名 1~2 个仓内真实参考文件及 `file:line`，对齐其错误捕获/返回结构、事务 CAS、注释头或 UI 布局>\n"
        "- **必须复用的仓内既有实现**：<通过 `arc idx` 定位的既有 helper / 组件及 `file:line`，禁止重复造轮子>\n\n"
        "## 5. 逐步施工清单（Step-by-Step Blueprint — 按序执行，禁止跳步或自行发挥）\n\n"
        "- [ ] Step 1：<目标文件 `path/to/file:Lxx-Lyy` + 符号名：具体改动动作、输入校验与核心分支，以及不要改什么>\n"
        "- [ ] Step 2：<边界与异常分支：空输入、越权 `401/403`、并发冲突 `409`、幂等重放或 UI 空态/加载态/错态处理>\n"
        "- [ ] Step 3：<受影响调用点同步与测试补齐：精确点名要更新的调用方与新增单测函数名>\n\n"
        "## 6. 严禁事项与低模型熔断回交红线\n\n"
        "- **不要做**：\n"
        "  1. 严禁修改 `write_scope` 之外或 `--frozen` 冻结契约文件，严禁擅改未在 `Step 1..N` 授权的上下游函数入参签名与返回值格式；\n"
        "  2. 严禁使用 `// 其余代码不变`、`// ...existing code...`、`/* 省略 */` 截断省略任何代码，严禁添加兼容垫片、吞错 `catch {}`、前端乐观假状态、裸 DTO/探针文案或改弱既有断言；\n"
        "  3. 严禁在本卡内越权提交 `git commit`、`git push` 或将状态自标为 `[x]`。\n"
        "- **熔断回交条件（触发即停）**：若实际代码符号/表结构与本卡描述不符、需要修改范围外文件、或同一故障连续 **2～3 次**修复后测试/门禁仍失败，**立即停止猜测性修改**，将本卡顶部标为 `[!]`（串行模式同步更新 `进度跟踪表.md`），记录精确命令与报错行号，立即执行下方 `arc-wave handoff` 交回高级模型。\n\n"
        "## 7. 必跑测试、门禁校验与交接指令（执行模型止步于 `[?]`）\n\n"
        "- **必补测试清单**：\n"
        "  1. 正常主路径用例：<测试文件与测试函数名及断言>\n"
        "  2. 异常/鉴权/边界用例：<无效输入、越权或并发冲突断言>\n"
        "- **执行校验与回交命令（复用同一份 `@scope` 范围文件）**：\n\n"
        "```bash\n"
        "# 1) 运行本卡专属测试\n"
        "<exact test cmd>\n\n"
        "# 2) 运行硬门禁校验\n"
        f"bash ~/.agents/skills/arc-code/scripts/gate.sh check --task {arc_task_id}{frozen_flag}\n\n"
        f"# 3) {tracker_sync_note}\n"
        "arc update --changed-only\n"
        "arc index flush --repo .\n"
        f"arc-wave handoff --task {arc_task_id} --agent grok --scope @{scope_file} \\\n"
        f'  --note "Leaf {leaf_id} 施工完成，本地单测与 gate.sh PASS，状态已标 [?]，待合并集成分支后由高级模型整体审计与循环验收"\n'
        "```\n"
    )


def resolve_task_dir(repo: Path, task_ref: str) -> Path:
    task_root = repo / "docs" / "03-执行任务"
    if not task_root.is_dir():
        raise ValueError("docs/03-执行任务 directory does not exist")
    exact = task_root / task_ref
    if exact.is_dir():
        return exact
    matches = sorted(
        d
        for d in task_root.iterdir()
        if d.is_dir()
        and not d.name.startswith(".")
        and d.name != "00-任务索引"
        and (d.name == task_ref or d.name.startswith(f"{task_ref}-"))
    )
    if len(matches) == 1:
        return matches[0]
    if len(matches) > 1:
        names = ", ".join(m.name for m in matches)
        raise ValueError(f"ambiguous --task '{task_ref}', matches: {names}")
    raise ValueError(f"task directory '{task_ref}' not found under docs/03-执行任务/")


def cmd_bootstrap(args: argparse.Namespace) -> int:
    repo = resolve_repo_root(args.repo)
    docs_root = repo / "docs"
    docs_root.mkdir(parents=True, exist_ok=True)
    created_dirs: list[str] = []
    created_readmes: list[str] = []

    for cat_dirname, cat_heading, cat_desc in ORDERED_CATEGORY_SPECS:
        cat_dir = docs_root / cat_dirname
        if not cat_dir.exists():
            cat_dir.mkdir(parents=True, exist_ok=True)
            created_dirs.append(str(cat_dir.relative_to(repo)))
        readme = cat_dir / "README.md"
        if not readme.exists():
            atomic_write(readme, build_category_readme(cat_heading, cat_desc))
            created_readmes.append(str(readme.relative_to(repo)))
        ensure_index_entry(
            docs_root / "README.md",
            "项目文档索引",
            cat_dirname,
            f"{cat_dirname}/README.md",
            cat_desc,
        )

    flow_readme = ensure_business_flow_dir(docs_root / "07-测试质量")

    result = {
        "ok": True,
        "repo": str(repo),
        "categories": len(ORDERED_CATEGORY_SPECS),
        "created_dirs": created_dirs,
        "created_readmes": created_readmes,
        "sub_indexes": [str(flow_readme.relative_to(repo))],
    }
    if args.json:
        print(json.dumps(result, ensure_ascii=False, indent=2))
    else:
        print(
            f"BOOTSTRAPPED: {len(ORDERED_CATEGORY_SPECS)} categories under docs/ "
            f"(new dirs={len(created_dirs)}, new READMEs={len(created_readmes)})."
        )
    return 0


def cmd_init(args: argparse.Namespace) -> int:
    repo = resolve_repo_root(args.repo)
    docs_root = repo / "docs"
    cat_dirname, cat_heading = CATEGORIES[args.kind]
    cat_desc = CATEGORY_DESC_BY_DIR.get(cat_dirname, cat_heading)
    safe_title = sanitize_filename(args.title)
    domain_slug = sanitize_slug(
        args.domain or args.title,
        allow_default=(args.kind not in ("closure", "quint", "tla", "z3")),
    )

    if args.kind == "task" and args.layout == "tree":
        cat_dir = docs_root / cat_dirname
        nn = next_number(cat_dir)
        task_dir = cat_dir / f"{nn}-{safe_title}"
        if task_dir.exists():
            print(f"EXISTS: {task_dir.relative_to(repo)} (kept intact)")
            return 0
        today = dt.date.today().isoformat()
        head = current_head_short(repo)
        atomic_write(
            task_dir / "README.md", build_task_tree_entry(args.title, today, head)
        )
        atomic_write(
            task_dir / "00-前置约束.md",
            build_task_preconstraints(args.title, today, head),
        )
        atomic_write(task_dir / "进度跟踪表.md", build_task_tracker(args.title))
        summary = (
            args.summary
            or f"四层精细化执行任务树（[进度跟踪表]({task_dir.name}/进度跟踪表.md)）"
        )
        ensure_index_entry(
            cat_dir / "README.md",
            cat_heading,
            f"{nn} {args.title}",
            f"{task_dir.name}/README.md",
            summary,
            header_desc=cat_desc,
        )
        ensure_index_entry(
            docs_root / "README.md",
            "项目文档索引",
            cat_dirname,
            f"{cat_dirname}/README.md",
            cat_desc,
        )
        print(f"CREATED: {task_dir.relative_to(repo)}/")
        print(f"INDEXED: {(cat_dir / 'README.md').relative_to(repo)}")
        return 0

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
    elif args.kind in ("quint", "tla", "z3"):
        ext_map = {"quint": "qnt", "tla": "tla", "z3": "smt2"}
        ext = ext_map[args.kind]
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

    atomic_write(target, build_template(args.kind, args.title, domain_slug, repo))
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
                header_desc=cat_desc,
            )
    ensure_index_entry(
        cat_dir / "README.md",
        cat_heading,
        link_label,
        target.name,
        args.summary or "",
        header_desc=cat_desc if rel_cat == cat_dirname else "",
    )
    ensure_index_entry(
        docs_root / "README.md",
        "项目文档索引",
        cat_dirname if rel_cat == cat_dirname else rel_cat,
        f"{rel_cat}/README.md",
        cat_desc if rel_cat == cat_dirname else cat_heading,
    )
    print(f"CREATED: {target.relative_to(repo)}")
    print(f"INDEXED: {(cat_dir / 'README.md').relative_to(repo)}")
    return 0


def cmd_add_leaf(args: argparse.Namespace) -> int:
    repo = resolve_repo_root(args.repo)
    task_dir = resolve_task_dir(repo, args.task)
    safe_group = sanitize_filename(args.group)
    gm = GROUP_NAME_RE.match(safe_group)
    if not gm:
        raise ValueError(
            f"--group '{args.group}' must start with 'TNN-' (e.g. T01-订单创建)"
        )
    group_code, group_title = gm.group(1), gm.group(2)

    leaf_id = args.leaf_id.strip().upper()
    lm = LEAF_ID_RE.match(leaf_id)
    if not lm:
        raise ValueError(
            f"--leaf-id '{args.leaf_id}' must match TNN-TAG-MM (e.g. T01-BE-01)"
        )
    if lm.group(1) != group_code:
        raise ValueError(
            f"--leaf-id prefix '{lm.group(1)}' does not match --group prefix '{group_code}'"
        )

    end_slug, end_tag = normalize_end(args.end)
    safe_title = sanitize_filename(args.title)

    nn_m = NUM_PREFIX_RE.match(task_dir.name)
    nn_prefix = nn_m.group(1) if nn_m else sanitize_slug(task_dir.name)
    arc_task_id = (args.arc_task_id or f"TASK-{nn_prefix}-{leaf_id}").strip()
    if not ARC_TASK_ID_RE.match(arc_task_id):
        raise ValueError(
            f"--arc-task-id '{arc_task_id}' must match 1..128 ASCII [A-Za-z0-9_-] for arc task ensure"
        )

    group_dir = task_dir / "tasks" / safe_group
    group_readme = group_dir / "README.md"
    if not group_readme.exists():
        atomic_write(group_readme, build_group_readme(group_code, group_title))
    task_readme = task_dir / "README.md"
    if task_readme.is_file():
        append_table_row_idempotent(
            task_readme,
            f"(tasks/{safe_group}/README.md)",
            f"| {group_code} | [{group_title}](tasks/{safe_group}/README.md) | 按端分包、一叶一卡验收 |",
            fallback_section="## 任务组索引",
        )

    pkg_dir = group_dir / end_slug
    pkg_readme = pkg_dir / "README.md"
    if not pkg_readme.exists():
        atomic_write(
            pkg_readme, build_package_readme(group_code, group_title, end_slug, end_tag)
        )
    append_table_row_idempotent(
        group_readme,
        f"({end_slug}/README.md)",
        f"| {group_code}-{end_tag} | [{end_slug}]({end_slug}/README.md) | 本端独立实现与验证 | 共享同一契约，按波次并行或串行 |",
        fallback_section="## 工作包索引",
    )

    leaf_path = pkg_dir / f"{leaf_id}-{safe_title}.md"
    if leaf_path.exists():
        print(f"EXISTS: {leaf_path.relative_to(repo)} (kept intact)")
        return 0

    exec_mode = args.mode or ("serial" if args.wave.upper() == "W0" else "parallel")
    wave_badge = (
        f"{args.wave} ({'PARALLEL-WT' if exec_mode == 'parallel' else 'SERIAL'})"
    )

    atomic_write(
        leaf_path,
        build_leaf_card(
            leaf_id=leaf_id,
            title=args.title,
            group_code=group_code,
            end_slug=end_slug,
            end_tag=end_tag,
            priority=args.priority,
            difficulty=args.difficulty,
            wave=args.wave,
            mode=exec_mode,
            scope_csv=args.scope or "",
            depends=args.depends or "无",
            frozen_csv=args.frozen or "",
            arc_task_id=arc_task_id,
        ),
    )

    scope_disp = args.scope.strip() if args.scope else "<待填 write_scope>"
    depends_disp = args.depends.strip() if args.depends else "无"
    append_table_row_idempotent(
        pkg_readme,
        f"({leaf_path.name})",
        f"| {leaf_id} | {wave_badge} | {args.priority} | {args.difficulty} | [{args.title}]({leaf_path.name}) | `{scope_disp}` | {depends_disp} |",
        fallback_section="## 子任务索引",
    )

    tracker_path = task_dir / "进度跟踪表.md"
    if not tracker_path.exists():
        atomic_write(tracker_path, build_task_tracker(task_dir.name))
    rel_from_task = leaf_path.relative_to(task_dir).as_posix()
    append_table_row_idempotent(
        tracker_path,
        f"({rel_from_task})",
        f"| `[ ]` | {leaf_id} | {wave_badge} | {end_slug} | {args.priority} | {args.difficulty} | [{args.title}]({rel_from_task}) | `{scope_disp}` | {depends_disp} | `gate.sh check` + `arc-wave worktree merge` |",
    )

    print(f"CREATED: {leaf_path.relative_to(repo)}")
    print(f"TRACKED: {tracker_path.relative_to(repo)}")
    return 0


def extract_markdown_links(md_path: Path) -> list[tuple[int, str]]:
    links: list[tuple[int, str]] = []
    in_fence = False
    for lineno, line in enumerate(
        md_path.read_text(encoding="utf-8", errors="replace").splitlines(), 1
    ):
        stripped = line.lstrip()
        if stripped.startswith(("```", "~~~")):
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


def parse_leaf_wave_and_scope(text: str) -> tuple[str, list[str]]:
    wave = ""
    scope_paths: list[str] = []
    for line in text.splitlines():
        if "|" not in line:
            continue
        cells = [c.strip() for c in line.strip().strip("|").split("|")]
        if len(cells) < 2:
            continue
        key, val = cells[0], cells[1]
        if "执行波次" in key or "波次" in key:
            m = re.search(r"\b(W\d+[A-Za-z0-9_-]*)\b", val)
            if m:
                wave = m.group(1)
        if "write_scope" in key:
            cleaned = val.replace("`", "")
            scope_paths = [
                p.strip().lstrip("./")
                for p in cleaned.split(",")
                if p.strip() and p.strip() not in ("*", "**", "无", "-")
            ]
    return wave, scope_paths


def validate_strict_leaf_card(
    leaf_path: Path, repo: Path
) -> tuple[list[str], str, list[str]]:
    errs: list[str] = []
    rel = leaf_path.relative_to(repo).as_posix()
    text = leaf_path.read_text(encoding="utf-8", errors="replace")

    for lineno, line in enumerate(text.splitlines(), 1):
        m_ph = PLACEHOLDER_ANGLE_RE.search(line)
        if m_ph:
            errs.append(f"{rel}:{lineno}: unfilled placeholder '{m_ph.group(0)}'")
        m_pending = STANDALONE_PENDING_RE.search(line)
        if m_pending:
            errs.append(f"{rel}:{lineno}: forbidden placeholder '{m_pending.group(0)}'")

    cq_match = CONTEXT_QUERIES_RE.search(text)
    if not cq_match or "arc idx " not in cq_match.group(1):
        errs.append(f"{rel}: missing verified <Context-Queries> block with 'arc idx '")

    wave, scope_paths = parse_leaf_wave_and_scope(text)
    if not scope_paths:
        errs.append(f"{rel}: write_scope must declare concrete paths (no bare '*')")

    if "gate.sh start" not in text:
        errs.append(f"{rel}: missing 'gate.sh start' command")
    if "gate.sh check" not in text:
        errs.append(f"{rel}: missing 'gate.sh check' command")
    if "arc-wave handoff" not in text:
        errs.append(f"{rel}: missing 'arc-wave handoff' command")

    steps = STEP_ITEM_RE.findall(text)
    if len(steps) < 2:
        errs.append(
            f"{rel}: step-by-step blueprint requires at least 2 concrete 'Step N' items (found {len(steps)})"
        )

    if "熔断" not in text and "[!]" not in text:
        errs.append(f"{rel}: missing circuit-breaker / '[!]' escalation rule")

    return errs, wave, scope_paths


def check_task_tree(
    task_dir: Path, repo: Path, strict_cards: bool, errors: list[str]
) -> int:
    checked_leaves = 0
    rel_task = task_dir.relative_to(repo).as_posix()
    tracker = task_dir / "进度跟踪表.md"
    if not tracker.is_file():
        return 0
    if not (task_dir / "README.md").is_file():
        errors.append(f"{rel_task}: task tree missing README.md")
    if not (task_dir / "00-前置约束.md").is_file():
        errors.append(f"{rel_task}: task tree missing 00-前置约束.md")

    tracker_lines = tracker.read_text(encoding="utf-8", errors="replace").splitlines()
    tasks_root = task_dir / "tasks"
    if not tasks_root.is_dir():
        return 0

    wave_scope_owners: dict[str, dict[str, str]] = {}

    for leaf in sorted(tasks_root.rglob("*.md")):
        rel_parts = leaf.relative_to(tasks_root).parts
        if any(
            p.startswith(".") or p in SKIP_CHECK_DIRS or p == "evidence"
            for p in rel_parts
        ):
            continue
        lm = LEAF_FILE_RE.match(leaf.name)
        if not lm:
            continue
        leaf_id = lm.group(1)
        checked_leaves += 1
        rel_from_task = leaf.relative_to(task_dir).as_posix()
        rel_from_repo = leaf.relative_to(repo).as_posix()
        leaf_text = leaf.read_text(encoding="utf-8", errors="replace")
        sm = CARD_STATUS_RE.search(leaf_text)
        card_status = sm.group(1) if sm else None
        if not card_status:
            errors.append(f"{rel_from_repo}: missing top-level '状态：`[ ]`' marker")

        matching_rows = [ln for ln in tracker_lines if f"({rel_from_task})" in ln]
        if not matching_rows:
            errors.append(
                f"{rel_from_repo}: leaf card missing from {rel_task}/进度跟踪表.md"
            )
        elif card_status:
            row_cells = [
                c.strip() for c in matching_rows[0].strip().strip("|").split("|")
            ]
            row_status_m = TRACKER_STATUS_RE.search(row_cells[0]) if row_cells else None
            row_status = row_status_m.group(1) if row_status_m else None
            if row_status != card_status:
                errors.append(
                    f"{rel_from_repo}: status '{card_status}' disagrees with 进度跟踪表.md row '{row_status}'"
                )

        if strict_cards:
            card_errs, wave, scope_paths = validate_strict_leaf_card(leaf, repo)
            errors.extend(card_errs)
            # Enforce arc-wave pairwise-disjoint write_scope across active leaves in the same wave.
            if wave and card_status != "[-]":
                owners = wave_scope_owners.setdefault(wave, {})
                for p in scope_paths:
                    if p in owners and owners[p] != leaf_id:
                        errors.append(
                            f"{rel_task}: wave '{wave}' has overlapping write_scope '{p}' "
                            f"between {owners[p]} and {leaf_id} "
                            "(split waves or extract hub-wiring leaf per arc-wave plan)"
                        )
                    else:
                        owners[p] = leaf_id

    return checked_leaves


def check_docs(
    repo: Path, task_filter: str = "", strict_cards: bool = False
) -> dict[str, Any]:
    docs_root = repo / "docs"
    docs_root_resolved = docs_root.resolve()
    errors: list[str] = []
    checked_cats = 0
    checked_links = 0
    checked_leaves = 0

    if not docs_root.is_dir():
        return {
            "ok": True,
            "docs_present": False,
            "checked_categories": 0,
            "checked_links": 0,
            "checked_leaves": 0,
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
                    paired_formal = False
                    if child.is_file() and entry.name == "01-系统设计":
                        if child.name.endswith(".cfg"):
                            stem_prefix = child.name[: -len(".cfg")]
                            if f"{stem_prefix}.tla" in indexed_targets:
                                paired_formal = True
                        if not paired_formal:
                            for api_ext in (
                                ".api-closure.yaml",
                                ".api-closure.yml",
                                ".api-closure.json",
                            ):
                                if child.name.endswith(api_ext):
                                    stem_prefix = child.name[: -len(api_ext)]
                                    for formal_ext in (
                                        ".closure.yaml",
                                        ".closure.yml",
                                        ".qnt",
                                        ".tla",
                                        ".smt2",
                                    ):
                                        if (
                                            f"{stem_prefix}{formal_ext}"
                                            in indexed_targets
                                        ):
                                            paired_formal = True
                                            break
                                    break
                    is_indexed = (
                        child.name in indexed_targets
                        or paired_formal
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
            for md_file in sorted(entry.rglob("*.md")):
                rel_parts = md_file.relative_to(entry).parts
                if any(
                    p.startswith(".") or p in SKIP_CHECK_DIRS or p == "evidence"
                    for p in rel_parts
                ):
                    continue
                if md_file == readme:
                    continue
                for lineno, target in extract_markdown_links(md_file):
                    resolved = (md_file.parent / target).resolve()
                    try:
                        resolved.relative_to(docs_root_resolved)
                    except ValueError:
                        continue
                    checked_links += 1
                    if not resolved.exists():
                        rel_md = md_file.relative_to(repo).as_posix()
                        errors.append(
                            f"{rel_md}:{lineno}: broken intra-docs link '{target}'"
                        )
            if entry.name == "03-执行任务":
                task_dirs = [
                    c
                    for c in children
                    if c.is_dir()
                    and c.name != "00-任务索引"
                    and (c / "进度跟踪表.md").is_file()
                ]
                if task_filter:
                    task_dirs = [
                        d
                        for d in task_dirs
                        if d.name == task_filter or d.name.startswith(f"{task_filter}-")
                    ]
                    if not task_dirs:
                        errors.append(
                            f"docs/03-执行任务: --task '{task_filter}' matched no hierarchical task tree"
                        )
                for tdir in task_dirs:
                    checked_leaves += check_task_tree(tdir, repo, strict_cards, errors)
            for copied in entry.rglob("check_closure.py"):
                errors.append(
                    f"{copied.relative_to(repo)}: copied check_closure.py inside docs/ (run global script instead)"
                )

    return {
        "ok": not errors,
        "docs_present": True,
        "checked_categories": checked_cats,
        "checked_links": checked_links,
        "checked_leaves": checked_leaves,
        "errors": errors,
    }


def cmd_check(args: argparse.Namespace) -> int:
    repo = resolve_repo_root(args.repo)
    result = check_docs(
        repo, task_filter=args.task or "", strict_cards=bool(args.strict_cards)
    )
    if args.json:
        print(json.dumps(result, ensure_ascii=False, indent=2))
    elif result["ok"]:
        print(
            f"OK: validated {result['checked_categories']} docs categories, "
            f"{result['checked_links']} links, and {result['checked_leaves']} task leaf cards."
        )
    else:
        for err in result["errors"]:
            print(f"FAIL: {err}", file=sys.stderr)
    return 0 if result["ok"] else 1


def main() -> int:
    ap = argparse.ArgumentParser(
        description="Fine-grained 00-11 docs scaffolder, leaf-card builder, and checker for arc-plan."
    )
    sub = ap.add_subparsers(dest="cmd", required=True)

    p_boot = sub.add_parser(
        "bootstrap",
        help="Initialize complete 00-11 fine-grained docs/ category layout and 业务流/ index",
    )
    p_boot.add_argument("--repo", default=".", help="Repository root path")
    p_boot.add_argument("--json", action="store_true", help="Emit JSON output")

    p_init = sub.add_parser(
        "init",
        help="Create a standard doc or hierarchical task tree and update indexes",
    )
    p_init.add_argument("--repo", default=".", help="Repository root path")
    p_init.add_argument("--kind", required=True, choices=sorted(CATEGORIES))
    p_init.add_argument(
        "--title", required=True, help="Chinese or concise document title"
    )
    p_init.add_argument(
        "--domain", default="", help="ASCII domain slug (used for closure/quint/tla/z3)"
    )
    p_init.add_argument(
        "--summary", default="", help="Optional one-line README index description"
    )
    p_init.add_argument(
        "--layout",
        default="tree",
        choices=("tree", "single"),
        help="Layout for --kind task (default: tree 4-tier hierarchy)",
    )

    p_leaf = sub.add_parser(
        "add-leaf",
        help="Create a zero-inference leaf task card inside a 03-执行任务/NN-*/ tree and sync indexes",
    )
    p_leaf.add_argument("--repo", default=".", help="Repository root path")
    p_leaf.add_argument(
        "--task", required=True, help="Task folder name or NN prefix (e.g. 01)"
    )
    p_leaf.add_argument(
        "--group",
        required=True,
        help="Task group name with TNN- prefix (e.g. T01-订单)",
    )
    p_leaf.add_argument(
        "--end",
        required=True,
        help="Work package side (backend, frontend, integration, tooling, cli, data, ...)",
    )
    p_leaf.add_argument(
        "--leaf-id", required=True, help="Leaf ID (e.g. T01-BE-01, T01-FE-01)"
    )
    p_leaf.add_argument(
        "--title", required=True, help="Concrete verifiable leaf outcome title"
    )
    p_leaf.add_argument("--priority", default="P1", choices=("P0", "P1", "P2", "P3"))
    p_leaf.add_argument("--difficulty", default="D2", choices=("D1", "D2", "D3", "D4"))
    p_leaf.add_argument("--wave", default="W1", help="Execution wave label (e.g. W1)")
    p_leaf.add_argument(
        "--mode",
        default="",
        choices=("", "parallel", "serial"),
        help="Execution mode (default: serial for W0, parallel for W1+)",
    )
    p_leaf.add_argument("--scope", default="", help="Comma-separated write_scope paths")
    p_leaf.add_argument(
        "--depends", default="无", help="Upstream dependency & readiness"
    )
    p_leaf.add_argument(
        "--frozen", default="", help="Comma-separated frozen contract paths"
    )
    p_leaf.add_argument(
        "--arc-task-id",
        default="",
        help="Optional ASCII ID for .arc/arc.db arc task ensure (default: TASK-<NN>-<LEAF_ID>)",
    )

    p_chk = sub.add_parser(
        "check",
        help="Validate docs/ indexes, recursive links, task-tree status sync, and optional --strict-cards gate",
    )
    p_chk.add_argument("--repo", default=".", help="Repository root path")
    p_chk.add_argument(
        "--task", default="", help="Optional task prefix/folder filter in 03-执行任务"
    )
    p_chk.add_argument(
        "--strict-cards",
        action="store_true",
        help="Enforce zero-inference dispatch readiness & same-wave write_scope disjointness on leaf cards",
    )
    p_chk.add_argument("--json", action="store_true", help="Emit JSON output")

    ns = ap.parse_args()
    try:
        if ns.cmd == "bootstrap":
            return cmd_bootstrap(ns)
        if ns.cmd == "init":
            return cmd_init(ns)
        if ns.cmd == "add-leaf":
            return cmd_add_leaf(ns)
        return cmd_check(ns)
    except ValueError as exc:
        print(f"docs_scaffold: {exc}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
