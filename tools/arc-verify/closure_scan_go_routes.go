package main

import (
	"go/ast"
	"go/token"
	"strings"
)

// goWalkTxSnapshot 保存进入早退分支前的事务句柄与上下文状态快照
type goWalkTxSnapshot struct {
	// ActiveTxVar 活跃事务句柄变量名
	ActiveTxVar string
	// ActiveTxGroup 活跃局部事务块 ID
	ActiveTxGroup string
	// ActiveTxVars 活跃事务句柄及其派生变量集合
	ActiveTxVars map[string]bool
	// CtxParamVars 当前允许透传事务的上下文变量集合
	CtxParamVars map[string]bool
	// OuterNonTxCtxVars 被隔离的外层非事务上下文变量集合
	OuterNonTxCtxVars map[string]bool
}

// collectGoRoutesAndSubscribers 提取 Go HTTP/gRPC 路由入口（含链式 Group 与多级字段方法值）及事件消费者订阅表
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
		routeWctx := &goWalkContext{
			Fi:                fi,
			LocalVars:         localTypes,
			LocalStrings:      map[string]string{},
			CtxParamVars:      map[string]bool{},
			ActiveTxVars:      map[string]bool{},
			OuterNonTxCtxVars: map[string]bool{},
			ErrVarOrigins:     map[string]string{},
			Graph:             graph,
		}
		if fn.Recv != nil && len(fn.Recv.List) > 0 {
			recvType := goExprTypeName(fn.Recv.List[0].Type)
			routeWctx.RecvStructKey = idx.resolveStructKey(fi, recvType)
			if len(fn.Recv.List[0].Names) > 0 {
				routeWctx.RecvVar = fn.Recv.List[0].Names[0].Name
				localTypes[routeWctx.RecvVar] = idx.canonicalizeTypeExpr(fi, recvType)
			}
		}
		if fn.Type.Params != nil {
			for _, p := range fn.Type.Params.List {
				tStr := idx.canonicalizeTypeExpr(fi, goExprTypeName(p.Type))
				for _, pn := range p.Names {
					localTypes[pn.Name] = tStr
				}
			}
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.DeclStmt:
				if gd, ok := node.Decl.(*ast.GenDecl); ok {
					for _, sp := range gd.Specs {
						if vs, ok := sp.(*ast.ValueSpec); ok {
							tName := ""
							if vs.Type != nil {
								tName = idx.canonicalizeTypeExpr(fi, goExprTypeName(vs.Type))
							}
							for i, name := range vs.Names {
								if tName != "" {
									localTypes[name.Name] = tName
								} else if i < len(vs.Values) {
									if inf := idx.inferGoAssignedExprType(vs.Values[i], routeWctx); inf != "" {
										localTypes[name.Name] = inf
									}
								}
							}
						}
					}
				}
			case *ast.AssignStmt:
				for i, rhs := range node.Rhs {
					if i >= len(node.Lhs) {
						continue
					}
					ident, ok := node.Lhs[i].(*ast.Ident)
					if !ok || ident.Name == "_" {
						continue
					}
					if pref := idx.evalRouteGroupPrefix(fi, rhs, groupPrefix); pref != "" {
						groupPrefix[ident.Name] = pref
					}
					if inf := idx.inferGoAssignedExprType(rhs, routeWctx); inf != "" {
						localTypes[ident.Name] = inf
					} else if ue, ok := rhs.(*ast.UnaryExpr); ok {
						if cl, ok := ue.X.(*ast.CompositeLit); ok {
							localTypes[ident.Name] = idx.canonicalizeTypeExpr(fi, goExprTypeName(cl.Type))
						}
					}
				}
			case *ast.CallExpr:
				method := goCallMethodName(node)
				upperMethod := strings.ToUpper(method)
				line := idx.Fset.Position(node.Pos()).Line
				// 1a. HTTP 路由注册（Gin/Echo/Chi/net-http，支持链式 Group 与多级字段处理器）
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
							if pref := idx.evalRouteGroupPrefix(fi, sel.X, groupPrefix); pref != "" {
								routePath = joinRoutePrefix(pref, routePath)
							}
						}
						handlerKey := idx.resolveHandlerArg(fi, node.Args[len(node.Args)-1], routeWctx)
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
				// 1b. gRPC Server 注册（支持局部变量、复合字面量与结构体字段表达式）
				if strings.HasPrefix(method, "Register") && strings.HasSuffix(method, "Server") && len(node.Args) >= 2 {
					implType := idx.inferGoAssignedExprType(node.Args[1], routeWctx)
					if implType == "" {
						if ident, ok := node.Args[1].(*ast.Ident); ok {
							implType = localTypes[ident.Name]
						} else if ue, ok := node.Args[1].(*ast.UnaryExpr); ok {
							if cl, ok := ue.X.(*ast.CompositeLit); ok {
								implType = goExprTypeName(cl.Type)
							}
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
					handlerKey := idx.resolveHandlerArg(fi, node.Args[len(node.Args)-1], routeWctx)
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

// evalRouteGroupPrefix 递归求值路由组变量或链式 r.Group("/api").Group("/v1") 的完整路由前缀
// 请求体
// fi 所属文件索引
// expr 路由组表达式节点
// groupPrefix 已记录的路由组变量前缀表
// 响应体
// prefix 拼接后的完整路由前缀（非路由组表达式返回空串）
func (idx *goRepoASTIndex) evalRouteGroupPrefix(fi *goFileIndex, expr ast.Expr, groupPrefix map[string]string) string {
	// 1. 递归剥离括号、读取已记录变量前缀或展开嵌套 .Group(...) 链
	switch e := expr.(type) {
	case *ast.ParenExpr:
		return idx.evalRouteGroupPrefix(fi, e.X, groupPrefix)
	case *ast.Ident:
		return groupPrefix[e.Name]
	case *ast.CallExpr:
		if goCallMethodName(e) == "Group" && len(e.Args) > 0 {
			parent := ""
			if sel, ok := e.Fun.(*ast.SelectorExpr); ok {
				parent = idx.evalRouteGroupPrefix(fi, sel.X, groupPrefix)
			}
			if seg, ok := evalStaticGoString(e.Args[0], idx.PkgConsts[fi.PkgDir]); ok {
				return joinRoutePrefix(parent, seg)
			}
			return parent
		}
	}
	return ""
}

// resolveHandlerArg 从路由或订阅注册参数中解析具体处理器函数全局键（支持任意深度结构体字段方法值与单转发闭包）
// 请求体
// fi 所属文件索引
// arg 处理器参数表达式（如 ctrl.PayOrder、s.controllers.Order.PayOrder 或 handlePay）
// routeWctx 路由所在函数的类型上下文指针
// 响应体
// handlerKey 解析出的函数全局键
func (idx *goRepoASTIndex) resolveHandlerArg(fi *goFileIndex, arg ast.Expr, routeWctx *goWalkContext) string {
	// 1. 分别处理顶层函数标识、单转发闭包与单级/多级结构体字段方法值
	switch e := arg.(type) {
	case *ast.Ident:
		k := goFuncKey(fi.PkgDir, "", e.Name)
		if _, ok := idx.Funcs[k]; ok {
			return k
		}
	case *ast.FuncLit:
		if e.Body != nil && len(e.Body.List) == 1 {
			var innerCall *ast.CallExpr
			switch st := e.Body.List[0].(type) {
			case *ast.ExprStmt:
				innerCall, _ = st.X.(*ast.CallExpr)
			case *ast.ReturnStmt:
				if len(st.Results) == 1 {
					innerCall, _ = st.Results[0].(*ast.CallExpr)
				}
			}
			if innerCall != nil && routeWctx != nil {
				if targetKey, _, _, _, _ := idx.resolveGoCallTarget(innerCall, routeWctx); targetKey != "" {
					return targetKey
				}
			}
		}
	case *ast.SelectorExpr:
		mName := e.Sel.Name
		if xid, ok := e.X.(*ast.Ident); ok {
			if routeWctx != nil {
				if xid.Name == routeWctx.RecvVar && routeWctx.RecvStructKey != "" {
					if st := idx.Structs[routeWctx.RecvStructKey]; st != nil && st.Methods[mName] != "" {
						return st.Methods[mName]
					}
				}
				if tStr, has := routeWctx.LocalVars[xid.Name]; has && tStr != "" {
					if mk, _, _, _, _ := idx.resolveTypeMethod(fi, "", xid.Name, tStr, mName); mk != "" {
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
		} else if _, isNestedSel := e.X.(*ast.SelectorExpr); isNestedSel && routeWctx != nil {
			if targetKey, _, _, _, _ := idx.resolveSelectorChainMethod(e, routeWctx); targetKey != "" {
				return targetKey
			}
		}
		// 按末段字段名与唯一结构体方法兜底匹配（针对跨文件未构造 Controller 的碎片化路由）
		lastSeg := ""
		switch x := e.X.(type) {
		case *ast.Ident:
			lastSeg = x.Name
		case *ast.SelectorExpr:
			lastSeg = x.Sel.Name
		}
		var matches []string
		for _, st := range idx.Structs {
			if mk := st.Methods[mName]; mk != "" {
				if lastSeg != "" {
					lowX := strings.ToLower(lastSeg)
					lowSt := strings.ToLower(st.Name)
					trimCtrl := strings.TrimSuffix(strings.TrimSuffix(lowSt, "controller"), "handler")
					if strings.Contains(lowSt, lowX) || (trimCtrl != "" && strings.Contains(lowX, trimCtrl)) {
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

// isGoSentinelErrIdent 判断标识符是否属于 Go 具名错误哨兵（如 ErrNotFound），排除 Error/Errorf/Errors 等构造函数名
// 请求体
// name 标识符短名称
// 响应体
// ok 属于 Err<大写/下划线/数字> 具名错误哨兵返回 true
func isGoSentinelErrIdent(name string) bool {
	// 1. 要求以 Err 开头且第 4 个字符不为小写字母（排除 Error/Errorf/Errors/Errorln）
	if !strings.HasPrefix(name, "Err") || len(name) <= 3 {
		return false
	}
	c := name[3]
	return !(c >= 'a' && c <= 'z')
}

// extractGoErrorLabel 从 return 表达式中提取具名错误常量或显式错误构造/包装标签
// 请求体
// expr 返回表达式节点
// 响应体
// label 规范化错误/回滚出口标签
func extractGoErrorLabel(expr ast.Expr) string {
	// 1. 优先全表达式扫描内层 Err* 具名错误哨兵（兼容 fmt.Errorf("%w", ErrX) / errors.Wrap(pkg.ErrX, ...)）
	var label string
	ast.Inspect(expr, func(n ast.Node) bool {
		if label != "" {
			return false
		}
		switch v := n.(type) {
		case *ast.Ident:
			if isGoSentinelErrIdent(v.Name) {
				label = v.Name
				return false
			}
		case *ast.SelectorExpr:
			if isGoSentinelErrIdent(v.Sel.Name) {
				label = v.Sel.Name
				return false
			}
		}
		return true
	})
	if label != "" {
		return label
	}
	// 2. 无具名 Err* 哨兵时再提取 errors.New/fmt.Errorf/errors.Wrap*/status.Error* 的格式串或兜底标签
	ast.Inspect(expr, func(n ast.Node) bool {
		if label != "" {
			return false
		}
		if v, ok := n.(*ast.CallExpr); ok {
			fn := goShortExpr(v.Fun)
			if isGoErrorConstructorCall(fn) {
				for _, arg := range v.Args {
					if bl, ok := arg.(*ast.BasicLit); ok && bl.Kind == token.STRING {
						raw := strings.Trim(bl.Value, "\"`")
						if pos := strings.IndexByte(raw, ':'); pos > 0 {
							raw = raw[:pos]
						}
						if len(raw) > 48 {
							raw = raw[:48]
						}
						if strings.TrimSpace(raw) != "" {
							label = "err_" + sanitizeNS(raw)
							return false
						}
					}
				}
				label = "err_wrapped"
				return false
			}
		}
		return true
	})
	return label
}

// isGoErrorConstructorCall 判断调用表达式名是否属于标准或常见三方错误构造/包装函数
// 请求体
// fn 短调用表达式名
// 响应体
// ok 属于错误构造或包装调用返回 true
func isGoErrorConstructorCall(fn string) bool {
	// 1. 匹配 errors.New、fmt.Errorf、errors.Wrap*/WithMessage*/WithStack 与 status.Error*
	switch fn {
	case "errors.New", "fmt.Errorf", "errors.Wrap", "errors.Wrapf",
		"errors.WithMessage", "errors.WithMessagef", "errors.WithStack",
		"status.Error", "status.Errorf":
		return true
	default:
		return strings.HasSuffix(fn, ".Errorf") || strings.HasSuffix(fn, ".Wrap") || strings.HasSuffix(fn, ".Wrapf")
	}
}

// resolveReturnRollbackLabel 结合函数 error 返回槽位与错误来源变量追踪提取 return 语句的回滚标签
// 请求体
// expr 单个返回表达式节点
// isLastErrSlot 是否位于函数返回列表末位
// wctx 遍历上下文指针
// 响应体
// label 回滚分支标签（非错误返回时为空）
func resolveReturnRollbackLabel(expr ast.Expr, isLastErrSlot bool, wctx *goWalkContext) string {
	// 1. 跳过 return nil，优先采用显式 Err*/Errorf 标签，其次识别分支内惯用 return err
	if id, ok := expr.(*ast.Ident); ok && id.Name == "nil" {
		return ""
	}
	if lbl := extractGoErrorLabel(expr); lbl != "" {
		if lbl == "err_wrapped" && wctx != nil {
			if orig := findWrappedErrOrigin(expr, wctx); orig != "" {
				return "err_from_" + sanitizeNS(orig)
			}
		}
		return lbl
	}
	if wctx == nil {
		return ""
	}
	if id, ok := expr.(*ast.Ident); ok {
		isErrVar := wctx.LocalVars[id.Name] == "error" ||
			wctx.ErrVarOrigins[id.Name] != "" ||
			(isLastErrSlot && wctx.FuncReturnsError)
		if isErrVar && wctx.InBranchDepth > 0 && (wctx.ActiveTxGroup != "" || len(wctx.Meta.Actions) > 0) {
			if orig := wctx.ErrVarOrigins[id.Name]; orig != "" {
				return "err_from_" + sanitizeNS(orig)
			}
			return "err_return"
		}
	}
	return ""
}

// findWrappedErrOrigin 从错误包装调用参数中反查被包装 err 变量的来源调用名
// 请求体
// expr 错误包装表达式
// wctx 遍历上下文指针
// 响应体
// origin 最近一次赋给该 error 变量的调用方法名
func findWrappedErrOrigin(expr ast.Expr, wctx *goWalkContext) string {
	// 1. 扫描表达式中命中 ErrVarOrigins 的标识符
	origin := ""
	ast.Inspect(expr, func(n ast.Node) bool {
		if origin != "" {
			return false
		}
		if id, ok := n.(*ast.Ident); ok {
			if orig := wctx.ErrVarOrigins[id.Name]; orig != "" {
				origin = orig
				return false
			}
		}
		return true
	})
	return origin
}

// funcTypeReturnsError 判断函数或闭包签名的末位返回值是否为 error
// 请求体
// ft 函数类型 AST 节点
// 响应体
// ok 末位返回值为 error 返回 true
func funcTypeReturnsError(ft *ast.FuncType) bool {
	// 1. 检查 Results 最后一个字段类型是否为 error
	if ft == nil || ft.Results == nil || len(ft.Results.List) == 0 {
		return false
	}
	last := ft.Results.List[len(ft.Results.List)-1]
	return goExprTypeName(last.Type) == "error"
}

// recordGoAssignErrOrigins 在赋值语句中追踪 error 局部变量的最近调用来源
// 请求体
// s 赋值语句 AST 节点
// resTypes 已推导的多返回值规范类型列表
// wctx 遍历上下文指针
// 响应体
// 无
func recordGoAssignErrOrigins(s *ast.AssignStmt, resTypes []string, wctx *goWalkContext) {
	// 1. 当右侧为调用表达式时，将 error 返回槽位与 err 命名变量绑定至该调用方法短名
	if wctx == nil || len(s.Rhs) == 0 {
		return
	}
	if len(s.Rhs) == 1 {
		call, ok := s.Rhs[0].(*ast.CallExpr)
		if !ok {
			return
		}
		callName := goCallMethodName(call)
		if callName == "" {
			callName = goShortExpr(call.Fun)
		}
		for k, lhsExpr := range s.Lhs {
			id, isID := lhsExpr.(*ast.Ident)
			if !isID || id.Name == "_" {
				continue
			}
			isErrSlot := (k < len(resTypes) && resTypes[k] == "error") ||
				id.Name == "err" ||
				strings.HasSuffix(id.Name, "Err") ||
				strings.HasPrefix(id.Name, "err")
			if isErrSlot && callName != "" {
				wctx.LocalVars[id.Name] = "error"
				wctx.ErrVarOrigins[id.Name] = callName
			}
		}
	}
}

// stmtListTerminates 判断语句切片是否必然以终止控制流语句（return / panic / 双分支终止 if）结束
// 请求体
// stmts 语句切片
// 响应体
// ok 必然终止当前控制流路径返回 true
func stmtListTerminates(stmts []ast.Stmt) bool {
	// 1. 检查末条语句是否构成必定早退的控制流终点
	if len(stmts) == 0 {
		return false
	}
	last := stmts[len(stmts)-1]
	switch s := last.(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.BlockStmt:
		return stmtListTerminates(s.List)
	case *ast.LabeledStmt:
		if s.Stmt != nil {
			return stmtListTerminates([]ast.Stmt{s.Stmt})
		}
	case *ast.ExprStmt:
		if call, ok := s.X.(*ast.CallExpr); ok && goCallMethodName(call) == "panic" {
			return true
		}
	case *ast.IfStmt:
		if s.Body != nil && s.Else != nil {
			return stmtListTerminates(s.Body.List) && stmtListTerminates([]ast.Stmt{s.Else})
		}
	}
	return false
}

// snapshotGoWalkTxState 拍摄当前遍历上下文的事务状态快照（供早退分支隔离）
// 请求体
// wctx 遍历上下文指针
// 响应体
// snap 事务状态深拷贝快照
func snapshotGoWalkTxState(wctx *goWalkContext) goWalkTxSnapshot {
	// 1. 深拷贝活跃事务变量、上下文变量与被隔离外层上下文集合
	return goWalkTxSnapshot{
		ActiveTxVar:       wctx.ActiveTxVar,
		ActiveTxGroup:     wctx.ActiveTxGroup,
		ActiveTxVars:      cloneBoolSet(wctx.ActiveTxVars),
		CtxParamVars:      cloneBoolSet(wctx.CtxParamVars),
		OuterNonTxCtxVars: cloneBoolSet(wctx.OuterNonTxCtxVars),
	}
}

// restoreGoWalkTxState 在必定早退的分支结束后恢复外层事务上下文，并补发 tx_resume 恢复主干引擎事务域
// 请求体
// wctx 遍历上下文指针
// snap 进入分支前的事务状态快照
// 响应体
// 无
func restoreGoWalkTxState(wctx *goWalkContext, snap goWalkTxSnapshot) {
	// 1. 若早退分支内提前 Commit 清空了事务域，恢复快照并向动作流补发 tx_resume 保护后续主干
	closedInBranch := snap.ActiveTxGroup != "" && wctx.ActiveTxGroup != snap.ActiveTxGroup
	wctx.ActiveTxVar = snap.ActiveTxVar
	wctx.ActiveTxGroup = snap.ActiveTxGroup
	wctx.ActiveTxVars = snap.ActiveTxVars
	wctx.CtxParamVars = snap.CtxParamVars
	wctx.OuterNonTxCtxVars = snap.OuterNonTxCtxVars
	if closedInBranch && wctx.Meta != nil {
		wctx.Meta.Actions = append(wctx.Meta.Actions, closureRawAction{
			Kind:           "tx_resume",
			File:           wctx.Fi.Rel,
			TxGroupLocalID: snap.ActiveTxGroup,
		})
	}
}

// walkGoBranchBlock 遍历条件分支块并自动维护分支深度与早退分支事务快照隔离
// 请求体
// stmts 分支语句切片
// wctx 遍历上下文指针
// 响应体
// 无
func (idx *goRepoASTIndex) walkGoBranchBlock(stmts []ast.Stmt, wctx *goWalkContext) {
	// 1. 递增条件分支深度；若分支必然早退则在遍历前后做事务状态快照隔离
	wctx.InBranchDepth++
	defer func() {
		wctx.InBranchDepth--
	}()
	if stmtListTerminates(stmts) {
		snap := snapshotGoWalkTxState(wctx)
		idx.walkGoStmtList(stmts, wctx)
		restoreGoWalkTxState(wctx, snap)
		return
	}
	idx.walkGoStmtList(stmts, wctx)
}
