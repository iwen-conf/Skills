package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
)

// printFormalUsage 向标准错误输出 arc verify formal 子命令用法说明
// 请求体
// 无
// 响应体
// 无
func printFormalUsage() {
	// 1. 打印形式化验证四大核心子命令及其参数契约
	fmt.Fprintln(os.Stderr, `Usage:
  arc verify formal check           [--repo DIR] [--spec FILE] [--api-closure FILE] [--tool auto|tlc|apalache|quint|closure|z3] [--timeout SEC] [--format json|ai-md] [--db PATH]
  arc verify formal gate-closure    --manifest <file.api-closure.yaml> --spec <file.closure.yaml|file.qnt|file.tla> [--story FILE] [--repo DIR] [--format json|ai-md] [--db PATH]
  arc verify formal derive          --spec <file.closure.yaml|file.qnt|file.tla|trace.itf.json> [--out-story FILE] [--out-test FILE] [--lang go|rust|typescript|python] [--format json|yaml|ai-md]
  arc verify formal validate-trace  --spec <file.closure.yaml|trace.itf.json> [--story ID] [--run ID] [--trace-file FILE] [--format json|ai-md] [--db PATH]
  arc verify formal linearizability --history <ops.json|ops.jsonl> [--model register|kv|cas-ledger|lock] [--max-steps 200000] [--format json|ai-md] [--db PATH]`)
}

// cmdFormal 将 arc verify formal 二级命令分发至模型检查、测试派生、轨迹一致性与线性化入口
// 请求体
// args 子命令参数切片
// 响应体
// code 进程退出状态码
func cmdFormal(args []string) int {
	// 1. 按闭合二级命令集合分发至对应形式化处理器
	if len(args) == 0 {
		printFormalUsage()
		return 2
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "help", "--help", "-h":
		printFormalUsage()
		return 0
	case "check":
		return cmdFormalCheck(rest)
	case "gate-closure":
		return cmdFormalGateClosure(rest)
	case "derive":
		return cmdFormalDerive(rest)
	case "validate-trace":
		return cmdFormalValidateTrace(rest)
	case "linearizability":
		return cmdFormalLinearizability(rest)
	default:
		fmt.Fprintf(os.Stderr, "arc verify formal: unknown action %q\n\n", sub)
		printFormalUsage()
		return 2
	}
}

// cmdFormalCheck 对仓库或单个形式化规格运行 TLA+/Quint/Closure 模型检查并持久化不可变账本收据
// 请求体
// args 命令行参数切片
// 响应体
// code 进程退出状态码（仅PASS返回0）
func cmdFormalCheck(args []string) int {
	// 1. 解析仓库路径、显式规格路径、引擎偏好与账本路径
	fl := flag.NewFlagSet("formal check", flag.ContinueOnError)
	repoDir := fl.String("repo", ".", "repository root")
	specPath := fl.String("spec", "", "optional single .tla/.qnt/.closure.yaml/.smt2 spec path")
	apiClosurePath := fl.String("api-closure", "", "optional .api-closure.yaml manifest for zero-omission completeness gate")
	tool := fl.String("tool", "auto", "engine preference: auto | tlc | apalache | quint | closure | z3")
	timeoutSec := fl.Int("timeout", 120, "per-spec model check timeout seconds")
	format := fl.String("format", "json", "output format: json | ai-md")
	dbPath := fl.String("db", defaultVerifyDB, "ledger database path")
	pos, err := parseInterleavedFlags(fl, args)
	if err != nil {
		return 2
	}
	visited := map[string]bool{}
	fl.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})
	if len(pos) > 0 && *specPath == "" {
		*specPath = pos[0]
	}

	// 2. 执行形式化模型检查并持久化至 formal_verify_runs 账本表
	rep, err := runFormalCheck(FormalCheckOptions{
		RepoRoot:       *repoDir,
		SpecPath:       *specPath,
		APIClosurePath: *apiClosurePath,
		Tool:           *tool,
		TimeoutSec:     *timeoutSec,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "arc verify formal check: %v\n", err)
		return 1
	}
	if ledger, lErr := openStoryLedger(resolveVerifyDBPath(*dbPath, *repoDir, visited["db"])); lErr == nil {
		_ = persistFormalCheckReport(ledger, rep)
		_ = ledger.Close()
	}

	// 3. 按指定格式输出报告并返回对应退出码
	if *format == "ai-md" {
		fmt.Print(renderFormalCheckMarkdown(rep))
	} else {
		_ = emitRawJSON(json.MarshalIndent(rep, "", "  "))
	}
	if Verdict(rep.Verdict) != VerdictPass {
		return 1
	}
	return 0
}

