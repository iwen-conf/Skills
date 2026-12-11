package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	maxUsageLogBytes   int64 = 10 << 20
	maxUsageQueryRunes       = 160
	maxUsageErrorRunes       = 200
)

var (
	usageStateMu sync.Mutex
	activeUsage  usageMetricsDraft

	reSecretBearer = regexp.MustCompile(`\b(sk-[A-Za-z0-9_\-]{12,}|gh[pousr]_[A-Za-z0-9]{12,}|AKIA[0-9A-Z]{12,}|xox[baprs]-[A-Za-z0-9\-]{10,})\b`)
	reSecretKV     = regexp.MustCompile(`(?i)\b(token|password|passwd|secret|apikey|api_key|authorization)\s*([:=])\s*[^\s&"',;]+`)
)

// usageMetricsDraft 暂存单次 CLI 调用期间由具体子命令回填的仓库、引擎与命中数指标
type usageMetricsDraft struct {
	// repo 规范化仓库根目录路径
	repo string
	// engine 实际执行的检索或解析后端标识
	engine string
	// query 检索词、符号名或目标路径摘要
	query string
	// format 请求输出格式（ai-md/json/plain）
	format string
	// prodOnly 是否开启生产代码过滤
	prodOnly bool
	// resultCount 返回命中数、符号数或文件数
	resultCount int
	// outputBytes 写入标准输出的字节长度
	outputBytes int
	// recorded 是否已有子命令显式写入指标
	recorded bool
}

// usageLogEntry 描述写入 usage.jsonl 的单条结构化使用日志事件
type usageLogEntry struct {
	// TS 事件UTC时间戳（RFC3339）
	TS string `json:"ts"`
	// Cmd 执行的 arc idx 子命令名
	Cmd string `json:"cmd"`
	// Repo 目标仓库绝对路径
	Repo string `json:"repo,omitempty"`
	// RepoName 目标仓库目录名
	RepoName string `json:"repo_name,omitempty"`
	// Agent 自动识别的调用方Agent宿主名称
	Agent string `json:"agent"`
	// Engine 实际生效的后端引擎名称（zoekt/rg-fallback/ctags+ast等）
	Engine string `json:"engine,omitempty"`
	// Query 脱敏截断后的查询词或目标路径摘要
	Query string `json:"query,omitempty"`
	// Format 输出格式
	Format string `json:"format,omitempty"`
	// ProdOnly 是否启用 --prod-only 过滤
	ProdOnly bool `json:"prod_only,omitempty"`
	// ResultCount 命中数、符号数或耦合项总数
	ResultCount int `json:"result_count"`
	// OutputBytes 标准输出载荷字节数（用于估算Token开销）
	OutputBytes int `json:"output_bytes"`
	// DurationMS 命令端到端执行耗时毫秒数
	DurationMS int64 `json:"duration_ms"`
	// ExitCode 进程退出码（0表示成功）
	ExitCode int `json:"exit_code"`
	// Error 失败时的脱敏错误摘要
	Error string `json:"error,omitempty"`
}

// usageCommandStat 描述按子命令聚合的调用量、零命中、报错与耗时统计
type usageCommandStat struct {
	// Cmd 子命令名称
	Cmd string `json:"cmd"`
	// Calls 调用总次数
	Calls int `json:"calls"`
	// ZeroHits 零命中次数
	ZeroHits int `json:"zero_hits"`
	// Errors 报错退出次数
	Errors int `json:"errors"`
	// AvgMS 平均耗时毫秒数
	AvgMS int64 `json:"avg_ms"`
	// AvgBytes 平均输出字节数
	AvgBytes int `json:"avg_bytes"`
}

// usageMissItem 描述高频零命中或报错查询以便后续针对性优化
type usageMissItem struct {
	// Cmd 子命令名称
	Cmd string `json:"cmd"`
	// Query 脱敏后的查询或目标参数
	Query string `json:"query"`
	// Engine 执行引擎名称
	Engine string `json:"engine,omitempty"`
	// RepoName 所属仓库名称
	RepoName string `json:"repo_name,omitempty"`
	// Count 累计发生次数
	Count int `json:"count"`
	// LastError 最近一次报错信息（如有）
	LastError string `json:"last_error,omitempty"`
}

