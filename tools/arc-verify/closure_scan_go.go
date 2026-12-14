package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// closureRawAction 描述单个业务函数体内按源码顺序采集的调用、事务、数据读写或事件动作
type closureRawAction struct {
	// Kind 动作类别（call | tx_enter | tx_exit | db_access | event_emit | async_spawn | external_rpc | rollback | unresolved）
	Kind string
	// Line 源码行号
	Line int
	// File 源码相对路径
	File string
	// CallTargetKey 静态解析出的目标函数全局键
	CallTargetKey string
	// CallExpr 原始调用表达式摘要
	CallExpr string
	// EdgeKind 边类型（SYNC_CALL | CONTRACT_DISPATCH | ASYNC_EVENT | MQ_WORKER）
	EdgeKind string
	// UsesTxVar 是否传递或使用当前活跃事务上下文/句柄
	UsesTxVar bool
	// PropagatesCtx 是否透传当前函数的 context.Context 形参（且未创建独立根上下文）
	PropagatesCtx bool
	// ExplicitNewTx 是否显式脱离外层事务新开独立事务
	ExplicitNewTx bool
	// EscapedOuterCtx 是否在活跃事务块内误传外层非事务上下文或未传事务句柄
	EscapedOuterCtx bool
	// TxManagerKind 事务管理器类型标识
	TxManagerKind string
	// TxGroupLocalID 当前函数内局部事务块标识
	TxGroupLocalID string
	// DBAccess 数据库/锁/配额读写明细
	DBAccess DBStateAccess
	// EventName 派发的领域事件或消息主题名
	EventName string
	// RollbackLabel 异常返回或回滚出口标签
	RollbackLabel string
	// UnresolvedReason 动态派发无法唯一消解的原因
	UnresolvedReason string
	// Candidates 动态派发探测到的候选实现符号列表
	Candidates []string
}

// closureFuncMeta 描述仓库中单个业务函数或方法的统一静态元数据
type closureFuncMeta struct {
	// Key 全局唯一函数键
	Key string
	// Symbol 人类可读符号名
	Symbol string
	// ShortName 函数或方法短名
	ShortName string
	// ReceiverType 接收者结构体名（顶层函数为空）
	ReceiverType string
	// PackageDir 所在包相对目录
	PackageDir string
	// PackageName 所在包名
	PackageName string
	// Layer 推断出的架构分层
	Layer string
	// Language 源码语言（go | typescript | python）
	Language string
	// File 源码相对路径
	File string
	// Line 定义起始行号
	Line int
	// Actions 按真实语句先后顺序提取的内部动作列表
	Actions []closureRawAction
}

// closureEntrySeed 描述从源码中识别出的单个 API、RPC、Worker 或处理器入口种子
type closureEntrySeed struct {
	// EntryID 入口稳定唯一标识
	EntryID string
	// Category 入口类别（http_api | grpc_rpc | handler_func | async_worker）
	Category string
	// Method HTTP 方法或 RPC/函数标记
	Method string
	// Route 路由路径或 RPC 名
	Route string
	// HandlerKey 绑定的处理函数全局键
	HandlerKey string
	// HandlerSymbol 绑定的处理函数可读符号名
	HandlerSymbol string
	// Language 入口语言
	Language string
	// File 声明文件相对路径
	File string
	// Line 声明行号
	Line int
}

// closureRepoGraph 汇总全仓 Go/TS/Python 函数、API 入口与异步事件订阅关系图
type closureRepoGraph struct {
	// Funcs 全局函数键到元数据的映射
	Funcs map[string]*closureFuncMeta
	// Entries 发现的全部 API/RPC/Worker 入口列表
	Entries []closureEntrySeed
	// EventSubscribers 归一化事件/主题名到订阅函数键列表的映射
	EventSubscribers map[string][]string
}

// goStructInfo 描述 Go 结构体字段名到类型名的映射与方法集合
type goStructInfo struct {
	// PkgDir 包相对目录
	PkgDir string
	// PkgName 包名
	PkgName string
	// Name 结构体名
	Name string
	// Fields 字段名到声明类型字符串的映射
	Fields map[string]string
	// Methods 方法名到函数全局键的映射
	Methods map[string]string
}

// goInterfaceInfo 描述 Go 接口的方法签名名集合
type goInterfaceInfo struct {
	// PkgDir 包相对目录
	PkgDir string
	// PkgName 包名
	PkgName string
	// Name 接口名
	Name string
	// Methods 接口声明的方法名集合
	Methods map[string]bool
	// MethodReturnTypes 接口方法名到首个非 error 返回类型字符串的映射
	MethodReturnTypes map[string]string
}

// goFileIndex 保存单个已解析 Go 文件的语法树、导入别名与常量字符串表
type goFileIndex struct {
	// Rel 相对路径
	Rel string
	// PkgDir 所在目录
	PkgDir string
	// PkgName 包名
	PkgName string
	// File 解析后的 AST 根节点
	File *ast.File
	// Imports 导入别名到导入路径的映射
	Imports map[string]string
	// StringConsts 包内字符串常量映射
	StringConsts map[string]string
}

