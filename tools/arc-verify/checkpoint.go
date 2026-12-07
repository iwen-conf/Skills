package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var reCheckpointTableIdent = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func checkpointBaseDir(repoRoot, storyID string) string {
	return filepath.Join(repoRoot, ".arc", "verify", "checkpoints", sanitizeNS(storyID))
}

func cloneBaseDir(repoRoot, storyID string) string {
	return filepath.Join(repoRoot, ".arc", "verify", "clones", sanitizeNS(storyID))
}

// buildCheckpoints builds every checkpoint in topological order, persisting snapshots,
// verifying optional assert_cmd preconditions, and recording SHA-256 digests in StoryLedger.
func buildCheckpoints(ledger *StoryLedger, s *Storyline, repoRoot, engineOverride, sourceFile, pgURL string) ([]CheckpointRecord, error) {
	lint := lintStory(s, nil, 10)
	if lint.Status != "PASS" {
		return nil, fmt.Errorf("storyline lint failed: %s", lint.Errors[0].Message)
	}
	cpMap := map[string]Checkpoint{}
	for _, cp := range s.Checkpoints {
		cpMap[cp.SaveID] = cp
	}

	var records []CheckpointRecord
	rtCtx := loadRuntimeTestContext(ledger, repoRoot, s.EnvID)
	for _, saveID := range lint.CheckpointOrder {
		cp := cpMap[saveID]
		engine := strings.ToLower(strings.TrimSpace(engineOverride))
		if engine == "" {
			engine = strings.ToLower(strings.TrimSpace(cp.Engine))
		}
		if engine == "sqlite" {
			engine = "turso"
		}
		if engine == "" {
			if strings.TrimSpace(sourceFile) != "" || strings.TrimSpace(cp.SourceDB) != "" || len(cp.RequireTables) > 0 {
				engine = "turso"
			} else {
				engine = "dir"
			}
		}
		rec, err := materializeCheckpoint(s, cp, repoRoot, engine, sourceFile, pgURL, rtCtx)
		if err != nil {
			return nil, fmt.Errorf("checkpoint %s: %w", saveID, err)
		}
		if ledger != nil {
			if err := ledger.RecordCheckpoint(rec); err != nil {
				return nil, err
			}
		}
		records = append(records, rec)
	}
	return records, nil
}

