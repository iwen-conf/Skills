package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp/syntax"
	"sort"
	"strings"
	"time"

	"github.com/sourcegraph/zoekt"
	"github.com/sourcegraph/zoekt/query"
	zsearch "github.com/sourcegraph/zoekt/search"
)

// searchResult is the stable JSON shape emitted by `arc-idx search`.
type searchResult struct {
	Query      string       `json:"query"`
	Path       string       `json:"path,omitempty"`
	Profile    string       `json:"profile,omitempty"`
	Engine     string       `json:"engine"` // "zoekt" or "rg-fallback"
	FileCount  int          `json:"file_count"`
	MatchCount int          `json:"match_count"`
	Duration   string       `json:"duration"`
	Files      []fileResult `json:"files"`
}

type fileResult struct {
	Path     string      `json:"path"`
	Layer    string      `json:"layer,omitempty"`
	Language string      `json:"language,omitempty"`
	Score    float64     `json:"score,omitempty"`
	Matches  []lineMatch `json:"matches"`
}

type lineMatch struct {
	Line   int      `json:"line"`
	Text   string   `json:"text"`
	Before []string `json:"before,omitempty"`
	After  []string `json:"after,omitempty"`
}

func cmdSearch(args []string) error {
	sfs := newSubFlagSet("search")
	repoDir := sfs.fl.String("repo", ".", "repository root or any directory inside it")
	pathOpt := sfs.fl.String("path", "", "restrict results to a subdirectory, file, or target repository path")
	profile := sfs.fl.String("profile", "", "restrict results to a config profile")
	format := sfs.fl.String("format", "ai-md", "output format: json | ai-md")
	maxDocs := sfs.fl.Int("max", 50, "maximum files to return")
	contextLines := sfs.fl.Int("context", 0, "context lines around each match")
	noIndex := sfs.fl.Bool("no-index", false, "skip zoekt and use ripgrep directly")
	prodOnly := sfs.fl.Bool("prod-only", false, "exclude tests and markdown docs")
	positional, err := sfs.parseInterleaved(args)
	if err != nil {
		return err
	}
	if len(positional) < 1 {
		return sfs.usageError("missing positional '<zoekt-query>' argument")
	}
	switch *format {
	case "ai-md", "json":
	default:
		return sfs.usageError(fmt.Sprintf("unsupported --format %q (expected json|ai-md)", *format))
	}
	qstr := strings.Join(positional, " ")
	repo, pathScope, err := resolveRepoAndPathScope(*repoDir, *pathOpt)
	if err != nil {
		return err
	}
	m, err := repo.matcher(*profile)
	if err != nil {
		return err
	}

	start := time.Now()
	candidateMax := max(*maxDocs*8, 400)
	var res *searchResult
	if !*noIndex && hasShards(repo) {
		res, err = zoektSearch(repo, qstr, m, pathScope, candidateMax, *contextLines)
	} else {
		res, err = rgSearch(repo, qstr, m, pathScope, candidateMax, *contextLines)
	}
	if err != nil {
		return err
	}
	rankAndFilterSearch(res, *prodOnly, *maxDocs)
	res.Query = qstr
	res.Path = pathScope
	res.Profile = *profile
	res.Duration = time.Since(start).Round(time.Millisecond).String()
	usageQuery := qstr
	if pathScope != "" {
		usageQuery = qstr + " [path=" + pathScope + "]"
	}
	recordUsageMetrics(repo.Root, res.Engine, usageQuery, *format, *prodOnly, res.MatchCount, 0)
	return emitSearch(res, *format)
}

func rankAndFilterSearch(res *searchResult, prodOnly bool, maxDocs int) {
	filtered := make([]fileResult, 0, len(res.Files))
	matchCount := 0
	for _, f := range res.Files {
		layer := pathLayer(f.Path)
		if prodOnly && (layer == "test" || layer == "doc") {
			continue
		}
		f.Layer = layer
		base := f.Score
		if base <= 0 {
			base = 1.0
		}
		f.Score = base * layerWeight(layer)
		filtered = append(filtered, f)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		return filtered[i].Score > filtered[j].Score
	})
	if len(filtered) > maxDocs {
		filtered = filtered[:maxDocs]
	}
	for _, f := range filtered {
		matchCount += len(f.Matches)
	}
	res.Files = filtered
	res.FileCount = len(filtered)
	res.MatchCount = matchCount
}

