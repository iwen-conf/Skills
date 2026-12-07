package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// loginRequestPayload 描述标准HTTP登录请求载荷
type loginRequestPayload struct {
	// Account 登录账号字段
	Account string `json:"account"`
	// Username 兼容用户名字段
	Username string `json:"username"`
	// Password 登录密码明文（仅用于HTTP请求体，绝不落盘或打印）
	Password string `json:"password"`
}

// testenvCommand 执行 arc testenv <init|actor|seed|status|login|exec> 测试环境与账号数据管理命令
// 请求体
// args 子命令参数切片
// 响应体
// err 参数校验、TursoDB读写或执行失败错误
func testenvCommand(args []string) error {
	// 1. 解析一级动作并分发到对应处理器
	if len(args) == 0 {
		return errors.New("usage: arc testenv <init|actor|seed|status|login|exec> [flags]")
	}
	action, rest := args[0], args[1:]
	switch action {
	case "init":
		return executeTestenvInit(rest)
	case "actor":
		return executeTestenvActor(rest)
	case "seed":
		return executeTestenvSeed(rest)
	case "status":
		return executeTestenvStatus(rest)
	case "login":
		return executeTestenvLogin(rest)
	case "exec":
		return executeTestenvExec(rest)
	default:
		return fmt.Errorf("unknown arc testenv action %q (want init|actor|seed|status|login|exec)", action)
	}
}

// executeTestenvInit 初始化统一TursoDB状态库与被测业务基线TursoDB并校验表结构及种子数据
// 请求体
// args 命令行参数切片
// 响应体
// err 参数非法、基线库空壳校验失败或写库错误
func executeTestenvInit(args []string) error {
	// 1. 解析环境标识、服务地址、基线TursoDB路径、种子命令与必选表清单
	fs := flag.NewFlagSet("arc testenv init", flag.ContinueOnError)
	repoArg := fs.String("repo", ".", "repository root")
	envID := fs.String("env", "default", "environment id")
	kind := fs.String("kind", "isolated", "environment kind: isolated | sync")
	baseURL := fs.String("url", "", "service base URL")
	dbEngine := fs.String("db-engine", "turso", "baseline DB engine: turso | postgres | none")
	dbPath := fs.String("db-path", "", "repo-relative baseline TursoDB path")
	seedCmd := fs.String("seed-cmd", "", "optional shell command to migrate & seed baseline DB")
	healthCmd := fs.String("health-cmd", "", "optional health check command")
	reqTablesRaw := fs.String("require-table", "", "comma-separated required non-empty business tables")
	isDefault := fs.Bool("default", true, "mark as default test environment")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !reSafeEnvSlug.MatchString(strings.TrimSpace(*envID)) {
		return fmt.Errorf("invalid --env id %q", *envID)
	}
	engine := strings.ToLower(strings.TrimSpace(*dbEngine))
	if engine == "" || engine == "sqlite" {
		engine = "turso"
	}
	if engine != "turso" && engine != "postgres" && engine != "none" {
		return fmt.Errorf("unsupported --db-engine %q (want turso|postgres|none)", *dbEngine)
	}
	root, err := repositoryRoot(*repoArg)
	if err != nil {
		return err
	}
	var reqTables []string
	for _, t := range strings.Split(*reqTablesRaw, ",") {
		if trimmed := strings.TrimSpace(t); trimmed != "" {
			reqTables = append(reqTables, trimmed)
		}
	}
	relDBPath := strings.TrimSpace(*dbPath)
	if engine == "turso" && relDBPath == "" && (strings.TrimSpace(*seedCmd) != "" || len(reqTables) > 0) {
		relDBPath = defaultBaselineTursoRel
	}

	// 2. 在仓库锁内激活统一 .arc/arc.db 并构建/校验基线TursoDB
	var rec testEnvRecord
	err = withArcLock(root, func() error {
		db, err := ensureActiveArcDB(root)
		if err != nil {
			return err
		}
		defer func() { _ = closeArcDB(db) }()

		var healthPtr *tursoBaselineHealth
		if engine == "turso" && relDBPath != "" {
			fullDB, pErr := safeRepoRelativePath(root, relDBPath)
			if pErr != nil {
				return pErr
			}
			if mkErr := os.MkdirAll(filepath.Dir(fullDB), 0o755); mkErr != nil {
				return mkErr
			}
			if st, sErr := os.Stat(fullDB); sErr == nil && st.Size() == 0 {
				if strings.TrimSpace(*seedCmd) == "" {
					return fmt.Errorf("baseline turso db %s is 0 bytes (pass --seed-cmd or provide a seeded TursoDB)", relDBPath)
				}
				_ = os.Remove(fullDB)
			}
			if _, sErr := os.Stat(fullDB); errors.Is(sErr, os.ErrNotExist) {
				bootDB, oErr := openArcDB(fullDB)
				if oErr != nil {
					return fmt.Errorf("initialize baseline turso db: %w", oErr)
				}
				_, cErr := bootDB.Exec("CREATE TABLE IF NOT EXISTS _arc_baseline_meta (env_id TEXT PRIMARY KEY, updated_at TEXT NOT NULL)")
				if cErr == nil {
					_, cErr = bootDB.Exec("INSERT OR REPLACE INTO _arc_baseline_meta(env_id, updated_at) VALUES(?, ?)", *envID, nowUTC())
				}
				if closeErr := closeArcDB(bootDB); cErr == nil {
					cErr = closeErr
				}
				if cErr != nil {
					return fmt.Errorf("bootstrap baseline turso metadata: %w", cErr)
				}
			}
			if strings.TrimSpace(*seedCmd) != "" {
				seedEnv := append(os.Environ(),
					"ARC_TEST_ENV_ID="+*envID,
					"ARC_TEST_BASE_URL="+strings.TrimSpace(*baseURL),
					"ARC_TEST_DB_ENGINE="+engine,
					"ARC_TEST_DB_PATH="+fullDB,
				)
				if err := runTestenvShell(root, *seedCmd, seedEnv); err != nil {
					return fmt.Errorf("seed_cmd failed: %w", err)
				}
			}
			expectTables := strings.TrimSpace(*seedCmd) != "" || len(reqTables) > 0
			h, vErr := validateTursoBaselineDB(fullDB, expectTables, reqTables)
			if vErr != nil {
				return vErr
			}
			healthPtr = &h
		}

		// 3. 将环境元数据持久化写入 .arc/arc.db 的 arc_test_envs 表
		now := nowUTC()
		defFlag := 0
		if *isDefault {
			defFlag = 1
			if _, err := db.Exec("UPDATE arc_test_envs SET is_default=0 WHERE env_id!=?", *envID); err != nil {
				return err
			}
		}
		_, err = db.Exec(
			`INSERT INTO arc_test_envs(env_id, kind, base_url, db_engine, db_path, seed_cmd, health_cmd, is_default, updated_at)
			 VALUES(?,?,?,?,?,?,?,?,?)
			 ON CONFLICT(env_id) DO UPDATE SET
			   kind=excluded.kind,
			   base_url=excluded.base_url,
			   db_engine=excluded.db_engine,
			   db_path=excluded.db_path,
			   seed_cmd=excluded.seed_cmd,
			   health_cmd=excluded.health_cmd,
			   is_default=excluded.is_default,
			   updated_at=excluded.updated_at`,
			*envID, strings.TrimSpace(*kind), strings.TrimSpace(*baseURL), engine, relDBPath,
			strings.TrimSpace(*seedCmd), strings.TrimSpace(*healthCmd), defFlag, now,
		)
		if err != nil {
			return err
		}
		rec = testEnvRecord{
			EnvID:     *envID,
			Kind:      strings.TrimSpace(*kind),
			BaseURL:   strings.TrimSpace(*baseURL),
			DBEngine:  engine,
			DBPath:    relDBPath,
			SeedCmd:   strings.TrimSpace(*seedCmd),
			HealthCmd: strings.TrimSpace(*healthCmd),
			IsDefault: *isDefault,
			UpdatedAt: now,
			DBHealth:  healthPtr,
		}
		return nil
	})
	if err != nil {
		return err
	}
	return emitRawJSON(json.MarshalIndent(rec, "", "  "))
}

