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
	reInlineWaive      = regexp.MustCompile(`(?i)@waive\s+target\s*=\s*"?([^"\s]+)"?\s+reason\s*=\s*"?([^"\r\n]+)"?`)
	reInlineCycleTerm  = regexp.MustCompile(`(?i)@cycle_terminates\s+target\s*=\s*"?([^"\s]+)"?\s+by\s*=\s*"?([^"\r\n"]+)"?`)
	reInlineRollbackOn = regexp.MustCompile(`(?i)@rollback_on\s+target\s*=\s*"?([^"\s]+)"?`)
	reQntTlaAction     = regexp.MustCompile(`(?m)^\s*(?:action\s+([A-Za-z_][A-Za-z0-9_]*)\s*=|([A-Z][A-Za-z0-9_]*)\s*==)`)
	reQntTlaVarDecl    = regexp.MustCompile(`(?m)^\s*(?:var\s+([A-Za-z_][A-Za-z0-9_]*)\s*:|VARIABLES\s+(.+)$)`)
	reQntTemporalDef   = regexp.MustCompile(`(?m)^\s*temporal\s+([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.+)$`)
	reTlaNamedDef      = regexp.MustCompile(`(?m)^\s*([A-Za-z_][A-Za-z0-9_]*)\s*==\s*(.+)$`)
	rePrimeAssign      = regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*)'\s*=\s*([^\r\n,}]+)`)
	reGateIdentTok     = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)
	reQntNextTopDecl   = regexp.MustCompile(`(?m)^\s*(?:val|pure|def|temporal|invariant|assume|const|var|type|import)\b`)
	reTlaFooter        = regexp.MustCompile(`(?m)^={4,}`)
)

// closureCycleTermEntry 记录 .closure.yaml 中声明了 terminates_by 的单条环路终止流转
type closureCycleTermEntry struct {
	// EntityName 所属实体名
	EntityName string
	// TransID 流转编号
	TransID string
	// Event 触发事件名
	Event string
	// TerminatesBy 终止条件说明
	TerminatesBy string
}