// zoektSearch 通过本地 Zoekt 索引执行查询并下推 profile 与 --path 文件范围约束
// 请求体
// repo 目标仓库上下文指针
// qstr Zoekt 检索表达式字符串
// m 已编译的 profile 匹配器指针
// pathScope 规范化相对子路径或Glob过滤表达式
// maxDocs 最大返回文件数
// contextLines 匹配行上下文行数
// 响应体
// res 结构化搜索结果指针
// err 查询解析、索引打开或检索超时错误
func zoektSearch(repo *Repo, qstr string, m *profileMatcher, pathScope string, maxDocs, contextLines int) (*searchResult, error) {
	// 1. 解析检索串并将 profile 与 --path 文件名过滤下推至 Zoekt 查询 AST
	q, err := query.Parse(qstr)
	if err != nil {
		return nil, fmt.Errorf("query parse: %w", err)
	}
	q = query.Simplify(scopedFileQuery(m, pathScope, q))

	// 2. 打开本地分片目录并执行带超时的 Zoekt 检索
	searcher, err := zsearch.NewDirectorySearcher(repo.IndexDir)
	if err != nil {
		return nil, fmt.Errorf("open index %s: %w (run `arc idx index`)", repo.IndexDir, err)
	}
	defer searcher.Close()

	opts := &zoekt.SearchOptions{
		MaxDocDisplayCount: maxDocs * 2, // headroom for post-hoc profile and prod-only ranking
		NumContextLines:    contextLines,
		ShardMaxMatchCount: 100_000,
		TotalMaxMatchCount: 200_000,
		MaxWallTime:        10 * time.Second,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	sr, err := searcher.Search(ctx, q, opts)
	if err != nil {
		return nil, err
	}

	res := &searchResult{Engine: "zoekt"}
	for _, fm := range sr.Files {
		if !m.match(fm.FileName) || !matchesPathScope(fm.FileName, pathScope) {
			continue
		}
		fr := fileResult{Path: fm.FileName, Language: fm.Language, Score: fm.Score}
		for _, lm := range fm.LineMatches {
			if lm.FileName {
				continue
			}
			fr.Matches = append(fr.Matches, lineMatch{
				Line:   lm.LineNumber,
				Text:   truncateLine(strings.TrimRight(string(lm.Line), "\n")),
				Before: splitContext(lm.Before),
				After:  splitContext(lm.After),
			})
		}
		if len(fr.Matches) == 0 && len(fm.LineMatches) > 0 {
			// filename-only match: still report the file
			fr.Matches = []lineMatch{}
		}
		res.MatchCount += len(fr.Matches)
		res.Files = append(res.Files, fr)
		if len(res.Files) >= maxDocs {
			break
		}
	}
	res.FileCount = len(res.Files)
	return res, nil
}

func splitContext(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	for i, l := range lines {
		lines[i] = truncateLine(l)
	}
	return lines
}

// truncateLine keeps AI context clean: minified or generated single-line
// blobs are cut at 300 runes with an ellipsis marker.
func truncateLine(s string) string {
	const max = 300
	if len(s) <= max {
		return s
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + " …(truncated)"
}

// rgSearch 在无 Zoekt 索引或显式 --no-index 时调用 ripgrep 执行回退检索并应用 --path 范围过滤
// 请求体
// repo 目标仓库上下文指针
// qstr 原始检索表达式字符串
// m 已编译的 profile 匹配器指针
// pathScope 规范化相对子路径或Glob过滤表达式
// maxDocs 最大返回文件数
// contextLines 匹配行上下文行数
// 响应体
// res 结构化搜索结果指针
// err ripgrep 缺失等环境错误
func rgSearch(repo *Repo, qstr string, m *profileMatcher, pathScope string, maxDocs, contextLines int) (*searchResult, error) {
	// 1. 定位 ripgrep 并翻译 Zoekt 原子与 --path 目标扫描目录
	rgBin, err := exec.LookPath("rg")
	if err != nil {
		return nil, fmt.Errorf("no zoekt index and rg not installed; run `arc idx index`")
	}
	pattern, rgArgs := translateQueryToRg(qstr)
	rgArgs = append(rgArgs, "--json", "--max-count", "20")
	if contextLines > 0 {
		rgArgs = append(rgArgs, "-C", fmt.Sprint(contextLines))
	}
	for _, d := range repo.Cfg.IgnoreDirs {
		rgArgs = append(rgArgs, "--glob", "!"+d)
	}
	target := "."
	if pathScope != "" && !strings.ContainsAny(pathScope, "*?[") {
		cleanScope := strings.Trim(strings.TrimPrefix(filepath.ToSlash(pathScope), "./"), "/")
		if cleanScope != "" && cleanScope != "." {
			if _, statErr := os.Stat(filepath.Join(repo.Root, filepath.FromSlash(cleanScope))); statErr != nil {
				return &searchResult{Engine: "rg-fallback"}, nil
			}
			target = cleanScope
		}
	}
	rgArgs = append(rgArgs, "--", pattern, target)
	cmd := exec.Command(rgBin, rgArgs...)
	cmd.Dir = repo.Root
	out, _ := cmd.Output() // rg exits 1 on zero matches; that is not an error

	res := &searchResult{Engine: "rg-fallback"}
	byFile := map[string]*fileResult{}
	var order []string
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" {
			continue
		}
		var ev struct {
			Type string `json:"type"`
			Data struct {
				Path struct {
					Text string `json:"text"`
				} `json:"path"`
				Lines struct {
					Text string `json:"text"`
				} `json:"lines"`
				LineNumber int `json:"line_number"`
			} `json:"data"`
		}
		if json.Unmarshal([]byte(line), &ev) != nil || ev.Type != "match" {
			continue
		}
		rel := strings.TrimPrefix(ev.Data.Path.Text, "./")
		if !m.match(rel) || !matchesPathScope(rel, pathScope) {
			continue
		}
		fr, ok := byFile[rel]
		if !ok {
			if len(order) >= maxDocs {
				continue
			}
			fr = &fileResult{Path: rel}
			byFile[rel] = fr
			order = append(order, rel)
		}
		fr.Matches = append(fr.Matches, lineMatch{
			Line: ev.Data.LineNumber,
			Text: truncateLine(strings.TrimRight(ev.Data.Lines.Text, "\n")),
		})
		res.MatchCount++
	}
	for _, p := range order {
		res.Files = append(res.Files, *byFile[p])
	}
	res.FileCount = len(res.Files)
	return res, nil
}

