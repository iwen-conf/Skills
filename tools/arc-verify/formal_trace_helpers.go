package main

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// observedTraceStep 描述归一化后的单步真实运行时轨迹记录（来自账本或JSONL）
type observedTraceStep struct {
	// StepIndex 步骤序号
	StepIndex int
	// RouteID 所属路由标识
	RouteID string
	// Choice 执行的动作或事件名
	Choice string
	// BeforeState 动作前观测状态映射
	BeforeState FactMap
	// AfterState 动作后观测状态映射
	AfterState FactMap
	// ActualStatus 动作后状态简写
	ActualStatus string
}

// validateTracesAgainstSpec 将真实运行轨迹与 .closure.yaml 或 Quint ITF 模型执行逐转移合法性校核
// 请求体
// specPath 形式化规格路径（.closure.yaml | .itf.json）
// traceSource 轨迹来源说明
// steps 归一化后的真实运行时步骤列表
// 响应体
// rep 包含 PASS/FAIL/SPECIFICATION_GAP/BLOCKED 判定的轨迹一致性报告指针
// err 规格读取或解析错误
func validateTracesAgainstSpec(specPath, traceSource string, steps []observedTraceStep) (*TraceConformanceReport, error) {
	// 1. 空轨迹集直接判 BLOCKED，禁止空跑冒充 PASS
	rep := &TraceConformanceReport{
		SpecPath:    specPath,
		TraceSource: traceSource,
		Verdict:     string(VerdictPass),
	}
	if len(steps) == 0 {
		rep.Verdict = string(VerdictBlocked)
		return rep, nil
	}
	raw, err := os.ReadFile(specPath)
	if err != nil {
		return nil, fmt.Errorf("read formal spec %s: %w", specPath, err)
	}
	low := strings.ToLower(specPath)
	if strings.HasSuffix(low, ".itf.json") || strings.HasSuffix(low, ".json") {
		return validateTracesAgainstITF(specPath, traceSource, steps)
	}

	// 2. 解析 .closure.yaml 构建允许流转表、ignores 表与不变量列表
	var model closureModelYAML
	if err := yaml.Unmarshal(raw, &model); err != nil {
		return nil, fmt.Errorf("parse closure spec %s: %w", specPath, err)
	}
	for i, st := range steps {
		rep.StepsChecked++
		entName, evName := splitChoiceEntityEvent(st.Choice, &model)
		ent, okEnt := model.Entities[entName]
		if !okEnt {
			rep.SpecGapCount++
			rep.Findings = append(rep.Findings, TraceConformanceFinding{
				StepIndex:      i + 1,
				RouteID:        st.RouteID,
				Choice:         st.Choice,
				Classification: "SPECIFICATION_GAP",
				Reason:         fmt.Sprintf("运行轨迹动作 %q 所属实体未在形式化模型中声明", st.Choice),
			})
			continue
		}
		beforeSt := extractObservedEntityState(entName, &model, st.BeforeState, "")
		afterSt := extractObservedEntityState(entName, &model, st.AfterState, st.ActualStatus)
		matched, classification, reason := checkClosureTransition(ent, evName, beforeSt, afterSt)
		if !matched {
			if classification == "SPECIFICATION_GAP" {
				rep.SpecGapCount++
			} else {
				rep.FailCount++
			}
			rep.Findings = append(rep.Findings, TraceConformanceFinding{
				StepIndex:      i + 1,
				RouteID:        st.RouteID,
				Choice:         st.Choice,
				Classification: classification,
				BeforeState:    beforeSt,
				AfterState:     afterSt,
				Reason:         reason,
			})
			continue
		}
		if invErr := checkClosureInvariantsOnAfterState(&model, entName, afterSt, st.AfterState); invErr != "" {
			rep.FailCount++
			rep.Findings = append(rep.Findings, TraceConformanceFinding{
				StepIndex:      i + 1,
				RouteID:        st.RouteID,
				Choice:         st.Choice,
				Classification: "FAIL",
				BeforeState:    beforeSt,
				AfterState:     afterSt,
				Reason:         invErr,
			})
			continue
		}
		rep.StepsMatched++
	}

	// 3. 按 FAIL 优先于 SPECIFICATION_GAP 汇总最终一致性判定
	if rep.FailCount > 0 {
		rep.Verdict = string(VerdictFail)
	} else if rep.SpecGapCount > 0 {
		rep.Verdict = "SPECIFICATION_GAP"
	}
	return rep, nil
}

