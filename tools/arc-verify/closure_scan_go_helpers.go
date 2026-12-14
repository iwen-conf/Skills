package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"sort"
	"strconv"
	"strings"
)

// resolveGoCallTarget 解析 Go 调用表达式对应的仓内具体函数键、接口消歧候选或外部 RPC 边界
// 请求体
// call 调用表达式节点
// wctx 遍历上下文指针
// 响应体
// targetKey 唯一解析出的函数键（未解析为空）
// edgeKind 边类型（SYNC_CALL | CONTRACT_DISPATCH）
// unresolvedReason 无法静态消歧时的原因（为空表示无需报未消解）
// candidates 探测到的候选实现符号列表
// isExternalRPC 是否为外部 HTTP/gRPC/网关调用
func (idx *goRepoASTIndex) resolveGoCallTarget(
	call *ast.CallExpr,
	wctx *goWalkContext,
) (targetKey, edgeKind, unresolvedReason string, candidates []string, isExternalRPC bool) {
	// 1. 直接函数名调用（同包函数）
	if ident, ok := call.Fun.(*ast.Ident); ok {
		k := goFuncKey(wctx.Fi.PkgDir, "", ident.Name)
		if _, exists := idx.Funcs[k]; exists {
			return k, "SYNC_CALL", "", nil, false
		}
		return "", "", "", nil, false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", "", "", nil, false
	}
	methodName := sel.Sel.Name
	if isStdlibOrNoisyMethod(goShortExpr(sel)) {
		return "", "", "", nil, false
	}

	// 2. 接收者自身方法或接收者结构体字段方法（如 s.orderRepo.UpdateStatusCAS / ctrl.orderUC.PayOrder）
	switch x := sel.X.(type) {
	case *ast.Ident:
		// 2a. 同接收者直接调用 s.helper(...)
		if x.Name == wctx.RecvVar && wctx.RecvStructKey != "" {
			if st, ok := idx.Structs[wctx.RecvStructKey]; ok {
				if mk, ok := st.Methods[methodName]; ok {
					return mk, "SYNC_CALL", "", nil, false
				}
			}
		}
		// 2b. 导入包函数调用（pkg.Func(...)）
		if impDir := idx.resolveImportDir(wctx.Fi, x.Name); impDir != "" {
			k := goFuncKey(impDir, "", methodName)
			if _, exists := idx.Funcs[k]; exists {
				return k, "SYNC_CALL", "", nil, false
			}
		}
		// 2c. 局部变量类型方法调用
		if varType, ok := wctx.LocalVars[x.Name]; ok && varType != "" {
			return idx.resolveTypeMethod(wctx.Fi, "", "", varType, methodName)
		}
	case *ast.SelectorExpr:
		// 2d. 任意深度结构体字段链调用：s.orderUC.PayOrder / s.repos.Order.UpdateCAS / s.gateways.Notify.Send
		return idx.resolveSelectorChainMethod(sel, wctx)
	case *ast.CallExpr:
		// 2e. 链式方法返回值调用：s.repo.WithTx(tx).UpdateCAS(ctx, id)
		if retType := idx.inferGoAssignedExprType(x, wctx); retType != "" {
			return idx.resolveTypeMethod(wctx.Fi, "", "", retType, methodName)
		}
	}
	return "", "", "", nil, false
}

