package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// exprTokKind 表示形式化不变量安全表达式的词法记号闭合枚举
type exprTokKind int

const (
	tokEOF exprTokKind = iota
	tokIdent
	tokInt
	tokFloat
	tokString
	tokLParen
	tokRParen
	tokLBrack
	tokRBrack
	tokLBrace
	tokRBrace
	tokComma
	tokPlus
	tokMinus
	tokStar
	tokSlash
	tokFloorDiv
	tokPercent
	tokEq
	tokNotEq
	tokLt
	tokLtE
	tokGt
	tokGtE
	tokAnd
	tokOr
	tokNot
	tokIn
)

// exprToken 描述单个词法记号及其文本载荷
type exprToken struct {
	// Kind 记号类别
	Kind exprTokKind
	// Text 原始文本或去引号后的字符串载荷
	Text string
}

// evalVal 描述带观测已知标记的强类型求值结果（避免未采样字段引发误报）
type evalVal struct {
	// Known 当前子表达式是否基于已观测字段得出确定值
	Known bool
	// Val 强类型 FactValue 载荷
	Val FactValue
}

// exprParser 描述不变量表达式的递归下降解析与求值器状态
type exprParser struct {
	// Tokens 词法记号切片
	Tokens []exprToken
	// Pos 当前记号下标
	Pos int
	// Env 已观测变量与实体状态环境映射
	Env map[string]FactValue
	// Err 语法或类型求值错误
	Err error
}

// buildTraceEvalEnv 基于模型绑定与观测状态构建供 expr 不变量求值使用的强类型环境变量表
// 请求体
// model 业务闭环模型指针
// primaryEnt 当前主实体名
// afterSt 主实体动作后状态
// afterMap 动作后完整观测键值对
// 响应体
// env 归一化后的强类型求值环境映射
func buildTraceEvalEnv(model *closureModelYAML, primaryEnt, afterSt string, afterMap FactMap) map[string]FactValue {
	// 1. 写入全部直接观测键与大小写别名，并按 code_bindings 将 table_col / table.col 映射到变量短名
	env := map[string]FactValue{}
	for k, fv := range afterMap {
		trimK := strings.TrimSpace(k)
		if trimK == "" {
			continue
		}
		env[trimK] = fv
		lowK := strings.ToLower(trimK)
		if _, exists := env[lowK]; !exists {
			env[lowK] = fv
		}
	}
	if model != nil {
		for _, eb := range model.CodeBindings.Entities {
			tbl := strings.TrimSpace(eb.Table)
			if tbl == "" {
				continue
			}
			for _, col := range append(append([]string{}, eb.AmountColumns...), eb.VersionColumns...) {
				col = strings.TrimSpace(col)
				if col == "" {
					continue
				}
				if _, exists := env[col]; exists {
					continue
				}
				for _, cand := range []string{tbl + "_" + col, tbl + "." + col, strings.ToLower(tbl + "_" + col)} {
					if fv, ok := env[cand]; ok {
						env[col] = fv
						break
					}
				}
			}
		}
		// 2. 为模型中每个已观测实体绑定当前状态字符串（未创建态统一映射为 FactNull）
		for en := range model.Entities {
			obs := extractObservedEntityState(en, model, afterMap, "")
			if en == primaryEnt && obs == "" {
				obs = afterSt
			}
			if obs == "" {
				continue
			}
			if isUncreatedStateToken(obs) {
				env[en] = FactNull()
			} else {
				env[en] = FactString(obs)
			}
		}
	}
	return env
}

// evalClosureInvariantExpr 对 .closure.yaml 中声明的 expr 算术/逻辑不变量在观测环境上执行三值安全求值
// 请求体
// expr 不变量表达式文本
// env 已观测变量与实体状态映射
// 响应体
// violated 确定求值为假返回 true，真或因字段未采样未知返回 false
// detail 违例说明文本
func evalClosureInvariantExpr(expr string, env map[string]FactValue) (bool, string) {
	// 1. 词法切分并执行递归下降求值，仅在得出确定 false 时判为违例
	toks, err := lexClosureExpr(expr)
	if err != nil {
		return false, ""
	}
	p := &exprParser{Tokens: toks, Env: env}
	res := p.parseOr()
	if p.Err != nil || p.peek().Kind != tokEOF {
		return false, ""
	}
	if !res.Known {
		return false, ""
	}
	if !evalValTruthy(res.Val) {
		return true, fmt.Sprintf("expr=%q 在当前观测状态上求值为假", expr)
	}
	return false, ""
}