// persistFormalCheckReport 将 FormalCheckReport 持久化为 formal_verify_runs 不可变账本收据
// 请求体
// ledger 验证账本指针
// rep 形式化检查汇总报告指针
// 响应体
// err SQL写入或序列化错误
func persistFormalCheckReport(ledger *StoryLedger, rep *FormalCheckReport) error {
	// 1. 汇总探索状态数、引擎标识并追加写入 formal_verify_runs
	statesTotal := 0
	engine := "multi"
	kind := "multi"
	specPath := rep.RepoRoot
	specSHA := rep.ReceiptSHA256
	if len(rep.Results) == 1 {
		engine = rep.Results[0].Engine
		kind = rep.Results[0].Kind
		specPath = rep.Results[0].SpecPath
		specSHA = nonEmpty(rep.Results[0].SpecSHA256, rep.ReceiptSHA256)
	}
	for _, r := range rep.Results {
		statesTotal += r.StatesExplored
	}
	rawJSON, _ := json.Marshal(rep)
	return ledger.AppendFormalRun(FormalRunRecord{
		RunID:            rep.RunID,
		RepoRoot:         rep.RepoRoot,
		SpecPath:         specPath,
		SpecSHA256:       specSHA,
		Engine:           engine,
		Kind:             kind,
		Verdict:          rep.Verdict,
		StatesExplored:   statesTotal,
		ProofsVerified:   rep.ProofsVerified,
		ProofsFailed:     rep.ProofsFailed,
		SummaryJSON:      string(rawJSON),
		SourceCommit:     rep.SourceCommit,
		SourceTreeSHA256: rep.SourceTreeSHA256,
		ReceiptSHA256:    rep.ReceiptSHA256,
		CreatedAt:        rep.CreatedAt,
	})
}

// cmdFormalGateClosure 执行 API 递归业务闭包与形式化规格/Storyline 零遗漏完整性对账闸门
// 请求体
// args 命令行参数切片
// 响应体
// code 进程退出状态码（仅 PASS 返回 0）
func cmdFormalGateClosure(args []string) int {
	// 1. 解析 API 闭包清单路径、形式化规格路径、可选 Storyline 路径与账本路径
	fl := flag.NewFlagSet("formal gate-closure", flag.ContinueOnError)
	repoDir := fl.String("repo", ".", "repository root")
	manifestPath := fl.String("manifest", "", "API business closure manifest (.api-closure.yaml | .json)")
	apiClosureAlias := fl.String("api-closure", "", "alias for --manifest")
	specPath := fl.String("spec", "", "formal spec path (.closure.yaml | .qnt | .tla)")
	storyPath := fl.String("story", "", "optional storyline path to verify 100% recursive world_flags binding")
	format := fl.String("format", "json", "output format: json | ai-md")
	dbPath := fl.String("db", defaultVerifyDB, "ledger database path")
	if _, err := parseInterleavedFlags(fl, args); err != nil {
		return 2
	}
	visited := map[string]bool{}
	fl.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})
	manifest := nonEmpty(*manifestPath, *apiClosureAlias)
	if strings.TrimSpace(manifest) == "" || strings.TrimSpace(*specPath) == "" {
		fmt.Fprintln(os.Stderr, "usage: arc verify formal gate-closure --manifest <file.api-closure.yaml> --spec <file.closure.yaml|file.qnt|file.tla> [--story FILE] [--repo DIR] [--format json|ai-md]")
		return 2
	}

	// 2. 运行 G1-G6 零遗漏对账闸门并写入 formal_verify_runs 账本收据
	rep, err := evaluateClosureCompletenessGate(ClosureGateOptions{
		RepoRoot:     *repoDir,
		ManifestPath: manifest,
		SpecPath:     *specPath,
		StoryPath:    *storyPath,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "arc verify formal gate-closure: %v\n", err)
		return 1
	}
	if ledger, lErr := openStoryLedger(resolveVerifyDBPath(*dbPath, *repoDir, visited["db"])); lErr == nil {
		_ = persistClosureGateReport(ledger, rep)
		_ = ledger.Close()
	}

	// 3. 按请求格式输出结果并返回退出码
	if *format == "ai-md" {
		fmt.Print(renderClosureCompletenessMarkdown(rep))
	} else {
		_ = emitRawJSON(json.MarshalIndent(rep, "", "  "))
	}
	if rep.Verdict != string(VerdictPass) {
		return 1
	}
	return 0
}

