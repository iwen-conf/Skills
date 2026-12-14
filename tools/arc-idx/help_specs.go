package main

import (
	"flag"
	"fmt"
	"strings"
)

// subcmdHelpSpec 描述单个 arc idx 子命令的自解释用法契约、真实示例与相邻命令分流提示
type subcmdHelpSpec struct {
	// Syntax 包含位置参数与双横杠标志的完整命令语法行
	Syntax string
	// Summary 一句话说明该子命令解决的具体问题
	Summary string
	// Examples 可供 AI 直接复制替换的 2 条真实调用示例
	Examples []string
	// Routing 误用或选错命令时的意图分流提示（明确区分 files/skeleton/symbol/impact/search/ast）
	Routing string
}

var subcmdHelpRegistry = map[string]subcmdHelpSpec{
	"files": {
		Syntax:  "arc idx files [pattern] [--path SUB] [--repo DIR] [--profile P] [--format plain|ai-md|json]",
		Summary: "List real indexable file paths matching an optional positional [pattern] substring/glob or --path subtree.",
		Examples: []string{
			"arc idx files southbound.html --format json",
			"arc idx files --path backend/nbms-db --format ai-md",
		},
		Routing: "[pattern] is POSITIONAL (no --query flag). `files` only matches file paths — to inspect structs/functions/line ranges inside files run `arc idx skeleton <path>`, and to search file contents/identifiers run `arc idx search '<query>' --prod-only`.",
	},
	"skeleton": {
		Syntax:  "arc idx skeleton <path...> [--path SUB] [--repo DIR] [--all] [--format ai-md|json]",
		Summary: "Extract public types, structs, traits, functions, imports & exact Lstart-Lend line ranges WITHOUT bodies (~80% token savings).",
		Examples: []string{
			"arc idx skeleton backend/nbms-db/src --format ai-md",
			"arc idx skeleton backend/src/database/connect.rs --all",
		},
		Routing: "Run `skeleton` BEFORE reading full unfamiliar source files, then read only the exact Lstart-Lend range you need. If unsure whether a path exists, run `arc idx files <keyword>` first.",
	},
	"symbol": {
		Syntax:  "arc idx symbol <name> [--exact] [--path SUB] [--repo DIR] [--kind K] [--lang L] [--max N] [--format ai-md|json]",
		Summary: "Locate symbol definitions and signatures from the Universal Ctags symbol table.",
		Examples: []string{
			"arc idx symbol connect_immutable --exact",
			"arc idx symbol OrderService --path internal/order --format json",
		},
		Routing: "<name> is POSITIONAL (no --query/--name flag). `symbol` finds declarations — to trace all callers, strings, or config keys across files run `arc idx search '<query>' --prod-only`.",
	},
	"impact": {
		Syntax:  "arc idx impact <entity-or-table.col> [--path SUB] [--repo DIR] [--prod-only] [--format ai-md|json]",
		Summary: "Reverse-scan cross-layer couplings: SQL tables/FKs/status/amount cols, ORM models, HTTP routes, MQ topics & storyline world_flags.",
		Examples: []string{
			"arc idx impact users.id --prod-only",
			"arc idx impact orders --path backend --format json",
		},
		Routing: "<entity-or-table.col> is POSITIONAL. Run `impact` before modifying schemas, DTOs, public signatures, or authoring `*.story.yaml`. For API-driven transitive business/DB/TxManager closure run `arc verify scan-closure <api-or-handler>`, and for multi-hop FK world_flags run `arc verify scan-world <entity> --recursive`.",
	},
	"search": {
		Syntax:  "arc idx search '<zoekt-query>' [--path SUB] [--repo DIR] [--profile P] [--prod-only] [--context N] [--max N] [--format ai-md|json]",
		Summary: "Authority-ranked Zoekt full-text/regex code search (ranks prod > contract > test > doc; supports f:, lang:, sym:, case:yes).",
		Examples: []string{
			"arc idx search 'fake_orbien' --format json",
			"arc idx search 'connect_immutable lang:rust' --prod-only --context 2",
		},
		Routing: "'<zoekt-query>' is POSITIONAL (no --query flag). For exact symbol definitions prefer `arc idx symbol <name> --exact`; for file path lookup use `arc idx files <pattern>`; for file signatures without bodies use `arc idx skeleton <path>`.",
	},
	"ast": {
		Syntax:  "arc idx ast --lang <go|rust|ts|tsx|py|...> '<pattern>' [paths...] [--path SUB] [--repo DIR] [--format ai-md|json]",
		Summary: "Structural AST pattern search via ast-grep (`$VAR` single node, `$$$` variadic).",
		Examples: []string{
			"arc idx ast --lang rust '$DB.connect_immutable($$$)' backend/",
			"arc idx ast --lang go 'context.WithValue($$$)' --path internal",
		},
		Routing: "Both `--lang <L>` and positional `'<pattern>'` are required. For plain identifier or string search use `arc idx search '<query>' --prod-only`.",
	},
	"stats": {
		Syntax:  "arc idx stats [--path SUB] [--repo DIR] [--profile P] [--format ai-md|json]",
		Summary: "Summarize indexed file counts and LOC breakdown by file extension.",
		Examples: []string{
			"arc idx stats --repo .",
			"arc idx stats --path backend --format json",
		},
		Routing: "To list actual file paths instead of extension totals, run `arc idx files [--path SUB]`.",
	},
	"doctor": {
		Syntax:  "arc idx doctor [--repo DIR] [--format ai-md|json]",
		Summary: "Verify Zoekt shards, Universal Ctags symbol table, ast-grep/rg tools, and index freshness.",
		Examples: []string{
			"arc idx doctor --format json",
			"arc idx doctor --repo .",
		},
		Routing: "For a complete 1-screen repo snapshot + command playbook, run `arc prime --repo .`.",
	},
	"index": {
		Syntax:  "arc idx index [--repo DIR] [--quiet] [--force] [--require-complete]",
		Summary: "Build or incrementally refresh Zoekt trigram shards and Universal Ctags symbols.",
		Examples: []string{
			"arc idx index --repo . --quiet",
			"arc idx index --force",
		},
		Routing: "Only needed when `arc prime` or `arc idx doctor` reports `healthy: false` or `index_stale: true`.",
	},
	"usage": {
		Syntax:  "arc idx usage [--days N] [--repo DIR] [--zero-hits] [--tail N] [--clear] [--format ai-md|json]",
		Summary: "Inspect local telemetry (`usage.jsonl`): call volume, P50/P95 latency, caller agents, zero-hit queries & exit=2 errors.",
		Examples: []string{
			"arc idx usage --days 7 --zero-hits",
			"arc idx usage --repo . --format json",
		},
		Routing: "Use `--zero-hits` to review recent missed queries or CLI flag mistakes.",
	},
	"daemon": {
		Syntax:  "arc idx daemon <start|stop|status|restart> [--repo DIR]",
		Summary: "Manage the background incremental file-watcher indexer daemon.",
		Examples: []string{
			"arc idx daemon status --repo .",
			"arc idx daemon start --repo .",
		},
		Routing: "Pass one positional action: `start`, `stop`, `status`, or `restart`.",
	},
	"watch": {
		Syntax:  "arc idx watch [--repo DIR] [--ttl 30m] [--mem 512] [--debounce 800ms]",
		Summary: "Run the foreground fsnotify incremental indexer with idle TTL auto-exit.",
		Examples: []string{
			"arc idx watch --repo . --ttl 30m",
		},
		Routing: "For background execution prefer `arc idx daemon start --repo .`.",
	},
}

