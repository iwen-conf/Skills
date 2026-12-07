package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	credentialsLocalRelPath = ".arc/test-credentials.local.json"
	sessionsLocalRelPath    = ".arc/sessions.local.json"
	defaultBaselineTursoRel = ".arc/verify/baseline.turso.db"
)

var (
	reSQLSafeIdent = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	reSafeEnvSlug  = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

// testEnvRecord 描述注册在 .arc/arc.db 中的测试环境元数据
type testEnvRecord struct {
	// EnvID 测试环境唯一标识
	EnvID string `json:"env_id"`
	// Kind 环境隔离类别（isolated | sync）
	Kind string `json:"kind"`
	// BaseURL 被测服务基准地址
	BaseURL string `json:"base_url,omitempty"`
	// DBEngine 业务测试库引擎（默认 turso）
	DBEngine string `json:"db_engine"`
	// DBPath 业务基线数据库仓库相对路径
	DBPath string `json:"db_path,omitempty"`
	// SeedCmd 基线库种子初始化命令
	SeedCmd string `json:"seed_cmd,omitempty"`
	// HealthCmd 环境健康探测命令
	HealthCmd string `json:"health_cmd,omitempty"`
	// IsDefault 是否为默认测试环境
	IsDefault bool `json:"is_default"`
	// UpdatedAt 最近更新UTC时间戳
	UpdatedAt string `json:"updated_at"`
	// DBHealth 基线TursoDB实时健康检查摘要
	DBHealth *tursoBaselineHealth `json:"db_health,omitempty"`
}

// tursoBaselineHealth 描述基线TursoDB文件完整性与表行数健康度
type tursoBaselineHealth struct {
	// Exists 数据库文件是否存在
	Exists bool `json:"exists"`
	// Bytes 文件字节大小
	Bytes int64 `json:"bytes"`
	// UserTables 用户业务表数量
	UserTables int `json:"user_tables"`
	// IntegrityOK PRAGMA quick_check 是否返回 ok
	IntegrityOK bool `json:"integrity_ok"`
	// TableRows 必选业务表实测行数映射
	TableRows map[string]int `json:"table_rows,omitempty"`
	// Error 校验失败详情
	Error string `json:"error,omitempty"`
}

// testActorRecord 描述测试角色账号元数据（不含明文密码）
type testActorRecord struct {
	// ActorID 角色账号唯一标识
	ActorID string `json:"actor_id"`
	// EnvID 所属测试环境标识
	EnvID string `json:"env_id"`
	// Role 业务角色名
	Role string `json:"role"`
	// Account 登录账号名/邮箱/手机号
	Account string `json:"account"`
	// CredentialKey 指向 .arc/test-credentials.local.json 的凭据键名
	CredentialKey string `json:"credential_key"`
	// LoginURL 登录接口路径或完整URL
	LoginURL string `json:"login_url,omitempty"`
	// LoginCmd 自定义登录脚本命令
	LoginCmd string `json:"login_cmd,omitempty"`
	// TokenJSONPath 登录响应JSON中提取Token的点分路径
	TokenJSONPath string `json:"token_json_path,omitempty"`
	// AuthHeader 鉴权HTTP请求头名称
	AuthHeader string `json:"auth_header"`
	// AuthPrefix 鉴权HTTP请求头前缀
	AuthPrefix string `json:"auth_prefix"`
	// CredentialReady 本地私密凭据或环境变量是否已就绪
	CredentialReady bool `json:"credential_ready"`
	// CredentialDigest12 凭据SHA256前12位指纹（绝不回显明文）
	CredentialDigest12 string `json:"credential_digest12,omitempty"`
	// SessionCached 本地会话文件是否已缓存登录Token
	SessionCached bool `json:"session_cached"`
	// UpdatedAt 最近更新UTC时间戳
	UpdatedAt string `json:"updated_at"`
}

// seedEntityRecord 描述跨会话持久复用的基准测试业务实体
type seedEntityRecord struct {
	// EntityKey 实体逻辑键名（如 order_paid_01）
	EntityKey string `json:"entity_key"`
	// EnvID 所属测试环境标识
	EnvID string `json:"env_id"`
	// EntityKind 实体业务类型（如 order / user / sku）
	EntityKind string `json:"entity_kind"`
	// EntityID 真实业务实体ID
	EntityID string `json:"entity_id"`
	// OwnerActor 归属测试角色ID
	OwnerActor string `json:"owner_actor,omitempty"`
	// SourceSaveID 关联检查点存档ID
	SourceSaveID string `json:"source_save_id,omitempty"`
	// MetadataJSON 附加业务属性JSON字符串
	MetadataJSON string `json:"metadata_json"`
	// UpdatedAt 最近更新UTC时间戳
	UpdatedAt string `json:"updated_at"`
}

// sessionCacheEntry 描述缓存在本地 0600 文件中的登录态Token摘要
type sessionCacheEntry struct {
	// ActorID 角色账号ID
	ActorID string `json:"actor_id"`
	// EnvID 所属测试环境ID
	EnvID string `json:"env_id"`
	// Token 缓存的认证Token（仅存本地 0600 文件）
	Token string `json:"token"`
	// AuthHeader 鉴权请求头名称
	AuthHeader string `json:"auth_header"`
	// AuthPrefix 鉴权请求头前缀
	AuthPrefix string `json:"auth_prefix"`
	// UpdatedAt 缓存写入UTC时间
	UpdatedAt string `json:"updated_at"`
}

// testenvStatusResponse 描述 arc testenv status 的完整强类型状态报告
type testenvStatusResponse struct {
	// RepoRoot 仓库根目录路径
	RepoRoot string `json:"repo_root"`
	// ActiveDB 统一Turso状态库路径
	ActiveDB string `json:"active_db"`
	// Envs 已登记测试环境列表
	Envs []testEnvRecord `json:"envs"`
	// Actors 已登记角色测试账号列表
	Actors []testActorRecord `json:"actors"`
	// Seeds 已登记基准种子数据实体列表
	Seeds []seedEntityRecord `json:"seeds"`
}

// testenvLoginResponse 描述 arc testenv login 的脱敏登录结果
type testenvLoginResponse struct {
	// ActorID 登录角色ID
	ActorID string `json:"actor_id"`
	// EnvID 所属测试环境ID
	EnvID string `json:"env_id"`
	// TokenCached 是否已成功缓存Token到本地 0600 会话文件
	TokenCached bool `json:"token_cached"`
	// TokenDigest12 Token的SHA256前12位指纹
	TokenDigest12 string `json:"token_digest12"`
	// SessionFile 本地会话缓存相对路径
	SessionFile string `json:"session_file"`
}

// sanitizeUpperEnvKey 将角色或实体标识归一化为安全的环境变量大写后缀
// 请求体
// raw 原始标识字符串
// 响应体
// key 仅含大写字母、数字与下划线的环境变量片段
func sanitizeUpperEnvKey(raw string) string {
	// 1. 逐字符映射合法字母数字为大写，其余字符归一为单一下划线
	var b strings.Builder
	prevUnderscore := false
	for _, r := range strings.TrimSpace(raw) {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r - 'a' + 'A')
			prevUnderscore = false
		case (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevUnderscore = false
		default:
			if !prevUnderscore && b.Len() > 0 {
				b.WriteByte('_')
				prevUnderscore = true
			}
		}
	}
	return strings.TrimRight(b.String(), "_")
}

