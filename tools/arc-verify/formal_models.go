package main

import (
	"gopkg.in/yaml.v3"
)

// FormalCounterexampleStep 描述形式化模型检查产出的单步反例状态快照
type FormalCounterexampleStep struct {
	// Index 反例轨迹序号（从1开始）
	Index int `json:"index"`
	// Action 触发该步的状态动作名称（如有）
	Action string `json:"action,omitempty"`
	// State 当前状态变量名到值字符串的快照映射
	State map[string]string `json:"state,omitempty"`
	// Summary 该步的人类可读摘要
	Summary string `json:"summary,omitempty"`
}

// FormalSpecResult 描述单个形式化规格文件（.tla/.qnt/.closure.yaml）的模型检查收据
type FormalSpecResult struct {
	// SpecPath 规格文件相对或绝对路径
	SpecPath string `json:"spec_path"`
	// SpecSHA256 规格原文SHA256指纹
	SpecSHA256 string `json:"spec_sha256"`
	// Kind 规格类型枚举（tla | quint | closure）
	Kind string `json:"kind"`
	// Engine 实际执行的模型检查引擎名称（tlc | apalache | quint | check_closure）
	Engine string `json:"engine"`
	// Command 实际执行的验证命令
	Command string `json:"command,omitempty"`
	// Verdict 单项判定结果（PASS | FAIL | BLOCKED）
	Verdict string `json:"verdict"`
	// StatesExplored 探索的可达状态总数（支持时采集）
	StatesExplored int `json:"states_explored,omitempty"`
	// DurationMS 执行耗时毫秒数
	DurationMS int64 `json:"duration_ms"`
	// FailureReason 反例或失败原因明细
	FailureReason string `json:"failure_reason,omitempty"`
	// MissingPrerequisite 缺失工具或环境前提说明
	MissingPrerequisite string `json:"missing_prerequisite,omitempty"`
	// InstallHint 缺失工具时的安装指令
	InstallHint string `json:"install_hint,omitempty"`
	// ITFTracePath Quint 导出的 ITF JSON 轨迹文件路径（如有）
	ITFTracePath string `json:"itf_trace_path,omitempty"`
	// Counterexample 结构化反例状态序列（失败时提供）
	Counterexample []FormalCounterexampleStep `json:"counterexample,omitempty"`
	// RawOutput 截断后的原始工具输出
	RawOutput string `json:"raw_output,omitempty"`
}

// FormalCheckReport 描述 arc verify formal check 的完整汇总报告
type FormalCheckReport struct {
	// RunID 本次形式化验证批次ID（FM-前缀）
	RunID string `json:"run_id"`
	// RepoRoot 仓库根目录绝对路径
	RepoRoot string `json:"repo_root"`
	// Scope 扫描范围枚举（repo_all=全仓规格扫描 | single_spec=显式单规格检查）
	Scope string `json:"scope,omitempty"`
	// Verdict 批次总判定结果（PASS | FAIL | BLOCKED）
	Verdict string `json:"verdict"`
	// SpecsFound 发现并检查的形式化规格总数
	SpecsFound int `json:"specs_found"`
	// ProofsVerified 通过模型检查的规格数
	ProofsVerified int `json:"proofs_verified"`
	// ProofsFailed 检出反例或失败的规格数
	ProofsFailed int `json:"proofs_failed"`
	// BlockedCount 工具或环境缺失阻塞的规格数
	BlockedCount int `json:"blocked_count"`
	// Results 各规格明细检查结果列表
	Results []FormalSpecResult `json:"results"`
	// SourceCommit 执行时Git提交哈希
	SourceCommit string `json:"source_commit,omitempty"`
	// SourceTreeSHA256 执行时工作树摘要
	SourceTreeSHA256 string `json:"source_tree_sha256,omitempty"`
	// ReceiptSHA256 本次报告不可变摘要
	ReceiptSHA256 string `json:"receipt_sha256,omitempty"`
	// CreatedAt 报告生成UTC时间
	CreatedAt string `json:"created_at"`
}