// resetUsageMetrics 重置单次命令调用的遥测草稿状态（测试或命令启动时调用）
// 请求体
// 无
// 响应体
// 无
func resetUsageMetrics() {
	// 1. 加锁清空当前进程内临时指标草稿
	usageStateMu.Lock()
	activeUsage = usageMetricsDraft{}
	usageStateMu.Unlock()
}

// recordUsageMetrics 由各子命令登记仓库路径、引擎、查询词、命中数与输出大小
// 请求体
// repoRoot 目标仓库根目录路径
// engine 实际执行的后端引擎标识
// query 原始查询词或目标路径摘要
// format 输出格式
// prodOnly 是否启用 --prod-only
// resultCount 命中条目或符号数量
// outputBytes 已知输出字节数（传0时保留已累加值）
// 响应体
// 无
func recordUsageMetrics(repoRoot, engine, query, format string, prodOnly bool, resultCount, outputBytes int) {
	// 1. 加锁更新本次调用的结构化遥测草稿
	usageStateMu.Lock()
	defer usageStateMu.Unlock()
	if repoRoot != "" {
		activeUsage.repo = repoRoot
	}
	if engine != "" {
		activeUsage.engine = engine
	}
	if query != "" {
		activeUsage.query = query
	}
	if format != "" {
		activeUsage.format = format
	}
	activeUsage.prodOnly = prodOnly
	activeUsage.resultCount = resultCount
	if outputBytes > 0 {
		activeUsage.outputBytes = outputBytes
	}
	activeUsage.recorded = true
}

// addUsageOutputBytes 累加标准输出写入字节数以准确估算上下文 Token 消耗
// 请求体
// n 本次写入标准输出的字节数
// 响应体
// 无
func addUsageOutputBytes(n int) {
	// 1. 仅在正字节数时加锁累加输出总量
	if n <= 0 {
		return
	}
	usageStateMu.Lock()
	activeUsage.outputBytes += n
	usageStateMu.Unlock()
}

// shouldLogUsageCommand 判断当前子命令与环境变量是否应记录使用日志
// 请求体
// cmd 子命令名称
// 响应体
// ok 需要写入使用日志时返回 true
func shouldLogUsageCommand(cmd string) bool {
	// 1. 尊重显式关闭开关与子进程名探测测试标志，跳过纯帮助/版本/usage自身命令
	if os.Getenv("ARC_IDX_NO_USAGE_LOG") == "1" || os.Getenv("ARC_IDX_RUN_MAIN") == "1" {
		return false
	}
	switch cmd {
	case "usage", "help", "--help", "-h", "version", "--version", "-v", "watch":
		return false
	default:
		return true
	}
}

// resolveUsageLogPath 解析全局使用日志 usage.jsonl 的落盘路径（永不污染目标仓库工作树）
// 请求体
// 无
// 响应体
// logPath 解析后的 usage.jsonl 绝对路径
func resolveUsageLogPath() string {
	// 1. 优先读取显式 ARC_IDX_USAGE_LOG，再回退缓存目录与默认 ~/.cache/ai-code-index/usage.jsonl
	if env := strings.TrimSpace(os.Getenv("ARC_IDX_USAGE_LOG")); env != "" {
		return expandHome(env)
	}
	if env := strings.TrimSpace(os.Getenv("ARC_IDX_CACHE_DIR")); env != "" {
		return filepath.Join(expandHome(env), "usage.jsonl")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".cache", "ai-code-index", "usage.jsonl")
}

