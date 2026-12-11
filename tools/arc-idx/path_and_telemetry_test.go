package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// captureStdoutForTest 捕获被测子命令在当前进程内写入标准输出的文本并返回执行错误
// 请求体
// t 测试上下文句柄
// fn 待执行的命令函数闭包
// 响应体
// output 标准输出捕获文本
// runErr 命令执行返回的原始错误
func captureStdoutForTest(t *testing.T, fn func() error) (string, error) {
	// 1. 临时替换 os.Stdout 为管道以收集全部输出文本
	t.Helper()
	origStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("create stdout pipe: %v", err)
	}
	os.Stdout = w
	runErr := fn()
	_ = w.Close()
	os.Stdout = origStdout
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	_ = r.Close()
	return buf.String(), runErr
}

// writeTestFile 在临时目录内创建父目录并写入测试文件内容
// 请求体
// t 测试上下文句柄
// path 目标文件绝对路径
// content 写入文本内容
// 响应体
// 无
func writeTestFile(t *testing.T, path, content string) {
	// 1. 确保父目录存在并写入文件
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// TestCLIFlagErrorsExitTwoAndLogTelemetry 验证未知flag与非法format返回exit 2并真实写入usage.jsonl供arc idx usage统计，同时help返回exit 0不计错
func TestCLIFlagErrorsExitTwoAndLogTelemetry(t *testing.T) {
	// 1. 编译真实 arc-idx 二进制至临时目录，隔绝宿主机全局日志
	binDir := t.TempDir()
	binPath := filepath.Join(binDir, "arc-idx-test")
	buildCmd := exec.Command("go", "build", "-o", binPath, ".")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build arc-idx binary: %v\n%s", err, out)
	}

	repoDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repoDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(repoDir, "main.go"), "package demo\n\nfunc Hello() {}\n")

	logPath := filepath.Join(t.TempDir(), "usage.jsonl")
	baseEnv := append(os.Environ(),
		"ARC_IDX_USAGE_LOG="+logPath,
		"ARC_IDX_NO_USAGE_LOG=",
		"ARC_IDX_RUN_MAIN=",
		"ARC_AGENT=grok",
	)

	// 2. 触发未知标志 --bogus-flag，验证退出码为 2 且 stderr 仅提及 arc idx
	badFlagCmd := exec.Command(binPath, "files", "--bogus-flag", "alpha")
	badFlagCmd.Dir = repoDir
	badFlagCmd.Env = baseEnv
	badOut, badErr := badFlagCmd.CombinedOutput()
	var ee *exec.ExitError
	if !errors.As(badErr, &ee) || ee.ExitCode() != 2 {
		t.Fatalf("expected exit code 2 for unknown flag, got err=%v output=%s", badErr, badOut)
	}
	if !strings.Contains(string(badOut), "arc idx files") || strings.Contains(string(badOut), "arc-idx") {
		t.Fatalf("unexpected unknown-flag stderr: %s", badOut)
	}

	// 3. 触发非法 --format xml，验证退出码为 2 且落盘记录错误
	badFmtCmd := exec.Command(binPath, "files", "--format", "xml")
	badFmtCmd.Dir = repoDir
	badFmtCmd.Env = baseEnv
	fmtOut, fmtErr := badFmtCmd.CombinedOutput()
	if !errors.As(fmtErr, &ee) || ee.ExitCode() != 2 {
		t.Fatalf("expected exit code 2 for unsupported format, got err=%v output=%s", fmtErr, fmtOut)
	}

	// 4. 触发 --help，验证退出码为 0 且不写入 usage.jsonl 错误计数
	helpCmd := exec.Command(binPath, "files", "--help")
	helpCmd.Dir = repoDir
	helpCmd.Env = baseEnv
	helpOut, helpErr := helpCmd.CombinedOutput()
	if helpErr != nil {
		t.Fatalf("expected exit code 0 for --help, got err=%v output=%s", helpErr, helpOut)
	}
	if !strings.Contains(string(helpOut), "-path") || !strings.Contains(string(helpOut), "-repo") {
		t.Fatalf("expected --help output to advertise -path and -repo, got:\n%s", helpOut)
	}

	// 5. 运行 arc idx usage --format json 验证两次 exit=2 参数错误均被准确采集与归类
	usageCmd := exec.Command(binPath, "usage", "--days", "7", "--zero-hits", "--format", "json")
	usageCmd.Dir = repoDir
	usageCmd.Env = baseEnv
	usageOut, usageErr := usageCmd.CombinedOutput()
	if usageErr != nil {
		t.Fatalf("arc idx usage failed: %v\n%s", usageErr, usageOut)
	}
	var report usageReportResponse
	if err := json.Unmarshal(usageOut, &report); err != nil {
		t.Fatalf("unmarshal usage report: %v\nraw=%s", err, usageOut)
	}
	if report.TotalCalls != 2 || report.ErrorCalls != 2 {
		t.Fatalf("expected 2 total calls and 2 errors (excluding --help), got total=%d errors=%d report=%+v",
			report.TotalCalls, report.ErrorCalls, report)
	}
	if len(report.Recent) != 2 || report.Recent[0].ExitCode != 2 || report.Recent[1].ExitCode != 2 {
		t.Fatalf("expected both recent entries to carry exit_code=2, got %+v", report.Recent)
	}
	if len(report.TopZeroHits) < 2 {
		t.Fatalf("expected both flag failures in TopZeroHits backlog, got %+v", report.TopZeroHits)
	}
}

