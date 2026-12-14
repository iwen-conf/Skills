package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// TestQualityFinding 描述反假绿测试门禁检出的单条弱测试缺陷及源码位置
type TestQualityFinding struct {
	// Rule 命中的反假绿规则标识
	Rule string `json:"rule"`
	// Severity 严重等级（FAIL | WARN）
	Severity string `json:"severity"`
	// File 相对仓库路径
	File string `json:"file"`
	// Line 源码行号（从1开始）
	Line int `json:"line"`
	// Symbol 关联测试函数或用例名
	Symbol string `json:"symbol"`
	// Message 具体缺陷与修复说明
	Message string `json:"message"`
}

// TestQualityAuditReport 描述全仓库反假绿与测试含金量审计结果
type TestQualityAuditReport struct {
	// RepoRoot 审计仓库根目录绝对路径
	RepoRoot string `json:"repo_root"`
	// Verdict 门禁判定结果（PASS | FAIL | BLOCKED）
	Verdict string `json:"verdict"`
	// TestFilesScanned 扫描的测试文件总数
	TestFilesScanned int `json:"test_files_scanned"`
	// TestFuncsAudited 审计的测试函数或用例总数
	TestFuncsAudited int `json:"test_funcs_audited"`
	// ValidTests 通过含金量检查的有效测试数
	ValidTests int `json:"valid_tests"`
	// WeakTestsCount 命中的弱测试缺陷总数
	WeakTestsCount int `json:"weak_tests_count"`
	// Findings 按文件与行号排序的弱测试缺陷明细
	Findings []TestQualityFinding `json:"findings,omitempty"`
}

var (
	reAuditGoTestFunc   = regexp.MustCompile(`^func\s+(Test[A-Za-z0-9_]+)\s*\(\s*([A-Za-z_][A-Za-z0-9_]*)\s+\*testing\.T\s*\)`)
	reAuditPyTestFunc   = regexp.MustCompile(`^(\s*)(?:async\s+)?def\s+(test_[A-Za-z0-9_]+)\s*\(`)
	reAuditTSTestCall   = regexp.MustCompile(`^\s*(?:it|test)\s*\(\s*["'` + "`" + `]([^"'` + "`" + `]+)["'` + "`" + `]`)
	reAuditOnlyCall     = regexp.MustCompile(`\b(?:it|test|describe)\.only\s*\(`)
	reAuditPyTautology  = regexp.MustCompile(`^\s*assert\s+(?:True|1\s*==\s*1|0\s*==\s*0)\s*(?:#.*)?$`)
	reAuditTSTautology  = regexp.MustCompile(`expect\s*\(\s*(?:true|false|1|0)\s*\)\s*\.\s*to(?:Be|Equal|StrictEqual)\s*\(\s*(?:true|false|1|0)\s*\)`)
	reAuditRustTaut     = regexp.MustCompile(`assert!\s*\(\s*true\s*\)|assert_eq!\s*\(\s*(?:true\s*,\s*true|1\s*,\s*1)\s*\)`)
	reAuditRustTestAttr = regexp.MustCompile(`^\s*#\[(?:tokio::)?test\b`)
	reAuditRustFnDecl   = regexp.MustCompile(`^\s*(?:async\s+)?fn\s+([A-Za-z0-9_]+)\s*\(`)
)

