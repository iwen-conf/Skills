package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var htmlUnescaper = strings.NewReplacer(
	`\u003c`, `<`,
	`\u003e`, `>`,
	`\u0026`, `&`,
)

// cliUsageError 封装命令行标志解析错误以保留标准退出码2并写入遥测日志
type cliUsageError struct {
	// err 原始标志解析错误（用于单行脱敏遥测记录）
	err error
	// detail 包含用法说明的完整错误输出文本
	detail string
}

// Error 返回原始标志解析错误的单行摘要文本
// 请求体
// 无
// 响应体
// msg 单行错误消息字符串
func (e *cliUsageError) Error() string {
	// 1. 判空防护并返回底层标志错误描述
	if e == nil || e.err == nil {
		return "invalid command flags"
	}
	return e.err.Error()
}

// Unwrap 暴露底层标志解析错误以支持 errors.Is 与 errors.As 判定
// 请求体
// 无
// 响应体
// err 底层原始错误
func (e *cliUsageError) Unwrap() error {
	// 1. 返回封装的原始错误实例
	if e == nil {
		return nil
	}
	return e.err
}

// subFlagSet 绑定采用 ContinueOnError 策略的子命令 FlagSet 与诊断输出缓冲
type subFlagSet struct {
	// subcmd 规范化子命令名称（用于渲染自解释帮助与错误纠偏卡片）
	subcmd string
	// fl 标准库 FlagSet 实例（使用 ContinueOnError 避免绕过遥测落盘直接 os.Exit）
	fl *flag.FlagSet
	// buf 捕获标准库输出的错误与用法说明缓冲
	buf bytes.Buffer
}

// newSubFlagSet 创建统一命名且带 AI 自解释 Usage 卡片的子命令标志集，确保参数错误落盘至 usage.jsonl
// 请求体
// subcmd 子命令名称（如 files、search）
// 响应体
// s 绑定错误缓冲与自解释 Usage 的子命令标志集指针
func newSubFlagSet(subcmd string) *subFlagSet {
	// 1. 以公开命令前缀初始化 ContinueOnError 标志集并挂载含位置参数与分流提示的 Usage
	s := &subFlagSet{
		subcmd: subcmd,
		fl:     flag.NewFlagSet("arc idx "+subcmd, flag.ContinueOnError),
	}
	s.fl.SetOutput(&s.buf)
	s.fl.Usage = func() {
		_, _ = s.buf.WriteString("\n" + renderSubcommandHelp(subcmd, s.fl))
	}
	return s
}

// usageError 生成携带单行错误摘要与完整自解释 Usage 卡片的退出码2错误
// 请求体
// msg 单行参数或位置参数缺失错误原因
// 响应体
// err 封装完整自解释帮助卡片的 cliUsageError
func (s *subFlagSet) usageError(msg string) error {
	// 1. 保留简短原始错误供 usage.jsonl 遥测记录，同时在终端打印完整语法、示例与分流指引
	rawErr := errors.New(msg)
	detail := strings.TrimSpace(msg + "\n\n" + renderSubcommandHelp(s.subcmd, s.fl))
	return &cliUsageError{err: rawErr, detail: detail}
}

// wrapParseErr 将标准库标志解析错误归一为帮助请求或带退出码2的 cliUsageError
// 请求体
// err fl.Parse 返回的原始错误
// 响应体
// wrapped 归一化后的错误（帮助请求打印至标准输出并返回 flag.ErrHelp）
func (s *subFlagSet) wrapParseErr(err error) error {
	// 1. 无错误直接放行；遇到 -h/--help 时将捕获的自解释用法卡片写至标准输出并返回 flag.ErrHelp
	if err == nil {
		return nil
	}
	if errors.Is(err, flag.ErrHelp) {
		out := strings.TrimLeft(s.buf.String(), "\n")
		if out == "" {
			out = renderSubcommandHelp(s.subcmd, s.fl)
		}
		_, _ = os.Stdout.WriteString(out)
		return flag.ErrHelp
	}
	// 2. 封装参数用法错误与完整自解释提示供 main 落盘遥测并以 exit 2 退出
	detail := strings.TrimSpace(s.buf.String())
	if detail == "" {
		detail = strings.TrimSpace(err.Error() + "\n\n" + renderSubcommandHelp(s.subcmd, s.fl))
	}
	return &cliUsageError{err: err, detail: detail}
}

// parse 解析不含穿插位置参数的子命令标志切片
// 请求体
// args 原始命令行参数切片
// 响应体
// err 标志解析错误或帮助请求标记
func (s *subFlagSet) parse(args []string) error {
	// 1. 解析标志并转换为统一错误类型
	return s.wrapParseErr(s.fl.Parse(args))
}

