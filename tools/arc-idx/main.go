// arc-idx is the high-performance local AI context engine required by arc:explore.
//
// It replaces the legacy .ai-code-index/*.sh scripts with a single compiled
// CLI that embeds the Zoekt index/search engine, drives universal-ctags for
// symbols, wraps ast-grep for structural queries, and always emits
// AI-consumable output (--format json | ai-md). No MCP, no color codes.
package main

import (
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

Usage:
  arc idx index    [--repo DIR] [--quiet] [--force] [--require-complete]  incremental/full zoekt + ctags index
  arc idx search   <query> [--profile P] [--prod-only] [--max N] [--context N] [--format json|ai-md]
  arc idx symbol   <name>  [--kind K] [--lang L] [--exact] [--format json|ai-md]
  arc idx skeleton <path...> [--all] [--format json|ai-md]         signatures & line ranges only
  arc idx impact   <entity> [--prod-only] [--format json|ai-md]    cross-layer SQL/ORM/route/topic scan
  arc idx ast      --lang L <pattern> [paths...] [--format json|ai-md]
  arc idx files    [pattern] [--profile P] [--format plain|json]   list candidate files
  arc idx stats    [--profile P] [--format json|ai-md]             language/LOC inventory
  arc idx doctor   [--format json|ai-md]                           tool + index health report
  arc idx usage    [--days N] [--repo DIR] [--zero-hits] [--tail N] [--clear] [--format json|ai-md]
  arc idx watch    [--ttl MIN] [--mem MB]              foreground incremental indexer
  arc idx daemon   start|stop|status|restart           background indexer lifecycle
  arc version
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
	flushUsageLog(cmd, args, start, err)
	if err != nil {
		fmt.Fprintf(os.Stderr, "arc idx %s: %v\n", cmd, err)
		os.Exit(1)
	}
}
