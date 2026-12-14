package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRound3WithTxOuterCtxEscapeAndASTBlindSpots 验证WithTx外层ctx逃逸拦截、嵌套实参/回调闭包、:=返回类型与TypeSwitch/Select遍历
func TestRound3WithTxOuterCtxEscapeAndASTBlindSpots(t *testing.T) {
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

	mustWrite("internal/domain/events/events.go", `package events

type OrderPaid struct {
	OrderID int64
}
`)

	mustWrite("internal/pkg/retry/retry.go", `package retry

import "context"

func Do(ctx context.Context, fn func() error) error {
	return fn()
}
`)

	mustWrite("internal/domain/repositories/contracts.go", `package repositories

import "context"

type TxManager interface {
	WithTx(ctx context.Context, fn func(txCtx context.Context) error) error
}

type OrderRepo interface {
	UpdateCAS(ctx context.Context, id int64) error
}

type WalletRepo interface {
	DebitEscape(ctx context.Context, id int64) error
}
`)

	mustWrite("internal/infrastructure/persistence/repos.go", `package persistence

import "context"

type DBStub struct{}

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

type PGWalletRepo struct {
	db *DBStub
}

func (r *PGWalletRepo) DebitEscape(ctx context.Context, id int64) error {
	_, err := r.db.ExecContext(ctx, "UPDATE wallets SET available_cents = available_cents - 10 WHERE user_id = $1 AND available_cents >= 10", id)
	return err
}

type AuditHelper struct {
	db *DBStub
}

func (a *AuditHelper) RecordAudit(ctx context.Context, id int64) error {
	_, err := a.db.ExecContext(ctx, "INSERT INTO audit_logs (order_id) VALUES ($1)", id)
	return err
}

type HelperFactory struct{}

func (f *HelperFactory) BuildHelper() *AuditHelper {
	return &AuditHelper{}
}
`)

	mustWrite("internal/usecase/pay/service.go", `package pay

import (
	"context"
	"fmt"
	"example.com/shop/internal/domain/events"
	"example.com/shop/internal/domain/repositories"
	"example.com/shop/internal/infrastructure/persistence"
	"example.com/shop/internal/pkg/retry"
)

type Service struct {
	txManager  repositories.TxManager
	orderRepo  repositories.OrderRepo
	walletRepo repositories.WalletRepo
	factory    *persistence.HelperFactory
}

func (s *Service) PayWithEscapeAndSwitches(ctx context.Context, id int64, msg interface{}, done <-chan struct{}) error {
	err := s.txManager.WithTx(ctx, func(txCtx context.Context) error {
		if err := retry.Do(txCtx, func() error {
			return s.orderRepo.UpdateCAS(txCtx, id)
		}); err != nil {
			return err
		}
		// Intentional bug under test: outer non-tx ctx passed inside WithTx + wrapped in fmt.Errorf!
		return fmt.Errorf("debit failed: %w", s.walletRepo.DebitEscape(ctx, id))
	})
	if err != nil {
		return err
	}
	helper := s.factory.BuildHelper()
	switch ev := msg.(type) {
	case events.OrderPaid:
		select {
		case <-done:
			return helper.RecordAudit(ctx, ev.OrderID)
		}
	}
	return nil
}
`)

	manifest, err := scanAPIClosure(APIClosureScanOptions{
		RepoRoot: repo,
		Targets:  []string{"Service.PayWithEscapeAndSwitches"},
		Domain:   "round3_escape",
	})
	if err != nil {
		t.Fatalf("scanAPIClosure: %v", err)
	}
	if len(manifest.Entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(manifest.Entries))
	}
	var orderNode, walletNode, auditNode *BusinessClosureNode
	for i := range manifest.Entries[0].OrderedChain {
		n := &manifest.Entries[0].OrderedChain[i]
		switch {
		case strings.Contains(n.Symbol, "PGOrderRepo.UpdateCAS"):
			orderNode = n
		case strings.Contains(n.Symbol, "PGWalletRepo.DebitEscape"):
			walletNode = n
		case strings.Contains(n.Symbol, "AuditHelper.RecordAudit"):
			auditNode = n
		}
	}
	if orderNode == nil {
		t.Fatalf("expected retry.Do callback call PGOrderRepo.UpdateCAS to be scanned, chain=%+v", manifest.Entries[0].OrderedChain)
	}
	if orderNode.TxScopeID != "TX-01" || orderNode.TxBoundaryKind != "ATOMIC_MEMBER" {
		t.Fatalf("expected PGOrderRepo.UpdateCAS inside retry.Do(txCtx) to stay in TX-01 ATOMIC_MEMBER, got scope=%q kind=%q",
			orderNode.TxScopeID, orderNode.TxBoundaryKind)
	}
	if walletNode == nil {
		t.Fatalf("expected fmt.Errorf-wrapped PGWalletRepo.DebitEscape to be scanned, chain=%+v", manifest.Entries[0].OrderedChain)
	}
	if walletNode.TxScopeID != "" || walletNode.TxBoundaryKind != "CROSS_TX" {
		t.Fatalf("expected outer-ctx DebitEscape inside WithTx to escape TX-01 as CROSS_TX, got scope=%q kind=%q",
			walletNode.TxScopeID, walletNode.TxBoundaryKind)
	}
	if len(manifest.TxScopes) != 1 {
		t.Fatalf("expected 1 TxScope TX-01, got %+v", manifest.TxScopes)
	}
	for _, tbl := range manifest.TxScopes[0].TouchedTables {
		if tbl == "wallets" {
			t.Fatalf("escaped outer-ctx wallets write must NOT be recorded in TX-01 TouchedTables: %+v", manifest.TxScopes[0].TouchedTables)
		}
	}
	foundEscapeSplit := false
	for _, sp := range manifest.CrossTxSplits {
		if sp.Kind == "CROSS_TX_CALL" && sp.FromTxScopeID == "TX-01" && strings.Contains(sp.ToTarget, "DebitEscape") {
			foundEscapeSplit = true
		}
	}
	if !foundEscapeSplit {
		t.Fatalf("expected CROSS_TX_CALL split alarm for escaped DebitEscape(ctx), got splits=%+v", manifest.CrossTxSplits)
	}
	if auditNode == nil {
		t.Fatalf("expected := helper + TypeSwitch + Select to trace AuditHelper.RecordAudit, chain=%+v", manifest.Entries[0].OrderedChain)
	}
}