// resolveTypeMethod 按具体结构体、wire 字段绑定、接口实现唯一性解析目标方法
// 请求体
// fi 所属文件索引
// parentStructKey 发起调用的父结构体全名（非字段调用为空）
// fieldName 结构体字段名（非字段调用为空）
// typeExpr 声明的类型字符串
// methodName 调用的方法名
// 响应体
// targetKey 唯一解析出的目标函数键
// edgeKind 边类型
// unresolvedReason 未消解原因
// candidates 多实现候选符号列表
// isExternalRPC 是否属于外部 RPC/网关调用
func (idx *goRepoASTIndex) resolveTypeMethod(
	fi *goFileIndex,
	parentStructKey, fieldName, typeExpr, methodName string,
) (targetKey, edgeKind, unresolvedReason string, candidates []string, isExternalRPC bool) {
	// 1. 直接匹配具体结构体实现
	if sk := idx.resolveStructKey(fi, typeExpr); sk != "" {
		if st, ok := idx.Structs[sk]; ok {
			if mk, ok := st.Methods[methodName]; ok {
				return mk, "SYNC_CALL", "", nil, false
			}
		}
	}

	// 2. 匹配接口定义：优先检查 wire 显式字段注入与构造函数返回绑定，再扫描全仓实现
	if ifaceKey := idx.resolveInterfaceKey(fi, typeExpr); ifaceKey != "" {
		iface := idx.Interfaces[ifaceKey]
		if !iface.Methods[methodName] && len(iface.Methods) > 0 {
			return "", "", "", nil, false
		}
		// 2a. 父结构体字段 wire 精确注入
		if parentStructKey != "" && fieldName != "" {
			if wired := idx.WireFieldImpls[parentStructKey+"."+fieldName]; len(wired) == 1 {
				if st := idx.Structs[wired[0]]; st != nil && st.Methods[methodName] != "" {
					return st.Methods[methodName], "CONTRACT_DISPATCH", "", nil, false
				}
			}
		}
		// 2b. 构造函数返回接口的唯一绑定
		if wired := idx.WireIfaceImpls[ifaceKey]; len(wired) == 1 {
			if st := idx.Structs[wired[0]]; st != nil && st.Methods[methodName] != "" {
				return st.Methods[methodName], "CONTRACT_DISPATCH", "", nil, false
			}
		}
		// 2c. 扫描全仓满足该接口全部方法集的生产结构体
		var implKeys []string
		for sk, st := range idx.Structs {
			if structSatisfiesInterface(st, iface) && st.Methods[methodName] != "" {
				implKeys = append(implKeys, sk)
			}
		}
		sort.Strings(implKeys)
		if len(implKeys) == 1 {
			return idx.Structs[implKeys[0]].Methods[methodName], "CONTRACT_DISPATCH", "", nil, false
		}
		if len(implKeys) >= 2 {
			var syms []string
			for _, sk := range implKeys {
				mk := idx.Structs[sk].Methods[methodName]
				if meta := idx.FuncMeta[mk]; meta != nil {
					syms = append(syms, meta.Symbol)
				} else {
					syms = append(syms, mk)
				}
			}
			sort.Strings(syms)
			return "", "", fmt.Sprintf("interface %s.%s has %d concrete implementations without single static wire binding", typeExpr, methodName, len(implKeys)), syms, false
		}
		// 2d. 仓内无实现：区分外部网关/RPC 与未解析接口
		lowType := strings.ToLower(typeExpr + "." + fieldName)
		if isExternalGatewayHint(lowType) {
			return "", "", "", nil, true
		}
		return "", "", fmt.Sprintf("interface %s.%s has no in-repo implementation", typeExpr, methodName), nil, false
	}

	// 3. 未在仓内找到类型声明但属于明确外部 HTTP/gRPC/Client 类型
	if isExternalGatewayHint(strings.ToLower(typeExpr + "." + fieldName)) {
		return "", "", "", nil, true
	}
	return "", "", "", nil, false
}