// materializeCheckpoint 按指定存储引擎物化单条检查点存档、注入测试环境并校验TursoDB完整性
// 请求体
// s 故事线定义指针
// cp 检查点声明
// repoRoot 仓库根目录绝对路径
// engine 归一化后的存储引擎类型
// sourceFile 可选显式源DB路径
// pgURL 可选PostgreSQL连接串
// rtCtx 运行时测试环境与账号上下文指针
// 响应体
// rec 物化完成且含SHA256摘要的检查点记录
// err 复制源库、执行种子脚本或完整性校验失败错误
func materializeCheckpoint(s *Storyline, cp Checkpoint, repoRoot, engine, sourceFile, pgURL string, rtCtx *runtimeTestContext) (CheckpointRecord, error) {
	// 1. 准备存档目录并在非根节点时继承父检查点状态
	baseDir := checkpointBaseDir(repoRoot, s.StoryID)
	saveDir := filepath.Join(baseDir, sanitizeNS(cp.SaveID))
	if err := os.MkdirAll(saveDir, 0o755); err != nil {
		return CheckpointRecord{}, err
	}

	if cp.Parent != "" && cp.Parent != "root" {
		parentDir := filepath.Join(baseDir, sanitizeNS(cp.Parent))
		if _, err := os.Stat(parentDir); err == nil {
			if err := copyTree(parentDir, saveDir); err != nil {
				return CheckpointRecord{}, fmt.Errorf("inherit parent %s: %w", cp.Parent, err)
			}
		}
	}

	// 2. 按 turso / postgres / dir 引擎初始化存储介质（严禁写出0字节空库）
	effectiveSource := resolveCheckpointSourceDB(repoRoot, sourceFile, cp, rtCtx)
	snapshotPath := saveDir
	switch engine {
	case "turso", "sqlite":
		engine = "turso"
		dst := filepath.Join(saveDir, "checkpoint.db")
		if effectiveSource != "" {
			st, sErr := os.Stat(effectiveSource)
			if sErr != nil {
				return CheckpointRecord{}, fmt.Errorf("stat source turso db %s: %w", effectiveSource, sErr)
			}
			if st.Size() == 0 {
				return CheckpointRecord{}, fmt.Errorf("source turso db %s is 0 bytes (empty database rejected)", effectiveSource)
			}
			if err := copyFileBytes(effectiveSource, dst); err != nil {
				return CheckpointRecord{}, fmt.Errorf("copy turso source: %w", err)
			}
		} else if _, err := os.Stat(dst); errors.Is(err, os.ErrNotExist) {
			if err := initValidTursoCheckpointFile(dst, cp.SaveID); err != nil {
				return CheckpointRecord{}, err
			}
		}
		snapshotPath = dst
	case "postgres":
		if strings.TrimSpace(pgURL) == "" {
			return CheckpointRecord{}, fmt.Errorf("postgres engine requires --pg-url")
		}
		dbName := boundedPGName("arc_save", s.StoryID, cp.SaveID)
		psqlBin, err := exec.LookPath("psql")
		if err != nil {
			return CheckpointRecord{}, fmt.Errorf("postgres engine requested with --pg-url, but psql not found on PATH")
		}
		sqlStmt := fmt.Sprintf("DROP DATABASE IF EXISTS %s; CREATE DATABASE %s;", dbName, dbName)
		if cp.Parent != "" && cp.Parent != "root" {
			parentDB := boundedPGName("arc_save", s.StoryID, cp.Parent)
			sqlStmt = fmt.Sprintf("DROP DATABASE IF EXISTS %s; CREATE DATABASE %s TEMPLATE %s;", dbName, dbName, parentDB)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, psqlBin, pgURL, "-v", "ON_ERROR_STOP=1", "-c", sqlStmt)
		if out, err := cmd.CombinedOutput(); err != nil {
			if ctx.Err() == context.DeadlineExceeded {
				return CheckpointRecord{}, fmt.Errorf("psql create checkpoint db %s timed out after 300s", dbName)
			}
			return CheckpointRecord{}, fmt.Errorf("psql create checkpoint db %s: %v (%s)", dbName, err, strings.TrimSpace(string(out)))
		}
		snapshotPath = "postgres://" + dbName
	}

	// 3. 注入检查点路径与已注册测试账号/种子环境变量，依次执行 seed_cmd、setup_steps 与 assert_cmd
	assertFlagsJSON, _ := json.Marshal(cp.AssertFlags)
	env := append(os.Environ(),
		"ARC_STORY_ID="+s.StoryID,
		"ARC_SAVE_ID="+cp.SaveID,
		"ARC_CHECKPOINT_DIR="+saveDir,
		"ARC_CHECKPOINT_PATH="+snapshotPath,
		"ARC_CHECKPOINT_DB="+snapshotPath,
		"ARC_ASSERT_FLAGS_JSON="+string(assertFlagsJSON),
	)
	if rtCtx != nil && len(rtCtx.EnvVars) > 0 {
		env = append(env, rtCtx.EnvVars...)
	}
	if strings.TrimSpace(cp.SeedCmd) != "" {
		if err := runShellInDir(repoRoot, cp.SeedCmd, env); err != nil {
			return CheckpointRecord{}, fmt.Errorf("seed_cmd failed: %w", err)
		}
	}
	for _, st := range cp.SetupSteps {
		if strings.TrimSpace(st.Cmd) != "" {
			stepInputJSON, _ := json.Marshal(st.With)
			stepEnv := append(append([]string{}, env...), "ARC_SETUP_WITH_JSON="+string(stepInputJSON))
			if err := runShellInDir(repoRoot, st.Cmd, stepEnv); err != nil {
				return CheckpointRecord{}, fmt.Errorf("setup step %s failed: %w", st.Call, err)
			}
		}
	}
	if engine == "turso" {
		expectTables := effectiveSource != "" || strings.TrimSpace(cp.SeedCmd) != "" || len(cp.RequireTables) > 0
		if err := verifyTursoCheckpointDB(snapshotPath, expectTables, cp.RequireTables); err != nil {
			return CheckpointRecord{}, err
		}
	}
	if strings.TrimSpace(cp.AssertCmd) != "" {
		if err := runShellInDir(repoRoot, cp.AssertCmd, env); err != nil {
			return CheckpointRecord{}, fmt.Errorf("checkpoint precondition assert_cmd failed: %w", err)
		}
	}

	// 4. 落盘检查点元信息并计算目录摘要
	meta := checkpointFileMetadata{
		storyRefBase: storyRefBase{StoryID: s.StoryID},
		SaveID:       cp.SaveID,
		Parent:       cp.Parent,
		Engine:       engine,
		AssertFlags:  cp.AssertFlags,
		AssertCmd:    cp.AssertCmd,
		SetupSteps:   cp.SetupSteps,
	}
	metaBytes, _ := json.MarshalIndent(meta, "", "  ")
	if err := os.WriteFile(filepath.Join(saveDir, "checkpoint.json"), metaBytes, 0o644); err != nil {
		return CheckpointRecord{}, err
	}
	digest := hashPath(saveDir)
	return CheckpointRecord{
		StoryID:      s.StoryID,
		SaveID:       cp.SaveID,
		ParentID:     cp.Parent,
		Engine:       engine,
		SnapshotPath: snapshotPath,
		DigestSHA256: digest,
		CreatedAt:    nowUTC(),
	}, nil
}

