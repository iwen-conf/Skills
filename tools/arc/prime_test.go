package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// captureArcStdout 捕获 run 调用期间写入标准输出与标准错误的文本内容
func captureArcStdout(t *testing.T, fn func() int) (int, string, string) {
	t.Helper()
	origOut, origErr := os.Stdout, os.Stderr
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout, os.Stderr = outW, errW
	code := fn()
	_ = outW.Close()
	_ = errW.Close()
	os.Stdout, os.Stderr = origOut, origErr
	var outBuf, errBuf bytes.Buffer
	_, _ = io.Copy(&outBuf, outR)
	_, _ = io.Copy(&errBuf, errR)
	_ = outR.Close()
	_ = errR.Close()
	return code, outBuf.String(), errBuf.String()
}

// TestPrimeAndGuideRenderLiveStateAndPlaybook 验证 arc prime 与 arc guide 输出实时状态、反退化红线与精确命令手册
func TestPrimeAndGuideRenderLiveStateAndPlaybook(t *testing.T) {
	repo := testRepoRoot(t)
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v (%s)", err, out)
	}
	if err := os.WriteFile(filepath.Join(repo, "app.go"), []byte("package app\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. 验证默认 ai-md 输出包含三大子系统心智、反退化铁律与位置参数命令阶梯
	code, mdOut, errText := captureArcStdout(t, func() int {
		return run([]string{"prime", "--repo", repo})
	})
	if code != 0 {
		t.Fatalf("arc prime exit=%d stderr=%s", code, errText)
	}
	for _, want := range []string{
		"# arc prime",
		"NEVER invent --query",
		"arc idx files [pattern]",
		"arc idx skeleton <path...>",
		"arc idx search '<zoekt-query>'",
		".arc/artifacts/",
	} {
		if !strings.Contains(mdOut, want) {
			t.Fatalf("arc prime markdown missing %q:\n%s", want, mdOut)
		}
	}

	// 2. 验证激活 arc.db 后 guide --format json 可准确读取未完结任务与8步手册
	db, err := ensureActiveArcDB(repo)
	if err != nil {
		t.Fatalf("ensureActiveArcDB: %v", err)
	}
	if _, err := db.Exec(
		"INSERT INTO arc_tasks(id,title,status,version,created,updated) VALUES('TASK-01','Inspect connect','running',2,'2026-12-10T00:00:00Z','2026-12-10T01:00:00Z')",
	); err != nil {
		_ = closeArcDB(db)
		t.Fatal(err)
	}
	if err := closeArcDB(db); err != nil {
		t.Fatal(err)
	}

	code, jsonOut, errText := captureArcStdout(t, func() int {
		return run([]string{"guide", "--repo", repo, "--format", "json"})
	})
	if code != 0 {
		t.Fatalf("arc guide --format json exit=%d stderr=%s", code, errText)
	}
	var resp primeResponse
	if err := json.Unmarshal([]byte(jsonOut), &resp); err != nil {
		t.Fatalf("unmarshal primeResponse: %v\nraw=%s", err, jsonOut)
	}
	if !resp.Ledger.Active || len(resp.Ledger.ActiveTasks) != 1 || resp.Ledger.ActiveTasks[0].ID != "TASK-01" {
		t.Fatalf("expected active ledger with TASK-01, got %+v", resp.Ledger)
	}
	if len(resp.Playbook) < 8 || len(resp.Redlines) < 4 {
		t.Fatalf("expected full playbook and redlines, got playbook=%d redlines=%d", len(resp.Playbook), len(resp.Redlines))
	}

	// 3. 验证 --help 退出码为 0，非法标志退出码为 2 且附带自举语法提示
	helpCode, helpOut, _ := captureArcStdout(t, func() int {
		return run([]string{"prime", "--help"})
	})
	if helpCode != 0 || !strings.Contains(helpOut, "arc prime [--repo DIR]") {
		t.Fatalf("unexpected prime --help: code=%d out=%s", helpCode, helpOut)
	}
	badCode, _, badErr := captureArcStdout(t, func() int {
		return run([]string{"prime", "--bogus"})
	})
	if badCode != 2 || !strings.Contains(badErr, "Usage: arc prime") {
		t.Fatalf("expected exit 2 with usage on unknown flag, got code=%d stderr=%s", badCode, badErr)
	}
}