// collectGoRoutesAndSubscribers 提取 Go HTTP/gRPC 路由入口及领域事件/MQ 消费者订阅表
// 请求体
// graph 统一闭包图指针
// 响应体
// 无
func (idx *goRepoASTIndex) collectGoRoutesAndSubscribers(graph *closureRepoGraph) {
	// 1. 扫描所有函数体内的路由注册、gRPC Server 注册与事件总线 Subscribe/Consume 绑定
	seenEntry := map[string]bool{}
	addEntry := func(e closureEntrySeed) {
		key := e.Category + "|" + e.Method + "|" + e.Route + "|" + e.HandlerKey
		if seenEntry[key] {
			return
		}
		seenEntry[key] = true
		graph.Entries = append(graph.Entries, e)
	}

	for key, fn := range idx.Funcs {
		if fn.Body == nil {
			continue
		}
		fi := idx.FuncFiles[key]
		groupPrefix := map[string]string{}
		localTypes := map[string]string{}
		if fn.Type.Params != nil {
			for _, p := range fn.Type.Params.List {
				tStr := goExprTypeName(p.Type)
				for _, pn := range p.Names {
					localTypes[pn.Name] = tStr
				}
			}
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.AssignStmt:
				for i, rhs := range node.Rhs {
					if i >= len(node.Lhs) {
						continue
					}
					ident, ok := node.Lhs[i].(*ast.Ident)
					if !ok {
						continue
					}
					if call, ok := rhs.(*ast.CallExpr); ok && goCallMethodName(call) == "Group" && len(call.Args) > 0 {
						if seg, ok := evalStaticGoString(call.Args[0], idx.PkgConsts[fi.PkgDir]); ok {
							parent := ""
							if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
								if xid, ok := sel.X.(*ast.Ident); ok {
									parent = groupPrefix[xid.Name]
								}
							}
							groupPrefix[ident.Name] = joinRoutePrefix(parent, seg)
						}
					}
					if ue, ok := rhs.(*ast.UnaryExpr); ok {
						if cl, ok := ue.X.(*ast.CompositeLit); ok {
							localTypes[ident.Name] = goExprTypeName(cl.Type)
						}
					}
				}
			case *ast.CallExpr:
				method := goCallMethodName(node)
				upperMethod := strings.ToUpper(method)
				line := idx.Fset.Position(node.Pos()).Line
				// 1a. HTTP 路由注册（Gin/Echo/Chi/net-http）
				if (upperMethod == "GET" || upperMethod == "POST" || upperMethod == "PUT" ||
					upperMethod == "PATCH" || upperMethod == "DELETE" || upperMethod == "HANDLEFUNC" || upperMethod == "HANDLE") &&
					len(node.Args) >= 2 {
					rawPath, ok := evalStaticGoString(node.Args[0], idx.PkgConsts[fi.PkgDir])
					if ok && (strings.HasPrefix(rawPath, "/") || strings.Contains(rawPath, " /")) {
						httpMethod := upperMethod
						routePath := rawPath
						if upperMethod == "HANDLEFUNC" || upperMethod == "HANDLE" {
							parts := strings.Fields(rawPath)
							if len(parts) == 2 {
								httpMethod = strings.ToUpper(parts[0])
								routePath = parts[1]
							} else {
								httpMethod = "ANY"
							}
						}
						if sel, ok := node.Fun.(*ast.SelectorExpr); ok {
							if xid, ok := sel.X.(*ast.Ident); ok {
								routePath = joinRoutePrefix(groupPrefix[xid.Name], routePath)
							}
						}
						handlerKey := idx.resolveHandlerArg(fi, node.Args[len(node.Args)-1], localTypes)
						if handlerKey != "" {
							meta := idx.FuncMeta[handlerKey]
							addEntry(closureEntrySeed{
								EntryID:       httpMethod + "_" + sanitizeNS(routePath),
								Category:      "http_api",
								Method:        httpMethod,
								Route:         routePath,
								HandlerKey:    handlerKey,
								HandlerSymbol: meta.Symbol,
								Language:      "go",
								File:          fi.Rel,
								Line:          line,
							})
						}
					}
				}
				// 1b. gRPC Server 注册
				if strings.HasPrefix(method, "Register") && strings.HasSuffix(method, "Server") && len(node.Args) >= 2 {
					implType := ""
					if ident, ok := node.Args[1].(*ast.Ident); ok {
						implType = localTypes[ident.Name]
					} else if ue, ok := node.Args[1].(*ast.UnaryExpr); ok {
						if cl, ok := ue.X.(*ast.CompositeLit); ok {
							implType = goExprTypeName(cl.Type)
						}
					}
					if sk := idx.resolveStructKey(fi, implType); sk != "" {
						st := idx.Structs[sk]
						for mName, mKey := range st.Methods {
							if len(mName) > 0 && mName[0] >= 'A' && mName[0] <= 'Z' {
								meta := idx.FuncMeta[mKey]
								addEntry(closureEntrySeed{
									EntryID:       "RPC_" + sanitizeNS(st.Name+"_"+mName),
									Category:      "grpc_rpc",
									Method:        "RPC",
									Route:         st.Name + "." + mName,
									HandlerKey:    mKey,
									HandlerSymbol: meta.Symbol,
									Language:      "go",
									File:          fi.Rel,
									Line:          line,
								})
							}
						}
					}
				}
				// 1c. 事件/消息消费者注册（Subscribe / Consume / RegisterHandler / On）
				if isEventSubscribeMethod(method) && len(node.Args) >= 2 {
					evName := ""
					if lit, ok := evalStaticGoString(node.Args[0], idx.PkgConsts[fi.PkgDir]); ok {
						evName = normalizeEventKey(lit)
					} else {
						evName = normalizeEventKey(baseTypeName(goExprTypeName(node.Args[0])))
					}
					handlerKey := idx.resolveHandlerArg(fi, node.Args[len(node.Args)-1], localTypes)
					if evName != "" && handlerKey != "" {
						graph.EventSubscribers[evName] = appendUniqueStr(graph.EventSubscribers[evName], handlerKey)
					}
				}
			}
			return true
		})
	}

	// 2. 自动关联强类型领域事件消费者方法（形参包含 events.<EventType> 且位于 consumer/handler/listener/worker）
	for key, fn := range idx.Funcs {
		meta := idx.FuncMeta[key]
		if fn.Type.Params == nil {
			continue
		}
		for _, p := range fn.Type.Params.List {
			tStr := goExprTypeName(p.Type)
			lowT := strings.ToLower(tStr)
			if strings.Contains(lowT, "event") || strings.Contains(lowT, "events.") {
				base := baseTypeName(tStr)
				if base != "" && base != "Event" && base != "EventBus" && base != "Publisher" {
					evKey := normalizeEventKey(base)
					if meta.Layer == "event_consumer" || strings.HasPrefix(meta.ShortName, "On") || strings.HasPrefix(meta.ShortName, "Handle") || strings.HasPrefix(meta.ShortName, "Consume") {
						graph.EventSubscribers[evKey] = appendUniqueStr(graph.EventSubscribers[evKey], key)
					}
				}
			}
		}
	}
}

// resolveHandlerArg 从路由或订阅注册参数中提取具体处理器函数全局键
// 请求体
// fi 所属文件索引
// arg 处理器参数表达式（如 ctrl.PayOrder 或 handlePay）
// localTypes 当前函数局部变量类型映射
// 响应体
// handlerKey 解析出的函数全局键
func (idx *goRepoASTIndex) resolveHandlerArg(fi *goFileIndex, arg ast.Expr, localTypes map[string]string) string {
	// 1. 支持顶层函数标识、接收者方法值（ctrl.PayOrder）与结构体字段方法值
	switch e := arg.(type) {
	case *ast.Ident:
		k := goFuncKey(fi.PkgDir, "", e.Name)
		if _, ok := idx.Funcs[k]; ok {
			return k
		}
	case *ast.SelectorExpr:
		mName := e.Sel.Name
		if xid, ok := e.X.(*ast.Ident); ok {
			if tStr, ok := localTypes[xid.Name]; ok {
				if sk := idx.resolveStructKey(fi, tStr); sk != "" {
					if mk := idx.Structs[sk].Methods[mName]; mk != "" {
						return mk
					}
				}
			}
			if impDir := idx.resolveImportDir(fi, xid.Name); impDir != "" {
				k := goFuncKey(impDir, "", mName)
				if _, ok := idx.Funcs[k]; ok {
					return k
				}
			}
		}
		// 按唯一结构体方法兜底匹配（针对路由文件未在同函数构造 Controller 的场景）
		var matches []string
		for _, st := range idx.Structs {
			if mk := st.Methods[mName]; mk != "" {
				if xid, ok := e.X.(*ast.Ident); ok {
					lowX := strings.ToLower(xid.Name)
					lowSt := strings.ToLower(st.Name)
					if strings.Contains(lowSt, lowX) || strings.Contains(lowX, strings.TrimSuffix(lowSt, "controller")) {
						matches = append(matches, mk)
					}
				}
			}
		}
		if len(matches) == 1 {
			return matches[0]
		}
	}
	return ""
}

