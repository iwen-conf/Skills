package main

import (
	"fmt"
	"go/ast"
	"sort"
	"strings"
)

// collectWireAndConstructorBindings 扫描构造函数形参到字段映射与跨包装配调用点，消除接口多实现歧义
// 请求体
// 无
// 响应体
// 无
func (idx *goRepoASTIndex) collectWireAndConstructorBindings() {
	// 1. 第一遍：收集顶层构造函数返回的具体结构体、接口绑定与形参序号到结构体字段的映射
	ctorReturnStruct := map[string]string{}
	ctorParamToFields := map[string]map[int][]string{}
	for key, fn := range idx.Funcs {
		if fn.Body == nil || fn.Recv != nil {
			continue
		}
		fi := idx.FuncFiles[key]
		retStruct := idx.detectReturnedStructKey(fi, fn)
		if retStruct != "" {
			ctorReturnStruct[key] = retStruct
			ctorReturnStruct[fi.PkgName+"."+fn.Name.Name] = retStruct
			if pMap := idx.extractCtorParamFieldMap(fi, fn, retStruct); len(pMap) > 0 {
				ctorParamToFields[key] = pMap
			}
		}
		if fn.Type.Results == nil || len(fn.Type.Results.List) == 0 || retStruct == "" {
			continue
		}
		retTypeStr := goExprTypeName(fn.Type.Results.List[0].Type)
		if ifaceKey := idx.resolveInterfaceKey(fi, retTypeStr); ifaceKey != "" {
			idx.WireIfaceImpls[ifaceKey] = appendUniqueStr(idx.WireIfaceImpls[ifaceKey], retStruct)
		}
	}

	// 2. 第二遍：遍历所有装配/入口函数（执行两轮收敛），把字面量与跨包构造函数实参绑定至目标结构体字段
	for key, fn := range idx.Funcs {
		if fn.Body == nil {
			continue
		}
		fi := idx.FuncFiles[key]
		localTypes := map[string]string{}
		if fn.Type.Params != nil {
			for _, p := range fn.Type.Params.List {
				if sk := idx.resolveStructKey(fi, goExprTypeName(p.Type)); sk != "" {
					for _, pn := range p.Names {
						localTypes[pn.Name] = sk
					}
				}
			}
		}
		for pass := 0; pass < 2; pass++ {
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch node := n.(type) {
				case *ast.AssignStmt:
					for i, lhs := range node.Lhs {
						ident, ok := lhs.(*ast.Ident)
						if !ok || i >= len(node.Rhs) {
							continue
						}
						if sk := idx.resolveExprConcreteStruct(fi, node.Rhs[i], localTypes, ctorReturnStruct); sk != "" {
							localTypes[ident.Name] = sk
						}
					}
				case *ast.ValueSpec:
					for i, name := range node.Names {
						if i < len(node.Values) {
							if sk := idx.resolveExprConcreteStruct(fi, node.Values[i], localTypes, ctorReturnStruct); sk != "" {
								localTypes[name.Name] = sk
							}
						} else if node.Type != nil {
							if sk := idx.resolveStructKey(fi, goExprTypeName(node.Type)); sk != "" {
								localTypes[name.Name] = sk
							}
						}
					}
				case *ast.CompositeLit:
					parentType := goExprTypeName(node.Type)
					parentKey := idx.resolveStructKey(fi, parentType)
					if parentKey == "" {
						return true
					}
					for _, elt := range node.Elts {
						kv, ok := elt.(*ast.KeyValueExpr)
						if !ok {
							continue
						}
						fieldIdent, ok := kv.Key.(*ast.Ident)
						if !ok {
							continue
						}
						valStruct := idx.resolveExprConcreteStruct(fi, kv.Value, localTypes, ctorReturnStruct)
						if valStruct != "" {
							fk := parentKey + "." + fieldIdent.Name
							idx.WireFieldImpls[fk] = appendUniqueStr(idx.WireFieldImpls[fk], valStruct)
						}
					}
				case *ast.CallExpr:
					ctorKey := idx.resolveCtorFuncKey(fi, node)
					if ctorKey == "" {
						return true
					}
					retStruct := ctorReturnStruct[ctorKey]
					pFields := ctorParamToFields[ctorKey]
					if retStruct == "" || len(pFields) == 0 {
						return true
					}
					for argIdx, argExpr := range node.Args {
						fields := pFields[argIdx]
						if len(fields) == 0 {
							continue
						}
						argStruct := idx.resolveExprConcreteStruct(fi, argExpr, localTypes, ctorReturnStruct)
						if argStruct == "" {
							continue
						}
						for _, fieldName := range fields {
							fk := retStruct + "." + fieldName
							idx.WireFieldImpls[fk] = appendUniqueStr(idx.WireFieldImpls[fk], argStruct)
						}
					}
				}
				return true
			})
		}
	}
}