// cloneCheckpoint creates an isolated millisecond clone for a route's runtime_ns,
// returning both the logical snapshot path and the local working directory for shard state.
func cloneCheckpointWithDir(repoRoot, storyID, saveID, runtimeNS, engine, pgURL string) (clonePath, workDir string, err error) {
	srcDir := filepath.Join(checkpointBaseDir(repoRoot, storyID), sanitizeNS(saveID))
	dstDir := filepath.Join(cloneBaseDir(repoRoot, storyID), sanitizeNS(saveID)+"_"+sanitizeNS(runtimeNS))
	_ = os.RemoveAll(dstDir)
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return "", "", err
	}

	switch engine {
	case "postgres":
		if strings.TrimSpace(pgURL) == "" {
			return "", "", fmt.Errorf("postgres engine requires --pg-url")
		}
		tplDB := boundedPGName("arc_save", storyID, saveID)
		cloneDB := boundedPGName("arc_run", storyID, saveID, runtimeNS)
		psqlBin, err := exec.LookPath("psql")
		if err != nil {
			return "", "", fmt.Errorf("psql not found on PATH")
		}
		sqlStmt := fmt.Sprintf("DROP DATABASE IF EXISTS %s; CREATE DATABASE %s TEMPLATE %s;", cloneDB, cloneDB, tplDB)
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, psqlBin, pgURL, "-v", "ON_ERROR_STOP=1", "-c", sqlStmt)
		if out, err := cmd.CombinedOutput(); err != nil {
			if ctx.Err() == context.DeadlineExceeded {
				return "", "", fmt.Errorf("psql clone %s from %s timed out after 300s", cloneDB, tplDB)
			}
			return "", "", fmt.Errorf("psql clone %s from %s: %v (%s)", cloneDB, tplDB, err, strings.TrimSpace(string(out)))
		}
		return "postgres://" + cloneDB, dstDir, nil
	case "turso", "sqlite":
		srcDB := filepath.Join(srcDir, "checkpoint.db")
		dstDB := filepath.Join(dstDir, "shard.db")
		if _, err := os.Stat(srcDB); err == nil {
			if err := copyFileBytes(srcDB, dstDB); err != nil {
				return "", "", err
			}
		} else {
			return "", "", fmt.Errorf("missing checkpoint turso db at %s", srcDB)
		}
		return dstDB, dstDir, nil
	default:
		if _, err := os.Stat(srcDir); err == nil {
			if err := copyTree(srcDir, dstDir); err != nil {
				return "", "", err
			}
		}
		return dstDir, dstDir, nil
	}
}

func cloneCheckpoint(repoRoot, storyID, saveID, runtimeNS, engine, pgURL string) (string, error) {
	clonePath, _, err := cloneCheckpointWithDir(repoRoot, storyID, saveID, runtimeNS, engine, pgURL)
	return clonePath, err
}

func runShellInDir(dir, command string, env []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("command timed out after 300s: %s", strings.TrimSpace(string(out)))
	}
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// boundedPGName 生成满足PostgreSQL 63字节上限且防碰撞的检查点或分片库名
// 请求体
// prefix 库名前缀
// parts 参与拼接的原始标识切片
// 响应体
// name 长度不超过63字符的小写下划线库名
func boundedPGName(prefix string, parts ...string) string {
	// 1. 清洗各段标识并按安全长度直接返回或截断附加SHA256短摘要
	sanitized := make([]string, 0, len(parts)+1)
	sanitized = append(sanitized, sanitizeNS(prefix))
	for _, p := range parts {
		sanitized = append(sanitized, sanitizeNS(p))
	}
	full := strings.Join(sanitized, "_")
	if len(full) <= 63 {
		return full
	}
	sum := sha256Hex([]byte(strings.Join(parts, "\x00")))[:12]
	head := strings.TrimRight(full[:50], "_")
	return head + "_" + sum
}