// auditRepoTestQuality 静态扫描仓库全部测试文件并拦截空断言、恒真断言与遗留only等假绿缺陷
// 请求体
// repoRoot 目标仓库根目录路径
// 响应体
// report 含精确file:line明细的测试含金量审计报告指针
// err 目录遍历失败错误
func auditRepoTestQuality(repoRoot string) (*TestQualityAuditReport, error) {
	// 1. 解析仓库根目录并初始化审计报告容器
	absRoot := canonicalRepoRoot(repoRoot)
	rep := &TestQualityAuditReport{
		RepoRoot: absRoot,
		Verdict:  string(VerdictPass),
	}
	skipDirs := map[string]bool{
		".git": true, "node_modules": true, "dist": true, "build": true,
		"vendor": true, ".arc": true, ".venv": true, "target": true,
		"__pycache__": true, "testdata": true, "fixtures": true, "archive": true,
	}

	// 2. 遍历仓库测试文件并按语言分发专项含金量检查
	err := filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return nil
		}
		if d.IsDir() {
			if path != absRoot && (skipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return fs.SkipDir
			}
			return nil
		}
		rel, rerr := filepath.Rel(absRoot, path)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		lowRel := strings.ToLower(rel)
		lowBase := strings.ToLower(filepath.Base(rel))
		ext := strings.ToLower(filepath.Ext(rel))
		lang := detectSourceLanguage(ext)
		if lang == "" {
			lang = detectExtendedLanguage(ext)
		}
		if lang == "" || !isLanguageTestFile(lang, lowRel, lowBase) {
			return nil
		}
		if strings.Contains(lowRel, "/examples/") || strings.HasPrefix(lowRel, "examples/") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil || len(raw) > 2<<20 {
			return nil
		}
		rep.TestFilesScanned++
		lines := strings.Split(string(raw), "\n")
		switch lang {
		case "go":
			auditGoTestFile(rel, lines, rep)
		case "python":
			auditPythonTestFile(rel, lines, rep)
		case "typescript":
			auditTSTestFile(rel, lines, rep)
		case "rust":
			auditRustTestFile(rel, lines, rep)
		default:
			auditGenericTestFile(rel, lines, rep)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	// 3. 排序发现项、计算有效测试数与最终门禁判定（零测试文件判BLOCKED）
	sort.Slice(rep.Findings, func(i, j int) bool {
		if rep.Findings[i].File != rep.Findings[j].File {
			return rep.Findings[i].File < rep.Findings[j].File
		}
		if rep.Findings[i].Line != rep.Findings[j].Line {
			return rep.Findings[i].Line < rep.Findings[j].Line
		}
		return rep.Findings[i].Rule < rep.Findings[j].Rule
	})
	rep.WeakTestsCount = len(rep.Findings)
	if rep.TestFuncsAudited > rep.WeakTestsCount {
		rep.ValidTests = rep.TestFuncsAudited - rep.WeakTestsCount
	}
	if rep.TestFilesScanned == 0 {
		rep.Verdict = string(VerdictBlocked)
	} else if rep.WeakTestsCount > 0 {
		rep.Verdict = string(VerdictFail)
	}
	return rep, nil
}

// auditGoTestFile 审计 Go *_test.go 文件中的零断言测试函数与首行无条件跳过
// 请求体
// rel 相对路径
// lines 文件源码行切片
// rep 审计报告累加指针
// 响应体
// 无
func auditGoTestFile(rel string, lines []string, rep *TestQualityAuditReport) {
	// 1. 扫描每个 TestXxx(t *testing.T) 函数体并验证是否使用测试句柄或存在首行无条件Skip
	codeLines := auditCodeLines(lines, false)
	for i := 0; i < len(lines); i++ {
		m := reAuditGoTestFunc.FindStringSubmatch(strings.TrimSpace(codeLines[i]))
		if m == nil || m[1] == "TestMain" {
			continue
		}
		fnName, param := m[1], m[2]
		rep.TestFuncsAudited++
		end := findEndBrace(codeLines, i)
		bodyLines := codeLines[i+1 : min(end+1, len(lines))]

		// 检查函数体是否实际调用了测试句柄 t 或断言/panic（排除未使用参数 _）
		usesT := false
		if param != "_" {
			reParamUse := regexp.MustCompile(`\b` + regexp.QuoteMeta(param) + `\b`)
			for _, bl := range bodyLines {
				trimmed := strings.TrimSpace(bl)
				if trimmed == "" || trimmed == "}" || strings.HasPrefix(trimmed, "//") {
					continue
				}
				if strings.HasPrefix(trimmed, "_ = "+param) || strings.HasPrefix(trimmed, "_ ="+param) {
					continue
				}
				if reParamUse.MatchString(trimmed) || strings.Contains(trimmed, "panic(") {
					usesT = true
					break
				}
			}
		}
		if !usesT {
			rep.Findings = append(rep.Findings, TestQualityFinding{
				Rule:     "empty_or_assertionless_test",
				Severity: "FAIL",
				File:     rel,
				Line:     i + 1,
				Symbol:   fnName,
				Message:  fmt.Sprintf("Go 测试 %s 从未使用 %s 报告失败或调用断言辅助，属于零断言假绿测试", fnName, param),
			})
		}

		// 检查首条可执行语句是否为无条件 t.Skip()
		for _, bl := range bodyLines {
			trimmed := strings.TrimSpace(bl)
			if trimmed == "" || trimmed == "{" || strings.HasPrefix(trimmed, "//") {
				continue
			}
			if param != "_" && (strings.HasPrefix(trimmed, param+".Skip(") || strings.HasPrefix(trimmed, param+".SkipNow(") || strings.HasPrefix(trimmed, param+".Skipf(")) {
				rep.Findings = append(rep.Findings, TestQualityFinding{
					Rule:     "unconditional_blanket_skip",
					Severity: "FAIL",
					File:     rel,
					Line:     i + 1,
					Symbol:   fnName,
					Message:  fmt.Sprintf("Go 测试 %s 首行无条件调用 %s.Skip，逃避真实执行", fnName, param),
				})
			}
			break
		}
		i = end
	}
}

