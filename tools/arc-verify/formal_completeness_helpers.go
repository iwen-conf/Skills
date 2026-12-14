package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	casDynamicDollarPrefix = "$"
	casDynamicQueryPrefix  = "?"
	casGuardPrefix         = "guard:"
	worldFlagCountColumn   = "count"
)

// coversCrossTxSplit 判断跨事务或提交后异步切分点是否在形式化规格中映射为独立事件或动作
// 请求体
// sp 跨事务切分点结构
// 响应体
// ok 已覆盖返回 true
func (v *formalSpecCoverageView) coversCrossTxSplit(sp CrossTxSplitPoint) bool {
	// 1. 优先检查 code_bindings.cross_tx_splits，其次按切分目标事件/动作名精确匹配
	if v.ClosureModel != nil {
		if sb, ok := v.ClosureModel.CodeBindings.CrossTxSplits[sp.SplitID]; ok && strings.TrimSpace(sb.Event) != "" {
			return true
		}
	}
	return v.coversEventOrAction(sp.ToTarget)
}

// coversEventOrAction 判断事件名、主题名或目标符号是否精确匹配规格中的事件或动作（禁用宽泛子串匹配）
// 请求体
// target 目标事件名或动作名
// 响应体
// ok 匹配返回 true
func (v *formalSpecCoverageView) coversEventOrAction(target string) bool {
	// 1. 仅允许精确归一化、驼峰转蛇形与标准事件/动作前缀剥离后的等值匹配
	for _, cand := range eventActionVariants(target) {
		if v.EventAndActionTokens[cand] {
			return true
		}
	}
	return false
}

// modeledClosureEntitiesForTables 返回与指定数据表切片对应的全部已建模 .closure.yaml 实体名（去重有序）
// 请求体
// tables 数据表名切片
// 响应体
// entities 命中的唯一实体名列表
func (v *formalSpecCoverageView) modeledClosureEntitiesForTables(tables []string) []string {
	// 1. 遍历实体表映射，收集所有匹配到的唯一实体名
	if v.ClosureModel == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, tbl := range tables {
		for eName := range v.ClosureModel.Entities {
			if !seen[eName] && entityMatchesTable(eName, tbl, v.ClosureModel.CodeBindings.Entities) {
				seen[eName] = true
				out = append(out, eName)
			}
		}
	}
	sort.Strings(out)
	return out
}

// coversAtomicTxAggregation 核对同一事务涉及的多实体是否被归入同一个 tx_scopes 原子域
// 请求体
// modeledEnts 该事务触碰的全部已建模实体名列表
// 响应体
// ok 存在单一 tx_scopes 条目同时覆盖全部实体返回 true
func (v *formalSpecCoverageView) coversAtomicTxAggregation(modeledEnts []string) bool {
	// 1. 逐个检查每个 tx_scopes 条目，确认单个原子域同时包含 modeledEnts 全部实体的流转
	if v.ClosureModel == nil || len(modeledEnts) < 2 {
		return false
	}
	for scName, sc := range v.ClosureModel.TxScopes {
		if v.txScopeCoversEntities(scName, sc, modeledEnts, false) {
			return true
		}
	}
	return false
}

// resolveClosureAtomicMemberEntity 将 atomic_transitions 中的流转 ID 或 <entity>.created_by / @create:<entity> 解析为实体名
// 请求体
// raw atomic_transitions 单项文本
// tidToEnt 流转 ID 到实体名的索引表
// entities 模型实体字典
// 响应体
// entName 解析出的实体名（未命中为空）
func resolveClosureAtomicMemberEntity(raw string, tidToEnt map[string]string, entities map[string]closureEntityYAML) string {
	// 1. 优先查流转 ID，其次识别 <entity>.created_by 与 @create:<entity>
	tok := strings.TrimSpace(raw)
	if tok == "" {
		return ""
	}
	if eName := tidToEnt[tok]; eName != "" {
		return eName
	}
	cand := ""
	if strings.HasSuffix(tok, ".created_by") {
		cand = strings.TrimSpace(strings.TrimSuffix(tok, ".created_by"))
	} else if strings.HasPrefix(tok, "@create:") {
		cand = strings.TrimSpace(strings.TrimPrefix(tok, "@create:"))
	}
	if cand != "" {
		if _, ok := entities[cand]; ok {
			return cand
		}
	}
	return ""
}