// detectCallerAgent 根据环境变量自动识别触发本次查询的 AI Agent 宿主类型
// 请求体
// 无
// 响应体
// agent 规范化调用方标识（claude/codex/cursor/gemini/grok/pi/cli）
func detectCallerAgent() string {
	// 1. 优先使用显式 ARC_AGENT 覆盖，其次按主流 Agent 宿主环境变量识别
	if explicit := strings.TrimSpace(os.Getenv("ARC_AGENT")); explicit != "" {
		return sanitizeUsageText(strings.ToLower(explicit), 32)
	}
	switch {
	case os.Getenv("CLAUDECODE") != "" || os.Getenv("CLAUDE_PROJECT_DIR") != "":
		return "claude"
	case os.Getenv("CODEX_SANDBOX") != "" || os.Getenv("CODEX_CI") != "":
		return "codex"
	case os.Getenv("CURSOR_TRACE_ID") != "":
		return "cursor"
	case os.Getenv("ANTIGRAVITY_CLI") != "" || os.Getenv("GEMINI_CLI") != "":
		return "gemini"
	case os.Getenv("GROK_CLI") != "":
		return "grok"
	case os.Getenv("PI_CODING_AGENT_DIR") != "" || os.Getenv("PI_AGENT") != "" || os.Getenv("PI_SESSION_ID") != "" || os.Getenv("PI_CLI") != "":
		return "pi"
	default:
		return "cli"
	}
}

// sanitizeUsageText 脱敏查询或错误信息中的密钥凭证片段并按字符上限截断
// 请求体
// raw 原始文本字符串
// maxRunes 最大保留Unicode字符数
// 响应体
// clean 脱敏且单行紧凑的文本结果
func sanitizeUsageText(raw string, maxRunes int) string {
	// 1. 折叠换行与多空白并替换常见凭证前缀与键值对
	s := strings.Join(strings.Fields(raw), " ")
	s = reSecretBearer.ReplaceAllString(s, "[REDACTED]")
	s = reSecretKV.ReplaceAllString(s, "${1}${2}[REDACTED]")
	if maxRunes <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "…"
	}
	return s
}

// flushUsageLog 在命令结束时以失败静默方式追加一条 JSONL 使用记录并自动轮转大日志
// 请求体
// cmd 子命令名称
// args 原始命令行参数切片
// start 命令启动时间
// runErr 命令执行返回的错误（成功为nil）
// 响应体
// 无
func flushUsageLog(cmd string, args []string, start time.Time, runErr error) {
	// 1. 过滤不记录命令并快照内存遥测草稿
	if !shouldLogUsageCommand(cmd) {
		return
	}
	logPath := resolveUsageLogPath()
	if logPath == "" {
		return
	}
	usageStateMu.Lock()
	draft := activeUsage
	activeUsage = usageMetricsDraft{}
	usageStateMu.Unlock()

	repo := draft.repo
	if repo == "" {
		if wd, err := os.Getwd(); err == nil {
			repo = wd
		}
	}
	query := draft.query
	if query == "" && len(args) > 0 {
		query = strings.Join(args, " ")
	}
	exitCode := 0
	errMsg := ""
	if runErr != nil {
		exitCode = exitCodeForError(runErr)
		errMsg = sanitizeUsageText(runErr.Error(), maxUsageErrorRunes)
	}
	entry := usageLogEntry{
		TS:          time.Now().UTC().Format(time.RFC3339),
		Cmd:         cmd,
		Repo:        repo,
		RepoName:    filepath.Base(repo),
		Agent:       detectCallerAgent(),
		Engine:      draft.engine,
		Query:       sanitizeUsageText(query, maxUsageQueryRunes),
		Format:      draft.format,
		ProdOnly:    draft.prodOnly,
		ResultCount: draft.resultCount,
		OutputBytes: draft.outputBytes,
		DurationMS:  time.Since(start).Milliseconds(),
		ExitCode:    exitCode,
		Error:       errMsg,
	}

	// 2. 容错创建缓存目录、按10MiB阈值轮转并以0600权限追加单行JSON
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return
	}
	if st, err := os.Stat(logPath); err == nil && st.Size() >= maxUsageLogBytes {
		_ = os.Rename(logPath, logPath+".1")
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		return
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(raw, '\n'))
	_ = f.Close()
}

