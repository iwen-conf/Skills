package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	reSQLSelectFrom     = regexp.MustCompile(`(?is)\bSELECT\b.*?\bFROM\s+["` + "`" + `]?([a-zA-Z_][a-zA-Z0-9_.]*)["` + "`" + `]?`)
	reSQLInsertInto     = regexp.MustCompile(`(?is)\bINSERT\s+INTO\s+["` + "`" + `]?([a-zA-Z_][a-zA-Z0-9_.]*)["` + "`" + `]?`)
	reSQLUpdateTbl      = regexp.MustCompile(`(?is)\bUPDATE\s+["` + "`" + `]?([a-zA-Z_][a-zA-Z0-9_.]*)["` + "`" + `]?\s+SET\s+(.*?)(?:\bWHERE\s+(.*)|$)`)
	reSQLDeleteFrom     = regexp.MustCompile(`(?is)\bDELETE\s+FROM\s+["` + "`" + `]?([a-zA-Z_][a-zA-Z0-9_.]*)["` + "`" + `]?`)
	reSQLSetStatus      = regexp.MustCompile(`(?i)\b((?:[a-zA-Z_][a-zA-Z0-9_]*)?(?:status|state|phase|stage))\s*=\s*(?:'([^']+)'|"([^"]+)"|([?$:@][a-zA-Z0-9_]+))`)
	reSQLWhereStatus    = regexp.MustCompile(`(?i)\b((?:[a-zA-Z_][a-zA-Z0-9_]*)?(?:status|state|phase|stage|version|rev|revision|lock_version))\s*(=|IN)\s*(?:\(([^)]+)\)|'([^']+)'|"([^"]+)"|([?$:@][a-zA-Z0-9_]+))`)
	reSQLDeltaAssign    = regexp.MustCompile(`(?i)\b([a-zA-Z_][a-zA-Z0-9_]*)\s*=\s*([a-zA-Z_][a-zA-Z0-9_]*)\s*([+-])\s*([a-zA-Z0-9_?$:@]+)`)
	reSQLVersionCol     = regexp.MustCompile(`(?i)(version|rev|revision|lock_version|optimistic_lock)`)
	reSQLSoftDeleteCol  = regexp.MustCompile(`(?i)(deleted_at|is_deleted|archived_at)`)
	rePrismaOp          = regexp.MustCompile(`(?i)\b((?:this\.)?[a-zA-Z_$][a-zA-Z0-9_$]*)\.([a-zA-Z_][a-zA-Z0-9_]*)\.(findUnique|findFirst|findMany|create|createMany|update|updateMany|upsert|delete|deleteMany)\s*\(`)
	reTSTxCallbackParam = regexp.MustCompile(`(?i)\$?transaction\s*\(\s*(?:async\s*)?(?:\(\s*([a-zA-Z_$][a-zA-Z0-9_$]*)|([a-zA-Z_$][a-zA-Z0-9_$]*)\s*=>)`)
	reGormModelRef      = regexp.MustCompile(`(?i)(?:Model\(\s*&?([A-Za-z0-9_.]+)\{\}|Table\(\s*["` + "`" + `']([a-zA-Z0-9_.]+)["` + "`" + `']\s*\))`)
	reTSRoute           = regexp.MustCompile(`(?i)\b\w+\.(get|post|put|patch|delete)\s*\(\s*["` + "`" + `'](/[^"` + "`" + `']*)["` + "`" + `']\s*,\s*([a-zA-Z_$][a-zA-Z0-9_$.]*)`)
	reTSFuncDecl        = regexp.MustCompile(`^\s*(?:export\s+)?(?:async\s+)?function\s+([a-zA-Z_$][a-zA-Z0-9_$]*)\s*\(`)
	reTSMethodDecl      = regexp.MustCompile(`^\s*(?:public\s+|private\s+|protected\s+)?(?:async\s+)?([a-zA-Z_$][a-zA-Z0-9_$]*)\s*\([^)]*\)\s*(?::[^{]+)?\{`)
	rePyRouteDec        = regexp.MustCompile(`(?is)^\s*@[a-zA-Z_][a-zA-Z0-9_.]*\.(get|post|put|patch|delete|route)\s*\(\s*(?:path\s*=\s*)?["'](/[^"']*)["']`)
	rePyFuncDef         = regexp.MustCompile(`^\s*(?:async\s+)?def\s+([a-zA-Z_][a-zA-Z0-9_]*)\s*\(`)
	rePolyCall          = regexp.MustCompile(`\b(?:await\s+)?([a-zA-Z_][a-zA-Z0-9_]*(?:\.[a-zA-Z_][a-zA-Z0-9_]*)?)\s*\(`)
	rePolyEmit          = regexp.MustCompile(`(?i)\b(?:publish|emit|dispatch|produce|send_task|sendEvent)\s*\(\s*["` + "`" + `']([a-zA-Z0-9_.:/-]+)["` + "`" + `']`)
	rePolySub           = regexp.MustCompile(`(?i)\b(?:subscribe|on|consume|register_handler)\s*\(\s*["` + "`" + `']([a-zA-Z0-9_.:/-]+)["` + "`" + `']\s*,\s*([a-zA-Z_][a-zA-Z0-9_.]*)`)
)

// schemaTableNode 描述单张数据库表的状态列、金额列、版本列、软删列与外键引用关系
type schemaTableNode struct {
	// Table 数据表规范小写名称
	Table string
	// RawName 建表声明原始表名
	RawName string
	// File 建表或模型定义相对路径
	File string
	// Line 建表定义行号
	Line int
	// StatusCols 状态列名集合
	StatusCols []string
	// AmountCols 金额/余额列名集合
	AmountCols []string
	// VersionCols 版本号/乐观锁列名集合
	VersionCols []string
	// SoftDeleteCols 软删列名集合
	SoftDeleteCols []string
	// AllCols 建表声明的全部业务列名（小写，用于无物理 REFERENCES 时的 *_id 隐式外键推断）
	AllCols []string
	// ParentRefs 该表外键指向的父表集合
	ParentRefs []string
	// ChildTables 引用该表的子表集合（含级联）
	ChildTables []string
}

