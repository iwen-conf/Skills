package main

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

var (
	reZ3ExpectPragma = regexp.MustCompile(`(?mi)^\s*;\s*arc-z3-expect\s*:\s*(unsat|sat)\s*$`)
	reZ3DefineFun    = regexp.MustCompile(`\(\s*define-fun\s+([^\s()]+)\s*\(\s*\)\s*[^\s()]+\s+([^()]+|\([^()]+\))\s*\)`)
	reZ3GetValuePair = regexp.MustCompile(`\(\s*([A-Za-z_][A-Za-z0-9_.-]*)\s+(-?\d+|true|false|"[^"]*"|\(-\s+\d+\))\s*\)`)
)

// detectZ3ExpectedStatus 解析 .smt2 源码中的可选预期判定注释（默认采用反证法预期 unsat）
// 请求体
// rawSrc .smt2 规格源码文本
// 响应体
// expected 期望的求解结果（"unsat" 表示反例不可满足即定理得证，"sat" 表示可达性校验）
func detectZ3ExpectedStatus(rawSrc string) string {
	// 1. 默认反证法证明关键逻辑不变量（assert (not Inv) -> unsat 即无反例得证），支持显式声明 sat
	if m := reZ3ExpectPragma.FindStringSubmatch(rawSrc); m != nil {
		return strings.ToLower(strings.TrimSpace(m[1]))
	}
	return "unsat"
}

// runZ3FormalSpec 调用本机 z3 求解器对 .smt2 关键逻辑规格执行 SMT 形式化证明并提取反例赋值
// 请求体
// absRoot 仓库根目录绝对路径
// relPath 规格相对仓库路径
// specPath .smt2 规格绝对路径
// specSHA 规格内容 SHA256 指纹
// timeoutSec 单文件求解超时秒数
// 响应体
// res 包含证明义务数与反例模型的形式化检查收据
func runZ3FormalSpec(absRoot, relPath, specPath, specSHA string, timeoutSec int) FormalSpecResult {
	// 1. 探测 PATH 上的 z3 二进制，缺失时按反假绿原则返回 BLOCKED
	res := FormalSpecResult{
		SpecPath:    relPath,
		SpecSHA256:  specSHA,
		Kind:        "z3",
		Engine:      "z3",
		InstallHint: "brew install z3 (或运行 bash scripts/install_verify_provers.sh)",
	}
	z3Bin, err := exec.LookPath("z3")
	if err != nil {
		res.Verdict = string(VerdictBlocked)
		res.MissingPrerequisite = "z3 CLI not found on PATH for " + relPath
		return res
	}
	rawBytes, rErr := os.ReadFile(specPath)
	if rErr != nil {
		res.Verdict = string(VerdictFail)
		res.FailureReason = "read smt2 spec failed: " + rErr.Error()
		return res
	}
	expected := detectZ3ExpectedStatus(string(rawBytes))

	// 2. 执行 z3 -smt2 求解并评估每一条 (check-sat) 证明义务
	args := []string{"-smt2", specPath}
	res.Command = z3Bin + " " + strings.Join(args, " ")
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutSec)*time.Second)
	defer cancel()
	t0 := time.Now()
	cmd := exec.CommandContext(ctx, z3Bin, args...)
	cmd.Dir = absRoot
	outBytes, runErr := cmd.CombinedOutput()
	res.DurationMS = time.Since(t0).Milliseconds()
	outStr := strings.TrimSpace(string(outBytes))
	res.RawOutput = truncateCodeOutput(outStr, 32<<10)

	verdict, obligations, reason, cex := evaluateZ3Output(outStr, expected, runErr)
	res.Verdict = string(verdict)
	res.StatesExplored = obligations
	if verdict == VerdictFail {
		res.FailureReason = reason
		res.Counterexample = cex
	} else if verdict == VerdictBlocked {
		res.MissingPrerequisite = reason
	}
	return res
}