// TestRound3LintStoryColumnExactAndCompletionRecursiveWorldCLI 验证lintStory列级world_flags、TLA+注释防假绿与completion多跳递归标志
func TestRound3LintStoryColumnExactAndCompletionRecursiveWorldCLI(t *testing.T) {
	// 1. lintStory: bound wallets.status must NOT satisfy unbound wallets.available_cents, while audit_links.count allows table fallback.
	s := &Storyline{
		StoryID:         "col_exact_story",
		FocalEntity:     "users.id",
		WorldFlags:      map[string]string{"wallets_status": "wallets.status", "audit_user": "audit_links.user_id"},
		Checkpoints:     []Checkpoint{{SaveID: "s1", Parent: "root"}},
		RequiredEndings: []string{"END_OK"},
		Routes: []Route{{
			RouteID: "r1", LoadSave: "s1", RuntimeNS: "ns1", UnlocksEnding: "END_OK",
			Sequence: []RouteStep{{Step: 1, Choice: "pay", ExpectedBehavior: "ALLOW_TRANSITION", ExpectStatus: "PAID"}},
		}},
	}
	scan := &WorldScanResult{
		FocalEntity: "users.id",
		Candidates: []WorldFlagCandidate{
			{Flag: "wallets_status", Source: "wallets.status", Kind: "sql_status"},
			{Flag: "wallets_available_cents", Source: "wallets.available_cents", Kind: "sql_amount"},
			{Flag: "audit_links_active_count", Source: "audit_links.count", Kind: "sql_fk"},
		},
	}
	lintRep := lintStory(s, scan, 10)
	if lintRep.Status != "FAIL" {
		t.Fatalf("expected lintStory FAIL when wallets.available_cents is unbound, got %+v", lintRep)
	}
	var scopes []string
	for _, e := range lintRep.Errors {
		if e.Code == "UNBOUND_WORLD_FLAG" {
			scopes = append(scopes, e.Scope)
		}
	}
	if len(scopes) != 1 || scopes[0] != "wallets.available_cents" {
		t.Fatalf("expected ONLY wallets.available_cents unbound (audit_links.count allowed), got %v", scopes)
	}

	// 2. TLA+ \* comment must NOT satisfy coversStateTransition for target state "paid".
	tlaView, err := buildFormalSpecCoverageView("pay.tla", []byte(`---------------------------- MODULE Pay ----------------------------
VARIABLES st_orders
\* paid is only mentioned in a TLA+ line comment
Step_Init == st_orders' = "pending"
=============================================================================
`))
	if err != nil {
		t.Fatalf("buildFormalSpecCoverageView tla: %v", err)
	}
	if tlaView.coversStateTransition("orders", []string{"pending"}, "paid") {
		t.Fatal("TLA+ \\* comment must not satisfy coversStateTransition for paid")
	}

	// 3. cmdCompletion --world-scan (1-hop PASS) vs --world-scan --recursive-world (2-hop unbound FAIL).
	repo := t.TempDir()
	sqlPath := filepath.Join(repo, "migrations", "001_init.sql")
	if err := os.MkdirAll(filepath.Dir(sqlPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sqlPath, []byte(`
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
`), 0o644); err != nil {
		t.Fatal(err)
	}
	storyPath := filepath.Join(repo, "orders.story.yaml")
	storyYAML := `story_id: orders_recursive_completion
focal_entity: orders.id
world_flags:
  orders_status: orders.status
  order_shipments_status: order_shipments.status
checkpoints:
  - save_id: s1
    parent: root
    engine: dir
routes:
  - route_id: r1
    load_save: s1
    runtime_ns: ns_1
    sequence:
      - step: 1
        choice: pay
        expected_behavior: ALLOW_TRANSITION
        expect_status: PAID
        cmd: "printf '[ARC_STEP_EVIDENCE]{\"step\":1,\"actual_status\":\"PAID\"}\\n'"
    unlocks_ending: END_PAID
required_endings: [END_PAID]
`
	if err := os.WriteFile(storyPath, []byte(storyYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(repo, ".arc", "arc.db")
	ledger, err := openStoryLedger(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := loadStoryline(storyPath)
	if err != nil {
		t.Fatal(err)
	}
	sum, err := playStory(ledger, loaded, PlayOptions{RepoRoot: repo})
	_ = ledger.Close()
	if err != nil || sum.Verdict != "PASS" {
		t.Fatalf("expected playStory PASS before completion check, got err=%v sum=%+v", err, sum)
	}

	if code := cmdCompletion([]string{storyPath, "--repo", repo, "--world-scan", "--db", dbPath}); code != 0 {
		t.Fatalf("expected 1-hop cmdCompletion --world-scan PASS (exit 0), got %d", code)
	}
	if code := cmdCompletion([]string{storyPath, "--repo", repo, "--world-scan", "--recursive-world", "--max-hops", "4", "--db", dbPath}); code != 1 {
		t.Fatalf("expected 2-hop cmdCompletion --world-scan --recursive-world FAIL (exit 1) due to unbound shipment_tracks.track_state, got %d", code)
	}
}