// cmdFormalDerive 从形式化模型自动派生 6D Storyline YAML 与多语言状态机属性测试骨架
// 请求体
// args 命令行参数切片
// 响应体
// code 进程退出状态码
func cmdFormalDerive(args []string) int {
	// 1. 解析规格路径、输出文件路径与目标测试语言
	fl := flag.NewFlagSet("formal derive", flag.ContinueOnError)
	specPath := fl.String("spec", "", "formal spec file (.closure.yaml | .qnt | .tla | .itf.json)")
	outStory := fl.String("out-story", "", "output 6D *.story.yaml file path")
	outTest := fl.String("out-test", "", "output state-machine property test file path")
	lang := fl.String("lang", "go", "target test language: go | rust | typescript | python")
	format := fl.String("format", "json", "output format: json | ai-md")
	_ = fl.String("db", defaultVerifyDB, "optional ledger path (ignored)")
	pos, err := parseInterleavedFlags(fl, args)
	if err != nil {
		return 2
	}
	if len(pos) > 0 && *specPath == "" {
		*specPath = pos[0]
	}

	// 2. 派生测试与故事线产物并按格式输出
	rep, err := deriveFormalArtifacts(FormalDeriveOptions{
		SpecPath: *specPath,
		OutStory: *outStory,
		OutTest:  *outTest,
		Language: *lang,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "arc verify formal derive: %v\n", err)
		return 1
	}
	if *format == "ai-md" {
		fmt.Printf("## Formal Derivation (`%s`, `%s`)\n- Actions Derived: **%d** · Routes Derived: **%d**\n", rep.SpecPath, rep.SpecKind, rep.ActionsDerived, rep.RoutesDerived)
		if rep.OutStory != "" {
			fmt.Printf("- Storyline Written: `%s`\n", rep.OutStory)
		}
		if rep.OutTest != "" {
			fmt.Printf("- State-Machine Test Written (`%s`): `%s`\n", rep.Language, rep.OutTest)
		}
		return 0
	}
	return emitRawJSON(json.MarshalIndent(rep, "", "  "))
}

