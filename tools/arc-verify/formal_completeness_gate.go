package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	reInlineWaive   = regexp.MustCompile(`(?i)@waive\s+target\s*=\s*"?([^"\s]+)"?\s+reason\s*=\s*"?([^"\r\n]+)"?`)
	reQntTlaAction  = regexp.MustCompile(`(?m)^\s*(?:action\s+([A-Za-z_][A-Za-z0-9_]*)\s*=|([A-Z][A-Za-z0-9_]*)\s*==)`)
	reQntTlaVarDecl = regexp.MustCompile(`(?m)^\s*(?:var\s+([A-Za-z_][A-Za-z0-9_]*)\s*:|VARIABLES\s+(.+)$)`)
)

// formalSpecCoverageView 汇总不同格式形式化规格（.closure.yaml/.qnt/.tla）的可对账符号与语义集合
type formalSpecCoverageView struct {
	// SpecKind 规格类别（closure | quint | tla）
	SpecKind string
	// RawLower 小写原文（用于 .qnt/.tla 标识与状态值覆盖检索）
	RawLower string
	// ClosureModel 解析后的 .closure.yaml 强类型模型指针（非 closure 时为 nil）
	ClosureModel *closureModelYAML
	// EntityTokens 规格中已建模的实体/表/变量/资源名称集合（小写归一化）
	EntityTokens map[string]bool
	// StateTokens 规格中已声明的枚举状态集合（小写）
	StateTokens map[string]bool
	// EventAndActionTokens 规格中已声明的事件与动作名称集合（小写归一化）
	EventAndActionTokens map[string]bool
	// HasExceptionPath 是否具备异常退出、失败/取消或冲突处理路径
	HasExceptionPath bool
	// HasCycleTermination 是否具备 R13 terminates_by 或活性终止属性
	HasCycleTermination bool
	// ValidWaivers 合法的非空理由豁免目标集合（小写归一化）
	ValidWaivers map[string]string
	// EmptyReasonWaivers 缺少理由的非法豁免目标列表
	EmptyReasonWaivers []string
}

