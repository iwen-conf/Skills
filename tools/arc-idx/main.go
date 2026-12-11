// arc-idx is the high-performance local AI context engine required by arc:explore.
//
// It replaces the legacy .ai-code-index/*.sh scripts with a single compiled
// CLI that embeds the Zoekt index/search engine, drives universal-ctags for
// symbols, wraps ast-grep for structural queries, and always emits
// AI-consumable output (--format json | ai-md). No MCP, no color codes.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"time"
)

const version = "2.0.0"

// identity is the single-line fingerprint agents compare against before
// trusting this binary as the mandated local context engine.
const identity = "arc index engine %s — internal to arc (zoekt + ctags + ast-grep + skeleton + impact); run `arc`"

const usage = identity + `

Quickstart:
  arc prime [--repo DIR]              live repo/index/ledger status + exact workflow ladder (run first!)

Code Intelligence Ladder (all queries/patterns/paths are POSITIONAL — never pass --query):
  arc idx files    [pattern] [--path SUB] [--repo DIR] [--profile P] [--format plain|ai-md|json]  1. confirm real file paths
  arc idx skeleton <path...> [--path SUB] [--repo DIR] [--all] [--format ai-md|json]              2. public types/funcs & line ranges (before full read)
  arc idx symbol   <name>    [--exact] [--path SUB] [--repo DIR] [--kind K] [--lang L]            3. jump to exact symbol definition
  arc idx impact   <entity>  [--path SUB] [--repo DIR] [--prod-only] [--format ai-md|json]        4. reverse SQL/ORM/route/topic coupling scan
  arc idx search   '<query>' [--path SUB] [--repo DIR] [--prod-only] [--context N]                5. authority-ranked Zoekt code/literal search
  arc idx ast      --lang L '<pattern>' [paths...] [--path SUB] [--repo DIR]                      6. structural AST match via ast-grep

Maintenance & Telemetry:
  arc idx index    [--repo DIR] [--quiet] [--force] [--require-complete]  incremental/full zoekt + ctags index
  arc idx stats    [--path SUB] [--repo DIR] [--profile P] [--format ai-md|json]
  arc idx doctor   [--repo DIR] [--format json|ai-md]
  arc idx usage    [--days N] [--repo DIR] [--zero-hits] [--tail N] [--clear] [--format json|ai-md]
  arc idx watch    [--repo DIR] [--ttl MIN] [--mem MB]
  arc idx daemon   <start|stop|status|restart> [--repo DIR]
  arc idx <cmd> --help                                                    examples & sibling command routing for <cmd>
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, usage, version)
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]

	// Query commands must emit only their own structured output; zoekt's
	// internal std-log chatter stays visible for indexing/daemon commands
	// and whenever ARC_IDX_DEBUG is set.
	switch cmd {
	case "index", "reindex", "watch", "daemon":
	default:
		if os.Getenv("ARC_IDX_DEBUG") == "" {
			log.SetOutput(io.Discard)
		}
	}

	resetUsageMetrics()
	start := time.Now()
	var err error
	switch cmd {
	case "index", "reindex":
		err = cmdIndex(args)
	case "search":
		err = cmdSearch(args)
	case "symbol", "symbols":
		err = cmdSymbol(args)
	case "skeleton":
		err = cmdSkeleton(args)
	case "impact":
		err = cmdImpact(args)
	case "ast", "struct":
		err = cmdAst(args)
	case "files":
		err = cmdFiles(args)
	case "stats":
		err = cmdStats(args)
	case "doctor":
		err = cmdDoctor(args)
	case "usage":
		err = cmdUsage(args)
	case "watch":
		err = cmdWatch(args)
	case "daemon":
		err = cmdDaemon(args)
	case "version", "--version", "-v":
		fmt.Printf(identity+"\n", version)
	case "help", "--help", "-h":
		fmt.Printf(usage, version)
	default:
		fmt.Fprintf(os.Stderr, "arc idx: unknown command %q\n\n", cmd)
		fmt.Fprintf(os.Stderr, usage, version)
		os.Exit(2)
	}
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	flushUsageLog(cmd, args, start, err)
	if err != nil {
		var usageErr *cliUsageError
		if errors.As(err, &usageErr) {
			fmt.Fprintf(os.Stderr, "arc idx %s: %s\n", cmd, usageErr.detail)
			os.Exit(2)
		}
		fmt.Fprintf(os.Stderr, "arc idx %s: %v\n", cmd, err)
		os.Exit(1)
	}
}