// schemaFKGraph 保存全仓解析得到的数据表元数据与多跳外键邻接图
type schemaFKGraph struct {
	// Tables 小写表名到表节点元数据的映射
	Tables map[string]*schemaTableNode
}

// buildSchemaFKGraph 扫描仓库全部 .sql 与 .prisma 建表定义，构建多跳外键依赖图
// 请求体
// absRoot 仓库绝对路径
// 响应体
// graph 全仓数据表与外键邻接图指针
// err 遍历目录错误
func buildSchemaFKGraph(absRoot string) (*schemaFKGraph, error) {
	// 1. 遍历生产 SQL 与 Prisma 文件收集表定义、列属性与 REFERENCES 外键边
	graph := &schemaFKGraph{Tables: map[string]*schemaTableNode{}}
	ensureTbl := func(rawName, file string, line int) *schemaTableNode {
		low := strings.ToLower(strings.Trim(rawName, "\"` "))
		if dot := strings.LastIndexByte(low, '.'); dot >= 0 {
			low = low[dot+1:]
		}
		if n, ok := graph.Tables[low]; ok {
			if n.File == "" && file != "" {
				n.File = file
				n.Line = line
			}
			return n
		}
		n := &schemaTableNode{Table: low, RawName: rawName, File: file, Line: line}
		graph.Tables[low] = n
		return n
	}

	err := filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return nil
		}
		if d.IsDir() {
			if path != absRoot && (wsIgnoreDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return fs.SkipDir
			}
			return nil
		}
		rel, rerr := filepath.Rel(absRoot, path)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		ext := strings.ToLower(filepath.Ext(rel))
		if isTestOrDocPath(rel, ext) || (ext != ".sql" && ext != ".prisma") {
			return nil
		}
		raw, rErr := os.ReadFile(path)
		if rErr != nil || len(raw) > 2<<20 {
			return nil
		}
		lines := strings.Split(string(raw), "\n")
		if ext == ".sql" {
			parseSQLTablesIntoGraph(lines, rel, ensureTbl)
		} else {
			parsePrismaModelsIntoGraph(lines, rel, ensureTbl)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	// 2. 基于显式外键及 *_id 命名约定补全隐式 ParentRefs 与反向 ChildTables 邻接表
	knownBySingular := map[string]string{}
	for low := range graph.Tables {
		knownBySingular[singularizeWord(low)] = low
		knownBySingular[low] = low
	}
	singularKeys := make([]string, 0, len(knownBySingular))
	for sk := range knownBySingular {
		singularKeys = append(singularKeys, sk)
	}
	sort.Slice(singularKeys, func(i, j int) bool {
		if len(singularKeys[i]) != len(singularKeys[j]) {
			return len(singularKeys[i]) > len(singularKeys[j])
		}
		return singularKeys[i] < singularKeys[j]
	})
	for _, node := range graph.Tables {
		for _, col := range node.AllCols {
			if !strings.HasSuffix(col, "_id") || col == "id" {
				continue
			}
			stem := strings.TrimSuffix(col, "_id")
			targetTbl := knownBySingular[stem]
			if targetTbl == "" {
				for _, sk := range singularKeys {
					if strings.HasSuffix(stem, "_"+sk) {
						targetTbl = knownBySingular[sk]
						break
					}
				}
			}
			if targetTbl != "" && targetTbl != node.Table {
				node.ParentRefs = appendUniqueStr(node.ParentRefs, targetTbl)
			}
		}
	}
	for _, node := range graph.Tables {
		for _, parent := range node.ParentRefs {
			if pNode := graph.Tables[parent]; pNode != nil {
				pNode.ChildTables = appendUniqueStr(pNode.ChildTables, node.Table)
			}
		}
	}
	for _, node := range graph.Tables {
		sort.Strings(node.ParentRefs)
		sort.Strings(node.ChildTables)
	}
	return graph, nil
}

// parseSQLTablesIntoGraph 从单个 SQL 文件中提取 CREATE TABLE 块的状态列、金额列、版本列与外键引用
// 请求体
// lines 文件按行切片
// rel 文件相对路径
// ensureTbl 获取或创建表节点的回调函数
// 响应体
// 无
func parseSQLTablesIntoGraph(lines []string, rel string, ensureTbl func(rawName, file string, line int) *schemaTableNode) {
	// 1. 逐块扫描 CREATE TABLE 定义，收集列类别与 REFERENCES 外键目标表
	for i := 0; i < len(lines); i++ {
		m := reWSCreateTable.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		tbl := strings.Trim(m[1], "\"`")
		node := ensureTbl(tbl, rel, i+1)
		end := i
		for j := i; j < len(lines); j++ {
			end = j
			if strings.Contains(lines[j], ";") {
				break
			}
		}
		for j := i + 1; j <= end; j++ {
			l := strings.TrimSpace(lines[j])
			if l == "" || strings.HasPrefix(l, "--") || strings.HasPrefix(l, ")") {
				continue
			}
			if ref := reWSReferences.FindStringSubmatch(l); ref != nil {
				parentLow := strings.ToLower(strings.Trim(ref[1], "\"`"))
				if parentLow != "" && parentLow != node.Table {
					node.ParentRefs = appendUniqueStr(node.ParentRefs, parentLow)
					ensureTbl(parentLow, "", 0)
				}
			}
			cm := reWSColLine.FindStringSubmatch(l)
			if cm == nil {
				continue
			}
			col := strings.ToLower(cm[1])
			switch col {
			case "primary", "foreign", "constraint", "unique", "index", "key", "check":
				continue
			}
			node.AllCols = appendUniqueStr(node.AllCols, col)
			if reWSStatus.MatchString(col) {
				node.StatusCols = appendUniqueStr(node.StatusCols, cm[1])
			}
			if reWSAmount.MatchString(col) {
				node.AmountCols = appendUniqueStr(node.AmountCols, cm[1])
			}
			if reSQLVersionCol.MatchString(col) {
				node.VersionCols = appendUniqueStr(node.VersionCols, cm[1])
			}
			if reSQLSoftDeleteCol.MatchString(col) {
				node.SoftDeleteCols = appendUniqueStr(node.SoftDeleteCols, cm[1])
			}
		}
		i = end
	}
}