// goRepoASTIndex 保存整个 Go 仓库的 AST 类型、接口、装配绑定与函数体索引
type goRepoASTIndex struct {
	// Fset 语法树文件位置集
	Fset *token.FileSet
	// Files 全部非测试 Go 文件索引列表
	Files []*goFileIndex
	// PkgConsts 按包目录汇总的字符串常量表
	PkgConsts map[string]map[string]string
	// Structs 结构体全名（pkgDir.Name）到元数据映射
	Structs map[string]*goStructInfo
	// StructFiles 结构体全名到定义所在文件索引的映射
	StructFiles map[string]*goFileIndex
	// StructsByShort 结构体短名到全名列表的映射
	StructsByShort map[string][]string
	// Interfaces 接口全名（pkgDir.Name）到元数据映射
	Interfaces map[string]*goInterfaceInfo
	// InterfacesByShort 接口短名到全名列表的映射
	InterfacesByShort map[string][]string
	// Funcs 函数全局键到 AST 声明的映射
	Funcs map[string]*ast.FuncDecl
	// FuncFiles 函数全局键到所属文件索引的映射
	FuncFiles map[string]*goFileIndex
	// FuncMeta 函数全局键到统一元数据的映射
	FuncMeta map[string]*closureFuncMeta
	// WireIfaceImpls 构造器或 wire 显式绑定的接口全名到具体结构体全名列表映射
	WireIfaceImpls map[string][]string
	// WireFieldImpls 结构体字段（structKey.field）到显式注入具体结构体全名的映射
	WireFieldImpls map[string][]string
}

// populateGoClosureGraph 使用 go/ast 深度扫描 Go 路由、Controller、Contract/wire、TxManager、Repo 与领域事件
// 请求体
// absRoot 仓库绝对路径
// graph 待填充的跨语言统一闭包图
// 响应体
// err 目录遍历错误
func populateGoClosureGraph(absRoot string, graph *closureRepoGraph) error {
	// 1. 解析全部非测试 .go 文件并构建包常量、结构体、接口与函数声明索引
	idx := &goRepoASTIndex{
		Fset:              token.NewFileSet(),
		PkgConsts:         map[string]map[string]string{},
		Structs:           map[string]*goStructInfo{},
		StructFiles:       map[string]*goFileIndex{},
		StructsByShort:    map[string][]string{},
		Interfaces:        map[string]*goInterfaceInfo{},
		InterfacesByShort: map[string][]string{},
		Funcs:             map[string]*ast.FuncDecl{},
		FuncFiles:         map[string]*goFileIndex{},
		FuncMeta:          map[string]*closureFuncMeta{},
		WireIfaceImpls:    map[string][]string{},
		WireFieldImpls:    map[string][]string{},
	}
	err := filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return nil
		}
		if d.IsDir() {
			if path != absRoot && (wsIgnoreDirs[d.Name()] || d.Name() == "archive" || strings.HasPrefix(d.Name(), ".")) {
				return fs.SkipDir
			}
			return nil
		}
		rel, rerr := filepath.Rel(absRoot, path)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		raw, rErr := os.ReadFile(path)
		if rErr != nil || len(raw) > 2<<20 {
			return nil
		}
		parsed, pErr := parser.ParseFile(idx.Fset, path, raw, 0)
		if pErr != nil {
			return nil
		}
		pkgDir := filepath.ToSlash(filepath.Dir(rel))
		if pkgDir == "." {
			pkgDir = ""
		}
		fi := &goFileIndex{
			Rel:          rel,
			PkgDir:       pkgDir,
			PkgName:      parsed.Name.Name,
			File:         parsed,
			Imports:      map[string]string{},
			StringConsts: map[string]string{},
		}
		for _, imp := range parsed.Imports {
			impPath := strings.Trim(imp.Path.Value, `"`)
			alias := filepath.Base(impPath)
			if imp.Name != nil && imp.Name.Name != "_" && imp.Name.Name != "." {
				alias = imp.Name.Name
			}
			fi.Imports[alias] = impPath
		}
		idx.Files = append(idx.Files, fi)
		if idx.PkgConsts[pkgDir] == nil {
			idx.PkgConsts[pkgDir] = map[string]string{}
		}
		idx.collectFileDeclarations(fi)
		return nil
	})
	if err != nil {
		return err
	}
	if len(idx.Files) == 0 {
		return nil
	}

	// 2. 提取 New*/Init* 与 internal/wire 构造器绑定，消除接口到具体实现的静态歧义
	idx.collectWireAndConstructorBindings()

	// 3. 逐函数按真实语句先后顺序提取调用边、TxManager 作用域、DB/CAS 读写、事件派发与回滚分支
	for key, fn := range idx.Funcs {
		fi := idx.FuncFiles[key]
		meta := idx.FuncMeta[key]
		if fn.Body != nil {
			idx.analyzeGoFuncBody(fi, fn, meta, graph)
		}
		graph.Funcs[key] = meta
	}

	// 4. 识别 HTTP 路由注册、gRPC 服务注册及领域事件消费者订阅关系
	idx.collectGoRoutesAndSubscribers(graph)
	return nil
}