// FormalRunRecord 描述持久化在 formal_verify_runs 表中的形式化验证不可变收据
type FormalRunRecord struct {
	// RunID 形式化验证运行批次ID
	RunID string `json:"run_id"`
	// RepoRoot 仓库根目录绝对路径
	RepoRoot string `json:"repo_root"`
	// SpecPath 规格路径或汇总标识
	SpecPath string `json:"spec_path"`
	// SpecSHA256 规格内容指纹摘要
	SpecSHA256 string `json:"spec_sha256"`
	// Engine 执行引擎名称
	Engine string `json:"engine"`
	// Kind 规格类别（tla | quint | closure | multi）
	Kind string `json:"kind"`
	// Verdict 判定结果（PASS | FAIL | BLOCKED）
	Verdict string `json:"verdict"`
	// StatesExplored 探索状态总数
	StatesExplored int `json:"states_explored"`
	// ProofsVerified 通过证明数
	ProofsVerified int `json:"proofs_verified"`
	// ProofsFailed 失败证明数
	ProofsFailed int `json:"proofs_failed"`
	// SummaryJSON 完整报告序列化文本
	SummaryJSON string `json:"summary_json"`
	// SourceCommit Git提交哈希
	SourceCommit string `json:"source_commit"`
	// SourceTreeSHA256 源码工作树内容摘要
	SourceTreeSHA256 string `json:"source_tree_sha256"`
	// ReceiptSHA256 不可变收据哈希
	ReceiptSHA256 string `json:"receipt_sha256"`
	// CreatedAt 写入UTC时间
	CreatedAt string `json:"created_at"`
}

// FormalDeriveReport 描述从形式化规格派生 Storyline 与状态机测试骨架的输出结果
type FormalDeriveReport struct {
	// SpecPath 来源形式化规格路径
	SpecPath string `json:"spec_path"`
	// SpecKind 来源规格类型（closure | quint | tla | itf）
	SpecKind string `json:"spec_kind"`
	// OutStory 生成的 6D Storyline YAML 路径（如有）
	OutStory string `json:"out_story,omitempty"`
	// OutTest 生成的状态机属性测试文件路径（如有）
	OutTest string `json:"out_test,omitempty"`
	// Language 生成测试目标语言
	Language string `json:"language,omitempty"`
	// RoutesDerived 派生的 Storyline 路由数
	RoutesDerived int `json:"routes_derived"`
	// ActionsDerived 提取的形式化动作或状态转移数
	ActionsDerived int `json:"actions_derived"`
	// StoryYAML 当未指定输出文件时返回生成的 Storyline YAML
	StoryYAML string `json:"story_yaml,omitempty"`
	// TestCode 当未指定输出文件时返回生成的测试骨架源码
	TestCode string `json:"test_code,omitempty"`
}

// TraceConformanceFinding 描述单条真实实现轨迹与高层形式化模型的偏离记录
type TraceConformanceFinding struct {
	// StepIndex 轨迹序号（从1开始）
	StepIndex int `json:"step_index"`
	// RouteID 所属路由或流标识
	RouteID string `json:"route_id,omitempty"`
	// Choice 执行的业务动作或事件名
	Choice string `json:"choice"`
	// Classification 偏离归类（FAIL=代码违背模型 | SPECIFICATION_GAP=模型未声明行为）
	Classification string `json:"classification"`
	// BeforeState 观测到的动作前状态摘要
	BeforeState string `json:"before_state,omitempty"`
	// AfterState 观测到的动作后状态摘要
	AfterState string `json:"after_state,omitempty"`
	// Reason 具体偏离说明
	Reason string `json:"reason"`
}

// TraceConformanceReport 描述实现轨迹与形式化模型一致性校核汇总报告
type TraceConformanceReport struct {
	// SpecPath 对照的形式化规格或 ITF 轨迹路径
	SpecPath string `json:"spec_path"`
	// TraceSource 真实运行轨迹来源（story_id 或 JSONL 文件路径）
	TraceSource string `json:"trace_source"`
	// Verdict 校核总判定（PASS | FAIL | SPECIFICATION_GAP | BLOCKED）
	Verdict string `json:"verdict"`
	// StepsChecked 核验的总轨迹步骤数
	StepsChecked int `json:"steps_checked"`
	// StepsMatched 严格匹配模型合法转移的步骤数
	StepsMatched int `json:"steps_matched"`
	// FailCount 判定为产品缺陷(FAIL)的分歧数
	FailCount int `json:"fail_count"`
	// SpecGapCount 判定为规格缺口(SPECIFICATION_GAP)的分歧数
	SpecGapCount int `json:"spec_gap_count"`
	// Findings 详细偏离列表
	Findings []TraceConformanceFinding `json:"findings,omitempty"`
}