// lexClosureExpr 将布尔/算术/集合不变量表达式切分为词法记号序列
// 请求体
// src 原始表达式文本
// 响应体
// tokens 词法记号切片（末尾含 tokEOF）
// err 词法非法错误
func lexClosureExpr(src string) ([]exprToken, error) {
	// 1. 顺序扫描空白、字符串字面量、数值、运算符与关键字
	var out []exprToken
	i := 0
	n := len(src)
	for i < n {
		ch := src[i]
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			i++
			continue
		}
		if ch == '\'' || ch == '"' {
			quote := ch
			i++
			var sb strings.Builder
			closed := false
			for i < n {
				c := src[i]
				if c == '\\' && i+1 < n {
					i++
					sb.WriteByte(src[i])
					i++
					continue
				}
				i++
				if c == quote {
					closed = true
					break
				}
				sb.WriteByte(c)
			}
			if !closed {
				return nil, fmt.Errorf("unterminated string literal")
			}
			out = append(out, exprToken{Kind: tokString, Text: sb.String()})
			continue
		}
		if ch >= '0' && ch <= '9' {
			start := i
			hasDot := false
			for i < n && ((src[i] >= '0' && src[i] <= '9') || (src[i] == '.' && !hasDot)) {
				if src[i] == '.' {
					hasDot = true
				}
				i++
			}
			kind := tokInt
			if hasDot {
				kind = tokFloat
			}
			out = append(out, exprToken{Kind: kind, Text: src[start:i]})
			continue
		}
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_' {
			start := i
			for i < n && ((src[i] >= 'a' && src[i] <= 'z') || (src[i] >= 'A' && src[i] <= 'Z') || (src[i] >= '0' && src[i] <= '9') || src[i] == '_') {
				i++
			}
			word := src[start:i]
			switch word {
			case "and":
				out = append(out, exprToken{Kind: tokAnd, Text: word})
			case "or":
				out = append(out, exprToken{Kind: tokOr, Text: word})
			case "not":
				out = append(out, exprToken{Kind: tokNot, Text: word})
			case "in":
				out = append(out, exprToken{Kind: tokIn, Text: word})
			default:
				out = append(out, exprToken{Kind: tokIdent, Text: word})
			}
			continue
		}
		if i+1 < n {
			two := src[i : i+2]
			switch two {
			case "==":
				out = append(out, exprToken{Kind: tokEq, Text: two})
				i += 2
				continue
			case "!=":
				out = append(out, exprToken{Kind: tokNotEq, Text: two})
				i += 2
				continue
			case "<=":
				out = append(out, exprToken{Kind: tokLtE, Text: two})
				i += 2
				continue
			case ">=":
				out = append(out, exprToken{Kind: tokGtE, Text: two})
				i += 2
				continue
			case "&&":
				out = append(out, exprToken{Kind: tokAnd, Text: two})
				i += 2
				continue
			case "||":
				out = append(out, exprToken{Kind: tokOr, Text: two})
				i += 2
				continue
			case "//":
				out = append(out, exprToken{Kind: tokFloorDiv, Text: two})
				i += 2
				continue
			}
		}
		switch ch {
		case '(':
			out = append(out, exprToken{Kind: tokLParen, Text: "("})
		case ')':
			out = append(out, exprToken{Kind: tokRParen, Text: ")"})
		case '[':
			out = append(out, exprToken{Kind: tokLBrack, Text: "["})
		case ']':
			out = append(out, exprToken{Kind: tokRBrack, Text: "]"})
		case '{':
			out = append(out, exprToken{Kind: tokLBrace, Text: "{"})
		case '}':
			out = append(out, exprToken{Kind: tokRBrace, Text: "}"})
		case ',':
			out = append(out, exprToken{Kind: tokComma, Text: ","})
		case '+':
			out = append(out, exprToken{Kind: tokPlus, Text: "+"})
		case '-':
			out = append(out, exprToken{Kind: tokMinus, Text: "-"})
		case '*':
			out = append(out, exprToken{Kind: tokStar, Text: "*"})
		case '/':
			out = append(out, exprToken{Kind: tokSlash, Text: "/"})
		case '%':
			out = append(out, exprToken{Kind: tokPercent, Text: "%"})
		case '<':
			out = append(out, exprToken{Kind: tokLt, Text: "<"})
		case '>':
			out = append(out, exprToken{Kind: tokGt, Text: ">"})
		case '!':
			out = append(out, exprToken{Kind: tokNot, Text: "!"})
		default:
			return nil, fmt.Errorf("unexpected char %q", ch)
		}
		i++
	}
	out = append(out, exprToken{Kind: tokEOF})
	return out, nil
}

