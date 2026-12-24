package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	reTLCStatesCount = regexp.MustCompile(`(\d+)\s+states?\s+generated,\s*(\d+)\s+distinct\s+states?\s+found`)
	reTLCStateHeader = regexp.MustCompile(`^State\s+(\d+):\s*(.*)$`)
	reClosureStates  = regexp.MustCompile(`状态空间=(\d+)`)
)

// FormalCheckOptions 描述执行形式化模型检查时的范围、工具与超时参数
type FormalCheckOptions struct {
	// RepoRoot 目标代码仓库根目录
	RepoRoot string
	// SpecPath 显式指定的单个形式化规格文件路径（为空时全仓自动发现）
	SpecPath string
	// APIClosurePath 可选显式指定的 API 闭包事实清单路径（*.api-closure.yaml|.json）
	APIClosurePath string
	// Tool 指定检查引擎（auto | tlc | apalache | quint | closure | z3）
	Tool string
	// ArtifactDir 可选产物输出目录（用于保存 Quint ITF 轨迹与原始日志）
	ArtifactDir string
	// TimeoutSec 单规格模型检查超时秒数（默认120秒）
	TimeoutSec int
}

// newFormalRunID 生成带 FM- 前缀的加密随机形式化验证批次ID
// 请求体
// 无
// 响应体
// id FM-前缀的16位十六进制批次ID
func newFormalRunID() string {
	// 1. 生成8字节安全随机数并编码为十六进制运行ID
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "FM-" + hex.EncodeToString(b[:])
}

// runFormalCheck 发现并执行仓库内 TLA+(.tla)、Quint(.qnt) 与业务闭环(.closure.yaml) 形式化模型检查
// 请求体
// opts 形式化模型检查控制选项
// 响应体
// report 包含状态数、反例轨迹与不可变指纹的汇总报告指针
// err 目录遍历或参数非法错误
func runFormalCheck(opts FormalCheckOptions) (*FormalCheckReport, error) {
	// 1. 解析目标仓库根目录并收集待验证的全部形式化规格文件
	absRoot := canonicalRepoRoot(nonEmpty(opts.RepoRoot, "."))
	toolPref := strings.ToLower(strings.TrimSpace(opts.Tool))
	if toolPref == "" {
		toolPref = "auto"
	}
	specs, err := discoverFormalSpecsWithTool(absRoot, opts.SpecPath, toolPref)
	if err != nil {
		return nil, err
	}
	timeoutSec := opts.TimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = 120
	}
	runID := newFormalRunID()
	artDir := opts.ArtifactDir
	if strings.TrimSpace(artDir) == "" {
		artDir = filepath.Join(absRoot, ".arc", "verify", "formal", runID)
	}
	scope := "repo_all"
	if strings.TrimSpace(opts.SpecPath) != "" {
		scope = "single_spec"
	}
	rep := &FormalCheckReport{
		RunID:            runID,
		RepoRoot:         absRoot,
		Scope:            scope,
		Verdict:          string(VerdictPass),
		SpecsFound:       len(specs),
		SourceCommit:     currentGitHead(absRoot),
		SourceTreeSHA256: sourceWorktreeDigestExcluding(absRoot, ""),
		CreatedAt:        nowUTC(),
	}
	if len(specs) == 0 {
		rep.Verdict = string(VerdictBlocked)
		missingMsg := "仓库未发现 *.tla / *.qnt / *.closure.yaml / *.smt2 形式化规格"
		if toolPref == "z3" {
			missingMsg = "仓库未发现 *.smt2 Z3 形式化证明文件"
		}
		rep.Results = []FormalSpecResult{{
			SpecPath:            absRoot,
			Kind:                "none",
			Engine:              "arc-formal-check",
			Verdict:             string(VerdictBlocked),
			MissingPrerequisite: missingMsg,
			InstallHint:         "使用 docs_scaffold.py init --kind z3|quint|tla|closure --domain <slug> 创建形式化规格",
		}}
		rep.BlockedCount = 1
		rep.ReceiptSHA256 = computeFormalReportSHA256(rep)
		return rep, nil
	}

	// 2. 逐个分发到对应引擎（Z3 / Quint / TLC / Apalache / check_closure.py）并汇总真实结果
	for _, specPath := range specs {
		// 先探测显式传入或同目录配对的 <stem>.api-closure.* 清单，透传给 check_closure.py 与零遗漏闸门
		manifestPath, mErr := findCompanionAPIClosureManifest(absRoot, specPath, opts.APIClosurePath)
		effectiveManifest := ""
		if mErr == nil {
			effectiveManifest = manifestPath
		}
		res := executeSingleFormalSpec(absRoot, specPath, toolPref, artDir, effectiveManifest, timeoutSec)
		rep.Results = append(rep.Results, res)
		switch Verdict(res.Verdict) {
		case VerdictPass:
			rep.ProofsVerified++
		case VerdictFail:
			rep.ProofsFailed++
		default:
			rep.BlockedCount++
		}
		if mErr != nil {
			rep.Results = append(rep.Results, FormalSpecResult{
				SpecPath:            res.SpecPath + "#closure-gate",
				SpecSHA256:          res.SpecSHA256,
				Kind:                "closure_gate",
				Engine:              "arc-formal-gate-closure",
				Verdict:             string(VerdictBlocked),
				MissingPrerequisite: mErr.Error(),
			})
			rep.BlockedCount++
			continue
		}
		if manifestPath != "" {
			gateRep, gErr := evaluateClosureCompletenessGate(ClosureGateOptions{
				RepoRoot:     absRoot,
				ManifestPath: manifestPath,
				SpecPath:     specPath,
			})
			if gErr != nil {
				rep.Results = append(rep.Results, FormalSpecResult{
					SpecPath:      res.SpecPath + "#closure-gate",
					SpecSHA256:    res.SpecSHA256,
					Kind:          "closure_gate",
					Engine:        "arc-formal-gate-closure",
					Verdict:       string(VerdictFail),
					FailureReason: gErr.Error(),
				})
				rep.ProofsFailed++
			} else {
				gateRes := FormalSpecResult{
					SpecPath:       res.SpecPath + "#closure-gate",
					SpecSHA256:     gateRep.ManifestSHA256,
					Kind:           "closure_gate",
					Engine:         "arc-formal-gate-closure",
					Verdict:        string(VerdictPass),
					StatesExplored: gateRep.TotalObligations,
				}
				if gateRep.Verdict != string(VerdictPass) {
					gateRes.Verdict = string(VerdictFail)
					firstMsg := gateRep.Verdict
					if len(gateRep.Gaps) > 0 {
						g := gateRep.Gaps[0]
						firstMsg = fmt.Sprintf("%s [%s/%s] %s: %s", gateRep.Verdict, g.Classification, g.Category, g.Target, g.Detail)
					}
					gateRes.FailureReason = firstMsg
					rep.ProofsFailed++
				} else {
					rep.ProofsVerified++
				}
				rep.Results = append(rep.Results, gateRes)
			}
		}
	}
	switch {
	case rep.ProofsFailed > 0:
		rep.Verdict = string(VerdictFail)
	case rep.BlockedCount > 0:
		rep.Verdict = string(VerdictBlocked)
	default:
		rep.Verdict = string(VerdictPass)
	}
	rep.ReceiptSHA256 = computeFormalReportSHA256(rep)
	return rep, nil
}