// resolveCheckpointSourceDB 按 CLI显式参数 > checkpoint.source_db > 已注册测试环境基线库 顺序解析源TursoDB路径
// 请求体
// repoRoot 仓库根目录绝对路径
// cliSource CLI传入的 --source 路径
// cp 当前检查点配置
// rtCtx 运行时测试上下文指针
// 响应体
// sourcePath 解析出的绝对路径（无源库时返回空串）
func resolveCheckpointSourceDB(repoRoot, cliSource string, cp Checkpoint, rtCtx *runtimeTestContext) string {
	// 1. 优先采用命令行显式 --source 或检查点声明的 source_db
	cand := strings.TrimSpace(cliSource)
	if cand == "" {
		cand = strings.TrimSpace(cp.SourceDB)
	}
	if cand == "" && (cp.Parent == "" || cp.Parent == "root") && rtCtx != nil && rtCtx.Env != nil && rtCtx.Env.DBEngine == "turso" && rtCtx.Env.DBPath != "" {
		envPath := rtCtx.Env.DBPath
		if !filepath.IsAbs(envPath) {
			envPath = filepath.Join(repoRoot, envPath)
		}
		if _, err := os.Stat(envPath); err == nil {
			cand = envPath
		}
	}
	if cand == "" {
		return ""
	}
	if !filepath.IsAbs(cand) {
		cand = filepath.Join(repoRoot, cand)
	}
	return cand
}