// txScopeCoversEntities 判断单个 tx_scopes 定义是否完整覆盖指定实体集合
// 请求体
// scName 事务作用域名称
// sc 事务作用域配置
// modeledEnts 目标实体名集合
// allowTablesOnly 是否允许仅凭 tables 声明匹配（用于 rollback_on 校验）
// 响应体
// ok 完整覆盖返回 true
func (v *formalSpecCoverageView) txScopeCoversEntities(scName string, sc closureTxScopeYAML, modeledEnts []string, allowTablesOnly bool) bool {
	// 1. 收集该作用域的 atomic_transitions、created_by.tx_scope 及显式标注 tx_scope 所属的实体集合
	tidToEnt := map[string]string{}
	covered := map[string]bool{}
	for eName, ent := range v.ClosureModel.Entities {
		if strings.TrimSpace(ent.CreatedBy.TxScope) == scName {
			covered[eName] = true
		}
		for _, tr := range ent.Transitions {
			tidToEnt[tr.ID] = eName
			if strings.TrimSpace(tr.TxScope) == scName {
				covered[eName] = true
			}
		}
	}
	for _, tid := range sc.AtomicTransitions {
		if eName := resolveClosureAtomicMemberEntity(tid, tidToEnt, v.ClosureModel.Entities); eName != "" {
			covered[eName] = true
		}
	}
	if allowTablesOnly {
		for _, tbl := range sc.Tables {
			for eName := range v.ClosureModel.Entities {
				if entityMatchesTable(eName, tbl, v.ClosureModel.CodeBindings.Entities) {
					covered[eName] = true
				}
			}
		}
	}
	for _, want := range modeledEnts {
		if !covered[want] {
			return false
		}
	}
	return len(modeledEnts) > 0
}

// coversCycleEdge 逐个核对单条业务/事件闭环边是否具备专属终止条件或活性属性（禁用通用全局布尔放行）
// 请求体
// cy 闭环边摘要
// manifest 所属 API 闭包清单指针
// 响应体
// ok 已针对该环路声明终止条件返回 true
func (v *formalSpecCoverageView) coversCycleEdge(cy ClosureCycleEdge, manifest *APIClosureManifest) bool {
	// 1. 收集该环路关联的节点表名、事件名、接收者域词干与方法短名
	cycleTables, cycleEvents, cycleDomains := collectCycleContext(cy, manifest)

	// 2. 对 .closure.yaml：检查显式 code_bindings.cycle_terminations 或匹配该环路的 terminates_by 流转
	if v.SpecKind == "closure" && v.ClosureModel != nil {
		for k, boundID := range v.ClosureModel.CodeBindings.CycleTerminations {
			nk := normalizeGateToken(k)
			if nk == normalizeGateToken(cy.CycleID) || nk == normalizeGateToken(cy.ToSymbol) || nk == camelToSnakeGateToken(cy.ToSymbol) {
				nb := normalizeGateToken(boundID)
				if nb != "" && (v.CycleTermByID[nb] || v.LivenessRuleIDs[nb]) {
					return true
				}
			}
		}
		for _, ct := range v.CycleTerminatingTransitions {
			for _, tbl := range cycleTables {
				if entityMatchesTable(ct.EntityName, tbl, v.ClosureModel.CodeBindings.Entities) {
					return true
				}
			}
			entVars := map[string]bool{}
			addEntityAliases(entVars, ct.EntityName)
			for _, dom := range cycleDomains {
				for _, dv := range tableNameVariants(dom) {
					if entVars[dv] {
						return true
					}
				}
			}
			trTokens := map[string]bool{}
			addEventActionAliases(trTokens, ct.Event)
			addEventActionAliases(trTokens, ct.TransID)
			for _, ev := range cycleEvents {
				for _, evTok := range eventActionVariants(ev) {
					if trTokens[evTok] {
						return true
					}
				}
			}
		}
		return false
	}

	// 3. 对 .qnt/.tla：检查显式 @cycle_terminates 注释或专属命名 temporal/liveness 属性（排除通用 EventuallyComplete）
	for _, key := range []string{normalizeGateToken(cy.CycleID), normalizeGateToken(cy.ToSymbol), camelToSnakeGateToken(cy.ToSymbol)} {
		if prop, ok := v.ExplicitCycleAnnots[key]; ok && prop != "" {
			if strings.Contains(v.RawLower, strings.ToLower(prop)) {
				return true
			}
		}
	}
	wantTokens := map[string]bool{}
	wantTokens[normalizeGateToken(cy.CycleID)] = true
	for _, tbl := range cycleTables {
		addEntityAliases(wantTokens, tbl)
		wantTokens[normalizeGateToken("st_"+tbl)] = true
	}
	for _, dom := range cycleDomains {
		addEntityAliases(wantTokens, dom)
		wantTokens[normalizeGateToken("st_"+dom)] = true
	}
	for _, ev := range cycleEvents {
		addEventActionAliases(wantTokens, ev)
	}
	delete(wantTokens, "")
	for defName, defBody := range v.CustomTemporalDefs {
		for _, rawTok := range reGateIdentTok.FindAllString(defName+" "+defBody, -1) {
			for _, cand := range eventActionVariants(rawTok) {
				if wantTokens[cand] {
					return true
				}
			}
			for _, cand := range tableNameVariants(strings.TrimPrefix(rawTok, "st_")) {
				if wantTokens[cand] {
					return true
				}
			}
		}
	}
	return false
}