// peek 返回当前未消费的词法记号
// 请求体
// 无
// 响应体
// tok 当前词法记号
func (p *exprParser) peek() exprToken {
	// 1. 越界时统一返回 tokEOF
	if p.Pos >= len(p.Tokens) {
		return exprToken{Kind: tokEOF}
	}
	return p.Tokens[p.Pos]
}

// next 消费并返回当前词法记号
// 请求体
// 无
// 响应体
// tok 被消费的词法记号
func (p *exprParser) next() exprToken {
	// 1. 读取当前记号并前移指针
	t := p.peek()
	if p.Pos < len(p.Tokens) {
		p.Pos++
	}
	return t
}

// parseOr 按 Kleene 三值逻辑解析并求值 or/|| 表达式
// 请求体
// 无
// 响应体
// val 三值逻辑求值结果
func (p *exprParser) parseOr() evalVal {
	// 1. 任意一侧确定为 true 即短路为 true，双侧确定为 false 才为 false
	left := p.parseAnd()
	for p.Err == nil && p.peek().Kind == tokOr {
		p.next()
		right := p.parseAnd()
		if (left.Known && evalValTruthy(left.Val)) || (right.Known && evalValTruthy(right.Val)) {
			left = evalVal{Known: true, Val: FactBool(true)}
		} else if left.Known && right.Known {
			left = evalVal{Known: true, Val: FactBool(false)}
		} else {
			left = evalVal{Known: false}
		}
	}
	return left
}

// parseAnd 按 Kleene 三值逻辑解析并求值 and/&& 表达式
// 请求体
// 无
// 响应体
// val 三值逻辑求值结果
func (p *exprParser) parseAnd() evalVal {
	// 1. 任意一侧确定为 false 即短路为 false，双侧确定为 true 才为 true
	left := p.parseNot()
	for p.Err == nil && p.peek().Kind == tokAnd {
		p.next()
		right := p.parseNot()
		if (left.Known && !evalValTruthy(left.Val)) || (right.Known && !evalValTruthy(right.Val)) {
			left = evalVal{Known: true, Val: FactBool(false)}
		} else if left.Known && right.Known {
			left = evalVal{Known: true, Val: FactBool(true)}
		} else {
			left = evalVal{Known: false}
		}
	}
	return left
}

// parseNot 解析并求值前缀 not/! 逻辑取反表达式
// 请求体
// 无
// 响应体
// val 取反后的三值结果
func (p *exprParser) parseNot() evalVal {
	// 1. 递归消费前缀取反，未知值取反仍为未知
	if p.peek().Kind == tokNot {
		p.next()
		sub := p.parseNot()
		if !sub.Known {
			return evalVal{Known: false}
		}
		return evalVal{Known: true, Val: FactBool(!evalValTruthy(sub.Val))}
	}
	return p.parseCompare()
}

// parseCompare 解析并求值比较运算与 in / not in 成员测试（支持链式比较）
// 请求体
// 无
// 响应体
// val 比较求值结果
func (p *exprParser) parseCompare() evalVal {
	// 1. 解析左操作数并循环处理比较或成员运算符
	left := p.parseAddSub()
	var chainKnown bool
	chainSet := false
	chainOK := true
	for p.Err == nil {
		k := p.peek().Kind
		isNotIn := k == tokNot && p.Pos+1 < len(p.Tokens) && p.Tokens[p.Pos+1].Kind == tokIn
		if !isCompareTok(k) && !isNotIn {
			break
		}
		op := k
		if isNotIn {
			p.next()
			p.next()
		} else {
			p.next()
		}
		right := p.parseAddSub()
		if !chainSet {
			chainSet = true
			chainKnown = true
		}
		if !left.Known || !right.Known {
			chainKnown = false
		} else {
			ok, valid := evalCompareOp(op, isNotIn, left.Val, right.Val)
			if !valid {
				chainKnown = false
			} else if !ok {
				chainOK = false
			}
		}
		left = right
	}
	if !chainSet {
		return left
	}
	if !chainOK {
		return evalVal{Known: true, Val: FactBool(false)}
	}
	if !chainKnown {
		return evalVal{Known: false}
	}
	return evalVal{Known: true, Val: FactBool(true)}
}