// extractGoCallDBAccesses 从 Go SQL/ORM/Redis 调用表达式提取数据库表、状态/金额/版本列与 CAS 条件
// 请求体
// call 调用表达式节点
// wctx 遍历上下文指针
// line 调用行号
// 响应体
// accesses 提取出的读写契约切片
func (idx *goRepoASTIndex) extractGoCallDBAccesses(call *ast.CallExpr, wctx *goWalkContext, line int) []DBStateAccess {
	// 1. 先检查调用参数中是否包含原始 SQL 字符串（含包常量与局部字符串变量）
	consts := idx.mergeConsts(wctx)
	var out []DBStateAccess
	for _, arg := range call.Args {
		if sqlText, ok := evalStaticGoString(arg, consts); ok {
			out = append(out, extractDBAccessesFromSnippet(sqlText, wctx.Fi.Rel, line)...)
		}
	}
	if len(out) > 0 {
		return out
	}

	// 2. 再检查 GORM 链式调用或 Redis 锁/配额调用
	fullExpr := goFlattenCallExpr(call)
	lowExpr := strings.ToLower(fullExpr)
	method := goCallMethodName(call)
	if isRedisOrLockMethod(method) || strings.Contains(lowExpr, "redis") || strings.Contains(lowExpr, "lock") || strings.Contains(lowExpr, "quota") {
		if acc, ok := extractLockOrQuotaAccess(fullExpr, method, wctx.Fi.Rel, line); ok {
			return []DBStateAccess{acc}
		}
	}
	if isORMWriteOrReadMethod(method) && (strings.Contains(lowExpr, ".db") || strings.Contains(lowExpr, "tx.") || strings.Contains(lowExpr, "model(") || strings.Contains(lowExpr, "table(")) {
		return extractDBAccessesFromSnippet(fullExpr, wctx.Fi.Rel, line)
	}
	return nil
}

// extractGoEmittedEventName 从 Publish/Emit/Dispatch 调用参数中提取领域事件类型或主题字符串
// 请求体
// call 调用表达式节点
// wctx 遍历上下文指针
// 响应体
// eventName 归一化前的事件名或主题字符串
func (idx *goRepoASTIndex) extractGoEmittedEventName(call *ast.CallExpr, wctx *goWalkContext) string {
	// 1. 优先解析字符串主题常量或强类型事件结构体字面量（如 events.OrderPaid{}）
	consts := idx.mergeConsts(wctx)
	for _, arg := range call.Args {
		if lit, ok := evalStaticGoString(arg, consts); ok && lit != "" {
			return lit
		}
		expr := arg
		if ue, ok := expr.(*ast.UnaryExpr); ok {
			expr = ue.X
		}
		if cl, ok := expr.(*ast.CompositeLit); ok {
			tName := baseTypeName(goExprTypeName(cl.Type))
			if tName != "" {
				return tName
			}
		}
		if ident, ok := expr.(*ast.Ident); ok {
			if tStr := wctx.LocalVars[ident.Name]; tStr != "" && tStr != "context.Context" {
				base := baseTypeName(tStr)
				if base != "" && base != "Context" {
					return base
				}
			}
		}
	}
	return ""
}

// mergeConsts 合并当前文件、所在包及当前函数局部静态字符串常量映射
// 请求体
// wctx 遍历上下文指针
// 响应体
// merged 合并后的字符串常量表
func (idx *goRepoASTIndex) mergeConsts(wctx *goWalkContext) map[string]string {
	// 1. 依次合入包级常量与局部字符串赋值（局部优先）
	out := map[string]string{}
	for k, v := range idx.PkgConsts[wctx.Fi.PkgDir] {
		out[k] = v
	}
	for k, v := range wctx.LocalStrings {
		out[k] = v
	}
	return out
}