// collectFileDeclarations 从单个 Go AST 文件提取常量、结构体字段、接口方法集与函数签名
// 请求体
// fi 单文件 AST 索引指针
// 响应体
// 无
func (idx *goRepoASTIndex) collectFileDeclarations(fi *goFileIndex) {
	// 1. 遍历顶层声明收集字符串常量、类型定义与函数/方法签名
	for _, decl := range fi.File.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.ValueSpec:
					for i, name := range s.Names {
						if i < len(s.Values) {
							if lit, ok := evalStaticGoString(s.Values[i], idx.PkgConsts[fi.PkgDir]); ok {
								fi.StringConsts[name.Name] = lit
								idx.PkgConsts[fi.PkgDir][name.Name] = lit
							}
						}
					}
				case *ast.TypeSpec:
					fullKey := goQualifiedKey(fi.PkgDir, s.Name.Name)
					switch t := s.Type.(type) {
					case *ast.StructType:
						st := idx.ensureStruct(fi.PkgDir, fi.PkgName, s.Name.Name)
						idx.StructFiles[fullKey] = fi
						if t.Fields != nil {
							for _, field := range t.Fields.List {
								typeStr := goExprTypeName(field.Type)
								if len(field.Names) == 0 {
									st.Fields[baseTypeName(typeStr)] = typeStr
									continue
								}
								for _, fn := range field.Names {
									st.Fields[fn.Name] = typeStr
								}
							}
						}
					case *ast.InterfaceType:
						iface := &goInterfaceInfo{
							PkgDir:            fi.PkgDir,
							PkgName:           fi.PkgName,
							Name:              s.Name.Name,
							Methods:           map[string]bool{},
							MethodReturnTypes: map[string]string{},
						}
						if t.Methods != nil {
							for _, m := range t.Methods.List {
								retType := ""
								if ft, ok := m.Type.(*ast.FuncType); ok {
									retType = firstNonErrorResultType(ft)
								}
								for _, mn := range m.Names {
									iface.Methods[mn.Name] = true
									if retType != "" {
										iface.MethodReturnTypes[mn.Name] = retType
									}
								}
							}
						}
						idx.Interfaces[fullKey] = iface
						idx.InterfacesByShort[s.Name.Name] = appendUniqueStr(idx.InterfacesByShort[s.Name.Name], fullKey)
					}
				}
			}
		case *ast.FuncDecl:
			recvType := ""
			if d.Recv != nil && len(d.Recv.List) > 0 {
				recvType = baseTypeName(goExprTypeName(d.Recv.List[0].Type))
			}
			key := goFuncKey(fi.PkgDir, recvType, d.Name.Name)
			symbol := goFuncSymbol(fi.PkgName, recvType, d.Name.Name)
			line := idx.Fset.Position(d.Pos()).Line
			meta := &closureFuncMeta{
				Key:          key,
				Symbol:       symbol,
				ShortName:    d.Name.Name,
				ReceiverType: recvType,
				PackageDir:   fi.PkgDir,
				PackageName:  fi.PkgName,
				Layer:        inferGoLayer(fi.Rel, fi.PkgName, recvType, d.Name.Name),
				Language:     "go",
				File:         fi.Rel,
				Line:         line,
			}
			idx.Funcs[key] = d
			idx.FuncFiles[key] = fi
			idx.FuncMeta[key] = meta
			if recvType != "" {
				st := idx.ensureStruct(fi.PkgDir, fi.PkgName, recvType)
				st.Methods[d.Name.Name] = key
			}
		}
	}
}

// ensureStruct 获取或初始化指定包与名称的结构体元数据条目
// 请求体
// pkgDir 包相对目录
// pkgName 包名
// name 结构体名
// 响应体
// st 结构体元数据指针
func (idx *goRepoASTIndex) ensureStruct(pkgDir, pkgName, name string) *goStructInfo {
	// 1. 按全名查找结构体，不存在则创建并登记短名索引
	fullKey := goQualifiedKey(pkgDir, name)
	if st, ok := idx.Structs[fullKey]; ok {
		return st
	}
	st := &goStructInfo{
		PkgDir:  pkgDir,
		PkgName: pkgName,
		Name:    name,
		Fields:  map[string]string{},
		Methods: map[string]string{},
	}
	idx.Structs[fullKey] = st
	idx.StructsByShort[name] = appendUniqueStr(idx.StructsByShort[name], fullKey)
	return st
}

// goWalkContext 跟踪单个 Go 函数体内语句遍历时的局部变量、活跃事务上下文与异步状态
type goWalkContext struct {
	// Fi 所属文件索引
	Fi *goFileIndex
	// Meta 当前函数元数据指针
	Meta *closureFuncMeta
	// RecvVar 接收者变量名
	RecvVar string
	// RecvStructKey 接收者结构体全名
	RecvStructKey string
	// LocalVars 局部变量名到类型字符串的映射
	LocalVars map[string]string
	// LocalStrings 局部变量名到静态 SQL/字符串值的映射
	LocalStrings map[string]string
	// CtxParamVars 当前函数的 context.Context 形参及其派生上下文变量集合
	CtxParamVars map[string]bool
	// ActiveTxVar 当前活跃事务上下文或句柄变量名
	ActiveTxVar string
	// ActiveTxVars 当前活跃事务句柄及其派生仓储/会话变量名集合
	ActiveTxVars map[string]bool
	// OuterNonTxCtxVars 进入事务闭包前被隔离的外层非事务上下文变量名集合
	OuterNonTxCtxVars map[string]bool
	// ActiveTxGroup 当前局部事务块 ID
	ActiveTxGroup string
	// TxSeq 局部事务块自增序号
	TxSeq int
	// ErrVarOrigins 局部 error 变量名到最近赋值调用短名的映射
	ErrVarOrigins map[string]string
	// InBranchDepth 当前所在条件分支嵌套深度（用于区分 if err != nil 早退返回与直线透传）
	InBranchDepth int
	// FuncReturnsError 当前函数或闭包签名末位返回值是否为 error
	FuncReturnsError bool
	// Graph 统一闭包图指针
	Graph *closureRepoGraph
}

// analyzeGoFuncBody 按语句执行先后顺序分析单个 Go 函数体内的事务、调用、SQL 与回滚分支
// 请求体
// fi 所属文件索引
// fn 函数 AST 声明
// meta 当前函数元数据指针
// graph 统一闭包图指针
// 响应体
// 无
func (idx *goRepoASTIndex) analyzeGoFuncBody(fi *goFileIndex, fn *ast.FuncDecl, meta *closureFuncMeta, graph *closureRepoGraph) {
	// 1. 初始化接收者、形参类型与 context.Context 透传变量上下文
	wctx := &goWalkContext{
		Fi:                fi,
		Meta:              meta,
		LocalVars:         map[string]string{},
		LocalStrings:      map[string]string{},
		CtxParamVars:      map[string]bool{},
		ActiveTxVars:      map[string]bool{},
		OuterNonTxCtxVars: map[string]bool{},
		ErrVarOrigins:     map[string]string{},
		FuncReturnsError:  funcTypeReturnsError(fn.Type),
		Graph:             graph,
	}
	if fn.Recv != nil && len(fn.Recv.List) > 0 {
		recvType := goExprTypeName(fn.Recv.List[0].Type)
		wctx.RecvStructKey = idx.resolveStructKey(fi, recvType)
		if len(fn.Recv.List[0].Names) > 0 {
			wctx.RecvVar = fn.Recv.List[0].Names[0].Name
			wctx.LocalVars[wctx.RecvVar] = recvType
		}
	}
	if fn.Type.Params != nil {
		for _, p := range fn.Type.Params.List {
			pType := goExprTypeName(p.Type)
			isCtxType := pType == "context.Context" || strings.HasSuffix(pType, ".Context")
			for _, pn := range p.Names {
				wctx.LocalVars[pn.Name] = pType
				if isCtxType {
					wctx.CtxParamVars[pn.Name] = true
				}
			}
		}
	}
	// 2. 按源码执行先后顺序递归遍历函数体语句列表
	idx.walkGoStmtList(fn.Body.List, wctx)
}

