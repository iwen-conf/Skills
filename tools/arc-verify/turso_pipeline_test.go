package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestTursoCheckpointRejectsEmptyDBInjectsActorsRedactsSecretsAndPromotesShard 验证TursoDB检查点防空壳、注入已注册账号种子、脱敏日志与分片存档晋升复用
func TestTursoCheckpointRejectsEmptyDBInjectsActorsRedactsSecretsAndPromotesShard(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell test commands use /bin/sh")
	}
	dir := t.TempDir()
	dbPath := filepath.Join(dir, ".arc", "arc.db")
	ledger, err := openStoryLedger(dbPath)
	if err != nil {
		t.Fatalf("openStoryLedger: %v", err)
	}
	defer ledger.Close()

	// 1. 写入测试环境、角色账号元数据、本地0600密码/会话文件及种子业务实体
	const secretPass = "BuyerPass_9988!"
	const cachedTok = "tok_cached_buyer_7766"
	now := nowUTC()
	if _, err := ledger.db.Exec(
		`INSERT INTO arc_test_envs(env_id, kind, base_url, db_engine, db_path, is_default, updated_at) VALUES('default','isolated','http://127.0.0.1:9000','turso','.arc/verify/baseline.turso.db',1,?)`,
		now,
	); err != nil {
		t.Fatalf("insert test env: %v", err)
	}
	if _, err := ledger.db.Exec(
		`INSERT INTO arc_test_actors(actor_id, env_id, role, account, credential_key, auth_header, auth_prefix, updated_at) VALUES('buyer_a','default','buyer','buyer_a@example.com','ARC_CRED_BUYER_A','Authorization','Bearer ',?)`,
		now,
	); err != nil {
		t.Fatalf("insert test actor: %v", err)
	}
	if _, err := ledger.db.Exec(
		`INSERT INTO arc_seed_entities(entity_key, env_id, entity_kind, entity_id, owner_actor, metadata_json, updated_at) VALUES('sku_main','default','sku','SKU-777','buyer_a','{}',?)`,
		now,
	); err != nil {
		t.Fatalf("insert seed entity: %v", err)
	}
	credRaw, _ := json.Marshal(map[string]string{"ARC_CRED_BUYER_A": secretPass})
	if err := os.WriteFile(filepath.Join(dir, verifyCredsLocalRel), credRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	sessRaw, _ := json.Marshal(map[string]verifySessionEntry{
		"buyer_a": {Token: cachedTok, AuthHeader: "Authorization", AuthPrefix: "Bearer "},
	})
	if err := os.WriteFile(filepath.Join(dir, verifySessionsLocalRel), sessRaw, 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. 验证缺失 require_tables 的空壳检查点会被 fail-closed 拦截
	badStory := &Storyline{
		StoryID:     "turso_empty_check",
		FocalEntity: "orders.id",
		WorldFlags:  map[string]string{"order_status": "orders.status"},
		Checkpoints: []Checkpoint{
			{SaveID: "save_empty", Parent: "root", Engine: "turso", RequireTables: []string{"orders"}},
		},
		Routes: []Route{
			{
				RouteID:       "r1",
				LoadSave:      "save_empty",
				RuntimeNS:     "ns_empty",
				Sequence:      []RouteStep{{Step: 1, Choice: "noop", Cmd: "echo ok", ExpectStatus: "OK"}},
				UnlocksEnding: "END_OK",
			},
		},
		RequiredEndings: []string{"END_OK"},
	}
	if _, err := buildCheckpoints(ledger, badStory, dir, "turso", "", ""); err == nil {
		t.Fatal("expected turso checkpoint missing required table to fail")
	}

	// 3. 构造完整种子 TursoDB 故事线：步骤1消费已注册账号密码与种子SKU写入新订单到 shard.db，并打印含密码日志验证自动脱敏
	seedCmd := `python3 -c 'import os, sqlite3; c=sqlite3.connect(os.environ["ARC_CHECKPOINT_DB"]); c.execute("CREATE TABLE IF NOT EXISTS users (account TEXT PRIMARY KEY, role TEXT)"); c.execute("INSERT OR REPLACE INTO users VALUES (?, \"buyer\")", (os.environ["ARC_ACTOR_BUYER_A_ACCOUNT"],)); c.execute("CREATE TABLE IF NOT EXISTS orders (id TEXT PRIMARY KEY, sku TEXT, owner TEXT, status TEXT)"); c.commit(); c.close()'`
	step1Cmd := `python3 -c 'import json, os, sqlite3; c=sqlite3.connect(os.environ["ARC_SHARD_DB"]); assert os.environ["ARC_CURRENT_ACCOUNT"]=="buyer_a@example.com"; assert os.environ["ARC_CURRENT_PASSWORD"]=="BuyerPass_9988!"; assert os.environ["ARC_CURRENT_TOKEN"]=="tok_cached_buyer_7766"; sku=os.environ["ARC_SEED_SKU_MAIN"]; c.execute("INSERT INTO orders VALUES (\"ORD-555\", ?, ?, \"PAID\")", (sku, os.environ["ARC_CURRENT_ACCOUNT"])); c.commit(); c.close(); print("debug leak:", os.environ["ARC_CURRENT_PASSWORD"], os.environ["ARC_CURRENT_TOKEN"]); print("[ARC_STEP_EVIDENCE]" + json.dumps({"step":1,"actual_status":"PAID","actual_probes":{"order_status":"PAID"},"extracted_vars":{"order_id":"ORD-555"}}))'`
	goodStory := &Storyline{
		StoryID:     "turso_order_chain",
		FocalEntity: "orders.id",
		EnvID:       "default",
		Actors:      []string{"buyer_a"},
		WorldFlags:  map[string]string{"order_status": "orders.status"},
		Checkpoints: []Checkpoint{
			{
				SaveID:        "save_01_users",
				Parent:        "root",
				Engine:        "turso",
				SeedCmd:       seedCmd,
				RequireTables: []string{"users"},
			},
		},
		Routes: []Route{
			{
				RouteID:   "route_create_order",
				LoadSave:  "save_01_users",
				RuntimeNS: "ns_create_order",
				Sequence: []RouteStep{
					{
						Step:             1,
						Choice:           "order.create",
						Actor:            "buyer_a",
						ExpectedBehavior: "ALLOW_TRANSITION",
						Cmd:              step1Cmd,
						ExpectStatus:     "PAID",
						ButterflyProbes:  FactMap{"order_status": FactString("PAID")},
					},
				},
				UnlocksEnding: "END_ORDER_PAID",
			},
		},
		RequiredEndings: []string{"END_ORDER_PAID"},
	}
	goodStory.SHA256 = sha256Hex([]byte("turso_order_chain"))

	sum, err := playStory(ledger, goodStory, PlayOptions{RepoRoot: dir})
	if err != nil {
		t.Fatalf("playStory failed: %v", err)
	}
	if sum.Verdict != "PASS" || len(sum.StepTraces) != 1 {
		t.Fatalf("expected PASS with 1 trace, got verdict=%s traces=%d", sum.Verdict, len(sum.StepTraces))
	}
	// 确认持久化轨迹和路由日志中密码与Token均已被脱敏
	if strings.Contains(sum.StepTraces[0].RawOutput, secretPass) || strings.Contains(sum.StepTraces[0].RawOutput, cachedTok) {
		t.Fatalf("step trace leaked raw secret: %s", sum.StepTraces[0].RawOutput)
	}
	if !strings.Contains(sum.StepTraces[0].RawOutput, "<REDACTED>") {
		t.Fatalf("expected <REDACTED> marker in sanitized output, got: %s", sum.StepTraces[0].RawOutput)
	}

	// 4. 将产生 ORD-555 真实订单数据的分片提升为新检查点存档 save_02_paid，并验证克隆后可读回 ORD-555
	promoted, err := promoteShardToCheckpoint(ledger, goodStory, dir, "save_01_users", "ns_create_order", "save_02_paid", []string{"users", "orders"})
	if err != nil {
		t.Fatalf("promoteShardToCheckpoint failed: %v", err)
	}
	if promoted.Engine != "turso" || promoted.SaveID != "save_02_paid" {
		t.Fatalf("unexpected promoted checkpoint: %+v", promoted)
	}
	clonedDB, err := cloneCheckpoint(dir, goodStory.StoryID, "save_02_paid", "ns_refund_followup", "turso", "")
	if err != nil {
		t.Fatalf("clone promoted checkpoint: %v", err)
	}
	if err := verifyTursoCheckpointDB(clonedDB, true, []string{"users", "orders"}); err != nil {
		t.Fatalf("verify promoted shard clone failed: %v", err)
	}
}

// TestMultiModuleGoAndArchiveFilterPlanAndRunCleanly 验证无根go.mod多子模块Go仓、归档过滤、Kani自污染消除与单语言夹具隔离
func TestMultiModuleGoAndArchiveFilterPlanAndRunCleanly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell subshell commands require POSIX sh")
	}
	repo := t.TempDir()
	// 1. 构造嵌套双 Go 模块 + Python 测试 + 归档脏文件 + Go 含 #[kani::proof] 字符串与 Linearizability 关键字
	modA := filepath.Join(repo, "tools", "moda")
	modB := filepath.Join(repo, "tools", "modb")
	archiveDir := filepath.Join(repo, "docs", "archive", "old")
	pyTests := filepath.Join(repo, "tests")
	for _, d := range []string{modA, modB, archiveDir, pyTests} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(modA, "go.mod"), []byte("module example.com/moda\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modA, "a.go"), []byte("package moda\n\nfunc Marker() string {\n\treturn \"#[kani::proof]\"\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modA, "a_test.go"), []byte("package moda\n\nimport \"testing\"\n\nfunc TestLinearizabilityMarker(t *testing.T) {\n\tif Marker() == \"\" {\n\t\tt.Fatal(\"empty\")\n\t}\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modB, "go.mod"), []byte("module example.com/modb\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modB, "b.go"), []byte("package modb\n\nfunc Sum(x, y int) int {\n\treturn x + y\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modB, "b_test.go"), []byte("package modb\n\nimport \"testing\"\n\nfunc TestSum(t *testing.T) {\n\tif Sum(2, 3) != 5 {\n\t\tt.Fatal(\"bad sum\")\n\t}\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(archiveDir, "legacy.sql"), []byte("CREATE TABLE archived_dead (id INT);\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pyproject.toml"), []byte("[tool.pytest.ini_options]\ntestpaths = [\"tests\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pyTests, "test_ok.py"), []byte("def test_basic():\n    assert 1 + 1 == 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 2. 验证规划画像排除 docs/archive、不把 Go 字符串误报成 has_formal_harness、正确识别双 Go 模块
	plan, err := buildCodeVerifyPlan(repo, CodePlanOptions{
		Profile:    ProfileStandard,
		ProbeTools: true,
	})
	if err != nil {
		t.Fatalf("buildCodeVerifyPlan: %v", err)
	}
	if len(plan.Profile.GoModuleDirs) != 2 || plan.Profile.GoModuleDirs[0] != "tools/moda" || plan.Profile.GoModuleDirs[1] != "tools/modb" {
		t.Fatalf("expected 2 nested GoModuleDirs, got %+v", plan.Profile.GoModuleDirs)
	}
	for _, sig := range plan.Profile.RiskSignals {
		if strings.Contains(sig.File, "docs/archive/") {
			t.Fatalf("archived file leaked into risk signals: %+v", sig)
		}
		if sig.Signal == "has_formal_harness" {
			t.Fatalf("Go string literal falsely triggered has_formal_harness: %+v", sig)
		}
	}
	for _, tech := range plan.Techniques {
		if tech.TechniqueID == "unit" {
			if !strings.Contains(tech.Command, "cd 'tools/moda'") || !strings.Contains(tech.Command, "cd 'tools/modb'") {
				t.Fatalf("expected multi-module Go unit command, got %q", tech.Command)
			}
		}
		if tech.TechniqueID == "trace_linearizability" && strings.Contains(tech.Command, "pytest -k linearizab") {
			t.Fatalf("python without linearizability harness should not be concatenated into command: %q", tech.Command)
		}
	}

	// 3. 在多子模块 Go + Python 仓库实际运行 unit + static_analysis + test_quality_gate 均应 PASS
	ledger, err := openStoryLedger(filepath.Join(repo, ".arc", "arc.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()
	summary, err := runCodeVerifyPlan(ledger, plan, CodeRunOptions{
		RepoRoot:   repo,
		Techniques: []string{"unit", "static_analysis", "test_quality_gate"},
	})
	if err != nil {
		t.Fatalf("runCodeVerifyPlan: %v", err)
	}
	if summary.Run.Verdict != "PASS" {
		t.Fatalf("expected PASS on multi-module Go+Python run, got %+v results=%+v", summary.Run, summary.Results)
	}
}
