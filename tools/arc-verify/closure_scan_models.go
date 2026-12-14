package main

// APIClosureScanOptions 描述 API 入口全链路递归业务闭包与事务边界扫描参数
type APIClosureScanOptions struct {
	// RepoRoot 目标仓库根目录路径
	RepoRoot string
	// Targets 待扫描的 API 路由、RPC 或处理器函数目标列表
	Targets []string
	// AllAPIs 是否自动扫描仓库内发现的全部 API 入口
	AllAPIs bool
	// MaxDepth 最大递归调用深度（默认 16）
	MaxDepth int
	// MaxFKHops 最大外键级联表扩散跳数（默认 6）
	MaxFKHops int
	// Domain 可选业务域标识（写入产物 meta）
	Domain string
}

// APIClosureSummary 汇总单次 API 递归业务闭包扫描的核心计数指标
type APIClosureSummary struct {
	// EntryCount 匹配并展开的 API 入口总数
	EntryCount int `json:"entry_count" yaml:"entry_count"`
	// NodeCount 递归业务调用树节点总数
	NodeCount int `json:"node_count" yaml:"node_count"`
	// LeafNodeCount 出度为 0 的最深层叶子业务节点总数
	LeafNodeCount int `json:"leaf_node_count" yaml:"leaf_node_count"`
	// CycleEdgeCount 检出的业务/事件闭环边总数
	CycleEdgeCount int `json:"cycle_edge_count" yaml:"cycle_edge_count"`
	// UnresolvedEdgeCount 静态无法唯一消解的动态派发边总数
	UnresolvedEdgeCount int `json:"unresolved_edge_count" yaml:"unresolved_edge_count"`
	// TxScopeCount 识别出的原子事务作用域总数
	TxScopeCount int `json:"tx_scope_count" yaml:"tx_scope_count"`
	// CrossTxSplitCount 跨事务与提交后异步副作用切分点总数
	CrossTxSplitCount int `json:"cross_tx_split_count" yaml:"cross_tx_split_count"`
	// DBTableCount 直接写入与多跳外键级联涉及的数据表总数
	DBTableCount int `json:"db_table_count" yaml:"db_table_count"`
	// DBMutationCount 检出的状态写入、CAS 与锁/配额变更动作总数
	DBMutationCount int `json:"db_mutation_count" yaml:"db_mutation_count"`
	// WorldFlagCount 汇总生成的候选 Storyline world_flags 总数
	WorldFlagCount int `json:"world_flag_count" yaml:"world_flag_count"`
}

// DBStateAccess 描述单层业务逻辑对数据库表、状态列、CAS 条件或锁/配额的具体读写契约
type DBStateAccess struct {
	// Operation 操作类型（READ | READ_FOR_UPDATE | CREATE | UPDATE | CAS_UPDATE | SOFT_DELETE | HARD_DELETE | CACHE_LOCK | QUOTA_MUTATE）
	Operation string `json:"operation" yaml:"operation"`
	// Table 目标数据表名或缓存/配额键空间
	Table string `json:"table" yaml:"table"`
	// StatusColumns 涉及的状态/阶段列名列表
	StatusColumns []string `json:"status_columns,omitempty" yaml:"status_columns,omitempty"`
	// AmountColumns 涉及的金额/余额/配额列名列表
	AmountColumns []string `json:"amount_columns,omitempty" yaml:"amount_columns,omitempty"`
	// VersionColumns 涉及的乐观锁版本号列名列表
	VersionColumns []string `json:"version_columns,omitempty" yaml:"version_columns,omitempty"`
	// CASExpectedFrom WHERE 子句提取的 CAS 期望起始态或版本条件
	CASExpectedFrom []string `json:"cas_expected_from,omitempty" yaml:"cas_expected_from,omitempty"`
	// TransitionTo SET 子句或实体变更提取的目标状态值
	TransitionTo string `json:"transition_to,omitempty" yaml:"transition_to,omitempty"`
	// ConservationDelta 提取的金额/库存/版本号守恒加减表达式
	ConservationDelta string `json:"conservation_delta,omitempty" yaml:"conservation_delta,omitempty"`
	// File 所在源码文件相对路径
	File string `json:"file" yaml:"file"`
	// Line 代码行号
	Line int `json:"line" yaml:"line"`
	// Evidence 截断后的 SQL/ORM/锁调用证据片段
	Evidence string `json:"evidence,omitempty" yaml:"evidence,omitempty"`
}