// evaluateClosureCompletenessGate 对照 API 递归业务闭包清单与形式化规格执行 G1-G6 零遗漏完整性对账闸门
// 请求体
// opts 对账闸门配置参数（清单路径、形式化规格路径与可选 Storyline 路径）
// 响应体
// report 包含总义务数、覆盖数、豁免数及全部缺口分类的报告指针
// err 读取或解析文件失败错误
func evaluateClosureCompletenessGate(opts ClosureGateOptions) (*ClosureCompletenessReport, error) {
	// 1. 解析路径、加载 API 闭包清单与形式化规格并抽取统一覆盖视图
	absRoot := canonicalRepoRoot(nonEmpty(opts.RepoRoot, "."))
	manifestPath := resolvePathUnder(absRoot, opts.ManifestPath)
	specPath := resolvePathUnder(absRoot, opts.SpecPath)
	manifestRaw, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, fmt.Errorf("read api-closure manifest %s: %w", manifestPath, err)
	}
	var manifest APIClosureManifest
	if strings.HasSuffix(strings.ToLower(manifestPath), ".json") {
		if err := json.Unmarshal(manifestRaw, &manifest); err != nil {
			return nil, fmt.Errorf("parse json manifest %s: %w", manifestPath, err)
		}
	} else {
		if err := yaml.Unmarshal(manifestRaw, &manifest); err != nil {
			return nil, fmt.Errorf("parse yaml manifest %s: %w", manifestPath, err)
		}
	}
	specRaw, err := os.ReadFile(specPath)
	if err != nil {
		return nil, fmt.Errorf("read formal spec %s: %w", specPath, err)
	}
	view, err := buildFormalSpecCoverageView(specPath, specRaw)
	if err != nil {
		return nil, err
	}

	rep := &ClosureCompletenessReport{
		RunID:            newFormalRunID(),
		Scope:            "single_spec",
		RepoRoot:         absRoot,
		ManifestPath:     relSlash(absRoot, manifestPath),
		ManifestSHA256:   sha256Hex(manifestRaw),
		SpecPath:         relSlash(absRoot, specPath),
		SpecSHA256:       sha256Hex(specRaw),
		SpecKind:         view.SpecKind,
		Verdict:          string(VerdictPass),
		SourceCommit:     currentGitHead(absRoot),
		SourceTreeSHA256: sourceWorktreeDigestExcluding(absRoot, ""),
		CreatedAt:        nowUTC(),
	}
	if strings.TrimSpace(opts.StoryPath) != "" {
		rep.StoryPath = relSlash(absRoot, resolvePathUnder(absRoot, opts.StoryPath))
	}

	addGap := func(g ClosureCompletenessGap) {
		rep.Gaps = append(rep.Gaps, g)
		if g.Classification == string(VerdictFail) {
			rep.FailCount++
		} else {
			rep.SpecGapCount++
		}
	}
	isWaived := func(keys ...string) bool {
		for _, k := range keys {
			nk := normalizeGateToken(k)
			if nk == "" {
				continue
			}
			if _, ok := view.ValidWaivers[nk]; ok {
				return true
			}
		}
		return false
	}

	// 2. 拒绝任何空理由豁免（严禁静默豁免制造假绿）
	for _, badTarget := range view.EmptyReasonWaivers {
		rep.TotalObligations++
		addGap(ClosureCompletenessGap{
			Category:       "INVALID_WAIVER",
			Classification: string(VerdictFail),
			Target:         badTarget,
			Detail:         fmt.Sprintf("豁免目标 %q 缺少非空业务 reason", badTarget),
			Remediation:    "为该豁免补充明确业务理由，或将目标补录进形式化规格",
		})
	}

	// 3. G1：核对所有产生状态变更或派发事件的叶子业务节点均被形式化规格纳管
	for _, leaf := range manifest.LeafNodes {
		if !leaf.Mutating {
			continue
		}
		rep.TotalObligations++
		if isWaived(leaf.NodeID, leaf.Symbol) {
			rep.WaivedObligations++
			continue
		}
		if view.coversLeafNode(leaf) {
			rep.CoveredObligations++
			continue
		}
		addGap(ClosureCompletenessGap{
			Category:       "UNCOVERED_LEAF_STATE",
			Classification: "SPECIFICATION_GAP",
			Target:         leaf.NodeID + " (" + leaf.Symbol + ")",
			File:           leaf.File,
			Line:           leaf.Line,
			TxScopeID:      leaf.TxScopeID,
			Detail:         fmt.Sprintf("最深层变更叶子业务 %q (%s:%d) 未在形式化规格中纳管", leaf.Symbol, leaf.File, leaf.Line),
			Remediation:    "在形式化模型中补齐对应实体/状态变量/动作，或在 code_bindings.leaf_nodes / waivers 中显式声明",
		})
	}

	// 4. G2：核对所有逐层 DB 写操作、锁/配额变异及具体 CAS 状态跃迁条件均被纳管
	seenMutKey := map[string]bool{}
	for _, entry := range manifest.Entries {
		for _, node := range entry.OrderedChain {
			for _, acc := range node.DBAccesses {
				if !isMutatingDBOp(acc.Operation) {
					continue
				}
				mKey := acc.Table + "|" + acc.Operation + "|" + acc.TransitionTo
				if seenMutKey[mKey] {
					continue
				}
				seenMutKey[mKey] = true
				rep.TotalObligations++
				if isWaived(acc.Table, acc.Table+"."+acc.TransitionTo, node.NodeID) {
					rep.WaivedObligations++
					continue
				}
				if !view.coversDBTable(acc.Table) {
					addGap(ClosureCompletenessGap{
						Category:       "UNCOVERED_DB_MUTATION",
						Classification: "SPECIFICATION_GAP",
						Target:         acc.Table + " (" + acc.Operation + ")",
						File:           acc.File,
						Line:           acc.Line,
						TxScopeID:      node.TxScopeID,
						Detail:         fmt.Sprintf("数据库/锁变更 %s %s (%s:%d) 未在形式化规格中建模", acc.Operation, acc.Table, acc.File, acc.Line),
						Remediation:    "在 entities/variables/resources 或 code_bindings.entities 中声明该表与状态列",
					})
					continue
				}
				if acc.Operation == "CAS_UPDATE" && acc.TransitionTo != "" && !strings.HasPrefix(acc.TransitionTo, "$") && !strings.HasPrefix(acc.TransitionTo, "?") {
					if !view.coversStateTransition(acc.Table, acc.CASExpectedFrom, acc.TransitionTo) {
						addGap(ClosureCompletenessGap{
							Category:       "UNCOVERED_CAS_TRANSITION",
							Classification: "SPECIFICATION_GAP",
							Target:         fmt.Sprintf("%s: %s -> %s", acc.Table, strings.Join(acc.CASExpectedFrom, "|"), acc.TransitionTo),
							File:           acc.File,
							Line:           acc.Line,
							TxScopeID:      node.TxScopeID,
							Detail:         fmt.Sprintf("代码 CAS 状态跃迁 %s (%v -> %s) 缺失于形式化规格状态转移表", acc.Table, acc.CASExpectedFrom, acc.TransitionTo),
							Remediation:    "在对应实体的 states/transitions 中补齐该 CAS 合法起始态到目标态流转",
						})
						continue
					}
				}
				rep.CoveredObligations++
			}
		}
	}

	// 5. G3：核对每个变更事务域及节点的异常回滚分支均在形式化模型中存在异常/冲突出口
	seenRollback := map[string]bool{}
	for _, ts := range manifest.TxScopes {
		if len(ts.RollbackBranches) == 0 {
			continue
		}
		if seenRollback[ts.ScopeID] {
			continue
		}
		seenRollback[ts.ScopeID] = true
		rep.TotalObligations++
		if isWaived(ts.ScopeID, "rollback:"+ts.ScopeID) {
			rep.WaivedObligations++
			continue
		}
		if view.coversRollbackScope(ts) {
			rep.CoveredObligations++
			continue
		}
		addGap(ClosureCompletenessGap{
			Category:       "UNCOVERED_ROLLBACK_BRANCH",
			Classification: "SPECIFICATION_GAP",
			Target:         fmt.Sprintf("%s rollback=[%s]", ts.ScopeID, strings.Join(ts.RollbackBranches, ",")),
			File:           ts.File,
			Line:           ts.Line,
			TxScopeID:      ts.ScopeID,
			Detail:         fmt.Sprintf("原子事务 %s 存在异常回滚出口 %v，但形式化规格缺少异常流转或回滚声明", ts.ScopeID, ts.RollbackBranches),
			Remediation:    "在形式化规格中为该业务补齐 kind: exception 异常流转、race_policy 或 tx_scopes.rollback_on",
		})
	}

	// 6. G4：核对每个跨事务/提交后异步切分点均被显式纳管并开启 R21 崩溃交错检查，且多表原子事务已聚合
	nonWaivedSplits := 0
	for _, sp := range manifest.CrossTxSplits {
		rep.TotalObligations++
		if isWaived(sp.SplitID, sp.ToTarget) {
			rep.WaivedObligations++
			continue
		}
		nonWaivedSplits++
		if view.coversCrossTxSplit(sp) {
			rep.CoveredObligations++
			continue
		}
		addGap(ClosureCompletenessGap{
			Category:       "UNCOVERED_CROSS_TX_SPLIT",
			Classification: "SPECIFICATION_GAP",
			Target:         sp.SplitID + " (" + sp.Kind + " -> " + sp.ToTarget + ")",
			File:           sp.File,
			Line:           sp.Line,
			TxScopeID:      sp.FromTxScopeID,
			Detail:         fmt.Sprintf("跨事务/提交后切分点 %s (%s -> %s) 未映射为独立的交错事件或动作", sp.SplitID, sp.Kind, sp.ToTarget),
			Remediation:    "在形式化规格中将其建为独立事件/Step 或在 code_bindings.cross_tx_splits 中显式绑定",
		})
	}
	if nonWaivedSplits > 0 && view.SpecKind == "closure" && view.ClosureModel != nil {
		rep.TotalObligations++
		if isWaived("R21_CRASH_MODE", "simulate_crash_mid_cascade") {
			rep.WaivedObligations++
		} else if view.ClosureModel.ModelOptions.SimulateCrashMidCascade {
			rep.CoveredObligations++
		} else {
			addGap(ClosureCompletenessGap{
				Category:       "UNCOVERED_CROSS_TX_SPLIT",
				Classification: string(VerdictFail),
				Target:         "model_options.simulate_crash_mid_cascade",
				Detail:         fmt.Sprintf("API 闭包存在 %d 处跨事务/提交后切分点，但 .closure.yaml 未开启 model_options.simulate_crash_mid_cascade: true", nonWaivedSplits),
				Remediation:    "在 .closure.yaml 添加 model_options: { interleave_internal: true, simulate_crash_mid_cascade: true } 覆盖 R21 半途崩溃验证",
			})
		}
	}
	// 检查多表原子事务在开启交错模式时是否已通过 tx_scopes 聚合防状态空间爆炸
	if view.SpecKind == "closure" && view.ClosureModel != nil && (view.ClosureModel.ModelOptions.InterleaveInternal || view.ClosureModel.ModelOptions.SimulateCrashMidCascade) {
		for _, ts := range manifest.TxScopes {
			if len(ts.TouchedTables) < 2 {
				continue
			}
			modeledInTx := 0
			for _, tbl := range ts.TouchedTables {
				if view.hasModeledClosureEntity(tbl) {
					modeledInTx++
				}
			}
			if modeledInTx < 2 {
				continue
			}
			rep.TotalObligations++
			if isWaived(ts.ScopeID, "tx_scopes:"+ts.ScopeID) || len(view.ClosureModel.TxScopes) > 0 || view.hasPerTransitionTxScope() {
				if len(view.ClosureModel.TxScopes) > 0 || view.hasPerTransitionTxScope() {
					rep.CoveredObligations++
				} else {
					rep.WaivedObligations++
				}
			} else {
				addGap(ClosureCompletenessGap{
					Category:       "UNAGGREGATED_ATOMIC_TX",
					Classification: "SPECIFICATION_GAP",
					Target:         ts.ScopeID,
					File:           ts.File,
					Line:           ts.Line,
					TxScopeID:      ts.ScopeID,
					Detail:         fmt.Sprintf("同一原子事务 %s 同时更新 %d 张已建模表 (%v)，但 .closure.yaml 未用 tx_scopes 聚合为单个原子 Action", ts.ScopeID, modeledInTx, ts.TouchedTables),
					Remediation:    "在 .closure.yaml 中添加 tx_scopes 将同一 TxManager 内的确定性写入聚合为单个原子步骤，避免产生虚假中间崩溃态与状态空间爆炸",
				})
			}
		}
	}

	// 7. G5：核对每个检出的业务/事件闭环边均声明了 R13 terminates_by 或活性终止约束
	for _, cy := range manifest.CycleEdges {
		rep.TotalObligations++
		if isWaived(cy.CycleID, cy.ToSymbol) {
			rep.WaivedObligations++
			continue
		}
		if view.HasCycleTermination {
			rep.CoveredObligations++
			continue
		}
		addGap(ClosureCompletenessGap{
			Category:       "UNCOVERED_CYCLE_TERMINATION",
			Classification: "SPECIFICATION_GAP",
			Target:         cy.CycleID + " (" + cy.FromNodeID + " -> " + cy.ToSymbol + ")",
			File:           cy.File,
			Line:           cy.Line,
			Detail:         fmt.Sprintf("业务/事件闭环 %s -> %s 未在形式化规格中声明 terminates_by (R13) 或活性终止约束", cy.FromNodeID, cy.ToSymbol),
			Remediation:    "在对应环路流转补充 terminates_by 终止条件，或在 .qnt/.tla 中声明 temporal eventually 活性约束",
		})
	}

	// 8. G6：拦截所有未消解动态派发边，并在提供 --story 时核对 100% 递归 world_flags 绑定
	for _, ue := range manifest.UnresolvedEdges {
		rep.TotalObligations++
		if isWaived(ue.EdgeID, ue.CallExpr) {
			rep.WaivedObligations++
			continue
		}
		if view.hasResolvedDynamicEdge(ue.CallExpr, ue.EdgeID) {
			rep.CoveredObligations++
			continue
		}
		addGap(ClosureCompletenessGap{
			Category:       "UNRESOLVED_DYNAMIC_EDGE",
			Classification: "SPECIFICATION_GAP",
			Target:         ue.EdgeID + " (" + ue.CallExpr + ")",
			File:           ue.File,
			Line:           ue.Line,
			Detail:         fmt.Sprintf("动态派发边 %q (%s:%d) 无法静态唯一确定：%s（候选：%v）", ue.CallExpr, ue.File, ue.Line, ue.Reason, ue.Candidates),
			Remediation:    "在 code_bindings.resolved_dynamic_edges 显式绑定目标实现、通过运行时 [ARC_STEP_EVIDENCE] trace 补齐，或填写带理由的 waivers",
		})
	}
	if strings.TrimSpace(opts.StoryPath) != "" {
		storyPath := resolvePathUnder(absRoot, opts.StoryPath)
		story, sErr := loadStoryline(storyPath)
		if sErr != nil {
			return nil, fmt.Errorf("load storyline %s: %w", storyPath, sErr)
		}
		bound := map[string]bool{}
		for k, v := range story.WorldFlags {
			bound[strings.ToLower(strings.TrimSpace(k))] = true
			bound[strings.ToLower(strings.TrimSpace(v))] = true
			if dot := strings.IndexByte(v, '.'); dot > 0 {
				bound[strings.ToLower(strings.TrimSpace(v[:dot]))] = true
			}
		}
		var flagKeys []string
		for k := range manifest.SuggestedWorldFlags {
			flagKeys = append(flagKeys, k)
		}
		sort.Strings(flagKeys)
		for _, fk := range flagKeys {
			src := manifest.SuggestedWorldFlags[fk]
			rep.TotalObligations++
			if isWaived(fk, src) {
				rep.WaivedObligations++
				continue
			}
			srcLow := strings.ToLower(src)
			tblLow := srcLow
			if dot := strings.IndexByte(srcLow, '.'); dot > 0 {
				tblLow = srcLow[:dot]
			}
			if bound[strings.ToLower(fk)] || bound[srcLow] || bound[tblLow] {
				rep.CoveredObligations++
				continue
			}
			addGap(ClosureCompletenessGap{
				Category:       "UNBOUND_STORY_WORLD_FLAG",
				Classification: string(VerdictFail),
				Target:         fk + " (" + src + ")",
				Detail:         fmt.Sprintf("递归闭包与多跳外键发现的状态标志 %s (%s) 未绑定至 %s 的 world_flags", fk, src, rep.StoryPath),
				Remediation:    fmt.Sprintf("在 %s 的 world_flags 中补充 %s: %s", rep.StoryPath, fk, src),
			})
		}
	}

	// 9. 汇总最终判定与不可变收据哈希
	rep.GapCount = len(rep.Gaps)
	switch {
	case rep.FailCount > 0:
		rep.Verdict = string(VerdictFail)
	case rep.SpecGapCount > 0:
		rep.Verdict = "SPECIFICATION_GAP"
	default:
		rep.Verdict = string(VerdictPass)
	}
	rawDigest, _ := json.Marshal(rep)
	rep.ReceiptSHA256 = sha256Hex(rawDigest)
	return rep, nil
}

