package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

const (
	maxSkeletonImports  = 12
	maxHeaderSigRunes   = 240
	ctagsLangMapArg     = "--langmap=TypeScript:+.tsx.mts.cts.ets,JavaScript:+.jsx.mjs.cjs"
	ctagsSkeletonFields = "--fields=+neKlsSat"
)

var (
	ctagsCheckOnce sync.Once
	ctagsBinCached string

	reJSImportFrom = regexp.MustCompile(`^\s*(?:import|export)\s+(?:type\s+)?(?:[^"'` + "`" + `]*?\s+from\s+)?["']([^"']+)["']`)
	reJSRequire    = regexp.MustCompile(`\brequire\(\s*["']([^"']+)["']\s*\)`)
	rePyFromImport = regexp.MustCompile(`^\s*from\s+([a-zA-Z0-9_.]+)\s+import\b`)
	rePyImport     = regexp.MustCompile(`^\s*import\s+([a-zA-Z0-9_.]+)`)
	reRustUse      = regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?use\s+([^;]+);`)
	reJavaKtImport = regexp.MustCompile(`^\s*import\s+(?:static\s+)?([a-zA-Z0-9_.*]+)`)
	reSwiftImport  = regexp.MustCompile(`^\s*(?:@_[a-zA-Z]+\s+|public\s+|internal\s+)?import\s+(?:(?:typealias|struct|class|enum|protocol|let|var|func)\s+)?([a-zA-Z0-9_.]+)`)
	reCInclude     = regexp.MustCompile(`^\s*#\s*include\s+[<"]([^>"]+)[>"]`)
	reProtoImport  = regexp.MustCompile(`^\s*import\s+(?:public\s+|weak\s+)?["']([^"']+)["']`)
	reRustImplHead = regexp.MustCompile(`^\s*(?:unsafe\s+)?impl(?:<[^>]*>)?\s+(.+?)(?:\s+where\b|\s*\{|$)`)
	reClassMethod  = regexp.MustCompile(`^\s*(?:@\w+(?:\([^)]*\))?\s*)*(?:(public|private|protected|internal|fileprivate|open)\s+)?(?:(static|readonly|override|final|abstract|virtual|suspend|async|get|set)\s+)*([a-zA-Z_#][a-zA-Z0-9_]*)\s*(?:<[^>]*>)?\s*\(`)
)

// ctagsRawTag 描述 Universal Ctags JSON 单行输出中用于构造作用域骨架的核心字段
type ctagsRawTag struct {
	// Name 符号名称
	Name string `json:"name"`
	// Path 文件路径
	Path string `json:"path"`
	// Line 起始行号（1-based）
	Line int `json:"line"`
	// End 结束行号（1-based，可能为0）
	End int `json:"end"`
	// Kind 符号类别（class/method/function/struct等）
	Kind string `json:"kind"`
	// Language 识别出的语言名称
	Language string `json:"language"`
	// Scope 父级作用域路径
	Scope string `json:"scope"`
	// ScopeKind 父级作用域类别
	ScopeKind string `json:"scopeKind"`
	// Access 访问修饰符（public/private/protected等）
	Access string `json:"access"`
	// Signature 函数或方法参数签名
	Signature string `json:"signature"`
}

// cleanGoReceiverType 去除Go接收者类型上的指针星号与泛型参数以构造简洁父级作用域名称
// 请求体
// recv Go方法接收者类型文本（如 *WalletService[T]）
// 响应体
// name 清洗后的结构体类型名（如 WalletService）
func cleanGoReceiverType(recv string) string {
	// 1. 去除前导指针星号并截断泛型类型参数列表
	cleaned := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(recv), "*"))
	if idx := strings.IndexByte(cleaned, '['); idx > 0 {
		cleaned = cleaned[:idx]
	}
	return strings.TrimSpace(cleaned)
}

// formatScopeChain 将跨语言父级作用域（点号或双冒号分隔）与符号名拼接为统一 Scope > Name 链
// 请求体
// scope 父级作用域字符串（如 Outer.OrderService 或 billing::Ledger）
// name 当前符号名称
// 响应体
// chain 统一使用 " > " 分隔的作用域链文本
func formatScopeChain(scope, name string) string {
	// 1. 按双冒号与点号拆解父级层级并清洗空白，拼接当前符号名
	s := strings.TrimSpace(scope)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "::", ".")
	rawParts := strings.Split(s, ".")
	parts := make([]string, 0, len(rawParts)+1)
	for _, p := range rawParts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	if trimmedName := strings.TrimSpace(name); trimmedName != "" {
		parts = append(parts, trimmedName)
	}
	return strings.Join(parts, " > ")
}

