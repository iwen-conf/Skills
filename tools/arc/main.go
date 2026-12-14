// arc is the stable CLI entry point for Arc code intelligence and verification.
// Until engine/store consolidation is complete, it delegates to the legacy binaries.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const version = "0.6.0"

const usage = "arc %s — unified Arc CLI with local state database\n\n" +
	"Quickstart for AI Agents (run this first in any repository):\n" +
	"  arc prime [--repo DIR] [--format ai-md|json]   Live repo/index/ledger status + exact command ladder (alias: guide)\n\n" +
	"Usage:\n" +
	"  arc prime [--repo DIR]          One-shot AI bootstrap: live status + positional command playbook\n" +
	"  arc idx index [flags]           Incremental/full source code index\n" +
	"  arc idx files [pattern] [flags] Enumerate candidate file paths (positional [pattern], --path SUB)\n" +
	"  arc idx skeleton <path...>      Extract public signatures, imports & line ranges (~80%% fewer tokens)\n" +
	"  arc idx symbol <name> [flags]   Find exact symbol definitions (--exact, --path SUB)\n" +
	"  arc idx impact <entity>         Cross-layer SQL/ORM/route/topic impact scan (--prod-only)\n" +
	"  arc idx search '<query>'        Authority-ranked Zoekt code search (positional '<query>', --prod-only)\n" +
	"  arc idx ast --lang L '<pat>'    Structural AST search via ast-grep\n" +
	"  arc idx stats [flags]           Indexed-source LOC statistics\n" +
	"  arc idx doctor [flags]          Diagnose index health\n" +
	"  arc idx usage [flags]           Inspect local usage log & latency/zero-hit/exit=2 stats\n" +
	"  arc idx daemon <action> [flags] Manage background code indexer\n" +
	"  arc index flush [--repo DIR]    Acknowledge outbox only after healthy index\n" +
	"  arc verify code <catalog|plan|run|explain|gate|snapshot> [flags]  34-technique polyglot code verification\n" +
	"  arc verify formal <check|gate-closure|derive|validate-trace|linearizability>  TLA+/Quint formal & closure completeness gate\n" +
	"  arc verify audit-tests [--repo DIR]  Anti-slop zero-assertion & fake-green test gate\n" +
	"  arc verify scan-surface [flags] Inventory all HTTP/RPC/CLI/UI/MQ/SQL surfaces\n" +
	"  arc verify scan-closure <api>   Extract transitive business closure, DB/CAS & TxManager boundaries\n" +
	"  arc verify scan-world <entity>  Extract coupled world_flags from SQL/ORM/topics (--recursive)\n" +
	"  arc verify lint-story <file>    Validate storyline DAG, anti-softlock & write_scope\n" +
	"  arc verify plan-shards <file>   Compile concurrent blind test shards\n" +
	"  arc verify checkpoint <build|clone|list>  Manage checkpoint snapshots\n" +
	"  arc verify play <file>          Execute branching storyline routes (--parallel --blind)\n" +
	"  arc verify completion <file>    Verify 100%% world/route/probe/ending completion\n" +
	"  arc verify explain [flags]      Render 6-dimension Expected-vs-Actual audit ledger\n" +
	"  arc verify snapshot [flags]     Export static HTML+JSON Storyline Workbench\n" +
	"  arc db <status|init|migrate>     Explicit local TursoDB lifecycle\n" +
	"  arc testenv <init|actor|seed|status|login|exec> [flags]  Unified TursoDB test env, accounts & seeds\n" +
	"  arc task <create|ensure|show|transition|complete> [flags]  Versioned task state\n" +
	"  arc task <link-verify|verify-status> [flags]  Link and inspect verification obligations\n" +
	"  arc file <update|show> --path FILE  Write or inspect file observation\n" +
	"  arc change <collect|show>       Collect changed source files\n" +
	"  arc update --changed-only       Collect Git changes idempotently\n" +
	"  arc sync reconcile              Replay missed Git commits from cursor\n" +
	"  arc event list [flags]          Inspect durable state event history\n" +
	"  arc policy state <get|put|status|migrate>  Policy state/receipts in Turso\n" +
	"  arc capabilities --json        Detect supported backends and capabilities\n" +
	"  arc version                    Print the unified entrypoint version\n\n" +
	"Resource writes require an explicitly initialized/migrated .arc/arc.db.\n" +
	"Task done requires current linked verification evidence and a drained, current index outbox.\n"

