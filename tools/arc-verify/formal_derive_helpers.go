package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	reQuintActionName = regexp.MustCompile(`^\s*action\s+([A-Za-z_][A-Za-z0-9_]*)\b`)
	reTLAActionName   = regexp.MustCompile(`^([A-Z][A-Za-z0-9_]*)\s*==`)
)

// FormalDeriveOptions 描述从形式化规格派生 Storyline 与状态机属性测试的参数
type FormalDeriveOptions struct {
	// SpecPath 来源规格文件路径（.closure.yaml | .qnt | .tla | .itf.json）
	SpecPath string
	// OutStory 可选输出 6D Storyline YAML 路径
	OutStory string
	// OutTest 可选输出状态机测试骨架路径
	OutTest string
	// Language 生成状态机测试的目标语言（go | rust | typescript | python）
	Language string
}

// derivedAction 描述从各类形式化规格中统一抽取的动作转移抽象
type derivedAction struct {
	// Entity 所属业务实体名
	Entity string
	// Name 动作或事件名
	Name string
	// From 动作前置状态（无显式声明时为空）
	From string
	// To 动作目标状态（无显式声明时为空）
	To string
	// Behavior 映射到 Storyline 的六维预期行为
	Behavior string
	// FlagKey 绑定的 world_flags 键名（优先对齐 code_bindings 表列名）
	FlagKey string
}