// walkGoStmtList 按顺序遍历 Go 语句切片，提取事务闭包、DB 读写、下游调用、事件派发与异常回滚
// 请求体
// stmts 语句切片
// wctx 遍历上下文指针
// 响应体
// 无
func (idx *goRepoASTIndex) walkGoStmtList(stmts []ast.Stmt, wctx *goWalkContext) {
	// 1. 逐条按语句先后顺序解析并记录动作
	for _, stmt := range stmts {
		switch s := stmt.(type) {
		case *ast.BlockStmt:
			idx.walkGoStmtList(s.List, wctx)
		case *ast.AssignStmt:
			idx.handleGoAssignStmt(s, wctx)
		case *ast.DeclStmt:
			if gd, ok := s.Decl.(*ast.GenDecl); ok {
				for _, sp := range gd.Specs {
					if vs, ok := sp.(*ast.ValueSpec); ok {
						tName := ""
						if vs.Type != nil {
							tName = goExprTypeName(vs.Type)
						}
						for i, name := range vs.Names {
							if tName != "" {
								wctx.LocalVars[name.Name] = idx.canonicalizeTypeExpr(wctx.Fi, tName)
							}
							if i < len(vs.Values) {
								if tName == "" {
									if inferred := idx.inferGoAssignedExprType(vs.Values[i], wctx); inferred != "" {
										wctx.LocalVars[name.Name] = inferred
									}
								}
								if lit, ok := evalStaticGoString(vs.Values[i], idx.mergeConsts(wctx)); ok {
									wctx.LocalStrings[name.Name] = lit
								}
								idx.inspectGoExprForActions(vs.Values[i], wctx)
							}
						}
					}
				}
			}
		case *ast.ExprStmt:
			idx.inspectGoExprForActions(s.X, wctx)
		case *ast.IfStmt:
			if s.Init != nil {
				idx.walkGoStmtList([]ast.Stmt{s.Init}, wctx)
			}
			idx.inspectGoExprForActions(s.Cond, wctx)
			if s.Body != nil {
				idx.walkGoBranchBlock(s.Body.List, wctx)
			}
			if s.Else != nil {
				idx.walkGoBranchBlock([]ast.Stmt{s.Else}, wctx)
			}
		case *ast.ForStmt:
			if s.Init != nil {
				idx.walkGoStmtList([]ast.Stmt{s.Init}, wctx)
			}
			if s.Cond != nil {
				idx.inspectGoExprForActions(s.Cond, wctx)
			}
			if s.Body != nil {
				idx.walkGoStmtList(s.Body.List, wctx)
			}
			if s.Post != nil {
				idx.walkGoStmtList([]ast.Stmt{s.Post}, wctx)
			}
		case *ast.RangeStmt:
			idx.inspectGoExprForActions(s.X, wctx)
			if s.Body != nil {
				idx.walkGoStmtList(s.Body.List, wctx)
			}
		case *ast.SwitchStmt:
			if s.Init != nil {
				idx.walkGoStmtList([]ast.Stmt{s.Init}, wctx)
			}
			if s.Tag != nil {
				idx.inspectGoExprForActions(s.Tag, wctx)
			}
			if s.Body != nil {
				for _, cl := range s.Body.List {
					if cc, ok := cl.(*ast.CaseClause); ok {
						for _, expr := range cc.List {
							idx.inspectGoExprForActions(expr, wctx)
						}
						idx.walkGoBranchBlock(cc.Body, wctx)
					}
				}
			}
		case *ast.TypeSwitchStmt:
			if s.Init != nil {
				idx.walkGoStmtList([]ast.Stmt{s.Init}, wctx)
			}
			assignedVar := ""
			switch as := s.Assign.(type) {
			case *ast.AssignStmt:
				if len(as.Lhs) > 0 {
					if id, ok := as.Lhs[0].(*ast.Ident); ok && id.Name != "_" {
						assignedVar = id.Name
					}
				}
				if len(as.Rhs) > 0 {
					idx.inspectGoExprForActions(as.Rhs[0], wctx)
				}
			case *ast.ExprStmt:
				idx.inspectGoExprForActions(as.X, wctx)
			}
			if s.Body != nil {
				for _, cl := range s.Body.List {
					if cc, ok := cl.(*ast.CaseClause); ok {
						prevType, hadPrev := "", false
						if assignedVar != "" && len(cc.List) == 1 {
							prevType, hadPrev = wctx.LocalVars[assignedVar]
							if caseType := idx.canonicalizeTypeExpr(wctx.Fi, goExprTypeName(cc.List[0])); caseType != "" {
								wctx.LocalVars[assignedVar] = caseType
							}
						}
						idx.walkGoBranchBlock(cc.Body, wctx)
						if assignedVar != "" && len(cc.List) == 1 {
							if hadPrev {
								wctx.LocalVars[assignedVar] = prevType
							} else {
								delete(wctx.LocalVars, assignedVar)
							}
						}
					}
				}
			}
		case *ast.SelectStmt:
			if s.Body != nil {
				for _, cl := range s.Body.List {
					if cc, ok := cl.(*ast.CommClause); ok {
						if cc.Comm != nil {
							idx.walkGoStmtList([]ast.Stmt{cc.Comm}, wctx)
						}
						idx.walkGoBranchBlock(cc.Body, wctx)
					}
				}
			}
		case *ast.SendStmt:
			idx.inspectGoExprForActions(s.Chan, wctx)
			idx.inspectGoExprForActions(s.Value, wctx)
		case *ast.LabeledStmt:
			if s.Stmt != nil {
				idx.walkGoStmtList([]ast.Stmt{s.Stmt}, wctx)
			}
		case *ast.GoStmt:
			line := idx.Fset.Position(s.Pos()).Line
			wctx.Meta.Actions = append(wctx.Meta.Actions, closureRawAction{
				Kind:          "async_spawn",
				Line:          line,
				File:          wctx.Fi.Rel,
				CallExpr:      "go " + goShortExpr(s.Call.Fun),
				TxManagerKind: "goroutine",
			})
			// 协程异步执行脱离当前 DB 事务上下文
			asyncCtx := *wctx
			asyncCtx.ActiveTxVar = ""
			asyncCtx.ActiveTxGroup = ""
			asyncCtx.ActiveTxVars = map[string]bool{}
			asyncCtx.CtxParamVars = map[string]bool{}
			asyncCtx.OuterNonTxCtxVars = map[string]bool{}
			if fl, ok := s.Call.Fun.(*ast.FuncLit); ok && fl.Body != nil {
				idx.walkGoStmtList(fl.Body.List, &asyncCtx)
			} else {
				idx.inspectGoExprForActions(s.Call, &asyncCtx)
			}
		case *ast.DeferStmt:
			idx.inspectGoExprForActions(s.Call, wctx)
		case *ast.ReturnStmt:
			idx.handleGoReturnStmt(s, wctx)
		}
	}
}