// loadLocalSecretMap 读取本地 0600 JSON 密钥映射文件（不存在时返回空映射）
// 请求体
// path 本地私密JSON文件路径
// 响应体
// secrets 键值对映射
// err 读取或JSON解码错误
func loadLocalSecretMap(path string) (map[string]string, error) {
	// 1. 文件不存在时安全返回空映射
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	// 2. 反序列化为强类型字符串映射
	out := map[string]string{}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return out, nil
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return out, nil
}

// saveLocalSecretMap 以 0600 权限原子落盘本地私密密钥JSON文件
// 请求体
// path 本地私密JSON文件路径
// secrets 键值对映射
// 响应体
// err 目录创建、刷盘或原子替换错误
func saveLocalSecretMap(path string, secrets map[string]string) error {
	// 1. 确保父目录存在且权限受控
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	// 2. 序列化并以独占 0600 临时文件落盘后原子替换
	body, err := json.MarshalIndent(secrets, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	_ = os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, wErr := f.Write(append(body, '\n'))
	if wErr == nil {
		wErr = f.Sync()
	}
	if cErr := f.Close(); wErr == nil {
		wErr = cErr
	}
	if wErr != nil {
		_ = os.Remove(tmp)
		return wErr
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Chmod(path, 0o600)
}

// loadLocalSessionMap 读取本地 0600 登录会话缓存映射
// 请求体
// path 会话缓存JSON路径
// 响应体
// sessions 按 actor_id 索引的会话缓存映射
// err 读取或解析错误
func loadLocalSessionMap(path string) (map[string]sessionCacheEntry, error) {
	// 1. 文件不存在时返回空映射
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]sessionCacheEntry{}, nil
	}
	if err != nil {
		return nil, err
	}
	// 2. 解码强类型会话缓存映射
	out := map[string]sessionCacheEntry{}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return out, nil
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return out, nil
}