// BusinessClosureNode 描述 API 有序递归调用树中的单个业务逻辑单元节点
type BusinessClosureNode struct {
	// NodeID 节点稳定唯一标识
	NodeID string `json:"node_id" yaml:"node_id"`
	// OrderIndex 按真实执行先后顺序分配的 1-based 序号
	OrderIndex int `json:"order_index" yaml:"order_index"`
	// Depth 相对入口节点的调用深度（入口为 0）
	Depth int `json:"depth" yaml:"depth"`
	// ParentNodeID 父调用节点标识（入口节点为空）
	ParentNodeID string `json:"parent_node_id,omitempty" yaml:"parent_node_id,omitempty"`
	// EdgeKind 父子调用边类型（ROOT | SYNC_CALL | CONTRACT_DISPATCH | ASYNC_EVENT | MQ_WORKER）
	EdgeKind string `json:"edge_kind" yaml:"edge_kind"`
	// EdgeStatus 静态解析状态（RESOLVED_STATIC | CYCLE_BACK_EDGE | UNRESOLVED_DYNAMIC_EDGE）
	EdgeStatus string `json:"edge_status" yaml:"edge_status"`
	// Symbol 业务函数或方法全名
	Symbol string `json:"symbol" yaml:"symbol"`
	// Layer 所在架构分层（controller | workflow | usecase | domain_service | repository | event_consumer | gateway | function）
	Layer string `json:"layer" yaml:"layer"`
	// File 所在源码文件相对路径
	File string `json:"file" yaml:"file"`
	// Line 函数定义或调用位置行号
	Line int `json:"line" yaml:"line"`
	// IsLeaf 是否为最深层叶子业务节点（无下游业务依赖）
	IsLeaf bool `json:"is_leaf" yaml:"is_leaf"`
	// InCycle 是否处于业务或事件强连通环路内
	InCycle bool `json:"in_cycle,omitempty" yaml:"in_cycle,omitempty"`
	// SCCID 所属非平凡强连通分量标识
	SCCID string `json:"scc_id,omitempty" yaml:"scc_id,omitempty"`
	// TxScopeID 归属的原子事务作用域 ID（为空表示事务外/自动提交）
	TxScopeID string `json:"tx_scope_id,omitempty" yaml:"tx_scope_id,omitempty"`
	// TxBoundaryKind 事务边界角色（NONE | TX_ENTER | ATOMIC_MEMBER | CROSS_TX | POST_COMMIT_SIDE_EFFECT）
	TxBoundaryKind string `json:"tx_boundary_kind" yaml:"tx_boundary_kind"`
	// DBAccesses 本层逻辑执行的数据库与缓存/锁/配额读写明细
	DBAccesses []DBStateAccess `json:"db_accesses,omitempty" yaml:"db_accesses,omitempty"`
	// EmittedEvents 本层逻辑派发的领域事件或异步消息主题列表
	EmittedEvents []string `json:"emitted_events,omitempty" yaml:"emitted_events,omitempty"`
	// RollbackBranches 本层检出的异常返回、CAS 冲突或回滚分支列表
	RollbackBranches []string `json:"rollback_branches,omitempty" yaml:"rollback_branches,omitempty"`
	// Children 按执行顺序排列的子节点 ID 列表
	Children []string `json:"children,omitempty" yaml:"children,omitempty"`
}

// APIEntryClosure 描述单个待测 API 入口及其完整的有序递归业务调用树
type APIEntryClosure struct {
	// EntryID 入口唯一标识
	EntryID string `json:"entry_id" yaml:"entry_id"`
	// Category 入口类别（http_api | grpc_rpc | handler_func | async_worker）
	Category string `json:"category" yaml:"category"`
	// Method HTTP 方法或 RPC/函数标记
	Method string `json:"method,omitempty" yaml:"method,omitempty"`
	// Route 路由路径或 RPC 名称
	Route string `json:"route,omitempty" yaml:"route,omitempty"`
	// HandlerSymbol 绑定的控制器或处理函数符号
	HandlerSymbol string `json:"handler_symbol" yaml:"handler_symbol"`
	// Language 入口源码语言（go | typescript | python）
	Language string `json:"language" yaml:"language"`
	// File 入口文件相对路径
	File string `json:"file" yaml:"file"`
	// Line 入口声明行号
	Line int `json:"line" yaml:"line"`
	// OrderedChain 按真实执行先后顺序展开的全量业务节点列表
	OrderedChain []BusinessClosureNode `json:"ordered_chain" yaml:"ordered_chain"`
}