// handleGoAssignStmt 处理赋值语句中的字符串常量、:= 变量类型推导、BeginTx 事务开启与调用动作
// 请求体
// s 赋值语句 AST 节点
// wctx 遍历上下文指针
// 响应体
// 无
func (idx *goRepoASTIndex) handleGoAssignStmt(s *ast.AssignStmt, wctx *goWalkContext) {
	// 1. 优先支持单调用多返回值解构（如 ok, helper, err := f.TryBuild()）的位置类型推导与 error 来源追踪
	var singleResTypes []string
	if len(s.Rhs) == 1 {
		if call, ok := s.Rhs[0].(*ast.CallExpr); ok {
			singleResTypes = idx.inferGoCallResultTypes(call, wctx)
			if len(s.Lhs) > 1 {
				for k, lhsExpr := range s.Lhs {
					if k >= len(singleResTypes) {
						break
					}
					if id, isID := lhsExpr.(*ast.Ident); isID && id.Name != "_" && singleResTypes[k] != "" && singleResTypes[k] != "error" {
						wctx.LocalVars[id.Name] = singleResTypes[k]
					}
				}
			}
		}
	}
	recordGoAssignErrOrigins(s, singleResTypes, wctx)
	// 2. 推导左侧变量类型、追踪派生事务上下文/句柄，并扫描右侧调用表达式
	for i, rhs := range s.Rhs {
		var lhsIdent *ast.Ident
		if i < len(s.Lhs) {
			if ident, ok := s.Lhs[i].(*ast.Ident); ok && ident.Name != "_" {
				lhsIdent = ident
			}
		}
		if lhsIdent != nil {
			if lit, ok := evalStaticGoString(rhs, idx.mergeConsts(wctx)); ok {
				wctx.LocalStrings[lhsIdent.Name] = lit
			}
			if inferred := idx.inferGoAssignedExprType(rhs, wctx); inferred != "" {
				wctx.LocalVars[lhsIdent.Name] = inferred
			}
			if rhsIdent, ok := rhs.(*ast.Ident); ok {
				if wctx.CtxParamVars[rhsIdent.Name] {
					wctx.CtxParamVars[lhsIdent.Name] = true
				} else {
					delete(wctx.CtxParamVars, lhsIdent.Name)
				}
				if wctx.ActiveTxVars[rhsIdent.Name] {
					wctx.ActiveTxVars[lhsIdent.Name] = true
				} else {
					delete(wctx.ActiveTxVars, lhsIdent.Name)
				}
				if wctx.OuterNonTxCtxVars[rhsIdent.Name] {
					wctx.OuterNonTxCtxVars[lhsIdent.Name] = true
				} else {
					delete(wctx.OuterNonTxCtxVars, lhsIdent.Name)
				}
			}
			if call, ok := rhs.(*ast.CallExpr); ok {
				callFun := goShortExpr(call.Fun)
				selName := goCallMethodName(call)
				if selName == "BeginTx" || selName == "Begin" {
					for _, arg := range call.Args {
						idx.inspectGoExprForActions(arg, wctx)
					}
					wctx.TxSeq++
					groupID := fmt.Sprintf("local_tx_%d", wctx.TxSeq)
					for k := range wctx.CtxParamVars {
						wctx.OuterNonTxCtxVars[k] = true
					}
					wctx.CtxParamVars = map[string]bool{}
					wctx.ActiveTxVar = lhsIdent.Name
					wctx.ActiveTxVars = map[string]bool{lhsIdent.Name: true}
					wctx.ActiveTxGroup = groupID
					wctx.Meta.Actions = append(wctx.Meta.Actions, closureRawAction{
						Kind:           "tx_enter",
						Line:           idx.Fset.Position(call.Pos()).Line,
						File:           wctx.Fi.Rel,
						CallExpr:       callFun,
						TxManagerKind:  "sql." + selName,
						TxGroupLocalID: groupID,
					})
					continue
				}
				varType := wctx.LocalVars[lhsIdent.Name]
				isCtxRes := strings.HasPrefix(callFun, "context.With") ||
					varType == "context.Context" ||
					strings.HasSuffix(varType, ".Context")
				passesOuterOnly := idx.callPassesOuterNonTxCtx(call, wctx) && !idx.callUsesNonCtxTxHandle(call, wctx)
				if callUsesBackgroundCtx(call) || strings.HasPrefix(callFun, "context.Background") || strings.HasPrefix(callFun, "context.TO"+"DO") {
					delete(wctx.CtxParamVars, lhsIdent.Name)
					delete(wctx.ActiveTxVars, lhsIdent.Name)
					delete(wctx.OuterNonTxCtxVars, lhsIdent.Name)
				} else if passesOuterOnly {
					delete(wctx.CtxParamVars, lhsIdent.Name)
					delete(wctx.ActiveTxVars, lhsIdent.Name)
					if isCtxRes {
						wctx.OuterNonTxCtxVars[lhsIdent.Name] = true
					}
				} else if idx.callUsesActiveTx(call, wctx) || idx.callPropagatesFuncCtx(call, wctx) {
					if isCtxRes {
						wctx.CtxParamVars[lhsIdent.Name] = true
						delete(wctx.OuterNonTxCtxVars, lhsIdent.Name)
						if wctx.ActiveTxGroup != "" {
							wctx.ActiveTxVars[lhsIdent.Name] = true
						}
					} else if idx.callUsesActiveTx(call, wctx) && idx.isGoTxCarrierCall(selName, varType, call, wctx) {
						wctx.ActiveTxVars[lhsIdent.Name] = true
						delete(wctx.OuterNonTxCtxVars, lhsIdent.Name)
					} else {
						delete(wctx.ActiveTxVars, lhsIdent.Name)
						delete(wctx.CtxParamVars, lhsIdent.Name)
					}
				}
			}
		}
		idx.inspectGoExprForActions(rhs, wctx)
	}
}