// usesCtagsSkeleton 判断目标扩展名是否优先交由 Universal Ctags 批量提取作用域与方法骨架
// 请求体
// absPath 目标文件绝对路径
// 响应体
// ok 支持 Ctags 优先提取时返回 true
func usesCtagsSkeleton(absPath string) bool {
	// 1. Go/SQL/Proto 使用原生解析器，Swift 走纯Go作用域栈，其余多语言走批量 Universal Ctags
	switch strings.ToLower(filepath.Ext(absPath)) {
	case ".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs", ".ets",
		".py", ".rs", ".java", ".kt", ".kts", ".c", ".cc", ".cpp", ".cxx", ".h", ".hpp":
		return true
	default:
		return false
	}
}

// findUniversalCtags 探测并缓存本机 Universal Ctags 可执行路径（排除不支持JSON的BSD/Exuberant ctags）
// 请求体
// 无
// 响应体
// binPath Universal Ctags 可执行路径（不可用时返回空串）
func findUniversalCtags() string {
	// 1. 仅探测一次 PATH 中的 ctags 并校验其版本输出包含 Universal Ctags
	ctagsCheckOnce.Do(func() {
		bin, err := exec.LookPath("ctags")
		if err != nil {
			return
		}
		out, vErr := exec.Command(bin, "--version").CombinedOutput()
		if vErr == nil && strings.Contains(string(out), "Universal Ctags") {
			ctagsBinCached = bin
		}
	})
	return ctagsBinCached
}

// extractCtagsBatch 批量调用单次 Universal Ctags 子进程解析多语言作用域链、方法与行号区间
// 请求体
// absPaths 待解析文件绝对路径切片
// includeAll 是否包含非导出与私有符号
// 响应体
// byPath 规范化绝对路径到符号骨架列表的映射
func extractCtagsBatch(absPaths []string, includeAll bool) map[string][]skeletonSymbol {
	// 1. 检查文件列表与本机 Universal Ctags 可用性
	result := map[string][]skeletonSymbol{}
	if len(absPaths) == 0 {
		return result
	}
	ctagsBin := findUniversalCtags()
	if ctagsBin == "" {
		return result
	}
	// 2. 通过 -L - 批量传入文件清单执行单次 JSON 解析
	cmd := exec.Command(
		ctagsBin,
		"--output-format=json",
		ctagsSkeletonFields,
		ctagsLangMapArg,
		"-L", "-",
		"-f", "-",
	)
	cmd.Stdin = strings.NewReader(strings.Join(absPaths, "\n"))
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil && stdout.Len() == 0 {
		return result
	}
	// 3. 按文件路径归组原始标签并转换为去函数体且含作用域链的 skeletonSymbol
	grouped := map[string][]ctagsRawTag{}
	sc := bufio.NewScanner(&stdout)
	sc.Buffer(make([]byte, 1<<20), 4<<20)
	for sc.Scan() {
		var tag ctagsRawTag
		if json.Unmarshal(sc.Bytes(), &tag) != nil || tag.Name == "" || tag.Line <= 0 {
			continue
		}
		if !isStructuralCtagsTag(tag) {
			continue
		}
		key := filepath.Clean(tag.Path)
		grouped[key] = append(grouped[key], tag)
	}
	for filePath, tags := range grouped {
		syms := buildSkeletonFromCtags(filePath, tags, includeAll)
		if len(syms) > 0 {
			result[filePath] = syms
		}
	}
	return result
}

// lookupCtagsBatch 按清洗及符号链接归一路径从批量 Ctags 结果缓存中读取符号列表
// 请求体
// cache 批量 Ctags 解析结果映射
// absPath 目标文件绝对路径
// 响应体
// syms 命中的符号骨架列表（未命中返回nil）
func lookupCtagsBatch(cache map[string][]skeletonSymbol, absPath string) []skeletonSymbol {
	// 1. 先按 Clean 路径命中，再按 EvalSymlinks 归一化路径兜底（兼容 macOS /var -> /private/var）
	if len(cache) == 0 {
		return nil
	}
	if syms, ok := cache[filepath.Clean(absPath)]; ok {
		return syms
	}
	if resolved, err := filepath.EvalSymlinks(absPath); err == nil {
		if syms, ok := cache[filepath.Clean(resolved)]; ok {
			return syms
		}
	}
	return nil
}

