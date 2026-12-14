package main

import (
	"bytes"
	"encoding/json"
	"go/parser"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// captureTestStdout 捕获目标函数向标准输出打印的全部文本
func captureTestStdout(t *testing.T, fn func()) string {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = w
	done := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		done <- buf.String()
	}()
	fn()
	_ = w.Close()
	os.Stdout = orig
	out := <-done
	_ = r.Close()
	return out
}

// runGitInDir 在临时仓库中执行 git 子命令并校验退出码
func runGitInDir(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=ArcTest",
		"GIT_AUTHOR_EMAIL=arc-test@example.com",
		"GIT_COMMITTER_NAME=ArcTest",
		"GIT_COMMITTER_EMAIL=arc-test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}

// repoSkillsScriptsDir 返回当前仓库中 skills/arc-plan/scripts 的绝对路径
func repoSkillsScriptsDir(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", "skills", "arc-plan", "scripts"))
}

// copyScriptFile 将源脚本文件复制到临时测试仓库中以保证测试使用工作区最新脚本
func copyScriptFile(t *testing.T, src, dst string) {
	t.Helper()
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read %s: %v", src, err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(dst), err)
	}
	if err := os.WriteFile(dst, raw, 0o644); err != nil {
		t.Fatalf("write %s: %v", dst, err)
	}
}