// TestFilesPathScopingFormatsAndUmbrellaIsolation 验证--path自动区分独立子仓库/兄弟仓库/仓内子目录/单文件/Glob、三种输出格式及伞根MaxFiles防饿死
func TestFilesPathScopingFormatsAndUmbrellaIsolation(t *testing.T) {
	t.Setenv("ARC_IDX_NO_USAGE_LOG", "1")
	umbrella := t.TempDir()
	// 模拟伞根目录存在 .ai-code-index（类似 ~/Documents/Code/.ai-code-index）
	if err := os.MkdirAll(filepath.Join(umbrella, ".ai-code-index"), 0o755); err != nil {
		t.Fatal(err)
	}
	// 设置极小 max_files=2 制造兄弟目录塞满，验证 walkRepoScope 局部遍历不会漏掉目标普通子目录
	writeTestFile(t, filepath.Join(umbrella, ".ai-code-index", "config.json"), `{"max_files":2}`)
	writeTestFile(t, filepath.Join(umbrella, "000-noise", "a.go"), "package a\n")
	writeTestFile(t, filepath.Join(umbrella, "000-noise", "b.go"), "package b\n")
	writeTestFile(t, filepath.Join(umbrella, "000-noise", "c.go"), "package c\n")

	workspace := filepath.Join(umbrella, "workspace")
	subRepo := filepath.Join(workspace, "support-mygo")
	siblingRepo := filepath.Join(workspace, "sibling-app")
	plainSub := filepath.Join(workspace, "plain-docs")

	// 1. 构造独立 Git 子仓库 support-mygo、兄弟仓库 sibling-app 与普通子目录 plain-docs
	if err := os.MkdirAll(filepath.Join(subRepo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(subRepo, "cmd", "app.go"), "package main\nfunc main() {}\n")
	writeTestFile(t, filepath.Join(subRepo, "internal", "billing", "pay.go"), "package billing\nfunc Pay() {}\n")
	writeTestFile(t, filepath.Join(subRepo, "internal", "other", "misc.go"), "package other\nfunc Misc() {}\n")

	if err := os.MkdirAll(filepath.Join(siblingRepo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(siblingRepo, "lib.go"), "package sibling\n")

	writeTestFile(t, filepath.Join(plainSub, "guide.md"), "# Guide\n")
	writeTestFile(t, filepath.Join(plainSub, "nested", "spec.go"), "package nested\n")

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()
	if err := os.Chdir(workspace); err != nil {
		t.Fatal(err)
	}

	// 2. 在伞根工作目录下传入 --path support-mygo，自动切换至独立子仓库根并输出仓内相对路径
	out, err := captureStdoutForTest(t, func() error {
		return cmdFiles([]string{"--path", "support-mygo", "--format", "json"})
	})
	if err != nil {
		t.Fatalf("cmdFiles --path support-mygo failed: %v", err)
	}
	var subResp filesListResponse
	if err := json.Unmarshal([]byte(out), &subResp); err != nil {
		t.Fatalf("unmarshal subRepo response: %v\nraw=%s", err, out)
	}
	if subResp.Count != 3 || subResp.Path != "" || subResp.Files[0] != "cmd/app.go" {
		t.Fatalf("expected 3 repo-relative files from support-mygo, got %+v", subResp)
	}

	// 3. 传入普通子目录 --path plain-docs，即使伞根 max_files=2 也能准确返回该子树全部文件
	out, err = captureStdoutForTest(t, func() error {
		return cmdFiles([]string{"--path", "plain-docs", "--format", "json"})
	})
	if err != nil {
		t.Fatalf("cmdFiles --path plain-docs failed: %v", err)
	}
	var plainResp filesListResponse
	if err := json.Unmarshal([]byte(out), &plainResp); err != nil {
		t.Fatalf("unmarshal plainSub response: %v\nraw=%s", err, out)
	}
	if plainResp.Count != 2 || plainResp.Path != "workspace/plain-docs" {
		t.Fatalf("expected 2 files under workspace/plain-docs despite umbrella max_files=2, got %+v", plainResp)
	}

	// 4. 联合 --repo 与 --path（含 --repo 指向子目录、--format ai-md、Glob 与越界拦截）
	out, err = captureStdoutForTest(t, func() error {
		return cmdFiles([]string{"--repo", subRepo, "--path", "internal/billing", "--format", "ai-md"})
	})
	if err != nil {
		t.Fatalf("cmdFiles ai-md failed: %v", err)
	}
	if !strings.Contains(out, "## files") || !strings.Contains(out, "`internal/billing/pay.go`") || strings.Contains(out, "misc.go") {
		t.Fatalf("unexpected ai-md files output:\n%s", out)
	}

	out, err = captureStdoutForTest(t, func() error {
		return cmdFiles([]string{"--repo", filepath.Join(subRepo, "internal"), "--path", "billing", "--format", "plain"})
	})
	if err != nil {
		t.Fatalf("cmdFiles --repo subdir --path child failed: %v", err)
	}
	if strings.TrimSpace(out) != "internal/billing/pay.go" {
		t.Fatalf("expected internal/billing/pay.go, got %q", out)
	}

	out, err = captureStdoutForTest(t, func() error {
		return cmdFiles([]string{"--repo", subRepo, "--path", "internal/**/*.go", "--format", "json"})
	})
	if err != nil {
		t.Fatalf("cmdFiles glob --path failed: %v", err)
	}
	var globResp filesListResponse
	if err := json.Unmarshal([]byte(out), &globResp); err != nil {
		t.Fatal(err)
	}
	if globResp.Count != 2 {
		t.Fatalf("expected 2 files matching internal/**/*.go, got %+v", globResp)
	}

	if _, err := captureStdoutForTest(t, func() error {
		return cmdFiles([]string{"--repo", subRepo, "--path", siblingRepo})
	}); err == nil || !strings.Contains(err.Error(), "outside --repo") {
		t.Fatalf("expected outside --repo error, got %v", err)
	}

	// 5. 从 support-mygo 内部通过 --path ../sibling-app 切换到兄弟仓库
	if err := os.Chdir(subRepo); err != nil {
		t.Fatal(err)
	}
	out, err = captureStdoutForTest(t, func() error {
		return cmdFiles([]string{"--path", "../sibling-app", "--format", "plain"})
	})
	if err != nil {
		t.Fatalf("cmdFiles sibling --path failed: %v", err)
	}
	if strings.TrimSpace(out) != "lib.go" {
		t.Fatalf("expected sibling lib.go, got %q", out)
	}
}

// TestSearchPathPushdownInZoektAndRipgrep 验证--path在Zoekt引擎下推过滤不会被MaxDocDisplayCount截断且rg回退路径同步精准限定
func TestSearchPathPushdownInZoektAndRipgrep(t *testing.T) {
	t.Setenv("ARC_IDX_NO_USAGE_LOG", "1")
	t.Setenv("ARC_IDX_CACHE_DIR", t.TempDir())
	repoDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repoDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. 生成大量无关命中文件与少量目标子目录命中文件并构建 Zoekt 索引
	for i := 0; i < 30; i++ {
		writeTestFile(t, filepath.Join(repoDir, "noise", fmt.Sprintf("noise_%02d.go", i)),
			fmt.Sprintf("package noise\n\nconst Marker%02d = \"NEEDLE_TOKEN_42\"\n", i))
	}
	writeTestFile(t, filepath.Join(repoDir, "billing", "sub", "hit.go"),
		"package sub\n\nfunc FindTarget() string { return \"NEEDLE_TOKEN_42\" }\n")
	writeTestFile(t, filepath.Join(repoDir, "billing-other", "skip.go"),
		"package other\n\nconst Skip = \"NEEDLE_TOKEN_42\"\n")

	if err := cmdIndex([]string{"--repo", repoDir, "--quiet"}); err != nil {
		t.Fatalf("cmdIndex failed: %v", err)
	}

	// 2. 验证 Zoekt 模式带 --path billing/sub 下推查询精准命中且不混入 billing-other 或 noise（即便 maxDocs=1）
	repo, err := findRepo(repoDir)
	if err != nil {
		t.Fatal(err)
	}
	directRes, err := zoektSearch(repo, "NEEDLE_TOKEN_42", &profileMatcher{}, "billing/sub", 1, 0)
	if err != nil {
		t.Fatalf("direct zoektSearch --path failed: %v", err)
	}
	if directRes.FileCount != 1 || directRes.Files[0].Path != "billing/sub/hit.go" {
		t.Fatalf("zoekt pushdown with maxDocs=1 missed scoped file: %+v", directRes)
	}

	zoektOut, err := captureStdoutForTest(t, func() error {
		return cmdSearch([]string{"--repo", repoDir, "--path", "billing/sub", "--max", "1", "--format", "json", "NEEDLE_TOKEN_42"})
	})
	if err != nil {
		t.Fatalf("zoekt cmdSearch --path failed: %v", err)
	}
	var zRes searchResult
	if err := json.Unmarshal([]byte(zoektOut), &zRes); err != nil {
		t.Fatalf("unmarshal zoekt searchResult: %v\nraw=%s", err, zoektOut)
	}
	if zRes.Engine != "zoekt" || zRes.Path != "billing/sub" || zRes.FileCount != 1 || zRes.Files[0].Path != "billing/sub/hit.go" {
		t.Fatalf("unexpected zoekt scoped search result: %+v", zRes)
	}

	// 3. 验证 --no-index (rg-fallback) 同样遵循 --path 且不存在子路径返回 0 命中无报错
	if _, lookErr := exec.LookPath("rg"); lookErr == nil {
		rgOut, err := captureStdoutForTest(t, func() error {
			return cmdSearch([]string{"--repo", repoDir, "--no-index", "--path", "billing/sub", "--format", "json", "NEEDLE_TOKEN_42"})
		})
		if err != nil {
			t.Fatalf("rg cmdSearch --path failed: %v", err)
		}
		var rRes searchResult
		if err := json.Unmarshal([]byte(rgOut), &rRes); err != nil {
			t.Fatalf("unmarshal rg searchResult: %v\nraw=%s", err, rgOut)
		}
		if rRes.Engine != "rg-fallback" || rRes.FileCount != 1 || rRes.Files[0].Path != "billing/sub/hit.go" {
			t.Fatalf("unexpected rg scoped search result: %+v", rRes)
		}

		missOut, err := captureStdoutForTest(t, func() error {
			return cmdSearch([]string{"--repo", repoDir, "--no-index", "--path", "does-not-exist", "--format", "json", "NEEDLE_TOKEN_42"})
		})
		if err != nil {
			t.Fatalf("rg cmdSearch missing --path failed: %v", err)
		}
		var mRes searchResult
		if err := json.Unmarshal([]byte(missOut), &mRes); err != nil {
			t.Fatal(err)
		}
		if mRes.FileCount != 0 {
			t.Fatalf("expected 0 hits for non-existent --path, got %+v", mRes)
		}
	}
}

// TestSubcommandsSupportPathScopeAcrossSkeletonSymbolStatsImpactAst 验证skeleton/symbol/stats/impact/ast均一致支持--path子目录与Glob过滤
func TestSubcommandsSupportPathScopeAcrossSkeletonSymbolStatsImpactAst(t *testing.T) {
	t.Setenv("ARC_IDX_NO_USAGE_LOG", "1")
	t.Setenv("ARC_IDX_CACHE_DIR", t.TempDir())
	repoDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repoDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(repoDir, "pkg", "alpha", "service.go"), `package alpha

type AlphaService struct{}

func (s *AlphaService) RunAlpha(userID int64) error {
	_ = userID
	return nil
}
`)
	writeTestFile(t, filepath.Join(repoDir, "pkg", "beta", "service.go"), `package beta

type BetaService struct{}

func (s *BetaService) RunBeta(userID int64) error {
	_ = userID
	return nil
}
`)

	// 1. skeleton 支持 --path 子目录、--path Glob 以及 --path + 相对单文件组合
	skelOut, err := captureStdoutForTest(t, func() error {
		return cmdSkeleton([]string{"--repo", repoDir, "--path", "pkg/alpha", "--format", "json"})
	})
	if err != nil {
		t.Fatalf("cmdSkeleton --path dir failed: %v", err)
	}
	var skelResp skeletonQueryResponse
	if err := json.Unmarshal([]byte(skelOut), &skelResp); err != nil {
		t.Fatal(err)
	}
	if skelResp.FileCount != 1 || skelResp.Files[0].Path != "pkg/alpha/service.go" {
		t.Fatalf("unexpected skeleton dir scope: %+v", skelResp)
	}

	globSkelOut, err := captureStdoutForTest(t, func() error {
		return cmdSkeleton([]string{"--repo", repoDir, "--path", "pkg/beta/*.go", "--format", "json"})
	})
	if err != nil {
		t.Fatalf("cmdSkeleton --path glob failed: %v", err)
	}
	var globSkel skeletonQueryResponse
	if err := json.Unmarshal([]byte(globSkelOut), &globSkel); err != nil {
		t.Fatal(err)
	}
	if globSkel.FileCount != 1 || globSkel.Files[0].Path != "pkg/beta/service.go" {
		t.Fatalf("unexpected skeleton glob scope: %+v", globSkel)
	}

	relSkelOut, err := captureStdoutForTest(t, func() error {
		return cmdSkeleton([]string{"--repo", repoDir, "--path", "pkg/alpha", "service.go", "--format", "json"})
	})
	if err != nil {
		t.Fatalf("cmdSkeleton --path dir + rel file failed: %v", err)
	}
	var relSkel skeletonQueryResponse
	if err := json.Unmarshal([]byte(relSkelOut), &relSkel); err != nil {
		t.Fatal(err)
	}
	if relSkel.FileCount != 1 || relSkel.Files[0].Path != "pkg/alpha/service.go" {
		t.Fatalf("unexpected skeleton dir+file scope: %+v", relSkel)
	}

	// 2. stats 支持 --path 与位置参数双入口并回填 Path 字段
	statsOut, err := captureStdoutForTest(t, func() error {
		return cmdStats([]string{"--repo", repoDir, "--path", "pkg/alpha", "--format", "json"})
	})
	if err != nil {
		t.Fatalf("cmdStats --path failed: %v", err)
	}
	var statsResp statsQueryResponse
	if err := json.Unmarshal([]byte(statsOut), &statsResp); err != nil {
		t.Fatal(err)
	}
	if statsResp.Path != "pkg/alpha" || statsResp.Total.Files != 1 {
		t.Fatalf("unexpected stats scoped response: %+v", statsResp)
	}

	// 3. impact 支持 --path 仅扫描指定子目录引用
	impactOut, err := captureStdoutForTest(t, func() error {
		return cmdImpact([]string{"--repo", repoDir, "--path", "pkg/alpha", "--format", "json", "users.id"})
	})
	if err != nil {
		t.Fatalf("cmdImpact --path failed: %v", err)
	}
	var impactResp ImpactReport
	if err := json.Unmarshal([]byte(impactOut), &impactResp); err != nil {
		t.Fatal(err)
	}
	if len(impactResp.ProdReferences) == 0 {
		t.Fatalf("expected impact refs in pkg/alpha, got %+v", impactResp)
	}
	for _, ref := range impactResp.ProdReferences {
		if !strings.HasPrefix(ref.File, "pkg/alpha/") {
			t.Fatalf("impact leaked out-of-scope file %s", ref.File)
		}
	}

	// 4. symbol 支持 --path 过滤 tags 结果（若本机安装 Universal Ctags）
	if _, lookErr := exec.LookPath("ctags"); lookErr == nil {
		symOut, err := captureStdoutForTest(t, func() error {
			return cmdSymbol([]string{"--repo", repoDir, "--path", "pkg/alpha", "--format", "json", "Service"})
		})
		if err != nil {
			t.Fatalf("cmdSymbol --path failed: %v", err)
		}
		var symResp symbolQueryResponse
		if err := json.Unmarshal([]byte(symOut), &symResp); err != nil {
			t.Fatal(err)
		}
		if symResp.Count == 0 {
			t.Fatalf("expected symbols in pkg/alpha, got %+v", symResp)
		}
		for _, s := range symResp.Symbols {
			if !strings.HasPrefix(s.Path, "pkg/alpha/") {
				t.Fatalf("symbol leaked out-of-scope path %s", s.Path)
			}
		}
	}

	// 5. ast 支持 --path 子目录与 Glob 过滤（若本机安装 ast-grep/sg）
	if _, err1 := exec.LookPath("ast-grep"); err1 == nil {
		astOut, err := captureStdoutForTest(t, func() error {
			return cmdAst([]string{"--repo", repoDir, "--path", "pkg/alpha/*.go", "--lang", "go", "--format", "json", "type $NAME struct {}"})
		})
		if err != nil {
			t.Fatalf("cmdAst --path glob failed: %v", err)
		}
		var astResp astQueryResponse
		if err := json.Unmarshal([]byte(astOut), &astResp); err != nil {
			t.Fatal(err)
		}
		if astResp.Count != 1 || astResp.Matches[0].File != "pkg/alpha/service.go" {
			t.Fatalf("unexpected ast scoped matches: %+v", astResp)
		}
	}

	// 6. 验证 exitCodeForError 对 nil / ErrHelp / cliUsageError / 普通错误的映射关系
	if got := exitCodeForError(nil); got != 0 {
		t.Fatalf("exitCodeForError(nil) = %d, want 0", got)
	}
	if got := exitCodeForError(flag.ErrHelp); got != 0 {
		t.Fatalf("exitCodeForError(ErrHelp) = %d, want 0", got)
	}
	if got := exitCodeForError(newCLIUsageError("bad flag")); got != 2 {
		t.Fatalf("exitCodeForError(usage) = %d, want 2", got)
	}
	if got := exitCodeForError(errors.New("runtime boom")); got != 1 {
		t.Fatalf("exitCodeForError(runtime) = %d, want 1", got)
	}
}

// TestSelfTeachingUsageCardsAndPiCallerDetection 验证未知--query/缺位置参数输出含示例与相邻命令分流的自解释卡片并识别pi宿主
func TestSelfTeachingUsageCardsAndPiCallerDetection(t *testing.T) {
	// 1. 验证 files --query 与 search --query 触发 exit 2 时，detail 携带位置参数语法、示例、sibling routing 与 arc prime 提示
	filesErr := cmdFiles([]string{"--query", "southbound.html"})
	var uErr *cliUsageError
	if !errors.As(filesErr, &uErr) || exitCodeForError(filesErr) != 2 {
		t.Fatalf("expected cliUsageError exit 2 for files --query, got %v", filesErr)
	}
	for _, token := range []string{
		"arc idx files [pattern]",
		"POSITIONAL (no --query flag)",
		"arc idx skeleton <path>",
		"arc idx search '<query>'",
		"arc prime --repo .",
	} {
		if !strings.Contains(uErr.detail, token) {
			t.Fatalf("files --query usage card missing %q:\n%s", token, uErr.detail)
		}
	}

	searchErr := cmdSearch([]string{"--query", "fake_orbien"})
	if !errors.As(searchErr, &uErr) || exitCodeForError(searchErr) != 2 {
		t.Fatalf("expected cliUsageError exit 2 for search --query, got %v", searchErr)
	}
	for _, token := range []string{
		"arc idx search '<zoekt-query>'",
		"POSITIONAL (no --query flag)",
		"arc idx symbol <name> --exact",
		"arc prime --repo .",
	} {
		if !strings.Contains(uErr.detail, token) {
			t.Fatalf("search --query usage card missing %q:\n%s", token, uErr.detail)
		}
	}

	missingSearchErr := cmdSearch(nil)
	if !errors.As(missingSearchErr, &uErr) || exitCodeForError(missingSearchErr) != 2 {
		t.Fatalf("expected cliUsageError exit 2 for missing search query, got %v", missingSearchErr)
	}

	// 2. 验证 detectCallerAgent 支持 PI_CODING_AGENT_DIR / ARC_AGENT=pi
	t.Setenv("ARC_AGENT", "")
	t.Setenv("CLAUDECODE", "")
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	t.Setenv("CODEX_SANDBOX", "")
	t.Setenv("CODEX_CI", "")
	t.Setenv("CURSOR_TRACE_ID", "")
	t.Setenv("ANTIGRAVITY_CLI", "")
	t.Setenv("GEMINI_CLI", "")
	t.Setenv("GROK_CLI", "")
	t.Setenv("PI_CODING_AGENT_DIR", "/tmp/pi-agent")
	if got := detectCallerAgent(); got != "pi" {
		t.Fatalf("detectCallerAgent() with PI_CODING_AGENT_DIR = %q, want pi", got)
	}
}