// formalSpecCoverageView 汇总不同格式形式化规格（.closure.yaml/.qnt/.tla）的可对账符号与语义集合
type formalSpecCoverageView struct {
	// SpecKind 规格类别（closure | quint | tla）
	SpecKind string
	// RawLower 小写原文（用于 .qnt/.tla 状态值与属性引用检索）
	RawLower string
	// ClosureModel 解析后的 .closure.yaml 强类型模型指针（非 closure 时为 nil）
	ClosureModel *closureModelYAML
	// EntityTokens 规格中已建模的实体/表/变量/资源精确归一化与单复数集合
	EntityTokens map[string]bool
	// StateTokens 规格中已声明的枚举状态集合（小写）
	StateTokens map[string]bool
	// EventAndActionTokens 规格中已声明的事件与动作精确归一化集合
	EventAndActionTokens map[string]bool
	// EntityHasException 记录 .closure.yaml 每个实体自身是否声明了 kind: exception 异常流转
	EntityHasException map[string]bool
	// AbortCoveredTables 记录 .qnt/.tla 异常/取消动作实际改写状态的表别名或显式 @rollback_on 目标
	AbortCoveredTables map[string]bool
	// CycleTerminatingTransitions 记录 .closure.yaml 中带 terminates_by 的流转条目
	CycleTerminatingTransitions []closureCycleTermEntry
	// CycleTermByID 记录带 terminates_by 的流转 ID 快速查表
	CycleTermByID map[string]bool
	// LivenessRuleIDs 记录 .closure.yaml 中包含有效 leads_to 的活性规则 ID 集合
	LivenessRuleIDs map[string]bool
	// ExplicitCycleAnnots 记录 .qnt/.tla 中显式 @cycle_terminates 注释映射（归一化 target -> by 属性）
	ExplicitCycleAnnots map[string]string
	// CustomTemporalDefs 记录 .qnt/.tla 中除通用 EventuallyComplete 外的自定义活性属性定义
	CustomTemporalDefs map[string]string
	// ActionBodies 去注释后的 .qnt/.tla 动作体，用于核对具体起始态与目标态是否同现于同一流转
	ActionBodies []string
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
				if acc.Operation == "CAS_UPDATE" && acc.TransitionTo != "" && !strings.HasPrefix(acc.TransitionTo, casDynamicDollarPrefix) && !strings.HasPrefix(acc.TransitionTo, casDynamicQueryPrefix) {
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
	for _, entry := range manifest.Entries {
		nodeByID := map[string]BusinessClosureNode{}
		for _, node := range entry.OrderedChain {
			nodeByID[node.NodeID] = node
		}
		for _, node := range entry.OrderedChain {
			if node.TxScopeID != "" || len(node.RollbackBranches) == 0 {
				continue
			}
			mutTables := collectNonTxNodeMutatingTables(node, nodeByID)
			if len(mutTables) == 0 {
				continue
			}
			dedupKey := "nontx:" + node.Symbol + "@" + node.File
			if seenRollback[dedupKey] {
				continue
			}
			seenRollback[dedupKey] = true
			rep.TotalObligations++
			if isWaived(node.NodeID, "rollback:"+node.NodeID) || isWaived(node.Symbol, "rollback:"+node.Symbol) {
				rep.WaivedObligations++
				continue
			}
			if view.coversNonTxNodeRollback(node, mutTables) {
				rep.CoveredObligations++
				continue
			}
			addGap(ClosureCompletenessGap{
				Category:       "UNCOVERED_ROLLBACK_BRANCH",
				Classification: "SPECIFICATION_GAP",
				Target:         fmt.Sprintf("%s rollback=[%s]", node.Symbol, strings.Join(node.RollbackBranches, ",")),
				File:           node.File,
				Line:           node.Line,
				Detail:         fmt.Sprintf("非 TxManager 变更节点 %s（表 %v）存在异常/冲突回滚出口 %v，但形式化规格缺少对应异常流转或竞态裁决声明", node.Symbol, mutTables, node.RollbackBranches),
				Remediation:    "在对应实体补齐 kind: exception 异常流转、race_policy 冲突裁决，或在 .qnt/.tla 补齐失败/取消动作",
			})
		}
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
	// 检查多表原子事务在开启交错模式时是否已通过同一个 tx_scopes 原子域聚合防状态空间爆炸
	if view.SpecKind == "closure" && view.ClosureModel != nil && (view.ClosureModel.ModelOptions.InterleaveInternal || view.ClosureModel.ModelOptions.SimulateCrashMidCascade) {
		for _, ts := range manifest.TxScopes {
			if len(ts.TouchedTables) < 2 {
				continue
			}
			modeledEnts := view.modeledClosureEntitiesForTables(ts.TouchedTables)
			if len(modeledEnts) < 2 {
				continue
			}
			rep.TotalObligations++
			if isWaived(ts.ScopeID, "tx_scopes:"+ts.ScopeID) {
				rep.WaivedObligations++
				continue
			}
			if view.coversAtomicTxAggregation(modeledEnts) {
				rep.CoveredObligations++
			} else {
				addGap(ClosureCompletenessGap{
					Category:       "UNAGGREGATED_ATOMIC_TX",
					Classification: "SPECIFICATION_GAP",
					Target:         ts.ScopeID,
					File:           ts.File,
					Line:           ts.Line,
					TxScopeID:      ts.ScopeID,
					Detail:         fmt.Sprintf("同一原子事务 %s 同时更新 %d 个已建模实体 (%v)，但 .closure.yaml 未将它们归入同一个 tx_scopes 原子域", ts.ScopeID, len(modeledEnts), modeledEnts),
					Remediation:    "在 .closure.yaml 中添加或补全包含上述全部实体流转的单一 tx_scopes 条目，避免产生虚假中间崩溃态与状态空间爆炸",
				})
			}
		}
	}

	// 7. G5：逐个核对每条业务/事件闭环边均针对该环路声明了 R13 terminates_by、code_bindings.cycle_terminations 或专属活性终止属性
	for _, cy := range manifest.CycleEdges {
		rep.TotalObligations++
		if isWaived(cy.CycleID, cy.ToSymbol) {
			rep.WaivedObligations++
			continue
		}
		if view.coversCycleEdge(cy, &manifest) {
			rep.CoveredObligations++
			continue
		}
		addGap(ClosureCompletenessGap{
			Category:       "UNCOVERED_CYCLE_TERMINATION",
			Classification: "SPECIFICATION_GAP",
			Target:         cy.CycleID + " (" + cy.FromNodeID + " -> " + cy.ToSymbol + ")",
			File:           cy.File,
			Line:           cy.Line,
			Detail:         fmt.Sprintf("业务/事件闭环 %s (%s -> %s) 未在形式化规格中针对该环路声明 terminates_by (R13) 或专属活性终止约束", cy.CycleID, cy.FromNodeID, cy.ToSymbol),
			Remediation:    "在对应环路实体/事件流转补充 terminates_by、配置 code_bindings.cycle_terminations，或在 .qnt/.tla 中声明针对该环路的专属 temporal 属性 / @cycle_terminates 注释",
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
		bound := buildStoryWorldFlagBound(story.WorldFlags)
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
			if storyWorldFlagCovered(fk, src, bound) {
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
		EntityHasException:   map[string]bool{},
		AbortCoveredTables:   map[string]bool{},
		CycleTermByID:        map[string]bool{},
		LivenessRuleIDs:      map[string]bool{},
		ExplicitCycleAnnots:  map[string]string{},
		CustomTemporalDefs:   map[string]string{},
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
			if strings.TrimSpace(ent.CreatedBy.Event) != "" {
				addEventActionAliases(view.EventAndActionTokens, ent.CreatedBy.Event)
			}
			for _, em := range ent.CreatedBy.Emits {
				addEventActionAliases(view.EventAndActionTokens, em)
			}
			for _, pem := range ent.CreatedBy.PostCommitEmits {
				addEventActionAliases(view.EventAndActionTokens, pem)
			}
			for _, tr := range ent.Transitions {
				addEventActionAliases(view.EventAndActionTokens, tr.ID)
				addEventActionAliases(view.EventAndActionTokens, tr.Event)
				if strings.EqualFold(tr.Kind, "exception") {
					view.EntityHasException[eName] = true
				}
				if strings.TrimSpace(tr.TerminatesBy) != "" {
					view.CycleTerminatingTransitions = append(view.CycleTerminatingTransitions, closureCycleTermEntry{
						EntityName:   eName,
						TransID:      tr.ID,
						Event:        tr.Event,
						TerminatesBy: strings.TrimSpace(tr.TerminatesBy),
					})
					view.CycleTermByID[normalizeGateToken(tr.ID)] = true
				}
				for _, em := range tr.Emits {
					addEventActionAliases(view.EventAndActionTokens, em)
				}
				for _, pem := range tr.PostCommitEmits {
					addEventActionAliases(view.EventAndActionTokens, pem)
				}
			}
			for fName := range ent.Fields {
				view.EntityTokens[normalizeGateToken(eName+"."+fName)] = true
			}
		}
		for evName := range model.Events {
			addEventActionAliases(view.EventAndActionTokens, evName)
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
			for _, pem := range ts.PostCommitEmits {
				addEventActionAliases(view.EventAndActionTokens, pem)
			}
		}
		for _, lv := range model.Liveness {
			if strings.TrimSpace(lv.ID) != "" && len(lv.LeadsTo) > 0 {
				view.LivenessRuleIDs[normalizeGateToken(lv.ID)] = true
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
		actionLocs := reQntTlaAction.FindAllStringSubmatchIndex(rawStr, -1)
		for i, loc := range actionLocs {
			act := ""
			if loc[2] >= 0 && loc[3] > loc[2] {
				act = rawStr[loc[2]:loc[3]]
			} else if loc[4] >= 0 && loc[5] > loc[4] {
				act = rawStr[loc[4]:loc[5]]
			}
			if act == "" {
				continue
			}
			addEventActionAliases(view.EventAndActionTokens, act)
			bodyEnd := len(rawStr)
			if i+1 < len(actionLocs) {
				bodyEnd = actionLocs[i+1][0]
			}
			rawBody := rawStr[loc[1]:bodyEnd]
			if view.SpecKind == "quint" {
				if m := reQntNextTopDecl.FindStringIndex(rawBody); m != nil {
					rawBody = rawBody[:m[0]]
				}
			} else if m := reTlaFooter.FindStringIndex(rawBody); m != nil {
				rawBody = rawBody[:m[0]]
			}
			cleanBody := stripFormalComments(rawBody)
			if !strings.EqualFold(act, "init") && !isGenericLivenessName(act) && rePrimeAssign.MatchString(cleanBody) {
				view.ActionBodies = append(view.ActionBodies, strings.ToLower(cleanBody))
			}
			if isAbortActionName(act) {
				for _, pm := range rePrimeAssign.FindAllStringSubmatch(cleanBody, -1) {
					varName := strings.TrimSpace(pm[1])
					rhs := strings.TrimSpace(strings.TrimRight(pm[2], ",;})"))
					if rhs == "" || rhs == varName {
						continue
					}
					addEntityAliases(view.AbortCoveredTables, strings.TrimPrefix(strings.TrimPrefix(varName, "st_"), "res_"))
				}
			}
		}
		for _, rm := range reInlineRollbackOn.FindAllStringSubmatch(rawStr, -1) {
			tgt := strings.TrimSpace(rm[1])
			if tgt != "" {
				view.AbortCoveredTables[normalizeGateToken(tgt)] = true
				addEntityAliases(view.AbortCoveredTables, tgt)
			}
		}
		for _, cm := range reInlineCycleTerm.FindAllStringSubmatch(rawStr, -1) {
			tgt := normalizeGateToken(cm[1])
			byProp := strings.TrimSpace(cm[2])
			if tgt != "" && byProp != "" {
				view.ExplicitCycleAnnots[tgt] = byProp
			}
		}
		if view.SpecKind == "quint" {
			for _, tm := range reQntTemporalDef.FindAllStringSubmatch(rawStr, -1) {
				name := strings.TrimSpace(tm[1])
				body := strings.TrimSpace(tm[2])
				if isGenericLivenessName(name) {
					continue
				}
				view.CustomTemporalDefs[name] = body
			}
		} else {
			for _, dm := range reTlaNamedDef.FindAllStringSubmatch(rawStr, -1) {
				name := strings.TrimSpace(dm[1])
				body := strings.TrimSpace(dm[2])
				if isGenericLivenessName(name) {
					continue
				}
				lowBody := strings.ToLower(body)
				lowName := strings.ToLower(name)
				if strings.Contains(body, "<>") || strings.Contains(body, "~>") || strings.Contains(lowBody, "wf_") || strings.Contains(lowName, "liveness") || strings.Contains(lowName, "terminat") {
					view.CustomTemporalDefs[name] = body
				}
			}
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

// coversDBTable 判断给定数据库表或锁/配额名是否在形式化规格中精确建模（仅允许精确与单复数匹配，禁用子串包含）
// 请求体
// table 数据库表名或 lock:/quota: 键
// 响应体
// ok 已覆盖返回 true
func (v *formalSpecCoverageView) coversDBTable(table string) bool {
	// 1. 仅按精确归一化与单复数形态匹配，跨命名差异必须显式配置 code_bindings.entities.<Entity>.table
	for _, nk := range tableNameVariants(table) {
		if v.EntityTokens[nk] {
			return true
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
	// 1. 对 .closure.yaml 要求每一个具体起始态都有到 to 的流转；对 .qnt/.tla 按引号或独立常量标识符核对状态字面量
	toLow := strings.ToLower(strings.TrimSpace(to))
	if toLow == "" || isDynamicCASValue(toLow) {
		return false
	}
	concreteFrom := concreteCASFromStates(expectedFrom)
	if v.SpecKind != "closure" || v.ClosureModel == nil {
		if !formalSpecHasStateLiteral(v.RawLower, toLow) {
			return false
		}
		if len(concreteFrom) == 0 {
			return true
		}
		for _, ef := range concreteFrom {
			if !qntTlaActionCoversFromTo(v.ActionBodies, ef, toLow) {
				return false
			}
		}
		return true
	}
	if !v.StateTokens[toLow] {
		return false
	}
	for eName, ent := range v.ClosureModel.Entities {
		if !entityMatchesTable(eName, table, v.ClosureModel.CodeBindings.Entities) {
			continue
		}
		fromCovered := map[string]bool{}
		hasTo := false
		for _, tr := range ent.Transitions {
			if !strings.EqualFold(tr.To, toLow) {
				continue
			}
			hasTo = true
			fromCovered[strings.ToLower(strings.TrimSpace(tr.From))] = true
		}
		if !hasTo {
			continue
		}
		if len(concreteFrom) == 0 {
			return true
		}
		allFrom := true
		for _, ef := range concreteFrom {
			if !fromCovered[ef] {
				allFrom = false
				break
			}
		}
		if allFrom {
			return true
		}
	}
	return false
}

// coversRollbackScope 按事务作用域涉及的已建模表逐个核对异常流转或 tx_scopes.rollback_on
// 请求体
// ts 原子事务作用域摘要
// 响应体
// ok 已覆盖返回 true
func (v *formalSpecCoverageView) coversRollbackScope(ts TxScopeSummary) bool {
	// 1. 对 .closure.yaml：优先核对匹配该作用域的 tx_scopes.rollback_on，再逐个核对 TouchedTables 对应实体的 kind: exception
	if v.SpecKind == "closure" && v.ClosureModel != nil {
		if sc, ok := v.ClosureModel.TxScopes[ts.ScopeID]; ok && len(sc.RollbackOn) > 0 {
			return true
		}
		modeledEnts := v.modeledClosureEntitiesForTables(ts.TouchedTables)
		if len(modeledEnts) > 0 {
			for scName, sc := range v.ClosureModel.TxScopes {
				if len(sc.RollbackOn) == 0 {
					continue
				}
				if v.txScopeCoversEntities(scName, sc, modeledEnts, true) {
					return true
				}
			}
			for _, eName := range modeledEnts {
				if !v.EntityHasException[eName] {
					return false
				}
			}
			return true
		}
		return false
	}
	// 2. 对 .qnt/.tla：核对 @rollback_on 注释或针对 TouchedTables 实际改写状态的异常/取消动作
	if v.AbortCoveredTables[normalizeGateToken(ts.ScopeID)] {
		return true
	}
	checked := 0
	for _, tbl := range ts.TouchedTables {
		if !v.coversDBTable(tbl) {
			continue
		}
		checked++
		matched := false
		for _, cand := range tableNameVariants(tbl) {
			if v.AbortCoveredTables[cand] {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return checked > 0
}