// extractCtorParamFieldMap 提取构造函数形参位置到返回结构体字段名的映射关系
// 请求体
// fi 所属文件索引
// fn 构造函数 AST 声明
// retStruct 返回的具体结构体全名
// 响应体
// mapping 形参索引到字段名列表的映射
func (idx *goRepoASTIndex) extractCtorParamFieldMap(fi *goFileIndex, fn *ast.FuncDecl, retStruct string) map[int][]string {
	// 1. 扁平化形参顺序并追踪接收返回结构体的局部变量名
	mapping := map[int][]string{}
	if fn.Type.Params == nil || fn.Body == nil {
		return mapping
	}
	paramIdxByName := map[string]int{}
	pIdx := 0
	for _, field := range fn.Type.Params.List {
		if len(field.Names) == 0 {
			pIdx++
			continue
		}
		for _, pn := range field.Names {
			paramIdxByName[pn.Name] = pIdx
			pIdx++
		}
	}
	if len(paramIdxByName) == 0 {
		return mapping
	}

	retVars := map[string]bool{}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.AssignStmt:
			for i, lhs := range node.Lhs {
				if i >= len(node.Rhs) {
					continue
				}
				if ident, ok := lhs.(*ast.Ident); ok {
					rhs := node.Rhs[i]
					if ue, ok := rhs.(*ast.UnaryExpr); ok {
						rhs = ue.X
					}
					if cl, ok := rhs.(*ast.CompositeLit); ok {
						if idx.resolveStructKey(fi, goExprTypeName(cl.Type)) == retStruct {
							retVars[ident.Name] = true
						}
					}
				}
				if sel, ok := lhs.(*ast.SelectorExpr); ok {
					if base, ok := sel.X.(*ast.Ident); ok && retVars[base.Name] {
						rhs := node.Rhs[i]
						if ue, ok := rhs.(*ast.UnaryExpr); ok {
							rhs = ue.X
						}
						if valIdent, ok := rhs.(*ast.Ident); ok {
							if idxPos, exists := paramIdxByName[valIdent.Name]; exists {
								mapping[idxPos] = appendUniqueStr(mapping[idxPos], sel.Sel.Name)
							}
						}
					}
				}
			}
		case *ast.CompositeLit:
			if idx.resolveStructKey(fi, goExprTypeName(node.Type)) != retStruct {
				return true
			}
			for _, elt := range node.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				fieldIdent, ok := kv.Key.(*ast.Ident)
				if !ok {
					continue
				}
				valExpr := kv.Value
				if ue, ok := valExpr.(*ast.UnaryExpr); ok {
					valExpr = ue.X
				}
				if valIdent, ok := valExpr.(*ast.Ident); ok {
					if idxPos, exists := paramIdxByName[valIdent.Name]; exists {
						mapping[idxPos] = appendUniqueStr(mapping[idxPos], fieldIdent.Name)
					}
				}
			}
		}
		return true
	})
	return mapping
}

