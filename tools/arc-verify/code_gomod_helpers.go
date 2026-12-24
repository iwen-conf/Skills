package main

import (
	"path/filepath"
	"sort"
	"strings"
)

// isArchivedOrIgnoredRelPath 判断仓库相对路径是否属于归档目录或应被忽略的非现役目录
// 请求体
// lowRel 小写斜杠规范化后的相对路径
// 响应体
// ignored 若属于归档目录返回true
func isArchivedOrIgnoredRelPath(lowRel string) bool {
	// 1. 排除 archive/ 与 docs/archive/ 等历史归档路径，防止旧脚本污染风险信号
	return lowRel == "archive" ||
		strings.HasPrefix(lowRel, "archive/") ||
		strings.Contains(lowRel, "/archive/")
}

// collectGoModuleDirs 从工程清单路径列表中提取有序且去重的Go模块所在目录
// 请求体
// manifests 仓库工程清单相对路径切片
// 响应体
// dirs 按字典序排列的Go模块相对目录切片
func collectGoModuleDirs(manifests []string) []string {
	// 1. 筛出全部 go.mod 并归一化其父目录路径
	seen := map[string]bool{}
	var dirs []string
	for _, m := range manifests {
		if !strings.EqualFold(filepath.Base(m), "go.mod") {
			continue
		}
		dir := filepath.ToSlash(filepath.Dir(m))
		if dir == "" {
			dir = "."
		}
		if !seen[dir] {
			seen[dir] = true
			dirs = append(dirs, dir)
		}
	}
	sort.Strings(dirs)
	return dirs
}

// rewriteGoMultiModuleCommand 将默认假设根目录存在go.mod的Go命令改写为多子模块遍历执行命令
// 请求体
// techID 测试技术标识
// cmd 默认Go命令文本
// modDirs 仓库中检测到的全部Go模块相对目录列表
// 响应体
// rewritten 适配多子模块布局的可执行Shell命令
func rewriteGoMultiModuleCommand(techID, cmd string, modDirs []string) string {
	// 1. 单根模块或空模块列表直接保持原命令不变
	if len(modDirs) == 0 || (len(modDirs) == 1 && modDirs[0] == ".") {
		return cmd
	}
	// 2. 为每个子模块构造子壳命令并按 && 串联执行（coverage 独立输出各模块覆盖率）
	var parts []string
	for idx, dir := range modDirs {
		quotedDir := shellSingleQuote(dir)
		subCmd := cmd
		if techID == "coverage" {
			tag := sanitizeNS(dir)
			if tag == "" || tag == "default" {
				tag = "mod"
			}
			outFile := "$ARC_CODE_ARTIFACT_DIR/cover_" + tag + ".out"
			subCmd = `go test -covermode=atomic -coverprofile="` + outFile + `" ./... && go tool cover -func="` + outFile + `"`
			if idx == 0 {
				subCmd += ` && cp "` + outFile + `" "$ARC_CODE_ARTIFACT_DIR/cover.out"`
			}
		}
		parts = append(parts, "(cd "+quotedDir+" && "+subCmd+")")
	}
	return strings.Join(parts, " && ")
}

// shellSingleQuote 为Shell路径参数添加安全单引号转义
// 请求体
// raw 原始路径字符串
// 响应体
// quoted 转义后的单引号字符串
func shellSingleQuote(raw string) string {
	// 1. 替换内部单引号为 '\'' 并包裹单引号
	return "'" + strings.ReplaceAll(raw, "'", `'\''`) + "'"
}

// isLanguageHarnessReady 按目标语言独立判定专项测试夹具是否真实存在（避免跨语言误触发0用例阻塞）
// 请求体
// profile 仓库剖析画像指针
// lang 目标编程语言
// harnessKey 适配器声明的夹具键名
// 响应体
// ready 目标语言是否存在匹配的测试夹具
func isLanguageHarnessReady(profile *RepoCodeProfile, lang, harnessKey string) bool {
	// 1. 优先命中语言限定键 lang:harnessKey
	if profile == nil || harnessKey == "" {
		return false
	}
	if len(profile.DetectedHarnesses[lang+":"+harnessKey]) > 0 {
		return true
	}
	if harnessKey == "proptest" || strings.HasPrefix(harnessKey, "go_") || strings.HasPrefix(harnessKey, "py_") ||
		strings.HasPrefix(harnessKey, "ts_") || strings.HasPrefix(harnessKey, "c_") || strings.HasPrefix(harnessKey, "rust_") ||
		harnessKey == "fuzz_targets" || harnessKey == "bench_targets" || harnessKey == "insta" || harnessKey == "loom" ||
		harnessKey == "rstest" || harnessKey == "kani" || harnessKey == "cbmc" || harnessKey == "z3_smt" ||
		harnessKey == "formal_spec" || harnessKey == "api_contract" || harnessKey == "sql_migrations" || harnessKey == "ui_a11y" {
		return len(profile.DetectedHarnesses[harnessKey]) > 0
	}
	// 2. 通用夹具键在单语言仓库中允许回退全局键，多语言仓库必须匹配当前语言
	if len(profile.Languages) <= 1 {
		return len(profile.DetectedHarnesses[harnessKey]) > 0
	}
	return false
}