// TxScopeSummary 描述单个事务管理器原子域内的全部成员节点、涉及表与回滚分支
type TxScopeSummary struct {
	// ScopeID 事务作用域唯一标识（如 TX-01）
	ScopeID string `json:"scope_id" yaml:"scope_id"`
	// ManagerKind 识别出的事务管理器类型（如 repositories.TxManager.WithTx）
	ManagerKind string `json:"manager_kind" yaml:"manager_kind"`
	// EntrySymbol 开启该事务作用域的业务方法符号
	EntrySymbol string `json:"entry_symbol" yaml:"entry_symbol"`
	// File 开启事务所在源码文件相对路径
	File string `json:"file" yaml:"file"`
	// Line 开启事务所在行号
	Line int `json:"line" yaml:"line"`
	// AtomicNodes 同一事务原子域内共享提交/回滚的节点 ID 列表
	AtomicNodes []string `json:"atomic_nodes" yaml:"atomic_nodes"`
	// TouchedTables 该原子事务内读写的数据表集合
	TouchedTables []string `json:"touched_tables,omitempty" yaml:"touched_tables,omitempty"`
	// RollbackBranches 该原子事务内检出的异常回滚出口集合
	RollbackBranches []string `json:"rollback_branches,omitempty" yaml:"rollback_branches,omitempty"`
}

// CrossTxSplitPoint 描述跨事务、提交后副作用或异步切分点（对应 R20/R21 交错与半途崩溃点）
type CrossTxSplitPoint struct {
	// SplitID 切分点唯一标识（如 SPLIT-01）
	SplitID string `json:"split_id" yaml:"split_id"`
	// Kind 切分点类型（CROSS_TX_CALL | POST_COMMIT_EVENT | ASYNC_GOROUTINE | OUTBOX_OR_MQ | EXTERNAL_RPC）
	Kind string `json:"kind" yaml:"kind"`
	// FromNodeID 发起切分的上游节点 ID
	FromNodeID string `json:"from_node_id" yaml:"from_node_id"`
	// FromTxScopeID 切分前刚提交或所处的上游事务作用域 ID
	FromTxScopeID string `json:"from_tx_scope_id,omitempty" yaml:"from_tx_scope_id,omitempty"`
	// ToTarget 下游目标事件、外部网关或新事务节点标识
	ToTarget string `json:"to_target" yaml:"to_target"`
	// ToTxScopeID 下游新开启的事务作用域 ID（如有）
	ToTxScopeID string `json:"to_tx_scope_id,omitempty" yaml:"to_tx_scope_id,omitempty"`
	// File 切分点源码相对路径
	File string `json:"file" yaml:"file"`
	// Line 切分点代码行号
	Line int `json:"line" yaml:"line"`
	// FormalObligation 对应的形式化验证义务标识
	FormalObligation string `json:"formal_obligation" yaml:"formal_obligation"`
}

// CoupledTableSummary 描述业务直接读写或多跳外键级联影响的数据表状态列摘要
type CoupledTableSummary struct {
	// Table 数据表名称
	Table string `json:"table" yaml:"table"`
	// HopDistance 外键扩散跳数（0 表示业务直接触碰）
	HopDistance int `json:"hop_distance" yaml:"hop_distance"`
	// ViaFKChain 从主表扩散至该表的外键路径链
	ViaFKChain []string `json:"via_fk_chain,omitempty" yaml:"via_fk_chain,omitempty"`
	// TouchedDirectly 是否被 API 递归业务链直接读写
	TouchedDirectly bool `json:"touched_directly" yaml:"touched_directly"`
	// StatusColumns 状态/阶段列名集合
	StatusColumns []string `json:"status_columns,omitempty" yaml:"status_columns,omitempty"`
	// AmountColumns 金额/余额/配额列名集合
	AmountColumns []string `json:"amount_columns,omitempty" yaml:"amount_columns,omitempty"`
	// VersionColumns 版本号/乐观锁列名集合
	VersionColumns []string `json:"version_columns,omitempty" yaml:"version_columns,omitempty"`
	// SoftDeleteColumns 软删除列名集合
	SoftDeleteColumns []string `json:"soft_delete_columns,omitempty" yaml:"soft_delete_columns,omitempty"`
	// File 建表或模型定义文件相对路径
	File string `json:"file,omitempty" yaml:"file,omitempty"`
	// Line 建表或模型定义行号
	Line int `json:"line,omitempty" yaml:"line,omitempty"`
}