// isStructuralCtagsTag 过滤出架构与可调用声明类别，兼容Python等语言中带函数签名的member类方法并剔除字段噪声
// 请求体
// tag Ctags 解析出的单条原始标签
// 响应体
// ok 属于结构化骨架声明或可调用类方法时返回 true
func isStructuralCtagsTag(tag ctagsRawTag) bool {
	// 1. 保留类型、接口、特征、实现块、枚举、模块、函数、方法与构造器，并对带参数签名的 member（如 Python 类方法）放行
	switch strings.ToLower(strings.TrimSpace(tag.Kind)) {
	case "class", "struct", "interface", "trait", "implementation", "enum",
		"type", "typedef", "alias", "typealias", "protocol", "extension",
		"actor", "object", "module", "function", "func", "fn", "method", "constructor":
		return true
	case "member":
		return strings.TrimSpace(tag.Signature) != ""
	default:
		return false
	}
}

// buildSkeletonFromCtags 将单文件的 Ctags 标签与源码声明行合成完整且脱敏的符号骨架列表
// 请求体
// absPath 源码文件绝对路径
// tags 该文件的结构化 Ctags 标签切片
// includeAll 是否包含非导出与私有符号
// 响应体
// syms 按行号排序的符号骨架切片
func buildSkeletonFromCtags(absPath string, tags []ctagsRawTag, includeAll bool) []skeletonSymbol {
	// 1. 读取源码行用于提取无函数体声明头、结束行兜底与导出可见性判定
	raw, err := os.ReadFile(absPath)
	if err != nil {
		return nil
	}
	text := string(raw)
	lines := strings.Split(text, "\n")
	ext := strings.ToLower(filepath.Ext(absPath))
	isPy := ext == ".py"

	sort.SliceStable(tags, func(i, j int) bool {
		if tags[i].Line != tags[j].Line {
			return tags[i].Line < tags[j].Line
		}
		return tags[i].Name < tags[j].Name
	})

	// 2. 先标记导出容器作用域（供类/接口内 public 方法继承可见性）
	exportedContainers := map[string]bool{}
	for _, tag := range tags {
		if tag.Scope != "" {
			continue
		}
		header := extractCleanHeader(lines, tag.Line-1, isPy)
		if isCtagsSymbolExported(ext, tag, header, text, exportedContainers) {
			exportedContainers[tag.Name] = true
		}
	}

	// 3. 逐条构造含 ScopeChain、无函数体 Signature 与精确行号区间的 skeletonSymbol
	seenKey := map[string]bool{}
	var syms []skeletonSymbol
	for _, tag := range tags {
		scopeKindLow := strings.ToLower(tag.ScopeKind)
		if !includeAll && (scopeKindLow == "function" || scopeKindLow == "method") {
			continue
		}
		lineIdx := tag.Line - 1
		if lineIdx < 0 || lineIdx >= len(lines) {
			continue
		}
		header := extractCleanHeader(lines, lineIdx, isPy)
		exported := isCtagsSymbolExported(ext, tag, header, text, exportedContainers)
		if !includeAll && !exported {
			continue
		}
		endLine := tag.End
		if endLine < tag.Line {
			if isPy {
				indent := len(lines[lineIdx]) - len(strings.TrimLeft(lines[lineIdx], " \t"))
				endLine = findPythonBlockEnd(lines, lineIdx, indent) + 1
			} else {
				endLine = findBraceEnd(lines, lineIdx) + 1
			}
		}
		scopeChain := formatScopeChain(tag.Scope, tag.Name)
		dedupKey := fmt.Sprintf("%d|%s|%s", tag.Line, tag.Name, scopeChain)
		if seenKey[dedupKey] {
			continue
		}
		seenKey[dedupKey] = true
		syms = append(syms, skeletonSymbol{
			Kind:       normalizeSkeletonKind(tag.Kind, tag.Scope),
			Name:       tag.Name,
			ScopeChain: scopeChain,
			Signature:  header,
			StartLine:  tag.Line,
			EndLine:    endLine,
			Exported:   exported,
		})
	}
	return syms
}