// executeTestenvActor 注册或列举跨会话复用的测试账号与登录契约（明文密码仅存0600本地文件）
// 请求体
// args 二级子命令与标志参数切片
// 响应体
// err 参数校验、凭据写入或数据库查询错误
func executeTestenvActor(args []string) error {
	// 1. 校验二级动作（set | list）
	if len(args) == 0 {
		return errors.New("usage: arc testenv actor <set|list> [flags]")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "set":
		fs := flag.NewFlagSet("arc testenv actor set", flag.ContinueOnError)
		repoArg := fs.String("repo", ".", "repository root")
		actorID := fs.String("id", "", "actor id (e.g. buyer_a, admin)")
		envID := fs.String("env", "default", "environment id")
		role := fs.String("role", "", "required business role (explicit empty value allowed)")
		account := fs.String("account", "", "login username/email/phone")
		credKey := fs.String("credential-key", "", "key inside .arc/test-credentials.local.json")
		password := fs.String("password", "", "optional secret stored ONLY in 0600 .arc/test-credentials.local.json")
		passwordStdin := fs.Bool("password-stdin", false, "read password from stdin")
		loginURL := fs.String("login-url", "", "optional login endpoint path or URL")
		loginCmd := fs.String("login-cmd", "", "optional login shell command printing token")
		tokenPath := fs.String("token-path", "", "optional dot-separated JSON path for token extraction")
		authHeader := fs.String("auth-header", "Authorization", "auth HTTP header name")
		authPrefix := fs.String("auth-prefix", "Bearer ", "auth HTTP header prefix")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		roleProvided := false
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "role" {
				roleProvided = true
			}
		})
		if strings.TrimSpace(*actorID) == "" || !roleProvided || strings.TrimSpace(*account) == "" {
			return errors.New("actor set requires --id, --role, and --account")
		}
		if !reSafeEnvSlug.MatchString(strings.TrimSpace(*actorID)) {
			return fmt.Errorf("invalid actor --id %q", *actorID)
		}
		secretVal := *password
		if *passwordStdin {
			b, rErr := io.ReadAll(io.LimitReader(os.Stdin, 4096))
			if rErr != nil {
				return rErr
			}
			secretVal = strings.TrimRight(string(b), "\r\n")
		}
		resolvedKey := strings.TrimSpace(*credKey)
		if resolvedKey == "" {
			resolvedKey = "ARC_CRED_" + sanitizeUpperEnvKey(*actorID)
		}
		root, err := repositoryRoot(*repoArg)
		if err != nil {
			return err
		}
		var out testActorRecord
		err = withArcLock(root, func() error {
			db, err := ensureActiveArcDB(root)
			if err != nil {
				return err
			}
			defer func() { _ = closeArcDB(db) }()
			credPath := filepath.Join(root, credentialsLocalRelPath)
			secrets, err := loadLocalSecretMap(credPath)
			if err != nil {
				return err
			}
			if secretVal != "" {
				secrets[resolvedKey] = secretVal
				if err := saveLocalSecretMap(credPath, secrets); err != nil {
					return err
				}
			}
			now := nowUTC()
			_, err = db.Exec(
				`INSERT INTO arc_test_actors(actor_id, env_id, role, account, credential_key, login_url, login_cmd, token_json_path, auth_header, auth_prefix, updated_at)
				 VALUES(?,?,?,?,?,?,?,?,?,?,?)
				 ON CONFLICT(actor_id) DO UPDATE SET
				   env_id=excluded.env_id,
				   role=excluded.role,
				   account=excluded.account,
				   credential_key=excluded.credential_key,
				   login_url=excluded.login_url,
				   login_cmd=excluded.login_cmd,
				   token_json_path=excluded.token_json_path,
				   auth_header=excluded.auth_header,
				   auth_prefix=excluded.auth_prefix,
				   updated_at=excluded.updated_at`,
				strings.TrimSpace(*actorID), strings.TrimSpace(*envID), strings.TrimSpace(*role),
				strings.TrimSpace(*account), resolvedKey, strings.TrimSpace(*loginURL),
				strings.TrimSpace(*loginCmd), strings.TrimSpace(*tokenPath),
				strings.TrimSpace(*authHeader), *authPrefix, now,
			)
			if err != nil {
				return err
			}
			storedSecret := secrets[resolvedKey]
			if storedSecret == "" {
				storedSecret = os.Getenv(resolvedKey)
			}
			digest12 := ""
			if storedSecret != "" {
				digest12 = shaBytes([]byte(storedSecret))[:12]
			}
			out = testActorRecord{
				ActorID:            strings.TrimSpace(*actorID),
				EnvID:              strings.TrimSpace(*envID),
				Role:               strings.TrimSpace(*role),
				Account:            strings.TrimSpace(*account),
				CredentialKey:      resolvedKey,
				LoginURL:           strings.TrimSpace(*loginURL),
				LoginCmd:           strings.TrimSpace(*loginCmd),
				TokenJSONPath:      strings.TrimSpace(*tokenPath),
				AuthHeader:         strings.TrimSpace(*authHeader),
				AuthPrefix:         *authPrefix,
				CredentialReady:    storedSecret != "",
				CredentialDigest12: digest12,
				UpdatedAt:          now,
			}
			return nil
		})
		if err != nil {
			return err
		}
		return emitRawJSON(json.MarshalIndent(out, "", "  "))
	case "list":
		fs := flag.NewFlagSet("arc testenv actor list", flag.ContinueOnError)
		repoArg := fs.String("repo", ".", "repository root")
		envID := fs.String("env", "", "optional environment filter")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		root, err := repositoryRoot(*repoArg)
		if err != nil {
			return err
		}
		var actors []testActorRecord
		err = withArcLock(root, func() error {
			db, err := openActiveArcDB(root)
			if err != nil {
				return err
			}
			defer func() { _ = closeArcDB(db) }()
			actors, err = listTestActors(db, root, strings.TrimSpace(*envID))
			return err
		})
		if err != nil {
			return err
		}
		return emitRawJSON(json.MarshalIndent(actors, "", "  "))
	default:
		return fmt.Errorf("unknown actor action %q (want set|list)", sub)
	}
}