// collectCycleContext 从闭包清单中提取指定环路边涉及的数据表、派发事件、方法短名与领域词干
// 请求体
// cy 闭环边摘要
// manifest API 闭包清单指针
// 响应体
// tables 环路节点触碰的表名列表
// events 环路节点派发的事件与方法短名列表
// domains 环路符号对应的业务域词干列表
func collectCycleContext(cy ClosureCycleEdge, manifest *APIClosureManifest) (tables, events, domains []string) {
	// 1. 汇总 SCC 成员符号与起点/终点节点 ID，反查清单节点上的 DB 访问与事件派发
	memberSet := map[string]bool{}
	for _, sym := range append([]string{cy.ToSymbol}, cy.SCCMembers...) {
		if strings.TrimSpace(sym) == "" {
			continue
		}
		memberSet[sym] = true
		if dot := strings.LastIndexByte(sym, '.'); dot >= 0 {
			recv := strings.TrimSpace(sym[:dot])
			meth := strings.TrimSpace(sym[dot+1:])
			if meth != "" {
				events = appendUniqueStr(events, meth)
			}
			if recv != "" {
				domains = appendUniqueStr(domains, recv)
				domains = appendUniqueStr(domains, stripArchSuffix(recv))
			}
		} else {
			events = appendUniqueStr(events, sym)
		}
	}
	if manifest != nil {
		for _, entry := range manifest.Entries {
			for _, node := range entry.OrderedChain {
				if node.NodeID != cy.FromNodeID && node.NodeID != cy.ToNodeID && !memberSet[node.Symbol] {
					continue
				}
				for _, acc := range node.DBAccesses {
					if acc.Table != "" {
						tables = appendUniqueStr(tables, acc.Table)
					}
				}
				for _, ev := range node.EmittedEvents {
					events = appendUniqueStr(events, ev)
				}
			}
		}
	}
	return tables, events, domains
}

