package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

const primeUsageText = `Usage: arc prime [--repo DIR] [--format ai-md|json]
Alias: arc guide [--repo DIR] [--format ai-md|json]

One-shot AI agent bootstrap: prints live repository state (Git, code index health,
active .arc/arc.db tasks & testenv) plus the exact Arc mental model and positional
command ladder so any agent can use arc accurately on first contact.

Flags:
  --repo DIR             repository root or any directory inside it (default ".")
  --format ai-md|json    output format for agent consumption (default "ai-md")

Examples:
  arc prime --repo .
  arc prime --repo . --format json
`

// primeCommand 执行 arc prime / arc guide 一键自举诊断与 AI 命令心智注入
// 请求体
// args 子命令参数切片
// 响应体
// err 参数用法错误或目标仓库不存在错误
func primeCommand(args []string) error {
	// 1. 解析 --repo 与 --format 标志，遇到 -h/--help 打印自举说明并正常返回
	fs := flag.NewFlagSet("arc prime", flag.ContinueOnError)
	var errBuf bytes.Buffer
	fs.SetOutput(&errBuf)
	repoArg := fs.String("repo", ".", "repository root or any directory inside it")
	formatMode := fs.String("format", "ai-md", "output format: ai-md | json")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, _ = os.Stdout.WriteString(primeUsageText)
			return nil
		}
		msg := strings.TrimSpace(strings.SplitN(errBuf.String(), "\n", 2)[0])
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("%s\n\n%s", msg, strings.TrimSpace(primeUsageText))
	}
	if len(fs.Args()) > 0 {
		return fmt.Errorf("unexpected positional arguments %v\n\n%s", fs.Args(), strings.TrimSpace(primeUsageText))
	}
	switch *formatMode {
	case "ai-md", "json":
	default:
		return fmt.Errorf("unsupported --format %q (expected ai-md|json)\n\n%s", *formatMode, strings.TrimSpace(primeUsageText))
	}

	// 2. 解析仓库根目录并汇总 Git、代码索引与 .arc/arc.db 实时快照
	root, err := repositoryRoot(*repoArg)
	if err != nil {
		return err
	}
	snapshot, err := collectPrimeSnapshot(root)
	if err != nil {
		return err
	}

	// 3. 按请求格式输出紧凑 Markdown 作战卡或结构化 JSON
	if *formatMode == "json" {
		raw, encErr := encodePrimeJSON(snapshot)
		return emitRawJSON(raw, encErr)
	}
	_, err = os.Stdout.WriteString(renderPrimeMarkdown(snapshot))
	return err
}

// collectPrimeSnapshot 采集指定仓库的 Git 状态、代码索引健康度、Turso 状态账本与标准手册
// 请求体
// root 已规范化的仓库根目录路径
// 响应体
// resp 组装完成的自举快照结构
// err 状态库读取异常错误
func collectPrimeSnapshot(root string) (primeResponse, error) {
	// 1. 探测 Git 分支、短提交哈希与非 .arc 脏文件计数
	branch, headShort, dirtyCount := probePrimeGit(root)
	// 2. 探测代码索引引擎健康度与修复指令
	idxSummary := probePrimeIndex(root)
	// 3. 读取 .arc/arc.db 激活态、未完结任务列表与 testenv 统计
	ledgerSummary, err := probePrimeLedger(root)
	if err != nil {
		return primeResponse{}, err
	}
	return primeResponse{
		Version:    version,
		RepoRoot:   root,
		Branch:     branch,
		Head:       headShort,
		DirtyFiles: dirtyCount,
		Index:      idxSummary,
		Ledger:     ledgerSummary,
		Redlines:   defaultPrimeRedlines(),
		Playbook:   defaultPrimePlaybook(),
	}, nil
}

// probePrimeGit 探测目标目录的当前分支、短HEAD哈希及非 .arc 脏文件数量
// 请求体
// root 仓库根目录路径
// 响应体
// branch 当前分支名（游离或非Git时返回空或HEAD）
// headShort 12位短提交哈希
// dirty 非 .arc 未提交文件条数
func probePrimeGit(root string) (string, string, int) {
	// 1. 读取分支名与提交哈希，非 Git 仓库时静默返回空值
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	branch := ""
	if out, err := exec.CommandContext(ctx, "git", "-C", root, "rev-parse", "--abbrev-ref", "HEAD").Output(); err == nil {
		branch = strings.TrimSpace(string(out))
	}
	headShort := ""
	if fullHead, err := gitHead(root); err == nil {
		headShort = fullHead
		if len(headShort) > 12 {
			headShort = headShort[:12]
		}
	}
	// 2. 统计排除 .arc/ 内部账本后的真实工作区变更文件数
	dirty := 0
	if out, err := exec.CommandContext(ctx, "git", "-C", root, "status", "--porcelain=v1", "-uall").Output(); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			if len(line) < 4 {
				continue
			}
			rel := strings.TrimSpace(line[3:])
			if idx := strings.Index(rel, " -> "); idx >= 0 {
				rel = strings.TrimSpace(rel[idx+4:])
			}
			if rel == ".arc" || strings.HasPrefix(rel, ".arc/") {
				continue
			}
			dirty++
		}
	}
	return branch, headShort, dirty
}