// callUsesActiveTx 判断调用是否把当前活跃事务句柄及其派生变量作为接收者或参数传递（不越过嵌套 FuncLit）
// 请求体
// call 调用表达式节点
// wctx 遍历上下文指针
// 响应体
// ok 是否使用当前活跃事务上下文
func (idx *goRepoASTIndex) callUsesActiveTx(call *ast.CallExpr, wctx *goWalkContext) bool {
	// 1. 检查调用接收者链与实参是否引用 ActiveTxVar 或 ActiveTxVars 中的事务派生变量
	if wctx.ActiveTxVar == "" && len(wctx.ActiveTxVars) == 0 {
		return false
	}
	found := false
	ast.Inspect(call, func(n ast.Node) bool {
		if found {
			return false
		}
		if _, isFL := n.(*ast.FuncLit); isFL {
			return false
		}
		if id, ok := n.(*ast.Ident); ok {
			if (wctx.ActiveTxVar != "" && id.Name == wctx.ActiveTxVar) || wctx.ActiveTxVars[id.Name] {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

// resolveStructKey 将类型表达式解析为仓内结构体全名（pkgDir.Name）
// 请求体
// fi 所属文件索引
// typeExpr 类型名称字符串
// 响应体
// structKey 命中的结构体全名（未命中为空）
func (idx *goRepoASTIndex) resolveStructKey(fi *goFileIndex, typeExpr string) string {
	// 1. 剥离指针前缀并优先命中已规范化全名，再按包别名、同包、全局唯一短名三级查找
	clean := strings.TrimLeft(strings.TrimSpace(typeExpr), "*")
	if clean == "" {
		return ""
	}
	if _, ok := idx.Structs[clean]; ok {
		return clean
	}
	if dot := strings.IndexByte(clean, '.'); dot > 0 {
		alias, name := clean[:dot], clean[dot+1:]
		if dir := idx.resolveImportDir(fi, alias); dir != "" {
			if _, ok := idx.Structs[goQualifiedKey(dir, name)]; ok {
				return goQualifiedKey(dir, name)
			}
		}
		for _, cand := range idx.StructsByShort[name] {
			if idx.Structs[cand].PkgName == alias {
				return cand
			}
		}
		return ""
	}
	localKey := goQualifiedKey(fi.PkgDir, clean)
	if _, ok := idx.Structs[localKey]; ok {
		return localKey
	}
	if cands := idx.StructsByShort[clean]; len(cands) == 1 {
		return cands[0]
	}
	return ""
}

// resolveInterfaceKey 将类型表达式解析为仓内接口全名（pkgDir.Name）
// 请求体
// fi 所属文件索引
// typeExpr 类型名称字符串
// 响应体
// ifaceKey 命中的接口全名（未命中为空）
func (idx *goRepoASTIndex) resolveInterfaceKey(fi *goFileIndex, typeExpr string) string {
	// 1. 优先命中已规范化全名，再按包别名、同包及全局唯一短名三级解析接口全名
	clean := strings.TrimLeft(strings.TrimSpace(typeExpr), "*")
	if clean == "" {
		return ""
	}
	if _, ok := idx.Interfaces[clean]; ok {
		return clean
	}
	if dot := strings.IndexByte(clean, '.'); dot > 0 {
		alias, name := clean[:dot], clean[dot+1:]
		if dir := idx.resolveImportDir(fi, alias); dir != "" {
			if _, ok := idx.Interfaces[goQualifiedKey(dir, name)]; ok {
				return goQualifiedKey(dir, name)
			}
		}
		for _, cand := range idx.InterfacesByShort[name] {
			if idx.Interfaces[cand].PkgName == alias {
				return cand
			}
		}
		return ""
	}
	localKey := goQualifiedKey(fi.PkgDir, clean)
	if _, ok := idx.Interfaces[localKey]; ok {
		return localKey
	}
	if cands := idx.InterfacesByShort[clean]; len(cands) == 1 {
		return cands[0]
	}
	return ""
}

// resolveImportDir 将 Go 文件中的包导入别名映射为仓内相对包目录
// 请求体
// fi 所属文件索引
// alias 包导入别名
// 响应体
// pkgDir 命中的仓内相对包目录（外部包为空）
func (idx *goRepoASTIndex) resolveImportDir(fi *goFileIndex, alias string) string {
	// 1. 按导入路径后缀匹配仓内已索引包目录
	impPath, ok := fi.Imports[alias]
	if !ok {
		return ""
	}
	for _, other := range idx.Files {
		if other.PkgDir != "" && (impPath == other.PkgDir || strings.HasSuffix(impPath, "/"+other.PkgDir)) {
			return other.PkgDir
		}
	}
	return ""
}

// structSatisfiesInterface 判断具体结构体是否实现了目标接口声明的全部方法名
// 请求体
// st 结构体元数据指针
// iface 接口元数据指针
// 响应体
// ok 全部实现返回 true
func structSatisfiesInterface(st *goStructInfo, iface *goInterfaceInfo) bool {
	// 1. 要求非空接口且结构体实现每一个接口方法名
	if len(iface.Methods) == 0 {
		return false
	}
	for m := range iface.Methods {
		if st.Methods[m] == "" {
			return false
		}
	}
	return true
}

// evalStaticGoString 求值静态 Go 字符串字面量、包/局部常量及其 + 拼接表达式
// 请求体
// expr AST 表达式节点
// consts 已知字符串常量表
// 响应体
// val 解析出的静态字符串
// ok 解析成功返回 true
func evalStaticGoString(expr ast.Expr, consts map[string]string) (string, bool) {
	// 1. 支持基础字面量、常量标识符及字符串加号拼接
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			unq, err := strconv.Unquote(e.Value)
			if err == nil {
				return unq, true
			}
			return strings.Trim(e.Value, "`\""), true
		}
	case *ast.Ident:
		if v, ok := consts[e.Name]; ok {
			return v, true
		}
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			l, lok := evalStaticGoString(e.X, consts)
			r, rok := evalStaticGoString(e.Y, consts)
			if lok && rok {
				return l + r, true
			}
		}
	}
	return "", false
}

// goExprTypeName 将 Go 类型语法树节点格式化为简洁类型名称字符串
// 请求体
// expr 类型表达式节点
// 响应体
// name 类型名称字符串（如 *order.Contract）
func goExprTypeName(expr ast.Expr) string {
	// 1. 递归提取指针、选择器、标识符、切片与泛型基础类型名
	switch t := expr.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		return "*" + goExprTypeName(t.X)
	case *ast.SelectorExpr:
		return goExprTypeName(t.X) + "." + t.Sel.Name
	case *ast.ArrayType:
		return "[]" + goExprTypeName(t.Elt)
	case *ast.IndexExpr:
		return goExprTypeName(t.X)
	default:
		return ""
	}
}

// baseTypeName 剥离指针、切片与包前缀返回裸类型短名
// 请求体
// t 类型名称字符串
// 响应体
// shortName 裸类型短名
func baseTypeName(t string) string {
	// 1. 去除前导符号并取最后一个点号后的标识符
	s := strings.TrimLeft(strings.TrimSpace(t), "*[]")
	if dot := strings.LastIndexByte(s, '.'); dot >= 0 {
		return s[dot+1:]
	}
	return s
}

// goShortExpr 将函数或方法表达式格式化为紧凑源码字符串
// 请求体
// expr 表达式节点
// 响应体
// text 紧凑表达式文本
func goShortExpr(expr ast.Expr) string {
	// 1. 递归拼接标识符与字段选择器
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		left := goShortExpr(e.X)
		if left == "" {
			return e.Sel.Name
		}
		return left + "." + e.Sel.Name
	case *ast.CallExpr:
		return goShortExpr(e.Fun) + "(...)"
	default:
		return ""
	}
}