// cmdUsage 统计分析本地 usage.jsonl 遥测日志并输出调用分布、引擎占比、P50/P95耗时与高频零命中清单
// 请求体
// args 命令行参数切片
// 响应体
// err 参数解析、日志读取或编码错误
func cmdUsage(args []string) error {
	// 1. 解析过滤窗口、仓库筛选、零命中过滤、清空开关与输出格式标志
	sfs := newSubFlagSet("usage")
	repoDir := sfs.fl.String("repo", "", "filter events to a single repository root")
	days := sfs.fl.Int("days", 30, "time window in days (0 = all recorded history)")
	tailN := sfs.fl.Int("tail", 10, "number of recent matching events to display")
	zeroOnly := sfs.fl.Bool("zero-hits", false, "show only zero-hit or failing calls in recent list")
	clearLog := sfs.fl.Bool("clear", false, "clear local usage.jsonl log files")
	formatMode := sfs.fl.String("format", "ai-md", "output format: json | ai-md")
	if _, err := sfs.parseInterleaved(args); err != nil {
		return err
	}
	logPath := resolveUsageLogPath()
	if *clearLog {
		_ = os.Remove(logPath)
		_ = os.Remove(logPath + ".1")
		if *formatMode == "json" {
			return emitRawJSON(json.MarshalIndent(usageReportResponse{LogPath: logPath, Days: *days}, "", "  "))
		}
		fmt.Printf("Cleared arc idx usage log at %s\n", logPath)
		return nil
	}

	filterRepo := ""
	if strings.TrimSpace(*repoDir) != "" {
		if r, err := findRepo(*repoDir); err == nil {
			filterRepo = filepath.Clean(r.Root)
		} else if abs, aErr := filepath.Abs(*repoDir); aErr == nil {
			filterRepo = filepath.Clean(abs)
		}
	}

	// 2. 读取时间窗口内的历史事件并计算分命令、分引擎、分Agent与高频零命中汇总
	entries := readUsageLogEntries(logPath, *days, filterRepo)
	rep := buildUsageReport(logPath, *days, entries, *tailN, *zeroOnly)
	if *formatMode == "json" {
		return emitRawJSON(json.MarshalIndent(rep, "", "  "))
	}
	fmt.Print(renderUsageMarkdown(rep))
	return nil
}

// readUsageLogEntries 读取并按时间窗口与仓库路径筛选 usage.jsonl 历史记录
// 请求体
// logPath usage.jsonl 文件路径
// days 保留天数（0表示不限制）
// filterRepo 规范化仓库过滤路径（为空不过滤）
// 响应体
// entries 符合筛选条件的日志记录切片
func readUsageLogEntries(logPath string, days int, filterRepo string) []usageLogEntry {
	// 1. 依次读取轮转旧文件与当前日志，跳过损坏行并按时间与仓库过滤
	var cutoff time.Time
	if days > 0 {
		cutoff = time.Now().UTC().Add(-time.Duration(days) * 24 * time.Hour)
	}
	var entries []usageLogEntry
	for _, p := range []string{logPath + ".1", logPath} {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 256<<10), 2<<20)
		for sc.Scan() {
			var e usageLogEntry
			if json.Unmarshal(sc.Bytes(), &e) != nil || e.Cmd == "" {
				continue
			}
			if !cutoff.IsZero() {
				if ts, tErr := time.Parse(time.RFC3339, e.TS); tErr == nil && ts.Before(cutoff) {
					continue
				}
			}
			if filterRepo != "" && filepath.Clean(e.Repo) != filterRepo {
				continue
			}
			entries = append(entries, e)
		}
		_ = f.Close()
	}
	return entries
}

// isQueryUsageCmd 判断子命令是否属于查询型命令（用于准确统计零命中率）
// 请求体
// cmd 子命令名称
// 响应体
// isQuery 属于检索/骨架/影响面查询命令时返回 true
func isQueryUsageCmd(cmd string) bool {
	// 1. 仅对检索类子命令将 result_count==0 计为零命中
	switch cmd {
	case "search", "symbol", "symbols", "skeleton", "impact", "ast", "struct", "files":
		return true
	default:
		return false
	}
}

