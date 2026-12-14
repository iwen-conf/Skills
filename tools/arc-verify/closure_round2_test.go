package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestRound2FourLayerCtxTxPropagationConstructorDIAndDeepSelector 验证四层ctx事务透传、跨包构造函数实参DI消歧与多级选择器解析
func TestRound2FourLayerCtxTxPropagationConstructorDIAndDeepSelector(t *testing.T) {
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

	mustWrite("internal/domain/repositories/contracts.go", `package repositories

import "context"

type TxManager interface {
	WithTx(ctx context.Context, fn func(txCtx context.Context) error) error
}

type OrderRepo interface {
	UpdateCAS(ctx context.Context, id int64) error
}

type FeeCalculator interface {
	Calc(ctx context.Context, amount int64) (int64, error)
}

type NotifyGateway interface {
	Send(ctx context.Context, id int64) error
}
`)

	mustWrite("internal/infrastructure/persistence/order_repo.go", `package persistence

import (
	"context"
	"errors"
)

var ErrOrderConflict = errors.New("order conflict")

type DBStub struct{}

func (d *DBStub) ExecContext(ctx context.Context, q string, args ...int64) (int64, error) {
	return 1, nil
}

type PGOrderRepo struct {
	db *DBStub
}

func NewPGOrderRepo(db *DBStub) *PGOrderRepo {
	return &PGOrderRepo{db: db}
}

func (r *PGOrderRepo) UpdateCAS(ctx context.Context, id int64) error {
	rows, err := r.db.ExecContext(ctx, "UPDATE orders SET status = 'paid' WHERE id = $1 AND status = 'pending'", id)
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrOrderConflict
	}
	return nil
}
`)

	mustWrite("internal/infrastructure/billing/fee_calc.go", `package billing

import "context"

type StandardFeeCalc struct{}

func NewStandardFeeCalc() *StandardFeeCalc { return &StandardFeeCalc{} }

func (c *StandardFeeCalc) Calc(ctx context.Context, amount int64) (int64, error) {
	return amount / 10, nil
}

type VIPFeeCalc struct{}

func NewVIPFeeCalc() *VIPFeeCalc { return &VIPFeeCalc{} }

func (c *VIPFeeCalc) Calc(ctx context.Context, amount int64) (int64, error) {
	return amount / 20, nil
}
`)

	mustWrite("internal/infrastructure/notify/notifiers.go", `package notify

import "context"

type SMSNotifier struct{}

func (n *SMSNotifier) Send(ctx context.Context, id int64) error { return nil }

type EmailNotifier struct{}

func (n *EmailNotifier) Send(ctx context.Context, id int64) error { return nil }
`)

	mustWrite("internal/usecase/pay/usecase.go", `package pay

import (
	"context"
	"example.com/shop/internal/domain/repositories"
)

type Repos struct {
	Order repositories.OrderRepo
}

func NewRepos(orderRepo repositories.OrderRepo) *Repos {
	return &Repos{Order: orderRepo}
}

type Gateways struct {
	Notify repositories.NotifyGateway
}

type PayUseCase struct {
	repos    *Repos
	feeCalc  repositories.FeeCalculator
	gateways *Gateways
}

func NewUseCase(r *Repos, fc repositories.FeeCalculator, g *Gateways) *PayUseCase {
	uc := &PayUseCase{repos: r, gateways: g}
	uc.feeCalc = fc
	return uc
}

func (s *PayUseCase) Pay(ctx context.Context, id int64) error {
	if _, err := s.feeCalc.Calc(ctx, 100); err != nil {
		return err
	}
	if err := s.repos.Order.UpdateCAS(ctx, id); err != nil {
		return err
	}
	return s.gateways.Notify.Send(context.Background(), id)
}
`)

	mustWrite("internal/workflow/pay_workflow.go", `package workflow

import (
	"context"
	"example.com/shop/internal/domain/repositories"
	"example.com/shop/internal/usecase/pay"
)

type PayWorkflow struct {
	txManager repositories.TxManager
	payUC     *pay.PayUseCase
}

func (w *PayWorkflow) ExecutePay(ctx context.Context, id int64) error {
	return w.txManager.WithTx(ctx, func(txCtx context.Context) error {
		return w.payUC.Pay(txCtx, id)
	})
}
`)

	mustWrite("internal/interface/controllers/pay_controller.go", `package controllers

import (
	"context"
	"example.com/shop/internal/workflow"
)

type PayController struct {
	wf *workflow.PayWorkflow
}

func (c *PayController) Pay(ctx context.Context) error {
	return c.wf.ExecutePay(ctx, 42)
}
`)

	mustWrite("internal/assembly/wire.go", `package assembly

import (
	"example.com/shop/internal/infrastructure/billing"
	"example.com/shop/internal/infrastructure/persistence"
	"example.com/shop/internal/usecase/pay"
)

func WireApp(db *persistence.DBStub) *pay.PayUseCase {
	orderRepo := persistence.NewPGOrderRepo(db)
	vipCalc := billing.NewVIPFeeCalc()
	repos := pay.NewRepos(orderRepo)
	return pay.NewUseCase(repos, vipCalc, &pay.Gateways{})
}
`)

	manifest, err := scanAPIClosure(APIClosureScanOptions{
		RepoRoot: repo,
		Targets:  []string{"PayController.Pay"},
		Domain:   "four_layer_pay",
	})
	if err != nil {
		t.Fatalf("scanAPIClosure: %v", err)
	}
	if len(manifest.Entries) != 1 {
		t.Fatalf("expected 1 matched entry, got %d", len(manifest.Entries))
	}
	chain := manifest.Entries[0].OrderedChain
	var repoNode, vipNode, stdNode *BusinessClosureNode
	for i := range chain {
		n := &chain[i]
		switch {
		case strings.Contains(n.Symbol, "PGOrderRepo.UpdateCAS"):
			repoNode = n
		case strings.Contains(n.Symbol, "VIPFeeCalc.Calc"):
			vipNode = n
		case strings.Contains(n.Symbol, "StandardFeeCalc.Calc"):
			stdNode = n
		}
	}
	if repoNode == nil {
		t.Fatalf("expected 3-level selector s.repos.Order.UpdateCAS to resolve PGOrderRepo.UpdateCAS, got chain=%+v", chain)
	}
	if repoNode.TxScopeID != "TX-01" || repoNode.TxBoundaryKind != "ATOMIC_MEMBER" {
		t.Fatalf("expected 4th-layer PGOrderRepo.UpdateCAS to inherit TX-01 ATOMIC_MEMBER via ctx propagation, got scope=%q kind=%q",
			repoNode.TxScopeID, repoNode.TxBoundaryKind)
	}
	if len(manifest.TxScopes) != 1 {
		t.Fatalf("expected 1 TxScope TX-01, got %+v", manifest.TxScopes)
	}
	hasOrders := false
	for _, tbl := range manifest.TxScopes[0].TouchedTables {
		if tbl == "orders" {
			hasOrders = true
		}
	}
	if !hasOrders {
		t.Fatalf("expected orders in TX-01 TouchedTables, got %+v", manifest.TxScopes[0].TouchedTables)
	}
	hasRollback := false
	for _, rb := range manifest.TxScopes[0].RollbackBranches {
		if rb == "ErrOrderConflict" {
			hasRollback = true
		}
	}
	if !hasRollback {
		t.Fatalf("expected ErrOrderConflict in TX-01 RollbackBranches, got %+v", manifest.TxScopes[0].RollbackBranches)
	}
	if vipNode == nil || stdNode != nil {
		t.Fatalf("expected cross-package constructor DI to resolve VIPFeeCalc (not StandardFeeCalc), got vip=%v std=%v", vipNode, stdNode)
	}
	if vipNode.TxScopeID != "TX-01" {
		t.Fatalf("expected VIPFeeCalc.Calc to inherit TX-01, got %q", vipNode.TxScopeID)
	}
	foundUnresNotify := false
	for _, ue := range manifest.UnresolvedEdges {
		if strings.Contains(ue.CallExpr, "Notify.Send") && len(ue.Candidates) == 2 {
			foundUnresNotify = true
		}
	}
	if !foundUnresNotify {
		t.Fatalf("expected unwired 3-level interface s.gateways.Notify.Send in UnresolvedEdges with 2 candidates, got %+v", manifest.UnresolvedEdges)
	}
}

