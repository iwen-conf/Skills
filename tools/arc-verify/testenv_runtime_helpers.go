package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	verifyCredsLocalRel    = ".arc/test-credentials.local.json"
	verifySessionsLocalRel = ".arc/sessions.local.json"
)

// verifyTestEnvRow 描述从 .arc/arc.db 读取的测试环境记录
type verifyTestEnvRow struct {
	// EnvID 环境ID
	EnvID string
	// Kind 环境隔离类型
	Kind string
	// BaseURL 服务基址
	BaseURL string
	// DBEngine 业务库引擎
	DBEngine string
	// DBPath 业务基线库路径
	DBPath string
}

// verifyActorRow 描述从 .arc/arc.db 读取的角色测试账号元数据
type verifyActorRow struct {
	// ActorID 角色ID
	ActorID string
	// EnvID 所属环境ID
	EnvID string
	// Role 角色名
	Role string
	// Account 登录账号
	Account string
	// CredentialKey 凭据键名
	CredentialKey string
	// AuthHeader 认证请求头名
	AuthHeader string
	// AuthPrefix 认证请求头前缀
	AuthPrefix string
	// Password 从本地0600文件加载的运行时密码（绝不落库或明文打印）
	Password string
	// Token 从本地0600会话文件加载的运行时Token
	Token string
}

// verifySeedRow 描述从 .arc/arc.db 读取的基准种子业务实体
type verifySeedRow struct {
	// EntityKey 实体逻辑键
	EntityKey string
	// EntityKind 实体类型
	EntityKind string
	// EntityID 真实实体ID
	EntityID string
	// OwnerActor 归属角色ID
	OwnerActor string
}

// verifySessionEntry 描述 .arc/sessions.local.json 中的单条会话缓存
type verifySessionEntry struct {
	// Token 认证Token
	Token string `json:"token"`
	// AuthHeader 请求头名
	AuthHeader string `json:"auth_header"`
	// AuthPrefix 请求头前缀
	AuthPrefix string `json:"auth_prefix"`
}

// runtimeTestContext 封装从统一TursoDB与本地0600私密文件加载的运行时测试上下文
type runtimeTestContext struct {
	// Env 选定的测试环境指针
	Env *verifyTestEnvRow
	// Actors 按actor_id索引的已注册角色映射
	Actors map[string]verifyActorRow
	// Seeds 已注册基准种子实体切片
	Seeds []verifySeedRow
	// EnvVars 可直接追加到子进程的环境变量切片
	EnvVars []string
	// SecretValues 需要从落盘日志和步骤轨迹中脱敏替换的敏感字符串切片
	SecretValues []string
}

