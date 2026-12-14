package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// mustBuildCoverageView 从内存规格文本构建形式化覆盖视图
func mustBuildCoverageView(t *testing.T, specPath, spec string) *formalSpecCoverageView {
	t.Helper()
	view, err := buildFormalSpecCoverageView(specPath, []byte(spec))
	if err != nil {
		t.Fatalf("buildFormalSpecCoverageView %s: %v", specPath, err)
	}
	return view
}

// TestCoversStateTransitionRequiresEveryConcreteFrom 验证多具体起始态必须各自存在到目标态的流转
func TestCoversStateTransitionRequiresEveryConcreteFrom(t *testing.T) {
	onlyPending := mustBuildCoverageView(t, "pay.closure.yaml", `meta: { name: pay, version: 1 }
entities:
  order:
    states: [pending, cooling, paid]
    initial: pending
    transitions:
      - { id: T1, from: pending, event: pay, to: paid, kind: normal }
`)
	if onlyPending.coversStateTransition("orders", []string{"pending"}, "paid") != true {
		t.Fatal("pending -> paid must be covered when that single transition exists")
	}
	if onlyPending.coversStateTransition("orders", []string{"pending", "cooling"}, "paid") {
		t.Fatal("IN (pending, cooling) must fail when cooling -> paid is missing")
	}
	if onlyPending.coversStateTransition("orders", []string{"IN ('pending', 'cooling')"}, "paid") {
		t.Fatal("raw IN ('pending', 'cooling') must fail when cooling -> paid is missing")
	}

	bothFrom := mustBuildCoverageView(t, "pay.closure.yaml", `meta: { name: pay, version: 1 }
entities:
  order:
    states: [pending, cooling, paid]
    initial: pending
    transitions:
      - { id: T1, from: pending, event: pay, to: paid, kind: normal }
      - { id: T2, from: cooling, event: pay, to: paid, kind: normal }
`)
	if !bothFrom.coversStateTransition("orders", []string{"pending", "cooling"}, "paid") {
		t.Fatal("pending and cooling must both count when each has a transition to paid")
	}
	if !bothFrom.coversStateTransition("orders", []string{"IN ('pending', 'cooling')"}, "paid") {
		t.Fatal("raw IN list must expand and require every concrete from")
	}
	if !bothFrom.coversStateTransition("orders", []string{"pending", "guard:balance_sufficient"}, "paid") {
		t.Fatal("guard: prefixes must not block coverage of remaining concrete from states")
	}
}

// TestFormalSpecStateLiteralQuotedOrIdentNotCommentOrSubstring 验证 .qnt/.tla 状态字面量只认引号或独立常量标识符
func TestFormalSpecStateLiteralQuotedOrIdentNotCommentOrSubstring(t *testing.T) {
	commentOnly := mustBuildCoverageView(t, "pay.qnt", `module Pay {
  // paid is the happy path
  action tx = all { st_orders' = "pending" }
}
`)
	if commentOnly.coversStateTransition("orders", []string{"pending"}, "paid") {
		t.Fatal("comment text must not cover the target state paid")
	}

	substring := mustBuildCoverageView(t, "pay.qnt", `module Pay {
  action tx = all { st_orders' = "pending_review" }
}
`)
	if substring.coversStateTransition("orders", nil, "pending") {
		t.Fatal("pending_review substring must not cover pending")
	}

	quoted := mustBuildCoverageView(t, "pay.qnt", `module Pay {
  action tx = all { st_orders == "pending", st_orders' = "paid" }
}
`)
	if !quoted.coversStateTransition("orders", []string{"pending"}, "paid") {
		t.Fatal("quoted pending and paid literals must cover the CAS")
	}

	constIdent := mustBuildCoverageView(t, "pay.qnt", `module Pay {
  const pending: str
  const cooling: str
  const paid: str
  action tx = all { st_orders == pending, st_orders' = paid }
}
`)
	if !constIdent.coversStateTransition("orders", []string{"pending"}, "paid") {
		t.Fatal("Quint const identifiers used in the same action must cover the CAS")
	}
	if constIdent.coversStateTransition("orders", []string{"pending", "cooling"}, "paid") {
		t.Fatal("declaring const cooling must not cover cooling -> paid when no action uses cooling")
	}
}

// TestStoryWorldFlagCoveredRejectsSameTableUnboundColumns 验证 G6 同表未绑定的状态/金额列不得仅凭表名放行
func TestStoryWorldFlagCoveredRejectsSameTableUnboundColumns(t *testing.T) {
	bound := buildStoryWorldFlagBound(map[string]string{
		"wallets_status": "wallets.status",
	})
	if !storyWorldFlagCovered("wallets_status", "wallets.status", bound) {
		t.Fatal("exact wallets.status binding must cover that column")
	}
	if storyWorldFlagCovered("wallets_available_cents", "wallets.available_cents", bound) {
		t.Fatal("bound wallets.status must not cover unbound wallets.available_cents")
	}
	if !storyWorldFlagCovered("wallets_active_count", "wallets.count", bound) {
		t.Fatal("pure FK *.count fallback may match by table once any wallets column is bound")
	}

	unboundTable := buildStoryWorldFlagBound(map[string]string{
		"orders_status": "orders.status",
	})
	if storyWorldFlagCovered("coupons_active_count", "coupons.count", unboundTable) {
		t.Fatal("*.count must not pass when the table itself is unbound")
	}
}