// validateTracesAgainstITF 对照 Quint/Apalache ITF JSON 状态转移图核验实现轨迹合法性
// 请求体
// itfPath ITF JSON 轨迹文件路径
// traceSource 轨迹来源说明
// steps 真实运行时步骤切片
// 响应体
// rep 轨迹一致性校验报告指针
// err ITF 文件解析失败错误
func validateTracesAgainstITF(itfPath, traceSource string, steps []observedTraceStep) (*TraceConformanceReport, error) {
	// 1. 解析 ITF 轨迹并构建相邻状态允许集合
	itfSteps, err := parseITFTraceFile(itfPath)
	if err != nil {
		return nil, err
	}
	allowedEdges := map[string]bool{}
	allowedStates := map[string]bool{}
	for idx, s := range itfSteps {
		for _, v := range s.State {
			allowedStates[v] = true
		}
		if idx > 0 {
			for k, beforeV := range itfSteps[idx-1].State {
				if afterV, ok := s.State[k]; ok {
					allowedEdges[beforeV+"->"+afterV] = true
				}
			}
		}
	}
	rep := &TraceConformanceReport{
		SpecPath:    itfPath,
		TraceSource: traceSource,
		Verdict:     string(VerdictPass),
	}
	for i, st := range steps {
		rep.StepsChecked++
		beforeSt := extractFirstStatusValue(st.BeforeState, "")
		afterSt := extractFirstStatusValue(st.AfterState, st.ActualStatus)
		if beforeSt == "" || afterSt == "" {
			rep.StepsMatched++
			continue
		}
		if !allowedEdges[beforeSt+"->"+afterSt] && beforeSt != afterSt {
			cls := "FAIL"
			if !allowedStates[afterSt] {
				cls = "SPECIFICATION_GAP"
				rep.SpecGapCount++
			} else {
				rep.FailCount++
			}
			rep.Findings = append(rep.Findings, TraceConformanceFinding{
				StepIndex:      i + 1,
				RouteID:        st.RouteID,
				Choice:         st.Choice,
				Classification: cls,
				BeforeState:    beforeSt,
				AfterState:     afterSt,
				Reason:         fmt.Sprintf("状态跃迁 %s -> %s 未出现在 ITF 模型合法转移集合中", beforeSt, afterSt),
			})
			continue
		}
		rep.StepsMatched++
	}
	if rep.FailCount > 0 {
		rep.Verdict = string(VerdictFail)
	} else if rep.SpecGapCount > 0 {
		rep.Verdict = "SPECIFICATION_GAP"
	}
	return rep, nil
}

// loadObservedTracesFromJSONL 从包含 [ARC_STEP_EVIDENCE] 或纯 JSON 行的文件加载运行轨迹
// 请求体
// path JSONL 轨迹文件路径
// 响应体
// steps 归一化后的运行轨迹步骤列表
// err 文件读取失败错误
func loadObservedTracesFromJSONL(path string) ([]observedTraceStep, error) {
	// 1. 逐行剥离 [ARC_STEP_EVIDENCE] 前缀并反序列化强类型步骤证据
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []observedTraceStep
	for idx, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if pos := strings.Index(trimmed, stepEvidencePrefix); pos >= 0 {
			trimmed = strings.TrimSpace(trimmed[pos+len(stepEvidencePrefix):])
		}
		var item struct {
			Step         int     `json:"step"`
			RouteID      string  `json:"route_id"`
			Choice       string  `json:"choice"`
			BeforeState  FactMap `json:"before_state"`
			AfterState   FactMap `json:"after_state"`
			ActualStatus string  `json:"actual_status"`
		}
		if json.Unmarshal([]byte(trimmed), &item) != nil {
			continue
		}
		stepNum := item.Step
		if stepNum <= 0 {
			stepNum = idx + 1
		}
		out = append(out, observedTraceStep{
			StepIndex:    stepNum,
			RouteID:      item.RouteID,
			Choice:       item.Choice,
			BeforeState:  item.BeforeState,
			AfterState:   item.AfterState,
			ActualStatus: item.ActualStatus,
		})
	}
	return out, nil
}