// normalizeSkeletonKind 规范化跨语言 Ctags 符号类别名称
// 请求体
// kind Ctags 原始类别名
// scope 父级作用域字符串
// 响应体
// norm 统一小写类别名
func normalizeSkeletonKind(kind, scope string) string {
	// 1. 统一 implementation -> impl，类内函数归类为 method
	low := strings.ToLower(strings.TrimSpace(kind))
	switch low {
	case "implementation":
		return "impl"
	case "member":
		return "method"
	case "function", "fn", "func":
		if strings.TrimSpace(scope) != "" {
			return "method"
		}
		return "function"
	default:
		return low
	}
}

// isCtagsSymbolExported 按语言语义与访问修饰符准确判定符号是否对外导出可见
// 请求体
// ext 小写文件扩展名
// tag Ctags 原始标签
// header 去函数体的声明头文本
// fileText 完整源码文本（用于检查显式 export 列表）
// exportedContainers 已确认导出的顶层容器名称映射
// 响应体
// exported 是否属于公开导出符号
func isCtagsSymbolExported(
	ext string,
	tag ctagsRawTag,
	header, fileText string,
	exportedContainers map[string]bool,
) bool {
	// 1. 显式 private/protected 修饰或私有前缀直接判非导出
	acc := strings.ToLower(strings.TrimSpace(tag.Access))
	if acc == "private" || acc == "protected" || acc == "fileprivate" {
		return false
	}
	lowHead := strings.ToLower(strings.TrimSpace(header))
	if strings.HasPrefix(lowHead, "private ") || strings.HasPrefix(lowHead, "protected ") ||
		strings.HasPrefix(tag.Name, "#") {
		return false
	}

	// 2. 分语言执行导出可见性规则
	switch ext {
	case ".py":
		if tag.Scope != "" {
			rootScope := strings.Split(tag.Scope, ".")[0]
			if strings.HasPrefix(rootScope, "_") {
				return false
			}
		}
		return !strings.HasPrefix(tag.Name, "_") || tag.Name == "__init__"
	case ".rs":
		if strings.HasPrefix(lowHead, "pub ") || strings.HasPrefix(lowHead, "pub(") {
			return true
		}
		// Rust 的 impl 块本身在语法上不写 pub，若其包含公开方法或为 trait impl 则保留作为父级上下文
		return strings.ToLower(tag.Kind) == "implementation"
	case ".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs", ".ets":
		if strings.HasPrefix(lowHead, "export ") {
			return true
		}
		if tag.Scope != "" {
			rootScope := strings.Split(strings.ReplaceAll(tag.Scope, "::", "."), ".")[0]
			return exportedContainers[rootScope] && !strings.HasPrefix(tag.Name, "_")
		}
		return strings.Contains(fileText, "export {") && strings.Contains(fileText, tag.Name)
	case ".kt", ".kts":
		return !strings.HasPrefix(lowHead, "internal ")
	case ".java":
		return acc == "public" || strings.HasPrefix(lowHead, "public ")
	default:
		return !strings.HasPrefix(tag.Name, "_")
	}
}