// buildFormalSpecCoverageView 从 .closure.yaml/.qnt/.tla 源码提取统一的可对账符号与豁免集合
// 请求体
// specPath 形式化规格文件路径
// specRaw 规格文件原始字节内容
// 响应体
// view 统一覆盖视图指针
// err 规格解析错误
func buildFormalSpecCoverageView(specPath string, specRaw []byte) (*formalSpecCoverageView, error) {
	// 1. 按扩展名分发解析 .closure.yaml、.qnt 或 .tla
	lowPath := strings.ToLower(specPath)
	rawStr := string(specRaw)
	view := &formalSpecCoverageView{
		RawLower:             strings.ToLower(rawStr),
		EntityTokens:         map[string]bool{},
		StateTokens:          map[string]bool{},
		EventAndActionTokens: map[string]bool{},
		ValidWaivers:         map[string]string{},
	}

	switch {
	case strings.HasSuffix(lowPath, ".closure.yaml") || strings.HasSuffix(lowPath, ".closure.yml"):
		view.SpecKind = "closure"
		var model closureModelYAML
		if err := yaml.Unmarshal(specRaw, &model); err != nil {
			return nil, fmt.Errorf("parse closure spec %s: %w", specPath, err)
		}
		view.ClosureModel = &model
		for eName, ent := range model.Entities {
			addEntityAliases(view.EntityTokens, eName)
			for _, st := range ent.States {
				view.StateTokens[strings.ToLower(strings.TrimSpace(st))] = true
			}
			for _, tr := range ent.Transitions {
				view.EventAndActionTokens[normalizeGateToken(tr.ID)] = true
				view.EventAndActionTokens[normalizeGateToken(tr.Event)] = true
				if strings.EqualFold(tr.Kind, "exception") {
					view.HasExceptionPath = true
				}
				if strings.TrimSpace(tr.TerminatesBy) != "" {
					view.HasCycleTermination = true
				}
				for _, em := range tr.Emits {
					view.EventAndActionTokens[normalizeGateToken(em)] = true
				}
				for _, pem := range tr.PostCommitEmits {
					view.EventAndActionTokens[normalizeGateToken(pem)] = true
				}
			}
			if len(ent.RacePolicy) > 0 || len(ent.Ignores) > 0 {
				view.HasExceptionPath = true
			}
			for fName := range ent.Fields {
				view.EntityTokens[normalizeGateToken(eName+"."+fName)] = true
			}
		}
		for evName := range model.Events {
			view.EventAndActionTokens[normalizeGateToken(evName)] = true
		}
		for varName := range model.Variables {
			addEntityAliases(view.EntityTokens, varName)
		}
		for resName := range model.Resources {
			addEntityAliases(view.EntityTokens, resName)
		}
		for eName, eb := range model.CodeBindings.Entities {
			addEntityAliases(view.EntityTokens, eName)
			addEntityAliases(view.EntityTokens, eb.Table)
		}
		for _, ts := range model.TxScopes {
			for _, tbl := range ts.Tables {
				addEntityAliases(view.EntityTokens, tbl)
			}
			if len(ts.RollbackOn) > 0 {
				view.HasExceptionPath = true
			}
			for _, pem := range ts.PostCommitEmits {
				view.EventAndActionTokens[normalizeGateToken(pem)] = true
			}
		}
		for _, w := range model.Waivers {
			if strings.TrimSpace(w.Reason) == "" {
				view.EmptyReasonWaivers = append(view.EmptyReasonWaivers, nonEmpty(w.Target, w.Rule))
				continue
			}
			view.ValidWaivers[normalizeGateToken(w.Target)] = strings.TrimSpace(w.Reason)
		}
	case strings.HasSuffix(lowPath, ".qnt"), strings.HasSuffix(lowPath, ".tla"):
		if strings.HasSuffix(lowPath, ".qnt") {
			view.SpecKind = "quint"
		} else {
			view.SpecKind = "tla"
		}
		for _, vm := range reQntTlaVarDecl.FindAllStringSubmatch(rawStr, -1) {
			if vm[1] != "" {
				addEntityAliases(view.EntityTokens, strings.TrimPrefix(strings.TrimPrefix(vm[1], "st_"), "res_"))
			}
			if vm[2] != "" {
				for _, part := range strings.Split(vm[2], ",") {
					v := strings.TrimSpace(part)
					addEntityAliases(view.EntityTokens, strings.TrimPrefix(strings.TrimPrefix(v, "st_"), "res_"))
				}
			}
		}
		for _, am := range reQntTlaAction.FindAllStringSubmatch(rawStr, -1) {
			act := nonEmpty(am[1], am[2])
			view.EventAndActionTokens[normalizeGateToken(act)] = true
			lowA := strings.ToLower(act)
			if strings.Contains(lowA, "fail") || strings.Contains(lowA, "cancel") || strings.Contains(lowA, "abort") ||
				strings.Contains(lowA, "rollback") || strings.Contains(lowA, "reject") || strings.Contains(lowA, "timeout") {
				view.HasExceptionPath = true
			}
		}
		if strings.Contains(view.RawLower, "eventually") || strings.Contains(view.RawLower, "<>") || strings.Contains(view.RawLower, "wf_") || strings.Contains(view.RawLower, "liveness") {
			view.HasCycleTermination = true
		}
		for _, wm := range reInlineWaive.FindAllStringSubmatch(rawStr, -1) {
			tgt := strings.TrimSpace(wm[1])
			rsn := strings.TrimSpace(wm[2])
			if rsn == "" {
				view.EmptyReasonWaivers = append(view.EmptyReasonWaivers, tgt)
			} else {
				view.ValidWaivers[normalizeGateToken(tgt)] = rsn
			}
		}
	default:
		return nil, fmt.Errorf("unsupported formal spec extension: %s", filepath.Ext(specPath))
	}
	return view, nil
}

