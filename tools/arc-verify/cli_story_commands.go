package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// cmdInit 初始化Storyline六维验证账本数据库并返回具名响应
// 请求体
// args 命令行参数切片
// 响应体
// code 进程退出状态码
func cmdInit(args []string) int {
	// 1. 解析账本数据库路径与仓库根目录标志
	fl := flag.NewFlagSet("init", flag.ContinueOnError)
	repoDir := fl.String("repo", ".", "repository root")
	dbPath := fl.String("db", defaultVerifyDB, "ledger database path")
	if _, err := parseInterleavedFlags(fl, args); err != nil {
		return 2
	}
	visited := map[string]bool{}
	fl.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})
	resolvedDB := resolveVerifyDBPath(*dbPath, *repoDir, visited["db"])
	// 2. 打开并创建统一TursoDB账本表结构
	ledger, err := openStoryLedger(resolvedDB)
	if err != nil {
		fmt.Fprintf(os.Stderr, "arc verify init: %v\n", err)
		return 1
	}
	defer ledger.Close()
	// 3. 输出具名初始化成功响应
	return emitRawJSON(json.MarshalIndent(initResponse{Initialized: true, DB: resolvedDB, Engine: "turso-storyline-v3.2-6d"}, "", "  "))
}

// cmdImport 解析并导入Storyline声明文件到验证账本
// 请求体
// args 命令行参数切片
// 响应体
// code 进程退出状态码
func cmdImport(args []string) int {
	// 1. 解析文件路径、仓库目录与账本数据库参数
	fl := flag.NewFlagSet("import", flag.ContinueOnError)
	repoDir := fl.String("repo", ".", "repository root")
	dbPath := fl.String("db", defaultVerifyDB, "ledger database path")
	file := fl.String("file", "", "storyline YAML/JSON file")
	pos, err := parseInterleavedFlags(fl, args)
	if err == nil && *file == "" && len(pos) > 0 {
		*file = pos[0]
	}
	if err != nil || *file == "" {
		fmt.Fprintln(os.Stderr, "usage: arc verify import --file <story.yaml> [--repo DIR] [--db PATH]")
		return 2
	}
	visited := map[string]bool{}
	fl.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})
	resolvedDB := resolveVerifyDBPath(*dbPath, *repoDir, visited["db"])
	// 2. 加载故事线定义并持久化写入账本
	s, err := loadStoryline(*file)
	if err != nil {
		fmt.Fprintf(os.Stderr, "arc verify import: %v\n", err)
		return 1
	}
	ledger, err := openStoryLedger(resolvedDB)
	if err != nil {
		fmt.Fprintf(os.Stderr, "arc verify import: %v\n", err)
		return 1
	}
	defer ledger.Close()
	if err := ledger.SaveStoryDefinition(s); err != nil {
		fmt.Fprintf(os.Stderr, "arc verify import: %v\n", err)
		return 1
	}
	// 3. 输出嵌入storyRefBase的具名导入响应
	return emitRawJSON(json.MarshalIndent(importResponse{
		storyRefBase: storyRefBase{StoryID: s.StoryID},
		Imported:     true,
		SHA256:       s.SHA256,
	}, "", "  "))
}

// cmdScanSurface 扫描全仓HTTP/RPC/数据表/前端路由/异步队列与测试面清单
// 请求体
// args 命令行参数切片
// 响应体
// code 进程退出状态码
func cmdScanSurface(args []string) int {
	// 1. 解析仓库根目录与输出格式标志
	fl := flag.NewFlagSet("scan-surface", flag.ContinueOnError)
	repoDir := fl.String("repo", ".", "repository root")
	format := fl.String("format", "json", "output format: json | yaml | ai-md")
	_ = fl.String("db", "", "optional ledger path (ignored)")
	if _, err := parseInterleavedFlags(fl, args); err != nil {
		fmt.Fprintln(os.Stderr, "usage: arc verify scan-surface [--repo DIR] [--format json|yaml|ai-md]")
		return 2
	}
	// 2. 执行全项目业务测试面扫描并按格式渲染输出
	res, err := scanProjectSurface(*repoDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "arc verify scan-surface: %v\n", err)
		return 1
	}
	switch *format {
	case "yaml":
		out, _ := yaml.Marshal(res)
		fmt.Print(string(out))
		return 0
	case "ai-md":
		fmt.Print(renderSurfaceScanMarkdown(res))
		return 0
	default:
		return emitRawJSON(json.MarshalIndent(res, "", "  "))
	}
}