// discoverFormalSpecs 自动发现仓库或显式路径下的 .tla、.qnt 与 .closure.yaml 规格文件
// 请求体
// absRoot 仓库绝对路径
// explicitSpec 显式指定的单文件路径（可为空）
// 响应体
// specs 按路径字典序排列的规格绝对路径切片
// err 显式文件不存在或遍历失败错误
func discoverFormalSpecs(absRoot, explicitSpec string) ([]string, error) {
	// 1. 默认按 auto 策略发现全仓形式化规格
	return discoverFormalSpecsWithTool(absRoot, explicitSpec, "auto")
}

// discoverFormalSpecsWithTool 按指定工具过滤策略发现仓库或显式路径下的形式化规格文件
// 请求体
// absRoot 仓库绝对路径
// explicitSpec 显式指定的单文件路径（可为空）
// toolPref 工具偏好（z3 时仅采集 .smt2；其余采集全量形式化规格）
// 响应体
// specs 按路径字典序排列的规格绝对路径切片
// err 显式文件不存在或遍历失败错误
func discoverFormalSpecsWithTool(absRoot, explicitSpec, toolPref string) ([]string, error) {
	// 1. 显式指定单文件时直接校验存在性并返回
	if strings.TrimSpace(explicitSpec) != "" {
		p := explicitSpec
		if !filepath.IsAbs(p) {
			p = filepath.Join(absRoot, p)
		}
		absP, err := filepath.Abs(p)
		if err != nil {
			return nil, err
		}
		if _, err := os.Stat(absP); err != nil {
			return nil, fmt.Errorf("formal spec not found %s: %w", absP, err)
		}
		return []string{absP}, nil
	}

	// 2. 全仓遍历排除构建缓存与归档目录，收集 .tla / .qnt / .closure.yaml / .smt2
	var specs []string
	skipDirs := map[string]bool{
		".git": true, "node_modules": true, "dist": true, "build": true,
		"vendor": true, ".arc": true, ".venv": true, "target": true,
		"__pycache__": true, "archive": true,
	}
	onlyZ3 := strings.EqualFold(strings.TrimSpace(toolPref), "z3")
	onlyProtocol := strings.EqualFold(strings.TrimSpace(toolPref), "protocol")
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
		low := strings.ToLower(d.Name())
		if strings.HasSuffix(low, ".api-closure.yaml") || strings.HasSuffix(low, ".api-closure.yml") {
			return nil
		}
		if onlyZ3 {
			if strings.HasSuffix(low, ".smt2") {
				specs = append(specs, path)
			}
			return nil
		}
		if strings.HasSuffix(low, ".tla") || strings.HasSuffix(low, ".qnt") ||
			strings.HasSuffix(low, ".closure.yaml") || strings.HasSuffix(low, ".closure.yml") ||
			(!onlyProtocol && strings.HasSuffix(low, ".smt2")) {
			specs = append(specs, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(specs)
	return specs, nil
}

// findCompanionAPIClosureManifest 查找显式指定或与形式化规格同目录配对的 <stem>.api-closure.* 清单
// 请求体
// absRoot 仓库根目录绝对路径
// specPath 形式化规格绝对路径
// explicitManifest 显式传入的 --api-closure 清单路径（可为空）
// 响应体
// manifestPath 命中的清单绝对路径（无配对清单为空）
// err 显式指定清单不存在错误
func findCompanionAPIClosureManifest(absRoot, specPath, explicitManifest string) (string, error) {
	// 1. 显式指定时强制校验存在性
	if strings.TrimSpace(explicitManifest) != "" {
		resolved := resolvePathUnder(absRoot, explicitManifest)
		if _, err := os.Stat(resolved); err != nil {
			return "", fmt.Errorf("api-closure manifest not found %s: %w", resolved, err)
		}
		return resolved, nil
	}
	// 2. 自动探测同目录同域前缀的 <stem>.api-closure.(yaml|yml|json)
	dir := filepath.Dir(specPath)
	base := filepath.Base(specPath)
	low := strings.ToLower(base)
	stem := base
	switch {
	case strings.HasSuffix(low, ".closure.yaml"):
		stem = base[:len(base)-len(".closure.yaml")]
	case strings.HasSuffix(low, ".closure.yml"):
		stem = base[:len(base)-len(".closure.yml")]
	case strings.HasSuffix(low, ".qnt"):
		stem = base[:len(base)-len(".qnt")]
	case strings.HasSuffix(low, ".tla"):
		stem = base[:len(base)-len(".tla")]
	case strings.HasSuffix(low, ".smt2"):
		stem = base[:len(base)-len(".smt2")]
	default:
		return "", nil
	}
	for _, ext := range []string{".api-closure.yaml", ".api-closure.yml", ".api-closure.json"} {
		cand := filepath.Join(dir, stem+ext)
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand, nil
		}
	}
	return "", nil
}

// executeSingleFormalSpec 按文件扩展名与工具偏好调度真实模型检查器并解析状态数与反例
// 请求体
// absRoot 仓库绝对路径
// specPath 规格绝对路径
// toolPref 指定引擎偏好（auto | tlc | apalache | quint | closure）
// artDir 产物目录路径
// manifestPath 配对或显式传入的 API 闭包清单路径（可为空）
// timeoutSec 执行超时秒数
// 响应体
// res 单规格形式化检查收据
func executeSingleFormalSpec(absRoot, specPath, toolPref, artDir, manifestPath string, timeoutSec int) FormalSpecResult {
	// 1. 计算相对路径与规格内容SHA256指纹
	relPath := specPath
	if r, err := filepath.Rel(absRoot, specPath); err == nil {
		relPath = filepath.ToSlash(r)
	}
	rawBytes, rErr := os.ReadFile(specPath)
	specSHA := ""
	if rErr == nil {
		specSHA = sha256Hex(rawBytes)
	}
	low := strings.ToLower(specPath)
	switch {
	case strings.HasSuffix(low, ".closure.yaml") || strings.HasSuffix(low, ".closure.yml"):
		return runClosureFormalSpec(absRoot, relPath, specPath, specSHA, artDir, manifestPath, timeoutSec)
	case strings.HasSuffix(low, ".qnt"):
		return runQuintFormalSpec(absRoot, relPath, specPath, specSHA, artDir, timeoutSec)
	case strings.HasSuffix(low, ".tla"):
		return runTLAFormalSpec(absRoot, relPath, specPath, specSHA, toolPref, artDir, timeoutSec)
	case strings.HasSuffix(low, ".smt2"):
		return runZ3FormalSpec(absRoot, relPath, specPath, specSHA, timeoutSec)
	default:
		return FormalSpecResult{
			SpecPath:            relPath,
			SpecSHA256:          specSHA,
			Kind:                "unknown",
			Engine:              "arc-formal-check",
			Verdict:             string(VerdictBlocked),
			MissingPrerequisite: "unsupported formal spec extension: " + filepath.Ext(specPath),
		}
	}
}

// runClosureFormalSpec 调用增强版 check_closure.py 执行 R1-R23 静态与状态空间模型检查
// 请求体
// absRoot 仓库根目录
// relPath 规格相对路径
// specPath 规格绝对路径
// specSHA 规格SHA256指纹
// artDir 产物目录路径（隔离报告与状态文件避免污染工作树）
// manifestPath 配对或显式传入的 API 闭包清单路径（非空时透传 --api-closure）
// timeoutSec 执行超时秒数
// 响应体
// res 业务闭环模型检查收据
func runClosureFormalSpec(absRoot, relPath, specPath, specSHA, artDir, manifestPath string, timeoutSec int) FormalSpecResult {
	// 1. 定位 check_closure.py 脚本（优先当前仓库，其次 ARC_SKILLS_DIR / Magpie Library / 遗留全局技能池）
	res := FormalSpecResult{
		SpecPath:   relPath,
		SpecSHA256: specSHA,
		Kind:       "closure",
		Engine:     "check_closure",
	}
	scriptPath := locateCheckClosureScript(absRoot)
	if scriptPath == "" {
		res.Verdict = string(VerdictBlocked)
		res.MissingPrerequisite = "check_closure.py not found in repository, ARC_SKILLS_DIR, Magpie Library, or ~/.agents/skills/arc-plan/scripts/"
		res.InstallHint = "将 skills/arc-plan/scripts/check_closure.py 放入目标仓，或通过 Magpie Library 挂载 arc-plan"
		return res
	}
	pyBin, err := exec.LookPath("python3")
	if err != nil {
		res.Verdict = string(VerdictBlocked)
		res.MissingPrerequisite = "python3 not found on PATH"
		res.InstallHint = "安装 Python 3.8+"
		return res
	}

	// 2. 运行 check_closure.py check --json 并将报告/状态文件隔离写入 artDir，避免污染目标工作树
	_ = os.MkdirAll(artDir, 0o755)
	baseTag := sanitizeNS(filepath.Base(specPath))
	reportOut := filepath.Join(artDir, baseTag+"-report.md")
	statusOut := filepath.Join(artDir, baseTag+"-status.json")
	cmdArgs := []string{scriptPath, "check", "--json", "--report", reportOut, "--status", statusOut}
	if strings.TrimSpace(manifestPath) != "" {
		cmdArgs = append(cmdArgs, "--api-closure", manifestPath)
	}
	cmdArgs = append(cmdArgs, specPath)
	res.Command = "python3 " + strings.Join(cmdArgs, " ")
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutSec)*time.Second)
	defer cancel()
	t0 := time.Now()
	cmd := exec.CommandContext(ctx, pyBin, cmdArgs...)
	cmd.Dir = absRoot
	outBytes, runErr := cmd.CombinedOutput()
	res.DurationMS = time.Since(t0).Milliseconds()
	outStr := strings.TrimSpace(string(outBytes))
	res.RawOutput = truncateCodeOutput(outStr, 32<<10)
	if m := reClosureStates.FindStringSubmatch(outStr); m != nil {
		res.StatesExplored, _ = strconv.Atoi(m[1])
	}
	if runErr == nil {
		res.Verdict = string(VerdictPass)
		return res
	}
	res.Verdict = string(VerdictFail)
	res.FailureReason = extractFirstFailureLine(outStr, "closure model check failed")
	res.Counterexample = parseClosureCounterexamples(outStr)
	return res
}