// auditPythonTestFile 审计 Python 测试文件中的零断言用例与恒真断言
// 请求体
// rel 相对路径
// lines 文件源码行切片
// rep 审计报告累加指针
// 响应体
// 无
func auditPythonTestFile(rel string, lines []string, rep *TestQualityAuditReport) {
	// 1. 逐个扫描 def test_* 函数块检查恒真断言与零断言空壳
	for i := 0; i < len(lines); i++ {
		m := reAuditPyTestFunc.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		baseIndent := len(m[1])
		fnName := m[2]
		rep.TestFuncsAudited++
		hasAssert := false
		// 跳过可能跨多行的函数签名（如 def test_foo(\n    tmp_path: Path,\n) -> None:）
		sigEnd := i
		for sigEnd < len(lines) && !strings.HasSuffix(strings.TrimSpace(lines[sigEnd]), ":") {
			sigEnd++
		}
		j := sigEnd + 1
		inTripleDouble := false
		inTripleSingle := false
		for ; j < len(lines); j++ {
			raw := lines[j]
			trimmed := strings.TrimSpace(raw)
			if inTripleDouble {
				if strings.Count(raw, `"""`)%2 == 1 {
					inTripleDouble = false
				}
				continue
			}
			if inTripleSingle {
				if strings.Count(raw, `'''`)%2 == 1 {
					inTripleSingle = false
				}
				continue
			}
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			curIndent := len(raw) - len(strings.TrimLeft(raw, " \t"))
			if curIndent <= baseIndent {
				break
			}
			if strings.Count(raw, `"""`)%2 == 1 {
				inTripleDouble = true
			}
			if strings.Count(raw, `'''`)%2 == 1 {
				inTripleSingle = true
			}
			if reAuditPyTautology.MatchString(raw) {
				rep.Findings = append(rep.Findings, TestQualityFinding{
					Rule:     "tautological_assertion",
					Severity: "FAIL",
					File:     rel,
					Line:     j + 1,
					Symbol:   fnName,
					Message:  fmt.Sprintf("Python 测试 %s 包含恒真断言 `%s`", fnName, trimmed),
				})
				continue
			}
			if strings.Contains(trimmed, "assert ") || strings.Contains(trimmed, "assert(") ||
				strings.Contains(trimmed, "pytest.raises") || strings.Contains(trimmed, "pytest.fail") ||
				strings.Contains(trimmed, ".assert_") || strings.Contains(trimmed, "self.assert") ||
				strings.Contains(trimmed, "check_") || strings.Contains(trimmed, "verify_") {
				hasAssert = true
			}
		}
		if !hasAssert {
			rep.Findings = append(rep.Findings, TestQualityFinding{
				Rule:     "empty_or_assertionless_test",
				Severity: "FAIL",
				File:     rel,
				Line:     i + 1,
				Symbol:   fnName,
				Message:  fmt.Sprintf("Python 测试 %s 缺少任何 assert 或 pytest.raises 校验", fnName),
			})
		}
		i = j - 1
	}
}