// handleGoReturnStmt 从 return 语句中提取错误与回滚分支标识（如 ErrInsufficientFunds / ErrStateConflict）
// 请求体
// s return 语句节点
// wctx 遍历上下文指针
// 响应体
// 无
func (idx *goRepoASTIndex) handleGoReturnStmt(s *ast.ReturnStmt, wctx *goWalkContext) {
	// 1. 先检查返回表达式中的调用，再提取具名业务错误常量或惯用 return err 回滚语义
	line := idx.Fset.Position(s.Pos()).Line
	for i, res := range s.Results {
		idx.inspectGoExprForActions(res, wctx)
		if label := resolveReturnRollbackLabel(res, i == len(s.Results)-1, wctx); label != "" {
			wctx.Meta.Actions = append(wctx.Meta.Actions, closureRawAction{
				Kind:           "rollback",
				Line:           line,
				File:           wctx.Fi.Rel,
				RollbackLabel:  label,
				UsesTxVar:      wctx.ActiveTxGroup != "",
				TxGroupLocalID: wctx.ActiveTxGroup,
			})
		}
	}
}

// inspectGoExprForActions 检查单个表达式内的调用链、高阶回调闭包、TxManager 闭包、SQL 读写与事件派发
// 请求体
// expr 表达式节点
// wctx 遍历上下文指针
// 响应体
// 无
func (idx *goRepoASTIndex) inspectGoExprForActions(expr ast.Expr, wctx *goWalkContext) {
	// 1. 递归定位所有函数调用、回调闭包与复合子表达式并按求值顺序分派处理
	if expr == nil {
		return
	}
	switch e := expr.(type) {
	case *ast.CallExpr:
		idx.handleGoCallExpr(e, wctx)
	case *ast.FuncLit:
		idx.walkSyncFuncLit(e, nil, wctx)
	case *ast.UnaryExpr:
		idx.inspectGoExprForActions(e.X, wctx)
	case *ast.StarExpr:
		idx.inspectGoExprForActions(e.X, wctx)
	case *ast.BinaryExpr:
		idx.inspectGoExprForActions(e.X, wctx)
		idx.inspectGoExprForActions(e.Y, wctx)
	case *ast.ParenExpr:
		idx.inspectGoExprForActions(e.X, wctx)
	case *ast.SelectorExpr:
		idx.inspectGoExprForActions(e.X, wctx)
	case *ast.IndexExpr:
		idx.inspectGoExprForActions(e.X, wctx)
		idx.inspectGoExprForActions(e.Index, wctx)
	case *ast.SliceExpr:
		idx.inspectGoExprForActions(e.X, wctx)
		idx.inspectGoExprForActions(e.Low, wctx)
		idx.inspectGoExprForActions(e.High, wctx)
		idx.inspectGoExprForActions(e.Max, wctx)
	case *ast.TypeAssertExpr:
		idx.inspectGoExprForActions(e.X, wctx)
	case *ast.KeyValueExpr:
		idx.inspectGoExprForActions(e.Value, wctx)
	case *ast.CompositeLit:
		for _, elt := range e.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				idx.inspectGoExprForActions(kv.Value, wctx)
			} else {
				idx.inspectGoExprForActions(elt, wctx)
			}
		}
	}
}