// executeTestenvSeed 注册或列举跨会话复用的基准测试业务数据实体
// 请求体
// args 二级子命令与标志参数切片
// 响应体
// err 参数校验、JSON校验或数据库写入错误
func executeTestenvSeed(args []string) error {
	// 1. 校验二级动作（set | list）
	if len(args) == 0 {
		return errors.New("usage: arc testenv seed <set|list> [flags]")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "set":
		fs := flag.NewFlagSet("arc testenv seed set", flag.ContinueOnError)
		repoArg := fs.String("repo", ".", "repository root")
		key := fs.String("key", "", "logical entity key (e.g. order_paid_01)")
		envID := fs.String("env", "default", "environment id")
		kind := fs.String("kind", "", "entity kind (e.g. order, sku, shop)")
		entityID := fs.String("entity-id", "", "persisted real entity ID")
		owner := fs.String("owner", "", "optional owning actor_id")
		sourceSave := fs.String("source-save", "", "optional checkpoint save_id")
		metaRaw := fs.String("meta", "{}", "optional JSON object metadata")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if strings.TrimSpace(*key) == "" || strings.TrimSpace(*kind) == "" || strings.TrimSpace(*entityID) == "" {
			return errors.New("seed set requires --key, --kind, and --entity-id")
		}
		metaBytes, cErr := canonicalizeJSONBytes([]byte(*metaRaw))
		if cErr != nil || !strings.HasPrefix(string(metaBytes), "{") {
			return fmt.Errorf("--meta must be a valid JSON object: %v", cErr)
		}
		root, err := repositoryRoot(*repoArg)
		if err != nil {
			return err
		}
		var rec seedEntityRecord
		err = withArcLock(root, func() error {
			db, err := ensureActiveArcDB(root)
			if err != nil {
				return err
			}
			defer func() { _ = closeArcDB(db) }()
			now := nowUTC()
			_, err = db.Exec(
				`INSERT INTO arc_seed_entities(entity_key, env_id, entity_kind, entity_id, owner_actor, source_save_id, metadata_json, updated_at)
				 VALUES(?,?,?,?,?,?,?,?)
				 ON CONFLICT(entity_key) DO UPDATE SET
				   env_id=excluded.env_id,
				   entity_kind=excluded.entity_kind,
				   entity_id=excluded.entity_id,
				   owner_actor=excluded.owner_actor,
				   source_save_id=excluded.source_save_id,
				   metadata_json=excluded.metadata_json,
				   updated_at=excluded.updated_at`,
				strings.TrimSpace(*key), strings.TrimSpace(*envID), strings.TrimSpace(*kind),
				strings.TrimSpace(*entityID), strings.TrimSpace(*owner), strings.TrimSpace(*sourceSave),
				string(metaBytes), now,
			)
			if err != nil {
				return err
			}
			rec = seedEntityRecord{
				EntityKey:    strings.TrimSpace(*key),
				EnvID:        strings.TrimSpace(*envID),
				EntityKind:   strings.TrimSpace(*kind),
				EntityID:     strings.TrimSpace(*entityID),
				OwnerActor:   strings.TrimSpace(*owner),
				SourceSaveID: strings.TrimSpace(*sourceSave),
				MetadataJSON: string(metaBytes),
				UpdatedAt:    now,
			}
			return nil
		})
		if err != nil {
			return err
		}
		return emitRawJSON(json.MarshalIndent(rec, "", "  "))
	case "list":
		fs := flag.NewFlagSet("arc testenv seed list", flag.ContinueOnError)
		repoArg := fs.String("repo", ".", "repository root")
		envID := fs.String("env", "", "optional environment filter")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		root, err := repositoryRoot(*repoArg)
		if err != nil {
			return err
		}
		var seeds []seedEntityRecord
		err = withArcLock(root, func() error {
			db, err := openActiveArcDB(root)
			if err != nil {
				return err
			}
			defer func() { _ = closeArcDB(db) }()
			seeds, err = listSeedEntities(db, strings.TrimSpace(*envID))
			return err
		})
		if err != nil {
			return err
		}
		return emitRawJSON(json.MarshalIndent(seeds, "", "  "))
	default:
		return fmt.Errorf("unknown seed action %q (want set|list)", sub)
	}
}