// runQuintFormalSpec 调用 Quint CLI 对 .qnt 规格执行类型检查与模型验证并解析 ITF 反例轨迹
// 请求体
// absRoot 仓库根目录
// relPath 规格相对路径
// specPath 规格绝对路径
// specSHA 规格SHA256指纹
// artDir 产物目录路径
// timeoutSec 执行超时秒数
// 响应体
// res Quint 模型检查收据
func runQuintFormalSpec(absRoot, relPath, specPath, specSHA, artDir string, timeoutSec int) FormalSpecResult {
	// 1. 探测 quint 二进制，缺失时诚实报 BLOCKED
	res := FormalSpecResult{
		SpecPath:    relPath,
		SpecSHA256:  specSHA,
		Kind:        "quint",
		Engine:      "quint",
		InstallHint: "npm install -g @informalsystems/quint",
	}
	quintBin, err := exec.LookPath("quint")
	if err != nil {
		res.Verdict = string(VerdictBlocked)
		res.MissingPrerequisite = "quint CLI not found on PATH for " + relPath
		return res
	}
	_ = os.MkdirAll(artDir, 0o755)
	itfPath := filepath.Join(artDir, sanitizeNS(strings.TrimSuffix(filepath.Base(specPath), ".qnt"))+".itf.json")
	res.ITFTracePath = itfPath
	rawSrc, _ := os.ReadFile(specPath)
	qArgs := buildQuintVerifyArgs(specPath, itfPath, string(rawSrc))
	res.Command = "quint " + strings.Join(qArgs, " ")

	// 2. 执行 quint verify 并在失败时解析生成的 ITF JSON 反例轨迹
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutSec)*time.Second)
	defer cancel()
	t0 := time.Now()
	cmd := exec.CommandContext(ctx, quintBin, qArgs...)
	cmd.Dir = absRoot
	outBytes, runErr := cmd.CombinedOutput()
	res.DurationMS = time.Since(t0).Milliseconds()
	outStr := strings.TrimSpace(string(outBytes))
	res.RawOutput = truncateCodeOutput(outStr, 32<<10)
	if runErr == nil {
		res.Verdict = string(VerdictPass)
		return res
	}
	res.Verdict = string(VerdictFail)
	res.FailureReason = extractFirstFailureLine(outStr, "quint verify reported invariant/temporal violation")
	if steps, pErr := parseITFTraceFile(itfPath); pErr == nil && len(steps) > 0 {
		res.Counterexample = steps
	}
	return res
}