// detectReturnedStructKey 识别构造函数返回的具体结构体全名（支持字面量、局部变量返回与具名结构体返回值）
// 请求体
// fi 所属文件索引
// fn 函数 AST 声明
// 响应体
// structKey 命中的结构体全名（未命中为空）
func (idx *goRepoASTIndex) detectReturnedStructKey(fi *goFileIndex, fn *ast.FuncDecl) string {
	// 1. 先追踪函数体内字面量赋值给局部变量的类型，再解析 return 语句
	varStructs := map[string]string{}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.AssignStmt:
			for i, lhs := range node.Lhs {
				ident, ok := lhs.(*ast.Ident)
				if !ok || i >= len(node.Rhs) {
					continue
				}
				rhs := node.Rhs[i]
				if ue, ok := rhs.(*ast.UnaryExpr); ok {
					rhs = ue.X
				}
				if cl, ok := rhs.(*ast.CompositeLit); ok {
					if sk := idx.resolveStructKey(fi, goExprTypeName(cl.Type)); sk != "" {
						varStructs[ident.Name] = sk
					}
				}
			}
		case *ast.ValueSpec:
			for i, name := range node.Names {
				if i < len(node.Values) {
					rhs := node.Values[i]
					if ue, ok := rhs.(*ast.UnaryExpr); ok {
						rhs = ue.X
					}
					if cl, ok := rhs.(*ast.CompositeLit); ok {
						if sk := idx.resolveStructKey(fi, goExprTypeName(cl.Type)); sk != "" {
							varStructs[name.Name] = sk
						}
					}
				} else if node.Type != nil {
					if sk := idx.resolveStructKey(fi, goExprTypeName(node.Type)); sk != "" {
						varStructs[name.Name] = sk
					}
				}
			}
		}
		return true
	})

	var found string
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if found != "" {
			return false
		}
		ret, ok := n.(*ast.ReturnStmt)
		if !ok || len(ret.Results) == 0 {
			return true
		}
		expr := ret.Results[0]
		if ue, ok := expr.(*ast.UnaryExpr); ok {
			expr = ue.X
		}
		switch e := expr.(type) {
		case *ast.CompositeLit:
			found = idx.resolveStructKey(fi, goExprTypeName(e.Type))
		case *ast.Ident:
			if sk := varStructs[e.Name]; sk != "" {
				found = sk
			}
		}
		return true
	})
	if found != "" {
		return found
	}

	// 2. 兜底使用函数签名声明的具体结构体返回值类型
	if fn.Type.Results != nil && len(fn.Type.Results.List) > 0 {
		return idx.resolveStructKey(fi, goExprTypeName(fn.Type.Results.List[0].Type))
	}
	return ""
}

// resolveCtorFuncKey 解析调用表达式对应的仓内顶层构造函数全局键
// 请求体
// fi 所属文件索引
// call 调用表达式 AST 节点
// 响应体
// ctorKey 命中的构造函数全局键（未命中为空）
func (idx *goRepoASTIndex) resolveCtorFuncKey(fi *goFileIndex, call *ast.CallExpr) string {
	// 1. 支持同包函数与跨包 pkgAlias.NewXxx 调用
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		k := goFuncKey(fi.PkgDir, "", fun.Name)
		if _, ok := idx.Funcs[k]; ok {
			return k
		}
	case *ast.SelectorExpr:
		xIdent, ok := fun.X.(*ast.Ident)
		if !ok {
			return ""
		}
		if targetDir := idx.resolveImportDir(fi, xIdent.Name); targetDir != "" {
			k := goFuncKey(targetDir, "", fun.Sel.Name)
			if _, exists := idx.Funcs[k]; exists {
				return k
			}
		}
		var matches []string
		for k, meta := range idx.FuncMeta {
			if meta.ReceiverType == "" && meta.PackageName == xIdent.Name && meta.ShortName == fun.Sel.Name {
				matches = append(matches, k)
			}
		}
		if len(matches) == 1 {
			return matches[0]
		}
	}
	return ""
}

// resolveExprConcreteStruct 推导表达式对应的具体结构体全名（用于 wire 依赖注入消歧）
// 请求体
// fi 所属文件索引
// expr 表达式节点
// localTypes 当前函数局部变量到具体结构体全名的映射
// ctorReturnStruct 已知构造函数到返回结构体全名的映射
// 响应体
// structKey 具体结构体全名（无法确定为空）
func (idx *goRepoASTIndex) resolveExprConcreteStruct(
	fi *goFileIndex,
	expr ast.Expr,
	localTypes map[string]string,
	ctorReturnStruct map[string]string,
) string {
	// 1. 依次处理取址字面量、局部变量与构造函数调用表达式
	if ue, ok := expr.(*ast.UnaryExpr); ok {
		expr = ue.X
	}
	switch e := expr.(type) {
	case *ast.CompositeLit:
		return idx.resolveStructKey(fi, goExprTypeName(e.Type))
	case *ast.Ident:
		return localTypes[e.Name]
	case *ast.CallExpr:
		if ctorKey := idx.resolveCtorFuncKey(fi, e); ctorKey != "" {
			if sk, ok := ctorReturnStruct[ctorKey]; ok {
				return sk
			}
		}
		if sel, ok := e.Fun.(*ast.SelectorExpr); ok {
			if xIdent, ok := sel.X.(*ast.Ident); ok {
				if sk, ok := ctorReturnStruct[xIdent.Name+"."+sel.Sel.Name]; ok {
					return sk
				}
			}
		}
	}
	return ""
}