// probePrimeIndex 调用私有代码索引引擎执行快速健康检查并生成下一步动作提示
// 请求体
// root 仓库根目录路径
// 响应体
// summary 代码索引健康度与修复建议摘要
func probePrimeIndex(root string) primeIndexSummary {
	// 1. 定位私有索引子引擎；不可用时给出明确安装指引
	binary, err := resolveBackend("arc-idx")
	if err != nil {
		return primeIndexSummary{
			Available:  false,
			Healthy:    false,
			IndexStale: true,
			NextAction: "bash scripts/install_arc.sh",
			Advice:     []string{"code-index engine missing from libexec/arc; run scripts/install_arc.sh"},
		}
	}
	// 2. 在5秒超时内运行 doctor --format json 解析索引状态
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "doctor", "--repo", root, "--format", "json")
	cmd.Env = append(os.Environ(), "ARC_IDX_NO_USAGE_LOG=1")
	out, runErr := cmd.Output()
	if runErr != nil && len(out) == 0 {
		return primeIndexSummary{
			Available:  true,
			Healthy:    false,
			IndexStale: true,
			NextAction: "arc idx index --repo . --quiet",
			Advice:     []string{"doctor probe failed; rebuild index via `arc idx index --repo . --quiet`"},
		}
	}
	var probe primeDoctorProbe
	if err := json.Unmarshal(out, &probe); err != nil {
		return primeIndexSummary{
			Available:  true,
			Healthy:    false,
			IndexStale: true,
			NextAction: "arc idx index --repo . --quiet",
		}
	}
	nextAction := ""
	if !probe.Healthy || probe.IndexStale || !probe.TagsPresent {
		nextAction = "arc idx index --repo . --quiet"
	}
	return primeIndexSummary{
		Available:   true,
		Healthy:     probe.Healthy,
		IndexStale:  probe.IndexStale,
		IndexAge:    probe.IndexAge,
		TagsPresent: probe.TagsPresent,
		NextAction:  nextAction,
		Advice:      probe.Advice,
	}
}

// probePrimeLedger 查询仓库 .arc/arc.db 激活状态、活跃任务与已登记测试环境摘要
// 请求体
// root 仓库根目录路径
// 响应体
// summary 统一状态账本摘要
// err 清单损坏或锁读取失败错误
func probePrimeLedger(root string) (primeLedgerSummary, error) {
	// 1. 检查 .arc/arc.json 激活清单，未初始化时返回只读未激活摘要而不隐式建库
	summary := primeLedgerSummary{
		Active:      false,
		Path:        arcDBName,
		ActiveTasks: []primeTaskSummary{},
	}
	m, err := readManifest(root)
	if err != nil || m == nil {
		return summary, err
	}
	summary.Active = true

	// 2. 在仓库锁内只读提取未完结任务、待刷索引事件数与 testenv 计数
	_ = withArcLock(root, func() error {
		db, oErr := openActiveArcDB(root)
		if oErr != nil {
			return oErr
		}
		defer func() { _ = closeArcDB(db) }()

		_ = db.QueryRow(
			"SELECT count(*) FROM arc_outbox o JOIN arc_events e ON o.event_id=e.id WHERE o.status='pending' AND e.aggregate IN ('file','change')",
		).Scan(&summary.PendingIndexEvents)
		_ = db.QueryRow("SELECT count(*) FROM arc_test_envs").Scan(&summary.TestEnvCount)
		_ = db.QueryRow("SELECT count(*) FROM arc_test_actors").Scan(&summary.TestActorCount)
		_ = db.QueryRow("SELECT count(*) FROM arc_seed_entities").Scan(&summary.SeedEntityCount)

		rows, qErr := db.Query(
			"SELECT id, title, status, version, updated FROM arc_tasks WHERE status != 'done' ORDER BY updated DESC LIMIT 5",
		)
		if qErr != nil {
			return nil
		}
		defer rows.Close()
		for rows.Next() {
			var item primeTaskSummary
			if sErr := rows.Scan(&item.ID, &item.Title, &item.Status, &item.Version, &item.Updated); sErr == nil {
				summary.ActiveTasks = append(summary.ActiveTasks, item)
			}
		}
		return nil
	})
	return summary, nil
}

