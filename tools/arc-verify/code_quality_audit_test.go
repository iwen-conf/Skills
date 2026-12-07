package main

import (
	"strings"
	"testing"
)

// TestQualityAuditCodeLiterals 验证字面量和注释不截断函数体也不冒充断言。
func TestQualityAuditCodeLiterals(t *testing.T) {
	tests := []struct {
		name string
		lang string
		code string
		weak int
	}{
		{
			name: "mqtt payload replacements",
			lang: "go",
			code: "func TestPayload(t *testing.T) {\n" +
				" payload := strings.Replace(validMeas, `\"resistance\":0}]`, `\"resistance\":0},{\"cell_id\":2}]`, 1)\n" +
				" for _, payload := range []string{payload, validMeas + \"{}\"} {\n" +
				"  if _, err := Decode(payload); errors.Is(err, nil) {\n" +
				"   t.Fatal(\"invalid payload must be rejected\")\n  }\n }\n}",
		},
		{
			name: "duplicate cell replacements",
			lang: "go",
			code: "func TestDuplicate(t *testing.T) {\n" +
				" payload := strings.Replace(validMeas, `\"resistance\":0}]`, `\"resistance\":0},{\"cell_id\":1}]`, 1)\n" +
				" if _, err := Decode(payload); errors.Is(err, nil) {\n" +
				"  t.Fatal(\"duplicate cell must be rejected\")\n }\n}",
		},
		{
			name: "select and sibling key regular expressions",
			lang: "typescript",
			code: "test(\"select keys\", () => {\n" +
				" const violations = []\n" +
				" for (const match of content.matchAll(/<Select\\b[\\s\\S]*?value=\\{([^}]*)\\}/g)) {\n" +
				"  if (/\\?\\s*[^:]+:\\s*undefined\\b/.test(match[1])) violations.push(match[1])\n }\n" +
				" const keys = [...content.matchAll(/key=\\{([a-zA-Z0-9_]+(?:DialogKey|FormKey))\\}/g)]\n" +
				" expect(violations).toEqual([])\n expect(keys.length).toBe(0)\n})",
		},
		{
			name: "go literal and comment cannot assert",
			lang: "go",
			code: "func TestEmpty(t *testing.T) {\n _ = \"t.Fatal(\\\"fake\\\")\"\n // t.Fatal(\"fake\")\n /* t.Fatal(\"fake\") */\n}",
			weak: 1,
		},
		{
			name: "javascript literals cannot assert or focus",
			lang: "typescript",
			code: "test(\"empty\", () => {\n const text = \"expect(true).toBe(true); test.only(\\\"fake\\\")\"\n const pattern = /expect\\(.*\\)/\n // expect(value).toBe(0)\n /* assert(value) */\n})",
			weak: 1,
		},
		{
			name: "division and escaped slash preserve real assertion",
			lang: "typescript",
			code: "test(\"division\", () => {\n const ratio = value / 2\n const pattern = /[}\\/]/\n expect(ratio).toBe(1)\n})",
		},
		{
			name: "tautology and focused test still fail",
			lang: "typescript",
			code: "test.only(\"focused\", () => {\n expect(true).toBe(true)\n})",
			weak: 2,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			report := &TestQualityAuditReport{}
			lines := strings.Split(test.code, "\n")
			if test.lang == "go" {
				auditGoTestFile("sample_test.go", lines, report)
			} else {
				auditTSTestFile("sample.test.mjs", lines, report)
			}
			if len(report.Findings) != test.weak {
				t.Fatalf("got findings %+v, want %d", report.Findings, test.weak)
			}
		})
	}
}