// buildQuintVerifyArgs 根据 .qnt 源码声明自动组装 --main、--invariant 与 --temporal 校验参数
// 请求体
// specPath .qnt 规格绝对路径
// itfPath ITF 反例输出路径
// rawSrc .qnt 源码文本
// 响应体
// args 传给 quint CLI 的完整参数切片
func buildQuintVerifyArgs(specPath, itfPath, rawSrc string) []string {
	// 1. 剥离注释后提取主模块名、safetyInv 不变量与全部 temporal 活性属性
	clean := stripFormalComments(rawSrc)
	args := []string{"verify", "--out-itf=" + itfPath}
	reMod := regexp.MustCompile(`(?m)^\s*module\s+([A-Za-z_][A-Za-z0-9_]*)\s*\{`)
	if m := reMod.FindStringSubmatch(clean); m != nil && m[1] != "" {
		stem := strings.TrimSuffix(filepath.Base(specPath), filepath.Ext(specPath))
		if m[1] != stem {
			args = append(args, "--main="+m[1])
		}
	}
	reSafety := regexp.MustCompile(`\b(?:val|def|invariant)\s+safetyInv\b`)
	reConserve := regexp.MustCompile(`\b(?:val|def|invariant)\s+conservationInv\b`)
	reTopInv := regexp.MustCompile(`(?m)^\s*(?:pure\s+)?(?:val|def)\s+([A-Za-z_][A-Za-z0-9_]*Inv)\b`)
	if reSafety.MatchString(clean) {
		args = append(args, "--invariant=safetyInv")
	} else if reConserve.MatchString(clean) {
		args = append(args, "--invariant=conservationInv")
	} else {
		var customInvs []string
		for _, im := range reTopInv.FindAllStringSubmatch(clean, -1) {
			name := strings.TrimSpace(im[1])
			if name != "" {
				customInvs = appendUniqueStr(customInvs, name)
			}
		}
		if len(customInvs) > 1 {
			var filtered []string
			for _, name := range customInvs {
				if name != "varBoundsInv" {
					filtered = append(filtered, name)
				}
			}
			if len(filtered) > 0 {
				customInvs = filtered
			}
		}
		if len(customInvs) > 0 {
			args = append(args, "--invariant="+strings.Join(customInvs, ","))
		}
	}
	var temporals []string
	for _, tm := range reQntTemporalDef.FindAllStringSubmatch(clean, -1) {
		name := strings.TrimSpace(tm[1])
		if name != "" {
			temporals = appendUniqueStr(temporals, name)
		}
	}
	if len(temporals) > 0 {
		args = append(args, "--temporal="+strings.Join(temporals, ","))
	}
	args = append(args, specPath)
	return args
}