// parsePrismaModelsIntoGraph 从 Prisma schema 提取 model 状态列与关联外键
// 请求体
// lines 文件按行切片
// rel 文件相对路径
// ensureTbl 获取或创建表节点的回调函数
// 响应体
// 无
func parsePrismaModelsIntoGraph(lines []string, rel string, ensureTbl func(rawName, file string, line int) *schemaTableNode) {
	// 1. 扫描 model <Name> { ... } 块收集状态/金额/版本列与 @relation 引用
	reModel := regexp.MustCompile(`^\s*model\s+([A-Z][a-zA-Z0-9_]*)\s*\{`)
	reRel := regexp.MustCompile(`^\s*[a-zA-Z_][a-zA-Z0-9_]*\s+([A-Z][a-zA-Z0-9_]*)\??\s+.*@relation\(`)
	for i := 0; i < len(lines); i++ {
		m := reModel.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		tbl := strings.ToLower(m[1])
		node := ensureTbl(tbl, rel, i+1)
		end := findEndBrace(lines, i)
		for j := i + 1; j <= end; j++ {
			tr := strings.TrimSpace(lines[j])
			if tr == "" || strings.HasPrefix(tr, "//") {
				continue
			}
			if rm := reRel.FindStringSubmatch(tr); rm != nil {
				parentLow := strings.ToLower(rm[1])
				if parentLow != node.Table {
					node.ParentRefs = appendUniqueStr(node.ParentRefs, parentLow)
					ensureTbl(parentLow, "", 0)
				}
			}
			parts := strings.Fields(tr)
			if len(parts) < 2 {
				continue
			}
			col := parts[0]
			colLow := strings.ToLower(col)
			if !strings.HasPrefix(colLow, "@") && colLow != "}" {
				node.AllCols = appendUniqueStr(node.AllCols, camelToSnakeGateToken(col))
			}
			if reWSStatus.MatchString(colLow) {
				node.StatusCols = appendUniqueStr(node.StatusCols, col)
			}
			if reWSAmount.MatchString(colLow) {
				node.AmountCols = appendUniqueStr(node.AmountCols, col)
			}
			if reSQLVersionCol.MatchString(colLow) {
				node.VersionCols = appendUniqueStr(node.VersionCols, col)
			}
			if reSQLSoftDeleteCol.MatchString(colLow) {
				node.SoftDeleteCols = appendUniqueStr(node.SoftDeleteCols, col)
			}
		}
		i = end
	}
}

// collectRecursiveCoupledTables 从种子表集合出发沿多跳外键邻接图 BFS 收集全部耦合表
// 请求体
// fkGraph 全仓数据表外键图指针
// seedTables 初始触碰或焦点数据表列表
// maxHops 最大外键扩散跳数
// 响应体
// coupled 按跳数与表名排序的耦合表摘要列表
func collectRecursiveCoupledTables(fkGraph *schemaFKGraph, seedTables []string, maxHops int) []CoupledTableSummary {
	// 1. 建立种子队列并沿 ChildTables 做带 visited 环保护的广度优先遍历
	if maxHops <= 0 {
		maxHops = 6
	}
	type bfsItem struct {
		table string
		hop   int
		chain []string
	}
	directSet := map[string]bool{}
	visited := map[string]bfsItem{}
	var queue []bfsItem
	for _, raw := range seedTables {
		tbl := normalizeTableToken(raw)
		if tbl == "" {
			continue
		}
		directSet[tbl] = true
		if _, seen := visited[tbl]; !seen {
			item := bfsItem{table: tbl, hop: 0, chain: []string{tbl}}
			visited[tbl] = item
			queue = append(queue, item)
		}
		// 兼容单复数表名查找（如 order -> orders）
		if fkGraph != nil {
			if _, ok := fkGraph.Tables[tbl]; !ok {
				if _, okPlural := fkGraph.Tables[tbl+"s"]; okPlural {
					pTbl := tbl + "s"
					directSet[pTbl] = true
					if _, seen := visited[pTbl]; !seen {
						item := bfsItem{table: pTbl, hop: 0, chain: []string{pTbl}}
						visited[pTbl] = item
						queue = append(queue, item)
					}
				}
			}
		}
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur.hop >= maxHops || fkGraph == nil {
			continue
		}
		node := fkGraph.Tables[cur.table]
		if node == nil {
			continue
		}
		for _, child := range node.ChildTables {
			if _, seen := visited[child]; seen {
				continue
			}
			nextChain := append(append([]string{}, cur.chain...), child)
			item := bfsItem{table: child, hop: cur.hop + 1, chain: nextChain}
			visited[child] = item
			queue = append(queue, item)
		}
	}

	// 2. 组装结构化 CoupledTableSummary 并稳定排序
	var out []CoupledTableSummary
	for tbl, item := range visited {
		summary := CoupledTableSummary{
			Table:           tbl,
			HopDistance:     item.hop,
			ViaFKChain:      item.chain,
			TouchedDirectly: directSet[tbl],
		}
		if fkGraph != nil {
			if node := fkGraph.Tables[tbl]; node != nil {
				summary.StatusColumns = append([]string{}, node.StatusCols...)
				summary.AmountColumns = append([]string{}, node.AmountCols...)
				summary.VersionColumns = append([]string{}, node.VersionCols...)
				summary.SoftDeleteColumns = append([]string{}, node.SoftDeleteCols...)
				summary.File = node.File
				summary.Line = node.Line
			}
		}
		out = append(out, summary)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].HopDistance != out[j].HopDistance {
			return out[i].HopDistance < out[j].HopDistance
		}
		return out[i].Table < out[j].Table
	})
	return out
}