// TestFormalCompletenessGateG6WorldFlagsColumnExact 验证完整性闸门 G6 对同表金额列与 *.count 回退的判定
func TestFormalCompletenessGateG6WorldFlagsColumnExact(t *testing.T) {
	repo := t.TempDir()
	designDir := filepath.Join(repo, "docs", "01-系统设计")
	storyDir := filepath.Join(repo, "docs", "07-测试质量")
	if err := os.MkdirAll(designDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(storyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := APIClosureManifest{
		SchemaVersion: 1,
		Domain:        "wallet",
		RepoRoot:      repo,
		SuggestedWorldFlags: map[string]string{
			"wallets_status":          "wallets.status",
			"wallets_available_cents": "wallets.available_cents",
			"coupons_active_count":    "coupons.count",
		},
	}
	manifestBytes, err := yaml.Marshal(&manifest)
	if err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(designDir, "wallet.api-closure.yaml")
	if err := os.WriteFile(manifestPath, manifestBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	specPath := filepath.Join(designDir, "wallet.closure.yaml")
	if err := os.WriteFile(specPath, []byte(`meta: { name: wallet, version: 1 }
entities:
  wallet:
    states: [active]
    initial: active
    transitions: []
`), 0o644); err != nil {
		t.Fatal(err)
	}
	storyPath := filepath.Join(storyDir, "wallet.story.yaml")
	if err := os.WriteFile(storyPath, []byte(`story_id: wallet_story
focal_entity: wallets.id
world_flags:
  wallets_status: wallets.status
checkpoints: []
routes: []
required_endings: []
`), 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := evaluateClosureCompletenessGate(ClosureGateOptions{
		RepoRoot: repo, ManifestPath: manifestPath, SpecPath: specPath, StoryPath: storyPath,
	})
	if err != nil {
		t.Fatalf("evaluateClosureCompletenessGate: %v", err)
	}
	var unbound []string
	for _, g := range rep.Gaps {
		if g.Category == "UNBOUND_STORY_WORLD_FLAG" {
			unbound = append(unbound, g.Target)
		}
	}
	joined := strings.Join(unbound, ";")
	if !strings.Contains(joined, "wallets.available_cents") {
		t.Fatalf("expected unbound wallets.available_cents, gaps=%v verdict=%s", unbound, rep.Verdict)
	}
	if !strings.Contains(joined, "coupons.count") {
		t.Fatalf("expected unbound coupons.count when coupons table is missing, gaps=%v", unbound)
	}
	for _, g := range unbound {
		if strings.Contains(g, "wallets.status") {
			t.Fatalf("bound wallets.status must not appear as unbound: %v", unbound)
		}
	}
}

// TestQntTlaActionBodiesExcludeTypeInvariantsTrailingValsAndActionHeader 验证TLA+ TypeOK/动作名头与Quint末尾val不导致G2假绿
func TestQntTlaActionBodiesExcludeTypeInvariantsTrailingValsAndActionHeader(t *testing.T) {
	tlaTypeOK := mustBuildCoverageView(t, "pay_typeok.tla", `---------------------------- MODULE PayTypeOK ----------------------------
VARIABLES st_orders
TypeOK == st_orders \in {"pending", "cooling", "paid"}
Step_Pay == st_orders = "pending" /\ st_orders' = "paid"
=============================================================================
`)
	if tlaTypeOK.coversStateTransition("orders", []string{"pending", "cooling"}, "paid") {
		t.Fatal("unprimed TLA+ TypeOK invariant must not satisfy cooling -> paid transition")
	}

	tlaHeaderName := mustBuildCoverageView(t, "pay_header.tla", `---------------------------- MODULE PayHeader ----------------------------
VARIABLES st_orders
Paid == st_orders = "pending" /\ st_orders' = "cancelled"
=============================================================================
`)
	if tlaHeaderName.coversStateTransition("orders", []string{"pending"}, "paid") {
		t.Fatal("TLA+ action header name Paid == must not satisfy target state paid")
	}

	qntTrailingVal := mustBuildCoverageView(t, "pay_trailing.qnt", `module PayTrailing {
  var st_orders: str
  action tx_pay = all {
    st_orders == "pending",
    st_orders' = "paid"
  }
  val complete = Set("cooling", "paid").contains(st_orders)
}
`)
	if qntTrailingVal.coversStateTransition("orders", []string{"pending", "cooling"}, "paid") {
		t.Fatal("Quint trailing val complete must not leak cooling into the last action body")
	}
}