// parseAddSub 解析并求值加减算术表达式
// 请求体
// 无
// 响应体
// val 算术求值结果
func (p *exprParser) parseAddSub() evalVal {
	// 1. 左结合消费 + 与 -
	left := p.parseMulDiv()
	for p.Err == nil && (p.peek().Kind == tokPlus || p.peek().Kind == tokMinus) {
		op := p.next().Kind
		right := p.parseMulDiv()
		left = evalArithBinOp(op, left, right)
	}
	return left
}

// parseMulDiv 解析并求值乘除取模算术表达式
// 请求体
// 无
// 响应体
// val 算术求值结果
func (p *exprParser) parseMulDiv() evalVal {
	// 1. 左结合消费 *、/、//、%
	left := p.parseUnary()
	for p.Err == nil && (p.peek().Kind == tokStar || p.peek().Kind == tokSlash || p.peek().Kind == tokFloorDiv || p.peek().Kind == tokPercent) {
		op := p.next().Kind
		right := p.parseUnary()
		left = evalArithBinOp(op, left, right)
	}
	return left
}

// parseUnary 解析并求值一元正负号表达式
// 请求体
// 无
// 响应体
// val 求值结果
func (p *exprParser) parseUnary() evalVal {
	// 1. 支持一元 + 与 -
	if p.peek().Kind == tokPlus {
		p.next()
		return p.parseUnary()
	}
	if p.peek().Kind == tokMinus {
		p.next()
		sub := p.parseUnary()
		if !sub.Known {
			return evalVal{Known: false}
		}
		switch sub.Val.Kind {
		case FactKindInt:
			return evalVal{Known: true, Val: FactInt(-sub.Val.IntVal)}
		case FactKindFloat:
			return evalVal{Known: true, Val: FactFloat(-sub.Val.FloatVal)}
		default:
			return evalVal{Known: false}
		}
	}
	return p.parsePrimary()
}

// parsePrimary 解析字面量、括号表达式、集合字面量与环境标识符
// 请求体
// 无
// 响应体
// val 求值结果
func (p *exprParser) parsePrimary() evalVal {
	// 1. 按当前记号类别解析字面量、容器或标识符
	t := p.peek()
	switch t.Kind {
	case tokInt:
		p.next()
		iv, err := strconv.ParseInt(t.Text, 10, 64)
		if err != nil {
			p.Err = err
			return evalVal{}
		}
		return evalVal{Known: true, Val: FactInt(iv)}
	case tokFloat:
		p.next()
		fv, err := strconv.ParseFloat(t.Text, 64)
		if err != nil {
			p.Err = err
			return evalVal{}
		}
		return evalVal{Known: true, Val: FactFloat(fv)}
	case tokString:
		p.next()
		return evalVal{Known: true, Val: FactString(t.Text)}
	case tokIdent:
		p.next()
		switch t.Text {
		case "true", "True", "TRUE":
			return evalVal{Known: true, Val: FactBool(true)}
		case "false", "False", "FALSE":
			return evalVal{Known: true, Val: FactBool(false)}
		case "null", "None", "NULL":
			return evalVal{Known: true, Val: FactNull()}
		}
		if fv, ok := p.Env[t.Text]; ok {
			return evalVal{Known: true, Val: fv}
		}
		if fv, ok := p.Env[strings.ToLower(t.Text)]; ok {
			return evalVal{Known: true, Val: fv}
		}
		return evalVal{Known: false}
	case tokLParen:
		p.next()
		if p.peek().Kind == tokRParen {
			p.next()
			return evalVal{Known: true, Val: FactValue{Kind: FactKindArray}}
		}
		first := p.parseOr()
		if p.peek().Kind == tokComma {
			return p.parseCollectionTail(first, tokRParen)
		}
		if p.peek().Kind != tokRParen {
			p.Err = fmt.Errorf("expected )")
			return evalVal{}
		}
		p.next()
		return first
	case tokLBrack:
		p.next()
		return p.parseCollection(tokRBrack)
	case tokLBrace:
		p.next()
		return p.parseCollection(tokRBrace)
	default:
		p.Err = fmt.Errorf("unexpected token %q", t.Text)
		return evalVal{}
	}
}