// ClosureLeafSummary 描述递归业务闭包的单个最深层叶子业务节点及其状态副作用
type ClosureLeafSummary struct {
	// NodeID 叶子节点 ID
	NodeID string `json:"node_id" yaml:"node_id"`
	// Symbol 叶子业务函数符号
	Symbol string `json:"symbol" yaml:"symbol"`
	// Layer 所在分层
	Layer string `json:"layer" yaml:"layer"`
	// File 源码相对路径
	File string `json:"file" yaml:"file"`
	// Line 代码行号
	Line int `json:"line" yaml:"line"`
	// TxScopeID 归属事务作用域 ID
	TxScopeID string `json:"tx_scope_id,omitempty" yaml:"tx_scope_id,omitempty"`
	// Mutating 是否产生状态写入、锁/配额变更或事件派发
	Mutating bool `json:"mutating" yaml:"mutating"`
	// StateEffects 叶子节点上的数据库/锁/配额读写明细
	StateEffects []DBStateAccess `json:"state_effects,omitempty" yaml:"state_effects,omitempty"`
	// EmittedEvents 叶子节点派发的领域事件或异步主题
	EmittedEvents []string `json:"emitted_events,omitempty" yaml:"emitted_events,omitempty"`
	// RollbackBranches 叶子节点检出的异常回滚出口
	RollbackBranches []string `json:"rollback_branches,omitempty" yaml:"rollback_branches,omitempty"`
}

// ClosureCycleEdge 描述业务调用或事件联动中检出的闭环回边（对接 R13）
type ClosureCycleEdge struct {
	// CycleID 闭环边唯一标识
	CycleID string `json:"cycle_id" yaml:"cycle_id"`
	// FromNodeID 回边起点节点 ID
	FromNodeID string `json:"from_node_id" yaml:"from_node_id"`
	// ToNodeID 回边指向的祖先节点 ID
	ToNodeID string `json:"to_node_id" yaml:"to_node_id"`
	// ToSymbol 回边目标函数符号
	ToSymbol string `json:"to_symbol" yaml:"to_symbol"`
	// EdgeKind 边类型（SYNC_CALL | CONTRACT_DISPATCH | ASYNC_EVENT）
	EdgeKind string `json:"edge_kind" yaml:"edge_kind"`
	// SCCMembers 所属强连通分量的全量符号成员
	SCCMembers []string `json:"scc_members,omitempty" yaml:"scc_members,omitempty"`
	// File 回边调用点源码相对路径
	File string `json:"file" yaml:"file"`
	// Line 回边调用点行号
	Line int `json:"line" yaml:"line"`
	// FormalObligation 对应的形式化验证义务（R13_TERMINATES_BY）
	FormalObligation string `json:"formal_obligation" yaml:"formal_obligation"`
}

// UnresolvedDynamicEdge 描述静态分析无法唯一消解的动态派发或跨仓调用边（严禁静默漏扫）
type UnresolvedDynamicEdge struct {
	// EdgeID 未消解边唯一标识
	EdgeID string `json:"edge_id" yaml:"edge_id"`
	// FromNodeID 发起调用的上游节点 ID
	FromNodeID string `json:"from_node_id" yaml:"from_node_id"`
	// CallExpr 源码调用表达式摘要
	CallExpr string `json:"call_expr" yaml:"call_expr"`
	// Reason 无法静态唯一确定的原因说明
	Reason string `json:"reason" yaml:"reason"`
	// Candidates 探测到的候选实现符号列表
	Candidates []string `json:"candidates,omitempty" yaml:"candidates,omitempty"`
	// File 调用点源码相对路径
	File string `json:"file" yaml:"file"`
	// Line 调用点代码行号
	Line int `json:"line" yaml:"line"`
	// FormalObligation 要求人工绑定、运行时 trace 补齐或显式豁免
	FormalObligation string `json:"formal_obligation" yaml:"formal_obligation"`
}