// splitChoiceEntityEvent 将形如 "order.confirm_order" 或 "orders.confirm_order" 的步骤动作拆分为模型实体名与事件名
// 请求体
// choice 动作字符串
// model 业务闭环模型指针
// 响应体
// entName 解析出的模型实体名
// evName 解析出的事件名
func splitChoiceEntityEvent(choice string, model *closureModelYAML) (string, string) {
	// 1. 优先按点号拆分并按精确实体名、code_bindings.entities 表名与单复数变形匹配模型实体
	clean := strings.TrimSpace(choice)
	if model == nil {
		if dot := strings.IndexByte(clean, '.'); dot > 0 {
			return clean[:dot], clean[dot+1:]
		}
		return "", clean
	}
	if dot := strings.IndexByte(clean, '.'); dot > 0 {
		prefix, ev := clean[:dot], clean[dot+1:]
		if _, ok := model.Entities[prefix]; ok {
			return prefix, ev
		}
		var entNames []string
		for k := range model.Entities {
			entNames = append(entNames, k)
		}
		sort.Strings(entNames)
		for _, en := range entNames {
			if entityMatchesTable(en, prefix, model.CodeBindings.Entities) {
				return en, ev
			}
		}
		return prefix, ev
	}
	if len(model.Entities) == 1 {
		for k := range model.Entities {
			return k, clean
		}
	}
	// 2. 无点号且多实体时，尝试按事件唯一归属反查实体名
	var matched []string
	for en, ent := range model.Entities {
		if strings.TrimSpace(ent.CreatedBy.Event) == clean {
			matched = append(matched, en)
			continue
		}
		for _, tr := range ent.Transitions {
			if tr.Event == clean {
				matched = append(matched, en)
				break
			}
		}
	}
	if len(matched) == 1 {
		return matched[0], clean
	}
	return "", clean
}

// extractObservedEntityState 从观测状态映射中按实体名、code_bindings 表列及单复数变形提取实体当前状态值
// 请求体
// entName 实体名称
// model 业务闭环模型指针（可为 nil）
// stateMap 观测状态键值对
// fallback 备用状态字段（如 actual_status）
// 响应体
// state 归一化状态字符串
func extractObservedEntityState(entName string, model *closureModelYAML, stateMap FactMap, fallback string) string {
	// 1. 构建候选观测键列表（实体直连键 -> code_bindings 表列键 -> 单复数表名变形键 -> 单实体兜底 status）
	var keys []string
	keys = appendUniqueStr(keys, entName+"_status")
	keys = appendUniqueStr(keys, entName)
	keys = appendUniqueStr(keys, entName+".status")
	statusCol := "status"
	if model != nil {
		if eb, ok := model.CodeBindings.Entities[entName]; ok {
			if sc := strings.TrimSpace(eb.StatusColumn); sc != "" {
				statusCol = sc
				keys = appendUniqueStr(keys, entName+"_"+strings.ToLower(sc))
				keys = appendUniqueStr(keys, entName+"."+sc)
			}
			if tbl := strings.TrimSpace(eb.Table); tbl != "" {
				keys = appendUniqueStr(keys, tbl+"_"+strings.ToLower(statusCol))
				keys = appendUniqueStr(keys, tbl+"."+statusCol)
				keys = appendUniqueStr(keys, tbl+"_status")
				keys = appendUniqueStr(keys, tbl)
				for _, tv := range tableNameVariants(tbl) {
					keys = appendUniqueStr(keys, tv+"_"+strings.ToLower(statusCol))
					keys = appendUniqueStr(keys, tv+"."+statusCol)
				}
			}
		}
	}
	for _, ev := range tableNameVariants(entName) {
		keys = appendUniqueStr(keys, ev+"_"+strings.ToLower(statusCol))
		keys = appendUniqueStr(keys, ev+"."+statusCol)
		keys = appendUniqueStr(keys, ev+"_status")
		keys = appendUniqueStr(keys, ev)
	}
	if model == nil || len(model.Entities) <= 1 {
		keys = appendUniqueStr(keys, statusCol)
		keys = appendUniqueStr(keys, "status")
	}

	lowIndex := map[string]FactValue{}
	for k, fv := range stateMap {
		lowIndex[strings.ToLower(strings.TrimSpace(k))] = fv
	}
	for _, key := range keys {
		if fv, ok := stateMap[key]; ok {
			val := strings.TrimSpace(formatFactValueBrief(fv))
			if val != "" && val != "null" {
				return val
			}
		}
		if fv, ok := lowIndex[strings.ToLower(key)]; ok {
			val := strings.TrimSpace(formatFactValueBrief(fv))
			if val != "" && val != "null" {
				return val
			}
		}
	}
	return strings.TrimSpace(fallback)
}