// buildUsageReport 将原始日志记录聚合为可指导后续优化的结构化统计报告
// 请求体
// logPath 日志文件路径
// days 统计时间窗口天数
// entries 筛选后的日志事件列表
// tailN 最近事件保留条数
// zeroOnly 最近列表是否仅保留零命中与报错项
// 响应体
// rep 汇总统计响应结构体
func buildUsageReport(logPath string, days int, entries []usageLogEntry, tailN int, zeroOnly bool) usageReportResponse {
	// 1. 聚合分命令、分引擎、分Agent、P50/P95延迟与高频零命中查询
	rep := usageReportResponse{
		LogPath:  logPath,
		Days:     days,
		ByEngine: map[string]int{},
		ByAgent:  map[string]int{},
	}
	type cmdAcc struct {
		calls      int
		zeroHits   int
		errors     int
		totalMS    int64
		totalBytes int64
	}
	byCmd := map[string]*cmdAcc{}
	missMap := map[string]*usageMissItem{}
	durations := make([]int64, 0, len(entries))
	var recentPool []usageLogEntry

	for _, e := range entries {
		rep.TotalCalls++
		rep.TotalOutputBytes += int64(e.OutputBytes)
		durations = append(durations, e.DurationMS)
		if e.Engine != "" {
			rep.ByEngine[e.Engine]++
		}
		agent := orDefault(e.Agent, "cli")
		rep.ByAgent[agent]++

		acc := byCmd[e.Cmd]
		if acc == nil {
			acc = &cmdAcc{}
			byCmd[e.Cmd] = acc
		}
		acc.calls++
		acc.totalMS += e.DurationMS
		acc.totalBytes += int64(e.OutputBytes)

		isZero := isQueryUsageCmd(e.Cmd) && e.ExitCode == 0 && e.ResultCount == 0
		isErr := e.ExitCode != 0
		if isZero {
			rep.ZeroHitCalls++
			acc.zeroHits++
		}
		if isErr {
			rep.ErrorCalls++
			acc.errors++
		}
		if isZero || isErr {
			mKey := e.Cmd + "|" + e.Query + "|" + e.RepoName
			item := missMap[mKey]
			if item == nil {
				item = &usageMissItem{Cmd: e.Cmd, Query: e.Query, Engine: e.Engine, RepoName: e.RepoName}
				missMap[mKey] = item
			}
			item.Count++
			if e.Error != "" {
				item.LastError = e.Error
			}
		}
		if !zeroOnly || isZero || isErr {
			recentPool = append(recentPool, e)
		}
	}

	// 2. 计算估算Token量、分位耗时与按频次排序的输出切片
	rep.EstTokens = rep.TotalOutputBytes / 4
	if len(durations) > 0 {
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		rep.P50MS = durations[(len(durations)-1)*50/100]
		rep.P95MS = durations[(len(durations)-1)*95/100]
	}
	for cmd, acc := range byCmd {
		rep.ByCommand = append(rep.ByCommand, usageCommandStat{
			Cmd:      cmd,
			Calls:    acc.calls,
			ZeroHits: acc.zeroHits,
			Errors:   acc.errors,
			AvgMS:    acc.totalMS / int64(acc.calls),
			AvgBytes: int(acc.totalBytes / int64(acc.calls)),
		})
	}
	sort.Slice(rep.ByCommand, func(i, j int) bool {
		if rep.ByCommand[i].Calls != rep.ByCommand[j].Calls {
			return rep.ByCommand[i].Calls > rep.ByCommand[j].Calls
		}
		return rep.ByCommand[i].Cmd < rep.ByCommand[j].Cmd
	})
	for _, item := range missMap {
		rep.TopZeroHits = append(rep.TopZeroHits, *item)
	}
	sort.Slice(rep.TopZeroHits, func(i, j int) bool {
		if rep.TopZeroHits[i].Count != rep.TopZeroHits[j].Count {
			return rep.TopZeroHits[i].Count > rep.TopZeroHits[j].Count
		}
		return rep.TopZeroHits[i].Query < rep.TopZeroHits[j].Query
	})
	if len(rep.TopZeroHits) > 10 {
		rep.TopZeroHits = rep.TopZeroHits[:10]
	}
	if tailN > 0 && len(recentPool) > 0 {
		start := max(0, len(recentPool)-tailN)
		rep.Recent = recentPool[start:]
	}
	return rep
}