// extractDBAccessesFromSnippet 从 SQL 文本或 ORM 链式调用中提取读写、CAS 前置条件与金额守恒表达式
// 请求体
// snippet SQL 语句或 ORM 调用代码片段
// file 源码相对路径
// line 代码行号
// 响应体
// accesses 提取出的数据库访问明细切片
func extractDBAccessesFromSnippet(snippet, file string, line int) []DBStateAccess {
	// 1. 规范化空白并依次识别 UPDATE(CAS/软删)、INSERT、DELETE、SELECT(FOR UPDATE) 与 Prisma/GORM 操作
	clean := strings.TrimSpace(strings.Join(strings.Fields(snippet), " "))
	if clean == "" {
		return nil
	}
	evidence := clean
	if len(evidence) > 160 {
		evidence = evidence[:160] + "..."
	}
	var out []DBStateAccess

	if m := reSQLUpdateTbl.FindStringSubmatch(clean); m != nil {
		tbl := normalizeTableToken(m[1])
		setClause := m[2]
		whereClause := m[3]
		acc := DBStateAccess{
			Operation: "UPDATE",
			Table:     tbl,
			File:      file,
			Line:      line,
			Evidence:  evidence,
		}
		if reSQLSoftDeleteCol.MatchString(setClause) {
			acc.Operation = "SOFT_DELETE"
		}
		for _, sm := range reSQLSetStatus.FindAllStringSubmatch(setClause, -1) {
			acc.StatusColumns = appendUniqueStr(acc.StatusColumns, sm[1])
			val := nonEmpty(sm[2], nonEmpty(sm[3], sm[4]))
			if val != "" && acc.TransitionTo == "" {
				acc.TransitionTo = val
			}
		}
		for _, dm := range reSQLDeltaAssign.FindAllStringSubmatch(setClause, -1) {
			col := dm[1]
			delta := fmt.Sprintf("%s = %s %s %s", dm[1], dm[2], dm[3], dm[4])
			if acc.ConservationDelta == "" {
				acc.ConservationDelta = delta
			} else {
				acc.ConservationDelta += "; " + delta
			}
			if reSQLVersionCol.MatchString(col) {
				acc.VersionColumns = appendUniqueStr(acc.VersionColumns, col)
			} else if reWSAmount.MatchString(col) || strings.Contains(strings.ToLower(col), "stock") || strings.Contains(strings.ToLower(col), "quota") || strings.Contains(strings.ToLower(col), "point") {
				acc.AmountColumns = appendUniqueStr(acc.AmountColumns, col)
			}
		}
		if whereClause != "" {
			for _, wm := range reSQLWhereStatus.FindAllStringSubmatch(whereClause, -1) {
				col := wm[1]
				if reSQLVersionCol.MatchString(col) {
					acc.VersionColumns = appendUniqueStr(acc.VersionColumns, col)
				} else {
					acc.StatusColumns = appendUniqueStr(acc.StatusColumns, col)
				}
				rawExpected := nonEmpty(wm[3], nonEmpty(wm[4], nonEmpty(wm[5], wm[6])))
				if rawExpected != "" {
					for _, part := range strings.Split(rawExpected, ",") {
						val := strings.Trim(strings.TrimSpace(part), "'\"")
						if val != "" {
							acc.CASExpectedFrom = appendUniqueStr(acc.CASExpectedFrom, val)
						}
					}
				}
			}
			if len(acc.CASExpectedFrom) > 0 || (strings.Contains(strings.ToLower(whereClause), ">=") && len(acc.AmountColumns) > 0) {
				if acc.Operation == "UPDATE" {
					acc.Operation = "CAS_UPDATE"
				}
				if len(acc.CASExpectedFrom) == 0 && strings.Contains(strings.ToLower(whereClause), ">=") {
					acc.CASExpectedFrom = append(acc.CASExpectedFrom, "guard:balance_sufficient")
				}
			}
		}
		return append(out, acc)
	}

	if m := reSQLInsertInto.FindStringSubmatch(clean); m != nil {
		return append(out, DBStateAccess{
			Operation: "CREATE",
			Table:     normalizeTableToken(m[1]),
			File:      file,
			Line:      line,
			Evidence:  evidence,
		})
	}
	if m := reSQLDeleteFrom.FindStringSubmatch(clean); m != nil {
		return append(out, DBStateAccess{
			Operation: "HARD_DELETE",
			Table:     normalizeTableToken(m[1]),
			File:      file,
			Line:      line,
			Evidence:  evidence,
		})
	}
	if m := reSQLSelectFrom.FindStringSubmatch(clean); m != nil {
		op := "READ"
		if strings.Contains(strings.ToUpper(clean), "FOR UPDATE") {
			op = "READ_FOR_UPDATE"
		}
		return append(out, DBStateAccess{
			Operation: op,
			Table:     normalizeTableToken(m[1]),
			File:      file,
			Line:      line,
			Evidence:  evidence,
		})
	}
	if m := rePrismaOp.FindStringSubmatch(clean); m != nil && isPrismaClientReceiver(m[1], m[3]) {
		tbl := normalizeTableToken(m[2])
		opWord := strings.ToLower(m[3])
		op := "READ"
		switch {
		case strings.HasPrefix(opWord, "create") || opWord == "upsert":
			op = "CREATE"
		case opWord == "updatemany":
			op = "CAS_UPDATE"
		case strings.HasPrefix(opWord, "update"):
			op = "UPDATE"
		case strings.HasPrefix(opWord, "delete"):
			op = "HARD_DELETE"
		}
		acc := DBStateAccess{Operation: op, Table: tbl, File: file, Line: line, Evidence: evidence}
		if strings.Contains(strings.ToLower(clean), "status") {
			acc.StatusColumns = appendUniqueStr(acc.StatusColumns, "status")
		}
		if reWSAmount.MatchString(clean) {
			acc.AmountColumns = appendUniqueStr(acc.AmountColumns, "amount")
		}
		return append(out, acc)
	}
	if m := reGormModelRef.FindStringSubmatch(clean); m != nil {
		tbl := normalizeTableToken(nonEmpty(m[1], m[2]))
		low := strings.ToLower(clean)
		op := "READ"
		switch {
		case strings.Contains(low, ".create("):
			op = "CREATE"
		case strings.Contains(low, ".delete("):
			op = "SOFT_DELETE"
		case strings.Contains(low, ".update"):
			if strings.Contains(low, ".where(") && (strings.Contains(low, "status") || strings.Contains(low, "version")) {
				op = "CAS_UPDATE"
			} else {
				op = "UPDATE"
			}
		case strings.Contains(low, "for update") || strings.Contains(low, `strength: "update"`):
			op = "READ_FOR_UPDATE"
		}
		return append(out, DBStateAccess{Operation: op, Table: tbl, File: file, Line: line, Evidence: evidence})
	}
	return out
}

