package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPolyglotFullStackPlanDefaultsToP3AndCoversSecondaryLanguages 验证多语言仓库默认P3全量规划并覆盖副语言与扩展资产
func TestPolyglotFullStackPlanDefaultsToP3AndCoversSecondaryLanguages(t *testing.T) {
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
	mustWrite("go.mod", "module example.com/fullstack\ngo 1.24.0\n")
	mustWrite("backend/ledger.go", "package backend\nimport \"sync\"\ntype Ledger struct { mu sync.Mutex; balance int }\nfunc (l *Ledger) Transition() {}\n")
	mustWrite("backend/ledger_test.go", "package backend\nimport \"testing\"\nfunc TestLedger(t *testing.T) { if 1+1 != 2 { t.Fatal(\"bad\") } }\n")
	mustWrite("web/package.json", "{\"dependencies\":{\"react\":\"19.0.0\"}}\n")
	mustWrite("web/App.tsx", "export function App() { return <button>Pay</button>; }\n")
	mustWrite("web/App.test.tsx", "import { it, expect } from 'vitest';\nit('renders', () => { expect(1).toBe(1); });\n")
	mustWrite("migrations/001_init.sql", "CREATE TABLE wallets (id INT PRIMARY KEY, balance INT NOT NULL);\n")
	mustWrite("api/openapi.yaml", "openapi: 3.1.0\ninfo:\n  title: Demo\n  version: 1.0.0\npaths: {}\n")

	// Default MaxTier unspecified must resolve to P3 and plan both go & typescript!
	plan, err := buildCodeVerifyPlan(repo, CodePlanOptions{Strict: true, ProbeTools: false})
	if err != nil {
		t.Fatalf("buildCodeVerifyPlan: %v", err)
	}
	if plan.MaxTier != TierP3 {
		t.Fatalf("expected default MaxTier P3, got %s", plan.MaxTier)
	}
	if len(plan.TargetLanguages) < 2 || !strings.Contains(strings.Join(plan.TargetLanguages, "+"), "typescript") {
		t.Fatalf("expected polyglot TargetLanguages containing go and typescript, got %v", plan.TargetLanguages)
	}

	byID := map[string]PlannedTechnique{}
	for _, tech := range plan.Techniques {
		byID[tech.TechniqueID] = tech
	}
	// Unit must target BOTH go and typescript via Targets!
	unitTech := byID["unit"]
	if unitTech.Status != SelectRequired || len(unitTech.Targets) != 2 || !strings.Contains(unitTech.Language, "go") || !strings.Contains(unitTech.Language, "typescript") {
		t.Fatalf("expected polyglot unit covering go+typescript, got %+v", unitTech)
	}
	// Secondary-only UI A11y technique MUST be planned as REQUIRED despite Go being primary!
	for _, reqID := range []string{"ui_a11y_visual", "sql_migration_safety", "contract_api_explore", "protocol_model_check", "test_quality_gate"} {
		tech, ok := byID[reqID]
		if !ok || tech.Status != SelectRequired {
			t.Fatalf("expected %s REQUIRED in full-stack P3 strict plan, got %+v", reqID, tech)
		}
	}
}

