package main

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

// closureModelYAML 描述 .closure.yaml 的强类型解析视图（用于 derive 与 validate-trace）
type closureModelYAML struct {
	// Meta 模型元信息
	Meta struct {
		// Name 模型名称
		Name string `yaml:"name"`
		// Title 模型中文标题
		Title string `yaml:"title"`
	} `yaml:"meta"`
	// Events 事件源定义映射
	Events map[string]struct {
		// Source 事件来源类型
		Source string `yaml:"source"`
		// After 定时事件延迟声明
		After string `yaml:"after"`
	} `yaml:"events"`
	// Resources 资源守恒定义映射
	Resources map[string]string `yaml:"resources"`
	// Entities 业务实体状态机定义映射
	Entities map[string]closureEntityYAML `yaml:"entities"`
	// Invariants 全局不变量列表
	Invariants []struct {
		// ID 不变量编号
		ID string `yaml:"id"`
		// Desc 不变量说明
		Desc string `yaml:"desc"`
		// When 条件映射
		When map[string][]string `yaml:"when"`
		// Then 结论映射
		Then map[string][]string `yaml:"then"`
	} `yaml:"invariants"`
}

// closureEntityYAML 描述单个业务实体的状态、流转、忽略与竞态声明
type closureEntityYAML struct {
	// States 状态枚举列表
	States []string `yaml:"states"`
	// Initial 初始状态名
	Initial string `yaml:"initial"`
	// Terminal 终态集合
	Terminal []string `yaml:"terminal"`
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
}