// coversLeafNode 判断形式化规格是否已覆盖给定变更型叶子业务节点
// 请求体
// leaf 叶子业务节点摘要
// 响应体
// ok 已覆盖返回 true
func (v *formalSpecCoverageView) coversLeafNode(leaf ClosureLeafSummary) bool {
	// 1. 先检查显式 code_bindings.leaf_nodes，再核对其全部变异表与派发事件
	if v.ClosureModel != nil {
		for _, bound := range v.ClosureModel.CodeBindings.LeafNodes {
			nb := normalizeGateToken(bound)
			if nb == normalizeGateToken(leaf.NodeID) || nb == normalizeGateToken(leaf.Symbol) {
				return true
			}
		}
	}
	hasCheck := false
	for _, acc := range leaf.StateEffects {
		if !isMutatingDBOp(acc.Operation) && acc.Operation != "READ_FOR_UPDATE" {
			continue
		}
		hasCheck = true
		if !v.coversDBTable(acc.Table) {
			return false
		}
	}
	for _, ev := range leaf.EmittedEvents {
		hasCheck = true
		if !v.coversEventOrAction(ev) {
			return false
		}
	}
	return hasCheck
}

// coversDBTable 判断给定数据库表或锁/配额名是否在形式化规格中已建模
// 请求体
// table 数据库表名或 lock:/quota: 键
// 响应体
// ok 已覆盖返回 true
func (v *formalSpecCoverageView) coversDBTable(table string) bool {
	// 1. 匹配规范化全名、单复数形态以及锁/配额去前缀名
	clean := strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(table)), "lock:"), "quota:")
	for _, cand := range []string{clean, singularizeWord(clean), clean + "s"} {
		nk := normalizeGateToken(cand)
		if v.EntityTokens[nk] {
			return true
		}
		for ek := range v.EntityTokens {
			if ek == nk || strings.Contains(ek, nk) || (len(ek) >= 4 && strings.Contains(nk, ek)) {
				return true
			}
		}
	}
	return false
}

