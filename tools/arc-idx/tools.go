package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// ---- arc-idx symbol -------------------------------------------------------

// symbolEntry mirrors the ctags JSON line format we care about.
type symbolEntry struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Line       int    `json:"line"`
	EndLine    int    `json:"end,omitempty"`
	Kind       string `json:"kind"`
	Language   string `json:"language,omitempty"`
	Scope      string `json:"scope,omitempty"`
	ScopeKind  string `json:"scopeKind,omitempty"`
	ScopeChain string `json:"scope_chain,omitempty"`
	Access     string `json:"access,omitempty"`
	Signature  string `json:"signature,omitempty"`
}

func cmdSymbol(args []string) error {
	sfs := newSubFlagSet("symbol")
	repoDir := sfs.fl.String("repo", ".", "repository root or any directory inside it")
	pathOpt := sfs.fl.String("path", "", "restrict to a subdirectory, file, or target repository path")
	kind := sfs.fl.String("kind", "", "filter by ctags kind (func, struct, class, method, ...)")
	lang := sfs.fl.String("lang", "", "filter by language")
	exact := sfs.fl.Bool("exact", false, "exact name match instead of substring")
	format := sfs.fl.String("format", "ai-md", "output format: json | ai-md")
	limit := sfs.fl.Int("max", 100, "maximum symbols to return")
	positional, err := sfs.parseInterleaved(args)
	if err != nil {
		return err
	}
	repo, pathScope, err := resolveRepoAndPathScope(*repoDir, *pathOpt)
	if err != nil {
		return err
	}
	if _, err := os.Stat(repo.TagsFile); err != nil {
		walked, werr := walkRepo(repo)
		if werr != nil {
			return werr
		}
		if err := buildTags(repo, walked); err != nil {
			return fmt.Errorf("no tags file and rebuild failed: %w", err)
		}
	}
	needle := ""
	if len(positional) > 0 {
		needle = positional[0]
	}

	f, err := os.Open(repo.TagsFile)
	if err != nil {
		return err
	}
	defer f.Close()

	var out []symbolEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var e symbolEntry
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.Name == "" {
			continue
		}
		e.Path = normalizeTagPath(e.Path, repo.Root)
		if !matchesPathScope(e.Path, pathScope) {
			continue
		}
		if e.Scope != "" {
			e.ScopeChain = formatScopeChain(e.Scope, e.Name)
		}
		if needle != "" {
			if *exact && e.Name != needle {
				continue
			}
			if !*exact && !strings.Contains(strings.ToLower(e.Name), strings.ToLower(needle)) {
				continue
			}
		}
		if *kind != "" && !strings.EqualFold(e.Kind, *kind) {
			continue
		}
		if *lang != "" && !strings.EqualFold(e.Language, *lang) {
			continue
		}
		out = append(out, e)
		if len(out) >= *limit {
			break
		}
	}
	recordUsageMetrics(repo.Root, "ctags", needle, *format, false, len(out), 0)
	if *format == "json" {
		return emitRawJSON(json.MarshalIndent(symbolQueryResponse{Query: needle, Count: len(out), Symbols: out}, "", "  "))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## symbols %q — %d hits\n\n", needle, len(out))
	for _, e := range out {
		fmt.Fprintf(&b, "- `%s` %s", e.Kind, e.Name)
		if e.Signature != "" {
			fmt.Fprintf(&b, "`%s`", e.Signature)
		}
		if e.ScopeChain != "" {
			fmt.Fprintf(&b, " [%s]", e.ScopeChain)
		} else if e.Scope != "" {
			fmt.Fprintf(&b, " (in %s %s)", e.ScopeKind, e.Scope)
		}
		if e.EndLine > e.Line {
			fmt.Fprintf(&b, " — %s:%d–%d\n", e.Path, e.Line, e.EndLine)
		} else {
			fmt.Fprintf(&b, " — %s:%d\n", e.Path, e.Line)
		}
	}
	md := b.String()
	addUsageOutputBytes(len(md))
	fmt.Print(md)
	return nil
}

// normalizeTagPath rewrites ctags paths to repo-relative form.
func normalizeTagPath(p, root string) string {
	if filepath.IsAbs(p) {
		if rel, err := filepath.Rel(root, p); err == nil {
			return filepath.ToSlash(rel)
		}
	}
	return strings.TrimPrefix(filepath.ToSlash(p), "./")
}

// ---- arc-idx ast ----------------------------------------------------------