// cmdFormalValidateTrace 对照形式化规格校验账本或 JSONL 中的真实运行步骤轨迹一致性
// 请求体
// args 命令行参数切片
// 响应体
// code 进程退出状态码（仅PASS返回0）
func cmdFormalValidateTrace(args []string) int {
	// 1. 解析规格路径、账本 story/run 或 JSONL 轨迹文件参数
	fl := flag.NewFlagSet("formal validate-trace", flag.ContinueOnError)
	specPath := fl.String("spec", "", "formal spec path (.closure.yaml | .itf.json)")
	storyID := fl.String("story", "", "story_id stored in verification ledger")
	runID := fl.String("run", "", "optional run_id inside story ledger")
	traceFile := fl.String("trace-file", "", "optional [ARC_STEP_EVIDENCE] JSONL trace file")
	format := fl.String("format", "json", "output format: json | ai-md")
	dbPath := fl.String("db", defaultVerifyDB, "ledger database path")
	if _, err := parseInterleavedFlags(fl, args); err != nil {
		return 2
	}
	if strings.TrimSpace(*specPath) == "" {
		fmt.Fprintln(os.Stderr, "arc verify formal validate-trace: --spec is required")
		return 2
	}

	// 2. 加载运行时步骤轨迹（优先 JSONL 文件，其次读取 StoryLedger 账本）
	var (
		steps       []observedTraceStep
		traceSource string
		err         error
	)
	if strings.TrimSpace(*traceFile) != "" {
		traceSource = *traceFile
		steps, err = loadObservedTracesFromJSONL(*traceFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "arc verify formal validate-trace: %v\n", err)
			return 1
		}
	} else if strings.TrimSpace(*storyID) != "" {
		traceSource = "ledger:" + *storyID
		ledger, lErr := openStoryLedger(*dbPath)
		if lErr != nil {
			fmt.Fprintf(os.Stderr, "arc verify formal validate-trace db: %v\n", lErr)
			return 1
		}
		defer ledger.Close()
		targetRun := strings.TrimSpace(*runID)
		if targetRun == "" {
			targetRun, _ = ledger.LatestRunID(*storyID)
		}
		rawTraces, tErr := ledger.ListStepTraces(*storyID, targetRun, "")
		if tErr != nil {
			fmt.Fprintf(os.Stderr, "arc verify formal validate-trace traces: %v\n", tErr)
			return 1
		}
		for _, tr := range rawTraces {
			steps = append(steps, observedTraceStep{
				StepIndex:    tr.StepNum,
				RouteID:      tr.RouteID,
				Choice:       tr.Choice,
				BeforeState:  tr.BeforeState,
				AfterState:   tr.AfterState,
				ActualStatus: tr.ActualStatus,
			})
		}
	} else {
		fmt.Fprintln(os.Stderr, "arc verify formal validate-trace: provide --trace-file or --story")
		return 2
	}

	// 3. 执行模型一致性校核并输出结果
	rep, err := validateTracesAgainstSpec(*specPath, traceSource, steps)
	if err != nil {
		fmt.Fprintf(os.Stderr, "arc verify formal validate-trace: %v\n", err)
		return 1
	}
	if *format == "ai-md" {
		fmt.Printf("## Trace Conformance (`%s` vs `%s`): **%s**\n", rep.TraceSource, rep.SpecPath, rep.Verdict)
		fmt.Printf("- Checked: **%d** · Matched: **%d** · FAIL: **%d** · SPECIFICATION_GAP: **%d**\n",
			rep.StepsChecked, rep.StepsMatched, rep.FailCount, rep.SpecGapCount)
		for _, f := range rep.Findings {
			fmt.Printf("- **[%s]** step %d (`%s`, `%s -> %s`): %s\n", f.Classification, f.StepIndex, f.Choice, f.BeforeState, f.AfterState, f.Reason)
		}
	} else {
		_ = emitRawJSON(json.MarshalIndent(rep, "", "  "))
	}
	if Verdict(rep.Verdict) != VerdictPass {
		return 1
	}
	return 0
}