// extractFirstStatusValue 从观测状态映射提取首个含 status/state 的观测字段值
// 请求体
// stateMap 观测状态键值对
// fallback 备用状态文本
// 响应体
// val 提取出的状态值
func extractFirstStatusValue(stateMap FactMap, fallback string) string {
	// 1. 优先返回键名包含 status/state 的字段，其次回退 fallback
	for k, fv := range stateMap {
		low := strings.ToLower(k)
		if strings.Contains(low, "status") || strings.Contains(low, "state") {
			if val := strings.TrimSpace(formatFactValueBrief(fv)); val != "" && val != "null" {
				return val
			}
		}
	}
	return strings.TrimSpace(fallback)
}

// checkClosureTransition 核对单步 (beforeSt, evName -> afterSt) 是否满足实体的 created_by、transitions 或 ignores 规约
// 请求体
// ent 实体模型定义
// evName 触发事件名
// beforeSt 动作前观测状态
// afterSt 动作后观测状态
// 响应体
// ok 是否符合模型规约
// cls 偏离归类（FAIL | SPECIFICATION_GAP）
// reason 偏离原因说明
func checkClosureTransition(ent closureEntityYAML, evName, beforeSt, afterSt string) (bool, string, string) {
	// 1. 先检查 created_by 创建首步、transitions 流转与 ignores 声明
	eventDeclared := false
	var allowedTargets []string
	if strings.TrimSpace(ent.CreatedBy.Event) != "" && ent.CreatedBy.Event == evName {
		eventDeclared = true
		if isUncreatedStateToken(beforeSt) {
			allowedTargets = append(allowedTargets, ent.Initial)
		}
	}
	for _, t := range ent.Transitions {
		if t.Event == evName {
			eventDeclared = true
			if beforeSt == "" || strings.EqualFold(t.From, beforeSt) {
				allowedTargets = append(allowedTargets, t.To)
			}
		}
	}
	for _, ig := range ent.Ignores {
		if ig.Event == evName {
			eventDeclared = true
			if len(allowedTargets) == 0 && stateMatchesIgnoreSet(beforeSt, ig.States, ent) {
				if afterSt == "" || strings.EqualFold(afterSt, beforeSt) {
					return true, "", ""
				}
				return false, "FAIL", fmt.Sprintf("事件 %q 在状态 %q 下声明为忽略(no-op)，但真实系统却改写为 %q", evName, beforeSt, afterSt)
			}
		}
	}
	if !eventDeclared {
		return false, "SPECIFICATION_GAP", fmt.Sprintf("事件 %q 未在形式化模型 transitions/ignores 中声明", evName)
	}
	if len(allowedTargets) == 0 {
		return false, "FAIL", fmt.Sprintf("模型禁止在状态 %q 下执行事件 %q（真实跃迁到了 %q）", beforeSt, evName, afterSt)
	}
	for _, want := range allowedTargets {
		if strings.EqualFold(want, afterSt) {
			return true, "", ""
		}
	}
	return false, "FAIL", fmt.Sprintf("状态 %q 收到事件 %q 后期望到达 %v，但真实系统到达了 %q", beforeSt, evName, allowedTargets, afterSt)
}