// loadRuntimeTestContext 从账本数据库与本地0600私密文件加载测试环境、账号凭据与种子数据
// 请求体
// ledger 验证账本指针（可为空，为空时尝试只读打开仓库 .arc/arc.db）
// repoRoot 仓库根目录绝对路径
// envID 可选目标环境标识（为空时取默认环境）
// 响应体
// ctx 组装完成的运行时测试上下文指针
func loadRuntimeTestContext(ledger *StoryLedger, repoRoot, envID string) *runtimeTestContext {
	// 1. 解析可用数据库连接句柄并初始化上下文容器
	ctx := &runtimeTestContext{Actors: map[string]verifyActorRow{}}
	var (
		db       *sql.DB
		closeOwn bool
	)
	if ledger != nil && ledger.db != nil {
		db = ledger.db
	} else if strings.TrimSpace(repoRoot) != "" {
		cand := filepath.Join(canonicalRepoRoot(repoRoot), defaultVerifyDB)
		if _, err := os.Stat(cand); err == nil {
			if l, oErr := openStoryLedger(cand); oErr == nil {
				db = l.db
				closeOwn = true
				defer func() {
					if closeOwn {
						_ = l.Close()
					}
				}()
			}
		}
	}
	if db == nil {
		return ctx
	}

	// 2. 加载默认或指定测试环境、本地0600密钥与会话Token缓存
	absRoot := canonicalRepoRoot(repoRoot)
	secrets := readLocalStringMap(filepath.Join(absRoot, verifyCredsLocalRel))
	sessions := readLocalSessionCache(filepath.Join(absRoot, verifySessionsLocalRel))

	var envRow verifyTestEnvRow
	var err error
	if strings.TrimSpace(envID) != "" {
		err = db.QueryRow(
			"SELECT env_id, kind, base_url, db_engine, db_path FROM arc_test_envs WHERE env_id=? LIMIT 1",
			strings.TrimSpace(envID),
		).Scan(&envRow.EnvID, &envRow.Kind, &envRow.BaseURL, &envRow.DBEngine, &envRow.DBPath)
	} else {
		err = db.QueryRow(
			"SELECT env_id, kind, base_url, db_engine, db_path FROM arc_test_envs ORDER BY is_default DESC, env_id ASC LIMIT 1",
		).Scan(&envRow.EnvID, &envRow.Kind, &envRow.BaseURL, &envRow.DBEngine, &envRow.DBPath)
	}
	selectedEnv := strings.TrimSpace(envID)
	if err == nil {
		cp := envRow
		ctx.Env = &cp
		selectedEnv = cp.EnvID
		ctx.EnvVars = append(ctx.EnvVars,
			"ARC_TEST_ENV_ID="+cp.EnvID,
			"ARC_TEST_ENV_KIND="+cp.Kind,
			"ARC_TEST_BASE_URL="+cp.BaseURL,
			"ARC_TEST_DB_ENGINE="+cp.DBEngine,
		)
		if cp.DBPath != "" {
			fullDB := cp.DBPath
			if !filepath.IsAbs(fullDB) {
				fullDB = filepath.Join(absRoot, fullDB)
			}
			ctx.EnvVars = append(ctx.EnvVars, "ARC_TEST_DB_PATH="+fullDB)
		}
	}

	// 3. 加载全部匹配角色账号并收集需脱敏的密码和Token
	secretSet := map[string]bool{}
	addSecret := func(v string) {
		if len(v) >= 4 && !secretSet[v] {
			secretSet[v] = true
			ctx.SecretValues = append(ctx.SecretValues, v)
		}
	}
	var actorRows *sql.Rows
	if selectedEnv != "" {
		actorRows, err = db.Query(
			"SELECT actor_id, env_id, role, account, credential_key, auth_header, auth_prefix FROM arc_test_actors WHERE env_id=? ORDER BY actor_id ASC",
			selectedEnv,
		)
	} else {
		actorRows, err = db.Query(
			"SELECT actor_id, env_id, role, account, credential_key, auth_header, auth_prefix FROM arc_test_actors ORDER BY actor_id ASC",
		)
	}
	if err == nil {
		defer actorRows.Close()
		for actorRows.Next() {
			var a verifyActorRow
			if scanErr := actorRows.Scan(&a.ActorID, &a.EnvID, &a.Role, &a.Account, &a.CredentialKey, &a.AuthHeader, &a.AuthPrefix); scanErr != nil {
				continue
			}
			a.Password = secrets[a.CredentialKey]
			if a.Password == "" {
				a.Password = os.Getenv(a.CredentialKey)
			}
			a.Token = sessions[a.ActorID].Token
			addSecret(a.Password)
			addSecret(a.Token)
			ctx.Actors[a.ActorID] = a
			up := strings.ToUpper(sanitizeNS(a.ActorID))
			ctx.EnvVars = append(ctx.EnvVars,
				"ARC_ACTOR_"+up+"_ROLE="+a.Role,
				"ARC_ACTOR_"+up+"_ACCOUNT="+a.Account,
			)
			if a.Password != "" {
				ctx.EnvVars = append(ctx.EnvVars, "ARC_ACTOR_"+up+"_PASSWORD="+a.Password)
			}
			if a.Token != "" {
				ctx.EnvVars = append(ctx.EnvVars, "ARC_ACTOR_"+up+"_TOKEN="+a.Token)
			}
		}
	}

	// 4. 加载全部基准种子实体并导出为 ARC_SEED_<KEY>
	var seedRows *sql.Rows
	if selectedEnv != "" {
		seedRows, err = db.Query(
			"SELECT entity_key, entity_kind, entity_id, owner_actor FROM arc_seed_entities WHERE env_id=? ORDER BY entity_key ASC",
			selectedEnv,
		)
	} else {
		seedRows, err = db.Query(
			"SELECT entity_key, entity_kind, entity_id, owner_actor FROM arc_seed_entities ORDER BY entity_key ASC",
		)
	}
	if err == nil {
		defer seedRows.Close()
		for seedRows.Next() {
			var s verifySeedRow
			if scanErr := seedRows.Scan(&s.EntityKey, &s.EntityKind, &s.EntityID, &s.OwnerActor); scanErr != nil {
				continue
			}
			ctx.Seeds = append(ctx.Seeds, s)
			up := strings.ToUpper(sanitizeNS(s.EntityKey))
			ctx.EnvVars = append(ctx.EnvVars, "ARC_SEED_"+up+"="+s.EntityID)
		}
	}
	sort.Slice(ctx.SecretValues, func(i, j int) bool {
		return len(ctx.SecretValues[i]) > len(ctx.SecretValues[j])
	})
	return ctx
}