// stripArchSuffix 去除结构体常见架构分层后缀以提取核心业务领域名
// 请求体
// name 原始结构体或接收者名
// 响应体
// stem 剥离后缀后的领域名
func stripArchSuffix(name string) string {
	// 1. 依次尝试剥离 Service/UseCase/Workflow/Handler/Controller/Repo/Consumer 后缀
	s := camelToSnakeGateToken(name)
	for _, suf := range []string{"_service", "_use_case", "_usecase", "_workflow", "_handler", "_controller", "_repository", "_repo", "_consumer", "_worker"} {
		if strings.HasSuffix(s, suf) && len(s) > len(suf) {
			return strings.TrimSuffix(s, suf)
		}
	}
	return s
}

// isAbortActionName 判断形式化动作名是否表示失败、取消、回滚、拒绝或超时分支
// 请求体
// name 动作名
// 响应体
// ok 属于异常/回滚语义返回 true
func isAbortActionName(name string) bool {
	// 1. 匹配常见异常回滚动作关键字
	low := strings.ToLower(name)
	for _, kw := range []string{"fail", "cancel", "abort", "rollback", "reject", "timeout", "error", "err_"} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// isGenericLivenessName 判断属性名是否为导出器默认自带的通用终态活性属性（不得用于放行特定代码环路）
// 请求体
// name 属性定义名称
// 响应体
// ok 属于通用默认属性返回 true
func isGenericLivenessName(name string) bool {
	// 1. 排除 export-tla / export-quint 默认生成的通用属性与规范骨架名
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "eventuallycomplete", "eventually_complete", "complete", "spec", "init", "next", "vars", "safetyinv", "resourceconservation", "varboundsinv", "var_bounds_inv":
		return true
	default:
		return false
	}
}

// hasResolvedDynamicEdge 检查动态派发边是否已在 code_bindings.resolved_dynamic_edges 中精确消解
// 请求体
// callExpr 动态调用表达式
// edgeID 动态边 ID
// 响应体
// ok 已显式消解返回 true
func (v *formalSpecCoverageView) hasResolvedDynamicEdge(callExpr, edgeID string) bool {
	// 1. 按调用表达式或边 ID 精确查找非空目标实现列表（禁用子串包含）
	if v.ClosureModel == nil {
		return false
	}
	cNorm := normalizeGateToken(callExpr)
	eNorm := normalizeGateToken(edgeID)
	for k, targets := range v.ClosureModel.CodeBindings.ResolvedDynamicEdges {
		if len(targets) == 0 {
			continue
		}
		nk := normalizeGateToken(k)
		if nk == cNorm || nk == eNorm {
			return true
		}
	}
	return false
}

// entityMatchesTable 判断形式化实体名是否与指定数据库表名精确或单复数对应
// 请求体
// entityName 形式化实体名
// table 数据库表名
// bindings 显式实体表绑定映射
// 响应体
// ok 对应返回 true
func entityMatchesTable(entityName, table string, bindings map[string]closureEntityBindingYAML) bool {
	// 1. 先检查显式 code_bindings.entities，再比对精确归一化与单复数变形集合交集
	tSet := map[string]bool{}
	for _, tv := range tableNameVariants(table) {
		tSet[tv] = true
	}
	if b, ok := bindings[entityName]; ok && strings.TrimSpace(b.Table) != "" {
		for _, bv := range tableNameVariants(b.Table) {
			if tSet[bv] {
				return true
			}
		}
	}
	for _, ev := range tableNameVariants(entityName) {
		if tSet[ev] {
			return true
		}
	}
	return false
}

// tableNameVariants 生成数据表或实体名的精确归一化与合法单复数变形集合（不含宽泛子串）
// 请求体
// raw 原始表名或实体名
// 响应体
// variants 去重后的精确与单复数形态切片
func tableNameVariants(raw string) []string {
	// 1. 剥离 lock:/quota: 前缀并展开单数及 s/es/ies 复数变形
	clean := strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(raw)), "lock:"), "quota:")
	norm := normalizeGateToken(clean)
	if norm == "" {
		return nil
	}
	var out []string
	out = appendUniqueStr(out, norm)
	sing := singularizeWord(norm)
	out = appendUniqueStr(out, sing)
	if strings.HasSuffix(norm, "s") && len(norm) > 2 && !strings.HasSuffix(norm, "ss") {
		trimS := norm[:len(norm)-1]
		out = appendUniqueStr(out, trimS)
		out = appendUniqueStr(out, trimS+"s")
	}
	out = appendUniqueStr(out, sing+"s")
	out = appendUniqueStr(out, sing+"es")
	if strings.HasSuffix(sing, "y") && len(sing) > 1 {
		out = appendUniqueStr(out, sing[:len(sing)-1]+"ies")
	}
	return out
}