// extractCleanHeader 从声明起始行提取多行参数与返回类型签名，彻底剥离函数体
// 请求体
// lines 文件按行切分切片
// startIdx 声明起始行下标（0-based）
// isPython 是否采用 Python 冒号终止语法
// 响应体
// sig 单行紧凑且不含函数体的声明签名
func extractCleanHeader(lines []string, startIdx int, isPython bool) string {
	// 1. 最多向后扫描 6 行合并多行签名，遇到函数体左花括号或Python块冒号立即截断
	if startIdx < 0 || startIdx >= len(lines) {
		return ""
	}
	var parts []string
	parenDepth := 0
	limit := min(len(lines), startIdx+6)
	for i := startIdx; i < limit; i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" {
			break
		}
		if isPython {
			for _, ch := range trimmed {
				switch ch {
				case '(':
					parenDepth++
				case ')':
					parenDepth--
				}
			}
			parts = append(parts, trimmed)
			if parenDepth <= 0 && strings.HasSuffix(trimmed, ":") {
				break
			}
			continue
		}
		if braceIdx := strings.IndexByte(trimmed, '{'); braceIdx >= 0 {
			before := strings.TrimSpace(trimmed[:braceIdx])
			if before != "" {
				parts = append(parts, before)
			}
			break
		}
		if semiIdx := strings.IndexByte(trimmed, ';'); semiIdx >= 0 && i == startIdx {
			before := strings.TrimSpace(trimmed[:semiIdx])
			if before != "" {
				parts = append(parts, before)
			}
			break
		}
		parts = append(parts, trimmed)
		for _, ch := range trimmed {
			switch ch {
			case '(':
				parenDepth++
			case ')':
				parenDepth--
			}
		}
		if i > startIdx && parenDepth <= 0 && (strings.HasSuffix(trimmed, "{") || strings.HasSuffix(trimmed, ";")) {
			break
		}
	}
	sig := strings.Join(parts, " ")
	if isPython {
		sig = strings.TrimSpace(strings.TrimSuffix(sig, ":"))
	}
	sig = strings.Join(strings.Fields(sig), " ")
	runes := []rune(sig)
	if len(runes) > maxHeaderSigRunes {
		return string(runes[:maxHeaderSigRunes]) + " …"
	}
	return sig
}

// braceScopeEntry 描述花括号语言作用域栈中的单层父级容器边界
type braceScopeEntry struct {
	// name 父级类/结构体/实现块名称
	name string
	// endIdx 该容器块的闭合行下标（0-based）
	endIdx int
	// exported 该父级容器是否对外导出
	exported bool
}

// extractScopedFallbackSkeleton 当 Ctags 不可用或语言不受 Ctags 支持（如 Swift）时使用纯 Go 作用域栈提取骨架
// 请求体
// absPath 目标文件绝对路径
// includeAll 是否包含非导出与私有符号
// 响应体
// syms 含父级作用域链与起止行号的符号骨架列表
// err 文件读取错误
func extractScopedFallbackSkeleton(absPath string, includeAll bool) ([]skeletonSymbol, error) {
	// 1. Python 走缩进作用域栈，其余花括号语言走花括号深度作用域栈
	if strings.EqualFold(filepath.Ext(absPath), ".py") {
		return extractPythonSkeleton(absPath, includeAll)
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(data), "\n")
	ext := strings.ToLower(filepath.Ext(absPath))

	var stack []braceScopeEntry
	var syms []skeletonSymbol

	for i, line := range lines {
		for len(stack) > 0 && i > stack[len(stack)-1].endIdx {
			stack = stack[:len(stack)-1]
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "/*") || strings.HasPrefix(trimmed, "*") {
			continue
		}

		// 2. 优先匹配显式关键字声明（class/struct/interface/trait/impl/actor/protocol/fn/fun/func/function等）
		if m := reBrace.FindStringSubmatch(line); m != nil {
			kind := m[1]
			rawTarget := strings.TrimSpace(m[2])
			name := extractPrimaryIdent(kind, trimmed, rawTarget)
			if name == "" {
				continue
			}
			endIdx := findBraceEnd(lines, i)
			header := extractCleanHeader(lines, i, false)
			parentNames := collectBraceScopeNames(stack)
			parentExported := len(stack) == 0 || stack[len(stack)-1].exported
			exported := isFallbackDeclExported(ext, kind, name, header, len(stack) > 0, parentExported)

			scopeChain := ""
			if len(parentNames) > 0 {
				scopeChain = formatScopeChain(strings.Join(parentNames, "."), name)
			}
			normKind := kind
			if (kind == "fn" || kind == "fun" || kind == "func" || kind == "function") && len(stack) > 0 {
				normKind = "method"
			} else if kind == "fn" || kind == "fun" || kind == "func" {
				normKind = "function"
			}

			if isContainerDeclKind(kind) && endIdx > i {
				stack = append(stack, braceScopeEntry{name: name, endIdx: endIdx, exported: exported})
			}
			if !includeAll && !exported {
				continue
			}
			syms = append(syms, skeletonSymbol{
				Kind:       normKind,
				Name:       name,
				ScopeChain: scopeChain,
				Signature:  header,
				StartLine:  i + 1,
				EndLine:    endIdx + 1,
				Exported:   exported,
			})
			continue
		}

		// 3. 在容器作用域内识别无 function 关键字的类方法（如 TypeScript/Java/ArkTS 的 async refundOrder(...)）
		if len(stack) > 0 && (ext == ".ts" || ext == ".tsx" || ext == ".mts" || ext == ".cts" ||
			ext == ".js" || ext == ".jsx" || ext == ".ets" || ext == ".java") {
			if mm := reClassMethod.FindStringSubmatch(line); mm != nil {
				mod := strings.ToLower(strings.TrimSpace(mm[1]))
				methodName := mm[3]
				if isControlFlowKeyword(methodName) {
					continue
				}
				if !strings.Contains(trimmed, "{") && !strings.HasSuffix(trimmed, ";") && !strings.Contains(trimmed, "):") {
					continue
				}
				parentExported := stack[len(stack)-1].exported
				exported := parentExported && mod != "private" && mod != "protected" &&
					!strings.HasPrefix(methodName, "#") && !strings.HasPrefix(methodName, "_")
				if !includeAll && !exported {
					continue
				}
				endIdx := findBraceEnd(lines, i)
				parentNames := collectBraceScopeNames(stack)
				syms = append(syms, skeletonSymbol{
					Kind:       "method",
					Name:       methodName,
					ScopeChain: formatScopeChain(strings.Join(parentNames, "."), methodName),
					Signature:  extractCleanHeader(lines, i, false),
					StartLine:  i + 1,
					EndLine:    endIdx + 1,
					Exported:   exported,
				})
			}
		}
	}
	return syms, nil
}

