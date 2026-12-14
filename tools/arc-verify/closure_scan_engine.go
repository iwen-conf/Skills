package main

import (
	"fmt"
	"sort"
	"strings"
)

// scanAPIClosure 执行 API 入口全链路有序递归闭包、逐层 DB/CAS 状态与事务管理器边界提取
// 请求体
// opts API 闭包扫描配置选项
// 响应体
// manifest 结构化 API 业务闭包清单指针
// err 路径解析、扫描或无匹配入口错误
func scanAPIClosure(opts APIClosureScanOptions) (*APIClosureManifest, error) {
	// 1. 规范化参数并构建跨语言函数图与多跳 SQL/ORM 外键图
	absRoot := canonicalRepoRoot(nonEmpty(opts.RepoRoot, "."))
	maxDepth := opts.MaxDepth
	if maxDepth <= 0 {
		maxDepth = 16
	}
	maxFKHops := opts.MaxFKHops
	if maxFKHops <= 0 {
		maxFKHops = 6
	}
	graph := &closureRepoGraph{
		Funcs:            map[string]*closureFuncMeta{},
		EventSubscribers: map[string][]string{},
	}
	if err := populateGoClosureGraph(absRoot, graph); err != nil {
		return nil, err
	}
	if err := populatePolyglotClosureGraph(absRoot, graph); err != nil {
		return nil, err
	}
	fkGraph, err := buildSchemaFKGraph(absRoot)
	if err != nil {
		return nil, err
	}

	// 2. 按输入目标筛选或全量选取入口种子
	selectedEntries := matchClosureEntries(graph, opts.Targets, opts.AllAPIs)
	if len(selectedEntries) == 0 {
		return nil, fmt.Errorf("no matching API/handler entrypoints found for targets %v in %s", opts.Targets, absRoot)
	}

	// 3. 在可达调用与异步事件图上运行 Tarjan 强连通分量环检测
	var startKeys []string
	for _, e := range selectedEntries {
		startKeys = append(startKeys, e.HandlerKey)
	}
	sccByFunc, sccMembers := computeTarjanSCCs(graph, startKeys)

	// 4. 逐入口按真实执行先后顺序展开不动点递归闭包，并同步追踪 TxScope 与 CrossTxSplits
	manifest := &APIClosureManifest{
		SchemaVersion:       1,
		Domain:              strings.TrimSpace(opts.Domain),
		RepoRoot:            absRoot,
		SourceCommit:        currentGitHead(absRoot),
		CreatedAt:           nowUTC(),
		Targets:             opts.Targets,
		MaxDepth:            maxDepth,
		SuggestedWorldFlags: map[string]string{},
	}
	if len(manifest.Targets) == 0 && opts.AllAPIs {
		manifest.Targets = []string{"*"}
	}

	txSeq := 0
	splitSeq := 0
	cycleSeq := 0
	unresolvedSeq := 0
	txScopeMap := map[string]*TxScopeSummary{}
	var txScopeOrder []string
	var directTables []string
	seenLeaf := map[string]bool{}
	emittedTopics := map[string]string{}

	for _, entry := range selectedEntries {
		entryClosure := APIEntryClosure{
			EntryID:       entry.EntryID,
			Category:      entry.Category,
			Method:        entry.Method,
			Route:         entry.Route,
			HandlerSymbol: entry.HandlerSymbol,
			Language:      entry.Language,
			File:          entry.File,
			Line:          entry.Line,
		}
		orderCounter := 0
		nodeIndexByID := map[string]int{}
		activeStack := map[string]string{} // funcKey -> active ancestor NodeID

		var expand func(funcKey, parentNodeID, edgeKind, inheritedTxID, txBoundary string, depth int) string
		expand = func(funcKey, parentNodeID, edgeKind, inheritedTxID, txBoundary string, depth int) string {
			meta := graph.Funcs[funcKey]
			if meta == nil {
				return ""
			}
			orderCounter++
			nodeID := fmt.Sprintf("N%02d_%s", orderCounter, sanitizeNS(meta.Symbol))
			// 环路保护：命中当前调用栈祖先则显式记录闭环回边并停止递归
			if ancNodeID, inStack := activeStack[funcKey]; inStack {
				cycleSeq++
				cid := fmt.Sprintf("CYCLE-%02d", cycleSeq)
				sccID := sccByFunc[funcKey]
				members := sccMembers[sccID]
				if len(members) == 0 {
					members = []string{meta.Symbol}
				}
				backNode := BusinessClosureNode{
					NodeID:         nodeID,
					OrderIndex:     orderCounter,
					Depth:          depth,
					ParentNodeID:   parentNodeID,
					EdgeKind:       edgeKind,
					EdgeStatus:     "CYCLE_BACK_EDGE",
					Symbol:         meta.Symbol,
					Layer:          meta.Layer,
					File:           meta.File,
					Line:           meta.Line,
					IsLeaf:         false,
					InCycle:        true,
					SCCID:          sccID,
					TxScopeID:      inheritedTxID,
					TxBoundaryKind: txBoundary,
				}
				entryClosure.OrderedChain = append(entryClosure.OrderedChain, backNode)
				manifest.CycleEdges = append(manifest.CycleEdges, ClosureCycleEdge{
					CycleID:          cid,
					FromNodeID:       parentNodeID,
					ToNodeID:         ancNodeID,
					ToSymbol:         meta.Symbol,
					EdgeKind:         edgeKind,
					SCCMembers:       members,
					File:             meta.File,
					Line:             meta.Line,
					FormalObligation: "R13_TERMINATES_BY",
				})
				return nodeID
			}
			if depth > maxDepth {
				unresolvedSeq++
				manifest.UnresolvedEdges = append(manifest.UnresolvedEdges, UnresolvedDynamicEdge{
					EdgeID:           fmt.Sprintf("UNRES-%02d", unresolvedSeq),
					FromNodeID:       parentNodeID,
					CallExpr:         meta.Symbol,
					Reason:           fmt.Sprintf("max_depth_exceeded (%d)", maxDepth),
					File:             meta.File,
					Line:             meta.Line,
					FormalObligation: "BIND_OR_TRACE_OR_WAIVE",
				})
				return ""
			}

			sccID := sccByFunc[funcKey]
			node := BusinessClosureNode{
				NodeID:         nodeID,
				OrderIndex:     orderCounter,
				Depth:          depth,
				ParentNodeID:   parentNodeID,
				EdgeKind:       edgeKind,
				EdgeStatus:     "RESOLVED_STATIC",
				Symbol:         meta.Symbol,
				Layer:          meta.Layer,
				File:           meta.File,
				Line:           meta.Line,
				InCycle:        sccID != "",
				SCCID:          sccID,
				TxScopeID:      inheritedTxID,
				TxBoundaryKind: txBoundary,
			}
			idxPos := len(entryClosure.OrderedChain)
			entryClosure.OrderedChain = append(entryClosure.OrderedChain, node)
			nodeIndexByID[nodeID] = idxPos
			if inheritedTxID != "" {
				if ts := txScopeMap[inheritedTxID]; ts != nil {
					ts.AtomicNodes = appendUniqueStr(ts.AtomicNodes, nodeID)
				}
			}

			activeStack[funcKey] = nodeID
			defer delete(activeStack, funcKey)

			localTxID := inheritedTxID
			lastCommittedTxID := ""
			localTxMap := map[string]string{} // localGroupID -> global TxScopeID

			for _, act := range meta.Actions {
				switch act.Kind {
				case "tx_enter":
					if inheritedTxID != "" && !act.ExplicitNewTx {
						localTxMap[act.TxGroupLocalID] = inheritedTxID
						localTxID = inheritedTxID
						continue
					}
					txSeq++
					newTxID := fmt.Sprintf("TX-%02d", txSeq)
					localTxMap[act.TxGroupLocalID] = newTxID
					if lastCommittedTxID != "" || (inheritedTxID != "" && act.ExplicitNewTx) {
						splitSeq++
						fromTx := nonEmpty(lastCommittedTxID, inheritedTxID)
						manifest.CrossTxSplits = append(manifest.CrossTxSplits, CrossTxSplitPoint{
							SplitID:          fmt.Sprintf("SPLIT-%02d", splitSeq),
							Kind:             "CROSS_TX_CALL",
							FromNodeID:       nodeID,
							FromTxScopeID:    fromTx,
							ToTarget:         act.CallExpr,
							ToTxScopeID:      newTxID,
							File:             act.File,
							Line:             act.Line,
							FormalObligation: "R20_CONCURRENCY_OR_R21_MID_CASCADE_CRASH",
						})
					}
					localTxID = newTxID
					ts := &TxScopeSummary{
						ScopeID:     newTxID,
						ManagerKind: nonEmpty(act.TxManagerKind, "TxManager"),
						EntrySymbol: meta.Symbol,
						File:        act.File,
						Line:        act.Line,
						AtomicNodes: []string{nodeID},
					}
					txScopeMap[newTxID] = ts
					txScopeOrder = append(txScopeOrder, newTxID)
					if entryClosure.OrderedChain[idxPos].TxScopeID == "" {
						entryClosure.OrderedChain[idxPos].TxScopeID = newTxID
						entryClosure.OrderedChain[idxPos].TxBoundaryKind = "TX_ENTER"
					}
				case "tx_exit":
					if gid := localTxMap[act.TxGroupLocalID]; gid != "" {
						lastCommittedTxID = gid
					}
					localTxID = inheritedTxID
				case "tx_resume":
					if gid := localTxMap[act.TxGroupLocalID]; gid != "" {
						localTxID = gid
						lastCommittedTxID = ""
					}
				case "db_access":
					entryClosure.OrderedChain[idxPos].DBAccesses = append(entryClosure.OrderedChain[idxPos].DBAccesses, act.DBAccess)
					if act.DBAccess.Table != "" && !strings.HasPrefix(act.DBAccess.Table, "lock:") && !strings.HasPrefix(act.DBAccess.Table, "quota:") {
						directTables = appendUniqueStr(directTables, act.DBAccess.Table)
					}
					if localTxID != "" && (act.EscapedOuterCtx || act.ExplicitNewTx) {
						if isMutatingDBOp(act.DBAccess.Operation) {
							splitSeq++
							manifest.CrossTxSplits = append(manifest.CrossTxSplits, CrossTxSplitPoint{
								SplitID:          fmt.Sprintf("SPLIT-%02d", splitSeq),
								Kind:             "CROSS_TX_CALL",
								FromNodeID:       nodeID,
								FromTxScopeID:    localTxID,
								ToTarget:         act.DBAccess.Table + "." + act.DBAccess.Operation,
								File:             act.File,
								Line:             act.Line,
								FormalObligation: "R20_CONCURRENCY_OR_R21_MID_CASCADE_CRASH",
							})
						}
					} else if localTxID != "" {
						if ts := txScopeMap[localTxID]; ts != nil {
							ts.TouchedTables = appendUniqueStr(ts.TouchedTables, act.DBAccess.Table)
						}
					} else if lastCommittedTxID != "" && isMutatingDBOp(act.DBAccess.Operation) {
						splitSeq++
						manifest.CrossTxSplits = append(manifest.CrossTxSplits, CrossTxSplitPoint{
							SplitID:          fmt.Sprintf("SPLIT-%02d", splitSeq),
							Kind:             "CROSS_TX_CALL",
							FromNodeID:       nodeID,
							FromTxScopeID:    lastCommittedTxID,
							ToTarget:         act.DBAccess.Table + "." + act.DBAccess.Operation,
							File:             act.File,
							Line:             act.Line,
							FormalObligation: "R20_CONCURRENCY_OR_R21_MID_CASCADE_CRASH",
						})
					}
				case "rollback":
					entryClosure.OrderedChain[idxPos].RollbackBranches = appendUniqueStr(entryClosure.OrderedChain[idxPos].RollbackBranches, act.RollbackLabel)
					if localTxID != "" {
						if ts := txScopeMap[localTxID]; ts != nil {
							ts.RollbackBranches = appendUniqueStr(ts.RollbackBranches, act.RollbackLabel)
						}
					}
				case "async_spawn":
					splitSeq++
					manifest.CrossTxSplits = append(manifest.CrossTxSplits, CrossTxSplitPoint{
						SplitID:          fmt.Sprintf("SPLIT-%02d", splitSeq),
						Kind:             "ASYNC_GOROUTINE",
						FromNodeID:       nodeID,
						FromTxScopeID:    nonEmpty(localTxID, lastCommittedTxID),
						ToTarget:         act.CallExpr,
						File:             act.File,
						Line:             act.Line,
						FormalObligation: "R20_CONCURRENCY_OR_R21_MID_CASCADE_CRASH",
					})
				case "external_rpc":
					splitSeq++
					manifest.CrossTxSplits = append(manifest.CrossTxSplits, CrossTxSplitPoint{
						SplitID:          fmt.Sprintf("SPLIT-%02d", splitSeq),
						Kind:             "EXTERNAL_RPC",
						FromNodeID:       nodeID,
						FromTxScopeID:    nonEmpty(localTxID, lastCommittedTxID),
						ToTarget:         act.CallExpr,
						File:             act.File,
						Line:             act.Line,
						FormalObligation: "R20_CONCURRENCY_OR_R21_MID_CASCADE_CRASH",
					})
				case "unresolved":
					unresolvedSeq++
					manifest.UnresolvedEdges = append(manifest.UnresolvedEdges, UnresolvedDynamicEdge{
						EdgeID:           fmt.Sprintf("UNRES-%02d", unresolvedSeq),
						FromNodeID:       nodeID,
						CallExpr:         act.CallExpr,
						Reason:           act.UnresolvedReason,
						Candidates:       act.Candidates,
						File:             act.File,
						Line:             act.Line,
						FormalObligation: "BIND_OR_TRACE_OR_WAIVE",
					})
				case "event_emit":
					entryClosure.OrderedChain[idxPos].EmittedEvents = appendUniqueStr(entryClosure.OrderedChain[idxPos].EmittedEvents, act.EventName)
					emittedTopics[act.EventName] = act.File
					splitKind := "POST_COMMIT_EVENT"
					if localTxID != "" && !strings.Contains(strings.ToLower(act.CallExpr), "outbox") {
						splitKind = "OUTBOX_OR_MQ"
					}
					splitSeq++
					manifest.CrossTxSplits = append(manifest.CrossTxSplits, CrossTxSplitPoint{
						SplitID:          fmt.Sprintf("SPLIT-%02d", splitSeq),
						Kind:             splitKind,
						FromNodeID:       nodeID,
						FromTxScopeID:    nonEmpty(lastCommittedTxID, localTxID),
						ToTarget:         act.EventName,
						File:             act.File,
						Line:             act.Line,
						FormalObligation: "R20_CONCURRENCY_OR_R21_MID_CASCADE_CRASH",
					})
					// 递归展开订阅该领域事件/主题的下游消费者（脱离上游事务域）
					evKey := normalizeEventKey(act.EventName)
					for _, subKey := range graph.EventSubscribers[evKey] {
						childID := expand(subKey, nodeID, "ASYNC_EVENT", "", "POST_COMMIT_SIDE_EFFECT", depth+1)
						if childID != "" {
							entryClosure.OrderedChain[idxPos].Children = appendUniqueStr(entryClosure.OrderedChain[idxPos].Children, childID)
						}
					}
				case "call":
					childTxID := ""
					childBoundary := "NONE"
					escapedTx := false
					if act.ExplicitNewTx {
						childBoundary = "CROSS_TX"
						escapedTx = localTxID != ""
					} else if localTxID != "" && (act.UsesTxVar || act.PropagatesCtx) {
						childTxID = localTxID
						childBoundary = "ATOMIC_MEMBER"
					} else if localTxID != "" {
						childBoundary = "CROSS_TX"
						escapedTx = true
					} else if lastCommittedTxID != "" {
						childBoundary = "POST_COMMIT_SIDE_EFFECT"
					}
					beforeExpand := len(entryClosure.OrderedChain)
					childID := expand(act.CallTargetKey, nodeID, nonEmpty(act.EdgeKind, "SYNC_CALL"), childTxID, childBoundary, depth+1)
					if childID != "" {
						entryClosure.OrderedChain[idxPos].Children = appendUniqueStr(entryClosure.OrderedChain[idxPos].Children, childID)
					}
					if escapedTx {
						hasSideEffects := expandedSubtreeHasSideEffects(entryClosure.OrderedChain[beforeExpand:], graph.Funcs[act.CallTargetKey])
						if hasSideEffects {
							splitSeq++
							manifest.CrossTxSplits = append(manifest.CrossTxSplits, CrossTxSplitPoint{
								SplitID:          fmt.Sprintf("SPLIT-%02d", splitSeq),
								Kind:             "CROSS_TX_CALL",
								FromNodeID:       nodeID,
								FromTxScopeID:    localTxID,
								ToTarget:         act.CallExpr,
								File:             act.File,
								Line:             act.Line,
								FormalObligation: "R20_CONCURRENCY_OR_R21_MID_CASCADE_CRASH",
							})
						} else {
							for ci := beforeExpand; ci < len(entryClosure.OrderedChain); ci++ {
								if entryClosure.OrderedChain[ci].TxBoundaryKind == "CROSS_TX" {
									entryClosure.OrderedChain[ci].TxBoundaryKind = "NONE"
								}
							}
						}
					}
				}
			}

			// 若本节点无任何下游业务子节点，则标记为最深层叶子业务节点（按符号+文件+事务上下文去重防跨事务菱形吞噬）
			if len(entryClosure.OrderedChain[idxPos].Children) == 0 {
				entryClosure.OrderedChain[idxPos].IsLeaf = true
				leaf := entryClosure.OrderedChain[idxPos]
				leafKey := leaf.Symbol + "@" + leaf.File + "@" + leaf.TxScopeID + "@" + leaf.TxBoundaryKind
				if !seenLeaf[leafKey] {
					seenLeaf[leafKey] = true
					mutating := len(leaf.EmittedEvents) > 0
					for _, acc := range leaf.DBAccesses {
						if isMutatingDBOp(acc.Operation) || acc.Operation == "READ_FOR_UPDATE" {
							mutating = true
							break
						}
					}
					manifest.LeafNodes = append(manifest.LeafNodes, ClosureLeafSummary{
						NodeID:           leaf.NodeID,
						Symbol:           leaf.Symbol,
						Layer:            leaf.Layer,
						File:             leaf.File,
						Line:             leaf.Line,
						TxScopeID:        leaf.TxScopeID,
						Mutating:         mutating,
						StateEffects:     leaf.DBAccesses,
						EmittedEvents:    leaf.EmittedEvents,
						RollbackBranches: leaf.RollbackBranches,
					})
				}
			}
			return nodeID
		}

		expand(entry.HandlerKey, "", "ROOT", "", "NONE", 0)
		manifest.Entries = append(manifest.Entries, entryClosure)
	}

	// 5. 汇总事务作用域、多跳外键级联耦合表与全量候选 world_flags
	for _, tid := range txScopeOrder {
		ts := txScopeMap[tid]
		sort.Strings(ts.TouchedTables)
		manifest.TxScopes = append(manifest.TxScopes, *ts)
	}
	manifest.CoupledTables = collectRecursiveCoupledTables(fkGraph, directTables, maxFKHops)
	for _, ct := range manifest.CoupledTables {
		for _, col := range ct.StatusColumns {
			manifest.SuggestedWorldFlags[ct.Table+"_"+strings.ToLower(col)] = ct.Table + "." + col
		}
		for _, col := range ct.AmountColumns {
			manifest.SuggestedWorldFlags[ct.Table+"_"+strings.ToLower(col)] = ct.Table + "." + col
		}
		for _, col := range ct.VersionColumns {
			manifest.SuggestedWorldFlags[ct.Table+"_"+strings.ToLower(col)] = ct.Table + "." + col
		}
		if len(ct.StatusColumns) == 0 && len(ct.AmountColumns) == 0 && len(ct.VersionColumns) == 0 {
			manifest.SuggestedWorldFlags[ct.Table+"_active_count"] = ct.Table + ".count"
		}
	}
	for _, entry := range manifest.Entries {
		for _, n := range entry.OrderedChain {
			for _, acc := range n.DBAccesses {
				if isMutatingDBOp(acc.Operation) {
					manifest.Summary.DBMutationCount++
				}
				if strings.HasPrefix(acc.Table, "lock:") || strings.HasPrefix(acc.Table, "quota:") {
					manifest.SuggestedWorldFlags[sanitizeNS(acc.Table)] = acc.Table
				}
			}
		}
		manifest.Summary.NodeCount += len(entry.OrderedChain)
	}
	for ev := range emittedTopics {
		manifest.SuggestedWorldFlags["async_"+sanitizeNS(ev)] = "topic:" + ev
	}

	manifest.Summary.EntryCount = len(manifest.Entries)
	manifest.Summary.LeafNodeCount = len(manifest.LeafNodes)
	manifest.Summary.CycleEdgeCount = len(manifest.CycleEdges)
	manifest.Summary.UnresolvedEdgeCount = len(manifest.UnresolvedEdges)
	manifest.Summary.TxScopeCount = len(manifest.TxScopes)
	manifest.Summary.CrossTxSplitCount = len(manifest.CrossTxSplits)
	manifest.Summary.DBTableCount = len(manifest.CoupledTables)
	manifest.Summary.WorldFlagCount = len(manifest.SuggestedWorldFlags)
	return manifest, nil
}