// parseInterleaved 解析与位置参数穿插排列的子命令标志并支持错误遥测捕获
// 请求体
// args 原始命令行参数切片
// 响应体
// positional 按顺序提取的位置参数列表
// err 标志解析错误或帮助请求标记
func (s *subFlagSet) parseInterleaved(args []string) ([]string, error) {
	// 1. 循环解析当前前缀标志并收集未消费的位置参数
	var positional []string
	for len(args) > 0 {
		if err := s.fl.Parse(args); err != nil {
			return nil, s.wrapParseErr(err)
		}
		args = s.fl.Args()
		if len(args) == 0 {
			break
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
	// 2. 返回全部位置参数
	return positional, nil
}

// exitCodeForError 根据错误类型推导命令退出码（成功为0、标志用法错误为2、运行时错误为1）
// 请求体
// err 子命令返回的错误实例
// 响应体
// code 规范进程退出码
func exitCodeForError(err error) int {
	// 1. 按 nil / 帮助 / 参数用法错误 / 普通错误分层映射退出码
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return 0
	}
	var usageErr *cliUsageError
	if errors.As(err, &usageErr) {
		return 2
	}
	return 1
}

// emitRawJSON 将已序列化的强类型缩进JSON字节按不转义HTML规则写入标准输出
// 请求体
// raw json.MarshalIndent产出的JSON字节切片
// marshalErr 序列化阶段返回的错误
// 响应体
// err 序列化错误或标准输出写入错误
func emitRawJSON(raw []byte, marshalErr error) error {
	// 1. 优先拦截并返回上游强类型结构体的序列化错误
	if marshalErr != nil {
		return marshalErr
	}
	// 2. 还原HTML尖括号与和号转义并追加换行写入标准输出，同步记录输出字节数
	clean := []byte(htmlUnescaper.Replace(string(append(raw, '\n'))))
	addUsageOutputBytes(len(clean))
	_, err := os.Stdout.Write(clean)
	return err
}

// newCLIUsageError 创建带退出码2的命令行参数或枚举值用法错误
// 请求体
// msg 明确的参数用法错误描述
// 响应体
// err 归一化后的 cliUsageError 实例
func newCLIUsageError(msg string) error {
	// 1. 构造原始用法错误并封装完整提示文本
	err := errors.New(msg)
	return &cliUsageError{err: err, detail: msg}
}

// isWithinRoot 判断目标绝对路径是否位于指定根目录内部（含根目录自身）
// 请求体
// root 规范化根目录绝对路径
// target 规范化目标文件或目录绝对路径
// 响应体
// rel 相对 root 的正斜杠路径（相等时为 "."）
// ok 位于 root 内部时返回 true
func isWithinRoot(root, target string) (string, bool) {
	// 1. 计算相对路径并拦截越出根目录的 ".." 前缀
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return "", false
	}
	slash := filepath.ToSlash(rel)
	if slash == ".." || strings.HasPrefix(slash, "../") {
		return "", false
	}
	return slash, true
}

