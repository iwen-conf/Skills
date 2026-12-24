package main

import (
	"fmt"
	"os/exec"
	"slices"
	"strings"
)

// detectExtendedLanguage 识别主扫描器之外的移动端与脚本扩展语言（kotlin/arkts）
// 请求体
// ext 小写文件扩展名（含点号）
// 响应体
// lang 规范化语言标识（未命中返回空串）
func detectExtendedLanguage(ext string) string {
	// 1. 映射 Android Kotlin 与 HarmonyOS ArkTS 源码扩展名
	switch ext {
	case ".kt", ".kts":
		return "kotlin"
	case ".ets":
		return "arkts"
	default:
		return ""
	}
}

// scanExtendedRepoArtifacts 扫描仓库中的形式化模型(.tla/.qnt/.closure.yaml)、API契约、SQL迁移与UI组件资产
// 请求体
// rel 仓库相对路径
// lowRel 小写仓库相对路径
// lowBase 小写文件名
// ext 小写扩展名
// addHarness 夹具记录回调
// addSignal 风险信号记录回调
// 响应体
// 无
func scanExtendedRepoArtifacts(
	rel, lowRel, lowBase, ext string,
	addHarness func(key, path string),
	addSignal func(sig, evidence, file string, line int),
) {
	// 1. 识别 TLA+/Quint/业务闭环状态模型文件与 Z3 SMT-LIB2 (.smt2) 关键逻辑证明文件
	if ext == ".tla" || ext == ".qnt" || strings.HasSuffix(lowBase, ".closure.yaml") || strings.HasSuffix(lowBase, ".closure.yml") {
		addHarness("formal_spec", rel)
		addSignal("has_formal_spec", "formal spec "+rel, rel, 1)
		addSignal("has_state_machine_or_protocol", "formal state model "+rel, rel, 1)
	}
	if ext == ".smt2" {
		addHarness("z3_smt", rel)
		addSignal("has_formal_harness", "z3 smt2 proof "+rel, rel, 1)
	}
	// 2. 识别 OpenAPI/Swagger/Protobuf 契约与 Buf 配置
	if lowBase == "openapi.yaml" || lowBase == "openapi.yml" || lowBase == "openapi.json" ||
		lowBase == "swagger.yaml" || lowBase == "swagger.json" || lowBase == "buf.yaml" || ext == ".proto" {
		addHarness("api_contract", rel)
		addSignal("has_api_contract", "api contract "+rel, rel, 1)
	}
	// 3. 识别 SQL 迁移脚本与 Prisma Schema
	if ext == ".sql" || lowBase == "schema.prisma" {
		addHarness("sql_migrations", rel)
		addSignal("has_sql_or_migration", "sql/schema artifact "+rel, rel, 1)
		addSignal("has_persistence_or_tx", "database schema "+rel, rel, 1)
	}
	// 4. 识别 Web 与移动端 UI 组件文件及无障碍测试入口
	if ext == ".tsx" || ext == ".jsx" || ext == ".vue" || ext == ".astro" || ext == ".ets" {
		addSignal("has_ui_components", "ui component "+rel, rel, 1)
	}
	if strings.Contains(lowRel, "a11y") || strings.Contains(lowRel, "visual") || strings.Contains(lowRel, "playwright") {
		addHarness("ui_a11y", rel)
	}
}