// TestRound2ImplicitFKMultiHopWithoutPhysicalReferences 验证无物理REFERENCES声明时基于*_id命名约定的多跳外键推断
func TestRound2ImplicitFKMultiHopWithoutPhysicalReferences(t *testing.T) {
	repo := t.TempDir()
	sqlPath := filepath.Join(repo, "migrations", "001_no_fk.sql")
	if err := os.MkdirAll(filepath.Dir(sqlPath), 0o755); err != nil {
		t.Fatal(err)
	}
	schema := `
CREATE TABLE orders (
	id BIGINT PRIMARY KEY,
	status VARCHAR(16) NOT NULL
);
CREATE TABLE order_shipments (
	id BIGINT PRIMARY KEY,
	order_id BIGINT NOT NULL,
	status VARCHAR(16) NOT NULL
);
CREATE TABLE shipment_tracks (
	id BIGINT PRIMARY KEY,
	order_shipment_id BIGINT NOT NULL,
	track_state VARCHAR(16) NOT NULL
);
`
	if err := os.WriteFile(sqlPath, []byte(schema), 0o644); err != nil {
		t.Fatal(err)
	}

	recScan, err := scanWorldFlagsWithOptions(repo, "orders.id", true, 6)
	if err != nil {
		t.Fatalf("scanWorldFlagsWithOptions: %v", err)
	}
	if recScan.SuggestedFlags["order_shipments_status"] == "" {
		t.Fatalf("expected 1-hop implicit *_id table order_shipments_status, got %+v", recScan.SuggestedFlags)
	}
	if recScan.SuggestedFlags["shipment_tracks_track_state"] == "" {
		t.Fatalf("expected 2-hop implicit *_id table shipment_tracks_track_state, got %+v", recScan.SuggestedFlags)
	}
}