// coversStateTransition 判断具体 CAS 状态跃迁是否在形式化规格中存在对应状态与流转
// 请求体
// table 数据表名
// expectedFrom CAS 期望起始态列表
// to 目标状态名
// 响应体
// ok 已覆盖返回 true
func (v *formalSpecCoverageView) coversStateTransition(table string, expectedFrom []string, to string) bool {
	// 1. 对 .closure.yaml 精确检查对应实体状态与流转，对 .qnt/.tla 检索目标状态字面量
	toLow := strings.ToLower(strings.TrimSpace(to))
	if v.SpecKind != "closure" || v.ClosureModel == nil {
		return strings.Contains(v.RawLower, `"`+toLow+`"`) || strings.Contains(v.RawLower, toLow)
	}
	if !v.StateTokens[toLow] {
		return false
	}
	for eName, ent := range v.ClosureModel.Entities {
		if !entityMatchesTable(eName, table, v.ClosureModel.CodeBindings.Entities) {
			continue
		}
		for _, tr := range ent.Transitions {
			if !strings.EqualFold(tr.To, toLow) {
				continue
			}
			if len(expectedFrom) == 0 {
				return true
			}
			for _, ef := range expectedFrom {
				efLow := strings.ToLower(strings.TrimSpace(ef))
				if strings.HasPrefix(efLow, "$") || strings.HasPrefix(efLow, "?") || strings.HasPrefix(efLow, "guard:") {
					return true
				}
				if strings.EqualFold(tr.From, efLow) {
					return true
				}
			}
		}
	}
	return false
}