var indexCommands = map[string]bool{
	"index": true, "reindex": true, "search": true, "symbol": true,
	"symbols": true, "skeleton": true, "impact": true, "ast": true,
	"struct": true, "files": true, "stats": true, "doctor": true,
	"usage": true, "watch": true, "daemon": true,
}
var proposedCommands = map[string]bool{
	"sync": true, "project": true, "repo": true, "workspace": true,
	"worktree": true, "module": true, "dependency": true, "requirement": true,
	"design": true, "contract": true, "schema": true, "decision": true,
	"invariant": true, "plan": true, "run": true, "artifact": true,
	"test": true, "check": true, "evidence": true, "risk": true,
	"agent": true, "session": true, "context": true,
	"snapshot": true,
}

var engineRole = map[string]string{"arc-idx": "code-index", "arc-verify": "verify"}

type route struct {
	executable string
	argv       []string
}

func selectCommand(args []string) (route, error) {
	if len(args) == 0 {
		return route{}, errors.New("missing subcommand")
	}
	name := args[0]
	if name == "idx" {
		if len(args) >= 2 && (args[1] == "help" || args[1] == "--help" || args[1] == "-h") {
			return route{executable: "arc-idx", argv: []string{"help"}}, nil
		}
		if len(args) < 2 || !indexCommands[args[1]] {
			return route{}, errors.New("usage: arc idx <search|symbol|skeleton|impact|files|ast|stats|doctor|usage|index|daemon|watch> [flags]")
		}
		return route{executable: "arc-idx", argv: args[1:]}, nil
	}
	if indexCommands[name] {
		return route{executable: "arc-idx", argv: args}, nil
	}
	if name == "verify" {
		if len(args) >= 2 && (args[1] == "help" || args[1] == "--help" || args[1] == "-h") {
			return route{executable: "arc-verify", argv: []string{"help"}}, nil
		}
		if len(args) < 2 || strings.HasPrefix(args[1], "-") {
			return route{}, errors.New("usage: arc verify <arc-verify command> [flags]")
		}
		return route{executable: "arc-verify", argv: args[1:]}, nil
	}
	if proposedCommands[name] {
		return route{}, fmt.Errorf("arc %s is a proposed arc.db resource interface, not implemented by this bridge", name)
	}
	return route{}, fmt.Errorf("unknown arc command %q", name)
}

// resolveBackend finds an engine for the public arc command. Engines live in the
// private <prefix>/libexec/arc directory so agents cannot call them by name; a
// sibling of arc (pre-0.4.1 layout) and PATH remain migration fallbacks.
func resolveBackend(name string) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return exec.LookPath(name)
	}
	if resolved, e := filepath.EvalSymlinks(self); e == nil {
		self = resolved
	}
	return resolveBackendFrom(filepath.Dir(self), name)
}

func resolveBackendFrom(binDir, name string) (string, error) {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	for _, dir := range []string{
		filepath.Join(filepath.Dir(binDir), "libexec", "arc"),
		filepath.Join(binDir, "libexec", "arc"),
		binDir,
	} {
		candidate := filepath.Join(dir, name)
		if st, statErr := os.Stat(candidate); statErr == nil && st.Mode().IsRegular() &&
			(runtime.GOOS == "windows" || st.Mode().Perm()&0111 != 0) {
			return candidate, nil
		}
	}
	return exec.LookPath(strings.TrimSuffix(name, ".exe"))
}

