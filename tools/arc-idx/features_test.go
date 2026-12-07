package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSkeletonExtractsGoAndSQLWithoutBodies(t *testing.T) {
	dir := t.TempDir()
	goSrc := `package wallet

type Canceller interface {
	Precheck(userID int64) error
}

type WalletService struct {
	repo string
}

func (s *WalletService) FreezeBalance(userID int64) error {
	secretBody := "must not appear in skeleton"
	_ = secretBody
	return nil
}

func hiddenHelper() {}
`
	sqlSrc := `CREATE TABLE wallet_accounts (
	id BIGINT PRIMARY KEY,
	user_id BIGINT NOT NULL REFERENCES users(id),
	available_cents BIGINT NOT NULL DEFAULT 0,
	frozen_cents BIGINT NOT NULL DEFAULT 0
);
`
	goPath := filepath.Join(dir, "wallet.go")
	sqlPath := filepath.Join(dir, "001_wallet.sql")
	if err := os.WriteFile(goPath, []byte(goSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sqlPath, []byte(sqlSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	syms, err := extractSkeleton(goPath, false)
	if err != nil {
		t.Fatalf("extract Go skeleton: %v", err)
	}
	if len(syms) != 3 {
		t.Fatalf("expected 3 exported Go symbols (interface, struct, method), got %d: %+v", len(syms), syms)
	}
	for _, s := range syms {
		if strings.Contains(s.Signature, "secretBody") {
			t.Fatalf("skeleton leaked function body: %+v", s)
		}
		if s.Name == "hiddenHelper" {
			t.Fatalf("unexported symbol leaked when includeAll=false")
		}
	}

	sqlSyms, err := extractSkeleton(sqlPath, false)
	if err != nil || len(sqlSyms) != 1 || sqlSyms[0].Name != "wallet_accounts" {
		t.Fatalf("unexpected SQL skeleton: %+v err=%v", sqlSyms, err)
	}
}

func TestImpactScansCrossLayerEcommerceCouplings(t *testing.T) {
	dir := t.TempDir()
	mustWrite := func(rel, content string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("db/migrations/001_init.sql", `
CREATE TABLE users (
	id BIGINT PRIMARY KEY,
	status TEXT NOT NULL
);
CREATE TABLE wallet_accounts (
	id BIGINT PRIMARY KEY,
	user_id BIGINT NOT NULL REFERENCES users(id),
	available_cents BIGINT NOT NULL,
	frozen_cents BIGINT NOT NULL
);
CREATE TABLE fulfillment_orders (
	id BIGINT PRIMARY KEY,
	user_id BIGINT NOT NULL REFERENCES users(id),
	delivery_status TEXT NOT NULL
);
`)
	mustWrite("internal/settlement/model.go", `package settlement
type SettlementOrder struct {
	ID           int64
	UserID       int64  `+"`gorm:\"column:user_id\"`"+`
	PendingCents int64  `+"`db:\"pending_cents\"`"+`
	Status       string `+"`db:\"status\"`"+`
}
func Notify(bus Bus, userID int64) {
	bus.Publish("user.settlement.callback", userID)
}
`)
	mustWrite("internal/account/router.go", `package account
func Register(r Router) {
	r.POST("/api/v1/users/cancel", HandleCancel)
}
`)
	mustWrite("docs/notes.md", "user_id mentioned in docs should be excluded when prodOnly=true")

	repo, err := findRepo(dir)
	if err != nil {
		t.Fatal(err)
	}
	report, err := scanImpact(repo, "users.id", true)
	if err != nil {
		t.Fatalf("scanImpact failed: %v", err)
	}
	if len(report.SQLTables) < 3 {
		t.Fatalf("expected >=3 SQL tables (users, wallet_accounts, fulfillment_orders), got %+v", report.SQLTables)
	}
	if len(report.ORMModels) != 1 || report.ORMModels[0].Model != "SettlementOrder" {
		t.Fatalf("expected SettlementOrder ORM model, got %+v", report.ORMModels)
	}
	if len(report.Routes) != 1 {
		t.Fatalf("expected 1 route hit, got %+v", report.Routes)
	}
	if len(report.AsyncTopics) != 1 || report.AsyncTopics[0].Topic != "user.settlement.callback" {
		t.Fatalf("expected async topic user.settlement.callback, got %+v", report.AsyncTopics)
	}
	if len(report.WorldFlagHints) < 4 {
		t.Fatalf("expected >=4 world_flag_hints, got %+v", report.WorldFlagHints)
	}
	for _, ref := range report.ProdReferences {
		if ref.File == "docs/notes.md" {
			t.Fatalf("prodOnly=true leaked doc file into ProdReferences")
		}
	}
}

func TestSearchAuthorityRankingPrefersProdOverDocs(t *testing.T) {
	res := &searchResult{
		Files: []fileResult{
			{Path: "docs/cancel.md", Score: 10, Matches: []lineMatch{{Line: 1, Text: "cancel"}}},
			{Path: "internal/account/cancel_test.go", Score: 10, Matches: []lineMatch{{Line: 1, Text: "cancel"}}},
			{Path: "internal/account/cancel.go", Score: 10, Matches: []lineMatch{{Line: 1, Text: "cancel"}}},
			{Path: "db/migrations/004_cancel.sql", Score: 10, Matches: []lineMatch{{Line: 1, Text: "cancel"}}},
		},
	}
	rankAndFilterSearch(res, false, 10)
	if res.Files[0].Path != "internal/account/cancel.go" {
		t.Fatalf("expected prod file first, got %s", res.Files[0].Path)
	}
	if res.Files[1].Path != "db/migrations/004_cancel.sql" {
		t.Fatalf("expected contract file second, got %s", res.Files[1].Path)
	}
	if res.Files[len(res.Files)-1].Path != "docs/cancel.md" {
		t.Fatalf("expected doc file last, got %s", res.Files[len(res.Files)-1].Path)
	}

	rankAndFilterSearch(res, true, 10)
	if len(res.Files) != 2 {
		t.Fatalf("prodOnly should drop test and doc files, got %+v", res.Files)
	}
}

func TestDiffManifestDetectsChangesAndRemovals(t *testing.T) {
	prev := map[string]string{"a.go": "git:1", "b.go": "git:2", "c.go": "git:3"}
	curr := map[string]string{"a.go": "git:1", "b.go": "git:9", "d.go": "git:4"}
	changed, removed := diffManifest(prev, curr)
	if len(changed) != 2 || changed[0] != "b.go" || changed[1] != "d.go" {
		t.Fatalf("unexpected changed: %v", changed)
	}
	if len(removed) != 1 || removed[0] != "c.go" {
		t.Fatalf("unexpected removed: %v", removed)
	}
}

// TestFindRepoWorktreeFileIsolatedCacheAndWatchTTL 验证worktree .git文件识别、哈希隔离缓存目录与纯分钟TTL解析
func TestFindRepoWorktreeFileIsolatedCacheAndWatchTTL(t *testing.T) {
	base := t.TempDir()
	wtA := filepath.Join(base, "a", "service")
	wtB := filepath.Join(base, "b", "service")
	subA := filepath.Join(wtA, "internal", "pkg")
	if err := os.MkdirAll(subA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wtB, 0o755); err != nil {
		t.Fatal(err)
	}
	// Simulate git worktree .git regular files.
	if err := os.WriteFile(filepath.Join(wtA, ".git"), []byte("gitdir: /tmp/main/.git/worktrees/a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtB, ".git"), []byte("gitdir: /tmp/main/.git/worktrees/b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	repoA, err := findRepo(subA)
	if err != nil {
		t.Fatal(err)
	}
	repoB, err := findRepo(wtB)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(repoA.Root, filepath.Join("a", "service")) {
		t.Fatalf("expected worktree root a/service from subdirectory, got %s", repoA.Root)
	}
	if repoA.IndexDir == repoB.IndexDir {
		t.Fatalf("repos with same basename must have distinct IndexDir, got %s", repoA.IndexDir)
	}
	if d, err := parseWatchTTL("15"); err != nil || d != 15*time.Minute {
		t.Fatalf("parseWatchTTL('15') failed: d=%v err=%v", d, err)
	}
	if d, err := parseWatchTTL("45s"); err != nil || d != 45*time.Second {
		t.Fatalf("parseWatchTTL('45s') failed: d=%v err=%v", d, err)
	}
}

// TestSkeletonScopeChainAndImportsAcrossPolyglotLanguages 验证Go/TSX/Rust/Python/Swift多语言骨架输出Scope > Method作用域链与顶部关键导入并剥离函数体
func TestSkeletonScopeChainAndImportsAcrossPolyglotLanguages(t *testing.T) {
	dir := t.TempDir()
	mustWrite := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// 1. TypeScript TSX: class + public async method + private method + imports
	tsPath := mustWrite("order_service.tsx", `import { db } from "./db";
import type { Order } from "./types";

export class OrderService {
  async refundOrder(id: string): Promise<Order> {
    const secretToken = "never_leak_body";
    return db.refund(id, secretToken);
  }

  private secretHelper(): void {
    return;
  }
}
`)
	tsImports := extractFileImports(tsPath)
	if len(tsImports) != 2 || tsImports[0] != "./db" || tsImports[1] != "./types" {
		t.Fatalf("unexpected TS imports: %v", tsImports)
	}
	tsSyms, err := extractSkeleton(tsPath, false)
	if err != nil {
		t.Fatalf("extract TS skeleton: %v", err)
	}
	foundRefund := false
	for _, s := range tsSyms {
		if strings.Contains(s.Signature, "never_leak_body") {
			t.Fatalf("TS skeleton leaked function body: %+v", s)
		}
		if s.Name == "secretHelper" {
			t.Fatalf("private TS method leaked when includeAll=false: %+v", s)
		}
		if s.Name == "refundOrder" && s.ScopeChain == "OrderService > refundOrder" {
			foundRefund = true
		}
	}
	if !foundRefund {
		t.Fatalf("expected OrderService > refundOrder in TS skeleton, got %+v", tsSyms)
	}
	tsAll, err := extractSkeleton(tsPath, true)
	if err != nil {
		t.Fatalf("extract TS skeleton includeAll: %v", err)
	}
	foundPrivate := false
	for _, s := range tsAll {
		if s.Name == "secretHelper" && s.ScopeChain == "OrderService > secretHelper" {
			foundPrivate = true
		}
	}
	if !foundPrivate {
		t.Fatalf("expected OrderService > secretHelper when includeAll=true, got %+v", tsAll)
	}

	// 2. Rust: use imports + pub struct + impl pub fn + private fn
	rsPath := mustWrite("ledger.rs", `use std::sync::Arc;
use tokio::sync::Mutex;

pub struct Ledger {
    balance: i64,
}

impl Ledger {
    pub fn apply_debit(&mut self, cents: i64) -> bool {
        let internal_secret = cents * 2;
        self.balance -= internal_secret;
        true
    }

    fn internal_check(&self) -> bool {
        self.balance >= 0
    }
}
`)
	rsImports := extractFileImports(rsPath)
	if len(rsImports) != 2 || rsImports[0] != "std::sync::Arc" {
		t.Fatalf("unexpected Rust imports: %v", rsImports)
	}
	rsSyms, err := extractSkeleton(rsPath, false)
	if err != nil {
		t.Fatalf("extract Rust skeleton: %v", err)
	}
	foundDebit := false
	for _, s := range rsSyms {
		if strings.Contains(s.Signature, "internal_secret") {
			t.Fatalf("Rust skeleton leaked function body: %+v", s)
		}
		if s.Name == "internal_check" {
			t.Fatalf("private Rust fn leaked when includeAll=false: %+v", s)
		}
		if s.Name == "apply_debit" && strings.Contains(s.ScopeChain, "Ledger > apply_debit") {
			foundDebit = true
		}
	}
	if !foundDebit {
		t.Fatalf("expected Ledger > apply_debit in Rust skeleton, got %+v", rsSyms)
	}

	// 3. Python: from/import + class + async def method + private _step
	pyPath := mustWrite("worker.py", `from pathlib import Path
import json

class BatchWorker:
    async def process_item(self, item_id: str) -> bool:
        body_marker = "py_secret_body"
        return bool(body_marker and item_id)

    def _private_step(self) -> None:
        pass
`)
	pyImports := extractFileImports(pyPath)
	if len(pyImports) != 2 || pyImports[0] != "pathlib" || pyImports[1] != "json" {
		t.Fatalf("unexpected Python imports: %v", pyImports)
	}
	pySyms, err := extractSkeleton(pyPath, false)
	if err != nil {
		t.Fatalf("extract Python skeleton: %v", err)
	}
	foundPyMethod := false
	for _, s := range pySyms {
		if strings.Contains(s.Signature, "py_secret_body") {
			t.Fatalf("Python skeleton leaked body: %+v", s)
		}
		if s.Name == "_private_step" {
			t.Fatalf("private Python method leaked when includeAll=false: %+v", s)
		}
		if s.Name == "process_item" && s.ScopeChain == "BatchWorker > process_item" {
			foundPyMethod = true
		}
	}
	if !foundPyMethod {
		t.Fatalf("expected BatchWorker > process_item in Python skeleton, got %+v", pySyms)
	}

	// 4. Swift (pure-Go scope-stack fallback): import + public actor + public func
	swiftPath := mustWrite("wallet.swift", `import Foundation

public actor WalletActor {
    public func capture(amount: Int) async throws -> Bool {
        let hiddenBody = amount + 1
        return hiddenBody > 0
    }

    private func auditInternal() {}
}
`)
	swiftImports := extractFileImports(swiftPath)
	if len(swiftImports) != 1 || swiftImports[0] != "Foundation" {
		t.Fatalf("unexpected Swift imports: %v", swiftImports)
	}
	swiftSyms, err := extractSkeleton(swiftPath, false)
	if err != nil {
		t.Fatalf("extract Swift skeleton: %v", err)
	}
	foundSwiftCapture := false
	for _, s := range swiftSyms {
		if strings.Contains(s.Signature, "hiddenBody") {
			t.Fatalf("Swift skeleton leaked body: %+v", s)
		}
		if s.Name == "auditInternal" {
			t.Fatalf("private Swift method leaked when includeAll=false: %+v", s)
		}
		if s.Name == "capture" && s.ScopeChain == "WalletActor > capture" {
			foundSwiftCapture = true
		}
	}
	if !foundSwiftCapture {
		t.Fatalf("expected WalletActor > capture in Swift skeleton, got %+v", swiftSyms)
	}

	// 5. Go: verifies Imports and ScopeChain while preserving receiver Name format
	goPath := mustWrite("wallet.go", `package wallet

import (
	"context"
	"errors"
)

type WalletService struct{}

func (s *WalletService) FreezeBalance(ctx context.Context, userID int64) error {
	return errors.New("body")
}
`)
	goImports := extractFileImports(goPath)
	if len(goImports) != 2 || goImports[0] != "context" || goImports[1] != "errors" {
		t.Fatalf("unexpected Go imports: %v", goImports)
	}
	goSyms, err := extractSkeleton(goPath, false)
	if err != nil {
		t.Fatalf("extract Go skeleton: %v", err)
	}
	foundGoScope := false
	for _, s := range goSyms {
		if s.Name == "*WalletService.FreezeBalance" && s.ScopeChain == "WalletService > FreezeBalance" {
			foundGoScope = true
		}
	}
	if !foundGoScope {
		t.Fatalf("expected WalletService > FreezeBalance in Go skeleton, got %+v", goSyms)
	}
}

// TestPureGoScopedFallbackMatchesMethodsWithoutCtags 验证在无Ctags环境下纯Go作用域栈仍能准确提取TS与Rust的Scope > Method链
func TestPureGoScopedFallbackMatchesMethodsWithoutCtags(t *testing.T) {
	dir := t.TempDir()
	tsPath := filepath.Join(dir, "pay.ts")
	tsCode := `export class PaymentGateway {
  public async charge(cents: number): Promise<boolean> {
    const raw = cents * 100;
    return raw > 0;
  }

  private signRaw(): string {
    return "sig";
  }
}
`
	if err := os.WriteFile(tsPath, []byte(tsCode), 0o644); err != nil {
		t.Fatal(err)
	}
	syms, err := extractScopedFallbackSkeleton(tsPath, false)
	if err != nil {
		t.Fatalf("fallback TS skeleton: %v", err)
	}
	foundCharge := false
	for _, s := range syms {
		if s.Name == "signRaw" {
			t.Fatalf("fallback leaked private TS method: %+v", s)
		}
		if s.Name == "charge" && s.ScopeChain == "PaymentGateway > charge" {
			foundCharge = true
		}
	}
	if !foundCharge {
		t.Fatalf("fallback missed PaymentGateway > charge: %+v", syms)
	}

	rsPath := filepath.Join(dir, "store.rs")
	rsCode := `pub struct Store {}

impl Store {
    pub fn commit(&self) -> bool {
        true
    }
}
`
	if err := os.WriteFile(rsPath, []byte(rsCode), 0o644); err != nil {
		t.Fatal(err)
	}
	rsSyms, err := extractScopedFallbackSkeleton(rsPath, false)
	if err != nil {
		t.Fatalf("fallback Rust skeleton: %v", err)
	}
	foundCommit := false
	for _, s := range rsSyms {
		if s.Name == "commit" && s.ScopeChain == "Store > commit" {
			foundCommit = true
		}
	}
	if !foundCommit {
		t.Fatalf("fallback missed Store > commit: %+v", rsSyms)
	}
}

// TestUsageLogRecordsQueriesRedactsSecretsAndRendersSummary 验证使用日志落盘、凭证脱敏、零命中聚合及清理闭环
func TestUsageLogRecordsQueriesRedactsSecretsAndRendersSummary(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "usage.jsonl")
	t.Setenv("ARC_IDX_USAGE_LOG", logPath)
	t.Setenv("ARC_IDX_NO_USAGE_LOG", "")
	t.Setenv("ARC_IDX_RUN_MAIN", "")
	t.Setenv("ARC_AGENT", "claude")

	// 1. 准备包含单文件与符号的临时仓库并禁用标准输出噪音
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	goFile := filepath.Join(dir, "billing.go")
	goCode := `package billing

type InvoiceService struct{}

func (s *InvoiceService) ChargeOrder(orderID string) error {
	return nil
}
`
	if err := os.WriteFile(goFile, []byte(goCode), 0o644); err != nil {
		t.Fatal(err)
	}

	captureStdout := func(fn func() error) (string, error) {
		origStdout := os.Stdout
		r, w, err := os.Pipe()
		if err != nil {
			return "", err
		}
		os.Stdout = w
		runErr := fn()
		_ = w.Close()
		os.Stdout = origStdout
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		_ = r.Close()
		return buf.String(), runErr
	}

	// 2. 依次运行 skeleton、命中 search、带敏感词的零命中 search，并触发 flushUsageLog
	resetUsageMetrics()
	start := time.Now()
	_, err := captureStdout(func() error {
		return cmdSkeleton([]string{"--repo", dir, "billing.go"})
	})
	if err != nil {
		t.Fatalf("cmdSkeleton failed: %v", err)
	}
	flushUsageLog("skeleton", []string{"billing.go"}, start, nil)

	resetUsageMetrics()
	start = time.Now()
	_, err = captureStdout(func() error {
		return cmdSearch([]string{"--repo", dir, "--no-index", "ChargeOrder"})
	})
	if err != nil {
		t.Fatalf("cmdSearch hit failed: %v", err)
	}
	flushUsageLog("search", []string{"ChargeOrder"}, start, nil)

	resetUsageMetrics()
	start = time.Now()
	_, err = captureStdout(func() error {
		return cmdSearch([]string{"--repo", dir, "--no-index", "sk-secret1234567890abcdef token=supersecret999"})
	})
	if err != nil {
		t.Fatalf("cmdSearch zero-hit failed: %v", err)
	}
	flushUsageLog("search", []string{"sk-secret1234567890abcdef token=supersecret999"}, start, nil)

	// 3. 校验原始 JSONL 脱敏不泄露敏感凭证，且不污染目标仓库目录
	rawBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read usage log: %v", err)
	}
	rawLog := string(rawBytes)
	if strings.Contains(rawLog, "sk-secret1234567890abcdef") || strings.Contains(rawLog, "supersecret999") {
		t.Fatalf("usage log leaked unredacted secret: %s", rawLog)
	}
	if !strings.Contains(rawLog, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] marker in usage log: %s", rawLog)
	}

	// 4. 校验 arc idx usage --format json 与 --format ai-md 聚合统计准确性
	jsonOut, err := captureStdout(func() error {
		return cmdUsage([]string{"--days", "7", "--format", "json"})
	})
	if err != nil {
		t.Fatalf("cmdUsage json failed: %v", err)
	}
	var report usageReportResponse
	if err := json.Unmarshal([]byte(jsonOut), &report); err != nil {
		t.Fatalf("unmarshal usageReportResponse: %v\nraw=%s", err, jsonOut)
	}
	if report.TotalCalls != 3 {
		t.Fatalf("expected 3 total calls, got %d (%+v)", report.TotalCalls, report)
	}
	if report.ZeroHitCalls != 1 {
		t.Fatalf("expected 1 zero-hit call, got %d", report.ZeroHitCalls)
	}
	if report.ByAgent["claude"] != 3 {
		t.Fatalf("expected 3 claude calls, got %+v", report.ByAgent)
	}
	if len(report.TopZeroHits) == 0 || !strings.Contains(report.TopZeroHits[0].Query, "[REDACTED]") {
		t.Fatalf("expected redacted zero-hit query in TopZeroHits, got %+v", report.TopZeroHits)
	}

	mdOut, err := captureStdout(func() error {
		return cmdUsage([]string{"--days", "7", "--zero-hits", "--tail", "5"})
	})
	if err != nil {
		t.Fatalf("cmdUsage ai-md failed: %v", err)
	}
	if !strings.Contains(mdOut, "## arc idx usage") || !strings.Contains(mdOut, "skeleton") || !strings.Contains(mdOut, "Top Zero-Hit") {
		t.Fatalf("unexpected usage markdown output:\n%s", mdOut)
	}

	// 5. 校验 --clear 能够安全清空日志
	if _, err := captureStdout(func() error {
		return cmdUsage([]string{"--clear"})
	}); err != nil {
		t.Fatalf("cmdUsage --clear failed: %v", err)
	}
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatalf("expected usage log to be removed after --clear, err=%v", err)
	}
}

// TestManifestSchemaUpgradeMarksLegacyIndexStale 验证旧版v1索引清单触发doctor过期标记并由index自动升级至v2
func TestManifestSchemaUpgradeMarksLegacyIndexStale(t *testing.T) {
	dir := t.TempDir()
	cacheDir := t.TempDir()
	t.Setenv("ARC_IDX_CACHE_DIR", cacheDir)
	t.Setenv("ARC_IDX_NO_USAGE_LOG", "1")

	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package demo\n\nfunc Hello() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. 首次建立索引并确认清单版本为 currentManifestVersion (v2)
	if err := cmdIndex([]string{"--repo", dir, "--quiet"}); err != nil {
		t.Fatalf("initial cmdIndex failed: %v", err)
	}
	repo, err := findRepo(dir)
	if err != nil {
		t.Fatalf("findRepo: %v", err)
	}
	m := loadManifest(repo)
	if m == nil || m.Version != currentManifestVersion {
		t.Fatalf("expected manifest version %d, got %+v", currentManifestVersion, m)
	}

	// 2. 模拟历史 v1 清单并确认 loadManifest 返回 nil 且 doctor 报 index_stale=true
	if err := os.WriteFile(manifestFilePath(repo), []byte(`{"version":1,"files":{"a.go":"legacy"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := loadManifest(repo); got != nil {
		t.Fatalf("expected legacy v1 manifest to be invalidated, got %+v", got)
	}

	origStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	docErr := cmdDoctor([]string{"--repo", dir, "--format", "json"})
	_ = w.Close()
	os.Stdout = origStdout
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	_ = r.Close()
	if docErr != nil {
		t.Fatalf("cmdDoctor failed: %v", docErr)
	}
	var rep doctorReport
	if err := json.Unmarshal(buf.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal doctorReport: %v\nraw=%s", err, buf.String())
	}
	if !rep.IndexStale {
		t.Fatalf("expected doctor to mark legacy v1 manifest as index_stale=true, got %+v", rep)
	}

	// 3. 不带 --force 再次执行 cmdIndex 应自动升级清单至 v2
	if err := cmdIndex([]string{"--repo", dir, "--quiet"}); err != nil {
		t.Fatalf("upgrade cmdIndex failed: %v", err)
	}
	upgraded := loadManifest(repo)
	if upgraded == nil || upgraded.Version != currentManifestVersion {
		t.Fatalf("expected upgraded manifest version %d, got %+v", currentManifestVersion, upgraded)
	}
}