// scanExtendedCodeSignals 扫描源码中的分布式共识、异步定时器、事务持久化、外部RPC及高级测试夹具信号
// 请求体
// lang 编程语言标识
// rel 仓库相对路径
// text 源码全文
// isTest 是否为测试文件
// addHarness 夹具记录回调
// addSignal 风险信号记录回调
// 响应体
// 无
func scanExtendedCodeSignals(
	lang, rel, text string,
	isTest bool,
	addHarness func(key, path string),
	addSignal func(sig, evidence, file string, line int),
) {
	// 1. 逐行扫描分布式/事务/定时/RPC风险信号与仿真、故障注入、线性化、形式化夹具
	lines := strings.Split(text, "\n")
	for idx, line := range lines {
		ln := idx + 1
		trimmed := strings.TrimSpace(line)
		low := strings.ToLower(trimmed)
		if isPureCommentLine(lang, trimmed) {
			if lang == "python" && (strings.Contains(low, "post:") || strings.Contains(low, "pre:")) {
				addHarness("py_crosshair", rel)
				addSignal("has_formal_harness", trimmed, rel, ln)
			}
			continue
		}
		if isTest {
			if strings.Contains(low, "porcupine") || strings.Contains(low, "linearizab") || strings.Contains(low, "stateright") {
				addHarness("linearizability", rel)
				addHarness(lang+":linearizability", rel)
			}
			if strings.Contains(low, "synctest") || strings.Contains(low, "turmoil") || strings.Contains(low, "madsim") || strings.Contains(low, "simulation") || strings.Contains(low, "usefaketimers") {
				addHarness("simulation", rel)
				addHarness(lang+":simulation", rel)
			}
			if strings.Contains(low, "failpoint") || strings.Contains(low, "chaos") || strings.Contains(low, "crashrecovery") || strings.Contains(low, "fault") {
				addHarness("fault_injection", rel)
				addHarness(lang+":fault_injection", rel)
			}
			if strings.Contains(low, "axebuilder") || strings.Contains(low, "performaccessibilityaudit") || strings.Contains(low, "roborazzi") {
				addHarness("ui_a11y", rel)
			}
			if lang == "go" && (strings.Contains(trimmed, "TestFormal") || strings.Contains(trimmed, "TestProof")) {
				addHarness("go_formal", rel)
				addSignal("has_formal_harness", trimmed, rel, ln)
			}
			if lang == "typescript" && strings.Contains(low, "formal") && (strings.Contains(trimmed, "test(") || strings.Contains(trimmed, "it(")) {
				addHarness("ts_formal", rel)
				addSignal("has_formal_harness", trimmed, rel, ln)
			}
			continue
		}
		if strings.Contains(low, "raft") || strings.Contains(low, "consensus") || strings.Contains(low, "lease") ||
			strings.Contains(low, "distributed") || strings.Contains(low, "outbox") || strings.Contains(low, "idempotency") ||
			strings.Contains(low, "saga") {
			addSignal("has_distributed_or_consensus", trimmed, rel, ln)
		}
		if strings.Contains(low, "time.after") || strings.Contains(low, "newticker") || strings.Contains(low, "settimeout") ||
			strings.Contains(low, "backoff") || strings.Contains(low, "retry") || strings.Contains(low, "cron") {
			addSignal("has_async_timer_or_retry", trimmed, rel, ln)
		}
		if strings.Contains(low, "begintx") || strings.Contains(low, "txmanager") || strings.Contains(low, "for update") ||
			strings.Contains(low, "sql.db") || strings.Contains(low, "pgxpool") || strings.Contains(low, "prisma.") {
			addSignal("has_persistence_or_tx", trimmed, rel, ln)
		}
		if strings.Contains(low, "grpc") || strings.Contains(low, "kafka") || strings.Contains(low, "rabbitmq") ||
			strings.Contains(low, "nats") || strings.Contains(low, "webhook") || strings.Contains(low, "http.client") {
			addSignal("has_external_rpc_or_mq", trimmed, rel, ln)
		}
		if lang == "python" && (strings.Contains(low, "@icontract.") || strings.Contains(low, "@deal.")) {
			addHarness("py_crosshair", rel)
			addSignal("has_formal_harness", trimmed, rel, ln)
		}
	}
}

// probeExtendedToolBins 在工具探针缓存中补充探测形式化、契约、SQL、移动端与内置自宿主引擎
// 请求体
// cache 工具探针缓存指针
// 响应体
// 无
func probeExtendedToolBins(cache *toolProbeCache) {
	// 1. 登记零外部依赖的内置自宿主审计与形式化入口
	if cache == nil {
		return
	}
	cache.binAvailable["arc-test-quality-audit"] = true
	cache.binVersion["arc-test-quality-audit"] = "builtin-arc-verify"
	cache.binAvailable["arc-formal-check"] = true
	cache.binVersion["arc-formal-check"] = "builtin-arc-verify"

	// 2. 扫描扩展形式化、API契约、SQL审计与移动端CLI二进制
	extraBins := []string{
		"z3", "tlc", "apalache-mc", "quint", "java", "crosshair",
		"vp", "bun", "schemathesis", "oasdiff", "buf", "squawk", "sqlfluff",
		"gradle", "detekt", "hvigorw", "codelinter",
	}
	for _, bin := range extraBins {
		if p, err := exec.LookPath(bin); err == nil {
			cache.binAvailable[bin] = true
			cache.binVersion[bin] = p
		}
	}
}

// isBuiltinSelfHostedTool 判断工具标识是否为 arc-verify 进程内直接执行的自宿主验证引擎
// 请求体
// toolName 工具名称或探测二进制名
// 响应体
// builtin 若属于内置自宿主工具返回true
func isBuiltinSelfHostedTool(toolName string) bool {
	// 1. 匹配内置反假绿门禁与形式化模型检查入口
	switch strings.TrimSpace(toolName) {
	case "arc-test-quality-audit", "arc-formal-check", "arc-formal-z3":
		return true
	default:
		return false
	}
}

