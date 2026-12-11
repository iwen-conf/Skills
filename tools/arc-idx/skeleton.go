package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// skeletonSymbol 描述单个源码符号的类别、作用域链、脱敏签名与行号区间
type skeletonSymbol struct {
	// Kind 符号类别（func/method/struct/interface/class/table等）
	Kind string `json:"kind"`
	// Name 符号名称
	Name string `json:"name"`
	// ScopeChain 完整父级作用域链（如 OrderService > refundOrder，顶层符号为空）
	ScopeChain string `json:"scope_chain,omitempty"`
	// Signature 不含函数体的声明签名文本
	Signature string `json:"signature"`
	// StartLine 起始行号（1-based）
	StartLine int `json:"start_line"`
	// EndLine 结束行号（1-based）
	EndLine int `json:"end_line"`
	// Exported 是否为导出公开符号
	Exported bool `json:"exported"`
}

// skeletonFile 描述单个文件的层级分类、顶部关键依赖与提取出的符号骨架列表
type skeletonFile struct {
	// Path 仓库相对文件路径
	Path string `json:"path"`
	// Layer 权威层级分类（prod/contract/test/doc）
	Layer string `json:"layer"`
	// Imports 文件顶部关键依赖模块列表（去重且限量，保留上下文边界）
	Imports []string `json:"imports,omitempty"`
	// Symbols 提取出的符号列表
	Symbols []skeletonSymbol `json:"symbols"`
}