// renderSubcommandHelp 生成面向 AI 自解释的子命令完整语法、双横杠标志、示例与相邻命令分流卡片
// 请求体
// subcmd 子命令名称（如 files、search、skeleton）
// fl 已注册标志定义的标准库 FlagSet
// 响应体
// card 多行结构化帮助与纠偏文本
func renderSubcommandHelp(subcmd string, fl *flag.FlagSet) string {
	// 1. 查找子命令自解释契约元数据，未登记别名归一到主命令名
	canon := subcmd
	switch subcmd {
	case "symbols":
		canon = "symbol"
	case "struct":
		canon = "ast"
	case "reindex":
		canon = "index"
	}
	spec, hasSpec := subcmdHelpRegistry[canon]

	var b strings.Builder
	if hasSpec {
		fmt.Fprintf(&b, "Usage:\n  %s\n\n%s\n", spec.Syntax, spec.Summary)
	} else {
		fmt.Fprintf(&b, "Usage of arc idx %s:\n", subcmd)
	}

	// 2. 按双横杠规范渲染全部已注册标志及其默认值说明
	var flagLines []string
	if fl != nil {
		fl.VisitAll(func(f *flag.Flag) {
			nameType, usageText := flag.UnquoteUsage(f)
			flagLabel := "--" + f.Name
			if nameType != "" {
				flagLabel += " " + nameType
			}
			line := fmt.Sprintf("  %-22s %s", flagLabel, usageText)
			if f.DefValue != "" && f.DefValue != "false" && f.DefValue != "0" {
				line += fmt.Sprintf(" (default %q)", f.DefValue)
			}
			flagLines = append(flagLines, line)
		})
	}
	if len(flagLines) > 0 {
		b.WriteString("\nFlags:\n")
		b.WriteString(strings.Join(flagLines, "\n"))
		b.WriteByte('\n')
	}

	// 3. 附带真实可复制示例、易混命令分流提示与 arc prime 全局自举入口
	if hasSpec && len(spec.Examples) > 0 {
		b.WriteString("\nExamples:\n")
		for _, ex := range spec.Examples {
			fmt.Fprintf(&b, "  %s\n", ex)
		}
	}
	if hasSpec && spec.Routing != "" {
		fmt.Fprintf(&b, "\nIntent Routing:\n  %s\n", spec.Routing)
	}
	b.WriteString("  Tip: run `arc prime --repo .` once to see live repo/index/ledger status and the full Arc workflow ladder.\n")
	return b.String()
}