// parseCollection 解析方括号或花括号包裹的集合字面量
// 请求体
// closeKind 闭合括号记号类型
// 响应体
// val 数组类型求值结果
func (p *exprParser) parseCollection(closeKind exprTokKind) evalVal {
	// 1. 空集合直接返回空数组，否则解析首元素并继续消费逗号分隔项
	if p.peek().Kind == closeKind {
		p.next()
		return evalVal{Known: true, Val: FactValue{Kind: FactKindArray}}
	}
	first := p.parseOr()
	return p.parseCollectionTail(first, closeKind)
}

// parseCollectionTail 在首元素之后继续消费逗号分隔的集合元素并校验闭合括号
// 请求体
// first 已解析的首元素求值结果
// closeKind 闭合括号记号类型
// 响应体
// val 数组类型求值结果
func (p *exprParser) parseCollectionTail(first evalVal, closeKind exprTokKind) evalVal {
	// 1. 收集所有已知元素并在缺失任一元素时标记整体未知
	allKnown := first.Known
	elts := []FactValue{first.Val}
	for p.Err == nil && p.peek().Kind == tokComma {
		p.next()
		if p.peek().Kind == closeKind {
			break
		}
		item := p.parseOr()
		if !item.Known {
			allKnown = false
		}
		elts = append(elts, item.Val)
	}
	if p.peek().Kind != closeKind {
		p.Err = fmt.Errorf("unclosed collection literal")
		return evalVal{}
	}
	p.next()
	return evalVal{Known: allKnown, Val: FactValue{Kind: FactKindArray, ArrayVal: elts}}
}

// isCompareTok 判断记号是否属于二元比较或成员运算符
// 请求体
// k 词法记号类别
// 响应体
// ok 属于比较运算符返回 true
func isCompareTok(k exprTokKind) bool {
	// 1. 匹配 == != < <= > >= in
	switch k {
	case tokEq, tokNotEq, tokLt, tokLtE, tokGt, tokGtE, tokIn:
		return true
	default:
		return false
	}
}

// factAsFloat 将数值型 FactValue 统一提取为 float64 并报告是否合法
// 请求体
// fv 强类型 FactValue
// 响应体
// num 浮点数值
// ok 属于整数或浮点型返回 true
func factAsFloat(fv FactValue) (float64, bool) {
	// 1. 兼容整数、浮点及可解析数字字符串
	switch fv.Kind {
	case FactKindInt:
		return float64(fv.IntVal), true
	case FactKindFloat:
		return fv.FloatVal, true
	case FactKindString:
		if parsed, err := strconv.ParseFloat(strings.TrimSpace(fv.StrVal), 64); err == nil {
			return parsed, true
		}
	}
	return 0, false
}

// evalValTruthy 按 Python 语义判定 FactValue 的真值
// 请求体
// fv 强类型 FactValue
// 响应体
// ok 真值返回 true
func evalValTruthy(fv FactValue) bool {
	// 1. 按闭合类型分支返回真值
	switch fv.Kind {
	case FactKindBool:
		return fv.BoolVal
	case FactKindInt:
		return fv.IntVal != 0
	case FactKindFloat:
		return fv.FloatVal != 0
	case FactKindString:
		return fv.StrVal != ""
	case FactKindArray:
		return len(fv.ArrayVal) > 0
	default:
		return false
	}
}

// evalFactsEqual 判断两个 FactValue 是否语义相等（兼容 int/float 数值相等与 Null/"NONE" 等价）
// 请求体
// a 左值
// b 右值
// 响应体
// eq 相等返回 true
func evalFactsEqual(a, b FactValue) bool {
	// 1. 处理空值与 "NONE"/"∅" 兼容、数值跨类型比较及同类型等值比较
	aNull := a.Kind == FactKindNull || (a.Kind == FactKindString && isUncreatedStateToken(a.StrVal))
	bNull := b.Kind == FactKindNull || (b.Kind == FactKindString && isUncreatedStateToken(b.StrVal))
	if aNull && bNull {
		return true
	}
	if aNull || bNull {
		return false
	}
	if (a.Kind == FactKindInt || a.Kind == FactKindFloat) && (b.Kind == FactKindInt || b.Kind == FactKindFloat) {
		af, _ := factAsFloat(a)
		bf, _ := factAsFloat(b)
		return af == bf
	}
	if a.Kind != b.Kind {
		return false
	}
	switch a.Kind {
	case FactKindBool:
		return a.BoolVal == b.BoolVal
	case FactKindString:
		return a.StrVal == b.StrVal
	default:
		return formatFactValueBrief(a) == formatFactValueBrief(b)
	}
}