// executeTestenvStatus 查询并汇总当前仓库的测试环境、基线TursoDB健康度、账号就绪度与种子实体
// 请求体
// args 命令行参数切片
// 响应体
// err 读取状态库或基线DB校验错误
func executeTestenvStatus(args []string) error {
	// 1. 解析仓库路径、环境过滤与实时DB校验开关
	fs := flag.NewFlagSet("arc testenv status", flag.ContinueOnError)
	repoArg := fs.String("repo", ".", "repository root")
	envID := fs.String("env", "", "optional environment filter")
	verifyDB := fs.Bool("verify-db", false, "run live TursoDB quick_check on registered baseline DBs")
	if err := fs.Parse(args); err != nil {
		return err
	}
	root, err := repositoryRoot(*repoArg)
	if err != nil {
		return err
	}
	resp := testenvStatusResponse{
		RepoRoot: root,
		ActiveDB: statePath(root),
		Envs:     []testEnvRecord{},
		Actors:   []testActorRecord{},
		Seeds:    []seedEntityRecord{},
	}
	// 2. 若仓库尚未激活 arc.db 则诚实返回空状态而非报错崩溃
	m, err := readManifest(root)
	if err != nil {
		return err
	}
	if m == nil {
		return emitRawJSON(json.MarshalIndent(resp, "", "  "))
	}
	err = withArcLock(root, func() error {
		db, err := openActiveArcDB(root)
		if err != nil {
			return err
		}
		defer func() { _ = closeArcDB(db) }()
		envs, err := listTestEnvs(db, strings.TrimSpace(*envID))
		if err != nil {
			return err
		}
		if *verifyDB {
			for i := range envs {
				if envs[i].DBEngine == "turso" && envs[i].DBPath != "" {
					fullPath, pErr := safeRepoRelativePath(root, envs[i].DBPath)
					if pErr == nil {
						h, _ := validateTursoBaselineDB(fullPath, false, nil)
						envs[i].DBHealth = &h
					}
				}
			}
		}
		actors, err := listTestActors(db, root, strings.TrimSpace(*envID))
		if err != nil {
			return err
		}
		seeds, err := listSeedEntities(db, strings.TrimSpace(*envID))
		if err != nil {
			return err
		}
		resp.Envs = envs
		resp.Actors = actors
		resp.Seeds = seeds
		return nil
	})
	if err != nil {
		return err
	}
	return emitRawJSON(json.MarshalIndent(resp, "", "  "))
}