// auditTSTestFile 审计 TypeScript/JavaScript 测试文件中的 .only 遗留、恒真断言与零断言用例
// 请求体
// rel 相对路径
// lines 文件源码行切片
// rep 审计报告累加指针
// 响应体
// 无
func auditTSTestFile(rel string, lines []string, rep *TestQualityAuditReport) {
	// 1. 先检查全局 .only 遗留与恒真 expect(true).toBe(true)
	codeLines := auditCodeLines(lines, true)
	for i, line := range codeLines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "*") {
			continue
		}
		if reAuditOnlyCall.MatchString(trimmed) {
			rep.Findings = append(rep.Findings, TestQualityFinding{
				Rule:     "focused_test_leak",
				Severity: "FAIL",
				File:     rel,
				Line:     i + 1,
				Symbol:   trimmed,
				Message:  "测试文件遗留 .only() 会静默跳过其余全部用例",
			})
		}
		if reAuditTSTautology.MatchString(trimmed) {
			rep.Findings = append(rep.Findings, TestQualityFinding{
				Rule:     "tautological_assertion",
				Severity: "FAIL",
				File:     rel,
				Line:     i + 1,
				Symbol:   trimmed,
				Message:  "包含恒真断言 expect(literal).toBe(literal)",
			})
		}
	}

	// 2. 扫描每个 it(...)/test(...) 块确认存在有效断言或属性校验
	for i := 0; i < len(lines); i++ {
		m := reAuditTSTestCall.FindStringSubmatch(lines[i])
		if m == nil || strings.TrimSpace(codeLines[i]) == "" {
			continue
		}
		caseName := m[1]
		rep.TestFuncsAudited++
		end := findEndBrace(codeLines, i)
		block := strings.Join(codeLines[i:min(end+1, len(lines))], "\n")
		if !strings.Contains(block, "expect(") && !strings.Contains(block, "assert") &&
			!strings.Contains(block, "fc.assert") && !strings.Contains(block, "toThrow") &&
			!strings.Contains(block, "AxeBuilder") && !strings.Contains(block, "verify") {
			rep.Findings = append(rep.Findings, TestQualityFinding{
				Rule:     "empty_or_assertionless_test",
				Severity: "FAIL",
				File:     rel,
				Line:     i + 1,
				Symbol:   caseName,
				Message:  fmt.Sprintf("TS/JS 用例 %q 缺少 expect/assert/fc.assert 断言", caseName),
			})
		}
		i = end
	}
}

// auditCodeLines 隐去注释和字面量，保留真实代码位置供括号与断言检查共用。
// 请求体
// lines 原始代码行
// regexLiterals 是否识别 JavaScript 正则字面量
// 响应体
// codeLines 行号不变的代码行
func auditCodeLines(lines []string, regexLiterals bool) []string {
	// 1. 按词法边界跳过非代码，避免其中的括号或断言文本改变审计结果。
	source := []byte(strings.Join(lines, "\n"))
	code := append([]byte(nil), source...)
	previous := byte(0)
scan:
	for i := 0; i < len(source); i++ {
		start := i
		ch := source[i]
		switch {
		case ch == '/' && i+1 < len(source) && source[i+1] == '/':
			for i < len(source) && source[i] != '\n' {
				i++
			}
		case ch == '/' && i+1 < len(source) && source[i+1] == '*':
			i += 2
			for i < len(source) && !(source[i-1] == '*' && source[i] == '/') {
				i++
			}
		case ch == '\'' || ch == '"' || ch == '`':
			// shortcut: 模板插值按字面量处理；需要审计插值内部断言时改用 TS 解析器。
			i++
			for i < len(source) && source[i] != ch {
				if source[i] == '\\' && (ch != '`' || regexLiterals) {
					i++
				}
				i++
			}
		case ch == '/' && regexLiterals && i+1 < len(source) && source[i+1] == '>':
			// 2. JSX 自闭合 `/>` 绝非正则起点，作为普通代码符号跳过。
			previous = '>'
			i++
			continue
		case ch == '/' && regexLiterals && (previous == 0 || strings.ContainsRune("=(:,[!&|?{};", rune(previous))):
			i++
			inClass := false
			for i < len(source) {
				if source[i] == '\n' {
					// 3. 未转义换行终止正则字面量，回退且不抹除跨行内容。
					i = start
					previous = '/'
					continue scan
				}
				if source[i] == '\\' {
					i += 2
					continue
				}
				if source[i] == '/' && !inClass {
					break
				}
				if source[i] == '[' {
					inClass = true
				} else if source[i] == ']' {
					inClass = false
				}
				i++
			}
		default:
			if ch != ' ' && ch != '\t' && ch != '\r' && ch != '\n' {
				previous = ch
			}
			continue
		}
		for j := start; j <= i && j < len(code); j++ {
			if code[j] != '\n' {
				code[j] = ' '
			}
		}
		if ch != '/' || (start+1 < len(source) && source[start+1] != '/' && source[start+1] != '*') {
			previous = 'v'
		}
	}
	return strings.Split(string(code), "\n")
}