// evaluateZ3Output 综合 Z3 标准输出中的求解状态、语法报错与预期模式判定证明结果
// 请求体
// outStr Z3 合并标准输出文本
// expected 期望求解结论（"unsat" 或 "sat"）
// runErr 子进程退出错误
// 响应体
// verdict 最终判定（PASS | FAIL | BLOCKED）
// obligations 已校验通过的 (check-sat) 义务数
// reason 失败或阻断原因说明
// cex 解析出的反例变量赋值步骤切片
func evaluateZ3Output(outStr, expected string, runErr error) (Verdict, int, string, []FormalCounterexampleStep) {
	// 1. 优先拦截 SMT-LIB2 语法/类型错误（排除因 unsat 后调用 get-model 产生的良性提示）
	var statuses []string
	var hardErrors []string
	for _, line := range strings.Split(outStr, "\n") {
		trimmed := strings.TrimSpace(line)
		low := strings.ToLower(trimmed)
		switch low {
		case "unsat", "sat", "unknown":
			statuses = append(statuses, low)
		default:
			if strings.HasPrefix(low, "(error ") || strings.HasPrefix(low, "error:") {
				if strings.Contains(low, "model is not available") && expected == "unsat" {
					continue
				}
				hardErrors = append(hardErrors, trimmed)
			}
		}
	}
	if len(hardErrors) > 0 {
		return VerdictFail, len(statuses), hardErrors[0], nil
	}

	// 2. 防空壳假绿：无任何 (check-sat) 结论时绝不判 PASS
	if len(statuses) == 0 {
		if runErr != nil {
			return VerdictFail, 0, extractFirstFailureLine(outStr, "z3 exited with error: "+runErr.Error()), nil
		}
		return VerdictBlocked, 0, "z3 spec emitted zero (check-sat) verdicts (add (check-sat) proof obligation)", nil
	}

	// 3. 逐条核对求解状态：默认反证法下 sat 代表发现反例 (FAIL)，unknown 代表未决 (BLOCKED)，全 unsat 代表得证 (PASS)
	want := strings.ToLower(strings.TrimSpace(expected))
	if want == "" {
		want = "unsat"
	}
	for idx, st := range statuses {
		if st == "unknown" {
			return VerdictBlocked, idx, "z3 returned unknown on obligation #" + strconvItoa(idx+1) + " (undecided or timed out)", nil
		}
		if want == "unsat" && st == "sat" {
			cex := parseZ3Counterexample(outStr)
			return VerdictFail, idx, "Z3 found counterexample (`sat` on negated invariant at check-sat #" + strconvItoa(idx+1) + ")", cex
		}
		if want == "sat" && st == "unsat" {
			return VerdictFail, idx, "Z3 proved constraints unsatisfiable (expected `sat` at check-sat #" + strconvItoa(idx+1) + ")", nil
		}
	}
	if runErr != nil && len(hardErrors) > 0 {
		return VerdictFail, len(statuses), hardErrors[0], nil
	}
	return VerdictPass, len(statuses), "", nil
}

// parseZ3Counterexample 从 Z3 的 (get-model) 或 (get-value) 输出中提取反例变量绑定映射
// 请求体
// outStr Z3 原始标准输出文本
// 响应体
// steps 单步结构化反例模型切片
func parseZ3Counterexample(outStr string) []FormalCounterexampleStep {
	// 1. 提取 (define-fun var () Sort val) 与 ((var val)) 两种标准 SMT-LIB2 反例格式
	bindings := map[string]string{}
	for _, m := range reZ3DefineFun.FindAllStringSubmatch(outStr, -1) {
		name := strings.TrimSpace(m[1])
		val := normalizeSMTLiteral(m[2])
		if name != "" && val != "" {
			bindings[name] = val
		}
	}
	for _, m := range reZ3GetValuePair.FindAllStringSubmatch(outStr, -1) {
		name := strings.TrimSpace(m[1])
		if name == "define-fun" || name == "error" || name == "model" {
			continue
		}
		if _, exists := bindings[name]; !exists {
			bindings[name] = normalizeSMTLiteral(m[2])
		}
	}
	if len(bindings) == 0 {
		return []FormalCounterexampleStep{{
			Index:   1,
			Action:  "z3-counterexample",
			Summary: "sat (add (get-model) after (check-sat) to inspect concrete variable assignments)",
		}}
	}
	return []FormalCounterexampleStep{{
		Index:   1,
		Action:  "z3-counterexample-model",
		State:   bindings,
		Summary: "counterexample assignment satisfying negated invariant",
	}}
}

// normalizeSMTLiteral 将 SMT-LIB2 负数表达式 (- 5) 等规整为紧凑可读字符串 -5
// 请求体
// raw SMT-LIB2 原始值片段
// 响应体
// clean 规整后的可读字面量字符串
func normalizeSMTLiteral(raw string) string {
	// 1. 折叠空白并将前缀负号 S-表达式 (- N) 化简为 -N
	compact := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if strings.HasPrefix(compact, "(- ") && strings.HasSuffix(compact, ")") {
		inner := strings.TrimSpace(compact[3 : len(compact)-1])
		if !strings.Contains(inner, " ") {
			return "-" + inner
		}
	}
	return compact
}

// strconvItoa 将非负小整数转换为十进制字符串（避免单为小序号额外引入重复转换分支）
// 请求体
// n 整数编号
// 响应体
// s 十进制字符串
func strconvItoa(n int) string {
	// 1. 处理零与正负十进制数字拼接
	if n == 0 {
		return "0"
	}
	neg := false
	if n < 0 {
		neg = true
		n = -n
	}
	var digits [20]byte
	pos := len(digits)
	for n > 0 {
		pos--
		digits[pos] = byte('0' + (n % 10))
		n /= 10
	}
	if neg {
		pos--
		digits[pos] = '-'
	}
	return string(digits[pos:])
}