// initValidTursoCheckpointFile 通过Turso驱动创建合法非空的初始检查点数据库文件
// 请求体
// dst 目标检查点DB绝对路径
// saveID 检查点存档ID
// 响应体
// err 打开、建表或WAL刷盘失败错误
func initValidTursoCheckpointFile(dst, saveID string) error {
	// 1. 使用Turso驱动打开并写入检查点元数据表确保文件头合法非空
	db, err := sql.Open("turso", dst)
	if err != nil {
		return fmt.Errorf("open turso checkpoint %s: %w", dst, err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := db.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS _arc_checkpoint_meta (save_id TEXT PRIMARY KEY, created_at TEXT NOT NULL)"); err != nil {
		return fmt.Errorf("init turso checkpoint meta: %w", err)
	}
	if _, err := db.ExecContext(ctx, "INSERT OR REPLACE INTO _arc_checkpoint_meta(save_id, created_at) VALUES(?, ?)", saveID, nowUTC()); err != nil {
		return fmt.Errorf("record turso checkpoint meta: %w", err)
	}
	_, _ = db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	return nil
}

// verifyTursoCheckpointDB 使用Turso驱动核验检查点库非空、结构完整且满足必选种子表行数约束
// 请求体
// dbPath 检查点数据库绝对路径
// expectUserTables 是否要求存在至少一张业务表
// requireTables 必须存在且行数大于0的表名列表
// 响应体
// err 校验不通过错误
func verifyTursoCheckpointDB(dbPath string, expectUserTables bool, requireTables []string) error {
	// 1. 拦截不存在或 0 字节空文件
	st, err := os.Stat(dbPath)
	if err != nil {
		return fmt.Errorf("stat turso checkpoint %s: %w", dbPath, err)
	}
	if st.Size() == 0 {
		return fmt.Errorf("turso checkpoint %s is 0 bytes (empty file rejected)", dbPath)
	}
	// 2. 通过Turso驱动执行 quick_check 与业务表行数核验
	db, err := sql.Open("turso", dbPath)
	if err != nil {
		return fmt.Errorf("open turso checkpoint for verify: %w", err)
	}
	db.SetMaxOpenConns(1)
	defer func() {
		_, _ = db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
		_ = db.Close()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var qc string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&qc); err != nil {
		return fmt.Errorf("turso checkpoint quick_check: %w", err)
	}
	if !strings.EqualFold(strings.TrimSpace(qc), "ok") {
		return fmt.Errorf("turso checkpoint integrity failed: %s", qc)
	}
	var userTables int
	if err := db.QueryRowContext(ctx,
		"SELECT count(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE '__turso_%' AND name NOT IN ('_arc_baseline_meta','_arc_checkpoint_meta')",
	).Scan(&userTables); err != nil {
		return fmt.Errorf("count turso checkpoint user tables: %w", err)
	}
	if expectUserTables && userTables == 0 {
		return fmt.Errorf("turso checkpoint %s has 0 business tables (refusing empty schema)", dbPath)
	}
	for _, tbl := range requireTables {
		name := strings.TrimSpace(tbl)
		if name == "" {
			continue
		}
		if !reCheckpointTableIdent.MatchString(name) {
			return fmt.Errorf("invalid require_tables identifier %q", name)
		}
		var rows int
		if err := db.QueryRowContext(ctx, fmt.Sprintf(`SELECT count(*) FROM "%s"`, name)).Scan(&rows); err != nil {
			return fmt.Errorf("required checkpoint table %q missing: %w", name, err)
		}
		if rows <= 0 {
			return fmt.Errorf("required checkpoint table %q has 0 rows", name)
		}
	}
	return nil
}

// promoteShardToCheckpoint 将已执行路由分片的真实业务状态提升为新的可复用检查点存档
// 请求体
// ledger 验证账本指针
// s 故事线定义指针
// repoRoot 仓库根目录绝对路径
// fromSave 来源检查点ID
// fromNS 来源分片命名空间
// toSave 新目标检查点存档ID
// requireTables 提升前必须核验非空的业务表列表
// 响应体
// rec 新生成的检查点记录
// err 来源分片不存在、TursoDB校验失败或账本写入错误
func promoteShardToCheckpoint(
	ledger *StoryLedger,
	s *Storyline,
	repoRoot, fromSave, fromNS, toSave string,
	requireTables []string,
) (CheckpointRecord, error) {
	// 1. 定位已执行分片目录并创建目标检查点目录
	if strings.TrimSpace(fromSave) == "" || strings.TrimSpace(fromNS) == "" || strings.TrimSpace(toSave) == "" {
		return CheckpointRecord{}, errors.New("promote requires --from-save, --from-ns, and --to-save")
	}
	srcDir := filepath.Join(cloneBaseDir(repoRoot, s.StoryID), sanitizeNS(fromSave)+"_"+sanitizeNS(fromNS))
	if _, err := os.Stat(srcDir); err != nil {
		return CheckpointRecord{}, fmt.Errorf("source shard %s not found: %w", srcDir, err)
	}
	dstDir := filepath.Join(checkpointBaseDir(repoRoot, s.StoryID), sanitizeNS(toSave))
	_ = os.RemoveAll(dstDir)
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return CheckpointRecord{}, err
	}
	// 2. 若来源分片包含 shard.db 则升级为合法 TursoDB 检查点并做完整性复核，否则复制目录
	srcDB := filepath.Join(srcDir, "shard.db")
	engine := "dir"
	snapshotPath := dstDir
	if _, err := os.Stat(srcDB); err == nil {
		engine = "turso"
		dstDB := filepath.Join(dstDir, "checkpoint.db")
		if err := copyFileBytes(srcDB, dstDB); err != nil {
			return CheckpointRecord{}, fmt.Errorf("copy promoted shard.db: %w", err)
		}
		if err := verifyTursoCheckpointDB(dstDB, true, requireTables); err != nil {
			return CheckpointRecord{}, fmt.Errorf("promoted turso db verification failed: %w", err)
		}
		snapshotPath = dstDB
	} else {
		if err := copyTree(srcDir, dstDir); err != nil {
			return CheckpointRecord{}, fmt.Errorf("copy promoted shard dir: %w", err)
		}
	}
	// 3. 写入检查点元数据并持久化至统一TursoDB账本
	meta := checkpointFileMetadata{
		storyRefBase: storyRefBase{StoryID: s.StoryID},
		SaveID:       toSave,
		Parent:       fromSave,
		Engine:       engine,
	}
	metaBytes, _ := json.MarshalIndent(meta, "", "  ")
	if err := os.WriteFile(filepath.Join(dstDir, "checkpoint.json"), metaBytes, 0o644); err != nil {
		return CheckpointRecord{}, err
	}
	rec := CheckpointRecord{
		StoryID:      s.StoryID,
		SaveID:       toSave,
		ParentID:     fromSave,
		Engine:       engine,
		SnapshotPath: snapshotPath,
		DigestSHA256: hashPath(dstDir),
		CreatedAt:    nowUTC(),
	}
	if ledger != nil {
		if err := ledger.RecordCheckpoint(rec); err != nil {
			return CheckpointRecord{}, err
		}
	}
	return rec, nil
}