// capabilities 构建统一CLI能力与子引擎状态的强类型响应结构
// 请求体
// 无
// 响应体
// resp 包含协议版本、资源命令列表与子引擎状态的强类型响应结构
func capabilities() capabilitiesResponse {
	// 1. 检查当前仓库是否已激活统一状态库 arc.db
	active := false
	if root, err := repositoryRoot("."); err == nil {
		if manifest, e := readManifest(root); e == nil && manifest != nil {
			active = true
		}
	}
	// 2. 探测下属子引擎二进制可用性与真实路径
	engines := make(map[string]engineStatusResponse, 2)
	supported := make(map[string]bool, 2)
	for _, tool := range []string{"arc-idx", "arc-verify"} {
		p, err := resolveBackend(tool)
		supported[tool] = err == nil
		engines[tool] = engineStatusResponse{Available: err == nil, Path: p}
	}
	// 3. 组装具名能力声明响应结构返回
	return capabilitiesResponse{
		Name:                       "arc",
		ProtocolVersion:            1,
		Version:                    version,
		Mode:                       "local_state_and_legacy_backends",
		CodeIndex:                  supported["arc-idx"],
		BusinessVerify:             supported["arc-verify"],
		BusinessContractVersion:    1,
		BusinessContractProofScope: "explicit-finite-domains",
		BusinessCampaignVersion:    1,
		BusinessCampaignScope:      "registered-input-variants",
		VerificationViews:          []string{"capabilities", "dependencies", "states", "run"},
		ArcDBResources:             true,
		UnifiedDatabase:            active,
		ArcDBActive:                active,
		ArcDBSchemaVersion:         arcSchemaVersion,
		ResourceCommands: []string{
			"prime", "guide",
			"db", "testenv init", "testenv actor", "testenv seed", "testenv status", "testenv login", "testenv exec",
			"file update", "file show", "task create", "task ensure", "task show",
			"task transition", "task complete", "task link-verify", "task verify-status",
			"change collect", "change show", "update", "sync reconcile", "event list",
			"index flush", "policy state get", "policy state put", "policy state status", "policy state migrate",
		},
		OutboxConsumer:  "arc-idx-full-rebuild",
		CompletionProof: "arc-verify-linked-current-evidence",
		PolicyStorage:   "arc policy state (opt-in migration)",
		Engines:         engines,
	}
}

func run(args []string) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Printf(usage, version)
		return 0
	}
	if args[0] == "version" || args[0] == "--version" || args[0] == "-v" {
		fmt.Printf("arc %s — local state + legacy index/verify engines\n", version)
		return 0
	}
	if args[0] == "prime" || args[0] == "guide" {
		if err := primeCommand(args[1:]); err != nil {
			fmt.Fprintf(os.Stderr, "arc %s: %v\n", args[0], err)
			return 2
		}
		return 0
	}
	if args[0] == "capabilities" {
		if len(args) != 2 || args[1] != "--json" {
			fmt.Fprintln(os.Stderr, "arc capabilities: only --json is supported")
			return 2
		}
		_ = emitRawJSON(json.Marshal(capabilities()))
		return 0
	}
	switch args[0] {
	case "index":
		if len(args) > 1 && args[1] == "flush" {
			if err := indexCommand(args[1:]); err != nil {
				fmt.Fprintln(os.Stderr, "arc index:", err)
				return 2
			}
			return 0
		}
	case "db", "testenv", "task", "file", "change", "update", "sync", "event", "policy":
		var err error
		switch args[0] {
		case "db":
			err = dbCommand(args[1:])
		case "testenv":
			err = testenvCommand(args[1:])
		case "sync":
			err = syncCommand(args[1:])
		case "event":
			err = eventCommand(args[1:])
		case "policy":
			if len(args) < 2 || args[1] != "state" {
				err = errors.New("usage: arc policy state <get|put|status|migrate>")
			} else {
				err = policyStateCommand(args[2:])
			}
		default:
			err = resourceCommand(args[0], args[1:])
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "arc %s: %v\n", args[0], err)
			return 2
		}
		return 0
	}
	selected, err := selectCommand(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "arc:", err)
		return 2
	}
	binary, err := resolveBackend(selected.executable)
	if err != nil {
		fmt.Fprintf(os.Stderr, "arc: %s engine not found in libexec/arc, beside arc or on PATH; run scripts/install_arc.sh\n", engineRole[selected.executable])
		return 127
	}
	forward := func() int {
		cmd := exec.Command(binary, selected.argv...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		cmd.Env = os.Environ()
		if err := cmd.Run(); err != nil {
			var exited *exec.ExitError
			if errors.As(err, &exited) {
				return exited.ExitCode()
			}
			fmt.Fprintf(os.Stderr, "arc: backend %s failed: %v\n", selected.executable, err)
			return 1
		}
		return 0
	}
	if args[0] == "verify" {
		repoArg := extractVerifyRepoArg(selected.argv)
		root, err := repositoryRoot(repoArg)
		if err != nil {
			fmt.Fprintln(os.Stderr, "arc verify:", err)
			return 2
		}
		m, err := readManifest(root)
		if err != nil {
			fmt.Fprintln(os.Stderr, "arc verify:", err)
			return 2
		}
		if m != nil && !isArcDBArgument(selected.argv) {
			selected.argv = withVerifyDatabase(selected.argv, statePath(root))
		}
		if m != nil && shouldLockVerifyCommand(selected.argv) {
			code := 2
			if err := withArcLock(root, func() error { code = forward(); return nil }); err != nil {
				fmt.Fprintln(os.Stderr, "arc verify:", err)
				return 2
			}
			return code
		}
	}
	return forward()
}