// callPropagatesFuncCtx 判断调用是否透传了当前函数的 context.Context 形参或派生上下文变量（含链式接收者，不含嵌套 FuncLit）
// 请求体
// call 调用表达式 AST 节点
// wctx 遍历上下文指针
// 响应体
// ok 透传上下文返回 true
func (idx *goRepoASTIndex) callPropagatesFuncCtx(call *ast.CallExpr, wctx *goWalkContext) bool {
	// 1. 若调用显式构造独立根上下文或当前函数无上下文变量则直接返回 false
	if callUsesBackgroundCtx(call) || len(wctx.CtxParamVars) == 0 {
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
		if id, ok := n.(*ast.Ident); ok && wctx.CtxParamVars[id.Name] {
			found = true
			return false
		}
		return true
	})
	return found
}

// callPassesOuterNonTxCtx 判断调用是否在事务闭包内误传了被屏蔽的外层非事务上下文变量
// 请求体
// call 调用表达式 AST 节点
// wctx 遍历上下文指针
// 响应体
// ok 命中外层非事务 ctx 返回 true
func (idx *goRepoASTIndex) callPassesOuterNonTxCtx(call *ast.CallExpr, wctx *goWalkContext) bool {
	// 1. 仅在存在被隔离的外层上下文集合时检查调用自身（不进入嵌套 FuncLit）
	if len(wctx.OuterNonTxCtxVars) == 0 {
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
		if id, ok := n.(*ast.Ident); ok && wctx.OuterNonTxCtxVars[id.Name] {
			found = true
			return false
		}
		return true
	})
	return found
}

// isGoTxHandleTypeName 判断类型名是否属于事务句柄、数据库连接或仓储会话载体（排除领域实体与标量）
// 请求体
// typeExpr 规范类型名或原始类型表达式
// 响应体
// ok 属于事务/会话载体类型返回 true
func isGoTxHandleTypeName(typeExpr string) bool {
	// 1. 剥离包名与指针前缀后匹配事务/数据库/仓储载体后缀
	base := strings.ToLower(strings.TrimSpace(baseTypeName(typeExpr)))
	if base == "" {
		return false
	}
	for _, suf := range []string{"tx", "db", "conn", "querier", "queries", "repo", "repository", "store", "dao", "session", "executor", "txmanager"} {
		if base == suf || strings.HasSuffix(base, suf) {
			return true
		}
	}
	return false
}

// isGoTxCarrierCall 判断调用返回值是否属于可延续事务的句柄/链式仓储而非领域实体
// 请求体
// selName 调用方法短名
// varType 推导出的左侧变量类型
// call 调用表达式 AST 节点
// wctx 遍历上下文指针
// 响应体
// ok 可延续事务载体返回 true
func (idx *goRepoASTIndex) isGoTxCarrierCall(selName, varType string, call *ast.CallExpr, wctx *goWalkContext) bool {
	// 1. 识别常见 ORM/仓储事务链式方法或明确的事务载体返回类型
	switch selName {
	case "WithTx", "Tx", "WithContext", "Session", "Debug", "Table", "Model", "Clauses", "Scopes", "Unscoped", "Preload", "Joins", "Select", "Where", "Omit":
		return true
	}
	return isGoTxHandleTypeName(varType)
}