// goFlattenCallExpr 将链式调用与关键字符串/结构体参数压缩为单行证据串供 ORM/锁规则解析
// 请求体
// call 调用表达式节点
// 响应体
// flat 单行调用摘要串
func goFlattenCallExpr(call *ast.CallExpr) string {
	// 1. 展开嵌套接收者调用并拼接核心字面量参数
	var parts []string
	var cur ast.Expr = call
	for cur != nil {
		c, ok := cur.(*ast.CallExpr)
		if !ok {
			if s := goShortExpr(cur); s != "" {
				parts = append(parts, s)
			}
			break
		}
		var args []string
		for _, a := range c.Args {
			if bl, ok := a.(*ast.BasicLit); ok {
				args = append(args, bl.Value)
			} else if ue, ok := a.(*ast.UnaryExpr); ok {
				if cl, ok := ue.X.(*ast.CompositeLit); ok {
					args = append(args, "&"+goExprTypeName(cl.Type)+"{}")
				}
			} else if s := goShortExpr(a); s != "" {
				args = append(args, s)
			}
		}
		if sel, ok := c.Fun.(*ast.SelectorExpr); ok {
			parts = append(parts, "."+sel.Sel.Name+"("+strings.Join(args, ", ")+")")
			cur = sel.X
		} else {
			parts = append(parts, goShortExpr(c.Fun)+"("+strings.Join(args, ", ")+")")
			break
		}
	}
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	return strings.Join(parts, "")
}

// goCallMethodName 提取调用表达式末端的函数或方法名
// 请求体
// call 调用表达式节点
// 响应体
// name 末端方法名
func goCallMethodName(call *ast.CallExpr) string {
	// 1. 分别处理选择器方法调用与裸标识符函数调用
	switch f := call.Fun.(type) {
	case *ast.SelectorExpr:
		return f.Sel.Name
	case *ast.Ident:
		return f.Name
	default:
		return ""
	}
}

// extractGoErrorLabel 从 return 表达式中提取具名错误常量或错误构造提示
// 请求体
// expr 返回表达式节点
// 响应体
// label 规范化错误/回滚出口标签
func extractGoErrorLabel(expr ast.Expr) string {
	// 1. 识别 Err* 常量、errors.New/fmt.Errorf 包装中的 Err* 标识
	var label string
	ast.Inspect(expr, func(n ast.Node) bool {
		if label != "" {
			return false
		}
		switch v := n.(type) {
		case *ast.Ident:
			if strings.HasPrefix(v.Name, "Err") && len(v.Name) > 3 {
				label = v.Name
				return false
			}
		case *ast.SelectorExpr:
			if strings.HasPrefix(v.Sel.Name, "Err") && len(v.Sel.Name) > 3 {
				label = v.Sel.Name
				return false
			}
		case *ast.CallExpr:
			fn := goShortExpr(v.Fun)
			if (fn == "errors.New" || fn == "fmt.Errorf") && len(v.Args) > 0 {
				if bl, ok := v.Args[0].(*ast.BasicLit); ok && bl.Kind == token.STRING {
					raw := strings.Trim(bl.Value, "\"`")
					if idx := strings.IndexByte(raw, ':'); idx > 0 {
						raw = raw[:idx]
					}
					if len(raw) > 48 {
						raw = raw[:48]
					}
					if strings.TrimSpace(raw) != "" {
						label = "err_" + sanitizeNS(raw)
					}
				}
			}
		}
		return true
	})
	return label
}

