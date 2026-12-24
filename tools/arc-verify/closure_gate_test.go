package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestScanClosureGoExplicitArchTxManagerCASAndRecursiveFK 验证Go分层架构API递归闭包、TxManager原子域、CAS守恒与多跳外键提取
func TestScanClosureGoExplicitArchTxManagerCASAndRecursiveFK(t *testing.T) {
	repo := t.TempDir()
	mustWrite := func(rel, content string) {
		p := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("migrations/001_init.sql", `
CREATE TABLE orders (
	id BIGINT PRIMARY KEY,
	user_id BIGINT NOT NULL,
	status VARCHAR(32) NOT NULL,
	version INT NOT NULL DEFAULT 1
);
CREATE TABLE wallets (
	user_id BIGINT PRIMARY KEY,
	available_cents BIGINT NOT NULL,
	frozen_cents BIGINT NOT NULL
);
CREATE TABLE payments (
	id BIGINT PRIMARY KEY,
	order_id BIGINT NOT NULL REFERENCES orders(id),
	status VARCHAR(32) NOT NULL
);
CREATE TABLE payment_attempts (
	id BIGINT PRIMARY KEY,
	payment_id BIGINT NOT NULL REFERENCES payments(id),
	state VARCHAR(32) NOT NULL
);
CREATE TABLE refund_ledgers (
	id BIGINT PRIMARY KEY,
	payment_attempt_id BIGINT NOT NULL REFERENCES payment_attempts(id),
	refund_cents BIGINT NOT NULL
);
CREATE TABLE loyalty_points (
	user_id BIGINT PRIMARY KEY,
	points_balance BIGINT NOT NULL
);
`)

	mustWrite("internal/domain/events/order_events.go", `package events

type OrderPaid struct {
	OrderID int64
	UserID  int64
}

type Publisher interface {
	Publish(ev OrderPaid) error
}
`)

	mustWrite("internal/domain/repositories/contracts.go", `package repositories

import "context"

type TxManager interface {
	WithTx(ctx context.Context, fn func(txCtx context.Context) error) error
}

type OrderRepo interface {
	UpdateStatusCAS(ctx context.Context, id int64) error
}

type WalletRepo interface {
	DebitCAS(ctx context.Context, userID int64, amount int64) error
}

type PointsRepo interface {
	Credit(ctx context.Context, userID int64, pts int64) error
}
`)

	mustWrite("internal/infrastructure/persistence/postgres/repository/order_repo.go", `package repository

import (
	"context"
	"errors"
)

var (
	ErrStateConflict     = errors.New("state conflict")
	ErrInsufficientFunds = errors.New("insufficient funds")
)

type PGOrderRepo struct {
	db *SQLStub
}

type SQLStub struct{}

func (s *SQLStub) ExecContext(ctx context.Context, q string, args ...int64) (int64, error) {
	return 1, nil
}

func (r *PGOrderRepo) UpdateStatusCAS(ctx context.Context, id int64) error {
	rows, err := r.db.ExecContext(ctx, "UPDATE orders SET status = 'paid', version = version + 1 WHERE id = $1 AND status = 'pending' AND version = $2", id, 1)
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrStateConflict
	}
	return nil
}

type PGWalletRepo struct {
	db *SQLStub
}

func (r *PGWalletRepo) DebitCAS(ctx context.Context, userID int64, amount int64) error {
	rows, err := r.db.ExecContext(ctx, "UPDATE wallets SET available_cents = available_cents - $1 WHERE user_id = $2 AND available_cents >= $1", amount, userID)
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrInsufficientFunds
	}
	return nil
}

type PGPointsRepo struct {
	db *SQLStub
}

func (r *PGPointsRepo) Credit(ctx context.Context, userID int64, pts int64) error {
	_, err := r.db.ExecContext(ctx, "INSERT INTO loyalty_points (user_id, points_balance) VALUES ($1, $2)", userID, pts)
	return err
}
`)

	mustWrite("internal/usecase/order/contract.go", `package order

import "context"

type Contract interface {
	PayOrder(ctx context.Context, orderID int64, userID int64, amount int64) error
}
`)

	mustWrite("internal/usecase/order/service_pay.go", `package order

import (
	"context"
	"example.com/shop/internal/domain/events"
	"example.com/shop/internal/domain/repositories"
)

type Service struct {
	txManager  repositories.TxManager
	orderRepo  repositories.OrderRepo
	walletRepo repositories.WalletRepo
	eventBus   events.Publisher
}

func New(tx repositories.TxManager, or repositories.OrderRepo, wr repositories.WalletRepo, bus events.Publisher) Contract {
	return &Service{txManager: tx, orderRepo: or, walletRepo: wr, eventBus: bus}
}

func (s *Service) PayOrder(ctx context.Context, orderID int64, userID int64, amount int64) error {
	err := s.txManager.WithTx(ctx, func(txCtx context.Context) error {
		if err := s.orderRepo.UpdateStatusCAS(txCtx, orderID); err != nil {
			return err
		}
		if err := s.walletRepo.DebitCAS(txCtx, userID, amount); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	return s.eventBus.Publish(events.OrderPaid{OrderID: orderID, UserID: userID})
}
`)

	mustWrite("internal/usecase/loyalty/consumer.go", `package loyalty

import (
	"context"
	"example.com/shop/internal/domain/events"
	"example.com/shop/internal/domain/repositories"
)

type LoyaltyConsumer struct {
	pointsRepo repositories.PointsRepo
}

func (c *LoyaltyConsumer) OnOrderPaid(ctx context.Context, ev events.OrderPaid) error {
	return c.pointsRepo.Credit(ctx, ev.UserID, 10)
}
`)

	mustWrite("internal/interface/restful/controllers/order_controller.go", `package controllers

import (
	"context"
	"example.com/shop/internal/usecase/order"
)

type OrderController struct {
	orderUC order.Contract
}

func (ctrl *OrderController) PayOrder(ctx context.Context) error {
	return ctrl.orderUC.PayOrder(ctx, 100, 1, 500)
}
`)

	mustWrite("internal/interface/restful/router/routes.go", `package router

import "example.com/shop/internal/interface/restful/controllers"

type RouterStub struct{}

func (r *RouterStub) Group(prefix string) *RouterStub { return r }
func (r *RouterStub) POST(path string, fn func())     {}

func RegisterRoutes(r *RouterStub, ctrl *controllers.OrderController) {
	v1 := r.Group("/api/v1")
	v1.POST("/orders/:id/pay", ctrl.PayOrder)
}
`)

	manifest, err := scanAPIClosure(APIClosureScanOptions{
		RepoRoot: repo,
		Targets:  []string{"POST /api/v1/orders/:id/pay"},
		Domain:   "order_pay",
	})
	if err != nil {
		t.Fatalf("scanAPIClosure: %v", err)
	}
	if manifest.Summary.EntryCount != 1 {
		t.Fatalf("expected 1 matched entry, got %d", manifest.Summary.EntryCount)
	}
	chain := manifest.Entries[0].OrderedChain
	if len(chain) < 6 {
		t.Fatalf("expected >= 6 ordered business nodes (controller->service->orderRepo+walletRepo->consumer->pointsRepo), got %d: %+v", len(chain), chain)
	}

	// Verify execution order, atomic TxScope grouping, CAS extraction, and post-commit async split.
	var orderRepoNode, walletRepoNode, pointsRepoNode *BusinessClosureNode
	for i := range chain {
		n := &chain[i]
		if n.OrderIndex != i+1 {
			t.Fatalf("order_index mismatch at %d: got %d", i, n.OrderIndex)
		}
		switch {
		case strings.Contains(n.Symbol, "UpdateStatusCAS"):
			orderRepoNode = n
		case strings.Contains(n.Symbol, "DebitCAS"):
			walletRepoNode = n
		case strings.Contains(n.Symbol, "Credit"):
			pointsRepoNode = n
		}
	}
	if orderRepoNode == nil || walletRepoNode == nil || pointsRepoNode == nil {
		t.Fatalf("missing expected leaf repo nodes: order=%v wallet=%v points=%v", orderRepoNode, walletRepoNode, pointsRepoNode)
	}
	if orderRepoNode.OrderIndex >= walletRepoNode.OrderIndex || walletRepoNode.OrderIndex >= pointsRepoNode.OrderIndex {
		t.Fatalf("expected chronological order UpdateStatusCAS (%d) < DebitCAS (%d) < Credit (%d)",
			orderRepoNode.OrderIndex, walletRepoNode.OrderIndex, pointsRepoNode.OrderIndex)
	}
	if orderRepoNode.TxScopeID == "" || orderRepoNode.TxScopeID != walletRepoNode.TxScopeID {
		t.Fatalf("expected orderRepo & walletRepo in SAME atomic TxScope, got %q vs %q", orderRepoNode.TxScopeID, walletRepoNode.TxScopeID)
	}
	if pointsRepoNode.TxScopeID != "" {
		t.Fatalf("expected post-commit consumer leaf outside TX-01, got tx_scope=%q", pointsRepoNode.TxScopeID)
	}
	if !orderRepoNode.IsLeaf || !walletRepoNode.IsLeaf || !pointsRepoNode.IsLeaf {
		t.Fatalf("expected repo endpoints to be leaf nodes")
	}
	if len(orderRepoNode.DBAccesses) == 0 || orderRepoNode.DBAccesses[0].Operation != "CAS_UPDATE" || orderRepoNode.DBAccesses[0].TransitionTo != "paid" {
		t.Fatalf("expected CAS_UPDATE -> paid on orderRepo, got %+v", orderRepoNode.DBAccesses)
	}
	if len(walletRepoNode.DBAccesses) == 0 || !strings.Contains(walletRepoNode.DBAccesses[0].ConservationDelta, "available_cents -") {
		t.Fatalf("expected conservation delta on walletRepo, got %+v", walletRepoNode.DBAccesses)
	}
	if len(manifest.CrossTxSplits) == 0 || manifest.CrossTxSplits[0].Kind != "POST_COMMIT_EVENT" {
		t.Fatalf("expected POST_COMMIT_EVENT cross-tx split, got %+v", manifest.CrossTxSplits)
	}
	if len(manifest.TxScopes) != 1 || len(manifest.TxScopes[0].RollbackBranches) == 0 {
		// Rollback branches may sit on leaf nodes inside the tx scope.
		if len(orderRepoNode.RollbackBranches) == 0 && len(walletRepoNode.RollbackBranches) == 0 {
			t.Fatalf("expected rollback branches detected on CAS error returns")
		}
	}

	// Verify 3-hop recursive FK cascade (orders <- payments <- payment_attempts <- refund_ledgers).
	foundRefundLedger := false
	for _, ct := range manifest.CoupledTables {
		if ct.Table == "refund_ledgers" && ct.HopDistance >= 2 {
			foundRefundLedger = true
		}
	}
	if !foundRefundLedger {
		t.Fatalf("expected 3-hop FK table refund_ledgers in CoupledTables, got %+v", manifest.CoupledTables)
	}
	if manifest.SuggestedWorldFlags["refund_ledgers_refund_cents"] == "" {
		t.Fatalf("expected refund_ledgers_refund_cents in SuggestedWorldFlags, got %+v", manifest.SuggestedWorldFlags)
	}

	// Verify scanWorldFlags 1-hop vs --recursive multi-hop behavior.
	oneHop, err := scanWorldFlags(repo, "orders.id")
	if err != nil {
		t.Fatalf("scanWorldFlags 1-hop: %v", err)
	}
	if oneHop.SuggestedFlags["refund_ledgers_refund_cents"] != "" {
		t.Fatalf("expected 1-hop scanWorldFlags NOT to include 3-hop refund_ledgers")
	}
	recScan, err := scanWorldFlagsWithOptions(repo, "orders.id", true, 6)
	if err != nil {
		t.Fatalf("scanWorldFlagsWithOptions recursive: %v", err)
	}
	if recScan.SuggestedFlags["refund_ledgers_refund_cents"] == "" {
		t.Fatalf("expected recursive scanWorldFlags to include 3-hop refund_ledgers_refund_cents, got %+v", recScan.SuggestedFlags)
	}
}

// TestScanClosureDetectsSCCLoopsAndUnresolvedDynamicEdges 验证Tarjan环路保护与多实现接口UNRESOLVED_DYNAMIC_EDGE不漏扫
func TestScanClosureDetectsSCCLoopsAndUnresolvedDynamicEdges(t *testing.T) {
	repo := t.TempDir()
	mustWrite := func(rel, content string) {
		p := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("internal/billing/cycle_and_strategy.go", `package billing

type PaymentGateway interface {
	Charge(amount int64) error
}

type StripeGateway struct{}
func (g *StripeGateway) Charge(amount int64) error { return nil }

type AlipayGateway struct{}
func (g *AlipayGateway) Charge(amount int64) error { return nil }

type BillingService struct {
	gw PaymentGateway
}

func (s *BillingService) StepA() error {
	_ = s.gw.Charge(100)
	return s.StepB()
}

func (s *BillingService) StepB() error {
	return s.StepA()
}
`)

	manifest, err := scanAPIClosure(APIClosureScanOptions{
		RepoRoot: repo,
		Targets:  []string{"BillingService.StepA"},
	})
	if err != nil {
		t.Fatalf("scanAPIClosure cycle/dynamic: %v", err)
	}
	if len(manifest.CycleEdges) == 0 {
		t.Fatalf("expected SCC cycle edge detected for StepA <-> StepB, got 0")
	}
	if manifest.CycleEdges[0].FormalObligation != "R13_TERMINATES_BY" {
		t.Fatalf("expected R13_TERMINATES_BY on cycle edge, got %+v", manifest.CycleEdges[0])
	}
	if len(manifest.UnresolvedEdges) == 0 {
		t.Fatalf("expected UNRESOLVED_DYNAMIC_EDGE for ambiguous 2-impl PaymentGateway.Charge")
	}
	if len(manifest.UnresolvedEdges[0].Candidates) != 2 {
		t.Fatalf("expected 2 candidates (AlipayGateway & StripeGateway), got %+v", manifest.UnresolvedEdges[0])
	}
}

// TestScanClosurePolyglotTypeScriptAndPython 验证TypeScript(Prisma)与Python(FastAPI/SQLAlchemy)闭包及事务提取
func TestScanClosurePolyglotTypeScriptAndPython(t *testing.T) {
	repo := t.TempDir()
	mustWrite := func(rel, content string) {
		p := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("src/orders.ts", `
export async function debitWallet(userId: string) {
	return prisma.wallets.updateMany({ where: { id: userId, status: 'active' }, data: { balance: 0 } });
}

export async function createOrderHandler(req: Request) {
	await prisma.$transaction(async (tx) => {
		await tx.orders.create({ data: { status: 'pending' } });
		await debitWallet("u1");
	});
	eventEmitter.emit("order.created", {});
}

app.post("/api/ts/orders", createOrderHandler);
`)

	mustWrite("backend/refund_api.py", `
@router.post("/api/py/refunds")
def create_refund(session):
    with session.begin():
        session.execute("UPDATE refunds SET status = 'refunded' WHERE id = :id AND status = 'pending'")
    publish("refund.done")
`)

	manifest, err := scanAPIClosure(APIClosureScanOptions{
		RepoRoot: repo,
		AllAPIs:  true,
	})
	if err != nil {
		t.Fatalf("scanAPIClosure polyglot: %v", err)
	}
	if manifest.Summary.EntryCount < 2 {
		t.Fatalf("expected both TS and Python HTTP entries, got %d", manifest.Summary.EntryCount)
	}
	if manifest.Summary.TxScopeCount < 2 {
		t.Fatalf("expected both prisma.$transaction and sqlalchemy.session.begin TxScopes, got %+v", manifest.TxScopes)
	}
	if manifest.Summary.CrossTxSplitCount < 2 {
		t.Fatalf("expected post-commit event splits in TS and Python, got %+v", manifest.CrossTxSplits)
	}
}

// TestFormalCompletenessGateAndAutoPairedFormalCheck 验证G1-G6零遗漏对账闸门与formal check自动联动拦截及放行
func TestFormalCompletenessGateAndAutoPairedFormalCheck(t *testing.T) {
	repo := t.TempDir()
	designDir := filepath.Join(repo, "docs", "01-系统设计")
	storyDir := filepath.Join(repo, "docs", "07-测试质量")
	if err := os.MkdirAll(designDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(storyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	scriptsDir := repoSkillsScriptsDir(t)
	copyScriptFile(t, filepath.Join(scriptsDir, "check_closure.py"), filepath.Join(repo, "skills", "arc-plan", "scripts", "check_closure.py"))
	copyScriptFile(t, filepath.Join(scriptsDir, "closure_formal.py"), filepath.Join(repo, "skills", "arc-plan", "scripts", "closure_formal.py"))

	// Build a realistic API closure manifest with 2-table atomic TX-01, post-commit split, leaf points write, and 1 dynamic edge.
	manifest := APIClosureManifest{
		SchemaVersion: 1,
		Domain:        "pay",
		RepoRoot:      repo,
		CreatedAt:     nowUTC(),
		Targets:       []string{"POST /api/v1/orders/:id/pay"},
		MaxDepth:      16,
		Entries: []APIEntryClosure{{
			EntryID: "POST__api_v1_orders_id_pay", Category: "http_api", Method: "POST",
			Route: "/api/v1/orders/:id/pay", HandlerSymbol: "OrderController.PayOrder", Language: "go",
			File: "controllers/order.go", Line: 10,
			OrderedChain: []BusinessClosureNode{
				{
					NodeID: "N01_order_repo", OrderIndex: 1, Depth: 1, EdgeKind: "CONTRACT_DISPATCH", EdgeStatus: "RESOLVED_STATIC",
					Symbol: "PGOrderRepo.UpdateStatusCAS", Layer: "repository", File: "repo/order.go", Line: 20,
					IsLeaf: true, TxScopeID: "TX-01", TxBoundaryKind: "ATOMIC_MEMBER",
					DBAccesses: []DBStateAccess{{
						Operation: "CAS_UPDATE", Table: "orders", StatusColumns: []string{"status"},
						CASExpectedFrom: []string{"pending"}, TransitionTo: "paid", File: "repo/order.go", Line: 22,
					}},
					RollbackBranches: []string{"ErrStateConflict"},
				},
				{
					NodeID: "N02_points_repo", OrderIndex: 2, Depth: 2, EdgeKind: "ASYNC_EVENT", EdgeStatus: "RESOLVED_STATIC",
					Symbol: "PGPointsRepo.Credit", Layer: "repository", File: "repo/points.go", Line: 15,
					IsLeaf: true, TxBoundaryKind: "POST_COMMIT_SIDE_EFFECT",
					DBAccesses: []DBStateAccess{{
						Operation: "CREATE", Table: "loyalty_points", AmountColumns: []string{"points_balance"},
						File: "repo/points.go", Line: 17,
					}},
				},
			},
		}},
		TxScopes: []TxScopeSummary{{
			ScopeID: "TX-01", ManagerKind: "repositories.TxManager.WithTx", EntrySymbol: "Service.PayOrder",
			File: "usecase/order/service.go", Line: 15, AtomicNodes: []string{"N01_order_repo"},
			TouchedTables: []string{"orders"}, RollbackBranches: []string{"ErrStateConflict"},
		}},
		CrossTxSplits: []CrossTxSplitPoint{{
			SplitID: "SPLIT-01", Kind: "POST_COMMIT_EVENT", FromNodeID: "N01_order_repo",
			FromTxScopeID: "TX-01", ToTarget: "OrderPaid", File: "usecase/order/service.go", Line: 30,
			FormalObligation: "R20_CONCURRENCY_OR_R21_MID_CASCADE_CRASH",
		}},
		LeafNodes: []ClosureLeafSummary{
			{
				NodeID: "N01_order_repo", Symbol: "PGOrderRepo.UpdateStatusCAS", Layer: "repository",
				File: "repo/order.go", Line: 20, TxScopeID: "TX-01", Mutating: true,
				StateEffects: []DBStateAccess{{Operation: "CAS_UPDATE", Table: "orders", TransitionTo: "paid"}},
			},
			{
				NodeID: "N02_points_repo", Symbol: "PGPointsRepo.Credit", Layer: "repository",
				File: "repo/points.go", Line: 15, Mutating: true,
				StateEffects: []DBStateAccess{{Operation: "CREATE", Table: "loyalty_points"}},
			},
		},
		UnresolvedEdges: []UnresolvedDynamicEdge{{
			EdgeID: "UNRES-01", FromNodeID: "N01_order_repo", CallExpr: "s.gw.Charge",
			Reason: "2 concrete implementations", Candidates: []string{"AlipayGateway.Charge", "StripeGateway.Charge"},
			File: "usecase/order/service.go", Line: 25, FormalObligation: "BIND_OR_TRACE_OR_WAIVE",
		}},
		SuggestedWorldFlags: map[string]string{
			"orders_status":                 "orders.status",
			"loyalty_points_points_balance": "loyalty_points.points_balance",
		},
	}
	manifestBytes, err := yaml.Marshal(&manifest)
	if err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(designDir, "pay.api-closure.yaml")
	if err := os.WriteFile(manifestPath, manifestBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Incomplete closure spec (missing loyalty_points, missing simulate_crash_mid_cascade, unresolved dynamic edge) must FAIL!
	incompleteSpec := `meta:
  name: pay-closure
  version: 1
actors:
  user: { kind: human }
  system: { kind: system }
events:
  create_order: { source: actor }
  pay_order: { source: actor }
  cancel_order: { source: actor }
  timeout_order: { source: timer, after: "15m" }
resources:
  pay_lock: "lock"
requirements:
  REQ-01: "pay"
entities:
  order:
    states: [pending, paid, cancelled]
    initial: pending
    terminal: [paid, cancelled]
    created_by: { event: create_order, actor: user, acquires: [pay_lock] }
    transitions:
      - { id: T1, from: pending, event: pay_order, actor: user, to: paid, kind: normal, releases: [pay_lock], feedback: "ok" }
      - { id: T2, from: pending, event: cancel_order, actor: user, to: cancelled, kind: exception, releases: [pay_lock], feedback: "cancel" }
      - { id: T3, from: pending, event: timeout_order, actor: system, to: cancelled, kind: exception, releases: [pay_lock] }
    ignores:
      - { event: create_order, states: ["@others"], reason: "idem" }
      - { event: pay_order, states: ["@terminal"], reason: "term" }
      - { event: cancel_order, states: ["@terminal"], reason: "term" }
      - { event: timeout_order, states: ["@terminal"], reason: "late" }
    race_policy:
      pending: "CAS status"
    fields:
      status: { writers: [T1, T2, T3], readers: ["@query"] }
scenarios:
  S1: { type: normal, entity: order, req: [REQ-01], steps: [T1] }
  S2: { type: exception, entity: order, req: [REQ-01], steps: [T2] }
  S3: { type: exception, entity: order, req: [REQ-01], steps: [T3] }
invariants:
  - { id: INV-1, desc: "terminal", when: { order: [paid, cancelled] }, then: { order: [paid, cancelled] } }
waivers: []
`
	specPath := filepath.Join(designDir, "pay.closure.yaml")
	if err := os.WriteFile(specPath, []byte(incompleteSpec), 0o644); err != nil {
		t.Fatal(err)
	}
	storyPath := filepath.Join(storyDir, "pay.story.yaml")
	incompleteStory := `story_id: pay_story
focal_entity: orders.id
world_flags:
  orders_status: orders.status
checkpoints:
  - save_id: s1
    parent: root
    engine: dir
routes:
  - route_id: r1
    load_save: s1
    runner_type: fullstack_e2e
    write_scope: [tests/pay_test.go]
    runtime_ns: ns_1
    sequence:
      - step: 1
        choice: order.pay_order
        expected_behavior: ALLOW_TRANSITION
        expect_status: paid
    unlocks_ending: END_PAID
required_endings: [END_PAID]
`
	if err := os.WriteFile(storyPath, []byte(incompleteStory), 0o644); err != nil {
		t.Fatal(err)
	}

	badGate, err := evaluateClosureCompletenessGate(ClosureGateOptions{
		RepoRoot: repo, ManifestPath: manifestPath, SpecPath: specPath, StoryPath: storyPath,
	})
	if err != nil {
		t.Fatalf("evaluateClosureCompletenessGate bad: %v", err)
	}
	if badGate.Verdict == string(VerdictPass) || badGate.GapCount < 4 {
		t.Fatalf("expected incomplete spec+story to FAIL with >=4 gaps, got %+v", badGate)
	}
	// Auto-paired formal check must also FAIL because pay.api-closure.yaml sits beside pay.closure.yaml!
	badCheck, err := runFormalCheck(FormalCheckOptions{RepoRoot: repo})
	if err != nil {
		t.Fatalf("runFormalCheck auto-paired bad: %v", err)
	}
	if badCheck.Verdict != string(VerdictFail) || badCheck.ProofsFailed < 1 {
		t.Fatalf("expected auto-paired formal check to FAIL on incomplete closure, got %+v", badCheck)
	}

	// 2. Complete closure spec + complete story world_flags must PASS both gate-closure and auto-paired formal check!
	completeSpec := `meta:
  name: pay-closure
  version: 1
model_options:
  interleave_internal: true
  simulate_crash_mid_cascade: true
variables:
  points_balance: { init: 0, min: 0, max: 100 }
actors:
  user: { kind: human }
  system: { kind: system }
events:
  create_order: { source: actor }
  pay_order: { source: actor }
  cancel_order: { source: actor }
  timeout_order: { source: timer, after: "15m" }
  order_paid: { source: internal }
  reconcile_points: { source: timer, after: "5m" }
  skip_points: { source: actor }
resources:
  pay_lock: "lock"
tx_scopes:
  TX-01:
    manager: "repositories.TxManager"
    atomic_transitions: [T1]
    tables: [orders]
    rollback_on: [ErrStateConflict]
    post_commit_emits: [order_paid]
code_bindings:
  entities:
    order: { table: orders, status_column: status }
    loyalty_points: { table: loyalty_points, amount_columns: [points_balance] }
  leaf_nodes: [N01_order_repo, N02_points_repo]
  cross_tx_splits:
    SPLIT-01: { event: order_paid, mode: post_commit_async }
  resolved_dynamic_edges:
    "s.gw.Charge": [StripeGateway.Charge]
requirements:
  REQ-01: "pay and credit points"
entities:
  order:
    states: [pending, paid, cancelled]
    initial: pending
    terminal: [paid, cancelled]
    created_by: { event: create_order, actor: user, acquires: [pay_lock] }
    transitions:
      - { id: T1, from: pending, event: pay_order, actor: user, to: paid, kind: normal, releases: [pay_lock], tx_scope: TX-01, post_commit_emits: [order_paid], feedback: "ok" }
      - { id: T2, from: pending, event: cancel_order, actor: user, to: cancelled, kind: exception, releases: [pay_lock], feedback: "cancel" }
      - { id: T3, from: pending, event: timeout_order, actor: system, to: cancelled, kind: exception, releases: [pay_lock] }
    ignores:
      - { event: create_order, states: ["@others"], reason: "idem" }
      - { event: pay_order, states: ["@terminal"], reason: "term" }
      - { event: cancel_order, states: ["@terminal"], reason: "term" }
      - { event: timeout_order, states: ["@terminal"], reason: "late" }
      - { event: order_paid, states: ["@others"], reason: "self" }
      - { event: reconcile_points, states: ["@others"], reason: "other entity" }
      - { event: skip_points, states: ["@others"], reason: "other entity" }
    race_policy:
      pending: "CAS status"
    fields:
      status: { writers: [T1, T2, T3], readers: ["@query"] }
  loyalty_points:
    states: [waiting, credited, skipped]
    initial: waiting
    terminal: [credited, skipped]
    created_by: { event: order_paid, actor: system }
    transitions:
      - { id: L1, from: waiting, event: reconcile_points, actor: system, to: credited, kind: normal, effects: { points_balance: "+10" } }
      - { id: L2, from: waiting, event: skip_points, actor: user, to: skipped, kind: exception, feedback: "skipped" }
    ignores:
      - { event: create_order, states: ["@others"], reason: "not created yet" }
      - { event: pay_order, states: ["@others"], reason: "via order_paid" }
      - { event: cancel_order, states: ["@others"], reason: "other entity" }
      - { event: timeout_order, states: ["@others"], reason: "other entity" }
      - { event: order_paid, states: ["@others"], reason: "idem" }
      - { event: reconcile_points, states: ["@terminal"], reason: "term" }
      - { event: skip_points, states: ["@terminal"], reason: "term" }
    race_policy:
      waiting: "idempotent points credit"
    fields:
      points_balance: { writers: [L1, L2], readers: ["@query"] }
scenarios:
  S1: { type: normal, entity: order, req: [REQ-01], steps: [T1, L1] }
  S2: { type: exception, entity: order, req: [REQ-01], steps: [T2] }
  S3: { type: exception, entity: order, req: [REQ-01], steps: [T3] }
  S4: { type: exception, entity: loyalty_points, req: [REQ-01], steps: [T1, L2] }
invariants:
  - { id: INV-1, desc: "points non-negative", expr: "points_balance >= 0" }
waivers: []
`
	if err := os.WriteFile(specPath, []byte(completeSpec), 0o644); err != nil {
		t.Fatal(err)
	}
	completeStory := strings.Replace(incompleteStory,
		"  orders_status: orders.status",
		"  orders_status: orders.status\n  loyalty_points_points_balance: loyalty_points.points_balance", 1)
	if err := os.WriteFile(storyPath, []byte(completeStory), 0o644); err != nil {
		t.Fatal(err)
	}

	goodGate, err := evaluateClosureCompletenessGate(ClosureGateOptions{
		RepoRoot: repo, ManifestPath: manifestPath, SpecPath: specPath, StoryPath: storyPath,
	})
	if err != nil {
		t.Fatalf("evaluateClosureCompletenessGate good: %v", err)
	}
	if goodGate.Verdict != string(VerdictPass) || goodGate.GapCount != 0 {
		t.Fatalf("expected complete spec+story to PASS gate-closure, got %+v", goodGate)
	}

	goodCheck, err := runFormalCheck(FormalCheckOptions{RepoRoot: repo})
	if err != nil {
		t.Fatalf("runFormalCheck auto-paired good: %v", err)
	}
	if goodCheck.Verdict != string(VerdictPass) || goodCheck.ProofsVerified != 2 {
		t.Fatalf("expected auto-paired formal check to PASS (closure + closure_gate), got %+v", goodCheck)
	}

	// Persist full formal check + standalone gate-closure and verify formal/all task-proof still passes cleanly!
	ledger, err := openStoryLedger(filepath.Join(repo, ".arc", "arc.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()
	if err := persistFormalCheckReport(ledger, goodCheck); err != nil {
		t.Fatalf("persistFormalCheckReport: %v", err)
	}
	if err := persistClosureGateReport(ledger, goodGate); err != nil {
		t.Fatalf("persistClosureGateReport: %v", err)
	}
	if code, handled := tryEmitFormalTaskProof(ledger, "formal", "formal/all", "all"); !handled || code != 0 {
		t.Fatalf("expected formal/all task-proof PASS after persisting single_spec gate-closure, got handled=%v code=%d", handled, code)
	}

	// 3. Verify Quint (.qnt) completeness gate with @waive annotation.
	qntSpec := `// @waive target=UNRES-01 reason="external stripe gateway mocked in protocol model"
module PayProtocol {
  var st_orders: str
  var st_loyalty_points: str
  action init = all { st_orders' = "pending", st_loyalty_points' = "waiting" }
  action tx_pay = all { st_orders == "pending", st_orders' = "paid", st_loyalty_points' = st_loyalty_points }
  action on_order_paid = all { st_orders == "paid", st_loyalty_points' = "credited", st_orders' = st_orders }
  action cancel_order = all { st_orders == "pending", st_orders' = "cancelled", st_loyalty_points' = st_loyalty_points }
}
`
	qntPath := filepath.Join(designDir, "pay_qnt.qnt")
	if err := os.WriteFile(qntPath, []byte(qntSpec), 0o644); err != nil {
		t.Fatal(err)
	}
	qntGate, err := evaluateClosureCompletenessGate(ClosureGateOptions{
		RepoRoot: repo, ManifestPath: manifestPath, SpecPath: qntPath,
	})
	if err != nil {
		t.Fatalf("evaluateClosureCompletenessGate quint: %v", err)
	}
	if qntGate.Verdict != string(VerdictPass) || qntGate.WaivedObligations != 1 {
		t.Fatalf("expected Quint completeness gate PASS with 1 waived dynamic edge, got %+v", qntGate)
	}
}