// TestPolyglotPythonMultiDecoratorAndTSPrismaTxEscape 验证Python多层跨行装饰器路由回溯与TS Prisma事务内全局客户端逃逸检测
func TestPolyglotPythonMultiDecoratorAndTSPrismaTxEscape(t *testing.T) {
	repo := t.TempDir()
	pyFile := filepath.Join(repo, "app", "routes.py")
	if err := os.MkdirAll(filepath.Dir(pyFile), 0o755); err != nil {
		t.Fatal(err)
	}
	pySrc := `from fastapi import APIRouter

router = APIRouter()

@router.post(
    "/orders/{id}/pay",
    status_code=200,
)
@require_auth
@audit_log("pay")
async def pay_order(id: str, session):
    with session.begin():
        session.execute("UPDATE orders SET status = 'paid' WHERE id = :id AND status = 'pending'")
        return {"ok": True}
`
	if err := os.WriteFile(pyFile, []byte(pySrc), 0o644); err != nil {
		t.Fatal(err)
	}

	tsFile := filepath.Join(repo, "src", "order_service.ts")
	if err := os.MkdirAll(filepath.Dir(tsFile), 0o755); err != nil {
		t.Fatal(err)
	}
	tsSrc := `import { router } from "./http";

export async function settleOrder(id: string) {
  await this.prisma.$transaction(async (tx) => {
    await tx.orders.update({ where: { id }, data: { status: "paid" } });
    await this.prisma.audit_logs.create({ data: { orderId: id } });
  });
}

router.post("/ts/orders/settle", settleOrder);
`
	if err := os.WriteFile(tsFile, []byte(tsSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	manifest, err := scanAPIClosure(APIClosureScanOptions{
		RepoRoot: repo,
		Domain:   "polyglot",
		AllAPIs:  true,
	})
	if err != nil {
		t.Fatalf("scanAPIClosure: %v", err)
	}

	foundPyRoute := false
	for _, e := range manifest.Entries {
		if e.Language == "python" && e.Method == "POST" && e.Route == "/orders/{id}/pay" {
			foundPyRoute = true
			break
		}
	}
	if !foundPyRoute {
		t.Fatalf("expected Python multi-decorator route POST /orders/{id}/pay to be discovered, got entries=%+v", manifest.Entries)
	}

	foundTSEscapeSplit := false
	for _, sp := range manifest.CrossTxSplits {
		if sp.Kind == "CROSS_TX_CALL" && strings.Contains(strings.ToLower(sp.ToTarget), "audit_logs") {
			foundTSEscapeSplit = true
			break
		}
	}
	if !foundTSEscapeSplit {
		t.Fatalf("expected TS $transaction global this.prisma.audit_logs.create to emit CROSS_TX_CALL split, got splits=%+v", manifest.CrossTxSplits)
	}

	for _, ts := range manifest.TxScopes {
		if strings.HasSuffix(ts.File, "order_service.ts") {
			for _, tbl := range ts.TouchedTables {
				if strings.EqualFold(tbl, "audit_logs") {
					t.Fatalf("escaped audit_logs write must NOT be merged into TS TxScope touched_tables=%v", ts.TouchedTables)
				}
			}
		}
	}
}

// TestTaskProofFormalRejectsClosureGateFailureAndHonorsClosureGateKind 验证task-proof在主规格PASS但#closure-gate FAIL时拒签，并正确区分closure_gate账本类型
func TestTaskProofFormalRejectsClosureGateFailureAndHonorsClosureGateKind(t *testing.T) {
	repo := t.TempDir()
	runGitInDir(t, repo, "init", "-q")
	specDir := filepath.Join(repo, "docs", "01-系统设计")
	if err := os.MkdirAll(specDir, 0o755); err != nil {
		t.Fatal(err)
	}
	specRel := "docs/01-系统设计/order.closure.yaml"
	specAbs := filepath.Join(repo, specRel)
	if err := os.WriteFile(specAbs, []byte("meta: { name: order, version: 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitInDir(t, repo, "add", ".")
	runGitInDir(t, repo, "commit", "-q", "-m", "init")

	dbPath := filepath.Join(repo, ".arc", "arc.db")
	ledger, err := openStoryLedger(dbPath)
	if err != nil {
		t.Fatalf("openStoryLedger: %v", err)
	}
	defer func() { _ = ledger.Close() }()

	head := currentGitHead(repo)
	tree := sourceWorktreeDigestExcluding(repo, dbPath)

	// 1. 写入主规格 PASS 但配对 #closure-gate FAIL 的 FormalCheckReport，验证单规格义务拒签
	mixedRep := &FormalCheckReport{
		RunID:            "FR-MIXED-01",
		RepoRoot:         repo,
		Scope:            "single_spec",
		SpecsFound:       1,
		ProofsVerified:   1,
		ProofsFailed:     1,
		Verdict:          string(VerdictFail),
		SourceCommit:     head,
		SourceTreeSHA256: tree,
		CreatedAt:        nowUTC(),
		Results: []FormalSpecResult{
			{
				SpecPath:       specRel,
				SpecSHA256:     sha256Hex([]byte("spec")),
				Kind:           "closure",
				Engine:         "check_closure",
				Verdict:        string(VerdictPass),
				StatesExplored: 12,
			},
			{
				SpecPath:      specRel + "#closure-gate",
				SpecSHA256:    sha256Hex([]byte("manifest")),
				Kind:          "closure_gate",
				Engine:        "arc-formal-gate-closure",
				Verdict:       string(VerdictFail),
				FailureReason: "SPECIFICATION_GAP [UNCOVERED_ROLLBACK_BRANCH] TX-01",
			},
		},
	}
	mixedRep.ReceiptSHA256 = computeFormalReportSHA256(mixedRep)
	if err := persistFormalCheckReport(ledger, mixedRep); err != nil {
		t.Fatalf("persistFormalCheckReport: %v", err)
	}

	var code int
	var handled bool
	out := captureTestStdout(t, func() {
		code, handled = tryEmitFormalTaskProof(ledger, "formal", "formal/order.closure.yaml", "")
	})
	if !handled || code == 0 {
		t.Fatalf("expected tryEmitFormalTaskProof to REJECT when #closure-gate is FAIL, got handled=%v code=%d out=%s", handled, code, out)
	}
	if !strings.Contains(out, "#closure-gate") {
		t.Fatalf("expected rejection message to cite #closure-gate, got %s", out)
	}

	// 2. 写入独立的 closure_gate PASS 账本记录，验证其仅满足 #closure-gate 义务且绝不充当主模型证明
	gateRep := &ClosureCompletenessReport{
		RunID:              "CG-PASS-01",
		RepoRoot:           repo,
		ManifestPath:       "docs/01-系统设计/order.api-closure.yaml",
		ManifestSHA256:     sha256Hex([]byte("manifest")),
		SpecPath:           specRel,
		SpecSHA256:         sha256Hex([]byte("spec")),
		SpecKind:           "closure",
		Verdict:            string(VerdictPass),
		TotalObligations:   5,
		CoveredObligations: 5,
		SourceCommit:       head,
		SourceTreeSHA256:   tree,
		CreatedAt:          nowUTC(),
	}
	rawGate, _ := json.Marshal(gateRep)
	gateRep.ReceiptSHA256 = sha256Hex(rawGate)
	if err := persistClosureGateReport(ledger, gateRep); err != nil {
		t.Fatalf("persistClosureGateReport: %v", err)
	}

	outModel := captureTestStdout(t, func() {
		code, handled = tryEmitFormalTaskProof(ledger, "formal", "formal/order.closure.yaml", "")
	})
	if !handled || code == 0 {
		t.Fatalf("standalone closure_gate PASS must NOT satisfy main model proof when latest model run had FAIL #closure-gate, got code=%d out=%s", code, outModel)
	}

	outGate := captureTestStdout(t, func() {
		code, handled = tryEmitFormalTaskProof(ledger, "formal", "formal/order.closure.yaml#closure-gate", "order.closure.yaml#closure-gate")
	})
	if !handled || code != 0 {
		t.Fatalf("expected explicit #closure-gate obligation to PASS against standalone closure_gate receipt, got handled=%v code=%d out=%s", handled, code, outGate)
	}
}

// TestBuildQuintVerifyArgsAndErrorWrapInnerSentinel 验证Quint任意顶层*Inv绑定、TLA+ ConservationInv合成与fmt.Errorf包装内层Err*优先提取
func TestBuildQuintVerifyArgsAndErrorWrapInnerSentinel(t *testing.T) {
	// 1. 验证 Quint buildQuintVerifyArgs 支持 conservationInv 与自定义顶层 *Inv
	qArgs1 := buildQuintVerifyArgs("/tmp/ledger.qnt", "/tmp/out.itf.json", `module ledger {
  var bal: int
  val conservationInv = bal >= 0
}`)
	joined1 := strings.Join(qArgs1, " ")
	if !strings.Contains(joined1, "--invariant=conservationInv") {
		t.Fatalf("expected --invariant=conservationInv, got %s", joined1)
	}

	qArgs2 := buildQuintVerifyArgs("/tmp/custom.qnt", "/tmp/out.itf.json", `module custom {
  var bal: int
  val orderBalanceInv = bal >= 0
}`)
	joined2 := strings.Join(qArgs2, " ")
	if !strings.Contains(joined2, "--invariant=orderBalanceInv") {
		t.Fatalf("expected --invariant=orderBalanceInv, got %s", joined2)
	}

	// 2. 验证 TLA+ resolveOrSynthesizeTLAConfig 识别 ConservationInv
	dir := t.TempDir()
	tlaPath := filepath.Join(dir, "ledger.tla")
	if err := os.WriteFile(tlaPath, []byte("---- MODULE ledger ----\nSpec == TRUE\nConservationInv == TRUE\n====\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgPath, ok := resolveOrSynthesizeTLAConfig(tlaPath, filepath.Join(dir, "art"))
	if !ok {
		t.Fatal("expected resolveOrSynthesizeTLAConfig to synthesize cfg for ConservationInv")
	}
	cfgRaw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfgRaw), "INVARIANT ConservationInv") {
		t.Fatalf("expected INVARIANT ConservationInv in synthesized cfg, got:\n%s", string(cfgRaw))
	}

	// 3. 验证 extractGoErrorLabel 优先提取 fmt.Errorf / errors.Wrap 包装的内层 Err* 哨兵
	expr1, err := parser.ParseExpr(`fmt.Errorf(dynFmt+": %w", ErrInsufficientBalance)`)
	if err != nil {
		t.Fatal(err)
	}
	if got := extractGoErrorLabel(expr1); got != "ErrInsufficientBalance" {
		t.Fatalf("expected ErrInsufficientBalance from fmt.Errorf %%w, got %q", got)
	}
	expr2, err := parser.ParseExpr(`errors.Wrap(domain.ErrOrderLocked, "pay order")`)
	if err != nil {
		t.Fatal(err)
	}
	if got := extractGoErrorLabel(expr2); got != "ErrOrderLocked" {
		t.Fatalf("expected ErrOrderLocked from errors.Wrap, got %q", got)
	}
}

// TestEndToEndAPIClosureFormalPipeline 验证从源码扫描、Python/Go门禁、TLA+/Quint导出、Story派生、轨迹校验到task-proof的全链路零人工修改闭环
func TestEndToEndAPIClosureFormalPipeline(t *testing.T) {
	pyBin, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not available")
	}

	repo := t.TempDir()
	runGitInDir(t, repo, "init", "-q")

	// 复制工作区最新版 check_closure.py 与 closure_formal.py 到临时仓库，避免命中旧全局技能副本
	scriptsDir := repoSkillsScriptsDir(t)
	checkClosureDst := filepath.Join(repo, "skills", "arc-plan", "scripts", "check_closure.py")
	closureFormalDst := filepath.Join(repo, "skills", "arc-plan", "scripts", "closure_formal.py")
	copyScriptFile(t, filepath.Join(scriptsDir, "check_closure.py"), checkClosureDst)
	copyScriptFile(t, filepath.Join(scriptsDir, "closure_formal.py"), closureFormalDst)

	// 1. 写入包含主表、不可变流水表、异步履约表与被动外键子表的真实 SQL schema
	files := map[string]string{
		"go.mod": "module example.com/ordersvc\n\ngo 1.24\n",
		"migrations/001_schema.sql": `CREATE TABLE orders (
  id BIGINT PRIMARY KEY,
  status TEXT NOT NULL,
  amount_cents BIGINT NOT NULL,
  version INT NOT NULL DEFAULT 1
);

CREATE TABLE payment_ledgers (
  id BIGINT PRIMARY KEY,
  order_id BIGINT NOT NULL REFERENCES orders(id),
  status TEXT NOT NULL,
  amount_cents BIGINT NOT NULL
);

CREATE TABLE shipments (
  id BIGINT PRIMARY KEY,
  order_id BIGINT NOT NULL REFERENCES orders(id),
  status TEXT NOT NULL
);

CREATE TABLE order_items (
  id BIGINT PRIMARY KEY,
  order_id BIGINT NOT NULL REFERENCES orders(id),
  price_cents BIGINT NOT NULL
);
`,
		"internal/infra/db.go": `package infra

import "context"

type DB struct{}

func (d *DB) ExecContext(ctx context.Context, query string, args ...string) error { return nil }

type TxManager struct{}

func (m *TxManager) WithTx(ctx context.Context, fn func(txCtx context.Context) error) error {
	return fn(ctx)
}

type EventBus struct{}

func (b *EventBus) Publish(ctx context.Context, topic string, payload string) error { return nil }
func (b *EventBus) Subscribe(topic string, fn func(ctx context.Context, payload string) error) {}

type Router struct{}

func (r *Router) Group(prefix string) *Router { return r }
func (r *Router) POST(path string, fn func(ctx context.Context, orderID string) error) {}
`,
		"internal/repo/repos.go": `package repo

import (
	"context"
	"example.com/ordersvc/internal/infra"
)

type OrderRepo struct{ db *infra.DB }

func (r *OrderRepo) MarkPaidCAS(ctx context.Context, id string) error {
	return r.db.ExecContext(ctx, "UPDATE orders SET status = 'paid', version = version + 1 WHERE id = $1 AND status = 'pending'", id)
}

type LedgerRepo struct{ db *infra.DB }

func (r *LedgerRepo) Insert(ctx context.Context, id string) error {
	return r.db.ExecContext(ctx, "INSERT INTO payment_ledgers (order_id, status, amount_cents) VALUES ($1, 'recorded', 50)", id)
}

type ShipmentRepo struct{ db *infra.DB }

func (r *ShipmentRepo) QueueShipment(ctx context.Context, id string) error {
	return r.db.ExecContext(ctx, "INSERT INTO shipments (order_id, status) VALUES ($1, 'queued')", id)
}
`,
		"internal/service/order_service.go": `package service

import (
	"context"
	"fmt"
	"example.com/ordersvc/internal/infra"
	"example.com/ordersvc/internal/repo"
)

type OrderService struct {
	txMgr      *infra.TxManager
	orderRepo  *repo.OrderRepo
	ledgerRepo *repo.LedgerRepo
	bus        *infra.EventBus
}

func (s *OrderService) PayOrder(ctx context.Context, id string) error {
	err := s.txMgr.WithTx(ctx, func(txCtx context.Context) error {
		if err := s.orderRepo.MarkPaidCAS(txCtx, id); err != nil {
			return err
		}
		if err := s.ledgerRepo.Insert(txCtx, id); err != nil {
			return fmt.Errorf("insert ledger: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return s.bus.Publish(ctx, "OrderPaid", id)
}

type ShipmentConsumer struct {
	shipRepo *repo.ShipmentRepo
}

func (c *ShipmentConsumer) OnOrderPaid(ctx context.Context, id string) error {
	return c.shipRepo.QueueShipment(ctx, id)
}
`,
		"internal/controller/router.go": `package controller

import (
	"context"
	"example.com/ordersvc/internal/infra"
	"example.com/ordersvc/internal/service"
)

type OrderController struct {
	svc *service.OrderService
}

func (c *OrderController) Pay(ctx context.Context, id string) error {
	return c.svc.PayOrder(ctx, id)
}

type Server struct {
	orderCtrl    *OrderController
	shipConsumer *service.ShipmentConsumer
	bus          *infra.EventBus
}

func (s *Server) Mount(app *infra.Router) {
	v1 := app.Group("/api").Group("/v1")
	v1.POST("/orders/:id/pay", s.orderCtrl.Pay)
	s.bus.Subscribe("OrderPaid", s.shipConsumer.OnOrderPaid)
}
`,
		"docs/01-系统设计/order.closure.yaml": `meta:
  name: order-pay-e2e
  version: 1
model_options:
  interleave_internal: true
  simulate_crash_mid_cascade: true
variables:
  wallet_avail: { init: 100, min: 0, max: 100 }
  ledger_total: { init: 0, min: 0, max: 100 }
actors:
  user: { kind: human }
  system: { kind: system }
events:
  open_order: { source: actor }
  pay_order: { source: actor }
  cancel_order: { source: timer, after: "10m" }
  OrderPaid: { source: internal }
  dispatch_shipment: { source: actor }
  cancel_shipment: { source: timer, after: "15m" }
resources: {}
code_bindings:
  entities:
    order: { table: orders, status_column: status, amount_columns: [amount_cents], version_columns: [version] }
    payment_ledger: { table: payment_ledgers, status_column: status, amount_columns: [amount_cents] }
    shipment: { table: shipments, status_column: status }
    order_item: { table: order_items, amount_columns: [price_cents] }
tx_scopes:
  TX_PAY:
    manager: "infra.TxManager.WithTx"
    atomic_transitions: [T_ORDER_PAY, payment_ledger.created_by]
    tables: [orders, payment_ledgers]
    rollback_on: [err_from_mark_paid_cas, err_insert_ledger]
    post_commit_emits: [OrderPaid]
requirements:
  REQ-PAY: "同事务更新订单CAS并插入不可变支付流水，提交后异步创建并履约发货单"
entities:
  order:
    states: [pending, paid, cancelled]
    initial: pending
    terminal: [paid, cancelled]
    created_by: { event: open_order, actor: user }
    transitions:
      - { id: T_ORDER_PAY, from: pending, event: pay_order, actor: user, to: paid, kind: normal, tx_scope: TX_PAY, guard: "wallet_avail >= 50", effects: { wallet_avail: "-50", ledger_total: "+50" }, feedback: "paid" }
      - { id: T_ORDER_CANCEL, from: pending, event: cancel_order, actor: system, to: cancelled, kind: exception }
    ignores:
      - { event: open_order, states: ["@others"], reason: "idem" }
      - { event: pay_order, states: ["@terminal"], reason: "term" }
      - { event: cancel_order, states: ["@terminal"], reason: "term" }
      - { event: OrderPaid, states: ["@others"], reason: "async" }
      - { event: dispatch_shipment, states: ["@others"], reason: "other" }
      - { event: cancel_shipment, states: ["@others"], reason: "other" }
    race_policy:
      pending: "CAS status + version"
    fields:
      status: { writers: [T_ORDER_PAY, T_ORDER_CANCEL], readers: ["@query"] }
  payment_ledger:
    states: [recorded]
    initial: recorded
    terminal: [recorded]
    created_by: { event: pay_order, actor: user, tx_scope: TX_PAY }
    transitions: []
    ignores:
      - { event: open_order, states: ["@others"], reason: "other" }
      - { event: pay_order, states: ["@terminal"], reason: "idem" }
      - { event: cancel_order, states: ["@others"], reason: "other" }
      - { event: OrderPaid, states: ["@others"], reason: "other" }
      - { event: dispatch_shipment, states: ["@others"], reason: "other" }
      - { event: cancel_shipment, states: ["@others"], reason: "other" }
    fields:
      entry: { writers: [payment_ledger.created_by], readers: ["@query"] }
  shipment:
    states: [queued, dispatched, cancelled]
    initial: queued
    terminal: [dispatched, cancelled]
    created_by: { event: OrderPaid, actor: system }
    transitions:
      - { id: T_SHIP_DISPATCH, from: queued, event: dispatch_shipment, actor: user, to: dispatched, kind: normal, feedback: "dispatched" }
      - { id: T_SHIP_CANCEL, from: queued, event: cancel_shipment, actor: system, to: cancelled, kind: exception }
    ignores:
      - { event: open_order, states: ["@others"], reason: "other" }
      - { event: pay_order, states: ["@others"], reason: "other" }
      - { event: cancel_order, states: ["@others"], reason: "other" }
      - { event: OrderPaid, states: ["@others"], reason: "idem" }
      - { event: dispatch_shipment, states: ["@terminal"], reason: "term" }
      - { event: cancel_shipment, states: ["@terminal"], reason: "term" }
    race_policy:
      queued: "CAS status"
    fields:
      status: { writers: [T_SHIP_DISPATCH, T_SHIP_CANCEL], readers: ["@query"] }
scenarios:
  S1: { type: normal, entity: order, req: [REQ-PAY], steps: [T_ORDER_PAY, payment_ledger.created_by, T_SHIP_DISPATCH] }
  S2: { type: exception, entity: order, req: [REQ-PAY], steps: [T_ORDER_CANCEL] }
  S3: { type: exception, entity: shipment, req: [REQ-PAY], steps: [T_ORDER_PAY, payment_ledger.created_by, T_SHIP_CANCEL] }
invariants:
  - id: INV-CONSERVE
    desc: "钱包可用余额与流水总额守恒等于100"
    expr: "wallet_avail + ledger_total == 100"
  - id: INV-ATOMIC-LEDGER
    desc: "订单进入paid时必然已同步创建payment_ledger"
    when: { order: [paid] }
    then: { payment_ledger: [recorded] }
liveness:
  - id: LIVE-SHIP
    desc: "queued发货单最终必然完结"
    when: { shipment: [queued] }
    leads_to: { shipment: [dispatched, cancelled] }
waivers: []
`,
	}
	for rel, body := range files {
		full := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// 2. scanAPIClosure 扫描完整 API 递归业务闭包并写出配对 manifest
	manifest, err := scanAPIClosure(APIClosureScanOptions{
		RepoRoot: repo,
		Domain:   "order",
		AllAPIs:  true,
	})
	if err != nil {
		t.Fatalf("scanAPIClosure: %v", err)
	}
	if len(manifest.Entries) == 0 || manifest.Entries[0].Route != "/api/v1/orders/:id/pay" {
		t.Fatalf("expected chained struct-field route /api/v1/orders/:id/pay, got entries=%+v", manifest.Entries)
	}
	if len(manifest.TxScopes) == 0 || len(manifest.TxScopes[0].RollbackBranches) == 0 {
		t.Fatalf("expected TX-01 with rollback branches from 'if err != nil { return err }', got txScopes=%+v", manifest.TxScopes)
	}
	hasOrderItemsCoupled := false
	for _, ct := range manifest.CoupledTables {
		if ct.Table == "order_items" {
			hasOrderItemsCoupled = true
			break
		}
	}
	if !hasOrderItemsCoupled {
		t.Fatalf("expected FK child table order_items in CoupledTables, got %+v", manifest.CoupledTables)
	}
	manifestBytes, err := yaml.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(repo, "docs", "01-系统设计", "order.api-closure.yaml")
	if err := os.WriteFile(manifestPath, manifestBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	specPath := filepath.Join(repo, "docs", "01-系统设计", "order.closure.yaml")

	// 3. 运行 check_closure.py check & gate --api-closure
	chkCmd := exec.Command(pyBin, checkClosureDst, "check", "--json", "--api-closure", manifestPath, specPath)
	chkCmd.Dir = repo
	if out, err := chkCmd.CombinedOutput(); err != nil {
		t.Fatalf("check_closure.py check --api-closure failed: %v\n%s", err, string(out))
	}
	gateCmd := exec.Command(pyBin, checkClosureDst, "gate", "--api-closure", manifestPath, specPath)
	gateCmd.Dir = repo
	if out, err := gateCmd.CombinedOutput(); err != nil {
		t.Fatalf("check_closure.py gate --api-closure failed: %v\n%s", err, string(out))
	}

	// 4. 运行 export-tla（验证 .tla + .cfg 双落盘）与 export-quint（存在 quint 时 typecheck）
	exportDir := filepath.Join(t.TempDir(), "exports")
	if err := os.MkdirAll(exportDir, 0o755); err != nil {
		t.Fatal(err)
	}
	tlaOut := filepath.Join(exportDir, "order.tla")
	cfgOut := filepath.Join(exportDir, "order.cfg")
	qntOut := filepath.Join(exportDir, "order.qnt")
	tlaCmd := exec.Command(pyBin, checkClosureDst, "export-tla", "--out", tlaOut, specPath)
	if out, err := tlaCmd.CombinedOutput(); err != nil {
		t.Fatalf("export-tla failed: %v\n%s", err, string(out))
	}
	tlaRaw, err := os.ReadFile(tlaOut)
	if err != nil {
		t.Fatalf("read exported tla: %v", err)
	}
	cfgRaw, err := os.ReadFile(cfgOut)
	if err != nil {
		t.Fatalf("companion .cfg missing: %v", err)
	}
	if !strings.Contains(string(tlaRaw), "Inv_InvConserve") || !strings.Contains(string(tlaRaw), "Tx_TxPayPayOrder") || !strings.Contains(string(tlaRaw), `st_payment_ledger' = "recorded"`) {
		t.Fatalf("exported TLA+ missing arithmetic invariant or atomic UPDATE+INSERT bundle:\n%s", string(tlaRaw))
	}
	if !strings.Contains(string(cfgRaw), "INVARIANT SafetyInv") || !strings.Contains(string(cfgRaw), "PROPERTY Live_LiveShip") {
		t.Fatalf("exported .cfg missing SafetyInv or Live_LiveShip:\n%s", string(cfgRaw))
	}
	qntCmd := exec.Command(pyBin, checkClosureDst, "export-quint", "--out", qntOut, specPath)
	if out, err := qntCmd.CombinedOutput(); err != nil {
		t.Fatalf("export-quint failed: %v\n%s", err, string(out))
	}
	if quintBin, qErr := exec.LookPath("quint"); qErr == nil {
		tc := exec.Command(quintBin, "typecheck", qntOut)
		if out, err := tc.CombinedOutput(); err != nil {
			t.Fatalf("quint typecheck failed on exported .qnt: %v\n%s", err, string(out))
		}
	}

	// 5. 零人工修改派生 Storyline story.yaml
	storyOut := filepath.Join(repo, "docs", "07-测试质量", "业务流", "order.story.yaml")
	if _, err := deriveFormalArtifacts(FormalDeriveOptions{
		SpecPath: specPath,
		OutStory: storyOut,
	}); err != nil {
		t.Fatalf("deriveFormalArtifacts: %v", err)
	}

	// 6. 提交临时仓库工作树并运行 runFormalCheck + 写入账本
	runGitInDir(t, repo, "add", ".")
	runGitInDir(t, repo, "commit", "-q", "-m", "e2e closure snapshot")

	dbPath := filepath.Join(repo, ".arc", "arc.db")
	ledger, err := openStoryLedger(dbPath)
	if err != nil {
		t.Fatalf("openStoryLedger: %v", err)
	}
	defer func() { _ = ledger.Close() }()

	formalRep, err := runFormalCheck(FormalCheckOptions{
		RepoRoot: repo,
		SpecPath: specPath,
		Tool:     "auto",
	})
	if err != nil {
		t.Fatalf("runFormalCheck: %v", err)
	}
	if formalRep.Verdict != string(VerdictPass) || formalRep.ProofsVerified < 2 {
		t.Fatalf("expected runFormalCheck PASS (spec + #closure-gate), got verdict=%s results=%+v", formalRep.Verdict, formalRep.Results)
	}
	if err := persistFormalCheckReport(ledger, formalRep); err != nil {
		t.Fatalf("persistFormalCheckReport: %v", err)
	}

	// 7. 带零人工修改派生 story.yaml 执行 evaluateClosureCompletenessGate，验证 G1-G6 全绿
	gateRep, err := evaluateClosureCompletenessGate(ClosureGateOptions{
		RepoRoot:     repo,
		ManifestPath: manifestPath,
		SpecPath:     specPath,
		StoryPath:    storyOut,
	})
	if err != nil {
		t.Fatalf("evaluateClosureCompletenessGate --story: %v", err)
	}
	if gateRep.Verdict != string(VerdictPass) || gateRep.GapCount != 0 {
		t.Fatalf("expected G1-G6 + derived --story PASS with 0 gaps, got verdict=%s gaps=%+v", gateRep.Verdict, gateRep.Gaps)
	}

	// 8. 运行 validateTracesAgainstSpec：正例含 created_by 首步 PASS，负例破坏金额守恒 expr 判 FAIL
	posSteps := []observedTraceStep{
		{
			StepIndex:    1,
			RouteID:      "r_e2e_ok",
			Choice:       "order.open_order",
			BeforeState:  FactMap{"orders_status": FactString("NONE"), "wallet_avail": FactInt(100), "ledger_total": FactInt(0)},
			AfterState:   FactMap{"orders_status": FactString("pending"), "wallet_avail": FactInt(100), "ledger_total": FactInt(0)},
			ActualStatus: "pending",
		},
		{
			StepIndex:    2,
			RouteID:      "r_e2e_ok",
			Choice:       "order.pay_order",
			BeforeState:  FactMap{"orders_status": FactString("pending"), "wallet_avail": FactInt(100), "ledger_total": FactInt(0)},
			AfterState:   FactMap{"orders_status": FactString("paid"), "payment_ledgers_status": FactString("recorded"), "wallet_avail": FactInt(50), "ledger_total": FactInt(50)},
			ActualStatus: "paid",
		},
	}
	posRep, err := validateTracesAgainstSpec(specPath, "e2e-pos", posSteps)
	if err != nil {
		t.Fatalf("validateTracesAgainstSpec pos: %v", err)
	}
	if posRep.Verdict != string(VerdictPass) || posRep.StepsMatched != 2 {
		t.Fatalf("expected positive trace PASS, got verdict=%s findings=%+v", posRep.Verdict, posRep.Findings)
	}

	negSteps := []observedTraceStep{
		{
			StepIndex:    1,
			RouteID:      "r_e2e_tamper",
			Choice:       "order.pay_order",
			BeforeState:  FactMap{"orders_status": FactString("pending"), "wallet_avail": FactInt(100), "ledger_total": FactInt(0)},
			AfterState:   FactMap{"orders_status": FactString("paid"), "payment_ledgers_status": FactString("recorded"), "wallet_avail": FactInt(80), "ledger_total": FactInt(50)},
			ActualStatus: "paid",
		},
	}
	negRep, err := validateTracesAgainstSpec(specPath, "e2e-neg", negSteps)
	if err != nil {
		t.Fatalf("validateTracesAgainstSpec neg: %v", err)
	}
	if negRep.Verdict != string(VerdictFail) || negRep.FailCount == 0 || len(negRep.Findings) == 0 {
		t.Fatalf("expected tampered balance trace FAIL with invariant violation, got verdict=%s findings=%+v", negRep.Verdict, negRep.Findings)
	}

	// 9. 运行 tryEmitFormalTaskProof：全绿时签发 PASS，注入 #closure-gate 缺口后立即拒签
	var proofCode int
	var proofHandled bool
	passOut := captureTestStdout(t, func() {
		proofCode, proofHandled = tryEmitFormalTaskProof(ledger, "formal", "formal/docs/01-系统设计/order.closure.yaml", "")
	})
	if !proofHandled || proofCode != 0 {
		t.Fatalf("expected tryEmitFormalTaskProof PASS after green run, got handled=%v code=%d out=%s", proofHandled, proofCode, passOut)
	}

	badRep := *formalRep
	badRep.RunID = "FR-INJECTED-GAP"
	badRep.Verdict = string(VerdictFail)
	badRep.ProofsFailed = 1
	badRep.Results = []FormalSpecResult{
		formalRep.Results[0],
		{
			SpecPath:      formalRep.Results[0].SpecPath + "#closure-gate",
			SpecSHA256:    formalRep.Results[0].SpecSHA256,
			Kind:          "closure_gate",
			Engine:        "arc-formal-gate-closure",
			Verdict:       string(VerdictFail),
			FailureReason: "SPECIFICATION_GAP [UNCOVERED_LEAF_STATE] injected gap",
		},
	}
	badRep.ReceiptSHA256 = computeFormalReportSHA256(&badRep)
	if err := persistFormalCheckReport(ledger, &badRep); err != nil {
		t.Fatalf("persist injected bad report: %v", err)
	}
	failOut := captureTestStdout(t, func() {
		proofCode, proofHandled = tryEmitFormalTaskProof(ledger, "formal", "formal/docs/01-系统设计/order.closure.yaml", "")
	})
	if !proofHandled || proofCode == 0 {
		t.Fatalf("expected tryEmitFormalTaskProof to reject after injected #closure-gate gap, got handled=%v code=%d out=%s", proofHandled, proofCode, failOut)
	}
}