// executeTestenvLogin 使用已注册测试账号密码实打登录接口并将Token缓存到本地0600会话文件
// 请求体
// args 命令行参数切片
// 响应体
// err 账号缺失、凭据缺失或登录调用失败错误
func executeTestenvLogin(args []string) error {
	// 1. 解析目标角色ID与环境参数
	fs := flag.NewFlagSet("arc testenv login", flag.ContinueOnError)
	repoArg := fs.String("repo", ".", "repository root")
	actorID := fs.String("actor", "", "registered actor_id")
	envID := fs.String("env", "", "optional environment id override")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*actorID) == "" {
		return errors.New("testenv login requires --actor <actor_id>")
	}
	root, err := repositoryRoot(*repoArg)
	if err != nil {
		return err
	}
	var (
		actor   testActorRecord
		envRec  testEnvRecord
		secret  string
		sessKey string
	)
	err = withArcLock(root, func() error {
		db, err := openActiveArcDB(root)
		if err != nil {
			return err
		}
		defer func() { _ = closeArcDB(db) }()
		actors, err := listTestActors(db, root, "")
		if err != nil {
			return err
		}
		found := false
		for _, a := range actors {
			if a.ActorID == strings.TrimSpace(*actorID) {
				actor = a
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("actor %q not registered in .arc/arc.db", *actorID)
		}
		targetEnv := strings.TrimSpace(*envID)
		if targetEnv == "" {
			targetEnv = actor.EnvID
		}
		envs, err := listTestEnvs(db, targetEnv)
		if err != nil {
			return err
		}
		if len(envs) > 0 {
			envRec = envs[0]
		}
		secrets, err := loadLocalSecretMap(filepath.Join(root, credentialsLocalRelPath))
		if err != nil {
			return err
		}
		secret = secrets[actor.CredentialKey]
		if secret == "" {
			secret = os.Getenv(actor.CredentialKey)
		}
		if secret == "" {
			return fmt.Errorf("missing password/credential %q for actor %q", actor.CredentialKey, actor.ActorID)
		}
		sessKey = actor.ActorID
		return nil
	})
	if err != nil {
		return err
	}

	// 2. 通过 login_cmd 或 HTTP login_url 真实执行登录并提取认证Token
	token, err := performActorLogin(root, envRec, actor, secret)
	if err != nil {
		return err
	}
	// 3. 将Token原子写入 0600 本地会话文件并返回脱敏回执
	sessPath := filepath.Join(root, sessionsLocalRelPath)
	sessions, err := loadLocalSessionMap(sessPath)
	if err != nil {
		return err
	}
	sessions[sessKey] = sessionCacheEntry{
		ActorID:    actor.ActorID,
		EnvID:      actor.EnvID,
		Token:      token,
		AuthHeader: actor.AuthHeader,
		AuthPrefix: actor.AuthPrefix,
		UpdatedAt:  nowUTC(),
	}
	if err := saveLocalSessionMap(sessPath, sessions); err != nil {
		return err
	}
	return emitRawJSON(json.MarshalIndent(testenvLoginResponse{
		ActorID:       actor.ActorID,
		EnvID:         actor.EnvID,
		TokenCached:   true,
		TokenDigest12: shaBytes([]byte(token))[:12],
		SessionFile:   sessionsLocalRelPath,
	}, "", "  "))
}