// auditRustTestFile 审计 Rust 测试文件中的恒真断言与零断言 #[test] 函数
// 请求体
// rel 相对路径
// lines 文件源码行切片
// rep 审计报告累加指针
// 响应体
// 无
func auditRustTestFile(rel string, lines []string, rep *TestQualityAuditReport) {
	// 1. 匹配 #[test]/#[tokio::test] 后的函数体并校验断言与恒真模式
	for i := 0; i < len(lines); i++ {
		if !reAuditRustTestAttr.MatchString(lines[i]) {
			continue
		}
		fnIdx := -1
		fnName := ""
		for j := i + 1; j < min(i+5, len(lines)); j++ {
			if fm := reAuditRustFnDecl.FindStringSubmatch(lines[j]); fm != nil {
				fnIdx = j
				fnName = fm[1]
				break
			}
		}
		if fnIdx < 0 {
			continue
		}
		rep.TestFuncsAudited++
		end := findEndBrace(lines, fnIdx)
		block := strings.Join(lines[fnIdx:min(end+1, len(lines))], "\n")
		if reAuditRustTaut.MatchString(block) {
			rep.Findings = append(rep.Findings, TestQualityFinding{
				Rule:     "tautological_assertion",
				Severity: "FAIL",
				File:     rel,
				Line:     fnIdx + 1,
				Symbol:   fnName,
				Message:  fmt.Sprintf("Rust 测试 %s 包含恒真断言 assert!(true)", fnName),
			})
		}
		if !strings.Contains(block, "assert") && !strings.Contains(block, "panic!") &&
			!strings.Contains(block, "proptest!") && !strings.Contains(block, "loom::model") &&
			!strings.Contains(block, ".unwrap()") && !strings.Contains(block, ".expect(") {
			rep.Findings = append(rep.Findings, TestQualityFinding{
				Rule:     "empty_or_assertionless_test",
				Severity: "FAIL",
				File:     rel,
				Line:     fnIdx + 1,
				Symbol:   fnName,
				Message:  fmt.Sprintf("Rust 测试 %s 缺少断言、proptest 或显式结果校验", fnName),
			})
		}
		i = end
	}
}

// auditGenericTestFile 对 Kotlin/Swift/ArkTS/C++ 测试文件执行基础断言存在性扫描
// 请求体
// rel 相对路径
// lines 文件源码行切片
// rep 审计报告累加指针
// 响应体
// 无
func auditGenericTestFile(rel string, lines []string, rep *TestQualityAuditReport) {
	// 1. 检查测试文件是否至少包含一条有效断言原语
	text := strings.Join(lines, "\n")
	rep.TestFuncsAudited++
	low := strings.ToLower(text)
	if !strings.Contains(low, "assert") && !strings.Contains(low, "expect") &&
		!strings.Contains(low, "xct") && !strings.Contains(low, "check") {
		rep.Findings = append(rep.Findings, TestQualityFinding{
			Rule:     "empty_or_assertionless_test",
			Severity: "FAIL",
			File:     rel,
			Line:     1,
			Symbol:   filepath.Base(rel),
			Message:  "测试文件未包含任何断言原语 (assert/expect/XCTAssert)",
		})
	}
}

// renderTestQualityMarkdown 将测试含金量审计报告渲染为简洁AI可读Markdown
// 请求体
// rep 测试含金量审计报告指针
// 响应体
// md 渲染完成的Markdown文本
func renderTestQualityMarkdown(rep *TestQualityAuditReport) string {
	// 1. 汇总扫描规模与弱测试缺陷逐条出处
	var b strings.Builder
	fmt.Fprintf(&b, "## Anti-Slop Test Quality Audit (`%s`): **%s**\n\n", rep.RepoRoot, rep.Verdict)
	fmt.Fprintf(&b, "- Test Files: **%d** · Test Functions Audited: **%d** · Valid: **%d** · Weak/Fake: **%d**\n\n",
		rep.TestFilesScanned, rep.TestFuncsAudited, rep.ValidTests, rep.WeakTestsCount)
	for _, f := range rep.Findings {
		fmt.Fprintf(&b, "- **[%s] `%s`** at `%s:%d` (`%s`): %s\n", f.Severity, f.Rule, f.File, f.Line, f.Symbol, f.Message)
	}
	return b.String()
}