// TestRound2RejectsSubstringTableAndGlobalG3G4G5FakeGreen 验证禁止表名子串假绿并逐个核对G3回滚、G4多表聚合与G5环路终止
func TestRound2RejectsSubstringTableAndGlobalG3G4G5FakeGreen(t *testing.T) {
	repo := t.TempDir()
	designDir := filepath.Join(repo, "docs", "01-系统设计")
	if err := os.MkdirAll(designDir, 0o755); err != nil {
		t.Fatal(err)
	}

	writeManifest := func(name string, m APIClosureManifest) string {
		raw, err := yaml.Marshal(&m)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(designDir, name)
		if err := os.WriteFile(p, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	hasGap := func(rep *ClosureCompletenessReport, cat, targetSub string) bool {
		for _, g := range rep.Gaps {
			if g.Category == cat && (targetSub == "" || strings.Contains(g.Target, targetSub)) {
				return true
			}
		}
		return false
	}

	// Case A (Fix 3): Spec models only `orders`, code mutates `order_refunds` -> MUST fail UNCOVERED_DB_MUTATION!
	manifestA := writeManifest("case_a.api-closure.yaml", APIClosureManifest{
		SchemaVersion: 1,
		Entries: []APIEntryClosure{{
			EntryID: "POST_refund", HandlerSymbol: "RefundRepo.Create",
			OrderedChain: []BusinessClosureNode{{
				NodeID: "N01_refund", OrderIndex: 1, Symbol: "RefundRepo.Create", IsLeaf: true,
				DBAccesses: []DBStateAccess{{Operation: "CREATE", Table: "order_refunds", File: "repo.go", Line: 12}},
			}},
		}},
		LeafNodes: []ClosureLeafSummary{{
			NodeID: "N01_refund", Symbol: "RefundRepo.Create", Mutating: true,
			StateEffects: []DBStateAccess{{Operation: "CREATE", Table: "order_refunds"}},
		}},
	})
	specOnlyOrders := `meta: { name: only-orders, version: 1 }
actors: { user: { kind: human } }
events: { pay: { source: actor } }
entities:
  orders:
    states: [pending, paid]
    initial: pending
    terminal: [paid]
    transitions:
      - { id: T1, from: pending, event: pay, actor: user, to: paid, kind: normal }
`
	specAPath := filepath.Join(designDir, "case_a.closure.yaml")
	if err := os.WriteFile(specAPath, []byte(specOnlyOrders), 0o644); err != nil {
		t.Fatal(err)
	}
	repA, err := evaluateClosureCompletenessGate(ClosureGateOptions{RepoRoot: repo, ManifestPath: manifestA, SpecPath: specAPath})
	if err != nil {
		t.Fatalf("Case A gate: %v", err)
	}
	if repA.Verdict == string(VerdictPass) || !hasGap(repA, "UNCOVERED_DB_MUTATION", "order_refunds") {
		t.Fatalf("expected UNCOVERED_DB_MUTATION for order_refunds when only orders is modeled, got %+v", repA)
	}
	// Adding explicit code_bindings.entities.refund.table: order_refunds must clear UNCOVERED_DB_MUTATION.
	specABound := specOnlyOrders + `code_bindings:
  entities:
    refund: { table: order_refunds }
`
	specABoundPath := filepath.Join(designDir, "case_a_bound.closure.yaml")
	if err := os.WriteFile(specABoundPath, []byte(specABound), 0o644); err != nil {
		t.Fatal(err)
	}
	repABound, err := evaluateClosureCompletenessGate(ClosureGateOptions{RepoRoot: repo, ManifestPath: manifestA, SpecPath: specABoundPath})
	if err != nil {
		t.Fatalf("Case A bound gate: %v", err)
	}
	if hasGap(repABound, "UNCOVERED_DB_MUTATION", "order_refunds") {
		t.Fatalf("expected explicit code_bindings.entities.refund.table to cover order_refunds, got %+v", repABound)
	}

	// Case B (Fix 2 - G3): `orders` has ignores+race_policy (NO kind: exception), unrelated `loyalty_points` has kind: exception -> TX-01 rollback MUST FAIL!
	manifestB := writeManifest("case_b.api-closure.yaml", APIClosureManifest{
		SchemaVersion: 1,
		TxScopes: []TxScopeSummary{{
			ScopeID: "TX-01", TouchedTables: []string{"orders"}, RollbackBranches: []string{"ErrStateConflict"}, File: "svc.go", Line: 20,
		}},
	})
	specB := `meta: { name: g3-check, version: 1 }
actors: { user: { kind: human } }
events:
  pay: { source: actor }
  skip_pts: { source: actor }
entities:
  orders:
    states: [pending, paid]
    initial: pending
    terminal: [paid]
    transitions:
      - { id: T1, from: pending, event: pay, actor: user, to: paid, kind: normal }
    ignores:
      - { event: pay, states: ["@terminal"], reason: "idem" }
    race_policy:
      pending: "CAS status"
  loyalty_points:
    states: [waiting, skipped]
    initial: waiting
    terminal: [skipped]
    transitions:
      - { id: L1, from: waiting, event: skip_pts, actor: user, to: skipped, kind: exception }
`
	specBPath := filepath.Join(designDir, "case_b.closure.yaml")
	if err := os.WriteFile(specBPath, []byte(specB), 0o644); err != nil {
		t.Fatal(err)
	}
	repB, err := evaluateClosureCompletenessGate(ClosureGateOptions{RepoRoot: repo, ManifestPath: manifestB, SpecPath: specBPath})
	if err != nil {
		t.Fatalf("Case B gate: %v", err)
	}
	if !hasGap(repB, "UNCOVERED_ROLLBACK_BRANCH", "TX-01") {
		t.Fatalf("expected G3 UNCOVERED_ROLLBACK_BRANCH on TX-01 despite ignores/race_policy and unrelated exception, got %+v", repB)
	}

	// Case C (Fix 2 - G4): TX-01 aggregated in tx_scopes, TX-02 (shipments + inventories) NOT aggregated -> MUST FAIL on TX-02!
	manifestC := writeManifest("case_c.api-closure.yaml", APIClosureManifest{
		SchemaVersion: 1,
		TxScopes: []TxScopeSummary{
			{ScopeID: "TX-01", TouchedTables: []string{"orders", "wallets"}, File: "pay.go", Line: 10},
			{ScopeID: "TX-02", TouchedTables: []string{"shipments", "inventories"}, File: "ship.go", Line: 25},
		},
	})
	specC := `meta: { name: g4-check, version: 1 }
model_options:
  interleave_internal: true
  simulate_crash_mid_cascade: true
actors: { user: { kind: human } }
events:
  pay: { source: actor }
  ship: { source: actor }
tx_scopes:
  TX-01:
    manager: "TxManager"
    atomic_transitions: [T_ORD, T_WAL]
    tables: [orders, wallets]
entities:
  orders:
    states: [pending, paid]
    initial: pending
    terminal: [paid]
    transitions:
      - { id: T_ORD, from: pending, event: pay, actor: user, to: paid, kind: normal, tx_scope: TX-01 }
  wallets:
    states: [ready, debited]
    initial: ready
    terminal: [debited]
    transitions:
      - { id: T_WAL, from: ready, event: pay, actor: user, to: debited, kind: normal, tx_scope: TX-01 }
  shipments:
    states: [init, shipped]
    initial: init
    terminal: [shipped]
    transitions:
      - { id: T_SHIP, from: init, event: ship, actor: user, to: shipped, kind: normal }
  inventories:
    states: [reserved, deducted]
    initial: reserved
    terminal: [deducted]
    transitions:
      - { id: T_INV, from: reserved, event: ship, actor: user, to: deducted, kind: normal }
`
	specCPath := filepath.Join(designDir, "case_c.closure.yaml")
	if err := os.WriteFile(specCPath, []byte(specC), 0o644); err != nil {
		t.Fatal(err)
	}
	repC, err := evaluateClosureCompletenessGate(ClosureGateOptions{RepoRoot: repo, ManifestPath: manifestC, SpecPath: specCPath})
	if err != nil {
		t.Fatalf("Case C gate: %v", err)
	}
	if !hasGap(repC, "UNAGGREGATED_ATOMIC_TX", "TX-02") || hasGap(repC, "UNAGGREGATED_ATOMIC_TX", "TX-01") {
		t.Fatalf("expected G4 UNAGGREGATED_ATOMIC_TX on TX-02 only, got %+v", repC)
	}

	// Case D (Fix 2 - G5): Generic EventuallyComplete / eventually(complete) and unrelated terminates_by MUST NOT pass CYCLE-01!
	manifestD := writeManifest("case_d.api-closure.yaml", APIClosureManifest{
		SchemaVersion: 1,
		CycleEdges: []ClosureCycleEdge{{
			CycleID: "CYCLE-01", FromNodeID: "N02", ToNodeID: "N01", ToSymbol: "BillingService.StepA",
			SCCMembers: []string{"BillingService.StepA", "BillingService.StepB"}, File: "billing.go", Line: 30,
			FormalObligation: "R13_TERMINATES_BY",
		}},
	})
	tlaGeneric := `---------------------------- MODULE Billing ----------------------------
VARIABLES st_order
Init == st_order = "NONE"
Complete == st_order = "done"
EventuallyComplete == <>Complete
=============================================================================
`
	tlaPath := filepath.Join(designDir, "case_d.tla")
	if err := os.WriteFile(tlaPath, []byte(tlaGeneric), 0o644); err != nil {
		t.Fatal(err)
	}
	repDTLA, err := evaluateClosureCompletenessGate(ClosureGateOptions{RepoRoot: repo, ManifestPath: manifestD, SpecPath: tlaPath})
	if err != nil {
		t.Fatalf("Case D TLA gate: %v", err)
	}
	if !hasGap(repDTLA, "UNCOVERED_CYCLE_TERMINATION", "CYCLE-01") {
		t.Fatalf("expected G5 UNCOVERED_CYCLE_TERMINATION on generic TLA+ EventuallyComplete, got %+v", repDTLA)
	}

	qntGeneric := `module Billing {
  var st_order: str
  action init = all { st_order' = "NONE" }
  val complete = st_order == "done"
  temporal eventuallyComplete = eventually(complete)
}
`
	qntPath := filepath.Join(designDir, "case_d.qnt")
	if err := os.WriteFile(qntPath, []byte(qntGeneric), 0o644); err != nil {
		t.Fatal(err)
	}
	repDQnt, err := evaluateClosureCompletenessGate(ClosureGateOptions{RepoRoot: repo, ManifestPath: manifestD, SpecPath: qntPath})
	if err != nil {
		t.Fatalf("Case D Quint gate: %v", err)
	}
	if !hasGap(repDQnt, "UNCOVERED_CYCLE_TERMINATION", "CYCLE-01") {
		t.Fatalf("expected G5 UNCOVERED_CYCLE_TERMINATION on generic Quint eventuallyComplete, got %+v", repDQnt)
	}

	closureUnrelatedCycle := `meta: { name: g5-closure, version: 1 }
actors: { system: { kind: system } }
events: { retry_pts: { source: timer, after: "1m" } }
entities:
  loyalty_points:
    states: [retrying, done]
    initial: retrying
    terminal: [done]
    transitions:
      - { id: T_RETRY, from: retrying, event: retry_pts, actor: system, to: retrying, kind: normal, terminates_by: "retry_budget <= 3" }
`
	closureDUnrelPath := filepath.Join(designDir, "case_d_unrel.closure.yaml")
	if err := os.WriteFile(closureDUnrelPath, []byte(closureUnrelatedCycle), 0o644); err != nil {
		t.Fatal(err)
	}
	repDUnrel, err := evaluateClosureCompletenessGate(ClosureGateOptions{RepoRoot: repo, ManifestPath: manifestD, SpecPath: closureDUnrelPath})
	if err != nil {
		t.Fatalf("Case D unrelated closure gate: %v", err)
	}
	if !hasGap(repDUnrel, "UNCOVERED_CYCLE_TERMINATION", "CYCLE-01") {
		t.Fatalf("expected G5 UNCOVERED_CYCLE_TERMINATION when terminates_by is only on unrelated entity, got %+v", repDUnrel)
	}

	closureBoundCycle := closureUnrelatedCycle + `code_bindings:
  cycle_terminations:
    CYCLE-01: T_RETRY
`
	closureDBoundPath := filepath.Join(designDir, "case_d_bound.closure.yaml")
	if err := os.WriteFile(closureDBoundPath, []byte(closureBoundCycle), 0o644); err != nil {
		t.Fatal(err)
	}
	repDBound, err := evaluateClosureCompletenessGate(ClosureGateOptions{RepoRoot: repo, ManifestPath: manifestD, SpecPath: closureDBoundPath})
	if err != nil {
		t.Fatalf("Case D bound closure gate: %v", err)
	}
	if repDBound.Verdict != string(VerdictPass) {
		t.Fatalf("expected G5 PASS when CYCLE-01 is explicitly bound to T_RETRY with terminates_by, got %+v", repDBound)
	}
}