// stateMatchesIgnoreSet 判断给定状态是否命中 ignores 的状态列表（含 @terminal/@others 通配符）
// 请求体
// state 当前状态
// ignoreStates 忽略声明列表
// ent 实体模型定义
// 响应体
// matched 命中返回true
func stateMatchesIgnoreSet(state string, ignoreStates []string, ent closureEntityYAML) bool {
	// 1. 匹配显式状态名与 @terminal/@others 宏
	for _, tok := range ignoreStates {
		if strings.EqualFold(tok, state) {
			return true
		}
		if tok == "@terminal" {
			for _, term := range ent.Terminal {
				if strings.EqualFold(term, state) {
					return true
				}
			}
		}
		if tok == "@others" {
			return true
		}
	}
	return false
}

// checkClosureInvariantsOnAfterState 校验动作后观测状态是否违背模型变量上下界及全局不变量（含 expr 与 when->then）
// 请求体
// model 业务闭环模型指针
// primaryEnt 当前主实体名
// afterSt 主实体动作后状态
// afterMap 动作后完整观测映射
// 响应体
// errMsg 若违背不变量则返回具体原因，否则返回空串
func checkClosureInvariantsOnAfterState(model *closureModelYAML, primaryEnt, afterSt string, afterMap FactMap) string {
	// 1. 构建强类型观测求值环境，并先核对模型变量的 min/max 数值边界
	env := buildTraceEvalEnv(model, primaryEnt, afterSt, afterMap)
	var varNames []string
	for vn := range model.Variables {
		varNames = append(varNames, vn)
	}
	sort.Strings(varNames)
	for _, vn := range varNames {
		spec := model.Variables[vn]
		obsVal, ok := env[vn]
		if !ok {
			continue
		}
		num, isNum := factAsFloat(obsVal)
		if !isNum {
			continue
		}
		if strings.TrimSpace(spec.Min) != "" {
			if minV, err := strconv.ParseFloat(strings.TrimSpace(spec.Min), 64); err == nil && num < minV {
				return fmt.Sprintf("违背变量下界约束 %s >= %s: 运行时观测值=%v", vn, spec.Min, formatFactValueBrief(obsVal))
			}
		}
		if strings.TrimSpace(spec.Max) != "" {
			if maxV, err := strconv.ParseFloat(strings.TrimSpace(spec.Max), 64); err == nil && num > maxV {
				return fmt.Sprintf("违背变量上界约束 %s <= %s: 运行时观测值=%v", vn, spec.Max, formatFactValueBrief(obsVal))
			}
		}
	}

	// 2. 依次核对每条 expr 表达式不变量与 when->then 跨实体状态不变量
	for _, iv := range model.Invariants {
		if strings.TrimSpace(iv.Expr) != "" {
			if violated, detail := evalClosureInvariantExpr(iv.Expr, env); violated {
				return fmt.Sprintf("违背模型表达式不变量 %s (%s): %s", iv.ID, iv.Desc, detail)
			}
			continue
		}
		if len(iv.When) == 0 && len(iv.Then) == 0 {
			continue
		}
		whenHolds := true
		for en, ss := range iv.When {
			obs := extractObservedEntityState(en, model, afterMap, "")
			if en == primaryEnt && obs == "" {
				obs = afterSt
			}
			if obs == "" || !slices.Contains(ss, obs) {
				whenHolds = false
				break
			}
		}
		if !whenHolds {
			continue
		}
		for en, ss := range iv.Then {
			obs := extractObservedEntityState(en, model, afterMap, "")
			if en == primaryEnt && obs == "" {
				obs = afterSt
			}
			if obs != "" && !slices.Contains(ss, obs) {
				return fmt.Sprintf("违背模型不变量 %s (%s): %s=%q 不在允许集合 %v 中", iv.ID, iv.Desc, en, obs, ss)
			}
		}
	}
	return ""
}

// ----------------------------------------------------------------- Wing & Gong Linearizability Checker

// linModelState 表示纯Go线性化检查器的确定性参考状态机状态
type linModelState struct {
	// Register 寄存器当前值（register 模型）
	Register string
	// KV 键值存储快照（kv 模型）
	KV map[string]string
	// Balances 账户余额快照（cas-ledger 模型）
	Balances map[string]int64
	// AppliedIdem 已生效幂等键集合（cas-ledger 模型）
	AppliedIdem map[string]int64
	// LockOwner 当前持有分布式锁的客户端ID（lock 模型）
	LockOwner string
}