// handleGoCallExpr 分类处理 Go 函数调用（TxManager 闭包隔离、参数递归求值、Commit/Rollback、errgroup、SQL/ORM、事件派发与业务调用）
// 请求体
// call 调用表达式 AST 节点
// wctx 遍历上下文指针
// 响应体
// 无
func (idx *goRepoASTIndex) handleGoCallExpr(call *ast.CallExpr, wctx *goWalkContext) {
	// 1. 识别方法名、源码行号及是否涉及当前事务句柄（若仅误传外层非事务 ctx 则强行判定为未用事务）
	line := idx.Fset.Position(call.Pos()).Line
	method := goCallMethodName(call)
	callStr := goShortExpr(call.Fun)
	passesOuterOnly := idx.callPassesOuterNonTxCtx(call, wctx) && !idx.callUsesNonCtxTxHandle(call, wctx)
	usesTx := !passesOuterOnly && idx.callUsesActiveTx(call, wctx)

	// 2. 识别闭包型事务管理器（WithTx / InTx / WithinTx / RunInTx / Transaction / BeginFunc），并严格隔离外层非事务 ctx
	if isGoTxClosureMethod(method) {
		var funcLit *ast.FuncLit
		for _, arg := range call.Args {
			if fl, ok := arg.(*ast.FuncLit); ok {
				funcLit = fl
				break
			}
		}
		if funcLit != nil && funcLit.Body != nil {
			for _, arg := range call.Args {
				if arg != funcLit {
					idx.inspectGoExprForActions(arg, wctx)
				}
			}
			joinedOuter := wctx.ActiveTxGroup != "" && usesTx
			prevTxVar := wctx.ActiveTxVar
			prevTxGroup := wctx.ActiveTxGroup
			prevActiveTxVars := cloneBoolSet(wctx.ActiveTxVars)
			prevCtxParams := cloneBoolSet(wctx.CtxParamVars)
			prevOuterNonTx := cloneBoolSet(wctx.OuterNonTxCtxVars)
			prevLocalVars := cloneStringMap(wctx.LocalVars)
			prevErrOrigins := cloneStringMap(wctx.ErrVarOrigins)
			prevReturnsErr := wctx.FuncReturnsError
			wctx.FuncReturnsError = funcTypeReturnsError(funcLit.Type)
			wctx.ErrVarOrigins = cloneStringMap(prevErrOrigins)
			if !joinedOuter {
				wctx.TxSeq++
				wctx.ActiveTxGroup = fmt.Sprintf("local_tx_%d", wctx.TxSeq)
				explicitNew := prevTxGroup != ""
				wctx.Meta.Actions = append(wctx.Meta.Actions, closureRawAction{
					Kind:           "tx_enter",
					Line:           line,
					File:           wctx.Fi.Rel,
					CallExpr:       callStr,
					ExplicitNewTx:  explicitNew,
					TxManagerKind:  callStr,
					TxGroupLocalID: wctx.ActiveTxGroup,
				})
				wctx.OuterNonTxCtxVars = cloneBoolSet(prevOuterNonTx)
				for k := range prevCtxParams {
					wctx.OuterNonTxCtxVars[k] = true
				}
				wctx.CtxParamVars = map[string]bool{}
				wctx.ActiveTxVars = map[string]bool{}
				wctx.ActiveTxVar = ""
			}
			if funcLit.Type.Params != nil {
				for _, pField := range funcLit.Type.Params.List {
					pType := goExprTypeName(pField.Type)
					canonType := idx.canonicalizeTypeExpr(wctx.Fi, pType)
					isCtx := pType == "context.Context" || strings.HasSuffix(pType, ".Context")
					for _, pn := range pField.Names {
						if pn.Name == "_" {
							continue
						}
						wctx.LocalVars[pn.Name] = canonType
						delete(wctx.OuterNonTxCtxVars, pn.Name)
						wctx.ActiveTxVars[pn.Name] = true
						if wctx.ActiveTxVar == "" {
							wctx.ActiveTxVar = pn.Name
						}
						if isCtx {
							wctx.CtxParamVars[pn.Name] = true
						}
					}
				}
			}
			idx.walkGoStmtList(funcLit.Body.List, wctx)
			if !joinedOuter {
				wctx.Meta.Actions = append(wctx.Meta.Actions, closureRawAction{
					Kind:           "tx_exit",
					Line:           idx.Fset.Position(funcLit.End()).Line,
					File:           wctx.Fi.Rel,
					CallExpr:       callStr,
					TxGroupLocalID: wctx.ActiveTxGroup,
				})
			}
			wctx.ActiveTxVar = prevTxVar
			wctx.ActiveTxGroup = prevTxGroup
			wctx.ActiveTxVars = prevActiveTxVars
			wctx.CtxParamVars = prevCtxParams
			wctx.OuterNonTxCtxVars = prevOuterNonTx
			wctx.LocalVars = prevLocalVars
			wctx.ErrVarOrigins = prevErrOrigins
			wctx.FuncReturnsError = prevReturnsErr
			return
		}
	}

	// 3. 识别显式 Commit / Rollback 边界
	if method == "Commit" && wctx.ActiveTxGroup != "" {
		wctx.Meta.Actions = append(wctx.Meta.Actions, closureRawAction{
			Kind:           "tx_exit",
			Line:           line,
			File:           wctx.Fi.Rel,
			CallExpr:       callStr,
			TxGroupLocalID: wctx.ActiveTxGroup,
		})
		wctx.ActiveTxVar = ""
		wctx.ActiveTxVars = map[string]bool{}
		wctx.ActiveTxGroup = ""
		for k := range wctx.OuterNonTxCtxVars {
			wctx.CtxParamVars[k] = true
		}
		wctx.OuterNonTxCtxVars = map[string]bool{}
		return
	}
	if method == "Rollback" {
		wctx.Meta.Actions = append(wctx.Meta.Actions, closureRawAction{
			Kind:           "rollback",
			Line:           line,
			File:           wctx.Fi.Rel,
			RollbackLabel:  "tx_rollback",
			UsesTxVar:      wctx.ActiveTxGroup != "",
			TxGroupLocalID: wctx.ActiveTxGroup,
		})
		return
	}

	// 4. 识别 errgroup.Go / workerPool.Submit 等异步任务派发（支持任意实参位置的 FuncLit）
	if (method == "Go" || method == "Submit") && len(call.Args) > 0 {
		var asyncFL *ast.FuncLit
		for _, arg := range call.Args {
			if fl, ok := arg.(*ast.FuncLit); ok && fl.Body != nil {
				asyncFL = fl
				break
			}
		}
		if asyncFL != nil {
			for _, arg := range call.Args {
				if arg != asyncFL {
					idx.inspectGoExprForActions(arg, wctx)
				}
			}
			wctx.Meta.Actions = append(wctx.Meta.Actions, closureRawAction{
				Kind:          "async_spawn",
				Line:          line,
				File:          wctx.Fi.Rel,
				CallExpr:      callStr,
				TxManagerKind: callStr,
			})
			asyncCtx := *wctx
			asyncCtx.ActiveTxVar = ""
			asyncCtx.ActiveTxGroup = ""
			asyncCtx.ActiveTxVars = map[string]bool{}
			asyncCtx.CtxParamVars = map[string]bool{}
			asyncCtx.OuterNonTxCtxVars = map[string]bool{}
			idx.walkGoStmtList(asyncFL.Body.List, &asyncCtx)
			return
		}
	}

	// 5. 先处理立即执行闭包（IIFE 及 defer func(){...}()），再按求值顺序扫描链式接收者与全部实参/回调闭包
	funExpr := call.Fun
	for {
		pe, ok := funExpr.(*ast.ParenExpr)
		if !ok {
			break
		}
		funExpr = pe.X
	}
	if fl, isIIFE := funExpr.(*ast.FuncLit); isIIFE {
		for _, arg := range call.Args {
			idx.inspectGoExprForActions(arg, wctx)
		}
		idx.walkSyncFuncLit(fl, call, wctx)
		return
	}
	dbAccesses := idx.extractGoCallDBAccesses(call, wctx, line)
	if len(dbAccesses) == 0 {
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
			if innerCall, isCall := sel.X.(*ast.CallExpr); isCall {
				idx.handleGoCallExpr(innerCall, wctx)
			}
		}
	}
	for _, arg := range call.Args {
		if fl, isFL := arg.(*ast.FuncLit); isFL {
			idx.walkSyncFuncLit(fl, call, wctx)
		} else {
			idx.inspectGoExprForActions(arg, wctx)
		}
	}

	// 6. 识别领域事件/消息队列派发（Publish / Emit / Dispatch / Produce / SendEvent）
	if isEventEmitMethod(method) && !isLoggingOrHTTPWriteCall(callStr) {
		evName := idx.extractGoEmittedEventName(call, wctx)
		if evName != "" {
			wctx.Meta.Actions = append(wctx.Meta.Actions, closureRawAction{
				Kind:           "event_emit",
				Line:           line,
				File:           wctx.Fi.Rel,
				CallExpr:       callStr,
				EventName:      evName,
				UsesTxVar:      usesTx,
				TxGroupLocalID: wctx.ActiveTxGroup,
			})
			return
		}
	}

	// 7. 识别 SQL / ORM / Redis 锁与配额读写动作（严禁用 ActiveTxGroup 强行兜底掩盖外层非事务 ctx 逃逸）
	bgCtx := callUsesBackgroundCtx(call)
	propCtx := !bgCtx && !passesOuterOnly && idx.callPropagatesFuncCtx(call, wctx)
	escapedOuter := wctx.ActiveTxGroup != "" && !bgCtx && !usesTx && !propCtx
	if len(dbAccesses) > 0 {
		for _, acc := range dbAccesses {
			wctx.Meta.Actions = append(wctx.Meta.Actions, closureRawAction{
				Kind:            "db_access",
				Line:            line,
				File:            wctx.Fi.Rel,
				CallExpr:        callStr,
				UsesTxVar:       !bgCtx && usesTx,
				PropagatesCtx:   propCtx,
				ExplicitNewTx:   bgCtx,
				EscapedOuterCtx: escapedOuter,
				TxGroupLocalID:  wctx.ActiveTxGroup,
				DBAccess:        acc,
			})
		}
		return
	}

	// 8. 尝试静态解析下游业务调用（结构体方法、Contract/Repo 接口实现或包内函数）
	resolvedKey, edgeKind, unresolvedReason, candidates, isExtRPC := idx.resolveGoCallTarget(call, wctx)
	if isExtRPC {
		wctx.Meta.Actions = append(wctx.Meta.Actions, closureRawAction{
			Kind:           "external_rpc",
			Line:           line,
			File:           wctx.Fi.Rel,
			CallExpr:       callStr,
			UsesTxVar:      usesTx,
			TxGroupLocalID: wctx.ActiveTxGroup,
		})
		return
	}
	if unresolvedReason != "" {
		wctx.Meta.Actions = append(wctx.Meta.Actions, closureRawAction{
			Kind:             "unresolved",
			Line:             line,
			File:             wctx.Fi.Rel,
			CallExpr:         callStr,
			UnresolvedReason: unresolvedReason,
			Candidates:       candidates,
			UsesTxVar:        usesTx,
			TxGroupLocalID:   wctx.ActiveTxGroup,
		})
		return
	}
	if resolvedKey != "" {
		wctx.Meta.Actions = append(wctx.Meta.Actions, closureRawAction{
			Kind:            "call",
			Line:            line,
			File:            wctx.Fi.Rel,
			CallTargetKey:   resolvedKey,
			CallExpr:        callStr,
			EdgeKind:        edgeKind,
			UsesTxVar:       !bgCtx && usesTx,
			PropagatesCtx:   propCtx,
			ExplicitNewTx:   bgCtx,
			EscapedOuterCtx: escapedOuter,
			TxGroupLocalID:  wctx.ActiveTxGroup,
		})
	}
}