// extractLockOrQuotaAccess 提取 Redis 分布式锁或配额增减操作记录
// 请求体
// expr 完整调用表达式
// method 调用方法名
// file 源码相对路径
// line 代码行号
// 响应体
// acc 提取出的锁/配额读写记录
// ok 是否命中
func extractLockOrQuotaAccess(expr, method, file string, line int) (DBStateAccess, bool) {
	// 1. 区分分布式锁与配额计数变更
	lowM := strings.ToLower(method)
	op := ""
	prefix := "cache:"
	switch {
	case strings.Contains(lowM, "lock") || lowM == "setnx":
		op = "CACHE_LOCK"
		prefix = "lock:"
	case strings.Contains(lowM, "incr") || strings.Contains(lowM, "decr") || strings.Contains(lowM, "quota"):
		op = "QUOTA_MUTATE"
		prefix = "quota:"
	default:
		return DBStateAccess{}, false
	}
	evidence := expr
	if len(evidence) > 140 {
		evidence = evidence[:140] + "..."
	}
	return DBStateAccess{
		Operation: op,
		Table:     prefix + sanitizeNS(method),
		File:      file,
		Line:      line,
		Evidence:  evidence,
	}, true
}

// populatePolyglotClosureGraph 解析 TypeScript 与 Python 的路由入口、函数调用、事务块与 SQL/ORM 读写
// 请求体
// absRoot 仓库绝对路径
// graph 统一闭包图指针
// 响应体
// err 目录遍历错误
func populatePolyglotClosureGraph(absRoot string, graph *closureRepoGraph) error {
	// 1. 第一遍：收集全部 TS/JS 与 Python 函数体、路由入口及事件订阅者
	shortToKeys := map[string][]string{}
	type polyBody struct {
		meta  *closureFuncMeta
		lines []string
		start int
	}
	var bodies []polyBody

	err := filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return nil
		}
		if d.IsDir() {
			if path != absRoot && (wsIgnoreDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return fs.SkipDir
			}
			return nil
		}
		rel, rerr := filepath.Rel(absRoot, path)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		ext := strings.ToLower(filepath.Ext(rel))
		if isTestOrDocPath(rel, ext) {
			return nil
		}
		if ext != ".ts" && ext != ".tsx" && ext != ".js" && ext != ".py" {
			return nil
		}
		raw, rErr := os.ReadFile(path)
		if rErr != nil || len(raw) > 2<<20 {
			return nil
		}
		lines := strings.Split(string(raw), "\n")
		lang := "typescript"
		if ext == ".py" {
			lang = "python"
		}
		if lang == "typescript" {
			for i := 0; i < len(lines); i++ {
				if m := reTSFuncDecl.FindStringSubmatch(lines[i]); m != nil {
					end := findEndBrace(lines, i)
					key := rel + "::" + m[1]
					meta := &closureFuncMeta{
						Key: key, Symbol: m[1], ShortName: m[1],
						Layer: inferGoLayer(rel, "", "", m[1]), Language: "typescript", File: rel, Line: i + 1,
					}
					graph.Funcs[key] = meta
					shortToKeys[m[1]] = appendUniqueStr(shortToKeys[m[1]], key)
					bodies = append(bodies, polyBody{meta: meta, lines: lines[i : end+1], start: i + 1})
					i = end
					continue
				}
				if m := reTSMethodDecl.FindStringSubmatch(lines[i]); m != nil {
					name := m[1]
					if name == "if" || name == "for" || name == "while" || name == "switch" || name == "catch" || name == "constructor" {
						continue
					}
					end := findEndBrace(lines, i)
					key := rel + "::" + name
					meta := &closureFuncMeta{
						Key: key, Symbol: name, ShortName: name,
						Layer: inferGoLayer(rel, "", "", name), Language: "typescript", File: rel, Line: i + 1,
					}
					graph.Funcs[key] = meta
					shortToKeys[name] = appendUniqueStr(shortToKeys[name], key)
					bodies = append(bodies, polyBody{meta: meta, lines: lines[i : end+1], start: i + 1})
					i = end
				}
			}
			for i, l := range lines {
				if m := reTSRoute.FindStringSubmatch(l); m != nil {
					handlerName := m[3]
					if dot := strings.LastIndexByte(handlerName, '.'); dot >= 0 {
						handlerName = handlerName[dot+1:]
					}
					if cands := shortToKeys[handlerName]; len(cands) > 0 {
						hk := cands[0]
						graph.Entries = append(graph.Entries, closureEntrySeed{
							EntryID: strings.ToUpper(m[1]) + "_" + sanitizeNS(m[2]), Category: "http_api",
							Method: strings.ToUpper(m[1]), Route: m[2], HandlerKey: hk,
							HandlerSymbol: graph.Funcs[hk].Symbol, Language: "typescript", File: rel, Line: i + 1,
						})
					}
				}
				if sm := rePolySub.FindStringSubmatch(l); sm != nil {
					evKey := normalizeEventKey(sm[1])
					hName := sm[2]
					if dot := strings.LastIndexByte(hName, '.'); dot >= 0 {
						hName = hName[dot+1:]
					}
					if cands := shortToKeys[hName]; len(cands) > 0 {
						graph.EventSubscribers[evKey] = appendUniqueStr(graph.EventSubscribers[evKey], cands[0])
					}
				}
			}
		} else {
			for i := 0; i < len(lines); i++ {
				if m := rePyFuncDef.FindStringSubmatch(lines[i]); m != nil {
					indent := len(lines[i]) - len(strings.TrimLeft(lines[i], " \t"))
					end := i
					for j := i + 1; j < len(lines); j++ {
						tr := strings.TrimSpace(lines[j])
						if tr == "" || strings.HasPrefix(tr, "#") {
							continue
						}
						curInd := len(lines[j]) - len(strings.TrimLeft(lines[j], " \t"))
						if curInd <= indent {
							break
						}
						end = j
					}
					key := rel + "::" + m[1]
					meta := &closureFuncMeta{
						Key: key, Symbol: m[1], ShortName: m[1],
						Layer: inferGoLayer(rel, "", "", m[1]), Language: "python", File: rel, Line: i + 1,
					}
					graph.Funcs[key] = meta
					shortToKeys[m[1]] = appendUniqueStr(shortToKeys[m[1]], key)
					bodies = append(bodies, polyBody{meta: meta, lines: lines[i : end+1], start: i + 1})
					for _, rt := range extractPythonDecoratorRoutes(lines, i) {
						graph.Entries = append(graph.Entries, closureEntrySeed{
							EntryID: strings.ToUpper(rt.Method) + "_" + sanitizeNS(rt.Route), Category: "http_api",
							Method: strings.ToUpper(rt.Method), Route: rt.Route, HandlerKey: key,
							HandlerSymbol: meta.Symbol, Language: "python", File: rel, Line: rt.Line,
						})
					}
					i = end
				}
			}
			for _, l := range lines {
				if sm := rePolySub.FindStringSubmatch(l); sm != nil {
					evKey := normalizeEventKey(sm[1])
					hName := sm[2]
					if dot := strings.LastIndexByte(hName, '.'); dot >= 0 {
						hName = hName[dot+1:]
					}
					if cands := shortToKeys[hName]; len(cands) > 0 {
						graph.EventSubscribers[evKey] = appendUniqueStr(graph.EventSubscribers[evKey], cands[0])
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}

	// 2. 第二遍：逐个分析 TS/Python 函数体内的事务块、DB 读写、事件派发、调用边与动态未消解边
	for _, b := range bodies {
		headerLine := ""
		if len(b.lines) > 0 {
			headerLine = b.lines[0]
		}
		ctxParams := extractPolyglotCtxParams(headerLine)
		inTx := false
		txIndent := -1
		txBraceDepth := 0
		txSeq := 0
		activeGroup := ""
		activeTxVar := ""
		for off, rawLine := range b.lines {
			if off == 0 {
				continue
			}
			ln := b.start + off
			trimmed := strings.TrimSpace(rawLine)
			if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "#") {
				continue
			}
			low := strings.ToLower(trimmed)
			// 2a. 检测事务块退出
			if inTx && b.meta.Language == "python" {
				curInd := len(rawLine) - len(strings.TrimLeft(rawLine, " \t"))
				if curInd <= txIndent {
					b.meta.Actions = append(b.meta.Actions, closureRawAction{
						Kind: "tx_exit", Line: ln, File: b.meta.File, TxGroupLocalID: activeGroup,
					})
					inTx = false
					activeGroup = ""
					activeTxVar = ""
				}
			}
			// 2b. 检测事务块开启（Prisma $transaction / TypeORM .transaction / SQLAlchemy session.begin）
			if strings.Contains(low, "$transaction(") || strings.Contains(low, ".transaction(") || strings.Contains(low, "session.begin(") || strings.Contains(low, "begin_nested(") {
				txSeq++
				activeGroup = fmt.Sprintf("poly_tx_%d", txSeq)
				inTx = true
				txIndent = len(rawLine) - len(strings.TrimLeft(rawLine, " \t"))
				txBraceDepth = strings.Count(rawLine, "{") - strings.Count(rawLine, "}")
				activeTxVar = ""
				if b.meta.Language == "typescript" {
					activeTxVar = extractTSTxCallbackParam(trimmed)
				}
				mgr := "prisma.$transaction"
				if b.meta.Language == "python" {
					mgr = "sqlalchemy.session.begin"
				} else if strings.Contains(low, ".transaction(") {
					mgr = "typeorm.transaction"
				}
				b.meta.Actions = append(b.meta.Actions, closureRawAction{
					Kind: "tx_enter", Line: ln, File: b.meta.File, CallExpr: trimmed, TxManagerKind: mgr, TxGroupLocalID: activeGroup,
				})
				continue
			}
			if inTx && b.meta.Language == "typescript" {
				txBraceDepth += strings.Count(rawLine, "{") - strings.Count(rawLine, "}")
				if txBraceDepth <= 0 {
					b.meta.Actions = append(b.meta.Actions, closureRawAction{
						Kind: "tx_exit", Line: ln, File: b.meta.File, TxGroupLocalID: activeGroup,
					})
					inTx = false
					activeGroup = ""
					activeTxVar = ""
					continue
				}
			}
			// 2c. 动态反射派发标记 UNRESOLVED_DYNAMIC_EDGE
			if strings.Contains(low, "getattr(") {
				b.meta.Actions = append(b.meta.Actions, closureRawAction{
					Kind: "unresolved", Line: ln, File: b.meta.File, CallExpr: trimmed,
					UnresolvedReason: "dynamic getattr dispatch cannot be statically resolved",
					UsesTxVar:        inTx, TxGroupLocalID: activeGroup,
				})
			}
			// 2d. 提取异常/回滚出口
			if strings.HasPrefix(low, "throw ") || strings.HasPrefix(low, "raise ") || strings.Contains(low, ".rollback(") {
				b.meta.Actions = append(b.meta.Actions, closureRawAction{
					Kind: "rollback", Line: ln, File: b.meta.File, RollbackLabel: "err_" + sanitizeNS(trimmed),
					UsesTxVar: inTx, TxGroupLocalID: activeGroup,
				})
			}
			// 2e. 提取事件派发
			if em := rePolyEmit.FindStringSubmatch(trimmed); em != nil {
				b.meta.Actions = append(b.meta.Actions, closureRawAction{
					Kind: "event_emit", Line: ln, File: b.meta.File, CallExpr: trimmed, EventName: em[1],
					UsesTxVar: inTx, TxGroupLocalID: activeGroup,
				})
			}
			// 2f. 提取 SQL/ORM 读写动作（TS 闭包事务内识别误用全局 prisma/db 客户端逃逸）
			if accesses := extractDBAccessesFromSnippet(trimmed, b.meta.File, ln); len(accesses) > 0 {
				usesTx := inTx
				escaped := false
				if inTx && b.meta.Language == "typescript" && activeTxVar != "" {
					usesTx, escaped = tsDBSnippetTxStatus(trimmed, activeTxVar)
				}
				for _, acc := range accesses {
					b.meta.Actions = append(b.meta.Actions, closureRawAction{
						Kind: "db_access", Line: ln, File: b.meta.File, CallExpr: trimmed,
						UsesTxVar: usesTx, EscapedOuterCtx: escaped, TxGroupLocalID: activeGroup, DBAccess: acc,
					})
				}
			}
			// 2g. 解析仓内函数/服务调用边（多实现歧义自动标 UNRESOLVED_DYNAMIC_EDGE）
			for _, cm := range rePolyCall.FindAllStringSubmatch(trimmed, -1) {
				rawName := cm[1]
				short := rawName
				if dot := strings.LastIndexByte(rawName, '.'); dot >= 0 {
					short = rawName[dot+1:]
				}
				if short == b.meta.ShortName {
					continue
				}
				cands := shortToKeys[short]
				if len(cands) == 1 {
					usesTx := inTx
					propagates := polyglotCallPassesCtxParam(trimmed, rawName, ctxParams)
					escaped := false
					if inTx && b.meta.Language == "typescript" && activeTxVar != "" {
						if strings.HasPrefix(rawName, activeTxVar+".") || polyglotCallPassesCtxParam(trimmed, rawName, map[string]bool{activeTxVar: true}) {
							usesTx = true
							propagates = true
						} else {
							usesTx = false
							propagates = false
							escaped = true
						}
					}
					b.meta.Actions = append(b.meta.Actions, closureRawAction{
						Kind: "call", Line: ln, File: b.meta.File, CallTargetKey: cands[0], CallExpr: rawName,
						EdgeKind: "SYNC_CALL", UsesTxVar: usesTx, PropagatesCtx: propagates, EscapedOuterCtx: escaped, TxGroupLocalID: activeGroup,
					})
				} else if len(cands) >= 2 {
					var syms []string
					for _, ck := range cands {
						syms = append(syms, ck)
					}
					sort.Strings(syms)
					b.meta.Actions = append(b.meta.Actions, closureRawAction{
						Kind: "unresolved", Line: ln, File: b.meta.File, CallExpr: rawName,
						UnresolvedReason: fmt.Sprintf("ambiguous polyglot target %s matches %d definitions", short, len(cands)),
						Candidates:       syms, UsesTxVar: inTx, TxGroupLocalID: activeGroup,
					})
				}
			}
		}
		if inTx {
			b.meta.Actions = append(b.meta.Actions, closureRawAction{
				Kind: "tx_exit", Line: b.start + len(b.lines) - 1, File: b.meta.File, TxGroupLocalID: activeGroup,
			})
		}
	}
	return nil
}

// extractPolyglotCtxParams 从 TS/Python 函数签名中识别事务或上下文形参名（tx/session/ctx/conn/trx）
// 请求体
// headerLine 函数声明首行文本
// 响应体
// params 识别出的事务/上下文形参集合
func extractPolyglotCtxParams(headerLine string) map[string]bool {
	// 1. 提取括号内形参列表并保留常见事务/会话/上下文变量名
	out := map[string]bool{}
	openIdx := strings.IndexByte(headerLine, '(')
	closeIdx := strings.LastIndexByte(headerLine, ')')
	if openIdx < 0 || closeIdx <= openIdx {
		return out
	}
	for _, seg := range strings.Split(headerLine[openIdx+1:closeIdx], ",") {
		p := strings.TrimSpace(seg)
		if colon := strings.IndexByte(p, ':'); colon >= 0 {
			p = strings.TrimSpace(p[:colon])
		}
		if eq := strings.IndexByte(p, '='); eq >= 0 {
			p = strings.TrimSpace(p[:eq])
		}
		p = strings.TrimPrefix(p, "...")
		low := strings.ToLower(p)
		switch low {
		case "tx", "trx", "session", "ctx", "conn", "tx_session", "db_session", "txctx":
			out[p] = true
		}
	}
	return out
}

// polyglotCallPassesCtxParam 判断 TS/Python 调用实参是否透传了已知事务/上下文形参
// 请求体
// line 源码行文本
// callName 被调函数名
// ctxParams 当前函数的事务/上下文形参集合
// 响应体
// ok 透传返回 true
func polyglotCallPassesCtxParam(line, callName string, ctxParams map[string]bool) bool {
	// 1. 定位被调函数参数片段并按标识符词元匹配事务形参
	if len(ctxParams) == 0 {
		return false
	}
	pos := strings.Index(line, callName+"(")
	if pos < 0 {
		return false
	}
	rest := line[pos+len(callName)+1:]
	if end := strings.IndexByte(rest, ')'); end >= 0 {
		rest = rest[:end]
	}
	for _, tok := range reGateIdentTok.FindAllString(rest, -1) {
		if ctxParams[tok] {
			return true
		}
	}
	return false
}

// pyDecoratorRoute 描述从 Python 连续装饰器块中解析出的 HTTP 路由信息
type pyDecoratorRoute struct {
	// Method HTTP 方法名（GET/POST/PUT/PATCH/DELETE/ROUTE）
	Method string
	// Route 路由路径
	Route string
	// Line 路由装饰器起始行号（1-based）
	Line int
}

// isPrismaClientReceiver 判断 ORM 调用接收者是否属于 Prisma/事务/数据库客户端，避免误报普通集合 delete
// 请求体
// receiver 接收者表达式（如 prisma、this.prisma、tx、trx、db）
// opWord ORM 方法名
// 响应体
// ok 属于 Prisma/数据库客户端调用返回 true
func isPrismaClientReceiver(receiver, opWord string) bool {
	// 1. Prisma 专属复合方法直接放行，通用 CRUD 需核对客户端接收者命名约定
	switch strings.ToLower(strings.TrimSpace(opWord)) {
	case "findunique", "findfirst", "findmany", "createmany", "updatemany", "upsert", "deletemany":
		return true
	}
	low := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(receiver), "this."))
	switch low {
	case "prisma", "tx", "trx", "db", "manager", "txclient", "client":
		return true
	}
	return strings.HasSuffix(low, "prisma") || strings.HasSuffix(low, "tx") || strings.HasSuffix(low, "db") || strings.HasPrefix(low, "tx")
}