// resolveOrSynthesizeTLAConfig 查找同目录 .cfg，缺失但 .tla 含 Spec/SafetyInv 时在产物目录自动合成配对 .cfg
// 请求体
// specPath .tla 规格绝对路径
// artDir 产物隔离目录路径
// 响应体
// cfgPath 可用的 .cfg 文件路径
// ok 是否存在或成功合成 .cfg
func resolveOrSynthesizeTLAConfig(specPath, artDir string) (string, bool) {
	// 1. 优先复用与 .tla 同目录同名的 .cfg
	cfgPath := strings.TrimSuffix(specPath, filepath.Ext(specPath)) + ".cfg"
	if _, err := os.Stat(cfgPath); err == nil {
		return cfgPath, true
	}
	rawBytes, err := os.ReadFile(specPath)
	if err != nil {
		return "", false
	}
	clean := stripFormalComments(string(rawBytes))
	hasSpec := regexp.MustCompile(`(?m)^\s*Spec\s*==`).MatchString(clean)
	hasInit := regexp.MustCompile(`(?m)^\s*Init\s*==`).MatchString(clean)
	hasNext := regexp.MustCompile(`(?m)^\s*Next\s*==`).MatchString(clean)
	if !hasSpec && !(hasInit && hasNext) {
		return "", false
	}
	var cfgLines []string
	if hasSpec {
		cfgLines = append(cfgLines, "SPECIFICATION Spec")
	} else {
		cfgLines = append(cfgLines, "INIT Init", "NEXT Next")
	}
	hasCheck := false
	if regexp.MustCompile(`(?m)^\s*SafetyInv\s*==`).MatchString(clean) {
		cfgLines = append(cfgLines, "INVARIANT SafetyInv")
		hasCheck = true
	}
	if regexp.MustCompile(`(?m)^\s*ConservationInv\s*==`).MatchString(clean) {
		cfgLines = append(cfgLines, "INVARIANT ConservationInv")
		hasCheck = true
	}
	if regexp.MustCompile(`(?m)^\s*TypeOK\s*==`).MatchString(clean) {
		cfgLines = append(cfgLines, "INVARIANT TypeOK")
		hasCheck = true
	}
	if regexp.MustCompile(`(?m)^\s*EventuallyComplete\s*==`).MatchString(clean) {
		cfgLines = append(cfgLines, "PROPERTY EventuallyComplete")
		hasCheck = true
	}
	reLive := regexp.MustCompile(`(?m)^\s*(Live_[A-Za-z0-9_]+)\s*==`)
	var liveProps []string
	for _, lm := range reLive.FindAllStringSubmatch(clean, -1) {
		liveProps = appendUniqueStr(liveProps, lm[1])
	}
	for _, lp := range liveProps {
		cfgLines = append(cfgLines, "PROPERTY "+lp)
		hasCheck = true
	}
	if !hasCheck {
		return "", false
	}
	targetDir := artDir
	if strings.TrimSpace(targetDir) == "" {
		targetDir = filepath.Dir(specPath)
	}
	_ = os.MkdirAll(targetDir, 0o755)
	autoCfg := filepath.Join(targetDir, sanitizeNS(strings.TrimSuffix(filepath.Base(specPath), filepath.Ext(specPath)))+".cfg")
	if wErr := os.WriteFile(autoCfg, []byte(strings.Join(cfgLines, "\n")+"\n"), 0o644); wErr != nil {
		return "", false
	}
	return autoCfg, true
}