// cloneLinState 深拷贝参考状态机状态以支持安全回溯搜索
// 请求体
// st 当前参考状态
// 响应体
// cp 深拷贝后的独立状态副本
func cloneLinState(st linModelState) linModelState {
	// 1. 显式复制各强类型映射字段
	cp := linModelState{
		Register:    st.Register,
		LockOwner:   st.LockOwner,
		KV:          make(map[string]string, len(st.KV)),
		Balances:    make(map[string]int64, len(st.Balances)),
		AppliedIdem: make(map[string]int64, len(st.AppliedIdem)),
	}
	for k, v := range st.KV {
		cp.KV[k] = v
	}
	for k, v := range st.Balances {
		cp.Balances[k] = v
	}
	for k, v := range st.AppliedIdem {
		cp.AppliedIdem[k] = v
	}
	return cp
}

// linStateSignature 为参考状态生成确定性字符串键用于记忆化剪枝
// 请求体
// model 参考模型名称
// st 参考状态机状态
// 响应体
// sig 确定性状态签名字符串
func linStateSignature(model string, st linModelState) string {
	// 1. 按模型类型排序键后拼接确定性状态签名
	var b strings.Builder
	switch model {
	case "register":
		b.WriteString(st.Register)
	case "lock":
		b.WriteString(st.LockOwner)
	case "kv":
		keys := make([]string, 0, len(st.KV))
		for k := range st.KV {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "%s=%s;", k, st.KV[k])
		}
	default:
		keys := make([]string, 0, len(st.Balances))
		for k := range st.Balances {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "%s=%d;", k, st.Balances[k])
		}
		ik := make([]string, 0, len(st.AppliedIdem))
		for k := range st.AppliedIdem {
			ik = append(ik, k)
		}
		sort.Strings(ik)
		for _, k := range ik {
			fmt.Fprintf(&b, "I:%s=%d;", k, st.AppliedIdem[k])
		}
	}
	return b.String()
}