// cmdScanClosure 提取 API 入口的全链路有序递归业务闭包、DB 读写/CAS 契约与事务管理器边界
// 请求体
// args 命令行参数切片
// 响应体
// code 进程退出状态码
func cmdScanClosure(args []string) int {
	// 1. 解析目标 API/处理器参数、深度上限、输出路径与格式标志
	fl := flag.NewFlagSet("scan-closure", flag.ContinueOnError)
	repoDir := fl.String("repo", ".", "repository root")
	allAPIs := fl.Bool("all-apis", false, "scan all discovered API entrypoints in the repository")
	maxDepth := fl.Int("max-depth", 16, "maximum transitive call depth")
	maxFKHops := fl.Int("max-fk-hops", 6, "maximum recursive foreign-key cascade hops")
	domain := fl.String("domain", "", "optional domain slug recorded in manifest")
	outFile := fl.String("out", "", "optional output file path (e.g. docs/01-系统设计/<domain>.api-closure.yaml)")
	format := fl.String("format", "yaml", "output format: yaml | json | ai-md")
	_ = fl.String("db", "", "optional ledger path (ignored)")
	pos, err := parseInterleavedFlags(fl, args)
	if err != nil || (!*allAPIs && len(pos) == 0) {
		fmt.Fprintln(os.Stderr, "usage: arc verify scan-closure <api-or-handler...> [--all-apis] [--repo DIR] [--max-depth 16] [--max-fk-hops 6] [--domain SLUG] [--out FILE] [--format yaml|json|ai-md]")
		return 2
	}

	// 2. 执行递归业务闭包、DB/CAS 与事务边界扫描
	manifest, err := scanAPIClosure(APIClosureScanOptions{
		RepoRoot:  *repoDir,
		Targets:   pos,
		AllAPIs:   *allAPIs,
		MaxDepth:  *maxDepth,
		MaxFKHops: *maxFKHops,
		Domain:    *domain,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "arc verify scan-closure: %v\n", err)
		return 1
	}

	// 3. 按格式序列化，指定 --out 时安全落盘，否则打印至标准输出
	var rendered []byte
	switch strings.ToLower(strings.TrimSpace(*format)) {
	case "json":
		rendered, err = json.MarshalIndent(manifest, "", "  ")
		if err != nil {
			fmt.Fprintf(os.Stderr, "arc verify scan-closure json: %v\n", err)
			return 1
		}
		rendered = append(rendered, '\n')
	case "ai-md":
		rendered = []byte(renderAPIClosureMarkdown(manifest))
	default:
		rendered, err = yaml.Marshal(manifest)
		if err != nil {
			fmt.Fprintf(os.Stderr, "arc verify scan-closure yaml: %v\n", err)
			return 1
		}
	}
	if strings.TrimSpace(*outFile) != "" {
		absOut := resolvePathUnder(canonicalRepoRoot(nonEmpty(*repoDir, ".")), *outFile)
		if mkErr := os.MkdirAll(filepath.Dir(absOut), 0o755); mkErr != nil {
			fmt.Fprintf(os.Stderr, "arc verify scan-closure mkdir: %v\n", mkErr)
			return 1
		}
		if wErr := os.WriteFile(absOut, rendered, 0o644); wErr != nil {
			fmt.Fprintf(os.Stderr, "arc verify scan-closure write: %v\n", wErr)
			return 1
		}
		fmt.Printf("API_CLOSURE_WRITTEN: %s (entries=%d nodes=%d leaves=%d tx_scopes=%d splits=%d unresolved=%d)\n",
			*outFile, manifest.Summary.EntryCount, manifest.Summary.NodeCount, manifest.Summary.LeafNodeCount,
			manifest.Summary.TxScopeCount, manifest.Summary.CrossTxSplitCount, manifest.Summary.UnresolvedEdgeCount)
		return 0
	}
	fmt.Print(string(rendered))
	return 0
}