// evalCompareOp 执行单个比较或成员测试运算符
// 请求体
// op 运算符记号类别
// isNotIn 是否为 not in
// a 左值
// b 右值
// 响应体
// res 比较结果布尔值
// valid 类型是否支持该比较
func evalCompareOp(op exprTokKind, isNotIn bool, a, b FactValue) (bool, bool) {
	// 1. 分别处理 ==/!=、in/not in 与有序大小比较
	if isNotIn || op == tokIn {
		if b.Kind != FactKindArray {
			return false, false
		}
		found := false
		for _, el := range b.ArrayVal {
			if evalFactsEqual(a, el) {
				found = true
				break
			}
		}
		if isNotIn {
			return !found, true
		}
		return found, true
	}
	if op == tokEq {
		return evalFactsEqual(a, b), true
	}
	if op == tokNotEq {
		return !evalFactsEqual(a, b), true
	}
	af, aOK := factAsFloat(a)
	bf, bOK := factAsFloat(b)
	if !aOK || !bOK {
		return false, false
	}
	switch op {
	case tokLt:
		return af < bf, true
	case tokLtE:
		return af <= bf, true
	case tokGt:
		return af > bf, true
	case tokGtE:
		return af >= bf, true
	default:
		return false, false
	}
}

// evalArithBinOp 执行二元算术运算（+ - * / // %）
// 请求体
// op 运算符记号类别
// left 左操作数
// right 右操作数
// 响应体
// res 算术求值结果
func evalArithBinOp(op exprTokKind, left, right evalVal) evalVal {
	// 1. 任一侧未知或非数值则返回未知，整数运算尽量保持 int64 精度
	if !left.Known || !right.Known {
		return evalVal{Known: false}
	}
	if left.Val.Kind == FactKindInt && right.Val.Kind == FactKindInt {
		a, b := left.Val.IntVal, right.Val.IntVal
		switch op {
		case tokPlus:
			return evalVal{Known: true, Val: FactInt(a + b)}
		case tokMinus:
			return evalVal{Known: true, Val: FactInt(a - b)}
		case tokStar:
			return evalVal{Known: true, Val: FactInt(a * b)}
		case tokFloorDiv:
			if b == 0 {
				return evalVal{Known: false}
			}
			q := int64(math.Floor(float64(a) / float64(b)))
			return evalVal{Known: true, Val: FactInt(q)}
		case tokSlash:
			if b == 0 {
				return evalVal{Known: false}
			}
			return evalVal{Known: true, Val: FactFloat(float64(a) / float64(b))}
		case tokPercent:
			if b == 0 {
				return evalVal{Known: false}
			}
			r := a % b
			if r != 0 && (r < 0) != (b < 0) {
				r += b
			}
			return evalVal{Known: true, Val: FactInt(r)}
		}
	}
	af, aOK := factAsFloat(left.Val)
	bf, bOK := factAsFloat(right.Val)
	if !aOK || !bOK {
		return evalVal{Known: false}
	}
	switch op {
	case tokPlus:
		return evalVal{Known: true, Val: FactFloat(af + bf)}
	case tokMinus:
		return evalVal{Known: true, Val: FactFloat(af - bf)}
	case tokStar:
		return evalVal{Known: true, Val: FactFloat(af * bf)}
	case tokSlash:
		if bf == 0 {
			return evalVal{Known: false}
		}
		return evalVal{Known: true, Val: FactFloat(af / bf)}
	case tokFloorDiv:
		if bf == 0 {
			return evalVal{Known: false}
		}
		return evalVal{Known: true, Val: FactFloat(math.Floor(af / bf))}
	case tokPercent:
		if bf == 0 {
			return evalVal{Known: false}
		}
		return evalVal{Known: true, Val: FactFloat(math.Mod(af, bf))}
	default:
		return evalVal{Known: false}
	}
}

// isUncreatedStateToken 判断观测状态文本是否表示实体尚未创建的空态（空串/NONE/∅/null）
// 请求体
// state 原始状态文本
// 响应体
// ok 属于未创建空态返回 true
func isUncreatedStateToken(state string) bool {
	// 1. 匹配空串、NONE、∅ 与 null
	s := strings.TrimSpace(state)
	return s == "" || strings.EqualFold(s, "NONE") || s == "∅" || strings.EqualFold(s, "null")
}