// defaultPrimeRedlines 返回防止 AI 退化回盲猜路径或翻旧产物的核心纪律红线
// 请求体
// 无
// 响应体
// rules 核心反退化规则字符串列表
func defaultPrimeRedlines() []string {
	// 1. 定义跨所有 Agent 宿主通用的 4 条工具认知铁律
	return []string{
		"Positional queries only: pass <query> / [pattern] / <path...> / <name> as positional arguments (NEVER invent --query, --pattern, or --file flags); options always use --double-dash (--path, --repo, --format, --prod-only).",
		"Never guess file paths: run `arc idx files <keyword>` or `arc idx files --path <subdir>` to verify real paths before reading.",
		"Skeleton before full Read: run `arc idx skeleton <dir-or-file>` to get types, function signatures, imports & exact Lstart-Lend ranges (~80% token savings), then read only the target line slice once.",
		"Single Source of Truth: live state lives in Git + `.arc/arc.db` (`arc prime`, `arc db status`, `arc task show`, `arc testenv status`) + `docs/`. NEVER trawl `.arc/artifacts/` historical logs to guess current project state.",
	}
}

// defaultPrimePlaybook 返回按工程意图排列的 arc 三大子系统精确命令速查表
// 请求体
// 无
// 响应体
// guides 结构化命令指引切片
func defaultPrimePlaybook() []primeCommandGuide {
	// 1. 按“探路 -> 读骨架 -> 查定义/耦合/引用 -> 管状态账本 -> 跑验证门禁”顺序组织标准模板
	return []primeCommandGuide{
		{
			Step:    "1. Locate files",
			Intent:  "Find real file paths by substring/glob or scope to a subdirectory (prevents ENOENT path guessing)",
			Command: "arc idx files [pattern] [--path SUB] [--repo DIR] [--format plain|ai-md|json]",
			Example: "arc idx files southbound.html && arc idx files --path backend/nbms-db",
		},
		{
			Step:    "2. Read module skeleton",
			Intent:  "Extract public structs, traits, interfaces, functions, imports & line ranges WITHOUT function bodies",
			Command: "arc idx skeleton <path...> [--path SUB] [--all] [--format ai-md|json]",
			Example: "arc idx skeleton backend/nbms-db/src backend/src/database/connect.rs",
		},
		{
			Step:    "3. Jump to definition",
			Intent:  "Locate exact symbol definitions and signatures via Universal Ctags",
			Command: "arc idx symbol <name> [--exact] [--path SUB] [--kind K] [--lang L] [--format ai-md|json]",
			Example: "arc idx symbol connect_immutable --exact",
		},
		{
			Step:    "4. Scan cross-layer impact",
			Intent:  "Reverse-trace SQL tables/FKs, ORM models, HTTP routes, async topics & storyline world_flags",
			Command: "arc idx impact <entity> [--path SUB] [--prod-only] [--format ai-md|json]",
			Example: "arc idx impact users.id --prod-only",
		},
		{
			Step:    "5. Search callers & literals",
			Intent:  "Authority-ranked Zoekt code search (prod > contract > test > doc; supports f:, lang:, sym:, case:yes)",
			Command: "arc idx search '<zoekt-query>' [--path SUB] [--prod-only] [--context N] [--format ai-md|json]",
			Example: "arc idx search 'fake_orbien' --prod-only --context 2",
		},
		{
			Step:    "6. Match AST code shapes",
			Intent:  "Structural syntax tree matching via ast-grep",
			Command: "arc idx ast --lang <go|rust|ts|tsx|py> '<pattern>' [paths...] [--path SUB]",
			Example: "arc idx ast --lang rust '$DB.connect_immutable($$$)' backend/",
		},
		{
			Step:    "7. Sync state & testenv (.arc/arc.db)",
			Intent:  "Manage CAS task lifecycle, reusable test accounts/seeds, and post-edit Git/index reconciliation",
			Command: "arc task <ensure|show|transition|complete> ... | arc testenv <status|init|actor|seed|exec> | arc update --changed-only | arc index flush --repo .",
			Example: "arc testenv status --repo . && arc update --changed-only",
		},
		{
			Step:    "8. Run verification gates",
			Intent:  "34-technique polyglot code checks, anti-fake-green test audit, TLA+/Quint formal proofs & 6D Storylines",
			Command: "arc verify code <plan|run|gate> --repo . --profile fast|standard|deep | arc verify audit-tests --repo . | arc verify formal check --repo .",
			Example: "arc verify audit-tests --repo . --format ai-md",
		},
	}
}