func cmdAst(args []string) error {
	sfs := newSubFlagSet("ast")
	repoDir := sfs.fl.String("repo", ".", "repository root or any directory inside it")
	pathOpt := sfs.fl.String("path", "", "restrict to a subdirectory, file, or target repository path")
	lang := sfs.fl.String("lang", "", "ast-grep language (required)")
	format := sfs.fl.String("format", "ai-md", "output format: json | ai-md")
	positional, err := sfs.parseInterleaved(args)
	if err != nil {
		return err
	}
	if len(positional) < 1 || *lang == "" {
		return sfs.usageError("missing required --lang <L> and/or positional '<pattern>' argument")
	}
	pattern := positional[0]
	paths := positional[1:]

	repo, pathScope, err := resolveRepoAndPathScope(*repoDir, *pathOpt)
	if err != nil {
		return err
	}
	isGlobScope := strings.ContainsAny(pathScope, "*?[")
	if pathScope != "" && !isGlobScope {
		if len(paths) == 0 {
			paths = []string{pathScope}
		} else {
			resolved := make([]string, 0, len(paths))
			for _, p := range paths {
				if !filepath.IsAbs(p) {
					if _, statErr := os.Stat(filepath.Join(repo.Root, p)); statErr != nil {
						candidate := filepath.Join(pathScope, p)
						if _, cErr := os.Stat(filepath.Join(repo.Root, candidate)); cErr == nil {
							p = candidate
						}
					}
				}
				resolved = append(resolved, p)
			}
			paths = resolved
		}
	}
	sgBin, err := exec.LookPath("ast-grep")
	if err != nil {
		if sgBin, err = exec.LookPath("sg"); err != nil {
			return fmt.Errorf("ast-grep is not installed (brew install ast-grep)")
		}
	}
	sgArgs := []string{"run", "--lang", *lang, "--pattern", pattern, "--json=stream"}
	if len(paths) > 0 {
		sgArgs = append(sgArgs, paths...)
	} else {
		sgArgs = append(sgArgs, ".")
	}
	cmd := exec.Command(sgBin, sgArgs...)
	cmd.Dir = repo.Root
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return fmt.Errorf("ast-grep: %s", strings.TrimSpace(string(ee.Stderr)))
		}
		return err
	}

	var matches []astMatchItem
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" {
			continue
		}
		var ev struct {
			File  string `json:"file"`
			Lines string `json:"lines"`
			Range struct {
				Start struct {
					Line int `json:"line"`
				} `json:"start"`
			} `json:"range"`
		}
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		relFile := strings.TrimPrefix(filepath.ToSlash(ev.File), "./")
		if !matchesPathScope(relFile, pathScope) {
			continue
		}
		matches = append(matches, astMatchItem{
			File:  relFile,
			Line:  ev.Range.Start.Line + 1, // ast-grep lines are 0-based
			Lines: ev.Lines,
		})
	}
	recordUsageMetrics(repo.Root, "ast-grep", *lang+":"+pattern, *format, false, len(matches), 0)
	if *format == "json" {
		return emitRawJSON(json.MarshalIndent(astQueryResponse{Pattern: pattern, Lang: *lang, Count: len(matches), Matches: matches}, "", "  "))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## ast %s %q — %d matches\n\n", *lang, pattern, len(matches))
	for _, mt := range matches {
		fmt.Fprintf(&b, "### %s:%d\n```%s\n%s\n```\n\n", mt.File, mt.Line, *lang, strings.TrimRight(mt.Lines, "\n"))
	}
	md := b.String()
	addUsageOutputBytes(len(md))
	fmt.Print(md)
	return nil
}

// ---- arc-idx files --------------------------------------------------------