// cmdSkeleton 提取目标文件或目录的公开符号签名骨架并按JSON或Markdown输出
// 请求体
// args 命令行参数切片
// 响应体
// err 路径不存在或输出编码错误
func cmdSkeleton(args []string) error {
	// 1. 解析仓库目录、可选 --path 目标、是否包含私有符号与输出格式标志
	sfs := newSubFlagSet("skeleton")
	repoDir := sfs.fl.String("repo", ".", "repository root or any directory inside it")
	pathOpt := sfs.fl.String("path", "", "target file, directory, or nested repository path")
	includeAll := sfs.fl.Bool("all", false, "include unexported/private symbols")
	formatMode := sfs.fl.String("format", "ai-md", "output format: json | ai-md")
	positional, err := sfs.parseInterleaved(args)
	if err != nil {
		return err
	}
	repo, pathScope, err := resolveRepoAndPathScope(*repoDir, *pathOpt)
	if err != nil {
		return err
	}
	isGlobScope := strings.ContainsAny(pathScope, "*?[")
	if strings.TrimSpace(*pathOpt) != "" {
		if isGlobScope {
			if len(positional) == 0 {
				positional = []string{"."}
			}
		} else if pathScope != "" {
			if len(positional) == 0 {
				positional = []string{pathScope}
			} else {
				for i, p := range positional {
					if !filepath.IsAbs(p) {
						if _, statErr := os.Stat(filepath.Join(repo.Root, p)); statErr != nil {
							candidate := filepath.Join(pathScope, p)
							if _, cErr := os.Stat(filepath.Join(repo.Root, candidate)); cErr == nil {
								positional[i] = candidate
							}
						}
					}
				}
			}
		} else if len(positional) == 0 {
			positional = []string{"."}
		}
	}
	if len(positional) == 0 {
		return sfs.usageError("missing positional <path...> (or --path SUB) target")
	}
	// 2. 展开目标文件与目录树收集去重后的候选相对路径
	var targets []string
	seen := map[string]bool{}
	ignore := repo.ignoreSet()
	for _, p := range positional {
		abs := p
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(repo.Root, p)
		}
		info, statErr := os.Stat(abs)
		if statErr != nil {
			return fmt.Errorf("stat %s: %w", p, statErr)
		}
		if !info.IsDir() {
			rel, rErr := filepath.Rel(repo.Root, abs)
			if rErr != nil {
				rel = p
			}
			rel = filepath.ToSlash(rel)
			if matchesPathScope(rel, pathScope) && !seen[rel] {
				seen[rel] = true
				targets = append(targets, rel)
			}
			continue
		}
		_ = filepath.WalkDir(abs, func(path string, d fs.DirEntry, werr error) error {
			if werr != nil {
				return nil
			}
			if d.IsDir() {
				if path != abs && (ignore[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
					return fs.SkipDir
				}
				return nil
			}
			rel, rerr := filepath.Rel(repo.Root, path)
			if rerr != nil {
				return nil
			}
			rel = filepath.ToSlash(rel)
			if repo.ignoredFile(rel) || !isSkeletonExt(rel) || !matchesPathScope(rel, pathScope) {
				return nil
			}
			if !seen[rel] {
				seen[rel] = true
				targets = append(targets, rel)
			}
			return nil
		})
	}
	sort.Strings(targets)
	// 3. 批量调用 Universal Ctags 解析非 Go/SQL/Proto 文件并逐文件装配导入与符号骨架
	var ctagsBatchTargets []string
	absByRel := make(map[string]string, len(targets))
	for _, rel := range targets {
		absPath := filepath.Join(repo.Root, rel)
		absByRel[rel] = absPath
		if usesCtagsSkeleton(absPath) {
			ctagsBatchTargets = append(ctagsBatchTargets, absPath)
		}
	}
	ctagsByAbs := extractCtagsBatch(ctagsBatchTargets, *includeAll)

	var out []skeletonFile
	totalSymbols := 0
	for _, rel := range targets {
		absPath := absByRel[rel]
		syms, exErr := extractSkeletonWithCtagsCache(absPath, *includeAll, ctagsByAbs)
		if exErr != nil || len(syms) == 0 {
			continue
		}
		out = append(out, skeletonFile{
			Path:    rel,
			Layer:   pathLayer(rel),
			Imports: extractFileImports(absPath),
			Symbols: syms,
		})
		totalSymbols += len(syms)
	}
	engine := "ast+fallback"
	if len(ctagsByAbs) > 0 {
		engine = "ctags+ast"
	}
	recordUsageMetrics(repo.Root, engine, strings.Join(positional, ","), *formatMode, false, totalSymbols, 0)
	if *formatMode == "json" {
		return emitRawJSON(json.MarshalIndent(skeletonQueryResponse{
			Targets:     positional,
			FileCount:   len(out),
			SymbolCount: totalSymbols,
			Files:       out,
		}, "", "  "))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## skeleton (%d files, %d symbols)\n\n", len(out), totalSymbols)
	for _, f := range out {
		fmt.Fprintf(&b, "### %s [%s]\n", f.Path, f.Layer)
		if len(f.Imports) > 0 {
			fmt.Fprintf(&b, "Imports: `%s`\n", strings.Join(f.Imports, "`, `"))
		}
		for _, s := range f.Symbols {
			if s.ScopeChain != "" {
				fmt.Fprintf(&b, "- L%d–L%d `%s` [%s] `%s`\n", s.StartLine, s.EndLine, s.Kind, s.ScopeChain, s.Signature)
			} else {
				fmt.Fprintf(&b, "- L%d–L%d `%s` `%s`\n", s.StartLine, s.EndLine, s.Kind, s.Signature)
			}
		}
		b.WriteByte('\n')
	}
	outText := b.String()
	addUsageOutputBytes(len(outText))
	fmt.Print(outText)
	return nil
}

// extractSkeleton 根据文件扩展名分派至原生AST、Universal Ctags或纯Go作用域栈解析器
// 请求体
// absPath 目标文件绝对路径
// includeAll 是否包含非导出私有符号
// 响应体
// syms 符号骨架切片
// err 文件解析错误
func extractSkeleton(absPath string, includeAll bool) ([]skeletonSymbol, error) {
	// 1. 复用单文件 Ctags 批缓存路由至统一提取入口
	var batch map[string][]skeletonSymbol
	if usesCtagsSkeleton(absPath) {
		batch = extractCtagsBatch([]string{absPath}, includeAll)
	}
	return extractSkeletonWithCtagsCache(absPath, includeAll, batch)
}

// extractSkeletonWithCtagsCache 结合预计算批量 Ctags 结果执行单文件符号骨架提取与无缝回退
// 请求体
// absPath 目标文件绝对路径
// includeAll 是否包含非导出私有符号
// ctagsByAbs 预批量解析的绝对路径到符号切片映射
// 响应体
// syms 符号骨架切片
// err 文件解析错误
func extractSkeletonWithCtagsCache(
	absPath string,
	includeAll bool,
	ctagsByAbs map[string][]skeletonSymbol,
) ([]skeletonSymbol, error) {
	// 1. Go/SQL/Proto 直接走高精度原生解析器，其余语言优先用 Universal Ctags 并在无结果时回退纯 Go 作用域栈
	ext := strings.ToLower(filepath.Ext(absPath))
	switch ext {
	case ".go":
		return extractGoSkeleton(absPath, includeAll)
	case ".sql":
		return extractSQLSkeleton(absPath)
	case ".proto":
		return extractProtoSkeleton(absPath)
	default:
		if syms := lookupCtagsBatch(ctagsByAbs, absPath); len(syms) > 0 {
			return syms, nil
		}
		return extractScopedFallbackSkeleton(absPath, includeAll)
	}
}

// extractGoSkeleton 使用 go/parser 原生AST提取Go源码的类型与函数签名（剥离函数体）
// 请求体
// absPath Go源码文件绝对路径
// includeAll 是否包含未导出符号
// 响应体
// syms Go符号骨架切片
// err Go语法解析错误
func extractGoSkeleton(absPath string, includeAll bool) ([]skeletonSymbol, error) {
	// 1. 解析Go源码AST语法树
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, absPath, nil, 0)
	if err != nil {
		return nil, err
	}
	// 2. 遍历顶层函数、方法与类型声明，剥离Body与Doc后生成纯签名
	var syms []skeletonSymbol
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			exported := d.Name.IsExported()
			if !includeAll && !exported {
				continue
			}
			kind := "func"
			name := d.Name.Name
			scopeChain := ""
			if d.Recv != nil && len(d.Recv.List) > 0 {
				kind = "method"
				recvText := formatNode(fset, d.Recv.List[0].Type)
				name = recvText + "." + d.Name.Name
				scopeChain = formatScopeChain(cleanGoReceiverType(recvText), d.Name.Name)
			}
			sigDecl := *d
			sigDecl.Body = nil
			sigDecl.Doc = nil
			sig := strings.TrimSpace(formatNode(fset, &sigDecl))
			syms = append(syms, skeletonSymbol{
				Kind:       kind,
				Name:       name,
				ScopeChain: scopeChain,
				Signature:  sig,
				StartLine:  fset.Position(d.Pos()).Line,
				EndLine:    fset.Position(d.End()).Line,
				Exported:   exported,
			})
		case *ast.GenDecl:
			if d.Tok != token.TYPE {
				continue
			}
			for _, spec := range d.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				exported := ts.Name.IsExported()
				if !includeAll && !exported {
					continue
				}
				kind := "type"
				sig := "type " + ts.Name.Name
				switch t := ts.Type.(type) {
				case *ast.StructType:
					kind = "struct"
					sig = fmt.Sprintf("type %s struct { /* %d fields */ }", ts.Name.Name, len(t.Fields.List))
				case *ast.InterfaceType:
					kind = "interface"
					var methods []string
					for _, m := range t.Methods.List {
						for _, n := range m.Names {
							methods = append(methods, n.Name)
						}
					}
					sig = fmt.Sprintf("type %s interface { %s }", ts.Name.Name, strings.Join(methods, "; "))
				default:
					sig = "type " + ts.Name.Name + " " + formatNode(fset, ts.Type)
				}
				syms = append(syms, skeletonSymbol{
					Kind:      kind,
					Name:      ts.Name.Name,
					Signature: sig,
					StartLine: fset.Position(ts.Pos()).Line,
					EndLine:   fset.Position(ts.End()).Line,
					Exported:  exported,
				})
			}
		}
	}
	return syms, nil
}