// matchClosureEntries 按用户指定的路由、RPC 或处理器目标匹配入口种子
// 请求体
// graph 全仓闭包图指针
// targets 输入目标参数切片
// allAPIs 是否全量扫描全部入口
// 响应体
// matched 匹配且排序后的入口列表
func matchClosureEntries(graph *closureRepoGraph, targets []string, allAPIs bool) []closureEntrySeed {
	// 1. 全量扫描直接返回全部已发现入口；指定目标时同时支持路由、方法+路由与函数符号匹配
	var out []closureEntrySeed
	seen := map[string]bool{}
	add := func(e closureEntrySeed) {
		k := e.EntryID + "|" + e.HandlerKey
		if seen[k] {
			return
		}
		seen[k] = true
		out = append(out, e)
	}
	if allAPIs && len(targets) == 0 {
		for _, e := range graph.Entries {
			add(e)
		}
	} else {
		for _, rawTarget := range targets {
			t := strings.TrimSpace(rawTarget)
			lowT := strings.ToLower(t)
			matched := false
			for _, e := range graph.Entries {
				fullRoute := strings.ToLower(strings.TrimSpace(e.Method + " " + e.Route))
				if strings.EqualFold(e.Route, t) || fullRoute == lowT ||
					strings.EqualFold(e.HandlerSymbol, t) || strings.EqualFold(e.EntryID, t) ||
					strings.HasSuffix(strings.ToLower(e.HandlerSymbol), "."+lowT) {
					add(e)
					matched = true
				}
			}
			if !matched {
				// 允许直接按 Controller.Method 或函数名作为入口
				var fKeys []string
				for k := range graph.Funcs {
					fKeys = append(fKeys, k)
				}
				sort.Strings(fKeys)
				for _, k := range fKeys {
					m := graph.Funcs[k]
					if strings.EqualFold(m.Symbol, t) || strings.EqualFold(m.ShortName, t) ||
						strings.EqualFold(m.ReceiverType+"."+m.ShortName, t) || strings.EqualFold(m.Key, t) {
						add(closureEntrySeed{
							EntryID:       "FN_" + sanitizeNS(m.Symbol),
							Category:      "handler_func",
							Method:        "FUNC",
							Route:         m.Symbol,
							HandlerKey:    m.Key,
							HandlerSymbol: m.Symbol,
							Language:      m.Language,
							File:          m.File,
							Line:          m.Line,
						})
					}
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].EntryID != out[j].EntryID {
			return out[i].EntryID < out[j].EntryID
		}
		return out[i].HandlerKey < out[j].HandlerKey
	})
	return out
}

// computeTarjanSCCs 在调用与异步事件订阅图上计算全部非平凡强连通分量（环路集合）
// 请求体
// graph 全仓闭包图指针
// startKeys 入口函数键列表
// 响应体
// sccByFunc 函数键到所属非平凡 SCC ID 的映射
// sccMembers SCC ID 到排序后符号成员列表的映射
func computeTarjanSCCs(graph *closureRepoGraph, startKeys []string) (map[string]string, map[string][]string) {
	// 1. 构造有向邻接表（同步调用边 + 异步事件发布到消费者边）
	adj := map[string][]string{}
	for k, m := range graph.Funcs {
		for _, act := range m.Actions {
			if act.Kind == "call" && act.CallTargetKey != "" {
				adj[k] = appendUniqueStr(adj[k], act.CallTargetKey)
			} else if act.Kind == "event_emit" && act.EventName != "" {
				for _, sub := range graph.EventSubscribers[normalizeEventKey(act.EventName)] {
					adj[k] = appendUniqueStr(adj[k], sub)
				}
			}
		}
	}

	// 2. 执行标准 Tarjan 算法提取全部规模大于 1 或存在自环的强连通分量
	index := map[string]int{}
	lowlink := map[string]int{}
	onStack := map[string]bool{}
	var stack []string
	curIdx := 0
	sccSeq := 0
	sccByFunc := map[string]string{}
	sccMembers := map[string][]string{}

	var strong func(v string)
	strong = func(v string) {
		curIdx++
		index[v] = curIdx
		lowlink[v] = curIdx
		stack = append(stack, v)
		onStack[v] = true
		for _, w := range adj[v] {
			if index[w] == 0 {
				strong(w)
				if lowlink[w] < lowlink[v] {
					lowlink[v] = lowlink[w]
				}
			} else if onStack[w] {
				if index[w] < lowlink[v] {
					lowlink[v] = index[w]
				}
			}
		}
		if lowlink[v] == index[v] {
			var comp []string
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				onStack[w] = false
				comp = append(comp, w)
				if w == v {
					break
				}
			}
			hasSelfLoop := false
			if len(comp) == 1 {
				for _, nb := range adj[comp[0]] {
					if nb == comp[0] {
						hasSelfLoop = true
						break
					}
				}
			}
			if len(comp) > 1 || hasSelfLoop {
				sccSeq++
				sid := fmt.Sprintf("SCC-%02d", sccSeq)
				var syms []string
				for _, k := range comp {
					sccByFunc[k] = sid
					if m := graph.Funcs[k]; m != nil {
						syms = append(syms, m.Symbol)
					} else {
						syms = append(syms, k)
					}
				}
				sort.Strings(syms)
				sccMembers[sid] = syms
			}
		}
	}

	for _, sk := range startKeys {
		if index[sk] == 0 {
			strong(sk)
		}
	}
	return sccByFunc, sccMembers
}