// deriveFormalArtifacts 从 .closure.yaml / .qnt / .tla / .itf.json 自动派生 6D Storyline 与多语言状态机测试骨架
// 请求体
// opts 派生参数选项
// 响应体
// rep 包含派生统计与产物路径的报告指针
// err 规格读取、解析或产物写入错误
func deriveFormalArtifacts(opts FormalDeriveOptions) (*FormalDeriveReport, error) {
	// 1. 校验来源文件并按扩展名提取统一的实体、状态与动作清单
	if strings.TrimSpace(opts.SpecPath) == "" {
		return nil, fmt.Errorf("--spec path is required")
	}
	raw, err := os.ReadFile(opts.SpecPath)
	if err != nil {
		return nil, fmt.Errorf("read formal spec %s: %w", opts.SpecPath, err)
	}
	low := strings.ToLower(opts.SpecPath)
	storyID := sanitizeNS(strings.TrimSuffix(filepath.Base(opts.SpecPath), filepath.Ext(opts.SpecPath)))
	storyID = strings.TrimSuffix(storyID, "_closure")
	if storyID == "" {
		storyID = "formal_model"
	}
	var (
		specKind   string
		worldFlags = map[string]string{}
		actions    []derivedAction
		initState  = map[string]string{}
	)
	switch {
	case strings.HasSuffix(low, ".closure.yaml") || strings.HasSuffix(low, ".closure.yml"):
		specKind = "closure"
		worldFlags, initState, actions, err = extractFromClosureYAML(raw)
		if err != nil {
			return nil, err
		}
	case strings.HasSuffix(low, ".qnt"):
		specKind = "quint"
		worldFlags, initState, actions = extractFromQuintSource(storyID, string(raw))
	case strings.HasSuffix(low, ".tla"):
		specKind = "tla"
		worldFlags, initState, actions = extractFromTLASource(storyID, string(raw))
	case strings.HasSuffix(low, ".itf.json") || strings.HasSuffix(low, ".json"):
		specKind = "itf"
		worldFlags, initState, actions, err = extractFromITFTrace(storyID, opts.SpecPath)
		if err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unsupported formal spec type %s (want .closure.yaml | .qnt | .tla | .itf.json)", opts.SpecPath)
	}

	// 2. 渲染 lint-clean 的 6D Storyline YAML 与目标语言状态机属性测试骨架
	storyYAML := buildDerivedStoryYAML(storyID, worldFlags, initState, actions)
	lang := strings.ToLower(strings.TrimSpace(opts.Language))
	if lang == "" {
		lang = "go"
	}
	testCode := buildDerivedStateMachineTest(lang, storyID, actions)

	// 3. 按需原子落盘产物并组装返回报告
	rep := &FormalDeriveReport{
		SpecPath:       opts.SpecPath,
		SpecKind:       specKind,
		Language:       lang,
		RoutesDerived:  len(actions),
		ActionsDerived: len(actions),
	}
	if strings.TrimSpace(opts.OutStory) != "" {
		if err := os.MkdirAll(filepath.Dir(opts.OutStory), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(opts.OutStory, []byte(storyYAML), 0o644); err != nil {
			return nil, err
		}
		rep.OutStory = opts.OutStory
	} else {
		rep.StoryYAML = storyYAML
	}
	if strings.TrimSpace(opts.OutTest) != "" {
		if err := os.MkdirAll(filepath.Dir(opts.OutTest), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(opts.OutTest, []byte(testCode), 0o644); err != nil {
			return nil, err
		}
		rep.OutTest = opts.OutTest
	} else {
		rep.TestCode = testCode
	}
	return rep, nil
}

// extractFromClosureYAML 解析 .closure.yaml 抽取实体 world_flags、初始态、转移边、幂等忽略与竞态路由
// 请求体
// raw YAML 原始字节流
// 响应体
// flags world_flags 键值映射
// initSt 初始态映射
// actions 派生动作切片
// err YAML 解析失败错误
func extractFromClosureYAML(raw []byte) (map[string]string, map[string]string, []derivedAction, error) {
	// 1. 反序列化强类型 closureModelYAML 并按实体字典序稳定生成派生动作
	var m closureModelYAML
	if err := yaml.Unmarshal(raw, &m); err != nil {
		return nil, nil, nil, fmt.Errorf("parse closure yaml: %w", err)
	}
	flags := map[string]string{}
	initSt := map[string]string{}
	var entNames []string
	for k := range m.Entities {
		entNames = append(entNames, k)
	}
	sort.Strings(entNames)
	var actions []derivedAction
	for _, en := range entNames {
		e := m.Entities[en]
		eb := m.CodeBindings.Entities[en]
		tbl := nonEmpty(strings.TrimSpace(eb.Table), en)
		stCol := nonEmpty(strings.TrimSpace(eb.StatusColumn), "status")
		primaryFlag := tbl + "_" + strings.ToLower(stCol)
		flags[primaryFlag] = tbl + "." + stCol
		initSt[primaryFlag] = nonEmpty(e.Initial, "INIT")
		for _, ac := range eb.AmountColumns {
			ac = strings.TrimSpace(ac)
			if ac == "" {
				continue
			}
			ak := tbl + "_" + strings.ToLower(ac)
			flags[ak] = tbl + "." + ac
			initVal := "0"
			if vSpec, ok := m.Variables[ac]; ok && strings.TrimSpace(vSpec.Init) != "" {
				initVal = strings.TrimSpace(vSpec.Init)
			}
			initSt[ak] = initVal
		}
		for _, vc := range eb.VersionColumns {
			vc = strings.TrimSpace(vc)
			if vc == "" {
				continue
			}
			vk := tbl + "_" + strings.ToLower(vc)
			flags[vk] = tbl + "." + vc
			initSt[vk] = "1"
		}
		if strings.TrimSpace(e.CreatedBy.Event) != "" {
			actions = append(actions, derivedAction{
				Entity:   en,
				Name:     e.CreatedBy.Event,
				From:     "NONE",
				To:       nonEmpty(e.Initial, "INIT"),
				Behavior: "ALLOW_TRANSITION",
				FlagKey:  primaryFlag,
			})
		}
		for _, t := range e.Transitions {
			beh := "ALLOW_TRANSITION"
			if ev, ok := m.Events[t.Event]; ok && ev.Source == "timer" {
				beh = "ASYNC_HOLD_ESCAPE"
			}
			actions = append(actions, derivedAction{
				Entity:   en,
				Name:     t.Event,
				From:     t.From,
				To:       t.To,
				Behavior: beh,
				FlagKey:  primaryFlag,
			})
		}
		for _, ig := range e.Ignores {
			igState := nonEmpty(e.Initial, "TERMINAL")
			if len(e.Terminal) > 0 {
				igState = e.Terminal[0]
			}
			for _, st := range ig.States {
				if st != "@terminal" && st != "@others" {
					igState = st
					break
				}
			}
			actions = append(actions, derivedAction{
				Entity:   en,
				Name:     ig.Event + "_idempotent_replay",
				From:     igState,
				To:       igState,
				Behavior: "IDEMPOTENT_REPLAY",
				FlagKey:  primaryFlag,
			})
		}
		var raceStates []string
		for st := range e.RacePolicy {
			raceStates = append(raceStates, st)
		}
		sort.Strings(raceStates)
		for _, st := range raceStates {
			actions = append(actions, derivedAction{
				Entity:   en,
				Name:     "concurrent_race_" + st,
				From:     st,
				To:       "RESOLVED",
				Behavior: "CONCURRENT_CONTENTION",
				FlagKey:  primaryFlag,
			})
		}
	}
	for resName := range m.Resources {
		if strings.HasPrefix(resName, "lock:") || strings.HasPrefix(resName, "quota:") {
			rk := sanitizeNS(resName)
			flags[rk] = resName
			initSt[rk] = "0"
		}
	}
	// 2. 补充被动外键耦合表（仅在 code_bindings.entities 声明而未在 entities 建状态机）与异步派发主题 world_flags
	var extraBound []string
	for k := range m.CodeBindings.Entities {
		if _, ok := m.Entities[k]; !ok {
			extraBound = append(extraBound, k)
		}
	}
	sort.Strings(extraBound)
	for _, en := range extraBound {
		eb := m.CodeBindings.Entities[en]
		tbl := nonEmpty(strings.TrimSpace(eb.Table), en)
		hasCols := false
		if stCol := strings.TrimSpace(eb.StatusColumn); stCol != "" {
			fk := tbl + "_" + strings.ToLower(stCol)
			flags[fk] = tbl + "." + stCol
			initSt[fk] = "INIT"
			hasCols = true
		}
		for _, ac := range eb.AmountColumns {
			ac = strings.TrimSpace(ac)
			if ac == "" {
				continue
			}
			ak := tbl + "_" + strings.ToLower(ac)
			flags[ak] = tbl + "." + ac
			initSt[ak] = "0"
			hasCols = true
		}
		for _, vc := range eb.VersionColumns {
			vc = strings.TrimSpace(vc)
			if vc == "" {
				continue
			}
			vk := tbl + "_" + strings.ToLower(vc)
			flags[vk] = tbl + "." + vc
			initSt[vk] = "1"
			hasCols = true
		}
		if !hasCols {
			ck := tbl + "_active_count"
			flags[ck] = tbl + ".count"
			initSt[ck] = "0"
		}
	}
	var asyncEvents []string
	for _, en := range entNames {
		e := m.Entities[en]
		for _, ev := range e.CreatedBy.Emits {
			if strings.TrimSpace(ev) != "" {
				asyncEvents = appendUniqueStr(asyncEvents, strings.TrimSpace(ev))
			}
		}
		for _, ev := range e.CreatedBy.PostCommitEmits {
			if strings.TrimSpace(ev) != "" {
				asyncEvents = appendUniqueStr(asyncEvents, strings.TrimSpace(ev))
			}
		}
		for _, tr := range e.Transitions {
			for _, ev := range tr.Emits {
				if strings.TrimSpace(ev) != "" {
					asyncEvents = appendUniqueStr(asyncEvents, strings.TrimSpace(ev))
				}
			}
			for _, ev := range tr.PostCommitEmits {
				if strings.TrimSpace(ev) != "" {
					asyncEvents = appendUniqueStr(asyncEvents, strings.TrimSpace(ev))
				}
			}
		}
	}
	for _, ts := range m.TxScopes {
		for _, ev := range ts.PostCommitEmits {
			if strings.TrimSpace(ev) != "" {
				asyncEvents = appendUniqueStr(asyncEvents, strings.TrimSpace(ev))
			}
		}
	}
	for _, sb := range m.CodeBindings.CrossTxSplits {
		if strings.TrimSpace(sb.Event) != "" {
			asyncEvents = appendUniqueStr(asyncEvents, strings.TrimSpace(sb.Event))
		}
	}
	for evName, evSpec := range m.Events {
		if strings.EqualFold(strings.TrimSpace(evSpec.Source), "internal") {
			asyncEvents = appendUniqueStr(asyncEvents, strings.TrimSpace(evName))
		}
	}
	sort.Strings(asyncEvents)
	for _, ev := range asyncEvents {
		ak := "async_" + sanitizeNS(ev)
		flags[ak] = "topic:" + ev
		initSt[ak] = "IDLE"
	}
	return flags, initSt, actions, nil
}

// extractFromQuintSource 从 Quint (.qnt) 源码抽取 action 定义列表
// 请求体
// modelName 模型标识名
// src Quint 源码文本
// 响应体
// flags world_flags 键值映射
// initSt 初始态映射
// actions 派生动作切片
func extractFromQuintSource(modelName, src string) (map[string]string, map[string]string, []derivedAction) {
	// 1. 扫描 action <name> 声明并过滤 init/step 调度壳
	flags := map[string]string{modelName + "_state": modelName + ".state"}
	initSt := map[string]string{modelName + "_state": "INIT"}
	var actions []derivedAction
	seen := map[string]bool{}
	for _, line := range strings.Split(src, "\n") {
		m := reQuintActionName.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		name := m[1]
		if name == "init" || name == "step" || seen[name] {
			continue
		}
		seen[name] = true
		beh := "ALLOW_TRANSITION"
		low := strings.ToLower(name)
		if strings.Contains(low, "timeout") || strings.Contains(low, "expire") {
			beh = "ASYNC_HOLD_ESCAPE"
		} else if strings.Contains(low, "cancel") || strings.Contains(low, "reject") {
			beh = "HARD_BLOCK"
		}
		actions = append(actions, derivedAction{
			Entity:   modelName,
			Name:     name,
			From:     "ACTIVE",
			To:       strings.ToUpper(name) + "_DONE",
			Behavior: beh,
		})
	}
	if len(actions) == 0 {
		actions = append(actions, derivedAction{Entity: modelName, Name: "step", From: "INIT", To: "DONE", Behavior: "ALLOW_TRANSITION"})
	}
	return flags, initSt, actions
}

// extractFromTLASource 从 TLA+ (.tla) 源码抽取动作谓词定义
// 请求体
// modelName 模型标识名
// src TLA+ 源码文本
// 响应体
// flags world_flags 键值映射
// initSt 初始态映射
// actions 派生动作切片
func extractFromTLASource(modelName, src string) (map[string]string, map[string]string, []derivedAction) {
	// 1. 扫描大写动作定义（排除 Init/Next/Spec/TypeOK/Inv/Property 辅助谓词）
	flags := map[string]string{modelName + "_state": modelName + ".state"}
	initSt := map[string]string{modelName + "_state": "INIT"}
	skip := map[string]bool{
		"Init": true, "Next": true, "Spec": true, "TypeOK": true, "SafetyInv": true,
		"ConservationInv": true, "ResourceConservation": true, "VarBoundsInv": true,
		"EventuallyTerminal": true, "EventuallyComplete": true, "Complete": true,
	}
	var actions []derivedAction
	seen := map[string]bool{}
	for _, line := range strings.Split(src, "\n") {
		m := reTLAActionName.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		name := m[1]
		if skip[name] || strings.HasSuffix(name, "Inv") || strings.HasPrefix(name, "Inv_") || strings.HasPrefix(name, "Live_") || strings.HasPrefix(name, "Eventually") || seen[name] {
			continue
		}
		seen[name] = true
		actions = append(actions, derivedAction{
			Entity:   modelName,
			Name:     name,
			From:     "ACTIVE",
			To:       strings.ToUpper(name) + "_DONE",
			Behavior: "ALLOW_TRANSITION",
		})
	}
	if len(actions) == 0 {
		actions = append(actions, derivedAction{Entity: modelName, Name: "Next", From: "INIT", To: "DONE", Behavior: "ALLOW_TRANSITION"})
	}
	return flags, initSt, actions
}

// extractFromITFTrace 从 Quint/Apalache ITF JSON 轨迹提取状态变迁步骤序列
// 请求体
// modelName 模型标识名
// itfPath ITF JSON 文件路径
// 响应体
// flags world_flags 键值映射
// initSt 初始态映射
// actions 派生动作切片
// err 文件解析错误
func extractFromITFTrace(modelName, itfPath string) (map[string]string, map[string]string, []derivedAction, error) {
	// 1. 解析 ITF 轨迹并按相邻状态构建回归步骤动作
	steps, err := parseITFTraceFile(itfPath)
	if err != nil {
		return nil, nil, nil, err
	}
	flags := map[string]string{modelName + "_state": modelName + ".state"}
	initSt := map[string]string{modelName + "_state": "S0"}
	var actions []derivedAction
	for i := 1; i < len(steps); i++ {
		actions = append(actions, derivedAction{
			Entity:   modelName,
			Name:     fmt.Sprintf("trace_step_%d", i),
			From:     fmt.Sprintf("S%d", i-1),
			To:       fmt.Sprintf("S%d", i),
			Behavior: "ALLOW_TRANSITION",
		})
	}
	if len(actions) == 0 {
		actions = append(actions, derivedAction{Entity: modelName, Name: "trace_step_1", From: "S0", To: "S1", Behavior: "ALLOW_TRANSITION"})
	}
	return flags, initSt, actions, nil
}

// buildDerivedStoryYAML 渲染可通过 arc verify lint-story 静态检查的 6D Storyline YAML
// 请求体
// storyID 故事线标识
// worldFlags 耦合世界状态旗标映射
// initState 检查点初始断言映射
// actions 派生动作列表
// 响应体
// yamlText 渲染完成的 Storyline YAML 文本
func buildDerivedStoryYAML(storyID string, worldFlags, initState map[string]string, actions []derivedAction) string {
	// 1. 按字典序输出 world_flags 与初始检查点定义
	var b strings.Builder
	var flagKeys []string
	for k := range worldFlags {
		flagKeys = append(flagKeys, k)
	}
	sort.Strings(flagKeys)
	focal := storyID + ".id"
	for _, fk := range flagKeys {
		src := worldFlags[fk]
		if strings.Contains(src, ".") && !strings.HasPrefix(src, "topic:") && !strings.HasPrefix(src, "lock:") && !strings.HasPrefix(src, "quota:") && !strings.HasPrefix(src, "resource:") {
			focal = strings.Split(src, ".")[0] + ".id"
			break
		}
	}
	fmt.Fprintf(&b, "story_id: %s\n", storyID)
	fmt.Fprintf(&b, "focal_entity: %s\n", focal)
	b.WriteString("world_flags:\n")
	for _, k := range flagKeys {
		fmt.Fprintf(&b, "  %s: %s\n", k, worldFlags[k])
	}
	b.WriteString("checkpoints:\n")
	b.WriteString("  - save_id: save_01_initial\n")
	b.WriteString("    parent: root\n")
	b.WriteString("    engine: dir\n")
	b.WriteString("    assert_flags:\n")
	for _, k := range flagKeys {
		fmt.Fprintf(&b, "      %s: %s\n", k, nonEmpty(initState[k], "INIT"))
	}

	// 2. 为每个派生动作生成隔离命名空间与全量耦合探针路由
	b.WriteString("routes:\n")
	var endings []string
	seenRoute := map[string]int{}
	for idx, act := range actions {
		baseID := sanitizeNS(fmt.Sprintf("route_%s_%s", act.Entity, act.Name))
		seenRoute[baseID]++
		rid := baseID
		if seenRoute[baseID] > 1 {
			rid = fmt.Sprintf("%s_%d", baseID, seenRoute[baseID])
		}
		endID := strings.ToUpper(sanitizeNS(fmt.Sprintf("END_%02d_%s", idx+1, act.Name)))
		endings = append(endings, endID)
		flagKey := flagKeys[0]
		if act.FlagKey != "" {
			if _, ok := worldFlags[act.FlagKey]; ok {
				flagKey = act.FlagKey
			}
		} else if _, ok := worldFlags[act.Entity+"_status"]; ok {
			flagKey = act.Entity + "_status"
		}
		fmt.Fprintf(&b, "  - route_id: %s\n", rid)
		b.WriteString("    load_save: save_01_initial\n")
		b.WriteString("    runner_type: fullstack_e2e\n")
		fmt.Fprintf(&b, "    write_scope: [tests/e2e/%s_test.go]\n", rid)
		fmt.Fprintf(&b, "    runtime_ns: ns_%s\n", rid)
		b.WriteString("    sequence:\n")
		b.WriteString("      - step: 1\n")
		fmt.Fprintf(&b, "        choice: %s.%s\n", act.Entity, act.Name)
		fmt.Fprintf(&b, "        expected_behavior: %s\n", nonEmpty(act.Behavior, "ALLOW_TRANSITION"))
		fmt.Fprintf(&b, "        before_state: {%s: %s}\n", flagKey, nonEmpty(act.From, "INIT"))
		fmt.Fprintf(&b, "        expect_status: %s\n", nonEmpty(act.To, "DONE"))
		b.WriteString("        butterfly_probes:\n")
		for _, fk := range flagKeys {
			val := nonEmpty(initState[fk], "OBSERVED")
			if fk == flagKey {
				val = nonEmpty(act.To, "DONE")
			}
			fmt.Fprintf(&b, "          %s: %s\n", fk, val)
		}
		if act.Behavior == "ASYNC_HOLD_ESCAPE" || isIntermediateSuspendedStatus(act.To) {
			b.WriteString("        anti_softlock: bounded_timer_converges\n")
		}
		if act.Behavior == "CONCURRENT_CONTENTION" {
			b.WriteString("        forbidden_effects: [DOUBLE_TRANSITION, LOST_UPDATE]\n")
		}
		fmt.Fprintf(&b, "    unlocks_ending: %s\n", endID)
	}
	b.WriteString("required_endings:\n")
	for _, endID := range endings {
		fmt.Fprintf(&b, "  - %s\n", endID)
	}
	return b.String()
}

// buildDerivedStateMachineTest 按目标语言生成模型驱动状态机属性测试骨架
// 请求体
// lang 目标编程语言（go | rust | typescript | python）
// storyID 模型标识
// actions 派生动作列表
// 响应体
// code 生成的状态机测试源码文本
func buildDerivedStateMachineTest(lang, storyID string, actions []derivedAction) string {
	// 1. 按目标语言生成对应的状态机属性测试框架代码
	var b strings.Builder
	switch lang {
	case "rust":
		fmt.Fprintf(&b, "// Model-based state machine harness derived from %s\n", storyID)
		b.WriteString("use proptest::prelude::*;\n\n")
		b.WriteString("#[derive(Debug, Clone)]\npub enum ModelAction {\n")
		for _, a := range actions {
			fmt.Fprintf(&b, "    %s,\n", toPascalCase(a.Name))
		}
		b.WriteString("}\n\nproptest! {\n    #[test]\n    fn model_based_conformance(steps in proptest::collection::vec(0usize..16, 1..24)) {\n")
		b.WriteString("        let mut state = String::from(\"INIT\");\n")
		b.WriteString("        for step in steps {\n            let _ = (step, &mut state);\n        }\n")
		b.WriteString("        prop_assert!(!state.is_empty());\n    }\n}\n")
	case "typescript":
		fmt.Fprintf(&b, "// Model-based state machine harness derived from %s\n", storyID)
		b.WriteString("import { describe, it, expect } from 'vitest';\nimport fc from 'fast-check';\n\n")
		fmt.Fprintf(&b, "describe('%s model_based conformance', () => {\n", storyID)
		b.WriteString("  it('preserves formal transitions and invariants', () => {\n")
		b.WriteString("    const actions = [\n")
		for _, a := range actions {
			fmt.Fprintf(&b, "      { name: '%s', from: '%s', to: '%s' },\n", a.Name, a.From, a.To)
		}
		b.WriteString("    ];\n")
		b.WriteString("    fc.assert(fc.property(fc.array(fc.nat({ max: Math.max(0, actions.length - 1) })), (seq) => {\n")
		b.WriteString("      expect(Array.isArray(seq)).toBe(true);\n    }));\n  });\n});\n")
	case "python":
		fmt.Fprintf(&b, "\"\"\"Model-based RuleBasedStateMachine derived from %s.\"\"\"\n", storyID)
		b.WriteString("from hypothesis.stateful import RuleBasedStateMachine, invariant, rule\n\n")
		fmt.Fprintf(&b, "class %sModelMachine(RuleBasedStateMachine):\n", toPascalCase(storyID))
		b.WriteString("    def __init__(self) -> None:\n        super().__init__()\n        self.state = 'INIT'\n\n")
		for _, a := range actions {
			fmt.Fprintf(&b, "    @rule()\n    def step_%s(self) -> None:\n        self.state = '%s'\n\n", sanitizeNS(a.Name), nonEmpty(a.To, "DONE"))
		}
		b.WriteString("    @invariant()\n    def safety_invariant(self) -> None:\n        assert self.state != ''\n\n")
		fmt.Fprintf(&b, "TestModelBased%s = %sModelMachine.TestCase\n", toPascalCase(storyID), toPascalCase(storyID))
	default:
		fmt.Fprintf(&b, "package %s_test\n\nimport (\n\t\"testing\"\n\n\t\"pgregory.net/rapid\"\n)\n\n", sanitizeNS(storyID))
		fmt.Fprintf(&b, "// TestModelBased%s 验证真实实现与形式化状态模型的一致性\n", toPascalCase(storyID))
		fmt.Fprintf(&b, "func TestModelBased%s(t *testing.T) {\n", toPascalCase(storyID))
		b.WriteString("\trapid.Check(t, func(rt *rapid.T) {\n")
		b.WriteString("\t\tstate := \"INIT\"\n")
		b.WriteString("\t\trt.Repeat(map[string]func(*rapid.T){\n")
		for _, a := range actions {
			fmt.Fprintf(&b, "\t\t\t%q: func(rt *rapid.T) {\n\t\t\t\tstate = %q\n\t\t\t},\n", a.Name, nonEmpty(a.To, "DONE"))
		}
		b.WriteString("\t\t})\n\t\tif state == \"\" {\n\t\t\trt.Fatal(\"state invariant violated\")\n\t\t}\n\t})\n}\n")
	}
	return b.String()
}

// toPascalCase 将蛇形或短横线标识转换为大驼峰符号名
// 请求体
// raw 原始标识字符串
// 响应体
// pascal 大驼峰合法标识符
func toPascalCase(raw string) string {
	// 1. 按非字母数字切分并首字母大写拼接
	clean := sanitizeNS(raw)
	parts := strings.Split(clean, "_")
	var b strings.Builder
	for _, p := range parts {
		if p == "" {
			continue
		}
		b.WriteString(strings.ToUpper(p[:1]))
		if len(p) > 1 {
			b.WriteString(p[1:])
		}
	}
	out := b.String()
	if out == "" {
		return "Model"
	}
	return out
}