// cmdScanWorld 扫描与核心业务实体耦合的跨表与异步 world_flags 候选集
// 请求体
// args 命令行参数切片
// 响应体
// code 进程退出状态码
func cmdScanWorld(args []string) int {
	// 1. 解析核心实体位置参数、可选多跳递归开关与输出格式标志
	fl := flag.NewFlagSet("scan-world", flag.ContinueOnError)
	repoDir := fl.String("repo", ".", "repository root")
	recursive := fl.Bool("recursive", false, "recursively traverse multi-hop foreign-key cascades")
	maxHops := fl.Int("max-hops", 6, "maximum foreign-key traversal hops when --recursive is set")
	format := fl.String("format", "json", "output format: json | yaml | ai-md")
	_ = fl.String("db", "", "optional ledger path (ignored)")
	pos, err := parseInterleavedFlags(fl, args)
	if err != nil || len(pos) < 1 {
		fmt.Fprintln(os.Stderr, "usage: arc verify scan-world <focal_entity> [--repo DIR] [--recursive] [--max-hops 6] [--format json|yaml|ai-md]")
		return 2
	}
	// 2. 扫描关联状态字段并按请求格式输出
	res, err := scanWorldFlagsWithOptions(*repoDir, pos[0], *recursive, *maxHops)
	if err != nil {
		fmt.Fprintf(os.Stderr, "arc verify scan-world: %v\n", err)
		return 1
	}
	switch *format {
	case "yaml":
		out, _ := yaml.Marshal(res)
		fmt.Print(string(out))
		return 0
	case "ai-md":
		fmt.Print(renderWorldScanMarkdown(res))
		return 0
	default:
		return emitRawJSON(json.MarshalIndent(res, "", "  "))
	}
}

// cmdLintStory 校验Storyline图的DAG合法性、反软锁逃生约束与写范围隔离
// 请求体
// args 命令行参数切片
// 响应体
// code 进程退出状态码
func cmdLintStory(args []string) int {
	// 1. 解析故事线路径、可选world-scan开关与错误截断上限
	fl := flag.NewFlagSet("lint-story", flag.ContinueOnError)
	repoDir := fl.String("repo", ".", "repository root for --world-scan")
	worldScan := fl.Bool("world-scan", false, "verify 100% world_flags binding against repo scan")
	recursiveWorld := fl.Bool("recursive-world", false, "use multi-hop recursive foreign-key world-scan")
	maxHops := fl.Int("max-hops", 6, "maximum foreign-key traversal hops when --recursive-world is set")
	maxErr := fl.Int("max-errors", 5, "maximum fatal errors to display")
	format := fl.String("format", "json", "output format: json | ai-md")
	_ = fl.String("db", "", "optional ledger path (ignored)")
	pos, err := parseInterleavedFlags(fl, args)
	if err != nil || len(pos) < 1 {
		fmt.Fprintln(os.Stderr, "usage: arc verify lint-story <story.yaml> [--repo DIR] [--world-scan] [--recursive-world] [--max-hops 6] [--max-errors 5]")
		return 2
	}
	// 2. 加载故事线定义并按需采集仓库耦合扫描结果
	s, err := loadStoryline(pos[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "arc verify lint-story: %v\n", err)
		return 1
	}
	var scan *WorldScanResult
	if *worldScan || *recursiveWorld {
		scan, err = scanWorldFlagsWithOptions(*repoDir, s.FocalEntity, *recursiveWorld, *maxHops)
		if err != nil {
			fmt.Fprintf(os.Stderr, "arc verify lint-story world-scan: %v\n", err)
			return 1
		}
	}
	// 3. 执行静态规则审查并输出报告
	rep := lintStory(s, scan, *maxErr)
	if *format == "ai-md" {
		fmt.Printf("## lint-story `%s`: %s (%d errors)\n", rep.StoryID, rep.Status, rep.TotalErrors)
		for _, e := range rep.Errors {
			fmt.Printf("- [%s] `%s`: %s\n", e.Code, e.Scope, e.Message)
		}
	} else {
		_ = emitRawJSON(json.MarshalIndent(rep, "", "  "))
	}
	if Verdict(rep.Status) != VerdictPass {
		return 1
	}
	return 0
}