// applyLinOp 验证在给定参考状态下执行单个操作是否与观测结果一致并返回新状态
// 请求体
// model 模型标识（register | kv | cas-ledger | lock）
// st 当前参考状态
// op 待线性化的单个并发操作
// 响应体
// nextSt 合法转移后的新状态
// ok 操作结果是否与参考语义一致
func applyLinOp(model string, st linModelState, op LinearizabilityOp) (linModelState, bool) {
	// 1. 按所选参考模型执行严格原子状态语义比对
	cp := cloneLinState(st)
	verb := strings.ToLower(strings.TrimSpace(op.Op))
	switch model {
	case "register":
		switch verb {
		case "write", "set":
			if !op.OK {
				return cp, false
			}
			cp.Register = op.Value
			return cp, true
		case "read", "get":
			if !op.OK {
				return cp, false
			}
			return cp, cp.Register == op.Result
		default:
			return cp, false
		}
	case "lock":
		switch verb {
		case "acquire", "lock":
			if cp.LockOwner == "" || cp.LockOwner == op.ClientID {
				if !op.OK {
					return cp, false
				}
				cp.LockOwner = op.ClientID
				return cp, true
			}
			return cp, !op.OK
		case "release", "unlock":
			if cp.LockOwner == op.ClientID {
				if !op.OK {
					return cp, false
				}
				cp.LockOwner = ""
				return cp, true
			}
			return cp, !op.OK
		default:
			return cp, false
		}
	case "kv":
		switch verb {
		case "put", "write", "set":
			if !op.OK {
				return cp, false
			}
			cp.KV[op.Key] = op.Value
			return cp, true
		case "get", "read":
			if !op.OK {
				return cp, false
			}
			return cp, cp.KV[op.Key] == op.Result
		case "cas":
			cur := cp.KV[op.Key]
			if cur == op.Expected {
				if !op.OK {
					return cp, false
				}
				cp.KV[op.Key] = op.Value
				return cp, true
			}
			return cp, !op.OK
		default:
			return cp, false
		}
	default: // cas-ledger: 非负余额 + 幂等键去重 + 转账守恒
		switch verb {
		case "balance", "read", "get":
			if !op.OK {
				return cp, false
			}
			bal := cp.Balances[op.Key]
			if op.BalanceAfter != nil {
				return cp, bal == *op.BalanceAfter
			}
			return cp, strconv.FormatInt(bal, 10) == op.Result
		case "credit", "deposit":
			if op.Amount < 0 {
				return cp, !op.OK
			}
			if op.IdemKey != "" {
				if prevBal, dup := cp.AppliedIdem[op.IdemKey]; dup {
					if !op.OK {
						return cp, false
					}
					if op.BalanceAfter != nil && *op.BalanceAfter != prevBal {
						return cp, false
					}
					return cp, true
				}
			}
			if !op.OK {
				return cp, false
			}
			cp.Balances[op.Key] += op.Amount
			if op.IdemKey != "" {
				cp.AppliedIdem[op.IdemKey] = cp.Balances[op.Key]
			}
			if op.BalanceAfter != nil && *op.BalanceAfter != cp.Balances[op.Key] {
				return cp, false
			}
			return cp, true
		case "debit", "withdraw":
			if op.Amount < 0 {
				return cp, !op.OK
			}
			if op.IdemKey != "" {
				if prevBal, dup := cp.AppliedIdem[op.IdemKey]; dup {
					if !op.OK {
						return cp, false
					}
					if op.BalanceAfter != nil && *op.BalanceAfter != prevBal {
						return cp, false
					}
					return cp, true
				}
			}
			cur := cp.Balances[op.Key]
			if cur >= op.Amount {
				if !op.OK {
					return cp, false
				}
				cp.Balances[op.Key] = cur - op.Amount
				if op.IdemKey != "" {
					cp.AppliedIdem[op.IdemKey] = cp.Balances[op.Key]
				}
				if op.BalanceAfter != nil && *op.BalanceAfter != cp.Balances[op.Key] {
					return cp, false
				}
				return cp, true
			}
			return cp, !op.OK
		case "transfer":
			if op.Amount < 0 || op.Key == "" || op.TargetKey == "" {
				return cp, !op.OK
			}
			if op.IdemKey != "" {
				if prevBal, dup := cp.AppliedIdem[op.IdemKey]; dup {
					if !op.OK {
						return cp, false
					}
					if op.BalanceAfter != nil && *op.BalanceAfter != prevBal {
						return cp, false
					}
					return cp, true
				}
			}
			cur := cp.Balances[op.Key]
			if cur >= op.Amount {
				if !op.OK {
					return cp, false
				}
				cp.Balances[op.Key] = cur - op.Amount
				cp.Balances[op.TargetKey] += op.Amount
				if op.IdemKey != "" {
					cp.AppliedIdem[op.IdemKey] = cp.Balances[op.Key]
				}
				if op.BalanceAfter != nil && *op.BalanceAfter != cp.Balances[op.Key] {
					return cp, false
				}
				return cp, true
			}
			return cp, !op.OK
		default:
			return cp, false
		}
	}
}