// APIClosureManifest 描述标准化的 API 递归业务闭包、DB 状态与事务边界事实清单（*.api-closure.yaml）
type APIClosureManifest struct {
	// SchemaVersion 清单模式版本号
	SchemaVersion int `json:"schema_version" yaml:"schema_version"`
	// Domain 所属业务域标识
	Domain string `json:"domain,omitempty" yaml:"domain,omitempty"`
	// RepoRoot 扫描仓库根目录路径
	RepoRoot string `json:"repo_root" yaml:"repo_root"`
	// SourceCommit 扫描时 Git HEAD 提交哈希
	SourceCommit string `json:"source_commit,omitempty" yaml:"source_commit,omitempty"`
	// CreatedAt 清单生成 UTC 时间
	CreatedAt string `json:"created_at" yaml:"created_at"`
	// Targets 输入扫描目标列表
	Targets []string `json:"targets" yaml:"targets"`
	// MaxDepth 本次扫描最大深度上限
	MaxDepth int `json:"max_depth" yaml:"max_depth"`
	// Summary 扫描汇总统计
	Summary APIClosureSummary `json:"summary" yaml:"summary"`
	// Entries 各 API 入口的有序递归调用树列表
	Entries []APIEntryClosure `json:"entries" yaml:"entries"`
	// TxScopes 全量原子事务作用域汇总
	TxScopes []TxScopeSummary `json:"tx_scopes,omitempty" yaml:"tx_scopes,omitempty"`
	// CrossTxSplits 全量跨事务与提交后异步副作用切分点
	CrossTxSplits []CrossTxSplitPoint `json:"cross_tx_splits,omitempty" yaml:"cross_tx_splits,omitempty"`
	// CoupledTables 直接触碰与多跳外键级联涉及的数据表集合
	CoupledTables []CoupledTableSummary `json:"coupled_tables,omitempty" yaml:"coupled_tables,omitempty"`
	// LeafNodes 全量最深层叶子业务节点汇总
	LeafNodes []ClosureLeafSummary `json:"leaf_nodes,omitempty" yaml:"leaf_nodes,omitempty"`
	// CycleEdges 检出的同步或事件闭环边列表
	CycleEdges []ClosureCycleEdge `json:"cycle_edges,omitempty" yaml:"cycle_edges,omitempty"`
	// UnresolvedEdges 检出的静态未消解动态派发边列表
	UnresolvedEdges []UnresolvedDynamicEdge `json:"unresolved_edges,omitempty" yaml:"unresolved_edges,omitempty"`
	// SuggestedWorldFlags 推荐全量绑定至 Storyline 的 world_flags 映射
	SuggestedWorldFlags map[string]string `json:"world_flags,omitempty" yaml:"world_flags,omitempty"`
}

// ClosureGateOptions 描述形式化完整性零遗漏对账闸门输入参数
type ClosureGateOptions struct {
	// RepoRoot 目标仓库根目录
	RepoRoot string
	// ManifestPath API 业务闭包清单文件路径（*.api-closure.yaml|.json）
	ManifestPath string
	// SpecPath 形式化规格文件路径（*.closure.yaml | *.qnt | *.tla）
	SpecPath string
	// StoryPath 可选 Storyline 业务流文件路径（校验 world_flags 100% 对齐）
	StoryPath string
}