// executeTestenvExec 注入已注册测试环境、账号凭据、会话Token与种子数据环境变量并运行子命令
// 请求体
// args 命令行参数切片（支持 -- 分隔目标命令）
// 响应体
// err 环境未就绪或子命令非零退出错误
func executeTestenvExec(args []string) error {
	// 1. 分离标志与 -- 之后的子命令参数
	flagArgs := args
	var cmdArgs []string
	for i, a := range args {
		if a == "--" {
			flagArgs = args[:i]
			cmdArgs = args[i+1:]
			break
		}
	}
	fs := flag.NewFlagSet("arc testenv exec", flag.ContinueOnError)
	repoArg := fs.String("repo", ".", "repository root")
	envID := fs.String("env", "", "optional environment id")
	actorID := fs.String("actor", "", "optional current actor_id")
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	if len(cmdArgs) == 0 {
		cmdArgs = fs.Args()
	}
	if len(cmdArgs) == 0 {
		return errors.New("usage: arc testenv exec [--repo DIR] [--env ID] [--actor ID] -- <cmd> [args...]")
	}
	root, err := repositoryRoot(*repoArg)
	if err != nil {
		return err
	}
	// 2. 加载注册环境、账号凭据、缓存Token与种子数据组装安全环境变量切片
	extraEnv, err := buildTestenvProcessEnv(root, strings.TrimSpace(*envID), strings.TrimSpace(*actorID))
	if err != nil {
		return err
	}
	// 3. 启动目标子命令并透传标准流与退出状态
	cmd := exec.Command(cmdArgs[0], cmdArgs[1:]...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), extraEnv...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// buildTestenvProcessEnv 从 .arc/arc.db 与 0600 本地凭据/会话文件组装子进程环境变量切片
// 请求体
// root 仓库根目录路径
// envID 可选环境ID（为空时取默认环境）
// currentActor 可选当前操作角色ID
// 响应体
// envVars 追加到子进程的 KEY=VAL 切片
// err 数据库或本地私密文件读取错误
func buildTestenvProcessEnv(root, envID, currentActor string) ([]string, error) {
	// 1. 读取已注册环境、账号与种子数据以及本地密钥和会话缓存
	var (
		envs     []testEnvRecord
		actors   []testActorRecord
		seeds    []seedEntityRecord
		secrets  map[string]string
		sessions map[string]sessionCacheEntry
	)
	err := withArcLock(root, func() error {
		db, err := openActiveArcDB(root)
		if err != nil {
			return err
		}
		defer func() { _ = closeArcDB(db) }()
		envs, err = listTestEnvs(db, envID)
		if err != nil {
			return err
		}
		selectedEnv := envID
		if selectedEnv == "" && len(envs) > 0 {
			selectedEnv = envs[0].EnvID
		}
		actors, err = listTestActors(db, root, selectedEnv)
		if err != nil {
			return err
		}
		seeds, err = listSeedEntities(db, selectedEnv)
		if err != nil {
			return err
		}
		secrets, err = loadLocalSecretMap(filepath.Join(root, credentialsLocalRelPath))
		if err != nil {
			return err
		}
		sessions, err = loadLocalSessionMap(filepath.Join(root, sessionsLocalRelPath))
		return err
	})
	if err != nil {
		return nil, err
	}
	// 2. 注入环境、全部角色凭据/会话、种子实体与当前选中角色变量
	var out []string
	if len(envs) > 0 {
		e := envs[0]
		out = append(out,
			"ARC_TEST_ENV_ID="+e.EnvID,
			"ARC_TEST_ENV_KIND="+e.Kind,
			"ARC_TEST_BASE_URL="+e.BaseURL,
			"ARC_TEST_DB_ENGINE="+e.DBEngine,
		)
		if e.DBPath != "" {
			if full, pErr := safeRepoRelativePath(root, e.DBPath); pErr == nil {
				out = append(out, "ARC_TEST_DB_PATH="+full)
			}
		}
	}
	for _, a := range actors {
		u := sanitizeUpperEnvKey(a.ActorID)
		pw := secrets[a.CredentialKey]
		if pw == "" {
			pw = os.Getenv(a.CredentialKey)
		}
		tok := sessions[a.ActorID].Token
		out = append(out,
			"ARC_ACTOR_"+u+"_ROLE="+a.Role,
			"ARC_ACTOR_"+u+"_ACCOUNT="+a.Account,
		)
		if pw != "" {
			out = append(out, "ARC_ACTOR_"+u+"_PASSWORD="+pw)
		}
		if tok != "" {
			out = append(out, "ARC_ACTOR_"+u+"_TOKEN="+tok)
		}
		if currentActor != "" && a.ActorID == currentActor {
			out = append(out,
				"ARC_CURRENT_ACTOR="+a.ActorID,
				"ARC_CURRENT_ROLE="+a.Role,
				"ARC_CURRENT_ACCOUNT="+a.Account,
			)
			if pw != "" {
				out = append(out, "ARC_CURRENT_PASSWORD="+pw)
			}
			if tok != "" {
				out = append(out,
					"ARC_CURRENT_TOKEN="+tok,
					"ARC_CURRENT_AUTH_HEADER="+a.AuthHeader+": "+a.AuthPrefix+tok,
				)
			}
		}
	}
	for _, s := range seeds {
		u := sanitizeUpperEnvKey(s.EntityKey)
		out = append(out, "ARC_SEED_"+u+"="+s.EntityID)
	}
	return out, nil
}

// performActorLogin 调用自定义登录脚本或真实HTTP登录接口换取认证Token
// 请求体
// root 仓库根目录路径
// envRec 测试环境元数据
// actor 角色账号元数据
// password 明文密码或密钥
// 响应体
// token 提取出的认证Token字符串
// err 登录命令失败、HTTP非2xx或Token提取失败错误
func performActorLogin(root string, envRec testEnvRecord, actor testActorRecord, password string) (string, error) {
	// 1. 优先使用显式声明的 login_cmd 执行登录
	if strings.TrimSpace(actor.LoginCmd) != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "sh", "-c", actor.LoginCmd)
		cmd.Dir = root
		cmd.Env = append(os.Environ(),
			"ARC_TEST_BASE_URL="+envRec.BaseURL,
			"ARC_ACTOR_ID="+actor.ActorID,
			"ARC_ACTOR_ROLE="+actor.Role,
			"ARC_ACTOR_ACCOUNT="+actor.Account,
			"ARC_ACTOR_PASSWORD="+password,
		)
		outBytes, err := cmd.CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("login_cmd for actor %q failed: %w", actor.ActorID, err)
		}
		trimmed := strings.TrimSpace(string(outBytes))
		if actor.TokenJSONPath != "" {
			if tok, ok := extractJSONStringByPath([]byte(trimmed), actor.TokenJSONPath); ok {
				return tok, nil
			}
		}
		if trimmed == "" {
			return "", fmt.Errorf("login_cmd for actor %q returned empty token", actor.ActorID)
		}
		return trimmed, nil
	}
	// 2. 否则使用 login_url 发送标准JSON POST登录请求并解析Token
	endpoint := strings.TrimSpace(actor.LoginURL)
	if endpoint == "" {
		return "", fmt.Errorf("actor %q has neither login_cmd nor login_url configured", actor.ActorID)
	}
	if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		if strings.TrimSpace(envRec.BaseURL) == "" {
			return "", fmt.Errorf("relative login_url %q requires testenv --url to be configured", endpoint)
		}
		endpoint = strings.TrimRight(envRec.BaseURL, "/") + "/" + strings.TrimLeft(endpoint, "/")
	}
	reqBody, err := json.Marshal(loginRequestPayload{
		Account:  actor.Account,
		Username: actor.Account,
		Password: password,
	})
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("HTTP login for actor %q: %w", actor.ActorID, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("HTTP login for actor %q returned status %d", actor.ActorID, resp.StatusCode)
	}
	// 3. 按显式 token_json_path 或常用字段路径提取认证Token
	candidatePaths := []string{"token", "access_token", "data.token", "data.access_token"}
	if strings.TrimSpace(actor.TokenJSONPath) != "" {
		candidatePaths = append([]string{strings.TrimSpace(actor.TokenJSONPath)}, candidatePaths...)
	}
	for _, p := range candidatePaths {
		if tok, ok := extractJSONStringByPath(body, p); ok {
			return tok, nil
		}
	}
	return "", fmt.Errorf("HTTP login for actor %q succeeded (%d) but no token found at %v", actor.ActorID, resp.StatusCode, candidatePaths)
}