// isMutatingDBOp 判断数据库/缓存操作类型是否会改变持久化或锁状态
// 请求体
// op 操作类型枚举字符串
// 响应体
// ok 是否为变更类操作
func isMutatingDBOp(op string) bool {
	// 1. 排除纯 READ，其余写入、CAS、删、锁与配额变更均为状态变异操作
	switch op {
	case "CREATE", "UPDATE", "CAS_UPDATE", "SOFT_DELETE", "HARD_DELETE", "CACHE_LOCK", "QUOTA_MUTATE":
		return true
	default:
		return false
	}
}

// normalizeTableToken 清洗 SQL 表名或 ORM 模型名中的引号与模式前缀
// 请求体
// raw 原始表名或模型名
// 响应体
// clean 规范小写表名
func normalizeTableToken(raw string) string {
	// 1. 去引号并取末段标识符转为小写
	s := strings.Trim(strings.TrimSpace(raw), "\"`'")
	if dot := strings.LastIndexByte(s, '.'); dot >= 0 {
		s = s[dot+1:]
	}
	return strings.ToLower(s)
}

// renderAPIClosureMarkdown 将 API 递归业务闭包、DB 状态与事务边界清单渲染为紧凑 Markdown
// 请求体
// m API 业务闭包清单指针
// 响应体
// md 人类与 Agent 可读的 Markdown 报告
func renderAPIClosureMarkdown(m *APIClosureManifest) string {
	// 1. 依次输出汇总统计、有序业务链、事务原子域、跨事务切分点、递归耦合表与环/未消解边
	var b strings.Builder
	fmt.Fprintf(&b, "## API Transitive Business Closure (`%s`)\n\n", m.RepoRoot)
	fmt.Fprintf(&b, "- Entries: **%d** · Nodes: **%d** · Leaves: **%d** · TxScopes: **%d** · CrossTxSplits: **%d**\n",
		m.Summary.EntryCount, m.Summary.NodeCount, m.Summary.LeafNodeCount, m.Summary.TxScopeCount, m.Summary.CrossTxSplitCount)
	fmt.Fprintf(&b, "- DB Tables (direct+FK): **%d** · Mutations: **%d** · Cycle Edges: **%d** · Unresolved Dynamic Edges: **%d** · World Flags: **%d**\n\n",
		m.Summary.DBTableCount, m.Summary.DBMutationCount, m.Summary.CycleEdgeCount, m.Summary.UnresolvedEdgeCount, m.Summary.WorldFlagCount)

	for _, e := range m.Entries {
		fmt.Fprintf(&b, "### Entry `%s %s` -> `%s` (%s:%d)\n", e.Method, e.Route, e.HandlerSymbol, e.File, e.Line)
		for _, n := range e.OrderedChain {
			indent := strings.Repeat("  ", n.Depth)
			leafTag := ""
			if n.IsLeaf {
				leafTag = " **[LEAF]**"
			}
			txTag := ""
			if n.TxScopeID != "" {
				txTag = fmt.Sprintf(" `[%s:%s]`", n.TxScopeID, n.TxBoundaryKind)
			} else if n.TxBoundaryKind != "NONE" && n.TxBoundaryKind != "" {
				txTag = fmt.Sprintf(" `[%s]`", n.TxBoundaryKind)
			}
			fmt.Fprintf(&b, "%s%d. `%s` (%s, %s, %s:%d)%s%s\n",
				indent, n.OrderIndex, n.Symbol, n.Layer, n.EdgeKind, n.File, n.Line, txTag, leafTag)
			for _, acc := range n.DBAccesses {
				extra := ""
				if len(acc.CASExpectedFrom) > 0 {
					extra += " cas_from=" + strings.Join(acc.CASExpectedFrom, "|")
				}
				if acc.TransitionTo != "" {
					extra += " to=" + acc.TransitionTo
				}
				if acc.ConservationDelta != "" {
					extra += " delta=(" + acc.ConservationDelta + ")"
				}
				fmt.Fprintf(&b, "%s   - DB `%s` `%s`%s (%s:%d)\n", indent, acc.Operation, acc.Table, extra, acc.File, acc.Line)
			}
			if len(n.RollbackBranches) > 0 {
				fmt.Fprintf(&b, "%s   - Rollback/Exception exits: `%s`\n", indent, strings.Join(n.RollbackBranches, "`, `"))
			}
		}
		b.WriteString("\n")
	}
	if len(m.TxScopes) > 0 {
		b.WriteString("### Atomic Transaction Scopes (`TxManager`)\n")
		for _, ts := range m.TxScopes {
			fmt.Fprintf(&b, "- `%s` (%s @ %s:%d): nodes=[%s] tables=[%s] rollback=[%s]\n",
				ts.ScopeID, ts.ManagerKind, ts.File, ts.Line,
				strings.Join(ts.AtomicNodes, ", "), strings.Join(ts.TouchedTables, ", "), strings.Join(ts.RollbackBranches, ", "))
		}
		b.WriteString("\n")
	}
	if len(m.CrossTxSplits) > 0 {
		b.WriteString("### Cross-Tx & Post-Commit Split Points (`R20`/`R21`)\n")
		for _, sp := range m.CrossTxSplits {
			fmt.Fprintf(&b, "- `%s` [%s] `%s` (tx=%s) -> `%s` (%s:%d)\n",
				sp.SplitID, sp.Kind, sp.FromNodeID, nonEmpty(sp.FromTxScopeID, "none"), sp.ToTarget, sp.File, sp.Line)
		}
		b.WriteString("\n")
	}
	if len(m.CycleEdges) > 0 {
		b.WriteString("### Detected Cycles (`R13 terminates_by` Required)\n")
		for _, cy := range m.CycleEdges {
			fmt.Fprintf(&b, "- `%s` `%s` -> `%s` (%s) SCC=[%s]\n",
				cy.CycleID, cy.FromNodeID, cy.ToSymbol, cy.EdgeKind, strings.Join(cy.SCCMembers, ", "))
		}
		b.WriteString("\n")
	}
	if len(m.UnresolvedEdges) > 0 {
		b.WriteString("### Unresolved Dynamic Edges (`SPECIFICATION_GAP` Until Bound/Waived)\n")
		for _, ue := range m.UnresolvedEdges {
			fmt.Fprintf(&b, "- `%s` `%s` (`%s:%d`): %s candidates=[%s]\n",
				ue.EdgeID, ue.CallExpr, ue.File, ue.Line, ue.Reason, strings.Join(ue.Candidates, ", "))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// expandedSubtreeHasSideEffects 判断逃逸事务的子调用树是否包含 DB 读写、事件派发或有状态业务层操作
// 请求体
// nodes 本次子调用展开出的节点切片
// targetMeta 被调函数元数据指针（可为 nil）
// 响应体
// ok 包含有状态副作用返回 true
func expandedSubtreeHasSideEffects(nodes []BusinessClosureNode, targetMeta *closureFuncMeta) bool {
	// 1. 扫描展开节点上的数据库访问、领域事件派发与分层标记
	for _, n := range nodes {
		if len(n.DBAccesses) > 0 || len(n.EmittedEvents) > 0 {
			return true
		}
		switch n.Layer {
		case "repository", "gateway":
			return true
		}
	}
	if targetMeta != nil {
		for _, act := range targetMeta.Actions {
			if act.Kind == "db_access" || act.Kind == "event_emit" || act.Kind == "external_rpc" || act.Kind == "async_spawn" {
				return true
			}
		}
	}
	return false
}