// LinearizabilityOp 描述单条带调用与返回纳秒时间戳的并发操作历史记录
type LinearizabilityOp struct {
	// ID 操作唯一标识（为空时按索引自动填充）
	ID string `json:"id,omitempty"`
	// ClientID 发起并发调用的客户端或协程标识
	ClientID string `json:"client_id"`
	// Op 操作名称（read/write/get/put/cas/credit/debit/transfer/acquire/release）
	Op string `json:"op"`
	// Key 目标键或账户标识
	Key string `json:"key,omitempty"`
	// TargetKey 转账类操作的目标账户标识
	TargetKey string `json:"target_key,omitempty"`
	// Value 写入值或预期输入字符串
	Value string `json:"value,omitempty"`
	// Expected CAS 操作期望旧值
	Expected string `json:"expected,omitempty"`
	// Amount 账本类操作金额（最小整数单位）
	Amount int64 `json:"amount,omitempty"`
	// IdemKey 幂等键（用于验证账本重复提交幂等语义）
	IdemKey string `json:"idem_key,omitempty"`
	// OK 操作是否成功返回
	OK bool `json:"ok"`
	// Result 读操作或账本返回的观测结果字符串
	Result string `json:"result,omitempty"`
	// BalanceAfter 账本操作返回的余额观测值指针（nil 表示未返回）
	BalanceAfter *int64 `json:"balance_after,omitempty"`
	// InvokeNS 调用开始单调纳秒时间戳
	InvokeNS int64 `json:"invoke_ns"`
	// ReturnNS 调用返回单调纳秒时间戳
	ReturnNS int64 `json:"return_ns"`
}

// LinearizabilityHistoryFile 描述并发历史 JSON 文件的强类型容器
type LinearizabilityHistoryFile struct {
	// Model 线性化参考模型名称（register | kv | cas-ledger | lock）
	Model string `json:"model,omitempty"`
	// InitialBalances 账本模型各账户初始余额映射
	InitialBalances map[string]int64 `json:"initial_balances,omitempty"`
	// Operations 并发操作历史列表
	Operations []LinearizabilityOp `json:"operations"`
}

// LinearizabilityReport 描述并发操作历史线性一致性验证报告
type LinearizabilityReport struct {
	// Model 验证使用的参考状态机模型名称
	Model string `json:"model"`
	// HistoryPath 输入历史文件路径
	HistoryPath string `json:"history_path,omitempty"`
	// Verdict 判定结果（PASS | FAIL | BLOCKED）
	Verdict string `json:"verdict"`
	// TotalOps 输入并发操作总数
	TotalOps int `json:"total_ops"`
	// SearchSteps 回溯搜索探索的状态步数
	SearchSteps int `json:"search_steps"`
	// WitnessOrder 当线性化成立时给出的一个合法全局串行化操作ID序列
	WitnessOrder []string `json:"witness_order,omitempty"`
	// ConflictOps 当线性化失败时最深前沿阻塞的操作ID集合
	ConflictOps []string `json:"conflict_ops,omitempty"`
	// Reason 失败或超限阻塞原因说明
	Reason string `json:"reason,omitempty"`
}

// closureVarYAML 描述 .closure.yaml 中有界数据变量的标量或对象配置
type closureVarYAML struct {
	// Init 初始值字符串表示
	Init string `yaml:"init"`
	// Min 最小值字符串表示
	Min string `yaml:"min"`
	// Max 最大值字符串表示
	Max string `yaml:"max"`
}

// UnmarshalYAML 兼容标量初值与映射对象两种 variables YAML 写法
// 请求体
// value 待反序列化的 YAML 语法树节点
// 响应体
// err 解析失败错误
func (v *closureVarYAML) UnmarshalYAML(value *yaml.Node) error {
	// 1. 标量形式直接记录为初始值，映射形式解析 init/min/max 字段
	if value.Kind == yaml.ScalarNode {
		v.Init = value.Value
		return nil
	}
	type plainVar struct {
		Init string `yaml:"init"`
		Min  string `yaml:"min"`
		Max  string `yaml:"max"`
	}
	var pv plainVar
	if err := value.Decode(&pv); err != nil {
		return err
	}
	v.Init = pv.Init
	v.Min = pv.Min
	v.Max = pv.Max
	return nil
}

// closureTxScopeYAML 描述 .closure.yaml 中声明的事务管理器原子作用域配置
type closureTxScopeYAML struct {
	// Manager 事务管理器标识（如 repositories.TxManager）
	Manager string `yaml:"manager"`
	// AtomicTransitions 同一原子事务内合并执行的流转 ID 列表
	AtomicTransitions []string `yaml:"atomic_transitions"`
	// Tables 关联的数据表名称列表
	Tables []string `yaml:"tables"`
	// RollbackOn 显式声明的异常回滚出口列表
	RollbackOn []string `yaml:"rollback_on"`
	// PostCommitEmits 事务提交后派发的跨事务异步事件列表
	PostCommitEmits []string `yaml:"post_commit_emits"`
}