// collectBraceScopeNames 从花括号作用域栈提取有序父级容器名列表
// 请求体
// stack 当前活跃容器栈切片
// 响应体
// names 父级名称切片
func collectBraceScopeNames(stack []braceScopeEntry) []string {
	// 1. 按外到内顺序提取各层容器名
	names := make([]string, 0, len(stack))
	for _, sc := range stack {
		names = append(names, sc.name)
	}
	return names
}

// extractPrimaryIdent 提取声明行中的主标识符（支持 Rust impl Trait for Type 语法）
// 请求体
// kind 声明关键字类别
// trimmed 去除首尾空白的声明行
// rawTarget 正则捕获的候选名称片段
// 响应体
// ident 清洗后的主标识符名称
func extractPrimaryIdent(kind, trimmed, rawTarget string) string {
	// 1. 针对 impl 块解析目标结构体名（如 impl Display for Order -> Order 或 impl Ledger -> Ledger）
	if kind == "impl" {
		if m := reRustImplHead.FindStringSubmatch(trimmed); m != nil {
			target := strings.TrimSpace(m[1])
			if idx := strings.Index(target, " for "); idx >= 0 {
				target = strings.TrimSpace(target[idx+5:])
			}
			if lt := strings.IndexByte(target, '<'); lt > 0 {
				target = target[:lt]
			}
			return strings.TrimSpace(target)
		}
	}
	fields := strings.Fields(rawTarget)
	if len(fields) == 0 {
		return ""
	}
	ident := fields[0]
	if lt := strings.IndexByte(ident, '<'); lt > 0 {
		ident = ident[:lt]
	}
	ident = strings.TrimRight(ident, "(:{;,")
	return strings.TrimSpace(ident)
}

// isContainerDeclKind 判断声明关键字是否开启新的父级作用域容器
// 请求体
// kind 声明关键字
// 响应体
// isContainer 开启容器作用域时返回 true
func isContainerDeclKind(kind string) bool {
	// 1. 匹配可嵌套方法或内部类型的语言容器关键字
	switch kind {
	case "class", "interface", "struct", "trait", "impl", "enum", "actor", "protocol", "extension", "object":
		return true
	default:
		return false
	}
}

// isControlFlowKeyword 判断标识符是否为控制流关键字以避免误判为类方法
// 请求体
// name 候选标识符名称
// 响应体
// kw 若为控制流关键字返回 true
func isControlFlowKeyword(name string) bool {
	// 1. 排除 if/for/while/switch/catch/return 等语句头
	switch name {
	case "if", "for", "while", "switch", "catch", "return", "throw", "new", "typeof", "super", "await":
		return true
	default:
		return false
	}
}