// renderUsageMarkdown 将使用遥测汇总渲染为简洁可读的 Markdown 仪表盘
// 请求体
// rep 使用统计汇总结构体
// 响应体
// md Markdown 格式文本
func renderUsageMarkdown(rep usageReportResponse) string {
	// 1. 输出概览指标、分命令表、引擎/Agent分布与高频零命中优化清单
	var b strings.Builder
	window := "all history"
	if rep.Days > 0 {
		window = fmt.Sprintf("last %d days", rep.Days)
	}
	fmt.Fprintf(&b, "## arc idx usage (%s)\n\n", window)
	fmt.Fprintf(&b, "- Log: `%s`\n", rep.LogPath)
	fmt.Fprintf(&b, "- Total Calls: **%d** · Zero-Hit Queries: **%d** · Errors: **%d**\n", rep.TotalCalls, rep.ZeroHitCalls, rep.ErrorCalls)
	fmt.Fprintf(&b, "- Latency: P50=**%dms** · P95=**%dms** · Output: **%.1f KB** (~%d est tokens)\n", rep.P50MS, rep.P95MS, float64(rep.TotalOutputBytes)/1024.0, rep.EstTokens)
	if len(rep.ByEngine) > 0 {
		var engParts []string
		for k, v := range rep.ByEngine {
			engParts = append(engParts, fmt.Sprintf("%s=%d", k, v))
		}
		sort.Strings(engParts)
		fmt.Fprintf(&b, "- Engines: `%s`\n", strings.Join(engParts, "`, `"))
	}
	if len(rep.ByAgent) > 0 {
		var agParts []string
		for k, v := range rep.ByAgent {
			agParts = append(agParts, fmt.Sprintf("%s=%d", k, v))
		}
		sort.Strings(agParts)
		fmt.Fprintf(&b, "- Agents: `%s`\n", strings.Join(agParts, "`, `"))
	}
	if len(rep.ByCommand) > 0 {
		b.WriteString("\n### By Command\n\n| Command | Calls | Zero-Hits | Errors | Avg Latency | Avg Output |\n|---|---|---|---|---|---|\n")
		for _, c := range rep.ByCommand {
			fmt.Fprintf(&b, "| `%s` | %d | %d | %d | %dms | %d B |\n", c.Cmd, c.Calls, c.ZeroHits, c.Errors, c.AvgMS, c.AvgBytes)
		}
	}
	if len(rep.TopZeroHits) > 0 {
		b.WriteString("\n### Top Zero-Hit / Failing Queries (Optimization Backlog)\n\n| Cmd | Count | Repo | Engine | Query | Last Error |\n|---|---|---|---|---|---|\n")
		for _, m := range rep.TopZeroHits {
			fmt.Fprintf(&b, "| `%s` | %d | `%s` | `%s` | `%s` | %s |\n", m.Cmd, m.Count, m.RepoName, m.Engine, m.Query, m.LastError)
		}
	}
	if len(rep.Recent) > 0 {
		b.WriteString("\n### Recent Calls\n\n")
		for _, e := range rep.Recent {
			fmt.Fprintf(&b, "- `%s` [%s/%s] `arc idx %s %s` -> hits=%d bytes=%d %dms exit=%d\n",
				e.TS, e.Agent, orDefault(e.Engine, "-"), e.Cmd, e.Query, e.ResultCount, e.OutputBytes, e.DurationMS, e.ExitCode)
		}
	}
	return b.String()
}