// verifyLinearizability 使用 Wing & Gong 带记忆化剪枝的回溯搜索证明并发历史是否可线性化
// 请求体
// model 参考模型名称（register | kv | cas-ledger | lock）
// initBalances 账本模型初始余额映射
// ops 并发操作历史列表
// maxSteps 搜索步数上限（防止指数爆炸，超限时诚实判 BLOCKED）
// 响应体
// rep 包含 PASS(含串行化见证)/FAIL(含冲突前沿)/BLOCKED 判定的线性化报告指针
func verifyLinearizability(model string, initBalances map[string]int64, ops []LinearizabilityOp, maxSteps int) *LinearizabilityReport {
	// 1. 校验输入历史并规范化操作ID与参考模型名称
	normModel := strings.ToLower(strings.TrimSpace(model))
	if normModel == "" {
		normModel = "cas-ledger"
	}
	if maxSteps <= 0 {
		maxSteps = 200000
	}
	rep := &LinearizabilityReport{
		Model:    normModel,
		TotalOps: len(ops),
	}
	if len(ops) == 0 {
		rep.Verdict = string(VerdictBlocked)
		rep.Reason = "empty concurrent operation history"
		return rep
	}
	if len(ops) > 62 {
		rep.Verdict = string(VerdictBlocked)
		rep.Reason = fmt.Sprintf("history has %d ops exceeding 62-op bitset solver bound; shard by entity key", len(ops))
		return rep
	}
	normOps := make([]LinearizabilityOp, len(ops))
	for i, op := range ops {
		if strings.TrimSpace(op.ID) == "" {
			op.ID = fmt.Sprintf("op-%d", i+1)
		}
		if op.ReturnNS < op.InvokeNS {
			rep.Verdict = string(VerdictFail)
			rep.ConflictOps = []string{op.ID}
			rep.Reason = fmt.Sprintf("invalid timestamps on %s: return_ns < invoke_ns", op.ID)
			return rep
		}
		normOps[i] = op
	}

	// 2. 初始化参考状态与带失败记忆化表的 DFS 回溯求解器
	initSt := linModelState{
		KV:          map[string]string{},
		Balances:    map[string]int64{},
		AppliedIdem: map[string]int64{},
	}
	for k, v := range initBalances {
		initSt.Balances[k] = v
	}
	allMask := (uint64(1) << uint(len(normOps))) - 1
	failedMemo := map[string]bool{}
	witness := make([]string, 0, len(normOps))
	steps := 0
	exceeded := false
	deepestCount := -1
	var deepestFrontier []string

	var dfs func(doneMask uint64, st linModelState, depth int) bool
	dfs = func(doneMask uint64, st linModelState, depth int) bool {
		if doneMask == allMask {
			return true
		}
		steps++
		if steps > maxSteps {
			exceeded = true
			return false
		}
		memoKey := strconv.FormatUint(doneMask, 16) + "|" + linStateSignature(normModel, st)
		if failedMemo[memoKey] {
			return false
		}
		// 找出所有最小返回时间边界内的最小未完成操作（Wing & Gong 合法下一步前沿）
		minRet := int64(1<<62 - 1)
		for i, op := range normOps {
			if (doneMask & (uint64(1) << uint(i))) != 0 {
				continue
			}
			if op.ReturnNS < minRet {
				minRet = op.ReturnNS
			}
		}
		var frontier []int
		for i, op := range normOps {
			if (doneMask & (uint64(1) << uint(i))) != 0 {
				continue
			}
			if op.InvokeNS <= minRet {
				frontier = append(frontier, i)
			}
		}
		if depth > deepestCount {
			deepestCount = depth
			deepestFrontier = deepestFrontier[:0]
			for _, idx := range frontier {
				deepestFrontier = append(deepestFrontier, normOps[idx].ID)
			}
		}
		for _, idx := range frontier {
			nextSt, ok := applyLinOp(normModel, st, normOps[idx])
			if !ok {
				continue
			}
			witness = append(witness, normOps[idx].ID)
			if dfs(doneMask|(uint64(1)<<uint(idx)), nextSt, depth+1) {
				return true
			}
			witness = witness[:len(witness)-1]
			if exceeded {
				return false
			}
		}
		failedMemo[memoKey] = true
		return false
	}

	// 3. 汇总线性化结果、见证串行顺序或最小冲突前沿
	ok := dfs(0, initSt, 0)
	rep.SearchSteps = steps
	if ok {
		rep.Verdict = string(VerdictPass)
		rep.WitnessOrder = append([]string{}, witness...)
		return rep
	}
	if exceeded {
		rep.Verdict = string(VerdictBlocked)
		rep.ConflictOps = deepestFrontier
		rep.Reason = fmt.Sprintf("linearizability solver exceeded %d steps (unknown/timeout -> BLOCKED)", maxSteps)
		return rep
	}
	rep.Verdict = string(VerdictFail)
	rep.ConflictOps = deepestFrontier
	rep.Reason = fmt.Sprintf("no valid sequential linearization exists under model %q; blocked at concurrent frontier %v", normModel, deepestFrontier)
	return rep
}