// cmdPlanShards 将分支路由编译为互不干扰的并发盲测分片计划
// 请求体
// args 命令行参数切片
// 响应体
// code 进程退出状态码
func cmdPlanShards(args []string) int {
	// 1. 解析故事线文件与可选落盘输出路径
	fl := flag.NewFlagSet("plan-shards", flag.ContinueOnError)
	outFile := fl.String("out", "", "optional output file path")
	format := fl.String("format", "yaml", "output format: yaml | json")
	_ = fl.String("db", "", "optional ledger path (ignored)")
	pos, err := parseInterleavedFlags(fl, args)
	if err != nil || len(pos) < 1 {
		fmt.Fprintln(os.Stderr, "usage: arc verify plan-shards <story.yaml> [--out FILE] [--format yaml|json]")
		return 2
	}
	// 2. 加载故事线并生成分片规划及序列化内容
	s, err := loadStoryline(pos[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "arc verify plan-shards: %v\n", err)
		return 1
	}
	plan, err := planShards(s)
	if err != nil {
		fmt.Fprintf(os.Stderr, "arc verify plan-shards: %v\n", err)
		return 1
	}
	var raw []byte
	if *format == "json" {
		raw, err = json.MarshalIndent(plan, "", "  ")
		raw = append(raw, '\n')
	} else {
		raw, err = yaml.Marshal(plan)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "arc verify plan-shards encode: %v\n", err)
		return 1
	}
	// 3. 若指定 --out 则写入文件并返回具名落盘响应，否则直接打印至标准输出
	if *outFile != "" {
		if err := os.MkdirAll(filepath.Dir(*outFile), 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "arc verify plan-shards mkdir: %v\n", err)
			return 1
		}
		if err := os.WriteFile(*outFile, raw, 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "arc verify plan-shards write: %v\n", err)
			return 1
		}
		return emitRawJSON(json.MarshalIndent(planShardsFileResponse{Written: *outFile, Shards: len(plan.ConcurrentShards)}, "", "  "))
	}
	fmt.Print(string(raw))
	return 0
}