// goQualifiedKey 拼接包目录与类型名生成全局唯一键
// 请求体
// pkgDir 包相对目录
// name 类型名
// 响应体
// key 全局唯一类型键
func goQualifiedKey(pkgDir, name string) string {
	// 1. 根目录直接返回类型名，子包以路径点号拼接
	if pkgDir == "" {
		return name
	}
	return pkgDir + "." + name
}

// goFuncKey 拼接包目录、接收者结构体与方法名生成全局唯一函数键
// 请求体
// pkgDir 包相对目录
// recv 接收者结构体名
// name 函数名
// 响应体
// key 全局唯一函数键
func goFuncKey(pkgDir, recv, name string) string {
	// 1. 组合包路径、接收者与函数名确保跨包无冲突
	prefix := pkgDir
	if prefix != "" {
		prefix += "."
	}
	if recv != "" {
		return prefix + "(*" + recv + ")." + name
	}
	return prefix + name
}

// goFuncSymbol 生成简洁可读的 Go 方法符号名称
// 请求体
// pkgName 包名
// recv 接收者结构体名
// name 函数名
// 响应体
// symbol 人类可读符号名
func goFuncSymbol(pkgName, recv, name string) string {
	// 1. 优先展示结构体.方法，顶层函数展示包名.函数
	if recv != "" {
		return recv + "." + name
	}
	if pkgName != "" && pkgName != "main" {
		return pkgName + "." + name
	}
	return name
}

// inferGoLayer 按 Explicit Architecture 路径与类型命名推断架构分层标签
// 请求体
// rel 文件相对路径
// pkgName 包名
// recv 接收者结构体名
// fnName 函数名
// 响应体
// layer 规范化架构分层枚举
func inferGoLayer(rel, pkgName, recv, fnName string) string {
	// 1. 按控制器、编排工作流、用例、领域服务、仓储、事件消费者、网关优先级分类
	low := strings.ToLower(rel + "/" + pkgName + "/" + recv + "/" + fnName)
	switch {
	case strings.Contains(low, "controller") || strings.Contains(low, "restful/handlers") || strings.Contains(low, "handler"):
		if strings.Contains(low, "consumer") || strings.Contains(low, "event") || strings.Contains(low, "worker") {
			return "event_consumer"
		}
		return "controller"
	case strings.Contains(low, "consumer") || strings.Contains(low, "subscriber") || strings.Contains(low, "listener") || strings.Contains(low, "worker"):
		return "event_consumer"
	case strings.Contains(low, "workflow") || strings.Contains(low, "orchestrat"):
		return "workflow"
	case strings.Contains(low, "repository") || strings.Contains(low, "repositories") || strings.HasSuffix(strings.ToLower(recv), "repo"):
		return "repository"
	case strings.Contains(low, "usecase") || strings.HasSuffix(strings.ToLower(recv), "uc") || strings.HasSuffix(strings.ToLower(recv), "usecase"):
		return "usecase"
	case strings.Contains(low, "domain/services") || strings.Contains(low, "domain_service") || strings.HasSuffix(strings.ToLower(recv), "service"):
		return "domain_service"
	case strings.Contains(low, "gateway") || strings.Contains(low, "client"):
		return "gateway"
	default:
		return "function"
	}
}

// isGoTxClosureMethod 判断方法名是否为 Go 闭包式事务管理器入口
// 请求体
// method 方法名
// 响应体
// ok 是否为闭包式事务入口
func isGoTxClosureMethod(method string) bool {
	// 1. 匹配 Explicit Architecture TxManager 与主流 ORM/pgx 闭包事务方法名
	switch method {
	case "WithTx", "InTx", "WithinTx", "RunInTx", "ExecTx", "DoInTx", "Transaction", "BeginFunc":
		return true
	default:
		return false
	}
}

// isEventEmitMethod 判断方法名是否为领域事件或异步消息派发方法
// 请求体
// method 方法名
// 响应体
// ok 是否为事件派发方法
func isEventEmitMethod(method string) bool {
	// 1. 匹配常见领域事件总线、Outbox 与 MQ 生产方法
	switch method {
	case "Publish", "PublishEvent", "PublishAsync", "Emit", "EmitEvent", "Dispatch", "DispatchEvent", "Produce", "SendEvent", "Enqueue", "EnqueueEvent":
		return true
	default:
		return false
	}
}