// TestAntiSlopTestQualityGateCatchesFakeGreenAndPassesRealTests 验证内置反假绿门禁能拦截空断言/恒真/only并放行真实测试
func TestAntiSlopTestQualityGateCatchesFakeGreenAndPassesRealTests(t *testing.T) {
	badRepo := t.TempDir()
	mustWrite := func(root, rel, content string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(badRepo, "pkg/empty_test.go", "package pkg\nimport \"testing\"\nfunc TestHollow(t *testing.T) {\n\tx := 1 + 1\n\t_ = x\n}\n")
	mustWrite(badRepo, "web/bad.test.ts", "it.only('focused', () => {\n  expect(true).toBe(true);\n});\n")
	mustWrite(badRepo, "tests/test_bad.py", "def test_tautology():\n    assert True\n")

	rep, err := auditRepoTestQuality(badRepo)
	if err != nil {
		t.Fatalf("auditRepoTestQuality badRepo: %v", err)
	}
	if rep.Verdict != string(VerdictFail) || rep.WeakTestsCount < 4 {
		t.Fatalf("expected FAIL with >=4 weak test findings, got verdict=%s count=%d findings=%+v", rep.Verdict, rep.WeakTestsCount, rep.Findings)
	}

	goodRepo := t.TempDir()
	mustWrite(goodRepo, "pkg/real_test.go", "package pkg\nimport \"testing\"\nfunc TestRealMath(t *testing.T) {\n\tif 2*3 != 6 {\n\t\tt.Fatal(\"broken math\")\n\t}\n}\n")
	mustWrite(goodRepo, "tests/test_real.py", "def test_real_sum():\n    total = sum([1, 2, 3])\n    assert total == 6\n")
	goodRep, err := auditRepoTestQuality(goodRepo)
	if err != nil {
		t.Fatalf("auditRepoTestQuality goodRepo: %v", err)
	}
	if goodRep.Verdict != string(VerdictPass) || goodRep.WeakTestsCount != 0 || goodRep.ValidTests != 2 {
		t.Fatalf("expected PASS with 2 valid tests, got %+v", goodRep)
	}

	// Verify in-process execution through runCodeVerifyPlan for #34 test_quality_gate and parallel jobs.
	ledger, err := openStoryLedger(filepath.Join(goodRepo, ".arc", "verify", "story.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()
	plan := &CodeVerifyPlan{
		PlanID:          "quality_parallel_plan",
		RepoRoot:        goodRepo,
		PrimaryLanguage: "go",
		MaxTier:         TierP3,
		Techniques: []PlannedTechnique{
			{
				Index: 34, TechniqueID: "test_quality_gate", Priority: TierP0, EffectivePriority: TierP0,
				Status: SelectRequired, Language: "multi", ToolName: "arc-test-quality-audit",
				ToolAvailable: true, HarnessReady: true, Command: "arc verify audit-tests --repo . --format json",
				FailureCriteria: CodeFailureCriteria{FailOnNonZeroExit: true, EnforceZeroWeakTests: true, MaxWeakTests: 0, Summary: "zero weak tests"},
			},
			{
				Index: 20, TechniqueID: "static_analysis", Priority: TierP0, EffectivePriority: TierP0,
				Status: SelectRequired, Language: "go", ToolName: "sh",
				ToolAvailable: true, HarnessReady: true, Command: "printf 'ok\n'",
				FailureCriteria: CodeFailureCriteria{FailOnNonZeroExit: true, EnforceMaxWarnings: true, MaxWarnings: 0, Summary: "zero warnings"},
			},
		},
		RequiredCount: 2,
	}
	plan.PlanSHA256 = computeCodePlanSHA256(plan)
	sum, err := runCodeVerifyPlan(ledger, plan, CodeRunOptions{RepoRoot: goodRepo, ParallelJobs: 4})
	if err != nil {
		t.Fatalf("runCodeVerifyPlan parallel: %v", err)
	}
	if sum.Run.Verdict != string(VerdictPass) || len(sum.Results) != 2 || sum.Results[0].TechniqueID != "test_quality_gate" || sum.Results[1].TechniqueID != "static_analysis" {
		t.Fatalf("expected deterministic parallel PASS order, got run=%+v results=%+v", sum.Run, sum.Results)
	}
}

// TestFormalCheckQuintTLAClosureAndTaskProof 验证Quint/TLA+模拟检查、缺工具BLOCKED、Closure实跑与formal task-proof
func TestFormalCheckQuintTLAClosureAndTaskProof(t *testing.T) {
	repo := t.TempDir()
	// 1. Author a valid closure YAML spec.
	closureSpec := `meta:
  name: pay-closure
  version: 1
actors:
  user: { kind: human }
  system: { kind: system }
events:
  create_pay: { source: actor }
  confirm_pay: { source: actor }
  cancel_pay: { source: actor }
  timeout_pay: { source: timer, after: "15m" }
resources:
  pay_lock: "lock"
requirements:
  REQ-01: "complete"
  REQ-02: "cancel"
entities:
  pay:
    states: [pending, paid, cancelled]
    initial: pending
    terminal: [paid, cancelled]
    created_by: { event: create_pay, actor: user, acquires: [pay_lock] }
    transitions:
      - { id: T1, from: pending, event: confirm_pay, actor: user, to: paid, kind: normal, releases: [pay_lock], feedback: "ok" }
      - { id: T2, from: pending, event: cancel_pay, actor: user, to: cancelled, kind: exception, releases: [pay_lock], feedback: "cancel" }
      - { id: T3, from: pending, event: timeout_pay, actor: system, to: cancelled, kind: exception, releases: [pay_lock] }
    ignores:
      - { event: create_pay, states: ["@others"], reason: "idem" }
      - { event: confirm_pay, states: ["@terminal"], reason: "terminal" }
      - { event: cancel_pay, states: ["@terminal"], reason: "terminal" }
      - { event: timeout_pay, states: ["@terminal"], reason: "late" }
    race_policy:
      pending: "CAS WHERE status='pending'"
    fields:
      status: { writers: [T1, T2, T3], readers: ["@query"] }
scenarios:
  S1: { type: normal, entity: pay, req: [REQ-01], steps: [T1] }
  S2: { type: exception, entity: pay, req: [REQ-02], steps: [T2] }
  S3: { type: exception, entity: pay, req: [REQ-02], steps: [T3] }
invariants:
  - { id: INV-1, desc: "terminal stable", when: { pay: [paid, cancelled] }, then: { pay: [paid, cancelled] } }
waivers: []
`
	specPath := filepath.Join(repo, "docs", "01-系统设计", "pay.closure.yaml")
	if err := os.MkdirAll(filepath.Dir(specPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(specPath, []byte(closureSpec), 0o644); err != nil {
		t.Fatal(err)
	}

	// Check closure spec directly using real check_closure.py.
	rep, err := runFormalCheck(FormalCheckOptions{RepoRoot: repo, SpecPath: specPath})
	if err != nil {
		t.Fatalf("runFormalCheck closure: %v", err)
	}
	if rep.Verdict != string(VerdictPass) || rep.ProofsVerified != 1 || rep.Results[0].StatesExplored == 0 {
		t.Fatalf("expected PASS with explored states on closure spec, got %+v", rep)
	}

	// Persist formal run and verify task-proof --graph formal returns PASS.
	ledger, err := openStoryLedger(filepath.Join(repo, ".arc", "verify", "story.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()
	if err := persistFormalCheckReport(ledger, rep); err != nil {
		t.Fatalf("persistFormalCheckReport: %v", err)
	}
	oldOut := os.Stdout
	rPipe, wPipe, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = wPipe
	exitCode, handled := tryEmitFormalTaskProof(ledger, "formal", "formal/all", "all")
	_ = wPipe.Close()
	os.Stdout = oldOut
	var buf [16384]byte
	n, _ := rPipe.Read(buf[:])
	_ = rPipe.Close()
	if !handled || exitCode != 0 {
		t.Fatalf("expected formal task-proof PASS, got handled=%v exit=%d out=%s", handled, exitCode, string(buf[:n]))
	}
	var proof taskProofResponse
	if err := json.Unmarshal(buf[:n], &proof); err != nil || proof.Verdict != "PASS" {
		t.Fatalf("invalid formal task-proof payload: err=%v proof=%+v", err, proof)
	}

	// 2. Test mock quint failing with ITF JSON counterexample + mock tlc counterexample parsing.
	mockBin := t.TempDir()
	mockQuint := filepath.Join(mockBin, "quint")
	quintScript := `#!/bin/sh
out=""
for arg in "$@"; do
  case "$arg" in
    --out-itf=*) out="${arg#--out-itf=}" ;;
  esac
done
if [ -n "$out" ]; then
  printf '{"vars":["status","balance"],"states":[{"status":"pending","balance":100},{"status":"paid","balance":-10}]}\n' > "$out"
fi
echo "error: Invariant conservationInv violated"
exit 1
`
	if err := os.WriteFile(mockQuint, []byte(quintScript), 0o755); err != nil {
		t.Fatal(err)
	}
	qntFile := filepath.Join(repo, "docs", "01-系统设计", "pay.qnt")
	if err := os.WriteFile(qntFile, []byte("module Pay { var status: str }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", mockBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	qRep, err := runFormalCheck(FormalCheckOptions{RepoRoot: repo, SpecPath: qntFile})
	if err != nil {
		t.Fatalf("runFormalCheck quint: %v", err)
	}
	if qRep.Verdict != string(VerdictFail) || len(qRep.Results[0].Counterexample) != 2 || qRep.Results[0].Counterexample[1].State["balance"] != "-10" {
		t.Fatalf("expected Quint FAIL with 2-step ITF counterexample, got %+v", qRep.Results[0])
	}

	// 3. Verify TLC counterexample parser extracts State N variables accurately.
	tlcOut := "Model checking completed. 142 states generated, 48 distinct states found.\nError: Invariant ConservationInv is violated.\nState 1: <Initial predicate>\n/\\ status = \"pending\"\n/\\ balance = 100\n\nState 2: <Debit>\n/\\ status = \"overdrawn\"\n/\\ balance = -5\n"
	steps := parseTLCCounterexample(tlcOut)
	if len(steps) != 2 || steps[1].State["balance"] != "-5" {
		t.Fatalf("expected 2 parsed TLC counterexample steps, got %+v", steps)
	}
}

// TestFormalDeriveAndTraceConformance 验证从形式化模型派生lint通过的Storyline与测试，并能准确区分FAIL与SPECIFICATION_GAP
func TestFormalDeriveAndTraceConformance(t *testing.T) {
	dir := t.TempDir()
	closurePath := filepath.Join(dir, "order.closure.yaml")
	closureYAML := `meta:
  name: order-closure
events:
  create_order: { source: actor }
  pay_order: { source: actor }
  timeout_order: { source: timer, after: "15m" }
entities:
  order:
    states: [pending, paid, expired]
    initial: pending
    terminal: [paid, expired]
    transitions:
      - { id: T1, from: pending, event: pay_order, actor: user, to: paid, kind: normal }
      - { id: T2, from: pending, event: timeout_order, actor: system, to: expired, kind: exception }
    ignores:
      - { event: pay_order, states: ["@terminal"], reason: "idempotent terminal" }
    race_policy:
      pending: "CAS status='pending'"
invariants:
  - { id: INV-1, desc: "terminal immutable", when: { order: [paid] }, then: { order: [paid] } }
`
	if err := os.WriteFile(closurePath, []byte(closureYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Derive Storyline YAML & Go rapid test and confirm Storyline passes lintStory!
	outStory := filepath.Join(dir, "order.story.yaml")
	outTest := filepath.Join(dir, "order_model_based_test.go")
	dRep, err := deriveFormalArtifacts(FormalDeriveOptions{
		SpecPath: closurePath,
		OutStory: outStory,
		OutTest:  outTest,
		Language: "go",
	})
	if err != nil {
		t.Fatalf("deriveFormalArtifacts: %v", err)
	}
	if dRep.RoutesDerived < 3 {
		t.Fatalf("expected >=3 derived routes, got %+v", dRep)
	}
	story, err := loadStoryline(outStory)
	if err != nil {
		t.Fatalf("load derived storyline: %v", err)
	}
	lint := lintStory(story, nil, 10)
	if Verdict(lint.Status) != VerdictPass {
		t.Fatalf("derived storyline failed lintStory: %+v", lint.Errors)
	}
	testSrc, err := os.ReadFile(outTest)
	if err != nil || !strings.Contains(string(testSrc), "rapid.Check") {
		t.Fatalf("expected derived Go rapid test, err=%v", err)
	}

	// 2. Trace conformance: valid trace -> PASS; illegal jump -> FAIL; undeclared event -> SPECIFICATION_GAP.
	passTrace := []observedTraceStep{
		{StepIndex: 1, Choice: "order.pay_order", BeforeState: FactMap{"order_status": FactString("pending")}, AfterState: FactMap{"order_status": FactString("paid")}},
		{StepIndex: 2, Choice: "order.pay_order", BeforeState: FactMap{"order_status": FactString("paid")}, AfterState: FactMap{"order_status": FactString("paid")}},
	}
	pRep, err := validateTracesAgainstSpec(closurePath, "mem", passTrace)
	if err != nil || pRep.Verdict != string(VerdictPass) || pRep.StepsMatched != 2 {
		t.Fatalf("expected trace conformance PASS, got err=%v rep=%+v", err, pRep)
	}

	badTrace := []observedTraceStep{
		{StepIndex: 1, Choice: "order.pay_order", BeforeState: FactMap{"order_status": FactString("expired")}, AfterState: FactMap{"order_status": FactString("paid")}},
		{StepIndex: 2, Choice: "order.secret_admin_override", BeforeState: FactMap{"order_status": FactString("paid")}, AfterState: FactMap{"order_status": FactString("pending")}},
	}
	bRep, err := validateTracesAgainstSpec(closurePath, "mem", badTrace)
	if err != nil || bRep.Verdict != string(VerdictFail) || bRep.FailCount != 1 || bRep.SpecGapCount != 1 {
		t.Fatalf("expected 1 FAIL and 1 SPECIFICATION_GAP, got err=%v rep=%+v", err, bRep)
	}
}

// TestLinearizabilityCheckerProvesValidAndCatchesDoubleSpendAndStaleRead 验证纯Go线性化检查器证明合法并发并精准捕获双花与脏读
func TestLinearizabilityCheckerProvesValidAndCatchesDoubleSpendAndStaleRead(t *testing.T) {
	i64 := func(v int64) *int64 { return &v }

	// 1. Valid concurrent double-debit on 100 balance: exactly 1 succeeds (balance=20), 1 fails cleanly -> PASS.
	validLedgerOps := []LinearizabilityOp{
		{ID: "d1", ClientID: "c1", Op: "debit", Key: "alice", Amount: 80, OK: true, BalanceAfter: i64(20), InvokeNS: 10, ReturnNS: 50},
		{ID: "d2", ClientID: "c2", Op: "debit", Key: "alice", Amount: 80, OK: false, InvokeNS: 15, ReturnNS: 45},
		{ID: "r1", ClientID: "c3", Op: "balance", Key: "alice", OK: true, BalanceAfter: i64(20), InvokeNS: 55, ReturnNS: 60},
	}
	okRep := verifyLinearizability("cas-ledger", map[string]int64{"alice": 100}, validLedgerOps, 50000)
	if okRep.Verdict != string(VerdictPass) || len(okRep.WitnessOrder) != 3 {
		t.Fatalf("expected valid concurrent debit history PASS, got %+v", okRep)
	}

	// 2. Concurrent double-spend bug: BOTH 80-cent debits succeed from initial balance 100 -> FAIL!
	doubleSpendOps := []LinearizabilityOp{
		{ID: "d1", ClientID: "c1", Op: "debit", Key: "alice", Amount: 80, OK: true, BalanceAfter: i64(20), InvokeNS: 10, ReturnNS: 50},
		{ID: "d2", ClientID: "c2", Op: "debit", Key: "alice", Amount: 80, OK: true, BalanceAfter: i64(20), InvokeNS: 12, ReturnNS: 48},
	}
	failRep := verifyLinearizability("cas-ledger", map[string]int64{"alice": 100}, doubleSpendOps, 50000)
	if failRep.Verdict != string(VerdictFail) || len(failRep.ConflictOps) == 0 {
		t.Fatalf("expected double-spend history FAIL, got %+v", failRep)
	}

	// 3. Stale read after completed KV write -> FAIL!
	staleKVOps := []LinearizabilityOp{
		{ID: "w1", ClientID: "c1", Op: "put", Key: "k", Value: "v1", OK: true, InvokeNS: 1, ReturnNS: 10},
		{ID: "r1", ClientID: "c2", Op: "get", Key: "k", OK: true, Result: "", InvokeNS: 20, ReturnNS: 30},
	}
	kvRep := verifyLinearizability("kv", nil, staleKVOps, 50000)
	if kvRep.Verdict != string(VerdictFail) {
		t.Fatalf("expected stale read KV history FAIL, got %+v", kvRep)
	}
}