// cmdCheckpoint 管理检查点快照的拓扑构建、分片克隆与列表读取
// 请求体
// args 命令行参数切片
// 响应体
// code 进程退出状态码
func cmdCheckpoint(args []string) int {
	// 1. 解析二级动作名称与检查点配置参数
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "usage: arc verify checkpoint <build|clone|promote|list> --story <story.yaml> [flags]")
		return 2
	}
	sub := args[0]
	fl := flag.NewFlagSet("checkpoint", flag.ContinueOnError)
	storyFile := fl.String("story", "", "storyline YAML file")
	saveID := fl.String("save", "", "checkpoint save_id (for clone)")
	fromSave := fl.String("from-save", "", "source save_id (for promote)")
	fromNS := fl.String("from-ns", "", "source runtime_ns (for promote)")
	toSave := fl.String("to-save", "", "target save_id (for promote)")
	reqTablesCSV := fl.String("require-table", "", "comma-separated required non-empty tables (for promote)")
	ns := fl.String("ns", "ns_default", "runtime namespace (for clone)")
	engine := fl.String("engine", "", "checkpoint engine: dir | turso | sqlite | postgres")
	source := fl.String("source", "", "source turso/sqlite file (for turso engine)")
	pgURL := fl.String("pg-url", "", "PostgreSQL admin URL (for postgres engine)")
	repoDir := fl.String("repo", ".", "repository root")
	dbPath := fl.String("db", defaultVerifyDB, "ledger database path")
	if _, err := parseInterleavedFlags(fl, args[1:]); err != nil {
		return 2
	}
	if *storyFile == "" {
		fmt.Fprintln(os.Stderr, "arc verify checkpoint: --story is required")
		return 2
	}
	visited := map[string]bool{}
	fl.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})
	resolvedDB := resolveVerifyDBPath(*dbPath, *repoDir, visited["db"])
	// 2. 加载故事线定义并打开验证账本
	s, err := loadStoryline(*storyFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "arc verify checkpoint: %v\n", err)
		return 1
	}
	ledger, err := openStoryLedger(resolvedDB)
	if err != nil {
		fmt.Fprintf(os.Stderr, "arc verify checkpoint: %v\n", err)
		return 1
	}
	defer ledger.Close()
	absRoot, _ := filepath.Abs(*repoDir)
	// 3. 按 build/clone/promote/list 分支执行并输出具名响应结构体
	switch sub {
	case "build":
		recs, err := buildCheckpoints(ledger, s, absRoot, *engine, *source, *pgURL)
		if err != nil {
			fmt.Fprintf(os.Stderr, "arc verify checkpoint build: %v\n", err)
			return 1
		}
		return emitRawJSON(json.MarshalIndent(checkpointListResponse{storyRefBase: storyRefBase{StoryID: s.StoryID}, Checkpoints: recs}, "", "  "))
	case "clone":
		if *saveID == "" {
			fmt.Fprintln(os.Stderr, "arc verify checkpoint clone: --save is required")
			return 2
		}
		eng := *engine
		if eng == "" {
			eng = "turso"
		}
		clonePath, err := cloneCheckpoint(absRoot, s.StoryID, *saveID, *ns, eng, *pgURL)
		if err != nil {
			fmt.Fprintf(os.Stderr, "arc verify checkpoint clone: %v\n", err)
			return 1
		}
		return emitRawJSON(json.MarshalIndent(checkpointCloneResponse{
			storyRefBase: storyRefBase{StoryID: s.StoryID},
			SaveID:       *saveID,
			RuntimeNS:    *ns,
			ClonePath:    clonePath,
		}, "", "  "))
	case "promote":
		var reqTables []string
		for _, t := range strings.Split(*reqTablesCSV, ",") {
			if trimmed := strings.TrimSpace(t); trimmed != "" {
				reqTables = append(reqTables, trimmed)
			}
		}
		rec, err := promoteShardToCheckpoint(ledger, s, absRoot, *fromSave, *fromNS, *toSave, reqTables)
		if err != nil {
			fmt.Fprintf(os.Stderr, "arc verify checkpoint promote: %v\n", err)
			return 1
		}
		return emitRawJSON(json.MarshalIndent(rec, "", "  "))
	case "list":
		recs, err := ledger.ListCheckpoints(s.StoryID)
		if err != nil {
			fmt.Fprintf(os.Stderr, "arc verify checkpoint list: %v\n", err)
			return 1
		}
		return emitRawJSON(json.MarshalIndent(checkpointListResponse{storyRefBase: storyRefBase{StoryID: s.StoryID}, Checkpoints: recs}, "", "  "))
	default:
		fmt.Fprintf(os.Stderr, "arc verify checkpoint: unknown action %q\n", sub)
		return 2
	}
}