// runTLAFormalSpec 调用 TLC 或 Apalache 对 .tla 规格执行穷举/符号模型检查并提取反例状态序列
// 请求体
// absRoot 仓库根目录
// relPath 规格相对路径
// specPath 规格绝对路径
// specSHA 规格SHA256指纹
// toolPref 引擎偏好（auto | tlc | apalache）
// artDir 产物隔离目录路径
// timeoutSec 执行超时秒数
// 响应体
// res TLA+ 模型检查收据
func runTLAFormalSpec(absRoot, relPath, specPath, specSHA, toolPref, artDir string, timeoutSec int) FormalSpecResult {
	// 1. 按偏好探测 apalache-mc、tlc 或 TLA2TOOLS_JAR + java，并自动定位或合成配对 .cfg
	res := FormalSpecResult{
		SpecPath:    relPath,
		SpecSHA256:  specSHA,
		Kind:        "tla",
		InstallHint: "运行 bash scripts/install_verify_provers.sh 安装 tlc (tla2tools.jar)，或配置 TLA2TOOLS_JAR / apalache-mc",
	}
	cfgPath, hasCfg := resolveOrSynthesizeTLAConfig(specPath, artDir)

	var bin string
	var args []string
	if toolPref == "apalache" {
		if p, err := exec.LookPath("apalache-mc"); err == nil {
			res.Engine = "apalache"
			bin = p
			args = []string{"check", specPath}
		}
	}
	if bin == "" && toolPref != "apalache" {
		if p, err := exec.LookPath("tlc"); err == nil {
			res.Engine = "tlc"
			bin = p
			if hasCfg {
				args = []string{"-config", cfgPath, specPath}
			} else {
				args = []string{specPath}
			}
		} else if jar := strings.TrimSpace(os.Getenv("TLA2TOOLS_JAR")); jar != "" {
			if jp, jErr := exec.LookPath("java"); jErr == nil {
				res.Engine = "tlc"
				bin = jp
				args = []string{"-XX:+UseParallelGC", "-cp", jar, "tlc2.TLC"}
				if hasCfg {
					args = append(args, "-config", cfgPath)
				}
				args = append(args, specPath)
			}
		}
	}
	if bin == "" && toolPref == "auto" {
		if p, err := exec.LookPath("apalache-mc"); err == nil {
			res.Engine = "apalache"
			bin = p
			args = []string{"check", specPath}
		}
	}
	if bin == "" {
		res.Engine = "tlc"
		res.Verdict = string(VerdictBlocked)
		res.MissingPrerequisite = "tlc / TLA2TOOLS_JAR / apalache-mc not found on PATH for " + relPath
		return res
	}

	// 2. 运行模型检查器、采集状态空间计数与反例轨迹
	res.Command = bin + " " + strings.Join(args, " ")
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutSec)*time.Second)
	defer cancel()
	t0 := time.Now()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = filepath.Dir(specPath)
	outBytes, runErr := cmd.CombinedOutput()
	res.DurationMS = time.Since(t0).Milliseconds()
	outStr := strings.TrimSpace(string(outBytes))
	res.RawOutput = truncateCodeOutput(outStr, 32<<10)
	if m := reTLCStatesCount.FindStringSubmatch(outStr); m != nil {
		res.StatesExplored, _ = strconv.Atoi(m[2])
	}
	if runErr == nil && !strings.Contains(outStr, "Error: Invariant") && !strings.Contains(outStr, "Temporal properties were violated") {
		res.Verdict = string(VerdictPass)
		return res
	}
	res.Verdict = string(VerdictFail)
	res.FailureReason = extractFirstFailureLine(outStr, "TLC/Apalache model check failed")
	res.Counterexample = parseTLCCounterexample(outStr)
	return res
}