// camelToSnakeGateToken 将驼峰标识符转换为小写下划线归一化词元（如 OrderPaid -> order_paid）
// 请求体
// raw 原始标识符
// 响应体
// token 小写蛇形归一化词元
func camelToSnakeGateToken(raw string) string {
	// 1. 在小写/数字到大写或连续大写结尾处插入下划线，再统一归一化
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	var b strings.Builder
	runes := []rune(s)
	for i, r := range runes {
		if i > 0 && r >= 'A' && r <= 'Z' {
			prev := runes[i-1]
			nextLower := i+1 < len(runes) && runes[i+1] >= 'a' && runes[i+1] <= 'z'
			if (prev >= 'a' && prev <= 'z') || (prev >= '0' && prev <= '9') || (prev >= 'A' && prev <= 'Z' && nextLower) {
				b.WriteByte('_')
			}
		}
		b.WriteRune(r)
	}
	return normalizeGateToken(b.String())
}

// eventActionVariants 生成事件名或动作名的精确匹配变体（支持驼峰转蛇形与标准事件/动作前缀剥离）
// 请求体
// raw 原始事件名、主题名或动作名
// 响应体
// variants 去重后的精确事件/动作匹配变体
func eventActionVariants(raw string) []string {
	// 1. 收集普通归一化与蛇形归一化形式，并仅剥离标准事件/动作前缀（禁任意子串）
	var out []string
	for _, base := range []string{normalizeGateToken(raw), camelToSnakeGateToken(raw)} {
		if base == "" {
			continue
		}
		out = appendUniqueStr(out, base)
		for _, pref := range []string{"on_", "ev_", "event_", "step_", "tx_", "handle_", "consume_"} {
			if strings.HasPrefix(base, pref) && len(base) > len(pref) {
				out = appendUniqueStr(out, strings.TrimPrefix(base, pref))
			}
		}
	}
	return out
}

// addEventActionAliases 将事件或动作的精确变体登记进覆盖集合
// 请求体
// dst 目标事件/动作集合
// raw 原始事件或动作名
// 响应体
// 无
func addEventActionAliases(dst map[string]bool, raw string) {
	// 1. 写入全部精确事件/动作变体
	for _, v := range eventActionVariants(raw) {
		dst[v] = true
	}
}