// closureEntityBindingYAML 描述形式化实体与代码数据库表/状态列的映射关系
type closureEntityBindingYAML struct {
	// Table 对应的数据库表名称
	Table string `yaml:"table"`
	// StatusColumn 对应的状态列名
	StatusColumn string `yaml:"status_column"`
	// AmountColumns 对应的金额/配额列名列表
	AmountColumns []string `yaml:"amount_columns"`
	// VersionColumns 对应的乐观锁版本号列名列表
	VersionColumns []string `yaml:"version_columns"`
}

// closureSplitBindingYAML 描述跨事务或提交后副作用切分点到形式化事件/动作的显式映射
type closureSplitBindingYAML struct {
	// Event 绑定的形式化事件名
	Event string `yaml:"event"`
	// Mode 切分模式（post_commit_async | cross_tx | external_rpc）
	Mode string `yaml:"mode"`
}

// closureCodeBindingsYAML 描述形式化规格与源码 API 闭包清单之间的显式溯源绑定
type closureCodeBindingsYAML struct {
	// Entities 形式化实体到代码表列的显式映射
	Entities map[string]closureEntityBindingYAML `yaml:"entities"`
	// LeafNodes 已显式纳管的叶子业务节点 ID 或符号列表
	LeafNodes []string `yaml:"leaf_nodes"`
	// CrossTxSplits 跨事务切分点 ID 到形式化事件的映射
	CrossTxSplits map[string]closureSplitBindingYAML `yaml:"cross_tx_splits"`
	// ResolvedDynamicEdges 人工或运行时轨迹消解的动态派发边映射
	ResolvedDynamicEdges map[string][]string `yaml:"resolved_dynamic_edges"`
	// CycleTerminations 业务闭环边 ID 或目标符号到 terminates_by 流转 ID 或活性规则 ID 的显式绑定
	CycleTerminations map[string]string `yaml:"cycle_terminations"`
}

// closureWaiverYAML 描述形式化检查或完整性对账闸门的单条显式豁免记录
type closureWaiverYAML struct {
	// Rule 豁免规则编号（如 R19 / G1 / CLOSURE_GATE）
	Rule string `yaml:"rule"`
	// Target 豁免目标标识（实体状态、表列、切分点或动态边）
	Target string `yaml:"target"`
	// Kind 可选缺口类别限定
	Kind string `yaml:"kind"`
	// Reason 必填的非空业务豁免理由
	Reason string `yaml:"reason"`
}

// closureModelYAML 描述 .closure.yaml 的强类型解析视图（用于 derive、validate-trace 与 gate-closure）
type closureModelYAML struct {
	// Meta 模型元信息
	Meta struct {
		// Name 模型名称
		Name string `yaml:"name"`
		// Title 模型中文标题
		Title string `yaml:"title"`
	} `yaml:"meta"`
	// ModelOptions 模型检查并发与崩溃开关配置
	ModelOptions struct {
		// InterleaveInternal 是否启用内部事件并发交错检查
		InterleaveInternal bool `yaml:"interleave_internal"`
		// SimulateCrashMidCascade 是否启用级联半途崩溃模拟
		SimulateCrashMidCascade bool `yaml:"simulate_crash_mid_cascade"`
	} `yaml:"model_options"`
	// Variables 有界数值与布尔状态变量映射
	Variables map[string]closureVarYAML `yaml:"variables"`
	// Events 事件源定义映射
	Events map[string]struct {
		// Source 事件来源类型
		Source string `yaml:"source"`
		// After 定时事件延迟声明
		After string `yaml:"after"`
	} `yaml:"events"`
	// Resources 资源守恒定义映射
	Resources map[string]string `yaml:"resources"`
	// TxScopes 事务管理器原子域定义映射
	TxScopes map[string]closureTxScopeYAML `yaml:"tx_scopes"`
	// CodeBindings 形式化模型到源码表/叶子/切分点的显式溯源绑定
	CodeBindings closureCodeBindingsYAML `yaml:"code_bindings"`
	// Entities 业务实体状态机定义映射
	Entities map[string]closureEntityYAML `yaml:"entities"`
	// Invariants 全局不变量列表
	Invariants []struct {
		// ID 不变量编号
		ID string `yaml:"id"`
		// Desc 不变量说明
		Desc string `yaml:"desc"`
		// Expr 算术或逻辑表达式不变量
		Expr string `yaml:"expr"`
		// When 条件映射
		When map[string][]string `yaml:"when"`
		// Then 结论映射
		Then map[string][]string `yaml:"then"`
	} `yaml:"invariants"`
	// Liveness 强活性约束规则列表（对接 R22 与环路终止对账）
	Liveness []struct {
		// ID 活性规则编号
		ID string `yaml:"id"`
		// Desc 活性规则说明
		Desc string `yaml:"desc"`
		// When 触发条件映射
		When map[string][]string `yaml:"when"`
		// LeadsTo 必须到达的目标态映射
		LeadsTo map[string][]string `yaml:"leads_to"`
	} `yaml:"liveness"`
	// Waivers 显式豁免记录列表
	Waivers []closureWaiverYAML `yaml:"waivers"`
}