// coversRollbackScope 判断原子事务作用域中的异常回滚出口是否被形式化规格覆盖
// 请求体
// ts 原子事务作用域摘要
// 响应体
// ok 已覆盖返回 true
func (v *formalSpecCoverageView) coversRollbackScope(ts TxScopeSummary) bool {
	// 1. 若规格已登记 tx_scopes.rollback_on 或存在异常流转/竞态拒绝策略则视为覆盖
	if v.ClosureModel != nil {
		if sc, ok := v.ClosureModel.TxScopes[ts.ScopeID]; ok && len(sc.RollbackOn) > 0 {
			return true
		}
	}
	return v.HasExceptionPath
}

// coversCrossTxSplit 判断跨事务或提交后异步切分点是否在形式化规格中映射为独立事件或动作
// 请求体
// sp 跨事务切分点结构
// 响应体
// ok 已覆盖返回 true
func (v *formalSpecCoverageView) coversCrossTxSplit(sp CrossTxSplitPoint) bool {
	// 1. 优先检查 code_bindings.cross_tx_splits，其次按切分目标事件/动作名匹配
	if v.ClosureModel != nil {
		if sb, ok := v.ClosureModel.CodeBindings.CrossTxSplits[sp.SplitID]; ok && strings.TrimSpace(sb.Event) != "" {
			return true
		}
	}
	return v.coversEventOrAction(sp.ToTarget)
}