// saveLocalSessionMap 以 0600 权限原子保存本地登录会话缓存文件
// 请求体
// path 会话缓存JSON路径
// sessions 按 actor_id 索引的会话缓存映射
// 响应体
// err 写入或原子替换错误
func saveLocalSessionMap(path string, sessions map[string]sessionCacheEntry) error {
	// 1. 确保目录存在并序列化会话缓存
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	body, err := json.MarshalIndent(sessions, "", "  ")
	if err != nil {
		return err
	}
	// 2. 独占 0600 临时文件刷盘后原子替换
	tmp := path + ".tmp"
	_ = os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, wErr := f.Write(append(body, '\n'))
	if wErr == nil {
		wErr = f.Sync()
	}
	if cErr := f.Close(); wErr == nil {
		wErr = cErr
	}
	if wErr != nil {
		_ = os.Remove(tmp)
		return wErr
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Chmod(path, 0o600)
}

// validateTursoBaselineDB 使用Turso驱动校验基线库完整性、用户业务表及必选表非空行数
// 请求体
// dbPath 基线TursoDB绝对路径
// expectUserTables 是否要求至少存在1张业务表
// requireTables 必选且行数必须大于0的业务表名列表
// 响应体
// health 基线库健康检查摘要结构
// err 文件为空、损坏、缺表或必选表零行错误
func validateTursoBaselineDB(dbPath string, expectUserTables bool, requireTables []string) (tursoBaselineHealth, error) {
	// 1. 校验物理文件存在且非0字节空壳
	health := tursoBaselineHealth{TableRows: map[string]int{}}
	st, err := os.Stat(dbPath)
	if err != nil {
		health.Error = err.Error()
		return health, fmt.Errorf("baseline turso db %s: %w", dbPath, err)
	}
	health.Exists = true
	health.Bytes = st.Size()
	if st.Size() == 0 {
		health.Error = "0-byte empty database file"
		return health, fmt.Errorf("baseline turso db %s is 0 bytes (empty file rejected)", dbPath)
	}
	// 2. 通过Turso驱动打开并执行 PRAGMA quick_check 与业务表统计
	db, err := openArcDB(dbPath)
	if err != nil {
		health.Error = err.Error()
		return health, fmt.Errorf("open baseline turso db: %w", err)
	}
	defer func() { _ = closeArcDB(db) }()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var qc string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&qc); err != nil {
		health.Error = err.Error()
		return health, fmt.Errorf("baseline turso quick_check: %w", err)
	}
	health.IntegrityOK = strings.EqualFold(strings.TrimSpace(qc), "ok")
	if !health.IntegrityOK {
		health.Error = "quick_check=" + qc
		return health, fmt.Errorf("baseline turso integrity failed: %s", qc)
	}
	if err := db.QueryRowContext(ctx,
		"SELECT count(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE '__turso_%' AND name NOT IN ('_arc_baseline_meta','_arc_checkpoint_meta')",
	).Scan(&health.UserTables); err != nil {
		health.Error = err.Error()
		return health, fmt.Errorf("count baseline user tables: %w", err)
	}
	if expectUserTables && health.UserTables == 0 {
		health.Error = "no user business tables found"
		return health, fmt.Errorf("baseline turso db %s has 0 business tables (refusing empty schema)", dbPath)
	}
	// 3. 逐表校验必选种子表存在且至少包含1条数据
	for _, tbl := range requireTables {
		name := strings.TrimSpace(tbl)
		if name == "" {
			continue
		}
		if !reSQLSafeIdent.MatchString(name) {
			return health, fmt.Errorf("invalid required table identifier %q", name)
		}
		var rows int
		if err := db.QueryRowContext(ctx, fmt.Sprintf(`SELECT count(*) FROM "%s"`, name)).Scan(&rows); err != nil {
			health.Error = fmt.Sprintf("table %s: %v", name, err)
			return health, fmt.Errorf("required baseline table %q missing or unreadable: %w", name, err)
		}
		health.TableRows[name] = rows
		if rows <= 0 {
			health.Error = fmt.Sprintf("table %s has 0 rows", name)
			return health, fmt.Errorf("required baseline table %q has 0 rows (seed data missing)", name)
		}
	}
	return health, nil
}

// extractJSONStringByPath 从原始JSON字节按点分路径强类型提取字符串值（严禁使用any）
// 请求体
// raw JSON响应原始字节
// dotPath 点分键路径（如 data.token）
// 响应体
// val 提取到的非空字符串值
// ok 是否成功命中字符串值
func extractJSONStringByPath(raw []byte, dotPath string) (string, bool) {
	// 1. 按点号逐层解码为 map[string]json.RawMessage 并定位目标节点
	cur := raw
	for _, seg := range strings.Split(strings.TrimSpace(dotPath), ".") {
		if seg == "" {
			continue
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(cur, &obj); err != nil {
			return "", false
		}
		next, exists := obj[seg]
		if !exists {
			return "", false
		}
		cur = next
	}
	// 2. 解码叶节点为强类型字符串并校验非空
	var s string
	if err := json.Unmarshal(cur, &s); err != nil || strings.TrimSpace(s) == "" {
		return "", false
	}
	return strings.TrimSpace(s), true
}