// locateCheckClosureScript 按仓库本地优先、ARC_SKILLS_DIR / Magpie Library / 全局技能池其次的顺序定位 check_closure.py
// 请求体
// absRoot 仓库绝对路径
// 响应体
// path 找到的脚本绝对路径（未找到返回空串）
func locateCheckClosureScript(absRoot string) string {
	// 1. 依次检查目标仓、当前工作目录、ARC_SKILLS_DIR、Magpie Library 与遗留 ~/.agents/skills 池
	home, _ := os.UserHomeDir()
	candidates := []string{
		filepath.Join(absRoot, "skills", "arc-plan", "scripts", "check_closure.py"),
		filepath.Join("skills", "arc-plan", "scripts", "check_closure.py"),
	}
	if envDir := strings.TrimSpace(os.Getenv("ARC_SKILLS_DIR")); envDir != "" {
		candidates = append(candidates, filepath.Join(envDir, "arc-plan", "scripts", "check_closure.py"))
	}
	if home != "" {
		candidates = append(candidates,
			filepath.Join(home, ".config", "magpie", "library", "skills", "arc-plan", "scripts", "check_closure.py"),
			filepath.Join(home, ".agents", "skills", "arc-plan", "scripts", "check_closure.py"),
		)
	}
	for _, cand := range candidates {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			if abs, aErr := filepath.Abs(cand); aErr == nil {
				return abs
			}
			return cand
		}
	}
	return ""
}

// parseTLCCounterexample 从 TLC 标准输出中解析 State 1..N 反例状态步骤序列
// 请求体
// output TLC 合并标准输出文本
// 响应体
// steps 结构化反例步骤切片
func parseTLCCounterexample(output string) []FormalCounterexampleStep {
	// 1. 逐行识别 State N: 头与 /\ var = val 状态赋值行
	var steps []FormalCounterexampleStep
	var cur *FormalCounterexampleStep
	flush := func() {
		if cur != nil {
			steps = append(steps, *cur)
			cur = nil
		}
	}
	for _, rawLine := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(rawLine)
		if m := reTLCStateHeader.FindStringSubmatch(trimmed); m != nil {
			flush()
			idx, _ := strconv.Atoi(m[1])
			cur = &FormalCounterexampleStep{
				Index:   idx,
				Action:  strings.TrimSpace(m[2]),
				State:   map[string]string{},
				Summary: trimmed,
			}
			continue
		}
		if cur != nil && strings.HasPrefix(trimmed, "/\\") {
			assign := strings.TrimSpace(strings.TrimPrefix(trimmed, "/\\"))
			if eq := strings.Index(assign, "="); eq > 0 {
				k := strings.TrimSpace(assign[:eq])
				v := strings.TrimSpace(assign[eq+1:])
				cur.State[k] = v
			}
		} else if cur != nil && trimmed == "" {
			flush()
		}
	}
	flush()
	return steps
}

// parseClosureCounterexamples 从 check_closure.py 输出行中提取反例路径步骤
// 请求体
// output check_closure.py 输出文本
// 响应体
// steps 结构化反例步骤切片
func parseClosureCounterexamples(output string) []FormalCounterexampleStep {
	// 1. 扫描包含 "反例：" 的输出行构造结构化反例条目
	var steps []FormalCounterexampleStep
	idx := 0
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "反例：") {
			idx++
			steps = append(steps, FormalCounterexampleStep{
				Index:   idx,
				Summary: strings.TrimPrefix(trimmed, "反例："),
			})
		}
	}
	return steps
}

