package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// captureStdout 捕获函数执行期间写入标准输出的全部字节流
// 请求体
// t 测试句柄
// fn 待执行目标闭包
// 响应体
// output 捕获到的标准输出文本
// err 目标闭包返回错误
func captureStdout(t *testing.T, fn func() error) (string, error) {
	// 1. 临时替换 os.Stdout 为管道并在函数结束后恢复
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	runErr := fn()
	_ = w.Close()
	os.Stdout = orig
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	_ = r.Close()
	return buf.String(), runErr
}

// TestTestenvInitRejectsEmptyDBAndValidatesSeededTursoWithoutGitPollution 验证基线TursoDB拒绝空壳并通过真实种子表与零Git污染校验
func TestTestenvInitRejectsEmptyDBAndValidatesSeededTursoWithoutGitPollution(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell seed command uses /bin/sh")
	}
	root := testRepoRoot(t)
	if out, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v (%s)", err, out)
	}
	// 1. 预置 0 字节损坏基线文件，无 seed_cmd 时必须 fail-closed 拒绝
	emptyDB := filepath.Join(root, ".arc", "verify", "empty.turso.db")
	if err := os.MkdirAll(filepath.Dir(emptyDB), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(emptyDB, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := testenvCommand([]string{"init", "--repo", root, "--db-path", ".arc/verify/empty.turso.db"}); err == nil {
		t.Fatal("expected 0-byte baseline db to be rejected")
	}

	// 2. 用真实种子脚本写入 accounts 表并校验 --require-table accounts 通过
	seedCmd := `python3 -c 'import os, sqlite3; c=sqlite3.connect(os.environ["ARC_TEST_DB_PATH"]); c.execute("CREATE TABLE IF NOT EXISTS accounts (id TEXT PRIMARY KEY, email TEXT)"); c.execute("INSERT OR REPLACE INTO accounts VALUES (\"A1\", \"buyer@example.com\")"); c.commit(); c.close()'`
	out, err := captureStdout(t, func() error {
		return testenvCommand([]string{
			"init", "--repo", root,
			"--env", "default",
			"--kind", "isolated",
			"--url", "http://127.0.0.1:18080",
			"--db-engine", "turso",
			"--db-path", ".arc/verify/baseline.turso.db",
			"--seed-cmd", seedCmd,
			"--require-table", "accounts",
		})
	})
	if err != nil {
		t.Fatalf("testenv init failed: %v", err)
	}
	var envRec testEnvRecord
	if err := json.Unmarshal([]byte(out), &envRec); err != nil {
		t.Fatalf("decode envRec: %v\nraw=%s", err, out)
	}
	if envRec.DBEngine != "turso" || envRec.DBHealth == nil || !envRec.DBHealth.IntegrityOK || envRec.DBHealth.TableRows["accounts"] != 1 {
		t.Fatalf("unexpected testenv init record: %+v", envRec)
	}

	// 3. 要求不存在或零行表时必须拒绝
	if err := testenvCommand([]string{
		"init", "--repo", root,
		"--db-path", ".arc/verify/baseline.turso.db",
		"--require-table", "missing_orders",
	}); err == nil {
		t.Fatal("expected missing required table to fail")
	}

	// 4. .arc/ 初始化产物不得污染 git status
	gitStatusOut, err := exec.Command("git", "-C", root, "status", "--porcelain").CombinedOutput()
	if err != nil {
		t.Fatalf("git status: %v", err)
	}
	if strings.TrimSpace(string(gitStatusOut)) != "" {
		t.Fatalf("expected clean git status after arc.db & testenv init, got:\n%s", string(gitStatusOut))
	}
}

// TestTestenvActorSecretIsolationLoginAndExecEnvPropagation 验证测试账号密码仅存0600本地文件、实打登录并注入子命令环境变量
func TestTestenvActorSecretIsolationLoginAndExecEnvPropagation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions & sh exec")
	}
	const secretPass = "SuperSecret_Pass_2026!"
	const issuedToken = "tok_live_real_session_8899"

	// 1. 启动真实本地 HTTP 登录靶机验证账号密码登录与 Token 提取
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body loginRequestPayload
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if body.Account != "buyer01@example.com" || body.Password != secretPass {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"token":"` + issuedToken + `"}}`))
	}))
	defer srv.Close()

	root := testRepoRoot(t)
	if _, err := captureStdout(t, func() error {
		return testenvCommand([]string{"init", "--repo", root, "--url", srv.URL, "--db-engine", "none"})
	}); err != nil {
		t.Fatalf("testenv init: %v", err)
	}

	// 2. 注册测试账号密码，核实标准输出与 .arc/arc.db 零明文泄露且本地凭据文件权限为 0600
	actorOut, err := captureStdout(t, func() error {
		return testenvCommand([]string{
			"actor", "set", "--repo", root,
			"--id", "buyer_a",
			"--role", "buyer",
			"--account", "buyer01@example.com",
			"--password", secretPass,
			"--login-url", "/api/login",
			"--token-path", "data.token",
		})
	})
	if err != nil {
		t.Fatalf("actor set: %v", err)
	}
	if strings.Contains(actorOut, secretPass) {
		t.Fatalf("actor set stdout leaked plaintext password: %s", actorOut)
	}
	credFile := filepath.Join(root, credentialsLocalRelPath)
	st, err := os.Stat(credFile)
	if err != nil {
		t.Fatalf("stat credentials file: %v", err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions on credentials file, got %o", st.Mode().Perm())
	}
	rawDB, err := os.ReadFile(statePath(root))
	if err != nil {
		t.Fatalf("read arc.db: %v", err)
	}
	if bytes.Contains(rawDB, []byte(secretPass)) {
		t.Fatal("plaintext password leaked into .arc/arc.db")
	}

	// 3. 登记基准业务实体并执行真实登录
	if _, err := captureStdout(t, func() error {
		return testenvCommand([]string{
			"seed", "set", "--repo", root,
			"--key", "order_paid",
			"--kind", "order",
			"--entity-id", "ORD-9001",
			"--owner", "buyer_a",
			"--meta", `{"amount_cents":3200}`,
		})
	}); err != nil {
		t.Fatalf("seed set: %v", err)
	}
	loginOut, err := captureStdout(t, func() error {
		return testenvCommand([]string{"login", "--repo", root, "--actor", "buyer_a"})
	})
	if err != nil {
		t.Fatalf("testenv login: %v", err)
	}
	if strings.Contains(loginOut, issuedToken) {
		t.Fatalf("login output leaked raw token: %s", loginOut)
	}

	// 4. 验证 testenv exec 准确向子命令注入账号、密码、Token 与种子实体变量
	probeFile := filepath.Join(root, "exec_probe.txt")
	if err := testenvCommand([]string{
		"exec", "--repo", root, "--actor", "buyer_a", "--",
		"sh", "-c", `printf '%s|%s|%s|%s|%s' "$ARC_TEST_BASE_URL" "$ARC_CURRENT_ACCOUNT" "$ARC_CURRENT_PASSWORD" "$ARC_CURRENT_TOKEN" "$ARC_SEED_ORDER_PAID" > "$1"`,
		"sh", probeFile,
	}); err != nil {
		t.Fatalf("testenv exec: %v", err)
	}
	probeBytes, err := os.ReadFile(probeFile)
	if err != nil {
		t.Fatal(err)
	}
	wantProbe := srv.URL + "|buyer01@example.com|" + secretPass + "|" + issuedToken + "|ORD-9001"
	if string(probeBytes) != wantProbe {
		t.Fatalf("exec env mismatch: got %q want %q", string(probeBytes), wantProbe)
	}

	// 5. 验证 testenv status 汇总全部环境、账号就绪与种子实体
	statusOut, err := captureStdout(t, func() error {
		return testenvCommand([]string{"status", "--repo", root})
	})
	if err != nil {
		t.Fatalf("testenv status: %v", err)
	}
	var statusResp testenvStatusResponse
	if err := json.Unmarshal([]byte(statusOut), &statusResp); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if len(statusResp.Envs) != 1 || len(statusResp.Actors) != 1 || !statusResp.Actors[0].CredentialReady || !statusResp.Actors[0].SessionCached || len(statusResp.Seeds) != 1 {
		t.Fatalf("unexpected testenv status: %+v", statusResp)
	}
}

// TestDBInitIdempotentAfterPreCreatedTursoDB 验证arc verify先创建.arc/arc.db后arc db init幂等激活而不死锁
func TestDBInitIdempotentAfterPreCreatedTursoDB(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stub uses /bin/sh")
	}
	root := testRepoRoot(t)
	if err := os.MkdirAll(filepath.Join(root, ".arc"), 0o700); err != nil {
		t.Fatal(err)
	}
	// 1. 模拟 arc-verify 先打开并初始化 .arc/arc.db（无 .arc/arc.json）
	preDB, err := openArcDB(statePath(root))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := preDB.Exec("CREATE TABLE IF NOT EXISTS graphs (id TEXT PRIMARY KEY, raw_json TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL DEFAULT '')"); err != nil {
		t.Fatal(err)
	}
	if err := closeArcDB(preDB); err != nil {
		t.Fatal(err)
	}

	// 2. 提供 stub arc-verify 后端，确认两次 arc db init 均幂等成功并激活 manifest
	bin := t.TempDir()
	sh := filepath.Join(bin, "arc-verify")
	if err := os.WriteFile(sh, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	if _, err := captureStdout(t, func() error {
		return dbCommand([]string{"init", "--repo", root})
	}); err != nil {
		t.Fatalf("first db init over pre-created arc.db failed: %v", err)
	}
	if _, err := captureStdout(t, func() error {
		return dbCommand([]string{"init", "--repo", root})
	}); err != nil {
		t.Fatalf("idempotent second db init failed: %v", err)
	}
	m, err := readManifest(root)
	if err != nil || m == nil || !m.Active {
		t.Fatalf("expected active manifest, got m=%+v err=%v", m, err)
	}
}

// TestTestenvActorExplicitEmptyRole 验证显式空角色可以往返登记，遗漏角色仍拒绝且管理员不变。
func TestTestenvActorExplicitEmptyRole(t *testing.T) {
	root := testRepoRoot(t)
	if _, err := captureStdout(t, func() error {
		return testenvCommand([]string{"init", "--repo", root, "--db-engine", "none"})
	}); !errors.Is(err, nil) {
		t.Fatal(err)
	}
	if err := testenvCommand([]string{"actor", "set", "--repo", root, "--id", "omitted", "--account", "existing-account"}); errors.Is(err, nil) {
		t.Fatal("omitted --role must be rejected")
	}
	for _, args := range [][]string{
		{"--id", "admin", "--role", "admin", "--account", "existing-admin"},
		{"--id", "denied", "--role", "", "--account", "existing-denied"},
	} {
		out, err := captureStdout(t, func() error {
			return testenvCommand(append([]string{"actor", "set", "--repo", root}, args...))
		})
		if !errors.Is(err, nil) {
			t.Fatalf("actor registration failed: %v", err)
		}
		var actor testActorRecord
		if err := json.Unmarshal([]byte(out), &actor); !errors.Is(err, nil) {
			t.Fatal(err)
		}
		if actor.ActorID == "denied" && actor.Role != "" {
			t.Fatalf("empty role changed to %q", actor.Role)
		}
	}
	statusOut, err := captureStdout(t, func() error {
		return testenvCommand([]string{"status", "--repo", root})
	})
	if !errors.Is(err, nil) {
		t.Fatal(err)
	}
	var status testenvStatusResponse
	if err := json.Unmarshal([]byte(statusOut), &status); !errors.Is(err, nil) {
		t.Fatal(err)
	}
	if len(status.Actors) != 2 {
		t.Fatalf("expected only explicitly registered actors, got %+v", status.Actors)
	}
	for _, actor := range status.Actors {
		switch actor.ActorID {
		case "admin":
			if actor.Role != "admin" || actor.Account != "existing-admin" {
				t.Fatalf("administrator metadata changed: %+v", actor)
			}
		case "denied":
			if actor.Role != "" || actor.Account != "existing-denied" {
				t.Fatalf("denied principal metadata changed: %+v", actor)
			}
		default:
			t.Fatalf("unexpected actor: %+v", actor)
		}
	}
}