// closureCreatedByYAML 描述 .closure.yaml 中实体的创建动作、可选事务域及联动副作用
type closureCreatedByYAML struct {
	// Event 触发实体创建的事件名
	Event string `yaml:"event"`
	// Actor 触发创建的角色名
	Actor string `yaml:"actor"`
	// Guard 可选创建前置守卫表达式
	Guard string `yaml:"guard"`
	// TxScope 所属原子事务作用域名称
	TxScope string `yaml:"tx_scope"`
	// Emits 同步或内部联动事件列表
	Emits []string `yaml:"emits"`
	// PostCommitEmits 事务提交后派发的跨事务事件列表
	PostCommitEmits []string `yaml:"post_commit_emits"`
	// Acquires 创建时获取的资源锁列表
	Acquires []string `yaml:"acquires"`
	// Releases 创建时释放的资源锁列表
	Releases []string `yaml:"releases"`
	// Effects 创建时修改的数值或布尔变量映射
	Effects map[string]string `yaml:"effects"`
}

// closureEntityYAML 描述单个业务实体的状态、创建动作、流转、忽略、字段与竞态声明
type closureEntityYAML struct {
	// States 状态枚举列表
	States []string `yaml:"states"`
	// Initial 初始状态名
	Initial string `yaml:"initial"`
	// Terminal 终态集合
	Terminal []string `yaml:"terminal"`
	// CreatedBy 实体创建动作定义（支持参与 tx_scopes 原子折叠与事件派发）
	CreatedBy closureCreatedByYAML `yaml:"created_by"`
	// Transitions 允许的状态流转列表
	Transitions []struct {
		// ID 流转编号
		ID string `yaml:"id"`
		// From 起始状态
		From string `yaml:"from"`
		// Event 触发事件
		Event string `yaml:"event"`
		// Actor 触发角色
		Actor string `yaml:"actor"`
		// To 目标状态
		To string `yaml:"to"`
		// Kind 流转类别（normal | exception）
		Kind string `yaml:"kind"`
		// Guard 守卫条件表达式
		Guard string `yaml:"guard"`
		// Emits 同步或内部联动事件列表
		Emits []string `yaml:"emits"`
		// PostCommitEmits 事务提交后异步派发的事件列表
		PostCommitEmits []string `yaml:"post_commit_emits"`
		// TxScope 所属原子事务作用域 ID
		TxScope string `yaml:"tx_scope"`
		// TerminatesBy 环路终止条件声明（R13）
		TerminatesBy string `yaml:"terminates_by"`
		// Effects 数值或布尔变量变更效果映射
		Effects map[string]string `yaml:"effects"`
	} `yaml:"transitions"`
	// Ignores 允许安全忽略的事件与状态集合
	Ignores []struct {
		// Event 被忽略事件名
		Event string `yaml:"event"`
		// States 被忽略状态集合（支持 @terminal/@others）
		States []string `yaml:"states"`
		// Reason 忽略理由
		Reason string `yaml:"reason"`
	} `yaml:"ignores"`
	// RacePolicy 竞态点裁决策略映射
	RacePolicy map[string]string `yaml:"race_policy"`
	// Fields 数据字段读写闭环登记映射
	Fields map[string]struct {
		// Writers 写入流转 ID 或外部来源列表
		Writers []string `yaml:"writers"`
		// Readers 读取流转 ID 或外部消费列表
		Readers []string `yaml:"readers"`
	} `yaml:"fields"`
}