// callUsesNonCtxTxHandle 判断调用是否显式使用了非 context 类型的活跃事务句柄（如 *sql.Tx / *gorm.DB / txRepo）
// 请求体
// call 调用表达式 AST 节点
// wctx 遍历上下文指针
// 响应体
// ok 使用了非 context 事务句柄返回 true
func (idx *goRepoASTIndex) callUsesNonCtxTxHandle(call *ast.CallExpr, wctx *goWalkContext) bool {
	// 1. 检查调用自身（不越过嵌套 FuncLit）是否引用了非 Context 类型的活跃事务变量
	if wctx.ActiveTxVar == "" && len(wctx.ActiveTxVars) == 0 {
		return false
	}
	isCtxVar := func(name string) bool {
		if wctx.CtxParamVars[name] {
			return true
		}
		vt := wctx.LocalVars[name]
		return vt == "context.Context" || strings.HasSuffix(vt, ".Context")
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
			isActive := (wctx.ActiveTxVar != "" && id.Name == wctx.ActiveTxVar) || wctx.ActiveTxVars[id.Name]
			if isActive && !isCtxVar(id.Name) {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

// inferGoCallResultTypes 按位置推导仓内函数或方法调用的全部规范返回类型列表（支持多返回值解构）
// 请求体
// call 调用表达式 AST 节点
// wctx 遍历上下文指针
// 响应体
// types 与调用返回位置一一对应的规范类型切片
func (idx *goRepoASTIndex) inferGoCallResultTypes(call *ast.CallExpr, wctx *goWalkContext) []string {
	// 1. 定位被调函数或构造函数 AST 声明并展开其 Results 列表
	var calleeFn *ast.FuncDecl
	var calleeFi *goFileIndex
	if resolvedKey, _, _, _, _ := idx.resolveGoCallTarget(call, wctx); resolvedKey != "" {
		calleeFn = idx.Funcs[resolvedKey]
		calleeFi = idx.FuncFiles[resolvedKey]
	} else if ctorKey := idx.resolveCtorFuncKey(wctx.Fi, call); ctorKey != "" {
		calleeFn = idx.Funcs[ctorKey]
		calleeFi = idx.FuncFiles[ctorKey]
	}
	if calleeFn == nil || calleeFn.Type == nil || calleeFn.Type.Results == nil {
		return nil
	}
	var out []string
	for _, res := range calleeFn.Type.Results.List {
		tStr := goExprTypeName(res.Type)
		canon := tStr
		if tStr != "" && tStr != "error" {
			canon = idx.canonicalizeTypeExpr(calleeFi, tStr)
		}
		n := len(res.Names)
		if n == 0 {
			n = 1
		}
		for j := 0; j < n; j++ {
			out = append(out, canon)
		}
	}
	return out
}

// walkSyncFuncLit 在保留外层词法事务上下文的前提下遍历同步高阶回调闭包（如 retry.Do）
// 请求体
// fl 回调闭包字面量 AST 节点
// outerCall 包裹该闭包的外层调用（可为 nil）
// wctx 当前遍历上下文指针
// 响应体
// 无
func (idx *goRepoASTIndex) walkSyncFuncLit(fl *ast.FuncLit, outerCall *ast.CallExpr, wctx *goWalkContext) {
	// 1. 复制作用域映射，若回调自带 .Context 形参且外层调用透传了上下文则纳入 CtxParamVars
	if fl == nil || fl.Body == nil {
		return
	}
	sub := *wctx
	sub.LocalVars = cloneStringMap(wctx.LocalVars)
	sub.CtxParamVars = cloneBoolSet(wctx.CtxParamVars)
	sub.ActiveTxVars = cloneBoolSet(wctx.ActiveTxVars)
	sub.OuterNonTxCtxVars = cloneBoolSet(wctx.OuterNonTxCtxVars)
	outerPropagates := outerCall != nil && (idx.callUsesActiveTx(outerCall, wctx) || idx.callPropagatesFuncCtx(outerCall, wctx))
	if fl.Type != nil && fl.Type.Params != nil {
		for _, p := range fl.Type.Params.List {
			pType := goExprTypeName(p.Type)
			isCtx := pType == "context.Context" || strings.HasSuffix(pType, ".Context")
			for _, pn := range p.Names {
				sub.LocalVars[pn.Name] = pType
				if isCtx && outerPropagates {
					sub.CtxParamVars[pn.Name] = true
				}
			}
		}
	}
	idx.walkGoStmtList(fl.Body.List, &sub)
}

// firstNonErrorResultType 提取函数签名中的首个非 error 返回类型表达式
// 请求体
// ft 函数类型 AST 节点
// 响应体
// typeStr 首个业务返回类型名（无业务返回值返回空串）
func firstNonErrorResultType(ft *ast.FuncType) string {
	// 1. 遍历 Results 跳过 error 返回值
	if ft == nil || ft.Results == nil {
		return ""
	}
	for _, res := range ft.Results.List {
		tStr := goExprTypeName(res.Type)
		if tStr != "" && tStr != "error" {
			return tStr
		}
	}
	return ""
}

// canonicalizeTypeExpr 将文件内类型表达式解析为跨包唯一结构体键或接口键
// 请求体
// fi 类型表达式所在文件索引
// typeExpr 原始类型字符串
// 响应体
// canonical 规范跨包类型键或原始类型字符串
func (idx *goRepoASTIndex) canonicalizeTypeExpr(fi *goFileIndex, typeExpr string) string {
	// 1. 优先解析为全局结构体键或接口键，消除跨包导入别名差异
	if sk := idx.resolveStructKey(fi, typeExpr); sk != "" {
		return sk
	}
	if ik := idx.resolveInterfaceKey(fi, typeExpr); ik != "" {
		return ik
	}
	return typeExpr
}

// inferGoAssignedExprType 推导 := 或 = 赋值右侧表达式对应的规范类型（支持字面量、断言、字段链与仓内函数/接口返回类型）
// 请求体
// expr 赋值右侧表达式节点
// wctx 遍历上下文指针
// 响应体
// typeStr 推导出的规范类型字符串（无法推导返回空串）
func (idx *goRepoASTIndex) inferGoAssignedExprType(expr ast.Expr, wctx *goWalkContext) string {
	// 1. 依次处理取址字面量、标识符、类型断言、字段选择器与仓内函数/方法调用
	if expr == nil {
		return ""
	}
	if ue, ok := expr.(*ast.UnaryExpr); ok {
		expr = ue.X
	}
	switch e := expr.(type) {
	case *ast.CompositeLit:
		return idx.canonicalizeTypeExpr(wctx.Fi, goExprTypeName(e.Type))
	case *ast.Ident:
		return wctx.LocalVars[e.Name]
	case *ast.TypeAssertExpr:
		if e.Type != nil {
			return idx.canonicalizeTypeExpr(wctx.Fi, goExprTypeName(e.Type))
		}
	case *ast.SelectorExpr:
		if baseIdent, ok := e.X.(*ast.Ident); ok && baseIdent.Name == wctx.RecvVar && wctx.RecvStructKey != "" {
			if st := idx.Structs[wctx.RecvStructKey]; st != nil {
				if ft := st.Fields[e.Sel.Name]; ft != "" {
					return idx.canonicalizeTypeExpr(idx.structFileIndex(wctx.RecvStructKey, wctx.Fi), ft)
				}
			}
		}
	case *ast.CallExpr:
		callFun := goShortExpr(e.Fun)
		if strings.HasPrefix(callFun, "context.With") || strings.HasPrefix(callFun, "context.Background") || strings.HasPrefix(callFun, "context.TO"+"DO") {
			return "context.Context"
		}
		if resolvedKey, _, _, _, _ := idx.resolveGoCallTarget(e, wctx); resolvedKey != "" {
			if calleeFn := idx.Funcs[resolvedKey]; calleeFn != nil {
				calleeFi := idx.FuncFiles[resolvedKey]
				if retType := firstNonErrorResultType(calleeFn.Type); retType != "" {
					return idx.canonicalizeTypeExpr(calleeFi, retType)
				}
			}
		}
		if ctorKey := idx.resolveCtorFuncKey(wctx.Fi, e); ctorKey != "" {
			if calleeFn := idx.Funcs[ctorKey]; calleeFn != nil {
				calleeFi := idx.FuncFiles[ctorKey]
				if retType := firstNonErrorResultType(calleeFn.Type); retType != "" {
					return idx.canonicalizeTypeExpr(calleeFi, retType)
				}
			}
		}
		if sel, ok := e.Fun.(*ast.SelectorExpr); ok {
			if ifaceRet := idx.resolveInterfaceMethodReturnType(sel, wctx); ifaceRet != "" {
				return ifaceRet
			}
		}
	}
	return ""
}

// resolveInterfaceMethodReturnType 从多实现接口字段调用中提取接口声明的首个非 error 返回类型
// 请求体
// sel 方法调用选择器表达式
// wctx 遍历上下文指针
// 响应体
// typeStr 规范返回类型键（未命中为空）
func (idx *goRepoASTIndex) resolveInterfaceMethodReturnType(sel *ast.SelectorExpr, wctx *goWalkContext) string {
	// 1. 识别接收者变量或结构体字段声明的接口定义，并查询 MethodReturnTypes
	methodName := sel.Sel.Name
	checkIface := func(fi *goFileIndex, typeExpr string) string {
		ifaceKey := idx.resolveInterfaceKey(fi, typeExpr)
		if ifaceKey == "" {
			return ""
		}
		iface := idx.Interfaces[ifaceKey]
		if iface == nil {
			return ""
		}
		retType := iface.MethodReturnTypes[methodName]
		if retType == "" {
			return ""
		}
		for _, f := range idx.Files {
			if f.PkgDir == iface.PkgDir {
				return idx.canonicalizeTypeExpr(f, retType)
			}
		}
		return idx.canonicalizeTypeExpr(fi, retType)
	}
	switch x := sel.X.(type) {
	case *ast.Ident:
		if vt := wctx.LocalVars[x.Name]; vt != "" {
			return checkIface(wctx.Fi, vt)
		}
	case *ast.SelectorExpr:
		if baseIdent, ok := x.X.(*ast.Ident); ok && baseIdent.Name == wctx.RecvVar && wctx.RecvStructKey != "" {
			if st := idx.Structs[wctx.RecvStructKey]; st != nil {
				if ft := st.Fields[x.Sel.Name]; ft != "" {
					return checkIface(idx.structFileIndex(wctx.RecvStructKey, wctx.Fi), ft)
				}
			}
		}
	}
	return ""
}

// cloneBoolSet 深拷贝布尔集合映射以隔离闭包或分支作用域
// 请求体
// src 原始布尔集合
// 响应体
// dst 拷贝后的新集合
func cloneBoolSet(src map[string]bool) map[string]bool {
	// 1. 分配新映射并复制全部条目
	dst := make(map[string]bool, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

// cloneStringMap 深拷贝字符串映射以隔离闭包作用域
// 请求体
// src 原始字符串映射
// 响应体
// dst 拷贝后的新映射
func cloneStringMap(src map[string]string) map[string]string {
	// 1. 分配新映射并复制全部键值
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

// structFileIndex 返回结构体定义所在的文件索引，便于跨包字段链准确解析导入别名
// 请求体
// structKey 结构体全名
// fallback 兜底文件索引指针
// 响应体
// fi 结构体所属文件索引指针
func (idx *goRepoASTIndex) structFileIndex(structKey string, fallback *goFileIndex) *goFileIndex {
	// 1. 优先返回结构体定义文件，缺失时退回调用侧文件
	if fi := idx.StructFiles[structKey]; fi != nil {
		return fi
	}
	return fallback
}

// resolveIntermediateStruct 解析多级选择器链路中单个中间字段的具体结构体全名或未消解接口歧义
// 请求体
// fi 当前结构体所在文件索引
// parentStructKey 父结构体全名（局部变量起始时为空）
// fieldName 字段名（局部变量起始时为空）
// typeExpr 字段或变量类型字符串
// 响应体
// structKey 唯一解析出的具体结构体全名
// unresolvedReason 多实现接口无法消歧原因
// candidates 多实现候选结构体名列表
// isExternalRPC 是否属于外部网关/客户端类型
func (idx *goRepoASTIndex) resolveIntermediateStruct(
	fi *goFileIndex,
	parentStructKey, fieldName, typeExpr string,
) (structKey, unresolvedReason string, candidates []string, isExternalRPC bool) {
	// 1. 优先匹配字段级 wire 精确绑定与具体结构体声明
	if parentStructKey != "" && fieldName != "" {
		if wired := idx.WireFieldImpls[parentStructKey+"."+fieldName]; len(wired) == 1 {
			return wired[0], "", nil, false
		}
	}
	if sk := idx.resolveStructKey(fi, typeExpr); sk != "" {
		return sk, "", nil, false
	}
	// 2. 若中间段是接口类型，按 wire 绑定与全仓实现唯一性消歧
	if ifaceKey := idx.resolveInterfaceKey(fi, typeExpr); ifaceKey != "" {
		if wired := idx.WireIfaceImpls[ifaceKey]; len(wired) == 1 {
			return wired[0], "", nil, false
		}
		iface := idx.Interfaces[ifaceKey]
		var implKeys []string
		for sk, st := range idx.Structs {
			if structSatisfiesInterface(st, iface) {
				implKeys = append(implKeys, sk)
			}
		}
		sort.Strings(implKeys)
		if len(implKeys) == 1 {
			return implKeys[0], "", nil, false
		}
		if len(implKeys) >= 2 {
			var syms []string
			for _, sk := range implKeys {
				syms = append(syms, idx.Structs[sk].Name)
			}
			sort.Strings(syms)
			return "", fmt.Sprintf("intermediate interface %s on selector chain has %d concrete implementations without single static wire binding", typeExpr, len(implKeys)), syms, false
		}
		if isExternalGatewayHint(strings.ToLower(typeExpr + "." + fieldName)) {
			return "", "", nil, true
		}
		return "", fmt.Sprintf("intermediate interface %s on selector chain has no in-repo implementation", typeExpr), nil, false
	}
	if isExternalGatewayHint(strings.ToLower(typeExpr + "." + fieldName)) {
		return "", "", nil, true
	}
	return "", "", nil, false
}

// resolveSelectorChainMethod 解析任意深度字段选择器链（如 s.repos.Order.UpdateCAS 或 s.gateways.Notify.Send）
// 请求体
// sel 顶层方法调用选择器表达式
// wctx 遍历上下文指针
// 响应体
// targetKey 唯一解析出的目标函数键
// edgeKind 边类型
// unresolvedReason 无法唯一消歧原因
// candidates 多实现候选符号列表
// isExternalRPC 是否属于外部 RPC/网关调用
func (idx *goRepoASTIndex) resolveSelectorChainMethod(
	sel *ast.SelectorExpr,
	wctx *goWalkContext,
) (targetKey, edgeKind, unresolvedReason string, candidates []string, isExternalRPC bool) {
	// 1. 将嵌套选择器链展开为 [rootIdent, seg0, seg1, ..., lastSeg] + methodName
	methodName := sel.Sel.Name
	var revChain []string
	cur := sel.X
	for {
		sub, ok := cur.(*ast.SelectorExpr)
		if !ok {
			break
		}
		revChain = append(revChain, sub.Sel.Name)
		cur = sub.X
	}
	rootIdent, ok := cur.(*ast.Ident)
	if !ok || len(revChain) == 0 {
		return "", "", "", nil, false
	}
	chain := make([]string, len(revChain))
	for i := range revChain {
		chain[i] = revChain[len(revChain)-1-i]
	}

	// 2. 确定起始根结构体与对应文件上下文（支持接收者或局部变量）
	curStructKey := ""
	curFi := wctx.Fi
	if rootIdent.Name == wctx.RecvVar && wctx.RecvStructKey != "" {
		curStructKey = wctx.RecvStructKey
		curFi = idx.structFileIndex(curStructKey, wctx.Fi)
	} else if varType := wctx.LocalVars[rootIdent.Name]; varType != "" {
		sk, unres, cands, extRPC := idx.resolveIntermediateStruct(wctx.Fi, "", rootIdent.Name, varType)
		if extRPC || unres != "" {
			return "", "", unres, cands, extRPC
		}
		if sk == "" {
			return "", "", "", nil, false
		}
		curStructKey = sk
		curFi = idx.structFileIndex(curStructKey, wctx.Fi)
	} else {
		return "", "", "", nil, false
	}

	// 3. 沿中间字段链逐级推进结构体上下文，遇多实现接口歧义立即上报 UNRESOLVED_DYNAMIC_EDGE
	for i := 0; i < len(chain)-1; i++ {
		seg := chain[i]
		st := idx.Structs[curStructKey]
		if st == nil {
			return "", "", "", nil, false
		}
		fieldType, exists := st.Fields[seg]
		if !exists {
			return "", "", "", nil, false
		}
		nextStruct, unres, cands, extRPC := idx.resolveIntermediateStruct(curFi, curStructKey, seg, fieldType)
		if extRPC || unres != "" {
			return "", "", unres, cands, extRPC
		}
		if nextStruct == "" {
			return "", "", "", nil, false
		}
		curStructKey = nextStruct
		curFi = idx.structFileIndex(curStructKey, curFi)
	}

	// 4. 在末级字段上解析目标方法（优先字段 wire 绑定，其次接口实现唯一性）
	lastSeg := chain[len(chain)-1]
	st := idx.Structs[curStructKey]
	if st == nil {
		return "", "", "", nil, false
	}
	lastType, exists := st.Fields[lastSeg]
	if !exists {
		return "", "", "", nil, false
	}
	return idx.resolveTypeMethod(curFi, curStructKey, lastSeg, lastType, methodName)
}