// extractVerifyRepoArg 从透传给验证引擎的参数中解析显式 --repo 路径（缺省回退当前目录）
// 请求体
// args 验证子引擎参数切片
// 响应体
// repo 解析到的仓库路径或默认值 "."
func extractVerifyRepoArg(args []string) string {
	// 1. 顺序扫描 --repo=DIR 或 --repo DIR 标志
	for i := 0; i < len(args); i++ {
		if strings.HasPrefix(args[i], "--repo=") {
			val := strings.TrimSpace(strings.TrimPrefix(args[i], "--repo="))
			if val != "" {
				return val
			}
		} else if args[i] == "--repo" && i+1 < len(args) {
			val := strings.TrimSpace(args[i+1])
			if val != "" {
				return val
			}
		}
	}
	// 2. 未指定时默认使用当前工作目录
	return "."
}

// shouldLockVerifyCommand 判断验证命令是否需外层文件锁（长耗时执行命令依赖SQLite busy_timeout避免嵌套自死锁）
// 请求体
// args 验证子引擎参数切片
// 响应体
// needLock 是否需要外层排他锁
func shouldLockVerifyCommand(args []string) bool {
	// 1. 帮助、版本及长耗时测试执行命令不持有外层阻塞锁
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "help", "--help", "-h", "version", "play", "scan-surface", "scan-closure", "scan-world":
		return false
	case "code":
		if len(args) >= 2 && args[1] == "run" {
			return false
		}
	case "formal":
		if len(args) >= 2 && (args[1] == "check" || args[1] == "gate-closure" || args[1] == "derive" || args[1] == "linearizability") {
			return false
		}
	case "audit-tests":
		return false
	}
	return true
}

// Subcommands consume their name before flags. Inserting --db before that
// name breaks nested verifier commands in an activated unified ledger.
func withVerifyDatabase(args []string, database string) []string {
	if len(args) == 0 {
		return args
	}
	switch args[0] {
	case "help", "--help", "-h", "version", "scan-surface", "scan-world", "lint-story", "plan-shards", "audit-tests":
		if args[0] == "help" || args[0] == "--help" || args[0] == "-h" || args[0] == "version" || args[0] == "audit-tests" {
			return args
		}
	}
	for _, a := range args {
		if a == "--help" || a == "-h" {
			return args
		}
	}
	isNested := args[0] == "code" || args[0] == "formal" || args[0] == "checkpoint" || args[0] == "contract" || args[0] == "campaign" || args[0] == "discover"
	if isNested && (len(args) == 1 || strings.HasPrefix(args[1], "-")) {
		return args
	}
	at := 1
	if len(args) > 1 && (isNested || (args[0] == "risk" && args[1] == "refute")) {
		if (args[0] == "code" && args[1] == "catalog") ||
			(args[0] == "formal" && (args[1] == "derive" || args[1] == "linearizability" || args[1] == "help")) {
			return args
		}
		at = 2
	}
	result := append([]string{}, args[:at]...)
	result = append(result, "--db", database)
	return append(result, args[at:]...)
}

func main() {
	os.Exit(run(os.Args[1:]))
}
