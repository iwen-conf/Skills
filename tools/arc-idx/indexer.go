package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sourcegraph/zoekt"
	zindex "github.com/sourcegraph/zoekt/index"
)

// cmdIndex rebuilds the zoekt shards and the ctags symbol table for the repo.
// Both builds run concurrently and saturate the available cores.
func cmdIndex(args []string) error {
	sfs := newSubFlagSet("index")
	repoDir := sfs.fl.String("repo", ".", "repository root or any directory inside it")
	quiet := sfs.fl.Bool("quiet", false, "suppress progress output")
	force := sfs.fl.Bool("force", false, "force full rebuild ignoring content-hash manifest")
	requireComplete := sfs.fl.Bool("require-complete", false, "fail rather than acknowledging a file-count-limited index")
	if _, err := sfs.parseInterleaved(args); err != nil {
		return err
	}
	repo, err := findRepo(*repoDir)
	if err != nil {
		return err
	}
	start := time.Now()

	files, err := walkRepo(repo, *requireComplete)
	if err != nil {
		return err
	}
	if *requireComplete && len(files) >= repo.Cfg.MaxFiles {
		return fmt.Errorf("index reached max_files=%d; incomplete results cannot be acknowledged (raise the limit or narrow scope)", repo.Cfg.MaxFiles)
	}

	currHashes := collectRepoHashes(repo, files)
	if !*force && hasShards(repo) {
		if prev := loadManifest(repo); prev != nil {
			changed, removed := diffManifest(prev.Files, currHashes)
			if len(changed) == 0 && len(removed) == 0 {
				if !*quiet {
					fmt.Printf("index up-to-date (%d files, 0 changed) in %s\n",
						len(files), time.Since(start).Round(time.Millisecond))
				}
				recordUsageMetrics(repo.Root, "zoekt+ctags", "up-to-date", "plain", false, len(files), 0)
				return nil
			}
		}
	}

	var wg sync.WaitGroup
	var zoektErr, tagsErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		zoektErr = buildZoekt(repo, files)
	}()
	go func() {
		defer wg.Done()
		tagsErr = buildTags(repo, files)
	}()
	wg.Wait()

	if zoektErr != nil {
		return fmt.Errorf("zoekt build: %w", zoektErr)
	}
	_ = saveManifest(repo, currHashes)
	if tagsErr != nil {
		if *requireComplete {
			return fmt.Errorf("ctags build failed: %w", tagsErr)
		}
		if !*quiet {
			fmt.Fprintf(os.Stderr, "warning: ctags build failed: %v\n", tagsErr)
		}
	}
	if !*quiet {
		fmt.Printf("indexed %d files from %s into %s in %s\n",
			len(files), repo.Root, repo.IndexDir, time.Since(start).Round(time.Millisecond))
	}
	recordUsageMetrics(repo.Root, "zoekt+ctags", "", "plain", false, len(files), 0)
	return nil
}

// walkRepo returns repo-relative paths of every indexable file.
func walkRepo(repo *Repo, requireComplete ...bool) ([]string, error) {
	strict := len(requireComplete) > 0 && requireComplete[0]
	if !strict {
		if fastFiles, ok, err := walkRepoGitFast(repo, false); ok && err == nil {
			return fastFiles, nil
		}
	}
	ignore := repo.ignoreSet()
	var files []string
	err := filepath.WalkDir(repo.Root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if strict {
				return err
			}
			return nil // legacy best-effort queries may skip unreadable trees
		}
		name := d.Name()
		if d.IsDir() {
			if path != repo.Root && (ignore[name] || strings.HasPrefix(name, ".") && name != ".") {
				if name == ".github" { // keep CI configs searchable
					return nil
				}
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			if strict {
				return err
			}
			return nil
		}
		if info.Size() > int64(repo.Cfg.SizeMax) || info.Size() == 0 {
			return nil
		}
		rel, err := filepath.Rel(repo.Root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if repo.ignoredFile(rel) || !repo.indexableExt(rel) {
			return nil
		}
		files = append(files, rel)
		if len(files) >= repo.Cfg.MaxFiles {
			fmt.Fprintf(os.Stderr, "warning: hit max_files=%d; narrow ignore_dirs/profiles or raise max_files in config.json\n", repo.Cfg.MaxFiles)
			return fs.SkipAll
		}
		return nil
	})
	return files, err
}