// coversEventOrAction 判断事件名、主题名或目标符号是否匹配规格中的事件或动作
// 请求体
// target 目标事件名或动作名
// 响应体
// ok 匹配返回 true
func (v *formalSpecCoverageView) coversEventOrAction(target string) bool {
	// 1. 归一化后支持下划线形式与去下划线驼峰紧凑形式双匹配
	nt := normalizeGateToken(target)
	if nt == "" {
		return false
	}
	ntCompact := strings.ReplaceAll(nt, "_", "")
	if v.EventAndActionTokens[nt] {
		return true
	}
	for tok := range v.EventAndActionTokens {
		if tok == "" {
			continue
		}
		tokCompact := strings.ReplaceAll(tok, "_", "")
		if strings.Contains(tok, nt) || (len(tok) >= 4 && strings.Contains(nt, tok)) ||
			strings.Contains(tokCompact, ntCompact) || (len(tokCompact) >= 4 && strings.Contains(ntCompact, tokCompact)) {
			return true
		}
	}
	return v.SpecKind != "closure" && (strings.Contains(v.RawLower, strings.ToLower(strings.TrimSpace(target))) ||
		strings.Contains(strings.ReplaceAll(v.RawLower, "_", ""), ntCompact))
}

// hasModeledClosureEntity 判断 .closure.yaml 是否将指定表建模为独立实体状态机
// 请求体
// table 数据库表名
// 响应体
// ok 已建模为独立实体返回 true
func (v *formalSpecCoverageView) hasModeledClosureEntity(table string) bool {
	// 1. 检查 entities 名称与 code_bindings.entities 映射
	if v.ClosureModel == nil {
		return false
	}
	for eName := range v.ClosureModel.Entities {
		if entityMatchesTable(eName, table, v.ClosureModel.CodeBindings.Entities) {
			return true
		}
	}
	return false
}

// hasPerTransitionTxScope 检查 .closure.yaml 中是否至少存在一条标注了 tx_scope 的流转
// 请求体
// 无
// 响应体
// ok 存在返回 true
func (v *formalSpecCoverageView) hasPerTransitionTxScope() bool {
	// 1. 遍历所有实体流转检查 tx_scope 字段
	if v.ClosureModel == nil {
		return false
	}
	for _, ent := range v.ClosureModel.Entities {
		for _, tr := range ent.Transitions {
			if strings.TrimSpace(tr.TxScope) != "" {
				return true
			}
		}
	}
	return false
}

// hasResolvedDynamicEdge 检查动态派发边是否已在 code_bindings.resolved_dynamic_edges 中人工/轨迹消解
// 请求体
// callExpr 动态调用表达式
// edgeID 动态边 ID
// 响应体
// ok 已显式消解返回 true
func (v *formalSpecCoverageView) hasResolvedDynamicEdge(callExpr, edgeID string) bool {
	// 1. 按调用表达式或边 ID 查找非空目标实现列表
	if v.ClosureModel == nil {
		return false
	}
	for k, targets := range v.ClosureModel.CodeBindings.ResolvedDynamicEdges {
		if len(targets) == 0 {
			continue
		}
		nk := normalizeGateToken(k)
		if nk == normalizeGateToken(callExpr) || nk == normalizeGateToken(edgeID) || strings.Contains(normalizeGateToken(callExpr), nk) {
			return true
		}
	}
	return false
}

// entityMatchesTable 判断形式化实体名是否与指定数据库表名对应
// 请求体
// entityName 形式化实体名
// table 数据库表名
// bindings 显式实体表绑定映射
// 响应体
// ok 对应返回 true
func entityMatchesTable(entityName, table string, bindings map[string]closureEntityBindingYAML) bool {
	// 1. 先检查显式 code_bindings.entities，再比对单复数归一化名称
	tNorm := normalizeGateToken(table)
	tSing := normalizeGateToken(singularizeWord(strings.ToLower(strings.TrimSpace(table))))
	if b, ok := bindings[entityName]; ok && strings.TrimSpace(b.Table) != "" {
		bt := normalizeGateToken(b.Table)
		if bt == tNorm || bt == tSing {
			return true
		}
	}
	eNorm := normalizeGateToken(entityName)
	eSing := normalizeGateToken(singularizeWord(strings.ToLower(strings.TrimSpace(entityName))))
	return eNorm == tNorm || eNorm == tSing || eSing == tSing
}

