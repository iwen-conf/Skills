package main

import (
	"strings"
	"testing"
)

// TestAuditTSTestFile_JSXSelfClosingAndFakeAssertions 验证 JSX 自闭合 `/>` 不再吞掉后续断言，同时仍拦截无断言与假断言。
func TestAuditTSTestFile_JSXSelfClosingAndFakeAssertions(t *testing.T) {
	tests := []struct {
		name string
		code string
		want []string
	}{
		{
			name: "jsx self-closing with real expect",
			code: "test(\"axis\", () => {\n" +
				" render(<AxisChart series={[{ data: [] }]} />);\n" +
				" expect(screen.getByRole(\"img\")).toBeTruthy();\n})",
		},
		{
			name: "jsx self-closing without assertion",
			code: "test(\"time picker\", () => {\n" +
				" render(<TimePicker onChange={fn} />);\n})",
			want: []string{"empty_or_assertionless_test"},
		},
		{
			name: "comment and string fake expect",
			code: "test(\"fake\", () => {\n" +
				" render(<div onChange={onChange} />);\n" +
				" // expect(x).toBe(1)\n" +
				" /* expect(x).toBe(1) */\n" +
				" const s = \"expect(x).toBe(1)\";\n})",
			want: []string{"empty_or_assertionless_test"},
		},
		{
			name: "tautological expect still fails",
			code: "test(\"tautology\", () => {\n" +
				" expect(true).toBe(true);\n})",
			want: []string{"tautological_assertion"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			report := &TestQualityAuditReport{}
			auditTSTestFile("sample.test.tsx", strings.Split(test.code, "\n"), report)
			got := make([]string, 0, len(report.Findings))
			for _, finding := range report.Findings {
				got = append(got, finding.Rule)
			}
			if len(got) != len(test.want) {
				t.Fatalf("findings=%v want %v", report.Findings, test.want)
			}
			for i, rule := range test.want {
				if got[i] != rule {
					t.Fatalf("findings=%v want %v", report.Findings, test.want)
				}
			}
		})
	}
}