// isFallbackDeclExported 在纯 Go 作用域栈回退路径中按语言规则判断声明可见性
// 请求体
// ext 小写文件扩展名
// kind 声明关键字
// name 符号名
// header 去函数体声明头
// inContainer 是否嵌套于容器内部
// parentExported 父级容器是否导出
// 响应体
// exported 是否为对外导出符号
func isFallbackDeclExported(ext, kind, name, header string, inContainer, parentExported bool) bool {
	// 1. 显式 private/protected/fileprivate 直接判非导出
	low := strings.ToLower(strings.TrimSpace(header))
	if strings.HasPrefix(low, "private ") || strings.HasPrefix(low, "protected ") ||
		strings.HasPrefix(low, "fileprivate ") || strings.HasPrefix(name, "#") {
		return false
	}
	// 2. 按目标语言约定判定默认与显式导出可见性
	switch ext {
	case ".rs":
		if strings.HasPrefix(low, "pub ") || strings.HasPrefix(low, "pub(") {
			return true
		}
		return kind == "impl"
	case ".swift":
		if strings.HasPrefix(low, "public ") || strings.HasPrefix(low, "open ") {
			return true
		}
		return inContainer && parentExported && !strings.HasPrefix(low, "internal ")
	case ".kt", ".kts":
		return !strings.HasPrefix(low, "internal ")
	case ".java":
		return strings.HasPrefix(low, "public ")
	default:
		if strings.HasPrefix(low, "export ") || strings.HasPrefix(low, "public ") {
			return true
		}
		return inContainer && parentExported && !strings.HasPrefix(name, "_")
	}
}

// extractFileImports 提取各语言文件顶部的关键依赖导入路径列表（去重并限制上限）
// 请求体
// absPath 目标源码文件绝对路径
// 响应体
// imports 去重限量后的依赖路径切片
func extractFileImports(absPath string) []string {
	// 1. Go 使用 go/parser(ImportsOnly) 精确提取，其余语言扫描文件前 120 行导入语句
	ext := strings.ToLower(filepath.Ext(absPath))
	var rawImports []string
	if ext == ".go" {
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, absPath, nil, parser.ImportsOnly)
		if err != nil {
			return nil
		}
		for _, imp := range file.Imports {
			val := strings.Trim(imp.Path.Value, "\"")
			if val != "" {
				rawImports = append(rawImports, val)
			}
		}
	} else {
		data, err := os.ReadFile(absPath)
		if err != nil {
			return nil
		}
		lines := strings.Split(string(data), "\n")
		scanLimit := min(len(lines), 120)
		for i := 0; i < scanLimit; i++ {
			line := lines[i]
			switch ext {
			case ".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs", ".ets":
				if m := reJSImportFrom.FindStringSubmatch(line); m != nil {
					rawImports = append(rawImports, m[1])
				} else if mr := reJSRequire.FindStringSubmatch(line); mr != nil {
					rawImports = append(rawImports, mr[1])
				}
			case ".py":
				if m := rePyFromImport.FindStringSubmatch(line); m != nil {
					rawImports = append(rawImports, m[1])
				} else if mi := rePyImport.FindStringSubmatch(line); mi != nil {
					rawImports = append(rawImports, mi[1])
				}
			case ".rs":
				if m := reRustUse.FindStringSubmatch(line); m != nil {
					rawImports = append(rawImports, strings.TrimSpace(m[1]))
				}
			case ".java", ".kt", ".kts":
				if m := reJavaKtImport.FindStringSubmatch(line); m != nil {
					rawImports = append(rawImports, m[1])
				}
			case ".swift":
				if m := reSwiftImport.FindStringSubmatch(line); m != nil {
					rawImports = append(rawImports, m[1])
				}
			case ".c", ".cc", ".cpp", ".cxx", ".h", ".hpp":
				if m := reCInclude.FindStringSubmatch(line); m != nil {
					rawImports = append(rawImports, m[1])
				}
			case ".proto":
				if m := reProtoImport.FindStringSubmatch(line); m != nil {
					rawImports = append(rawImports, m[1])
				}
			}
		}
	}
	// 2. 保序去重并应用 maxSkeletonImports 上限以防超大聚合文件污染上下文
	seen := map[string]bool{}
	unique := make([]string, 0, len(rawImports))
	for _, item := range rawImports {
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		unique = append(unique, item)
	}
	if len(unique) > maxSkeletonImports {
		extra := len(unique) - maxSkeletonImports
		unique = append(unique[:maxSkeletonImports], fmt.Sprintf("...(+%d more)", extra))
	}
	return unique
}