// addEntityAliases 将名称及其单数、复数归一化别名登记进覆盖集合
// 请求体
// dst 目标别名集合
// raw 原始名称
// 响应体
// 无
func addEntityAliases(dst map[string]bool, raw string) {
	// 1. 登记原始、单数与复数归一化形式
	low := strings.ToLower(strings.TrimSpace(raw))
	if low == "" {
		return
	}
	dst[normalizeGateToken(low)] = true
	sing := singularizeWord(low)
	dst[normalizeGateToken(sing)] = true
	dst[normalizeGateToken(sing+"s")] = true
}

// normalizeGateToken 将表名、事件名、节点 ID 或调用表达式归一化为无标点小写标识
// 请求体
// raw 原始字符串
// 响应体
// token 归一化标识符
func normalizeGateToken(raw string) string {
	// 1. 去除空白并将常见分隔符折叠为下划线
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.NewReplacer(".", "_", "-", "_", "/", "_", ":", "_", " ", "_").Replace(s)
	return strings.Trim(s, "_")
}

// resolvePathUnder 将相对路径规范解析到仓库根目录下
// 请求体
// absRoot 仓库绝对路径
// p 原始路径
// 响应体
// abs 规范绝对路径
func resolvePathUnder(absRoot, p string) string {
	// 1. 绝对路径做符号链接规范化（兼容 macOS /var -> /private/var），相对路径基于仓库根拼接
	trimmed := strings.TrimSpace(p)
	if filepath.IsAbs(trimmed) {
		dir := canonicalRepoRoot(filepath.Dir(trimmed))
		return filepath.Clean(filepath.Join(dir, filepath.Base(trimmed)))
	}
	return filepath.Clean(filepath.Join(absRoot, trimmed))
}

// relSlash 计算相对仓库根目录的正斜杠路径
// 请求体
// absRoot 仓库绝对路径
// absPath 目标绝对路径
// 响应体
// rel 正斜杠相对路径
func relSlash(absRoot, absPath string) string {
	// 1. 优先返回相对路径，计算失败时退回原路径
	if r, err := filepath.Rel(absRoot, absPath); err == nil {
		return filepath.ToSlash(r)
	}
	return filepath.ToSlash(absPath)
}

// persistClosureGateReport 将完整性对账闸门结果持久化至 formal_verify_runs 不可变账本表
// 请求体
// ledger 验证账本实例指针
// rep 完整性对账报告指针
// 响应体
// err 写入账本错误
func persistClosureGateReport(ledger *StoryLedger, rep *ClosureCompletenessReport) error {
	// 1. 将报告以 single_spec 作用域写入 formal_verify_runs，避免干扰全仓 formal/all 证明
	rawJSON, _ := json.Marshal(rep)
	verified := 0
	failed := rep.GapCount
	if rep.Verdict == string(VerdictPass) {
		verified = 1
	}
	return ledger.AppendFormalRun(FormalRunRecord{
		RunID:            rep.RunID,
		RepoRoot:         rep.RepoRoot,
		SpecPath:         rep.SpecPath,
		SpecSHA256:       rep.SpecSHA256,
		Engine:           "arc-formal-gate-closure",
		Kind:             "closure_gate",
		Verdict:          rep.Verdict,
		StatesExplored:   rep.TotalObligations,
		ProofsVerified:   verified,
		ProofsFailed:     failed,
		SummaryJSON:      string(rawJSON),
		SourceCommit:     rep.SourceCommit,
		SourceTreeSHA256: rep.SourceTreeSHA256,
		ReceiptSHA256:    rep.ReceiptSHA256,
		CreatedAt:        rep.CreatedAt,
	})
}

// renderClosureCompletenessMarkdown 将零遗漏完整性对账闸门报告渲染为 Markdown
// 请求体
// rep 完整性对账报告指针
// 响应体
// md Markdown 报告文本
func renderClosureCompletenessMarkdown(rep *ClosureCompletenessReport) string {
	// 1. 输出总判定、覆盖计数与全部缺口修复指引
	var b strings.Builder
	fmt.Fprintf(&b, "## Formal Closure Completeness Gate `%s`: **%s**\n\n", rep.RunID, rep.Verdict)
	fmt.Fprintf(&b, "- Manifest: `%s` · Formal Spec: `%s` (`%s`)\n", rep.ManifestPath, rep.SpecPath, rep.SpecKind)
	if rep.StoryPath != "" {
		fmt.Fprintf(&b, "- Storyline: `%s`\n", rep.StoryPath)
	}
	fmt.Fprintf(&b, "- Obligations: **%d** · Covered: **%d** · Waived: **%d** · Gaps: **%d** (`FAIL=%d`, `SPECIFICATION_GAP=%d`)\n\n",
		rep.TotalObligations, rep.CoveredObligations, rep.WaivedObligations, rep.GapCount, rep.FailCount, rep.SpecGapCount)
	for _, g := range rep.Gaps {
		loc := ""
		if g.File != "" {
			loc = fmt.Sprintf(" (%s:%d)", g.File, g.Line)
		}
		fmt.Fprintf(&b, "- **[%s / %s]** `%s`%s: %s\n  - Remediation: %s\n",
			g.Classification, g.Category, g.Target, loc, g.Detail, g.Remediation)
	}
	return b.String()
}