// extractPythonDecoratorRoutes 从 def/async def 向上回溯整个连续装饰器块（含多层与跨行括号装饰器）提取路由入口
// 请求体
// lines 文件按行切分的源码切片
// defIdx 函数定义所在行下标（0-based）
// 响应体
// routes 提取出的全部路由装饰器切片
func extractPythonDecoratorRoutes(lines []string, defIdx int) []pyDecoratorRoute {
	// 1. 自 defIdx-1 向上收集连续装饰器块边界，正确跟踪跨行括号平衡
	blockStart := defIdx
	hasDecorator := false
	closeBalance := 0
	for j := defIdx - 1; j >= 0; j-- {
		tr := strings.TrimSpace(lines[j])
		if tr == "" || strings.HasPrefix(tr, "#") {
			continue
		}
		wasInside := closeBalance > 0
		closeBalance += strings.Count(tr, ")") - strings.Count(tr, "(")
		if closeBalance < 0 {
			closeBalance = 0
		}
		if strings.HasPrefix(tr, "@") {
			blockStart = j
			hasDecorator = true
			continue
		}
		if wasInside || closeBalance > 0 {
			blockStart = j
			continue
		}
		break
	}
	if !hasDecorator || blockStart >= defIdx {
		return nil
	}

	// 2. 将装饰器块拆分为独立的 @... 语句并逐条匹配路由装饰器正则
	var routes []pyDecoratorRoute
	curStmt := ""
	curLine := 0
	flush := func() {
		if curStmt == "" {
			return
		}
		if rm := rePyRouteDec.FindStringSubmatch(curStmt); rm != nil {
			routes = append(routes, pyDecoratorRoute{
				Method: strings.ToUpper(rm[1]),
				Route:  rm[2],
				Line:   curLine,
			})
		}
		curStmt = ""
		curLine = 0
	}
	for j := blockStart; j < defIdx; j++ {
		tr := strings.TrimSpace(lines[j])
		if tr == "" || strings.HasPrefix(tr, "#") {
			continue
		}
		if strings.HasPrefix(tr, "@") {
			flush()
			curStmt = tr
			curLine = j + 1
		} else if curStmt != "" {
			curStmt += " " + tr
		}
	}
	flush()
	return routes
}

