package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestRound4UpdatePlusInsertCreatedByTxScopeClosesG4AndG1 验证created_by参与tx_scopes原子折叠并打通G1与G4闸门
func TestRound4UpdatePlusInsertCreatedByTxScopeClosesG4AndG1(t *testing.T) {
	repo := t.TempDir()
	designDir := filepath.Join(repo, "docs", "01-系统设计")
	if err := os.MkdirAll(designDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := APIClosureManifest{
		SchemaVersion: 1,
		Domain:        "pay_ledger",
		RepoRoot:      repo,
		TxScopes: []TxScopeSummary{{
			ScopeID:          "TX-01",
			ManagerKind:      "repositories.TxManager.WithTx",
			EntrySymbol:      "Service.PayOrder",
			File:             "internal/usecase/order/service.go",
			Line:             24,
			AtomicNodes:      []string{"N01_order_repo", "N02_ledger_repo"},
			TouchedTables:    []string{"orders", "payment_ledgers"},
			RollbackBranches: []string{"err_from_UpdateCAS"},
		}},
		CrossTxSplits: []CrossTxSplitPoint{{
			SplitID:          "SPLIT-01",
			Kind:             "POST_COMMIT_EVENT",
			FromNodeID:       "N02_ledger_repo",
			FromTxScopeID:    "TX-01",
			ToTarget:         "ev_ledger_recorded",
			File:             "internal/usecase/order/service.go",
			Line:             42,
			FormalObligation: "R20_CONCURRENCY_OR_R21_MID_CASCADE_CRASH",
		}},
		LeafNodes: []ClosureLeafSummary{
			{
				NodeID: "N01_order_repo", Symbol: "PGOrderRepo.UpdateCAS", Layer: "repository",
				File: "repo/order.go", Line: 20, TxScopeID: "TX-01", Mutating: true,
				StateEffects: []DBStateAccess{{Operation: "CAS_UPDATE", Table: "orders", CASExpectedFrom: []string{"pending"}, TransitionTo: "paid"}},
			},
			{
				NodeID: "N02_ledger_repo", Symbol: "PGLedgerRepo.Insert", Layer: "repository",
				File: "repo/ledger.go", Line: 15, TxScopeID: "TX-01", Mutating: true,
				StateEffects:  []DBStateAccess{{Operation: "CREATE", Table: "payment_ledgers"}},
				EmittedEvents: []string{"ev_ledger_recorded"},
			},
		},
	}
	manifestBytes, err := yaml.Marshal(&manifest)
	if err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(designDir, "pay_ledger.api-closure.yaml")
	if err := os.WriteFile(manifestPath, manifestBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	specPath := filepath.Join(designDir, "pay_ledger.closure.yaml")
	specYAML := `meta: { name: pay-ledger, version: 1 }
model_options:
  interleave_internal: true
  simulate_crash_mid_cascade: true
actors:
  user: { kind: human }
  system: { kind: system }
events:
  open_order: { source: actor }
  pay_tx: { source: actor }
  cancel_tx: { source: timer, after: "10m" }
  ev_ledger_recorded: { source: internal, sinks: ["@audit"] }
code_bindings:
  entities:
    order: { table: orders, status_column: status }
    payment_ledger: { table: payment_ledgers, status_column: status }
tx_scopes:
  TX_PAY:
    manager: "repositories.TxManager"
    atomic_transitions: [T_PAY, payment_ledger.created_by]
    tables: [orders, payment_ledgers]
    rollback_on: [err_from_UpdateCAS]
entities:
  order:
    states: [pending, paid, cancelled]
    initial: pending
    terminal: [paid, cancelled]
    created_by: { event: open_order, actor: user }
    transitions:
      - { id: T_PAY, from: pending, event: pay_tx, actor: user, to: paid, kind: normal, tx_scope: TX_PAY }
      - { id: T_CANCEL, from: pending, event: cancel_tx, actor: system, to: cancelled, kind: exception }
  payment_ledger:
    states: [recorded]
    initial: recorded
    terminal: [recorded]
    created_by:
      event: pay_tx
      actor: user
      tx_scope: TX_PAY
      post_commit_emits: [ev_ledger_recorded]
    transitions: []
`
	if err := os.WriteFile(specPath, []byte(specYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := evaluateClosureCompletenessGate(ClosureGateOptions{
		RepoRoot: repo, ManifestPath: manifestPath, SpecPath: specPath,
	})
	if err != nil {
		t.Fatalf("evaluateClosureCompletenessGate: %v", err)
	}
	if rep.Verdict != string(VerdictPass) || rep.GapCount != 0 {
		t.Fatalf("expected PASS with 0 gaps for UPDATE+INSERT created_by in tx_scopes, got verdict=%s gaps=%+v", rep.Verdict, rep.Gaps)
	}
}

// TestRound4FieldRoutesChainedGroupReturnErrRollbackAndEarlyCommitIsolation 验证字段路由、链式Group、return err回滚与BeginTx早退Commit隔离
func TestRound4FieldRoutesChainedGroupReturnErrRollbackAndEarlyCommitIsolation(t *testing.T) {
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

type TxHandle struct{}

func (t *TxHandle) Commit() error   { return nil }
func (t *TxHandle) Rollback() error { return nil }

type TxManager interface {
	WithTx(ctx context.Context, fn func(txCtx context.Context) error) error
}

type OrderRepo interface {
	UpdateCAS(ctx context.Context, id int64) error
	UpdateWithTx(ctx context.Context, tx *TxHandle, id int64) error
}

type LedgerRepo interface {
	Insert(ctx context.Context, id int64) error
}
`)

	mustWrite("internal/infrastructure/persistence/repos.go", `package persistence

import (
	"context"
	"example.com/shop/internal/domain/repositories"
)

type DBStub struct{}

func (d *DBStub) BeginTx(ctx context.Context, opts int) (*repositories.TxHandle, error) {
	return &repositories.TxHandle{}, nil
}

func (d *DBStub) ExecContext(ctx context.Context, q string, args ...int64) (int64, error) {
	return 1, nil
}

type PGOrderRepo struct {
	db *DBStub
}

func (r *PGOrderRepo) UpdateCAS(ctx context.Context, id int64) error {
	_, err := r.db.ExecContext(ctx, "UPDATE orders SET status = 'paid' WHERE id = $1 AND status = 'pending'", id)
	return err
}

func (r *PGOrderRepo) UpdateWithTx(ctx context.Context, tx *repositories.TxHandle, id int64) error {
	_, err := r.db.ExecContext(ctx, "UPDATE orders SET status = 'settled' WHERE id = $1 AND status = 'paid'", id)
	return err
}

type PGLedgerRepo struct {
	db *DBStub
}

func (r *PGLedgerRepo) Insert(ctx context.Context, id int64) error {
	_, err := r.db.ExecContext(ctx, "INSERT INTO payment_ledgers (order_id) VALUES ($1)", id)
	return err
}
`)

	mustWrite("internal/usecase/order/service.go", `package order

import (
	"context"
	"example.com/shop/internal/domain/repositories"
	"example.com/shop/internal/infrastructure/persistence"
)

type Service struct {
	db         *persistence.DBStub
	txManager  repositories.TxManager
	orderRepo  repositories.OrderRepo
	ledgerRepo repositories.LedgerRepo
}

func (s *Service) PayOrder(ctx context.Context, id int64) error {
	return s.txManager.WithTx(ctx, func(txCtx context.Context) error {
		if err := s.orderRepo.UpdateCAS(txCtx, id); err != nil {
			return err
		}
		if err := s.ledgerRepo.Insert(txCtx, id); err != nil {
			return err
		}
		return nil
	})
}

func (s *Service) SettleBeginTx(ctx context.Context, id int64, fastDone bool) error {
	tx, err := s.db.BeginTx(ctx, 0)
	if err != nil {
		return err
	}
	if fastDone {
		_ = tx.Commit()
		return nil
	}
	err = s.orderRepo.UpdateWithTx(ctx, tx, id)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}
`)

	mustWrite("internal/interface/restful/routes.go", `package restful

import (
	"context"
	"example.com/shop/internal/usecase/order"
)

type Router struct{}

func (r *Router) Group(seg string) *Router                  { return r }
func (r *Router) POST(path string, fn func(context.Context)) {}

type OrderController struct {
	uc *order.Service
}

func (c *OrderController) PayOrder(ctx context.Context) {
	_ = c.uc.PayOrder(ctx, 1)
}

func (c *OrderController) SettleBeginTx(ctx context.Context) {
	_ = c.uc.SettleBeginTx(ctx, 1, false)
}

type Controllers struct {
	Order *OrderController
}

type HTTPServer struct {
	controllers *Controllers
}

func (s *HTTPServer) RegisterRoutes(r *Router) {
	v1 := r.Group("/api").Group("/v1")
	v1.POST("/orders/:id/pay", s.controllers.Order.PayOrder)
	v1.POST("/orders/:id/settle", s.controllers.Order.SettleBeginTx)
}
`)

	manifest, err := scanAPIClosure(APIClosureScanOptions{
		RepoRoot: repo,
		Targets:  []string{"POST /api/v1/orders/:id/pay", "POST /api/v1/orders/:id/settle"},
		Domain:   "round4_routes",
	})
	if err != nil {
		t.Fatalf("scanAPIClosure: %v", err)
	}
	if len(manifest.Entries) != 2 {
		t.Fatalf("expected 2 entries from chained Group + nested struct-field routes, got %d (%+v)", len(manifest.Entries), manifest.Entries)
	}

	var payTx *TxScopeSummary
	for i := range manifest.TxScopes {
		if strings.Contains(manifest.TxScopes[i].EntrySymbol, "PayOrder") {
			payTx = &manifest.TxScopes[i]
		}
	}
	if payTx == nil {
		t.Fatalf("expected TxScope for PayOrder, got %+v", manifest.TxScopes)
	}
	foundErrRollback := false
	for _, rb := range payTx.RollbackBranches {
		if strings.Contains(rb, "UpdateCAS") || strings.Contains(rb, "Insert") || strings.HasPrefix(rb, "err_") {
			foundErrRollback = true
		}
	}
	if !foundErrRollback {
		t.Fatalf("expected idiomatic `if err != nil { return err }` rollback label on PayOrder TxScope, got %+v", payTx.RollbackBranches)
	}

	var settleUpdateNode *BusinessClosureNode
	for _, ent := range manifest.Entries {
		for i := range ent.OrderedChain {
			if strings.Contains(ent.OrderedChain[i].Symbol, "PGOrderRepo.UpdateWithTx") {
				settleUpdateNode = &ent.OrderedChain[i]
			}
		}
	}
	if settleUpdateNode == nil {
		t.Fatalf("expected PGOrderRepo.UpdateWithTx in SettleBeginTx chain, got %+v", manifest.Entries)
	}
	if settleUpdateNode.TxScopeID == "" || settleUpdateNode.TxBoundaryKind != "ATOMIC_MEMBER" {
		t.Fatalf("expected UpdateWithTx after early-return tx.Commit() branch to remain ATOMIC_MEMBER, got scope=%q kind=%q",
			settleUpdateNode.TxScopeID, settleUpdateNode.TxBoundaryKind)
	}
	for _, sp := range manifest.CrossTxSplits {
		if strings.Contains(sp.ToTarget, "UpdateWithTx") {
			t.Fatalf("early-return tx.Commit() must NOT produce fake CROSS_TX_CALL split for main-trunk UpdateWithTx: %+v", manifest.CrossTxSplits)
		}
	}
}

// TestRound4DiamondSharedLeafAcrossTxAndNonTxG3Rollback 验证跨事务菱形叶子不去重吞噬及无TxManager单表CAS回滚G3强制检查
func TestRound4DiamondSharedLeafAcrossTxAndNonTxG3Rollback(t *testing.T) {
	// Part A: Diamond shared leaf called both inside TX-01 and outside TX-01.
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
	mustWrite("internal/domain/repositories/tx.go", `package repositories

import "context"

type TxManager interface {
	WithTx(ctx context.Context, fn func(txCtx context.Context) error) error
}
`)
	mustWrite("internal/infrastructure/persistence/audit.go", `package persistence

import "context"

type DBStub struct{}

func (d *DBStub) ExecContext(ctx context.Context, q string, args ...int64) (int64, error) {
	return 1, nil
}

type SharedAuditRepo struct {
	db *DBStub
}

func (r *SharedAuditRepo) Touch(ctx context.Context, id int64) error {
	_, err := r.db.ExecContext(ctx, "INSERT INTO audit_events (entity_id) VALUES ($1)", id)
	return err
}
`)
	mustWrite("internal/usecase/diamond/service.go", `package diamond

import (
	"context"
	"example.com/shop/internal/domain/repositories"
	"example.com/shop/internal/infrastructure/persistence"
)

type Service struct {
	txManager repositories.TxManager
	auditRepo *persistence.SharedAuditRepo
}

func (s *Service) DualAudit(ctx context.Context, id int64) error {
	err := s.txManager.WithTx(ctx, func(txCtx context.Context) error {
		return s.auditRepo.Touch(txCtx, id)
	})
	if err != nil {
		return err
	}
	return s.auditRepo.Touch(ctx, id)
}
`)

	manifest, err := scanAPIClosure(APIClosureScanOptions{
		RepoRoot: repo,
		Targets:  []string{"Service.DualAudit"},
		Domain:   "diamond",
	})
	if err != nil {
		t.Fatalf("scanAPIClosure: %v", err)
	}
	var inTxLeaf, outTxLeaf bool
	for _, lf := range manifest.LeafNodes {
		if strings.Contains(lf.Symbol, "SharedAuditRepo.Touch") {
			if lf.TxScopeID != "" {
				inTxLeaf = true
			} else {
				outTxLeaf = true
			}
		}
	}
	if !inTxLeaf || !outTxLeaf {
		t.Fatalf("expected SharedAuditRepo.Touch to keep BOTH in-tx and out-of-tx leaves in manifest.LeafNodes, got %+v", manifest.LeafNodes)
	}

	// Part B: Non-TxManager single-table CAS rollback must be enforced by G3 (no 0-obligation fake PASS).
	gateRepo := t.TempDir()
	designDir := filepath.Join(gateRepo, "docs", "01-系统设计")
	if err := os.MkdirAll(designDir, 0o755); err != nil {
		t.Fatal(err)
	}
	nonTxManifest := APIClosureManifest{
		SchemaVersion: 1,
		Domain:        "cancel_cas",
		RepoRoot:      gateRepo,
		Entries: []APIEntryClosure{{
			EntryID: "POST_cancel", Category: "http_api", Method: "POST", Route: "/orders/cancel",
			HandlerSymbol: "OrderService.CancelCAS", Language: "go", File: "svc.go", Line: 10,
			OrderedChain: []BusinessClosureNode{{
				NodeID: "N01_cancel_cas", OrderIndex: 1, Depth: 0, EdgeKind: "ROOT", EdgeStatus: "RESOLVED_STATIC",
				Symbol: "PGOrderRepo.CancelCAS", Layer: "repository", File: "repo/order.go", Line: 20,
				IsLeaf: true, TxScopeID: "", TxBoundaryKind: "NONE",
				DBAccesses: []DBStateAccess{{
					Operation: "CAS_UPDATE", Table: "orders", CASExpectedFrom: []string{"pending"}, TransitionTo: "cancelled",
					File: "repo/order.go", Line: 22,
				}},
				RollbackBranches: []string{"ErrStateConflict"},
			}},
		}},
		LeafNodes: []ClosureLeafSummary{{
			NodeID: "N01_cancel_cas", Symbol: "PGOrderRepo.CancelCAS", Layer: "repository",
			File: "repo/order.go", Line: 20, Mutating: true,
			StateEffects:     []DBStateAccess{{Operation: "CAS_UPDATE", Table: "orders", CASExpectedFrom: []string{"pending"}, TransitionTo: "cancelled"}},
			RollbackBranches: []string{"ErrStateConflict"},
		}},
	}
	mBytes, err := yaml.Marshal(&nonTxManifest)
	if err != nil {
		t.Fatal(err)
	}
	mPath := filepath.Join(designDir, "cancel.api-closure.yaml")
	if err := os.WriteFile(mPath, mBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	noExcSpecPath := filepath.Join(designDir, "cancel_no_exc.closure.yaml")
	noExcSpec := `meta: { name: cancel-cas, version: 1 }
actors: { user: { kind: human } }
events: { cancel_order: { source: actor } }
entities:
  orders:
    states: [pending, cancelled]
    initial: pending
    terminal: [cancelled]
    transitions:
      - { id: T_CANCEL, from: pending, event: cancel_order, actor: user, to: cancelled, kind: normal }
`
	if err := os.WriteFile(noExcSpecPath, []byte(noExcSpec), 0o644); err != nil {
		t.Fatal(err)
	}
	repBad, err := evaluateClosureCompletenessGate(ClosureGateOptions{
		RepoRoot: gateRepo, ManifestPath: mPath, SpecPath: noExcSpecPath,
	})
	if err != nil {
		t.Fatalf("evaluateClosureCompletenessGate no-exc: %v", err)
	}
	foundG3Gap := false
	for _, g := range repBad.Gaps {
		if g.Category == "UNCOVERED_ROLLBACK_BRANCH" {
			foundG3Gap = true
		}
	}
	if !foundG3Gap {
		t.Fatalf("expected G3 UNCOVERED_ROLLBACK_BRANCH for non-TxScope CAS node without exception/race_policy, got verdict=%s gaps=%+v",
			repBad.Verdict, repBad.Gaps)
	}

	withExcSpecPath := filepath.Join(designDir, "cancel_with_exc.closure.yaml")
	withExcSpec := strings.Replace(noExcSpec, "kind: normal", "kind: exception", 1)
	if err := os.WriteFile(withExcSpecPath, []byte(withExcSpec), 0o644); err != nil {
		t.Fatal(err)
	}
	repOK, err := evaluateClosureCompletenessGate(ClosureGateOptions{
		RepoRoot: gateRepo, ManifestPath: mPath, SpecPath: withExcSpecPath,
	})
	if err != nil {
		t.Fatalf("evaluateClosureCompletenessGate with-exc: %v", err)
	}
	if repOK.Verdict != string(VerdictPass) || repOK.GapCount != 0 {
		t.Fatalf("expected PASS once exception branch is modeled on non-TxScope CAS table, got verdict=%s gaps=%+v", repOK.Verdict, repOK.Gaps)
	}
}

// TestRound4ValidateTraceCreatedByCodeBindingsExprAndDeriveG6 验证validate-trace的created_by/code_bindings/expr求值及derive直通G6
func TestRound4ValidateTraceCreatedByCodeBindingsExprAndDeriveG6(t *testing.T) {
	repo := t.TempDir()
	designDir := filepath.Join(repo, "docs", "01-系统设计")
	storyDir := filepath.Join(repo, "docs", "07-测试质量")
	if err := os.MkdirAll(designDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(storyDir, 0o755); err != nil {
		t.Fatal(err)
	}

	specPath := filepath.Join(designDir, "checkout.closure.yaml")
	specYAML := `meta: { name: checkout, version: 1 }
variables:
  balance: { init: 100, min: 0, max: 100 }
actors:
  user: { kind: human }
events:
  create_order: { source: actor }
  pay: { source: actor }
  cancel: { source: actor }
  open_wallet: { source: actor }
  debit: { source: actor }
code_bindings:
  entities:
    order: { table: orders, status_column: status, amount_columns: [total_cents] }
    wallet: { table: wallets, status_column: status, amount_columns: [available_cents] }
entities:
  order:
    states: [pending, paid, cancelled]
    initial: pending
    terminal: [paid, cancelled]
    created_by: { event: create_order, actor: user }
    transitions:
      - { id: T_PAY, from: pending, event: pay, actor: user, to: paid, kind: normal }
      - { id: T_CANCEL, from: pending, event: cancel, actor: user, to: cancelled, kind: exception }
  wallet:
    states: [active, debited]
    initial: active
    terminal: [debited]
    created_by: { event: open_wallet, actor: user }
    transitions:
      - { id: T_DEBIT, from: active, event: debit, actor: user, to: debited, kind: normal }
invariants:
  - id: INV-BAL
    desc: "支付后钱包必须已扣款且余额守恒为50"
    expr: "order != 'paid' or (wallet == 'debited' and balance == 50)"
`
	if err := os.WriteFile(specPath, []byte(specYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Valid trace starting with created_by (NONE -> pending) using table-bound keys (orders.create_order & orders_status).
	validSteps := []observedTraceStep{
		{
			StepIndex:   1,
			RouteID:     "r_create",
			Choice:      "orders.create_order",
			BeforeState: FactMap{"orders_status": FactString("NONE")},
			AfterState:  FactMap{"orders_status": FactString("pending"), "balance": FactInt(100)},
		},
		{
			StepIndex:   2,
			RouteID:     "r_pay",
			Choice:      "orders.pay",
			BeforeState: FactMap{"orders_status": FactString("pending")},
			AfterState:  FactMap{"orders_status": FactString("paid"), "wallets_status": FactString("debited"), "balance": FactInt(50)},
		},
	}
	repOK, err := validateTracesAgainstSpec(specPath, "valid.jsonl", validSteps)
	if err != nil {
		t.Fatalf("validateTracesAgainstSpec valid: %v", err)
	}
	if repOK.Verdict != string(VerdictPass) || repOK.StepsMatched != 2 {
		t.Fatalf("expected PASS for created_by + code_bindings + expr invariant, got verdict=%s findings=%+v", repOK.Verdict, repOK.Findings)
	}

	// 2. Violating trace with negative balance (-10) MUST fail expr invariant / variable min bound!
	badSteps := []observedTraceStep{
		{
			StepIndex:   1,
			RouteID:     "r_pay_neg",
			Choice:      "orders.pay",
			BeforeState: FactMap{"orders_status": FactString("pending")},
			AfterState:  FactMap{"orders_status": FactString("paid"), "wallets_status": FactString("debited"), "balance": FactInt(-10)},
		},
	}
	repBad, err := validateTracesAgainstSpec(specPath, "neg.jsonl", badSteps)
	if err != nil {
		t.Fatalf("validateTracesAgainstSpec bad: %v", err)
	}
	if repBad.Verdict != string(VerdictFail) || repBad.FailCount == 0 {
		t.Fatalf("expected FAIL when runtime balance=-10 violates expr invariant / min bound, got verdict=%s findings=%+v", repBad.Verdict, repBad.Findings)
	}

	// 3. formal derive -> story.yaml must pass BOTH lintStory and gate-closure G6 world_flags check!
	derivedStoryPath := filepath.Join(storyDir, "checkout.story.yaml")
	if _, err := deriveFormalArtifacts(FormalDeriveOptions{
		SpecPath: specPath,
		OutStory: derivedStoryPath,
	}); err != nil {
		t.Fatalf("deriveFormalArtifacts: %v", err)
	}
	story, err := loadStoryline(derivedStoryPath)
	if err != nil {
		t.Fatalf("loadStoryline derived: %v", err)
	}
	lintRep := lintStory(story, nil, 20)
	if lintRep.Status != "PASS" {
		t.Fatalf("expected derived story.yaml to pass lintStory, got %+v", lintRep)
	}

	manifest := APIClosureManifest{
		SchemaVersion: 1,
		Domain:        "checkout",
		RepoRoot:      repo,
		SuggestedWorldFlags: map[string]string{
			"orders_status":           "orders.status",
			"orders_total_cents":      "orders.total_cents",
			"wallets_status":          "wallets.status",
			"wallets_available_cents": "wallets.available_cents",
		},
	}
	mBytes, err := yaml.Marshal(&manifest)
	if err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(designDir, "checkout.api-closure.yaml")
	if err := os.WriteFile(manifestPath, mBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	gateRep, err := evaluateClosureCompletenessGate(ClosureGateOptions{
		RepoRoot: repo, ManifestPath: manifestPath, SpecPath: specPath, StoryPath: derivedStoryPath,
	})
	if err != nil {
		t.Fatalf("evaluateClosureCompletenessGate derived story: %v", err)
	}
	for _, g := range gateRep.Gaps {
		if g.Category == "UNBOUND_STORY_WORLD_FLAG" {
			t.Fatalf("expected derived story.yaml to satisfy all G6 world_flags, got gap: %+v (story world_flags=%+v)", g, story.WorldFlags)
		}
	}
}

// TestRound4FormalEngineTLACfgAndQuintFlags 验证TLA+缺失.cfg自动合成与Quint自动传入--main/--invariant/--temporal
func TestRound4FormalEngineTLACfgAndQuintFlags(t *testing.T) {
	tmp := t.TempDir()
	artDir := filepath.Join(tmp, "art")
	tlaPath := filepath.Join(tmp, "pay_auto.tla")
	tlaSrc := `---------------------------- MODULE PayAuto ----------------------------
VARIABLES st_order
Init == st_order = "NONE"
Next == st_order' = "paid"
Spec == Init /\ [][Next]_<<st_order>> /\ WF_<<st_order>>(Next)
SafetyInv == TRUE
EventuallyComplete == <>(st_order = "paid")
Live_Settle == []((st_order = "NONE") => <>(st_order = "paid"))
=============================================================================
`
	if err := os.WriteFile(tlaPath, []byte(tlaSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgPath, ok := resolveOrSynthesizeTLAConfig(tlaPath, artDir)
	if !ok {
		t.Fatal("expected resolveOrSynthesizeTLAConfig to synthesize .cfg when missing")
	}
	cfgBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read synthesized cfg: %v", err)
	}
	cfgText := string(cfgBytes)
	for _, want := range []string{"SPECIFICATION Spec", "INVARIANT SafetyInv", "PROPERTY EventuallyComplete", "PROPERTY Live_Settle"} {
		if !strings.Contains(cfgText, want) {
			t.Fatalf("expected synthesized .cfg to contain %q, got:\n%s", want, cfgText)
		}
	}

	qntSrc := `module PayModel {
  var st_order: str
  action init = { st_order' = "NONE" }
  action step = { st_order' = "paid" }
  val safetyInv = true
  temporal eventuallyComplete = eventually(st_order == "paid")
  temporal live_settle = always(not(st_order == "NONE") or eventually(st_order == "paid"))
}
`
	qArgs := buildQuintVerifyArgs(filepath.Join(tmp, "pay_file.qnt"), filepath.Join(artDir, "pay.itf.json"), qntSrc)
	joined := strings.Join(qArgs, " ")
	for _, want := range []string{"--main=PayModel", "--invariant=safetyInv", "--temporal=eventuallyComplete,live_settle"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected buildQuintVerifyArgs to include %q, got %v", want, qArgs)
		}
	}
}