// addEntityAliases 将名称及其单数、复数归一化别名登记进覆盖集合
// 请求体
// dst 目标别名集合
// raw 原始名称
// 响应体
// 无
func addEntityAliases(dst map[string]bool, raw string) {
	// 1. 登记精确与单复数归一化形式
	for _, v := range tableNameVariants(raw) {
		dst[v] = true
	}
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

// isDynamicCASValue 判断 CAS 期望值是否为占位符、绑定变量、纯数字版本号或守卫表达式而非具体状态常量
// 请求体
// raw 原始 CAS 期望值
// 响应体
// ok 属于非具体状态返回 true
func isDynamicCASValue(raw string) bool {
	// 1. 识别 $/?/:/@ 绑定变量、guard: 前缀与纯数字乐观锁版本号
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" ||
		strings.HasPrefix(s, casDynamicDollarPrefix) ||
		strings.HasPrefix(s, casDynamicQueryPrefix) ||
		strings.HasPrefix(s, ":") ||
		strings.HasPrefix(s, "@") ||
		strings.HasPrefix(s, casGuardPrefix) {
		return true
	}
	allDigits := true
	for _, ch := range s {
		if ch < '0' || ch > '9' {
			allDigits = false
			break
		}
	}
	return allDigits
}

// expandCASFromExpr 展开 IN (...) 或逗号分隔的 CAS 起始态表达式为单项列表
// 请求体
// raw 原始期望起始态片段
// 响应体
// parts 去掉引号后的单项切片
func expandCASFromExpr(raw string) []string {
	// 1. 剥离 IN 关键字与外层括号，再按逗号拆出具体状态名
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	upper := strings.ToUpper(s)
	inIdx := -1
	for _, pat := range []string{" IN (", " IN(", "IN (", "IN("} {
		if i := strings.Index(upper, pat); i >= 0 {
			inIdx = i
			break
		}
	}
	if inIdx >= 0 {
		if paren := strings.Index(s[inIdx:], "("); paren >= 0 {
			s = strings.TrimSpace(s[inIdx+paren:])
		}
	}
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") && len(s) >= 2 {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	var parts []string
	for _, p := range strings.Split(s, ",") {
		val := strings.Trim(strings.TrimSpace(p), `'"`)
		if val != "" {
			parts = append(parts, val)
		}
	}
	return parts
}

// concreteCASFromStates 从 CAS 期望起始态列表中提取全部具体状态常量（跳过 $/?/guard:）
// 请求体
// expectedFrom CAS 期望起始态列表
// 响应体
// states 去重后的小写具体起始态
func concreteCASFromStates(expectedFrom []string) []string {
	// 1. 展开 IN/逗号列表并过滤非具体占位符，保留每一个具体起始态
	var out []string
	for _, raw := range expectedFrom {
		for _, part := range expandCASFromExpr(raw) {
			if isDynamicCASValue(part) {
				continue
			}
			out = appendUniqueStr(out, strings.ToLower(strings.TrimSpace(part)))
		}
	}
	return out
}

// stripFormalComments 去除 .qnt/.tla 中的 //、\* 行注释及 /* */、可嵌套 (* *) 块注释，保留字符串字面量
// 请求体
// src 原始规格文本
// 响应体
// out 去除注释后的文本
func stripFormalComments(src string) string {
	// 1. 扫描复制非注释字符；仅双引号为字符串（单引号是 TLA/Quint 的 primed 变量）
	var b strings.Builder
	i := 0
	n := len(src)
	for i < n {
		if src[i] == '"' {
			b.WriteByte('"')
			i++
			for i < n {
				b.WriteByte(src[i])
				if src[i] == '\\' && i+1 < n {
					i++
					b.WriteByte(src[i])
					i++
					continue
				}
				if src[i] == '"' {
					i++
					break
				}
				i++
			}
			continue
		}
		if i+1 < n && ((src[i] == '/' && src[i+1] == '/') || (src[i] == '\\' && src[i+1] == '*')) {
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		if i+1 < n && src[i] == '/' && src[i+1] == '*' {
			i += 2
			for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			if i+1 < n {
				i += 2
			}
			b.WriteByte(' ')
			continue
		}
		if i+1 < n && src[i] == '(' && src[i+1] == '*' {
			depth := 1
			i += 2
			for i+1 < n && depth > 0 {
				if src[i] == '(' && src[i+1] == '*' {
					depth++
					i += 2
					continue
				}
				if src[i] == '*' && src[i+1] == ')' {
					depth--
					i += 2
					continue
				}
				i++
			}
			b.WriteByte(' ')
			continue
		}
		b.WriteByte(src[i])
		i++
	}
	return b.String()
}

// stripFormalStrings 将 .qnt/.tla 字符串字面量替换为空格，便于独立标识符词界匹配
// 请求体
// src 已去注释的规格文本
// 响应体
// out 去除字符串后的文本
func stripFormalStrings(src string) string {
	// 1. 将双引号字符串整体替换为空格，避免把字符串内单词当成常量标识符
	var b strings.Builder
	i := 0
	n := len(src)
	for i < n {
		if src[i] == '"' {
			b.WriteByte(' ')
			i++
			for i < n {
				if src[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if src[i] == '"' {
					i++
					break
				}
				i++
			}
			b.WriteByte(' ')
			continue
		}
		b.WriteByte(src[i])
		i++
	}
	return b.String()
}

// qntTlaActionCoversFromTo 判断某个 .qnt/.tla 动作体是否同时包含具体起始态与目标态字面量
// 请求体
// bodies 去注释后的动作体列表
// from 具体起始态
// to 目标态
// 响应体
// ok 存在同一动作同时覆盖 from 与 to 返回 true
func qntTlaActionCoversFromTo(bodies []string, from, to string) bool {
	// 1. 每个具体起始态必须与目标态共同出现在同一个动作体中，仅声明 const 不足以免放行缺失流转
	for _, body := range bodies {
		if formalSpecHasStateLiteral(body, from) && formalSpecHasStateLiteral(body, to) {
			return true
		}
	}
	return false
}

// formalSpecHasStateLiteral 判断去注释后的 .qnt/.tla 文本是否以引号字面量或独立标识符（常量）形式声明该状态
// 请求体
// rawLower 小写规格原文
// state 小写状态名
// 响应体
// ok 以引号或独立标识符词界命中返回 true
func formalSpecHasStateLiteral(rawLower, state string) bool {
	// 1. 先去注释，再匹配 "state"/'state'，最后在去字符串后的代码中按标识符词界匹配常量名
	state = strings.ToLower(strings.TrimSpace(state))
	if state == "" {
		return false
	}
	code := stripFormalComments(rawLower)
	if strings.Contains(code, `"`+state+`"`) || strings.Contains(code, `'`+state+`'`) {
		return true
	}
	identSrc := stripFormalStrings(code)
	reIdent := regexp.MustCompile(`\b` + regexp.QuoteMeta(state) + `\b`)
	return reIdent.MatchString(identSrc)
}

// splitTableColumn 拆分 table.column 形式的 world_flags 源路径
// 请求体
// src 小写源路径
// 响应体
// table 表名
// column 列名
// ok 拆分成功返回 true
func splitTableColumn(src string) (table, column string, ok bool) {
	// 1. 按第一个点拆出表名与列名，缺任一侧则失败
	src = strings.ToLower(strings.TrimSpace(src))
	dot := strings.IndexByte(src, '.')
	if dot <= 0 || dot >= len(src)-1 {
		return "", "", false
	}
	return src[:dot], src[dot+1:], true
}

// buildStoryWorldFlagBound 从 Storyline world_flags 建立键、精确源路径与表名的绑定集合
// 请求体
// worldFlags Storyline 已声明的 world_flags 映射
// 响应体
// bound 小写键、table.column、异步主题归一化变体与表名命中集合
func buildStoryWorldFlagBound(worldFlags map[string]string) map[string]bool {
	// 1. 登记 flag 键、精确源路径、topic 变体，并保留表名供纯 *.count 回退项按表匹配
	bound := map[string]bool{}
	for k, v := range worldFlags {
		bound[strings.ToLower(strings.TrimSpace(k))] = true
		rawVal := strings.TrimSpace(v)
		val := strings.ToLower(rawVal)
		if val == "" {
			continue
		}
		bound[val] = true
		if strings.HasPrefix(val, "topic:") {
			rawTopic := strings.TrimSpace(rawVal[len("topic:"):])
			for _, cand := range eventActionVariants(rawTopic) {
				bound["topic_tok:"+cand] = true
			}
		}
		if table, _, ok := splitTableColumn(val); ok {
			bound[table] = true
		}
	}
	return bound
}

// storyWorldFlagCovered 判断 SuggestedWorldFlags 的一项是否已被 Storyline world_flags 绑定
// 请求体
// flagKey 推荐标志键名
// src 推荐源路径（table.column / lock: / topic:）
// bound 已绑定集合
// 响应体
// ok 已覆盖返回 true
func storyWorldFlagCovered(flagKey, src string, bound map[string]bool) bool {
	// 1. 允许键名、精确 table.column 或 topic: 事件变体命中；仅无状态/金额列的 *.count 回退项允许按表名放行
	if bound[strings.ToLower(strings.TrimSpace(flagKey))] {
		return true
	}
	rawSrc := strings.TrimSpace(src)
	srcLow := strings.ToLower(rawSrc)
	if srcLow != "" && bound[srcLow] {
		return true
	}
	if strings.HasPrefix(srcLow, "topic:") {
		rawTopic := strings.TrimSpace(rawSrc[len("topic:"):])
		for _, cand := range eventActionVariants(rawTopic) {
			if bound["topic_tok:"+cand] {
				return true
			}
		}
		return false
	}
	table, column, ok := splitTableColumn(srcLow)
	if !ok {
		return false
	}
	return column == worldFlagCountColumn && bound[table]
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

// collectNonTxNodeMutatingTables 收集不属于任何 TxScope 的业务节点自身及其直属非事务子节点触碰的全部变更数据表
// 请求体
// node 当前业务节点
// nodeByID 同入口链路的节点 ID 索引表
// 响应体
// tables 去重排序后的变更表名切片
func collectNonTxNodeMutatingTables(node BusinessClosureNode, nodeByID map[string]BusinessClosureNode) []string {
	// 1. 收集本节点及直属非事务子节点上的所有变更型数据库/锁操作表名
	var out []string
	for _, acc := range node.DBAccesses {
		if isMutatingDBOp(acc.Operation) && acc.Table != "" {
			out = appendUniqueStr(out, acc.Table)
		}
	}
	for _, cid := range node.Children {
		child, ok := nodeByID[cid]
		if !ok || child.TxScopeID != "" {
			continue
		}
		for _, acc := range child.DBAccesses {
			if isMutatingDBOp(acc.Operation) && acc.Table != "" {
				out = appendUniqueStr(out, acc.Table)
			}
		}
	}
	sort.Strings(out)
	return out
}

// coversNonTxNodeRollback 核对无 TxManager 包装的变更节点（单表 CAS 或异步消费者）异常回滚分支是否已在规格中建模
// 请求体
// node 业务节点摘要
// touchedTables 该节点涉及的变更表名列表
// 响应体
// ok 已覆盖返回 true
func (v *formalSpecCoverageView) coversNonTxNodeRollback(node BusinessClosureNode, touchedTables []string) bool {
	// 1. 对 .closure.yaml：核对涉及表对应的每个实体均具备 kind: exception、race_policy 或 tx_scopes.rollback_on
	if v.SpecKind == "closure" && v.ClosureModel != nil {
		modeledEnts := v.modeledClosureEntitiesForTables(touchedTables)
		if len(modeledEnts) == 0 {
			return false
		}
		for _, eName := range modeledEnts {
			ent := v.ClosureModel.Entities[eName]
			covered := v.EntityHasException[eName] || len(ent.RacePolicy) > 0
			if !covered {
				for scName, sc := range v.ClosureModel.TxScopes {
					if len(sc.RollbackOn) > 0 && v.txScopeCoversEntities(scName, sc, []string{eName}, true) {
						covered = true
						break
					}
				}
			}
			if !covered {
				return false
			}
		}
		return true
	}
	// 2. 对 .qnt/.tla：核对 @rollback_on 注释或针对变更表的失败/取消/冲突动作
	if v.AbortCoveredTables[normalizeGateToken(node.NodeID)] || v.AbortCoveredTables[normalizeGateToken(node.Symbol)] {
		return true
	}
	checked := 0
	for _, tbl := range touchedTables {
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

// isPureFKCountSource 判断世界状态候选项是否属于无状态/金额列时的纯外键计数回退项
// 请求体
// srcLow 小写来源标识（如 audit_links.count）
// kind 候选项类别（可为空）
// 响应体
// ok 属于纯外键计数回退项返回 true
func isPureFKCountSource(srcLow, kind string) bool {
	// 1. 仅允许显式 .count 后缀或 sql_fk 类别按表名回退匹配
	return strings.HasSuffix(strings.TrimSpace(srcLow), ".count") || strings.EqualFold(strings.TrimSpace(kind), "sql_fk")
}