func cmdFiles(args []string) error {
	sfs := newSubFlagSet("files")
	repoDir := sfs.fl.String("repo", ".", "repository root or any directory inside it")
	pathOpt := sfs.fl.String("path", "", "restrict to a subdirectory, file, or target repository path")
	profile := sfs.fl.String("profile", "", "restrict to a config profile")
	format := sfs.fl.String("format", "plain", "output format: plain | json | ai-md")
	positional, err := sfs.parseInterleaved(args)
	if err != nil {
		return err
	}
	switch *format {
	case "plain", "json", "ai-md":
	default:
		return sfs.usageError(fmt.Sprintf("unsupported --format %q (expected plain|json|ai-md)", *format))
	}
	repo, pathScope, err := resolveRepoAndPathScope(*repoDir, *pathOpt)
	if err != nil {
		return err
	}
	m, err := repo.matcher(*profile)
	if err != nil {
		return err
	}
	var patRe = func(string) bool { return true }
	if len(positional) > 0 {
		re, err := globToRegexp("**/*" + positional[0] + "*")
		if err != nil {
			return err
		}
		lower := strings.ToLower(positional[0])
		patRe = func(p string) bool {
			return re.MatchString(p) || strings.Contains(strings.ToLower(p), lower)
		}
	}
	files, err := walkRepoScope(repo, pathScope)
	if err != nil {
		return err
	}
	var out []string
	for _, f := range files {
		if m.match(f) && matchesPathScope(f, pathScope) && patRe(f) {
			out = append(out, f)
		}
	}
	sort.Strings(out)

	var queryParts []string
	if strings.TrimSpace(*pathOpt) != "" {
		queryParts = append(queryParts, orDefault(pathScope, strings.TrimSpace(*pathOpt)))
	}
	if len(positional) > 0 {
		queryParts = append(queryParts, positional...)
	}
	usageQuery := strings.Join(queryParts, ",")
	recordUsageMetrics(repo.Root, "walk", usageQuery, *format, false, len(out), 0)
	if *format == "json" {
		return emitRawJSON(json.MarshalIndent(filesListResponse{
			Path:    pathScope,
			Profile: *profile,
			Count:   len(out),
			Files:   out,
		}, "", "  "))
	}
	if *format == "ai-md" {
		var b strings.Builder
		if usageQuery != "" {
			fmt.Fprintf(&b, "## files %q — %d matches\n\n", usageQuery, len(out))
		} else {
			fmt.Fprintf(&b, "## files — %d matches\n\n", len(out))
		}
		for _, f := range out {
			fmt.Fprintf(&b, "- `%s`\n", f)
		}
		md := b.String()
		addUsageOutputBytes(len(md))
		fmt.Print(md)
		return nil
	}
	totalBytes := 0
	for _, f := range out {
		fmt.Println(f)
		totalBytes += len(f) + 1
	}
	addUsageOutputBytes(totalBytes)
	return nil
}

// ---- arc-idx stats --------------------------------------------------------

func cmdStats(args []string) error {
	sfs := newSubFlagSet("stats")
	repoDir := sfs.fl.String("repo", ".", "repository root or any directory inside it")
	pathOpt := sfs.fl.String("path", "", "restrict to a subdirectory, file, or target repository path")
	profile := sfs.fl.String("profile", "", "restrict to a config profile")
	format := sfs.fl.String("format", "ai-md", "output format: json | ai-md")
	positional, err := sfs.parseInterleaved(args)
	if err != nil {
		return err
	}
	effectivePath := strings.TrimSpace(*pathOpt)
	if effectivePath == "" && len(positional) > 0 {
		effectivePath = positional[0]
	}
	repo, pathScope, err := resolveRepoAndPathScope(*repoDir, effectivePath)
	if err != nil {
		return err
	}
	m, err := repo.matcher(*profile)
	if err != nil {
		return err
	}
	files, err := walkRepoScope(repo, pathScope)
	if err != nil {
		return err
	}
	stats := map[string]*langStatItem{}
	total := langStatItem{}
	for _, rel := range files {
		if !m.match(rel) || !matchesPathScope(rel, pathScope) {
			continue
		}
		ext := strings.ToLower(filepath.Ext(rel))
		if ext == "" {
			ext = "(none)"
		}
		content, err := os.ReadFile(filepath.Join(repo.Root, rel))
		if err != nil {
			continue
		}
		lines := strings.Count(string(content), "\n") + 1
		s, ok := stats[ext]
		if !ok {
			s = &langStatItem{}
			stats[ext] = s
		}
		s.Files++
		s.Lines += lines
		total.Files++
		total.Lines += lines
	}
	scopeLabel := orDefault(*profile, "all")
	if pathScope != "" {
		scopeLabel = scopeLabel + ", path=" + pathScope
	}
	recordUsageMetrics(repo.Root, "walk", scopeLabel, *format, false, total.Files, 0)
	if *format == "json" {
		return emitRawJSON(json.MarshalIndent(statsQueryResponse{
			Path:        pathScope,
			Profile:     *profile,
			Total:       total,
			ByExtension: stats,
		}, "", "  "))
	}
	keys := make([]string, 0, len(stats))
	for k := range stats {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return stats[keys[i]].Lines > stats[keys[j]].Lines })
	var b strings.Builder
	fmt.Fprintf(&b, "## stats (profile: %s)\n\n| ext | files | lines |\n|---|---|---|\n", scopeLabel)
	for _, k := range keys {
		fmt.Fprintf(&b, "| %s | %d | %d |\n", k, stats[k].Files, stats[k].Lines)
	}
	fmt.Fprintf(&b, "| **total** | **%d** | **%d** |\n", total.Files, total.Lines)
	md := b.String()
	addUsageOutputBytes(len(md))
	fmt.Print(md)
	return nil
}