// evaluateTechniqueForLanguages 在单语言或全栈多语言模式下为单项测试技术装配所有匹配语言子目标
// 请求体
// spec 测试技术规格
// targetLangs 计划覆盖的全部有序目标语言列表
// maxTier 最高优先级上限
// opts 计划生成选项
// profile 仓库剖析画像指针
// sigMap 已命中风险信号映射
// cache 工具探针缓存指针
// 响应体
// item 装配完成且含多语言子目标明细的计划条目
func evaluateTechniqueForLanguages(
	spec CodeTechniqueSpec,
	targetLangs []string,
	maxTier CodePriorityTier,
	opts CodePlanOptions,
	profile *RepoCodeProfile,
	sigMap map[string]bool,
	cache *toolProbeCache,
) PlannedTechnique {
	// 1. 若仅单语言或未探测到多语言，复用原有单语言评估逻辑确保完全兼容
	if len(targetLangs) <= 1 {
		singleLang := "rust"
		if len(targetLangs) == 1 {
			singleLang = targetLangs[0]
		}
		return evaluateTechniqueForPlan(spec, singleLang, maxTier, opts, profile, sigMap, cache)
	}

	// 2. 针对多语言全栈仓库，检查 multi 通用适配器或按语言收集全部匹配适配器
	var matchedLangs []string
	var matchedAdapters []CodeToolAdapter
	hasMultiOnly := len(spec.Tools) == 1 && spec.Tools[0].Language == "multi"
	if hasMultiOnly {
		matchedLangs = []string{"multi"}
		matchedAdapters = []CodeToolAdapter{spec.Tools[0]}
	} else {
		for _, lang := range targetLangs {
			for _, tool := range spec.Tools {
				if tool.Language == lang {
					matchedLangs = append(matchedLangs, lang)
					matchedAdapters = append(matchedAdapters, tool)
					break
				}
			}
		}
		if len(matchedAdapters) == 0 {
			for _, tool := range spec.Tools {
				if tool.Language == "multi" {
					matchedLangs = []string{"multi"}
					matchedAdapters = []CodeToolAdapter{tool}
					break
				}
			}
		}
	}
	if len(matchedAdapters) == 0 {
		return PlannedTechnique{
			Index:             spec.Index,
			TechniqueID:       spec.ID,
			ChineseName:       spec.ChineseName,
			EnglishName:       spec.EnglishName,
			Priority:          spec.Priority,
			EffectivePriority: spec.Priority,
			TopOverlooked:     spec.TopOverlooked,
			Status:            SelectNotApplicable,
			Language:          strings.Join(targetLangs, "+"),
			FailureCriteria:   spec.FailureCriteria,
			ReportFormats:     spec.ReportFormats,
			EvidencePath:      spec.EvidenceStorage.ArtifactDirTemplate,
			Reason:            fmt.Sprintf("technique %s does not target %s", spec.ID, strings.Join(targetLangs, "+")),
		}
	}
	if len(matchedAdapters) == 1 {
		return evaluateTechniqueForPlan(spec, matchedLangs[0], maxTier, opts, profile, sigMap, cache)
	}

	// 3. 合并多个语言子目标的工具可用性、夹具状态与复合命令（非Strict模式下跳过无专项夹具语言以防0用例误阻塞）
	item := PlannedTechnique{
		Index:             spec.Index,
		TechniqueID:       spec.ID,
		ChineseName:       spec.ChineseName,
		EnglishName:       spec.EnglishName,
		Priority:          spec.Priority,
		EffectivePriority: spec.Priority,
		TopOverlooked:     spec.TopOverlooked,
		Language:          strings.Join(matchedLangs, "+"),
		ToolAvailable:     true,
		HarnessReady:      true,
		FailureCriteria:   spec.FailureCriteria,
		ReportFormats:     spec.ReportFormats,
		EvidencePath:      spec.EvidenceStorage.ArtifactDirTemplate,
	}
	var allTargets []PlannedLanguageTarget
	readyCount := 0
	for i, adapter := range matchedAdapters {
		lang := matchedLangs[i]
		avail, _ := probeAdapterAvailability(adapter, cache)
		resolvedCmd, resolvedTool, resolvedAvail := resolveDynamicToolCommand(spec.ID, lang, adapter, profile, cache, avail)
		harnessReady := true
		if adapter.RequiresHarness {
			item.HarnessRequired = true
			harnessReady = isLanguageHarnessReady(profile, lang, adapter.HarnessKey)
			if !harnessReady && spec.ID == "property" && isLanguageHarnessReady(profile, lang, "proptest") {
				harnessReady = true
			}
			if !harnessReady && spec.ID == "formal_verification" && (isLanguageHarnessReady(profile, lang, "z3_smt") ||
				(lang == "go" && isLanguageHarnessReady(profile, lang, "go_formal")) ||
				(lang == "typescript" && isLanguageHarnessReady(profile, lang, "ts_formal"))) {
				harnessReady = true
			}
		}
		if harnessReady {
			readyCount++
		}
		targetMissing := ""
		if !resolvedAvail {
			targetMissing = fmt.Sprintf("[%s] missing tool: %s", lang, resolvedTool)
		} else if adapter.RequiresHarness && !harnessReady {
			targetMissing = fmt.Sprintf("[%s] %s", lang, adapter.HarnessHint)
		}
		allTargets = append(allTargets, PlannedLanguageTarget{
			Language:            lang,
			ToolName:            resolvedTool,
			Command:             resolvedCmd,
			ToolAvailable:       resolvedAvail,
			HarnessRequired:     adapter.RequiresHarness,
			HarnessReady:        harnessReady,
			MissingPrerequisite: targetMissing,
			InstallHint:         adapter.InstallHint,
		})
	}
	var (
		selectedTargets []PlannedLanguageTarget
		activeLangs     []string
		toolNames       []string
		cmds            []string
		missingList     []string
		installHints    []string
	)
	filterPartial := item.HarnessRequired && !opts.Strict && readyCount > 0 && readyCount < len(allTargets)
	for _, t := range allTargets {
		if filterPartial && !t.HarnessReady {
			continue
		}
		selectedTargets = append(selectedTargets, t)
		activeLangs = append(activeLangs, t.Language)
		toolNames = append(toolNames, t.Language+":"+t.ToolName)
		cmds = append(cmds, "("+t.Command+")")
		if !t.ToolAvailable {
			item.ToolAvailable = false
			missingList = append(missingList, t.MissingPrerequisite)
			if t.InstallHint != "" {
				installHints = append(installHints, fmt.Sprintf("[%s] %s", t.Language, t.InstallHint))
			}
		} else if t.HarnessRequired && !t.HarnessReady {
			item.HarnessReady = false
			missingList = append(missingList, t.MissingPrerequisite)
		}
	}
	item.Targets = selectedTargets
	if len(activeLangs) > 0 {
		item.Language = strings.Join(activeLangs, "+")
	}
	item.ToolName = strings.Join(toolNames, " + ")
	item.Command = strings.Join(cmds, " && ")
	item.InstallHint = strings.Join(installHints, "; ")

	// 4. 聚合触发信号、风险提级与调度状态决策
	for _, sig := range spec.TriggerSignals {
		if sigMap[sig] {
			item.TriggeredBy = append(item.TriggeredBy, sig)
		}
	}
	if !opts.DisableRiskPromotion {
		for _, rSig := range spec.RiskPromoteSignals {
			if sigMap[rSig] {
				item.PromotedByRisk = true
				item.EffectivePriority = TierP0
				if !slices.Contains(item.TriggeredBy, rSig) {
					item.TriggeredBy = append(item.TriggeredBy, rSig)
				}
			}
		}
	}
	applicable := len(item.TriggeredBy) > 0 || spec.Priority == TierP0
	if !applicable && !opts.IncludeAllApplicable {
		item.Status = SelectNotApplicable
		item.Reason = "no matching repository trigger signals"
		return item
	}
	withinTier := opts.IncludeAllApplicable || tierRank(spec.Priority) <= tierRank(maxTier) || item.PromotedByRisk
	if !withinTier {
		if spec.TopOverlooked && len(item.TriggeredBy) > 0 {
			item.Status = SelectRecommended
			item.Reason = "top overlooked technique matched signals (" + strings.Join(item.TriggeredBy, ", ") + ")"
			item.MissingPrerequisite = strings.Join(missingList, "; ")
			return item
		}
		item.Status = SelectDeferred
		item.Reason = fmt.Sprintf("tier %s exceeds requested max_tier %s", spec.Priority, maxTier)
		return item
	}
	if item.HarnessRequired && !item.HarnessReady && !opts.Strict && (!item.PromotedByRisk || opts.Profile == ProfileStandard) {
		item.Status = SelectRecommended
		item.MissingPrerequisite = strings.Join(missingList, "; ")
		item.Reason = "harness not yet authored across all languages; add harness to enforce in gate"
		return item
	}
	item.Status = SelectRequired
	item.MissingPrerequisite = strings.Join(missingList, "; ")
	if item.PromotedByRisk {
		item.Reason = "risk-promoted to P0 across " + item.Language + " due to " + strings.Join(item.TriggeredBy, ", ")
	} else if len(item.TriggeredBy) > 0 {
		item.Reason = "selected across " + item.Language + " by tier " + string(spec.Priority) + " (" + strings.Join(item.TriggeredBy, ", ") + ")"
	} else {
		item.Reason = "P0 baseline requirement across " + item.Language
	}
	return item
}