// ClosureCompletenessGap 描述单条未被形式化规格或 Storyline 纳管的覆盖缺口
type ClosureCompletenessGap struct {
	// Category 缺口类别（UNCOVERED_LEAF_STATE | UNCOVERED_DB_MUTATION | UNCOVERED_CAS_TRANSITION | UNCOVERED_ROLLBACK_BRANCH | UNCOVERED_CROSS_TX_SPLIT | UNCOVERED_CYCLE_TERMINATION | UNRESOLVED_DYNAMIC_EDGE | UNBOUND_STORY_WORLD_FLAG | UNAGGREGATED_ATOMIC_TX | INVALID_WAIVER）
	Category string `json:"category" yaml:"category"`
	// Classification 判定归类（SPECIFICATION_GAP | FAIL）
	Classification string `json:"classification" yaml:"classification"`
	// Target 缺失覆盖的业务节点、表列、切分点或动态边标识
	Target string `json:"target" yaml:"target"`
	// File 来源源码文件相对路径
	File string `json:"file,omitempty" yaml:"file,omitempty"`
	// Line 来源源码行号
	Line int `json:"line,omitempty" yaml:"line,omitempty"`
	// TxScopeID 关联事务作用域 ID
	TxScopeID string `json:"tx_scope_id,omitempty" yaml:"tx_scope_id,omitempty"`
	// Detail 缺口详细说明
	Detail string `json:"detail" yaml:"detail"`
	// Remediation 明确修复或豁免建议
	Remediation string `json:"remediation" yaml:"remediation"`
}

// ClosureCompletenessReport 描述 API 闭包与形式化规格零遗漏对账闸门汇总报告
type ClosureCompletenessReport struct {
	// RunID 本次对账闸门批次 ID
	RunID string `json:"run_id" yaml:"run_id"`
	// Scope 账本作用域标记（固定为 single_spec，避免遮蔽全仓 formal/all 证明）
	Scope string `json:"scope" yaml:"scope"`
	// RepoRoot 仓库根目录绝对路径
	RepoRoot string `json:"repo_root" yaml:"repo_root"`
	// ManifestPath API 闭包清单路径
	ManifestPath string `json:"manifest_path" yaml:"manifest_path"`
	// ManifestSHA256 API 闭包清单 SHA256 摘要
	ManifestSHA256 string `json:"manifest_sha256" yaml:"manifest_sha256"`
	// SpecPath 对照的形式化规格路径
	SpecPath string `json:"spec_path" yaml:"spec_path"`
	// SpecSHA256 形式化规格 SHA256 摘要
	SpecSHA256 string `json:"spec_sha256" yaml:"spec_sha256"`
	// SpecKind 形式化规格类型（closure | quint | tla）
	SpecKind string `json:"spec_kind" yaml:"spec_kind"`
	// StoryPath 可选对照的 Storyline 路径
	StoryPath string `json:"story_path,omitempty" yaml:"story_path,omitempty"`
	// Verdict 总判定结果（PASS | FAIL | SPECIFICATION_GAP | BLOCKED）
	Verdict string `json:"verdict" yaml:"verdict"`
	// TotalObligations 纳入对账的总义务条目数
	TotalObligations int `json:"total_obligations" yaml:"total_obligations"`
	// CoveredObligations 已被形式化规格覆盖的义务数
	CoveredObligations int `json:"covered_obligations" yaml:"covered_obligations"`
	// WaivedObligations 经显式有效理由豁免的义务数
	WaivedObligations int `json:"waived_obligations" yaml:"waived_obligations"`
	// GapCount 未闭环缺口总数
	GapCount int `json:"gap_count" yaml:"gap_count"`
	// FailCount 判定为 FAIL 的阻断项数量
	FailCount int `json:"fail_count" yaml:"fail_count"`
	// SpecGapCount 判定为 SPECIFICATION_GAP 的规格缺口数量
	SpecGapCount int `json:"spec_gap_count" yaml:"spec_gap_count"`
	// Gaps 全部缺口明细列表
	Gaps []ClosureCompletenessGap `json:"gaps,omitempty" yaml:"gaps,omitempty"`
	// SourceCommit 执行时 Git HEAD 哈希
	SourceCommit string `json:"source_commit,omitempty" yaml:"source_commit,omitempty"`
	// SourceTreeSHA256 执行时工作树内容摘要
	SourceTreeSHA256 string `json:"source_tree_sha256,omitempty" yaml:"source_tree_sha256,omitempty"`
	// ReceiptSHA256 报告不可变收据摘要
	ReceiptSHA256 string `json:"receipt_sha256,omitempty" yaml:"receipt_sha256,omitempty"`
	// CreatedAt 报告生成 UTC 时间
	CreatedAt string `json:"created_at" yaml:"created_at"`
}