// listTestEnvs 从 .arc/arc.db 查询已注册测试环境列表（默认环境优先排序）
// 请求体
// db 数据库连接句柄
// envFilter 可选环境ID过滤条件
// 响应体
// envs 测试环境记录切片
// err SQL查询错误
func listTestEnvs(db *sql.DB, envFilter string) ([]testEnvRecord, error) {
	// 1. 按是否过滤环境ID分发查询并按默认优先排序
	var (
		rows *sql.Rows
		err  error
	)
	if envFilter != "" {
		rows, err = db.Query(
			"SELECT env_id, kind, base_url, db_engine, db_path, seed_cmd, health_cmd, is_default, updated_at FROM arc_test_envs WHERE env_id=? ORDER BY is_default DESC, env_id ASC",
			envFilter,
		)
	} else {
		rows, err = db.Query(
			"SELECT env_id, kind, base_url, db_engine, db_path, seed_cmd, health_cmd, is_default, updated_at FROM arc_test_envs ORDER BY is_default DESC, env_id ASC",
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// 2. 扫描结果集构造强类型记录切片
	out := []testEnvRecord{}
	for rows.Next() {
		var r testEnvRecord
		var def int
		if err := rows.Scan(&r.EnvID, &r.Kind, &r.BaseURL, &r.DBEngine, &r.DBPath, &r.SeedCmd, &r.HealthCmd, &def, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.IsDefault = def != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

// listTestActors 查询已注册测试账号并合并本地私密凭据与会话缓存就绪状态
// 请求体
// db 数据库连接句柄
// root 仓库根目录路径
// envFilter 可选环境ID过滤条件
// 响应体
// actors 含脱敏就绪标志的账号记录切片
// err 查询或本地缓存读取错误
func listTestActors(db *sql.DB, root, envFilter string) ([]testActorRecord, error) {
	// 1. 读取本地凭据与会话映射用于标注就绪状态（绝不返回明文）
	secrets, err := loadLocalSecretMap(filepath.Join(root, credentialsLocalRelPath))
	if err != nil {
		return nil, err
	}
	sessions, err := loadLocalSessionMap(filepath.Join(root, sessionsLocalRelPath))
	if err != nil {
		return nil, err
	}
	var rows *sql.Rows
	if envFilter != "" {
		rows, err = db.Query(
			"SELECT actor_id, env_id, role, account, credential_key, login_url, login_cmd, token_json_path, auth_header, auth_prefix, updated_at FROM arc_test_actors WHERE env_id=? ORDER BY actor_id ASC",
			envFilter,
		)
	} else {
		rows, err = db.Query(
			"SELECT actor_id, env_id, role, account, credential_key, login_url, login_cmd, token_json_path, auth_header, auth_prefix, updated_at FROM arc_test_actors ORDER BY actor_id ASC",
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// 2. 组装脱敏账号记录列表
	out := []testActorRecord{}
	for rows.Next() {
		var r testActorRecord
		if err := rows.Scan(&r.ActorID, &r.EnvID, &r.Role, &r.Account, &r.CredentialKey, &r.LoginURL, &r.LoginCmd, &r.TokenJSONPath, &r.AuthHeader, &r.AuthPrefix, &r.UpdatedAt); err != nil {
			return nil, err
		}
		secretVal := secrets[r.CredentialKey]
		if secretVal == "" {
			secretVal = os.Getenv(r.CredentialKey)
		}
		if secretVal != "" {
			r.CredentialReady = true
			r.CredentialDigest12 = shaBytes([]byte(secretVal))[:12]
		}
		r.SessionCached = strings.TrimSpace(sessions[r.ActorID].Token) != ""
		out = append(out, r)
	}
	return out, rows.Err()
}

// listSeedEntities 从 .arc/arc.db 查询已登记的基准业务数据实体列表
// 请求体
// db 数据库连接句柄
// envFilter 可选环境ID过滤条件
// 响应体
// seeds 种子业务实体切片
// err SQL查询错误
func listSeedEntities(db *sql.DB, envFilter string) ([]seedEntityRecord, error) {
	// 1. 按环境过滤执行有序查询
	var (
		rows *sql.Rows
		err  error
	)
	if envFilter != "" {
		rows, err = db.Query(
			"SELECT entity_key, env_id, entity_kind, entity_id, owner_actor, source_save_id, metadata_json, updated_at FROM arc_seed_entities WHERE env_id=? ORDER BY entity_key ASC",
			envFilter,
		)
	} else {
		rows, err = db.Query(
			"SELECT entity_key, env_id, entity_kind, entity_id, owner_actor, source_save_id, metadata_json, updated_at FROM arc_seed_entities ORDER BY entity_key ASC",
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// 2. 扫描并返回种子实体列表
	out := []seedEntityRecord{}
	for rows.Next() {
		var r seedEntityRecord
		if err := rows.Scan(&r.EntityKey, &r.EnvID, &r.EntityKind, &r.EntityID, &r.OwnerActor, &r.SourceSaveID, &r.MetadataJSON, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// safeRepoRelativePath 校验仓库相对路径不发生目录越界并返回绝对路径
// 请求体
// root 仓库根目录绝对路径
// rel 待解析相对路径
// 响应体
// full 校验通过的仓库内绝对路径
// err 路径为空或越界错误
func safeRepoRelativePath(root, rel string) (string, error) {
	// 1. 清洗路径并验证位于仓库根目录内部
	cleaned := filepath.Clean(strings.TrimSpace(rel))
	if cleaned == "" || cleaned == "." || filepath.IsAbs(cleaned) || strings.HasPrefix(cleaned, "..") {
		return "", fmt.Errorf("db_path %q must be a safe repo-relative path", rel)
	}
	full := filepath.Join(root, cleaned)
	relCheck, err := filepath.Rel(root, full)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("db_path %q escapes repository root", rel)
	}
	return full, nil
}

// runTestenvShell 在仓库根目录内带超时执行种子初始化命令
// 请求体
// dir 命令工作目录
// command Shell命令文本
// env 子进程环境变量切片
// 响应体
// err 命令超时或非零退出错误
func runTestenvShell(dir, command string, env []string) error {
	// 1. 设定300秒有界超时执行种子脚本并捕获合并输出
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