// isEventSubscribeMethod 判断方法名是否为领域事件或消息消费者注册方法
// 请求体
// method 方法名
// 响应体
// ok 是否为事件订阅注册方法
func isEventSubscribeMethod(method string) bool {
	// 1. 匹配常见订阅与消费者注册入口
	switch method {
	case "Subscribe", "SubscribeEvent", "Consume", "RegisterHandler", "RegisterConsumer", "OnEvent", "On":
		return true
	default:
		return false
	}
}

// isRedisOrLockMethod 判断方法名是否为缓存锁或配额变更操作
// 请求体
// method 方法名
// 响应体
// ok 是否为锁/配额操作
func isRedisOrLockMethod(method string) bool {
	// 1. 匹配常见分布式锁与配额计数方法
	switch method {
	case "SetNX", "AcquireLock", "TryLock", "Lock", "ReleaseLock", "Unlock", "Incr", "IncrBy", "Decr", "DecrBy", "HIncrBy", "ReserveQuota", "ReleaseQuota":
		return true
	default:
		return false
	}
}

// isORMWriteOrReadMethod 判断方法名是否为 GORM 等 ORM 读写执行方法
// 请求体
// method 方法名
// 响应体
// ok 是否为 ORM 读写终结方法
func isORMWriteOrReadMethod(method string) bool {
	// 1. 匹配常见 ORM 查询与持久化调用
	switch method {
	case "Create", "Save", "Update", "Updates", "UpdateColumn", "UpdateColumns", "Delete", "First", "Find", "Take", "Exec", "Raw":
		return true
	default:
		return false
	}
}

// isLoggingOrHTTPWriteCall 过滤日志打印与 HTTP 响应写出调用，避免误判为事件派发
// 请求体
// callExpr 紧凑调用表达式
// 响应体
// ok 是否为日志或 HTTP 写出调用
func isLoggingOrHTTPWriteCall(callExpr string) bool {
	// 1. 排除标准输出、zap 日志与 Gin/Echo 响应写出
	low := strings.ToLower(callExpr)
	return strings.HasPrefix(low, "fmt.") || strings.HasPrefix(low, "log.") ||
		strings.Contains(low, "logger.") || strings.Contains(low, ".json") || strings.Contains(low, ".write")
}

// isStdlibOrNoisyMethod 过滤无业务依赖的纯标准库与基础工具调用
// 请求体
// callExpr 紧凑调用表达式
// 响应体
// ok 是否应跳过
func isStdlibOrNoisyMethod(callExpr string) bool {
	// 1. 排除常见 Go 标准库前缀
	for _, p := range []string{"fmt.", "strings.", "strconv.", "time.", "errors.", "context.", "sort.", "slices.", "maps.", "json.", "http.Status", "log.", "zap.", "math."} {
		if strings.HasPrefix(callExpr, p) {
			return true
		}
	}
	return false
}

// isExternalGatewayHint 判断类型或字段名是否表示外部 HTTP/gRPC/支付/通知网关
// 请求体
// low 小写类型与字段拼接串
// 响应体
// ok 是否为外部网关
func isExternalGatewayHint(low string) bool {
	// 1. 匹配常见外部协议网关与客户端后缀
	for _, tok := range []string{"gateway", "client", "rpc", "webhook", "notifier", "mailer", "sms", "http", "stripe", "alipay"} {
		if strings.Contains(low, tok) {
			return true
		}
	}
	return false
}

// callUsesBackgroundCtx 检查调用参数是否显式创建了独立上下文（提示脱离外层事务）
// 请求体
// call 调用表达式节点
// 响应体
// ok 是否使用独立根上下文
func callUsesBackgroundCtx(call *ast.CallExpr) bool {
	// 1. 检查实参是否存在独立背景上下文构造调用
	for _, arg := range call.Args {
		s := goShortExpr(arg)
		if strings.HasPrefix(s, "context.Background") || strings.HasPrefix(s, "context.TO"+"DO") {
			return true
		}
	}
	return false
}

// joinRoutePrefix 安全拼接路由分组前缀与子路径
// 请求体
// prefix 路由组前缀
// seg 子路由路径
// 响应体
// full 拼接后的规范化路由路径
func joinRoutePrefix(prefix, seg string) string {
	// 1. 去除重复斜杠并保证以单个前导斜杠开头
	p := strings.TrimRight(strings.TrimSpace(prefix), "/")
	s := strings.TrimSpace(seg)
	if p == "" {
		return s
	}
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	return p + s
}

// normalizeEventKey 将事件结构体名或主题字符串归一化为可配对键
// 请求体
// raw 原始事件名或主题字符串
// 响应体
// key 小写去标点归一化事件键
func normalizeEventKey(raw string) string {
	// 1. 去除空白与常见标点差异以便跨发布端与订阅端稳定配对
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.NewReplacer(".", "_", "-", "_", "/", "_", ":", "_").Replace(s)
	return strings.Trim(s, "_")
}

// appendUniqueStr 当切片中不存在目标字符串时去重追加
// 请求体
// slice 原始字符串切片
// val 待追加字符串
// 响应体
// out 去重后的切片
func appendUniqueStr(slice []string, val string) []string {
	// 1. 线性去重并过滤空串
	if strings.TrimSpace(val) == "" {
		return slice
	}
	for _, item := range slice {
		if item == val {
			return slice
		}
	}
	return append(slice, val)
}