// resolveRepoAndPathScope 联合解析 --repo 与 --path，自动兼容独立子仓库切换与仓内子路径限定
// 请求体
// repoDir --repo 传入的仓库目录（默认为 "."）
// pathArg --path 传入的子目录、单文件、Glob或目标子仓库路径
// 响应体
// repo 解析后的目标仓库上下文指针
// pathScope 仓库内相对子路径或Glob过滤前缀（全仓范围时为空字符串）
// err 路径越界或不存在时的诊断错误
func resolveRepoAndPathScope(repoDir, pathArg string) (*Repo, string, error) {
	// 1. 先解析基准仓库；未指定 --path 时直接返回全仓范围
	baseRepo, err := findRepo(repoDir)
	if err != nil {
		return nil, "", err
	}
	rawPath := strings.TrimSpace(pathArg)
	if rawPath == "" {
		return baseRepo, "", nil
	}
	if strings.ContainsAny(rawPath, "*?[") {
		globScope := strings.Trim(strings.TrimPrefix(filepath.ToSlash(rawPath), "./"), "/")
		return baseRepo, globScope, nil
	}

	// 2. 按显式 --repo 与否排定磁盘候选路径优先级（兼容从子目录传入仓根相对路径或 --repo 子目录相对路径）
	explicitRepo := strings.TrimSpace(repoDir) != "" && filepath.Clean(repoDir) != "."
	var candidates []string
	if filepath.IsAbs(rawPath) {
		candidates = []string{rawPath}
	} else if explicitRepo {
		candidates = []string{filepath.Join(baseRepo.Root, rawPath)}
		if absRepoArg, aErr := filepath.Abs(repoDir); aErr == nil {
			if resolvedArg, rErr := filepath.EvalSymlinks(absRepoArg); rErr == nil {
				absRepoArg = resolvedArg
			}
			if absRepoArg != baseRepo.Root {
				candidates = append(candidates, filepath.Join(absRepoArg, rawPath))
			}
		}
		candidates = append(candidates, rawPath)
	} else {
		candidates = []string{rawPath, filepath.Join(baseRepo.Root, rawPath)}
	}

	// 3. 若磁盘路径存在，识别其是否归属独立子仓库/兄弟仓库或当前仓库内部子路径
	for _, cand := range candidates {
		st, statErr := os.Stat(cand)
		if statErr != nil {
			continue
		}
		absCand, aErr := filepath.Abs(cand)
		if aErr != nil {
			return nil, "", aErr
		}
		if resolved, rErr := filepath.EvalSymlinks(absCand); rErr == nil {
			absCand = resolved
		}
		if !explicitRepo {
			targetMarker := findRepoMarkerRoot(absCand)
			if targetMarker != "" && targetMarker != baseRepo.Root {
				subRepo, sErr := findRepo(targetMarker)
				if sErr != nil {
					return nil, "", sErr
				}
				rel, ok := isWithinRoot(subRepo.Root, absCand)
				if !ok || rel == "." {
					return subRepo, "", nil
				}
				return subRepo, rel, nil
			}
			if _, insideBase := isWithinRoot(baseRepo.Root, absCand); !insideBase {
				if st.IsDir() {
					extRepo, eErr := findRepo(absCand)
					return extRepo, "", eErr
				}
				extRepo, eErr := findRepo(filepath.Dir(absCand))
				return extRepo, filepath.ToSlash(filepath.Base(absCand)), eErr
			}
		}
		rel, ok := isWithinRoot(baseRepo.Root, absCand)
		if !ok {
			return nil, "", fmt.Errorf("--path %q resolves outside --repo %s", pathArg, baseRepo.Root)
		}
		if rel == "." {
			return baseRepo, "", nil
		}
		return baseRepo, rel, nil
	}

	// 4. 磁盘未命中时对合法仓内相对路径保留前缀过滤语义，拒绝越界或绝对不存在路径
	clean := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(rawPath)), "./")
	if clean == "." {
		return baseRepo, "", nil
	}
	if filepath.IsAbs(rawPath) || clean == ".." || strings.HasPrefix(clean, "../") {
		return nil, "", fmt.Errorf("path %q does not exist", pathArg)
	}
	return baseRepo, strings.Trim(clean, "/"), nil
}

// matchesPathScope 判断仓库相对文件路径是否命中 --path 解析出的子目录、单文件或Glob范围
// 请求体
// relPath 仓库内相对文件路径
// scope 规范化相对子路径或Glob过滤表达式（空字符串表示不过滤）
// 响应体
// matched 命中过滤范围时返回 true
func matchesPathScope(relPath, scope string) bool {
	// 1. 空范围直接放行，否则做规范化正斜杠对齐与精确文件/目录树/Glob匹配
	if scope == "" {
		return true
	}
	p := strings.TrimPrefix(filepath.ToSlash(relPath), "./")
	s := strings.Trim(strings.TrimPrefix(filepath.ToSlash(scope), "./"), "/")
	if s == "" || s == "." {
		return true
	}
	if strings.ContainsAny(s, "*?[") {
		if re, err := globToRegexp(s); err == nil {
			return re.MatchString(p)
		}
	}
	return p == s || strings.HasPrefix(p, s+"/")
}

// pathScopeRegexp 将规范化子路径或Glob范围编译为锚定全路径正则，供Zoekt引擎下推过滤使用
// 请求体
// scope 规范化相对子路径或Glob过滤表达式
// 响应体
// re 编译后的路径过滤正则（全仓范围时返回 nil）
// err Glob编译错误
func pathScopeRegexp(scope string) (*regexp.Regexp, error) {
	// 1. 归一化正斜杠路径并在空范围时直接返回 nil
	s := strings.Trim(strings.TrimPrefix(filepath.ToSlash(scope), "./"), "/")
	if s == "" || s == "." {
		return nil, nil
	}
	// 2. Glob表达式复用 globToRegexp，普通子目录/单文件构造精确边界前缀正则
	if strings.ContainsAny(s, "*?[") {
		return globToRegexp(s)
	}
	return regexp.Compile(`^` + regexp.QuoteMeta(s) + `(?:/|$)`)
}

// fileContentHash 计算文件内容的前16字节截断SHA256增量索引指纹
// 请求体
// absPath 目标文件绝对路径
// 响应体
// digest 带sha256前缀的十六进制内容指纹（读取失败返回空字符串）
func fileContentHash(absPath string) string {
	// 1. 读取文件字节并计算SHA256前16字节十六进制指纹
	data, err := os.ReadFile(absPath)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:16])
}

// orDefault 当输入字符串为空时返回指定默认值
// 请求体
// s 待检查字符串
// d 空值回退默认字符串
// 响应体
// out 非空字符串结果
func orDefault(s, d string) string {
	// 1. 判断字符串是否为空并返回原值或默认值
	if s == "" {
		return d
	}
	return s
}