// walkRepoScope 优先仅遍历指定仓内子目录或单文件以加速查询并避免在伞根目录触发全局 MaxFiles 截断
// 请求体
// repo 已解析的目标仓库上下文指针
// pathScope 规范化相对子路径或Glob过滤表达式（空串时回退全仓遍历）
// 响应体
// files 满足忽略规则与扩展名白名单的相对路径列表
// err 目录遍历错误
func walkRepoScope(repo *Repo, pathScope string) ([]string, error) {
	// 1. 全仓范围或含 Glob 通配符时回退全仓枚举，由上层 matchesPathScope 统一过滤
	cleanScope := strings.Trim(strings.TrimPrefix(filepath.ToSlash(pathScope), "./"), "/")
	if cleanScope == "" || cleanScope == "." || strings.ContainsAny(cleanScope, "*?[") {
		return walkRepo(repo)
	}
	// 2. Git 仓库优先用 git ls-files pathspec 直接限定子树范围
	if fastFiles, ok, err := walkRepoGitFast(repo, false, cleanScope); ok && err == nil {
		return fastFiles, nil
	}
	// 3. 非 Git 目录直接按单文件或目标子树局部遍历，避免扫描无关兄弟仓库
	targetAbs := filepath.Join(repo.Root, filepath.FromSlash(cleanScope))
	info, statErr := os.Stat(targetAbs)
	if statErr != nil {
		return nil, nil
	}
	ignore := repo.ignoreSet()
	if !info.IsDir() {
		if hasIgnoredSegment(cleanScope, ignore) || !info.Mode().IsRegular() ||
			info.Size() == 0 || info.Size() > int64(repo.Cfg.SizeMax) ||
			repo.ignoredFile(cleanScope) || !repo.indexableExt(cleanScope) {
			return nil, nil
		}
		return []string{cleanScope}, nil
	}
	if hasIgnoredSegment(cleanScope+"/sentinel", ignore) {
		return nil, nil
	}
	var files []string
	err := filepath.WalkDir(targetAbs, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if path != targetAbs && (ignore[name] || strings.HasPrefix(name, ".") && name != ".") {
				if name == ".github" {
					return nil
				}
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		fi, fiErr := d.Info()
		if fiErr != nil || fi.Size() == 0 || fi.Size() > int64(repo.Cfg.SizeMax) {
			return nil
		}
		rel, rErr := filepath.Rel(repo.Root, path)
		if rErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if repo.ignoredFile(rel) || !repo.indexableExt(rel) {
			return nil
		}
		files = append(files, rel)
		if len(files) >= repo.Cfg.MaxFiles {
			return fs.SkipAll
		}
		return nil
	})
	sort.Strings(files)
	return files, err
}

// buildZoekt writes fresh shards for the given file list.
func buildZoekt(repo *Repo, files []string) error {
	if err := os.MkdirAll(repo.IndexDir, 0o755); err != nil {
		return err
	}
	opts := zindex.Options{
		IndexDir:    repo.IndexDir,
		Parallelism: runtime.NumCPU(),
		SizeMax:     repo.Cfg.SizeMax,
		RepositoryDescription: zoekt.Repository{
			Name: repo.Name,
		},
	}
	if ctags, err := exec.LookPath("ctags"); err == nil {
		opts.CTagsPath = ctags
	}
	opts.SetDefaults()

	builder, err := zindex.NewBuilder(opts)
	if err != nil {
		return err
	}
	for _, rel := range files {
		content, err := os.ReadFile(filepath.Join(repo.Root, rel))
		if err != nil {
			return fmt.Errorf("cannot read indexed source file %q: %w", rel, err)
		}
		if bytes.IndexByte(content, 0) >= 0 {
			continue // binary
		}
		if err := builder.AddFile(rel, content); err != nil {
			return err
		}
	}
	return builder.Finish()
}

// buildTags regenerates .ai-code-index/tags.json (one ctags JSON object per
// line). The walked file list is piped via -L so ctags never re-crawls the
// tree itself — scope stays identical to the zoekt shards.
func buildTags(repo *Repo, files []string) error {
	ctagsBin, err := exec.LookPath("ctags")
	if err != nil {
		return fmt.Errorf("ctags not installed")
	}
	if err := os.MkdirAll(repo.MetaDir, 0o755); err != nil {
		return err
	}
	// ctags refuses to overwrite a file it does not recognize as a tag file
	// (the JSON format has no pseudo-tag header), so always start fresh.
	os.Remove(repo.TagsFile)
	cmd := exec.Command(ctagsBin,
		"--output-format=json",
		"--fields=+neKlsSat",
		"--langmap=TypeScript:+.tsx.mts.cts.ets,JavaScript:+.jsx.mjs.cjs",
		"--tag-relative=never",
		"-L", "-",
		"-f", repo.TagsFile,
	)
	cmd.Dir = repo.Root
	cmd.Stdin = strings.NewReader(strings.Join(files, "\n"))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// indexMTime returns the newest shard modification time, or zero if absent.
func indexMTime(repo *Repo) time.Time {
	var newest time.Time
	entries, err := os.ReadDir(repo.IndexDir)
	if err != nil {
		return newest
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".zoekt") {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	return newest
}

// hasShards reports whether any zoekt shard exists for the repo.
func hasShards(repo *Repo) bool {
	return !indexMTime(repo).IsZero()
}