// encodePrimeJSON 以不转义HTML尖括号的缩进JSON编码 primeResponse
// 请求体
// resp 待序列化的自举响应结构
// 响应体
// raw 去除尾部多余换行后的缩进JSON字节切片
// err JSON编码错误
func encodePrimeJSON(resp primeResponse) ([]byte, error) {
	// 1. 关闭 HTML 转义以便命令模板中的 <path...> 原样可读
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(resp); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// renderPrimeMarkdown 将仓库实时态势与 arc 作战心智渲染为一屏紧凑 Markdown
// 请求体
// resp 采集完成的自举快照结构
// 响应体
// md 可供 AI 直接阅读消化的 Markdown 文本
func renderPrimeMarkdown(resp primeResponse) string {
	// 1. 渲染顶部系统定位与当前仓库实时态势快照
	var b strings.Builder
	fmt.Fprintf(&b, "# arc prime (v%s) — Live Repo State & Agent Operating Guide\n\n", resp.Version)
	b.WriteString("`arc` unifies 3 subsystems behind one CLI: **`arc idx`** (Zoekt/Ctags/AST code intelligence), **`.arc/arc.db`** (TursoDB CAS task & `testenv` ledger), and **`arc verify`** (34-check code, TLA+/Quint formal & 6D Storyline verification).\n\n")

	b.WriteString("## 1. Live Repository Snapshot\n")
	gitLine := fmt.Sprintf("- **Repo**: `%s`", resp.RepoRoot)
	if resp.Branch != "" || resp.Head != "" {
		gitLine += fmt.Sprintf(" (branch: `%s`, head: `%s`, dirty_files: `%d`)", resp.Branch, resp.Head, resp.DirtyFiles)
	}
	b.WriteString(gitLine + "\n")

	if !resp.Index.Available {
		fmt.Fprintf(&b, "- **Code Index (`arc idx`)**: MISSING ENGINE -> run `%s`\n", resp.Index.NextAction)
	} else if resp.Index.NextAction != "" {
		fmt.Fprintf(&b, "- **Code Index (`arc idx`)**: STALE/UNBUILT (healthy=%v, stale=%v, symbols=%v) -> **run `%s` now**\n",
			resp.Index.Healthy, resp.Index.IndexStale, resp.Index.TagsPresent, resp.Index.NextAction)
	} else {
		fmt.Fprintf(&b, "- **Code Index (`arc idx`)**: READY (age=%s, symbols=%v)\n",
			primeOrDefault(resp.Index.IndexAge, "fresh"), resp.Index.TagsPresent)
	}

	if !resp.Ledger.Active {
		fmt.Fprintf(&b, "- **State Ledger (`%s`)**: inactive (initialize only when tracking tasks/verify/testenv via `arc db init --repo .`)\n", resp.Ledger.Path)
	} else {
		fmt.Fprintf(&b, "- **State Ledger (`%s`)**: ACTIVE · pending_index_events=`%d` · testenv(envs=`%d`, actors=`%d`, seeds=`%d`)\n",
			resp.Ledger.Path, resp.Ledger.PendingIndexEvents, resp.Ledger.TestEnvCount, resp.Ledger.TestActorCount, resp.Ledger.SeedEntityCount)
		if len(resp.Ledger.ActiveTasks) == 0 {
			b.WriteString("  - Active tasks: none\n")
		} else {
			for _, t := range resp.Ledger.ActiveTasks {
				fmt.Fprintf(&b, "  - Task `%s` [%s v%d]: %s\n", t.ID, t.Status, t.Version, t.Title)
			}
		}
	}

	// 2. 渲染反退化铁律与按意图索引的精确命令阶梯
	b.WriteString("\n## 2. Anti-Fallback Rules (Read Before Running Commands)\n")
	for i, rule := range resp.Redlines {
		fmt.Fprintf(&b, "%d. %s\n", i+1, rule)
	}

	b.WriteString("\n## 3. Intent -> Exact Command Ladder\n")
	for _, g := range resp.Playbook {
		fmt.Fprintf(&b, "- **%s** — %s\n  Syntax: `%s`\n  Example: `%s`\n", g.Step, g.Intent, g.Command, g.Example)
	}
	return b.String()
}

// primeOrDefault 当输入为空字符串时返回备选默认值
// 请求体
// val 原始字符串
// fallback 备选默认字符串
// 响应体
// out 非空结果字符串
func primeOrDefault(val, fallback string) string {
	// 1. 判空返回原值或回退文本
	if strings.TrimSpace(val) == "" {
		return fallback
	}
	return val
}