// parseITFTraceFile 解析 Quint / Apalache 产出的标准 ITF JSON 轨迹文件为强类型步骤序列
// 请求体
// path ITF JSON 文件路径
// 响应体
// steps 解析出的反例状态步骤切片
// err 文件读取或JSON解码失败错误
func parseITFTraceFile(path string) ([]FormalCounterexampleStep, error) {
	// 1. 使用强类型 FactMap 反序列化 ITF states 数组（零 any/interface{}）
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Vars   []string  `json:"vars"`
		States []FactMap `json:"states"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	steps := make([]FormalCounterexampleStep, 0, len(doc.States))
	for i, st := range doc.States {
		stateMap := map[string]string{}
		for k, v := range st {
			if strings.HasPrefix(k, "#") {
				continue
			}
			stateMap[k] = formatFactValueBrief(v)
		}
		steps = append(steps, FormalCounterexampleStep{
			Index: i + 1,
			State: stateMap,
		})
	}
	return steps, nil
}

// formatFactValueBrief 将强类型 FactValue 渲染为简洁可读字符串
// 请求体
// fv 强类型事实值结构体
// 响应体
// text 渲染后的字符串表达
func formatFactValueBrief(fv FactValue) string {
	// 1. 按 FactValue 的确定性类型枚举输出对应文本表示
	switch fv.Kind {
	case FactKindString:
		return fv.StrVal
	case FactKindBool:
		if fv.BoolVal {
			return "true"
		}
		return "false"
	case FactKindInt:
		return strconv.FormatInt(fv.IntVal, 10)
	case FactKindFloat:
		return strconv.FormatFloat(fv.FloatVal, 'f', -1, 64)
	case FactKindNull:
		return "null"
	default:
		b, err := json.Marshal(fv)
		if err != nil {
			return ""
		}
		return string(b)
	}
}

// extractFirstFailureLine 从工具合并输出中提取最具代表性的首条错误说明行
// 请求体
// output 原始工具合并输出
// fallback 无命中行时的默认错误文本
// 响应体
// line 提取的失败摘要行
func extractFirstFailureLine(output, fallback string) string {
	// 1. 优先匹配含 Error / [ERROR] / violated / failed 的首行
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		low := strings.ToLower(trimmed)
		if strings.Contains(low, "error:") || strings.Contains(trimmed, "[ERROR]") ||
			strings.Contains(low, "violated") || strings.Contains(low, "violation") ||
			strings.Contains(low, "counterexample") {
			return trimmed
		}
	}
	return fallback
}

// computeFormalReportSHA256 清空自身指纹后计算形式化验证报告的确定性SHA256摘要
// 请求体
// rep 形式化验证报告指针
// 响应体
// digest 64位十六进制SHA256摘要
func computeFormalReportSHA256(rep *FormalCheckReport) string {
	// 1. 复制报告并置空易变字段后计算SHA256
	cp := *rep
	cp.ReceiptSHA256 = ""
	raw, _ := json.Marshal(cp)
	return sha256Hex(raw)
}

// renderFormalCheckMarkdown 将形式化模型检查报告渲染为AI可读Markdown
// 请求体
// rep 形式化验证汇总报告指针
// 响应体
// md 渲染完成的Markdown文本
func renderFormalCheckMarkdown(rep *FormalCheckReport) string {
	// 1. 输出汇总头、证明计数与各规格明细/反例轨迹
	var b strings.Builder
	fmt.Fprintf(&b, "## Formal Verification Report `%s`: **%s**\n\n", rep.RunID, rep.Verdict)
	fmt.Fprintf(&b, "- Specs: **%d** · Verified: **%d** · Failed: **%d** · Blocked: **%d**\n\n",
		rep.SpecsFound, rep.ProofsVerified, rep.ProofsFailed, rep.BlockedCount)
	for _, r := range rep.Results {
		fmt.Fprintf(&b, "### `%s` (%s / %s) — **%s** (%dms)\n", r.SpecPath, r.Kind, r.Engine, r.Verdict, r.DurationMS)
		if r.StatesExplored > 0 {
			fmt.Fprintf(&b, "- States Explored: **%d**\n", r.StatesExplored)
		}
		if r.FailureReason != "" {
			fmt.Fprintf(&b, "- Failure: **%s**\n", r.FailureReason)
		}
		if r.MissingPrerequisite != "" {
			fmt.Fprintf(&b, "- Missing Prerequisite: **%s** (install: `%s`)\n", r.MissingPrerequisite, r.InstallHint)
		}
		for _, step := range r.Counterexample {
			fmt.Fprintf(&b, "  - Step %d: `%s` %v\n", step.Index, nonEmpty(step.Action, step.Summary), step.State)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// errFormalSpecNotFound 供外部校验的标准哨兵错误
var errFormalSpecNotFound = errors.New("formal specification not found")