// extractTSTxCallbackParam 从 TypeScript $transaction/.transaction 回调声明中提取事务句柄形参名
// 请求体
// line 事务开启行文本
// 响应体
// param 回调事务形参名（如 tx/trx/manager，未命中为空）
func extractTSTxCallbackParam(line string) string {
	// 1. 匹配 $transaction(async (tx) => 或 .transaction(tx => 两种箭头回调写法
	m := reTSTxCallbackParam.FindStringSubmatch(line)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(nonEmpty(m[1], m[2]))
}

// tsDBSnippetTxStatus 判断 TypeScript 事务块内 DB/ORM 操作是否使用了当前事务句柄还是逃逸到了全局客户端
// 请求体
// snippet 当前代码行文本
// activeTxVar 当前事务回调形参名
// 响应体
// usesTx 是否运行在当前事务句柄上
// escaped 是否显式误用了全局/外层客户端导致事务逃逸
func tsDBSnippetTxStatus(snippet, activeTxVar string) (usesTx, escaped bool) {
	// 1. 若命中 Prisma 客户端调用则直接比对接收者名与 activeTxVar；否则按词界检查 activeTxVar. 调用
	if m := rePrismaOp.FindStringSubmatch(snippet); m != nil && isPrismaClientReceiver(m[1], m[3]) {
		recv := strings.TrimSpace(m[1])
		if recv == activeTxVar {
			return true, false
		}
		return false, true
	}
	reTxRef := regexp.MustCompile(`\b` + regexp.QuoteMeta(activeTxVar) + `\s*\.`)
	if reTxRef.MatchString(snippet) {
		return true, false
	}
	reGlobalClient := regexp.MustCompile(`(?i)\b(?:this\.)?(?:prisma|db)\s*\.`)
	if reGlobalClient.MatchString(snippet) {
		return false, true
	}
	return true, false
}
