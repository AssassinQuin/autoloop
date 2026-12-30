package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunEnforcesPreflight(t *testing.T) {
	bin := buildDriver(t)
	path, wd, root := e2eEnv(t, `, "preflight":["echo unavailable; exit 1"]`)
	writeQueue(t, wd, []*Cell{{ID: "build", Kind: "run", Cmd: "touch ran", Verify: "true", Status: "pending"}})
	confirmTestPlan(t, bin, path)
	code, out := cliRun(t, bin, "-c", path, "run", "--supervised")
	if code != 3 || !strings.Contains(out, "unavailable") || readQueue(t, wd).Attempts != 0 {
		t.Fatalf("%d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(root, "ran")); !os.IsNotExist(err) {
		t.Fatal("work ran before preflight passed")
	}
}

func TestStandardsBeforeVerify(t *testing.T) {
	bin := buildDriver(t)
	path, wd, root := e2eEnv(t, `, "rules_file":"global.md","agents":{"worker":{"rules_file":"role.md"}},"standards_files":["team.md"],"quality_checks":{"docs":"echo docs >> calls; test -e documented"},"max_retries":2`)
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"AGENTS.md", "CLAUDE.md", "role.md", "global.md", "team.md"} {
		write(name, "规范来自 "+name)
	}
	write("fake-claude", `#!/bin/sh
cat > prompt
echo worker >> calls
if ! test -e first; then
 touch first
 echo '{"type":"result","result":"done"}'
 exit
fi
if grep -q 'quality_checks.docs' prompt; then touch documented; fi
printf '%s\n' '{"type":"result","result":"完成接口调整\nAUTOLOOP_CHECKS {\"goal\":\"实现退出登录\",\"code\":\"复用 auth.Logout\",\"comments\":\"已说明并发退出时序\",\"docs\":\"README 已同步\",\"tests\":\"go test ./auth 通过\",\"process\":\"核对 AGENTS.md 和变更范围\"}"}'
`)
	writeQueue(t, wd, []*Cell{{ID: "api", Kind: "agent", Brief: "退出登录", Title: "接口", Verify: "echo verify >> calls", Status: "pending"}})
	confirmTestPlan(t, bin, path)
	code, out := cliRun(t, bin, "-c", path, "run", "--supervised")
	calls, _ := os.ReadFile(filepath.Join(root, "calls"))
	if code != 0 || string(calls) != "worker\nworker\ndocs\nworker\ndocs\nverify\n" {
		t.Fatalf("%d %s %s", code, calls, out)
	}
	p, _ := os.ReadFile(filepath.Join(root, "prompt"))
	for _, want := range []string{"AutoLoop 公共约束", "规范来自 AGENTS.md", "规范来自 CLAUDE.md", "规范来自 global.md", "规范来自 role.md", "规范来自 team.md", "AUTOLOOP_CHECKS", "注释", "文档"} {
		if !strings.Contains(string(p), want) {
			t.Fatalf("missing %s", want)
		}
	}
	q := readQueue(t, wd)
	if q.Cells[0].Status != "done" || q.Cells[0].Retries != 2 || !strings.Contains(q.Cells[0].Summary, "README 已同步") {
		t.Fatal(q.Cells[0])
	}
}

func TestQualityBlocksBaselineAndRun(t *testing.T) {
	r := testRunner(t)
	r.cfg.Root = r.workdir
	r.cfg.QualityChecks = map[string]string{"lint": "echo lint-failed; exit 1"}
	r.queue.Goal = &GoalState{PendingCheck: "baseline", Spec: GoalConfig{Verify: "exit 0"}}
	if err := r.evaluateGoal(context.Background()); err != nil || r.queue.Goal.Achieved || !strings.Contains(r.queue.Goal.Evidence, "lint-failed") {
		t.Fatalf("%+v %v", r.queue.Goal, err)
	}
	ok, tail, _ := RunRunCell(context.Background(), r.cfg, &Cell{ID: "run", Cmd: "true", Verify: "touch published"}, 1)
	if ok || !strings.Contains(tail, "lint-failed") {
		t.Fatal(tail)
	}
	if _, err := os.Stat(filepath.Join(r.workdir, "published")); !os.IsNotExist(err) {
		t.Fatal("verify ran despite failed quality check")
	}
}