// actorEnvForStep 为声明了 actor 的步骤构造当前角色专属环境变量切片
// 请求体
// ctx 运行时测试上下文指针
// actorID 步骤声明的角色ID
// 响应体
// env 追加的 ARC_CURRENT_* 环境变量切片
func actorEnvForStep(ctx *runtimeTestContext, actorID string) []string {
	// 1. 匹配已注册角色并导出当前步骤凭据与鉴权头
	if ctx == nil || strings.TrimSpace(actorID) == "" {
		return nil
	}
	a, ok := ctx.Actors[strings.TrimSpace(actorID)]
	if !ok {
		return []string{"ARC_CURRENT_ACTOR=" + strings.TrimSpace(actorID)}
	}
	out := []string{
		"ARC_CURRENT_ACTOR=" + a.ActorID,
		"ARC_CURRENT_ROLE=" + a.Role,
		"ARC_CURRENT_ACCOUNT=" + a.Account,
	}
	if a.Password != "" {
		out = append(out, "ARC_CURRENT_PASSWORD="+a.Password)
	}
	if a.Token != "" {
		out = append(out,
			"ARC_CURRENT_TOKEN="+a.Token,
			"ARC_CURRENT_AUTH_HEADER="+a.AuthHeader+": "+a.AuthPrefix+a.Token,
		)
	}
	return out
}

// redactSecrets 将落盘日志或证据中的全部已知密码与Token替换为 <REDACTED>
// 请求体
// text 原始输出文本
// secrets 待脱敏敏感值列表（按长度降序）
// 响应体
// safe 脱敏后的安全文本
func redactSecrets(text string, secrets []string) string {
	// 1. 无敏感值或空文本直接返回
	if text == "" || len(secrets) == 0 {
		return text
	}
	// 2. 按长度降序逐一替换防子串残留
	out := text
	for _, s := range secrets {
		if len(s) >= 4 {
			out = strings.ReplaceAll(out, s, "<REDACTED>")
		}
	}
	return out
}

// loadRuntimeTestEnvVars 供代码级测试运行器快速获取当前仓库已注册的测试环境变量切片
// 请求体
// repoRoot 仓库根目录绝对路径
// 响应体
// vars 环境变量切片
func loadRuntimeTestEnvVars(repoRoot string) []string {
	// 1. 加载默认测试上下文并返回组装好的环境变量列表
	ctx := loadRuntimeTestContext(nil, repoRoot, "")
	if ctx == nil {
		return nil
	}
	return ctx.EnvVars
}

// readLocalStringMap 读取本地0600字符串映射JSON文件（缺失或失败返回空映射）
// 请求体
// path 目标JSON文件路径
// 响应体
// m 字符串键值映射
func readLocalStringMap(path string) map[string]string {
	// 1. 读文件并解码为强类型字符串映射
	out := map[string]string{}
	raw, err := os.ReadFile(path)
	if err != nil || errors.Is(err, os.ErrNotExist) {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	return out
}

// readLocalSessionCache 读取本地0600会话Token缓存映射（缺失或失败返回空映射）
// 请求体
// path 会话JSON文件路径
// 响应体
// m 按actor_id索引的会话缓存映射
func readLocalSessionCache(path string) map[string]verifySessionEntry {
	// 1. 读文件并解码为强类型会话映射
	out := map[string]verifySessionEntry{}
	raw, err := os.ReadFile(path)
	if err != nil || errors.Is(err, os.ErrNotExist) {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	return out
}