// cmdFormalLinearizability 对并发操作历史文件执行纯Go Wing & Gong 线性一致性证明
// 请求体
// args 命令行参数切片
// 响应体
// code 进程退出状态码（仅PASS返回0）
func cmdFormalLinearizability(args []string) int {
	// 1. 解析历史文件路径、参考状态机模型与搜索步数预算
	fl := flag.NewFlagSet("formal linearizability", flag.ContinueOnError)
	histPath := fl.String("history", "", "concurrent operations history JSON/JSONL file")
	model := fl.String("model", "", "reference model: register | kv | cas-ledger | lock")
	maxSteps := fl.Int("max-steps", 200000, "backtracking step budget (exceeding -> BLOCKED)")
	format := fl.String("format", "json", "output format: json | ai-md")
	_ = fl.String("db", defaultVerifyDB, "optional ledger path (ignored)")
	pos, err := parseInterleavedFlags(fl, args)
	if err != nil {
		return 2
	}
	if len(pos) > 0 && *histPath == "" {
		*histPath = pos[0]
	}
	if strings.TrimSpace(*histPath) == "" {
		fmt.Fprintln(os.Stderr, "arc verify formal linearizability: --history is required")
		return 2
	}

	// 2. 加载并发历史 JSON 或 JSONL 并执行线性化证明
	raw, err := os.ReadFile(*histPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "arc verify formal linearizability: %v\n", err)
		return 1
	}
	var doc LinearizabilityHistoryFile
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, "{") {
		if err := json.Unmarshal(raw, &doc); err != nil {
			fmt.Fprintf(os.Stderr, "arc verify formal linearizability parse json: %v\n", err)
			return 1
		}
	} else if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal(raw, &doc.Operations); err != nil {
			fmt.Fprintf(os.Stderr, "arc verify formal linearizability parse array: %v\n", err)
			return 1
		}
	} else {
		for _, line := range strings.Split(trimmed, "\n") {
			l := strings.TrimSpace(line)
			if l == "" {
				continue
			}
			var op LinearizabilityOp
			if uErr := json.Unmarshal([]byte(l), &op); uErr == nil {
				doc.Operations = append(doc.Operations, op)
			}
		}
	}
	chosenModel := nonEmpty(*model, doc.Model)
	rep := verifyLinearizability(chosenModel, doc.InitialBalances, doc.Operations, *maxSteps)
	rep.HistoryPath = *histPath
	if *format == "ai-md" {
		fmt.Printf("## Linearizability Check (`%s`, model `%s`): **%s**\n", rep.HistoryPath, rep.Model, rep.Verdict)
		fmt.Printf("- Operations: **%d** · Search Steps: **%d**\n", rep.TotalOps, rep.SearchSteps)
		if len(rep.WitnessOrder) > 0 {
			fmt.Printf("- Witness Order: `%s`\n", strings.Join(rep.WitnessOrder, " -> "))
		}
		if rep.Reason != "" {
			fmt.Printf("- Reason: **%s**\n", rep.Reason)
		}
	} else {
		_ = emitRawJSON(json.MarshalIndent(rep, "", "  "))
	}
	if Verdict(rep.Verdict) != VerdictPass {
		return 1
	}
	return 0
}

// cmdAuditTests 执行内置零依赖反假绿与测试含金量静态门禁审计
// 请求体
// args 命令行参数切片
// 响应体
// code 进程退出状态码（仅PASS返回0）
func cmdAuditTests(args []string) int {
	// 1. 解析仓库路径与输出格式参数
	fl := flag.NewFlagSet("audit-tests", flag.ContinueOnError)
	repoDir := fl.String("repo", ".", "repository root")
	format := fl.String("format", "json", "output format: json | ai-md")
	_ = fl.String("db", defaultVerifyDB, "optional ledger path (ignored)")
	pos, err := parseInterleavedFlags(fl, args)
	if err != nil {
		return 2
	}
	if len(pos) > 0 && *repoDir == "." {
		*repoDir = pos[0]
	}

	// 2. 运行测试含金量审计并输出报告与退出码
	rep, err := auditRepoTestQuality(*repoDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "arc verify audit-tests: %v\n", err)
		return 1
	}
	if *format == "ai-md" {
		fmt.Print(renderTestQualityMarkdown(rep))
	} else {
		_ = emitRawJSON(json.MarshalIndent(rep, "", "  "))
	}
	if Verdict(rep.Verdict) != VerdictPass {
		return 1
	}
	return 0
}