// translateQueryToRg strips zoekt atoms into rg flags where a direct
// equivalent exists and returns the residual pattern.
func translateQueryToRg(qstr string) (string, []string) {
	var terms, rgArgs []string
	caseSensitive := false
	for _, tok := range strings.Fields(qstr) {
		switch {
		case strings.HasPrefix(tok, "f:"):
			rgArgs = append(rgArgs, "--glob", "*"+strings.Trim(strings.TrimPrefix(tok, "f:"), `\^$`)+"*")
		case strings.HasPrefix(tok, "lang:"):
			rgArgs = append(rgArgs, "--type", strings.TrimPrefix(tok, "lang:"))
		case tok == "case:yes":
			caseSensitive = true
		case strings.HasPrefix(tok, "sym:"):
			terms = append(terms, strings.TrimPrefix(tok, "sym:"))
		default:
			terms = append(terms, tok)
		}
	}
	if !caseSensitive {
		rgArgs = append(rgArgs, "-i")
	}
	return strings.Join(terms, ".*"), rgArgs
}

// profileFileQuery builds a zoekt query restriction from profile globs so
// filtering happens inside the engine as well as post-hoc.
//
// Include globs are a union (a file matching ANY include is in the profile);
// they must be OR-ed before being AND-ed with the base query. AND-ing each
// include directly (the pre-DEF-C-13 shape) made any multi-include profile
// unsatisfiable at the engine, so `search --profile` always returned zero.
func profileFileQuery(m *profileMatcher, base query.Q) query.Q {
	if len(m.include) == 0 && len(m.exclude) == 0 {
		return base
	}
	qs := []query.Q{base}
	var inc []query.Q
	for _, re := range m.include {
		if sre, err := syntax.Parse(re.String(), syntax.Perl); err == nil {
			inc = append(inc, &query.Regexp{Regexp: sre, FileName: true})
		}
	}
	if len(inc) > 0 {
		if len(inc) == 1 {
			qs = append(qs, inc[0])
		} else {
			qs = append(qs, query.NewOr(inc...))
		}
	}
	for _, re := range m.exclude {
		if sre, err := syntax.Parse(re.String(), syntax.Perl); err == nil {
			qs = append(qs, &query.Not{Child: &query.Regexp{Regexp: sre, FileName: true}})
		}
	}
	if len(qs) == 1 {
		return base
	}
	return query.NewAnd(qs...)
}

// scopedFileQuery 将 profile 规则与 --path 子路径范围一并下推至 Zoekt 文件名查询，避免全局截断漏检
// 请求体
// m 已编译的 profile 匹配器指针
// pathScope 规范化相对子路径或Glob过滤表达式
// base 原始解析后的 Zoekt 查询节点
// 响应体
// q 附加文件范围约束后的 Zoekt 查询节点
func scopedFileQuery(m *profileMatcher, pathScope string, base query.Q) query.Q {
	// 1. 先叠加 profile 文件名约束，再在指定 --path 时下推文件名正则约束
	q := profileFileQuery(m, base)
	re, err := pathScopeRegexp(pathScope)
	if err != nil || re == nil {
		return q
	}
	sre, err := syntax.Parse(re.String(), syntax.Perl)
	if err != nil {
		return q
	}
	return query.NewAnd(q, &query.Regexp{Regexp: sre, FileName: true})
}
